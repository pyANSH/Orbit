// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
)

// The phone's camera in this PC's dashboard (PROTOCOL 29.2, 29.3). The phone uploads 20.6 records
// ("OV" · u8 type · u8 flags · u32 length · payload): type 1 config JSON (first and on every change, each followed
// by a key frame), type 2 frame (flags bit0 = key; u32 captureMs · one Annex B access unit), type 0 keep-alive.
// This PC checks every record and relays it to the dashboard's viewers: a new viewer gets the config at once and
// frames from the next key frame; a viewer that falls behind loses what is queued and resumes at the next key frame
// (config first), so nothing piles up for it.

const (
	camRecMax      = 4 << 20 // bytes of one record's payload; more drops the stream
	camViewerBytes = 6 << 20 // queued for one viewer before it skips to the next key frame
	camViewerRecs  = 90      // records queued for one viewer (3 s at 30 fps)
	camMaxViewers  = 4
	camMaxW        = 1920
	camMaxH        = 1080
	camMaxFPS      = 30
	camMaxKbps     = 8000

	camKeepAlive = 0
	camConfig    = 1
	camFrame     = 2
)

var errCamMalformed = errors.New("malformed camera stream")

// camConfigBody is the part of a config record this PC checks.
type camConfigBody struct {
	Codec    string `json:"codec"`
	W        int    `json:"w"`
	H        int    `json:"h"`
	FPS      int    `json:"fps"`
	Kbps     int    `json:"kbps"`
	Rotation int    `json:"rotation"`
	Facing   string `json:"facing"`
}

func (c camConfigBody) valid() bool {
	long, short := max(c.W, c.H), min(c.W, c.H)
	return strings.HasPrefix(c.Codec, "avc1.") && len(c.Codec) <= 32 && short >= 16 && long <= camMaxW && short <= camMaxH &&
		c.FPS >= 1 && c.FPS <= camMaxFPS && c.Kbps >= 1 && c.Kbps <= camMaxKbps &&
		(c.Rotation == 0 || c.Rotation == 90 || c.Rotation == 180 || c.Rotation == 270) &&
		(c.Facing == "" || c.Facing == "front" || c.Facing == "back")
}

// readCamRecord reads one record and returns it whole (header included) for relaying.
func readCamRecord(r io.Reader, sawConfig bool) (typ, flags byte, rec []byte, err error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	if hdr[0] != 'O' || hdr[1] != 'V' {
		return 0, 0, nil, errCamMalformed
	}
	n := binary.BigEndian.Uint32(hdr[4:])
	if n > camRecMax {
		return 0, 0, nil, errCamMalformed
	}
	typ, flags = hdr[2], hdr[3]
	rec = make([]byte, 8+int(n))
	copy(rec, hdr[:])
	if _, err := io.ReadFull(r, rec[8:]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return 0, 0, nil, err
	}
	payload := rec[8:]
	switch typ {
	case camKeepAlive:
		if n != 0 {
			return 0, 0, nil, errCamMalformed
		}
	case camConfig:
		var c camConfigBody
		if json.Unmarshal(payload, &c) != nil || !c.valid() {
			return 0, 0, nil, errCamMalformed
		}
	case camFrame:
		if !sawConfig || n < 5 {
			return 0, 0, nil, errCamMalformed
		}
	default:
		return 0, 0, nil, errCamMalformed
	}
	return typ, flags, rec, nil
}

type camViewer struct {
	q       [][]byte
	qBytes  int
	needKey bool
	cfgSeq  int // the config this viewer was sent (-1 = must be sent again)
	wake    chan struct{}
}

// camRelay is one phone's running camera stream and its viewers.
type camRelay struct {
	mu      sync.Mutex
	config  []byte // the latest config record
	cfgSeq  int
	viewers map[*camViewer]bool
	done    chan struct{}
	closed  bool
}

func newCamRelay() *camRelay {
	return &camRelay{viewers: map[*camViewer]bool{}, done: make(chan struct{})}
}

func (c *camRelay) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.done)
	}
}

func (v *camViewer) push(rec []byte) {
	v.q = append(v.q, rec)
	v.qBytes += len(rec)
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// join adds a viewer: the current config is queued at once, frames follow from the next key frame. nil = full.
func (c *camRelay) join() *camViewer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || len(c.viewers) >= camMaxViewers {
		return nil
	}
	v := &camViewer{needKey: true, cfgSeq: -1, wake: make(chan struct{}, 1)}
	if c.config != nil {
		v.push(c.config)
		v.cfgSeq = c.cfgSeq
	}
	c.viewers[v] = true
	return v
}

func (c *camRelay) leave(v *camViewer) {
	c.mu.Lock()
	delete(c.viewers, v)
	c.mu.Unlock()
}

