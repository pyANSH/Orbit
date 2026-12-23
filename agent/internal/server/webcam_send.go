// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// This PC's camera as the webcam of another of the owner's PCs (PROTOCOL 29.8; webcam.go is the other side). The person
// sits here and has a call running there. The dashboard here starts it:
//
//	POST   /api/devices/{id}/webcam {"camera"?} (local) → {"on","camera"}: asks that PC first (its person may have to
//	       allow it), then opens the camera, so its light never comes on for nothing.
//	GET    → {"on","camera","error","supported","cameras":[{"id","name"}]}
//	DELETE stops it.

const (
	cameraKbps    = 2500
	cameraMinKbps = 400
	cameraKey     = 2 * time.Second // a viewer that fell behind resumes at a key frame
	cameraRateDur = 2 * time.Second // how often the bit rate follows the connection
)

// The camera and the encoder, as variables so tests can fake them.
var (
	cameraSupported = platform.CameraSupported
	cameraList      = platform.Cameras
	cameraOpen      = platform.OpenCamera
	cameraEncoder   = platform.OpenH264
)

// cameraState holds this PC's outgoing camera: one at a time, there is one camera.
type cameraState struct {
	start sync.Mutex // one change at a time

	mu   sync.Mutex
	cur  *cameraLink
	last map[string]string // device id → why its last stream ended ("" = stopped on purpose)
}

type cameraLink struct {
	device  string
	name    string // the camera's name
	cancel  context.CancelFunc
	done    chan struct{}
	stopped bool // ended from here, not by an error
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/devices/{id}/webcam", s.localOnly(s.startCamera))
		s.mux.Handle("GET /api/devices/{id}/webcam", s.localOnly(s.cameraStatus))
		s.mux.Handle("DELETE /api/devices/{id}/webcam", s.localOnly(s.deleteCamera))
	})
}

func (s *Server) cameras() *cameraState {
	st := &s.ext().camera
	st.mu.Lock()
	if st.last == nil {
		st.last = map[string]string{}
	}
	st.mu.Unlock()
	return st
}

func (s *Server) startCamera(w http.ResponseWriter, r *http.Request) {
	dev, found := s.reg.Device(r.PathValue("id"))
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case dev.Source == "self" || !dev.Agent:
		writeErr(w, http.StatusBadRequest, "the camera goes to another PC running Orbithread")
		return
	case dev.Host == "":
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	}
	var in struct {
		Camera string `json:"camera"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if s.opt.Demo || s.opt.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"on": true, "camera": "Camera (demo)"})
		return
	}
	if !cameraSupported() {
		writeErr(w, http.StatusConflict, s.cfg.Name()+" can't send its camera (Windows only)")
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(linkConsentWait + 30*time.Second))
	name, aerr := s.cameraTo(dev, in.Camera)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"on": true, "camera": name})
}

// cameraTo makes this PC's camera ("" = the first) dev's webcam and returns the camera's name.
func (s *Server) cameraTo(dev model.Device, camera string) (string, *apiError) {
	st := s.cameras()
	st.start.Lock()
	defer st.start.Unlock()
	s.stopCamera("")
	st.mu.Lock()
	delete(st.last, dev.ID)
	st.mu.Unlock()

	stream, aerr := s.cameraAsk(dev)
	if aerr != nil {
		return "", aerr
	}
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/pc/camera", url.Values{"stream": {stream}}), pr)
	if err != nil {
		cancel()
		return "", &apiError{http.StatusBadGateway, err.Error()}
	}
	req.Header.Set("Content-Type", "application/x-orbit-video")
	timer := time.AfterFunc(proxyRequest, cancel) // until it answers
	resp, err := s.opt.Client.Do(req)
	if err != nil || !timer.Stop() {
		if err == nil {
			resp.Body.Close()
		}
		cancel()
		return "", &apiError{http.StatusBadGateway, "Couldn't reach " + dev.Name}
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		resp.Body.Close()
		cancel()
		return "", &apiError{resp.StatusCode, cmp.Or(e.Error, "the camera was refused")}
	}
	cam, err := cameraOpen(camera, webcamW, webcamH, webcamFPS)
	if err != nil {
		cancel()
		resp.Body.Close()
		logf("camera: %v", err)
		return "", &apiError{http.StatusConflict, "Couldn't open this PC's camera: " + err.Error()}
	}
	enc, err := cameraEncoder(platform.EncoderOptions{W: webcamW, H: webcamH, FPS: webcamFPS, Kbps: cameraKbps})
	if err != nil {
		cancel()
		resp.Body.Close()
		cam.Close()
		logf("camera: encoder: %v", err)
		return "", &apiError{http.StatusConflict, "This PC couldn't open its video encoder"}
	}
	link := &cameraLink{device: dev.ID, name: cmp.Or(cam.Name(), "Camera"), cancel: cancel, done: make(chan struct{})}
	st.mu.Lock()
	st.cur = link
	st.mu.Unlock()
	logf("camera: on, for another PC")
	why := make(chan string, 1)
	go func() {
		err := sendCamera(ctx, cam, enc, pw)
		pw.CloseWithError(cmp.Or(err, io.EOF))
		text := ""
		if err != nil && ctx.Err() == nil && !errors.Is(err, io.ErrClosedPipe) {
			text = "The camera stopped: " + err.Error()
		}
		why <- text
		cancel()
	}()
	go func() {
		io.Copy(io.Discard, resp.Body) // that PC ends its answer when it no longer uses the camera
		resp.Body.Close()
		cancel()
		pr.CloseWithError(io.ErrClosedPipe)
		cam.Close() // a wait for its next picture ends too
		text := <-why
		enc.Close()
		st.mu.Lock()
		if st.cur == link {
			st.cur = nil
		}
		if !link.stopped {
			st.last[dev.ID] = cmp.Or(text, dev.Name+" stopped using this PC's camera")
		}
		st.mu.Unlock()
		close(link.done)
		logf("camera: off")
	}()
	return link.name, nil
}

// cameraAsk asks dev whether this PC's camera may be its webcam, for as long as the person there takes to answer.
func (s *Server) cameraAsk(dev model.Device) (stream string, aerr *apiError) {
	ctx, cancel := context.WithTimeout(context.Background(), linkConsentWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/pc/camera/ask", nil), nil)
	if err != nil {
		return "", &apiError{http.StatusBadGateway, err.Error()}
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return "", &apiError{http.StatusBadGateway, "Couldn't reach " + dev.Name}
	}
	defer resp.Body.Close()
	var out struct {
		Stream string `json:"stream"`
		Error  string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out)
	switch resp.StatusCode {
	case http.StatusOK:
		return out.Stream, nil
	case http.StatusUnauthorized:
		return "", &apiError{http.StatusBadGateway, "this PC isn't paired with " + dev.Name + " — pair them first"}
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return "", &apiError{http.StatusNotImplemented, "Update Orbithread on " + dev.Name + " to use this PC's camera there"}
	}
	return "", &apiError{resp.StatusCode, cmp.Or(out.Error, "the camera was refused")}
}

// sendCamera writes cam's pictures to w as camera records until ctx ends or something fails. A slow connection makes
// Write wait: the camera keeps only its newest picture meanwhile, so nothing gets old, and the bit rate follows.
func sendCamera(ctx context.Context, cam platform.CameraIn, enc platform.VideoEncoder, w io.Writer) error {
	buf := make([]byte, webcamW*webcamH*3/2)
	began := time.Now()
	var key time.Time // the last key frame
	rate := cameraRate{kbps: cameraKbps}
	rateAt := began
	for ctx.Err() == nil {
		pic, err := cam.Next()
		if err != nil {
			return err
		}
		if !platform.FitNV12(buf, webcamW, webcamH, pic, 0) {
			return errors.New("it gave a picture of an unknown kind")
		}
		now := time.Now()
		want := key.IsZero() || now.Sub(key) >= cameraKey
		au, err := enc.Encode(buf, now.Sub(began), want)
		if err != nil {
			return err
		}
		if len(au) == 0 {
			continue
		}
		isKey := platform.IsKeyAU(au)
		if key.IsZero() {
			if !isKey {
				continue // nothing can be shown before the first key frame
			}
			cfg, _ := json.Marshal(camConfigBody{Codec: cmp.Or(platform.AVCCodec(au), "avc1.640028"), W: webcamW, H: webcamH,
				FPS: webcamFPS, Kbps: cameraKbps})
			if _, err := w.Write(cameraRecord(camConfig, 0, cfg)); err != nil {
				return err
			}
		}
		flags := byte(0)
		if isKey {
			flags, key = 1, now
		}
		var ms [4]byte
		binary.BigEndian.PutUint32(ms[:], uint32(now.Sub(began)/time.Millisecond))
		wrote := time.Now()
		if _, err := w.Write(cameraRecord(camFrame, flags, ms[:], au)); err != nil {
			return err
		}
		end := time.Now()
		rate.waited += end.Sub(wrote)
		if d := end.Sub(rateAt); d >= cameraRateDur {
			if kbps, changed := rate.next(d); changed {
				if err := enc.SetBitrate(kbps); err != nil {
					logf("camera: bit rate: %v", err)
				}
			}
			rateAt = end
		}
	}
	return ctx.Err()
}

// cameraRecord is one 20.6 record.
func cameraRecord(typ, flags byte, parts ...[]byte) []byte {
	payload := bytes.Join(parts, nil)
	rec := make([]byte, 8, 8+len(payload))
	rec[0], rec[1], rec[2], rec[3] = 'O', 'V', typ, flags
	binary.BigEndian.PutUint32(rec[4:], uint32(len(payload)))
	return append(rec, payload...)
}

// cameraRate follows the connection: writes that wait a good part of the time mean it carries less than is sent.
type cameraRate struct {
	kbps   int
	waited time.Duration // in Write since the last step
	calm   int           // steps in a row without waiting
}

// next is the bit rate after d more of streaming.
func (c *cameraRate) next(d time.Duration) (kbps int, changed bool) {
	old, share := c.kbps, float64(c.waited)/float64(d)
	c.waited = 0
	switch {
	case share > 0.25:
		c.kbps, c.calm = max(cameraMinKbps, c.kbps*7/10), 0
	case share > 0.05:
		c.calm = 0
	default:
		if c.calm++; c.calm >= 4 {
			c.kbps, c.calm = min(cameraKbps, c.kbps*12/10), 0
		}
	}
	return c.kbps, c.kbps != old
}

// stopCamera ends the camera stream to device id ("" = whichever) and waits briefly for the camera to close.
func (s *Server) stopCamera(id string) bool {
	st := s.cameras()
	st.mu.Lock()
	link := st.cur
	if link == nil || id != "" && link.device != id {
		st.mu.Unlock()
		return false
	}
	link.stopped = true
	st.mu.Unlock()
	link.cancel()
	select {
	case <-link.done:
	case <-time.After(5 * time.Second):
		logf("camera: slow to close")
	}
	return true
}

// StopCameras ends this PC's outgoing camera (quit).
func (s *Server) StopCameras() { s.stopCamera("") }

func (s *Server) deleteCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.stopCamera(id)
	st := s.cameras()
	st.mu.Lock()
	delete(st.last, id)
	st.mu.Unlock()
	ok(w)
}

func (s *Server) cameraStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st := s.cameras()
	st.mu.Lock()
	out := map[string]any{"on": false, "camera": "", "error": st.last[id]}
	if st.cur != nil && st.cur.device == id {
		out["on"], out["camera"] = true, st.cur.name
	}
	st.mu.Unlock()
	supported := !s.opt.Demo && cameraSupported()
	out["supported"] = supported
	if supported && r.URL.Query().Get("list") == "1" { // opening the menu, not every poll
		list, err := cameraList()
		if err != nil {
			logf("camera: list: %v", err)
		}
		if list == nil {
			list = []platform.CameraInfo{}
		}
		out["cameras"] = list
	}
	writeJSON(w, http.StatusOK, out)
}