// publish relays one checked record to every viewer.
func (c *camRelay) publish(typ, flags byte, rec []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch typ {
	case camConfig:
		c.config = rec
		c.cfgSeq++
		for v := range c.viewers {
			v.needKey = true // the config goes out right before the key frame that follows it
		}
	case camKeepAlive:
		for v := range c.viewers {
			if len(v.q) == 0 {
				v.push(rec)
			}
		}
	case camFrame:
		key := flags&1 != 0
		for v := range c.viewers {
			if v.needKey && !key {
				continue
			}
			need := len(rec)
			if v.cfgSeq != c.cfgSeq && c.config != nil {
				need += len(c.config)
			}
			if v.qBytes+need > camViewerBytes || len(v.q)+2 > camViewerRecs {
				// too slow: drop what it hasn't taken and wait for the next key frame (config again)
				v.q, v.qBytes, v.needKey, v.cfgSeq = nil, 0, true, -1
				if !key {
					continue
				}
			}
			if v.cfgSeq != c.cfgSeq && c.config != nil {
				v.push(c.config)
				v.cfgSeq = c.cfgSeq
			}
			v.needKey = false
			v.push(rec)
		}
	}
}

// take hands the viewer what is queued.
func (c *camRelay) take(v *camViewer) [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := v.q
	v.q, v.qBytes = nil, 0
	return q
}

func (h *linkHub) camera(phone string) *camRelay {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cams[phone]
}

// phoneCameraStream: POST /api/phone/link/camera?stream=… body application/x-orbit-video records, streamed.
func (s *Server) phoneCameraStream(w http.ResponseWriter, r *http.Request) {
	g, granted := s.takeStream(w, r, model.LinkCamera)
	if !granted {
		return
	}
	p := peerOf(r)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{})
	u := &uploadStop{rc: rc, cancel: cancel}
	relay := newCamRelay()
	h := s.plink()
	link := h.begin(p.DeviceID, model.LinkCamera, false, s.opt.Now(), u.stop)
	h.mu.Lock()
	old := h.cams[p.DeviceID]
	h.cams[p.DeviceID] = relay
	h.mu.Unlock()
	if old != nil {
		old.close()
	}
	logf("phone link: %s camera started", p.Name)
	if s.webcam().wants(p.DeviceID) {
		if err := s.webcamPhone(p.DeviceID); err != nil {
			h.stopLink(p.DeviceID, model.LinkCamera, err.Error()) // it was only for the webcam
		} else if !g.tick {
			s.webcamSaid(p)
		}
	}
	errc := make(chan error, 1)
	go func() {
		saw := false
		for u.arm() {
			typ, flags, rec, err := readCamRecord(r.Body, saw)
			if err != nil {
				errc <- err
				return
			}
			saw = saw || typ == camConfig
			relay.publish(typ, flags, rec)
		}
		errc <- nil
	}()
	var err error
	select {
	case <-ctx.Done():
		select { // the reader ends at once: its read deadline has passed
		case err = <-errc:
		case <-time.After(readerWait):
		}
	case err = <-errc:
	}
	cancel()
	relay.close()
	h.mu.Lock()
	if h.cams[p.DeviceID] == relay {
		delete(h.cams, p.DeviceID)
	}
	h.mu.Unlock()
	why := ""
	switch {
	case u.wasStopped():
	case errors.Is(err, errCamMalformed):
		why = "The phone's camera stream was malformed"
	case err != nil && !errors.Is(err, io.EOF):
		why = "The phone's camera stream stopped (" + nonEmpty(netErrWord(err), "connection lost") + ")"
	}
	h.end(p.DeviceID, model.LinkCamera, link, why)
	logf("phone link: %s camera ended", p.Name)
	if errors.Is(err, errCamMalformed) {
		w.Header().Set("Connection", "close")
		writeErr(w, http.StatusBadRequest, errCamMalformed.Error())
		return
	}
	if u.wasStopped() {
		w.Header().Set("Connection", "close")
	}
	ok(w)
}

// getDeviceCamera: GET /api/devices/{id}/camera → the phone's camera records as they arrive (local dashboard).
func (s *Server) getDeviceCamera(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	relay := s.plink().camera(d.ID)
	if relay == nil {
		writeErr(w, http.StatusNotFound, "no camera stream from "+d.Name)
		return
	}
	v := relay.join()
	if v == nil {
		writeErr(w, http.StatusTooManyRequests, "too many camera viewers")
		return
	}
	defer relay.leave(v)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	hdr := w.Header()
	hdr.Set("Content-Type", "application/x-orbit-video")
	hdr.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-relay.done:
			for _, rec := range relay.take(v) { // what was queued before it ended
				rc.SetWriteDeadline(time.Now().Add(linkWriteWait))
				if _, err := w.Write(rec); err != nil {
					return
				}
			}
			rc.Flush()
			return
		case <-v.wake:
		}
		for _, rec := range relay.take(v) {
			rc.SetWriteDeadline(time.Now().Add(linkWriteWait))
			if _, err := w.Write(rec); err != nil {
				return
			}
		}
		rc.Flush()
	}
}
