// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// This PC's webcam from elsewhere (PROTOCOL 29.8): a paired phone's camera, or the camera of another of the owner's PCs,
// becomes a camera call apps on this PC can pick. The records are those of the phone's camera (phonecam.go); the webcam
// is one more viewer of that stream: it decodes the pictures, turns them upright, fits them into 1280×720 and writes
// them into OBS Studio's virtual camera (platform.OpenWebcam), which works without OBS running. One device at a time:
// the newest wins.
//
//	phone:      POST /api/phone/link {"kind":"camera","webcam":true} with the "mic" permission, or this PC's dashboard
//	            asks for it (POST /api/devices/{id}/link {"kind":"camera","op":"start"|"webcam",…}, phonelink.go).
//	another PC: POST /api/pc/camera/ask (the "mic" permission) → {"stream","webcam"}, then POST /api/pc/camera?stream=…,
//	            body: camera records, streamed; its 200 {"ok"} comes at once (full duplex) and lasts as long as the
//	            webcam does (the sending side is webcam_send.go).

const (
	webcamW   = 1280
	webcamH   = 720
	webcamFPS = 30
	// The virtual camera takes a third of a second without a new picture for the end: the last one is shown again.
	webcamHold   = 100 * time.Millisecond
	webcamBadMax = 60              // pictures in a row that didn't decode: it won't get better
	webcamEnd    = 3 * time.Second // a webcam being replaced lets go within this
)

// The virtual camera and the decoder, as variables so tests can fake them.
var (
	webcamSupported = platform.WebcamSupported
	webcamReady     = platform.WebcamReady
	webcamOpen      = platform.OpenWebcam
	webcamDecoder   = platform.OpenH264Decoder
)

// webcamFeed is the device that is this PC's webcam now.
type webcamFeed struct {
	device string
	since  time.Time
	relay  *camRelay
	idle   func() // ends the source when nobody else watches it; nil = never
	cancel context.CancelFunc
	done   chan struct{}
}

type webcamState struct {
	start sync.Mutex // one change at a time

	mu   sync.Mutex
	cur  *webcamFeed
	last map[string]string // device → why it last stopped being the webcam ("" = on purpose)
	want map[string]bool   // phone → its next (or running) camera stream is the webcam
	said map[string]bool   // device → the person at this PC was told this run
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/pc/camera/ask", s.devSoft(auth.PermMic, s.pcCameraAsk))
		s.mux.Handle("POST /api/pc/camera", s.devSoft(auth.PermMic, s.pcCameraStream))
		s.cfg.Watch(s.webcamConfig)
	})
}

func (s *Server) webcam() *webcamState {
	st := &s.ext().webcam
	st.mu.Lock()
	if st.last == nil {
		st.last, st.want, st.said = map[string]string{}, map[string]bool{}, map[string]bool{}
	}
	st.mu.Unlock()
	return st
}

// webcamHint is what to install on pc, and what call apps then pick.
func webcamHint(pc string) string {
	return "Install OBS Studio on " + pc + " (free, obsproject.com), then pick “" + platform.WebcamName +
		"” as the camera in your call app. OBS doesn't have to run"
}

// webcamCapable: this PC can show another device's camera to its apps (409 with what to do otherwise).
func (s *Server) webcamCapable() *apiError {
	switch {
	case s.opt.Demo:
		return &apiError{http.StatusConflict, "demo mode"}
	case !webcamSupported():
		return &apiError{http.StatusConflict, s.cfg.Name() + " can't use another device's camera as its webcam (Windows only)"}
	case !webcamReady():
		return &apiError{http.StatusConflict, webcamHint(s.cfg.Name())}
	}
	return nil
}

// webcamInfo is what the dashboard and the phone show about this PC's webcam.
func (s *Server) webcamInfo() map[string]any {
	out := map[string]any{"supported": !s.opt.Demo && webcamSupported(), "ready": false, "name": platform.WebcamName}
	if out["supported"] == true {
		ready := webcamReady()
		if out["ready"] = ready; !ready {
			out["hint"] = webcamHint(s.cfg.Name())
		}
	}
	return out
}

// webcamOf: device is this PC's webcam now, or why it last stopped.
func (s *Server) webcamOf(device string) (on bool, why string) {
	st := s.webcam()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.cur != nil && st.cur.device == device, st.last[device]
}

func (st *webcamState) setWant(phone string, on bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if on {
		st.want[phone] = true
	} else {
		delete(st.want, phone)
	}
	delete(st.last, phone)
}

func (st *webcamState) wants(phone string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.want[phone]
}

// webcamStart makes relay, device's camera, this PC's webcam in place of the one before it. idle ends the source once
// it stops being the webcam and nobody watches it.
func (s *Server) webcamStart(device string, relay *camRelay, idle func()) error {
	st := s.webcam()
	st.start.Lock()
	defer st.start.Unlock()
	st.mu.Lock()
	old := st.cur
	st.mu.Unlock()
	if old != nil && old.relay == relay {
		return nil
	}
	s.webcamDrop(old, "")
	fail := func(err error) error {
		st.mu.Lock()
		st.last[device] = err.Error()
		st.mu.Unlock()
		return err
	}
	v := relay.join()
	if v == nil {
		return fail(errors.New("that camera isn't running, or too many are watching it"))
	}
	out, err := webcamOpen(webcamW, webcamH, webcamFPS)
	if err != nil {
		relay.leave(v)
		logf("webcam: %v", err)
		if errors.Is(err, platform.ErrWebcamBusy) {
			return fail(errors.New("OBS is using “" + platform.WebcamName + "” on " + s.cfg.Name() + ": stop its virtual camera first"))
		}
		return fail(errors.New("couldn't open “" + platform.WebcamName + "” on " + s.cfg.Name()))
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &webcamFeed{device: device, since: s.opt.Now(), relay: relay, idle: idle, cancel: cancel, done: make(chan struct{})}
	st.mu.Lock()
	st.cur = f
	delete(st.last, device)
	st.mu.Unlock()
	logf("webcam: started")
	go func() {
		defer close(f.done)
		why := webcamRun(ctx, relay, v, out)
		cancel()
		out.Close()
		relay.leave(v)
		st.mu.Lock()
		if st.cur == f {
			st.cur = nil
		}
		if why != "" {
			st.last[device] = why
		}
		st.mu.Unlock()
		logf("webcam: ended%s", map[bool]string{true: " (" + why + ")"}[why != ""])
		if f.idle != nil && !relay.watched() {
			f.idle()
		}
	}()
	return nil
}

// webcamDrop ends f (nil = nothing to do) and waits for the virtual camera to be free again.
func (s *Server) webcamDrop(f *webcamFeed, why string) {
	if f == nil {
		return
	}
	if why != "" {
		st := s.webcam()
		st.mu.Lock()
		st.last[f.device] = why
		st.mu.Unlock()
	}
	f.cancel()
	select {
	case <-f.done:
	case <-time.After(webcamEnd):
		logf("webcam: slow to let go")
	}
}

// webcamStop ends the webcam if it is device ("" = whichever) and reports whether it was.
func (s *Server) webcamStop(device, why string) bool {
	st := s.webcam()
	st.start.Lock()
	defer st.start.Unlock()
	st.mu.Lock()
	f := st.cur
	st.mu.Unlock()
	if f == nil || device != "" && f.device != device {
		return false
	}
	s.webcamDrop(f, why)
	return true
}

// StopWebcam ends the webcam (quit).
func (s *Server) StopWebcam() { s.webcamStop("", "") }

// webcamRun shows what relay brings until it ends or ctx does; why is set when this PC gave up.
func webcamRun(ctx context.Context, relay *camRelay, v *camViewer, out platform.WebcamOut) (why string) {
	var (
		dec     platform.VideoDecoder
		cfg     camConfigBody
		needKey = true
		bad     int
		buf     = make([]byte, webcamW*webcamH*3/2)
		shown   bool
		last    time.Time
	)
	closeDec := func() {
		if dec != nil {
			dec.Close()
			dec = nil
		}
		needKey = true
	}
	defer closeDec()
	show := func() bool {
		if err := out.Write(buf); err != nil {
			logf("webcam: write: %v", err)
			return false
		}
		shown, last = true, time.Now()
		return true
	}
	hold := time.NewTicker(webcamHold)
	defer hold.Stop()
	for {
		select {
		case <-ctx.Done():
			return ""
		case <-relay.done:
			return ""
		case <-hold.C:
			if shown && time.Since(last) >= webcamHold*9/10 && !show() {
				return "The virtual camera stopped"
			}
			continue
		case <-v.wake:
		}
		var pic *platform.Picture // the newest: when several came at once only the last is worth showing
		for _, rec := range relay.take(v) {
			payload := rec[8:]
			switch rec[2] {
			case camConfig:
				var c camConfigBody
				if json.Unmarshal(payload, &c) != nil {
					continue
				}
				if c.Codec != cfg.Codec || c.W != cfg.W || c.H != cfg.H {
					closeDec()
				}
				cfg = c
			case camFrame:
				key := rec[3]&1 != 0
				if needKey && !key {
					continue
				}
				if dec == nil {
					d, err := webcamDecoder(cfg.W, cfg.H, cfg.FPS)
					if err != nil {
						logf("webcam: decoder: %v", err)
						return "This PC couldn't open its video decoder"
					}
					dec = d
				}
				needKey = false
				p, err := dec.Decode(payload[4:], time.Duration(binary.BigEndian.Uint32(payload))*time.Millisecond)
				if err != nil {
					if bad++; bad == 1 || bad == webcamBadMax {
						logf("webcam: decode: %v", err)
					}
					if bad >= webcamBadMax {
						return "This PC couldn't decode that camera's video"
					}
					closeDec() // starts afresh at the next key frame
					continue
				}
				if p != nil {
					pic, bad = p, 0
				}
			}
		}
		if pic != nil && platform.FitNV12(buf, webcamW, webcamH, pic, cfg.Rotation) && !show() {
			return "The virtual camera stopped"
		}
	}
}

// watched reports whether anyone still takes the stream.
func (c *camRelay) watched() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.viewers) > 0
}

// ---- a phone's camera -------------------------------------------------------------------------------------------

// webcamPhone makes phone's running camera this PC's webcam. Its camera goes off once it no longer is and the dashboard
// doesn't show it either.
func (s *Server) webcamPhone(phone string) error {
	relay := s.plink().camera(phone)
	if relay == nil {
		return errors.New("the camera isn't running")
	}
	return s.webcamStart(phone, relay, func() {
		if s.plink().camera(phone) != relay {
			return // it ended (the phone may come back), or its next stream took its place
		}
		s.webcam().unwant(phone)
		s.plink().stopLink(phone, model.LinkCamera, "")
		s.send(withOrigin(s.newMsg(model.MsgMediaLink, phone, model.MediaLinkBody{Kind: model.LinkCamera, Op: "stop"}), model.OriginLocal))
	})
}

// unwant forgets that phone's next stream is the webcam, and keeps why the last one ended.
func (st *webcamState) unwant(phone string) {
	st.mu.Lock()
	delete(st.want, phone)
	st.mu.Unlock()
}

// webcamSaid tells the person at this PC, once per device and run, that it is the webcam (they didn't start it here).
func (s *Server) webcamSaid(p *auth.Peer) {
	st := s.webcam()
	st.mu.Lock()
	said := st.said[p.DeviceID]
	st.said[p.DeviceID] = true
	st.mu.Unlock()
	if !said {
		s.notify(platform.Note{Security: true, Device: p.Name, Title: "Is this PC's webcam",
			Text: "Apps here see its camera as “" + platform.WebcamName + "”."})
	}
}

// ---- another PC's camera ---------------------------------------------------------------------------------------

func webcamDetail(name string) string {
	return "Use " + name + "'s camera as a webcam on this PC (“" + platform.WebcamName + "”)"
}

// linkPCCamera is the grant kind of another PC's camera (not one of model.LinkKinds: phones never use it).
const linkPCCamera = "pccamera"

// pcCameraAsk: POST /api/pc/camera/ask → {"stream","webcam"}. Asking comes apart from the stream so a refusal is a plain
// answer: a request with an open-ended body gets none before the body ends.
func (s *Server) pcCameraAsk(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p == nil || p.Local || !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only another of your PCs sends its camera here")
		return
	}
	if aerr := s.webcamCapable(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if p.Can(auth.PermMic) == auth.Ask {
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(linkConsentWait))
	}
	if !s.permit(w, r, auth.PermMic, webcamDetail(cleanLabel(p.Name, 48))) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webcam": platform.WebcamName,
		"stream": s.plink().grant(p.DeviceID, linkPCCamera, false, false, false, s.opt.Now())})
}

// pcCameraStream: POST /api/pc/camera?stream=… body camera records → this PC's webcam, until either side ends it.
func (s *Server) pcCameraStream(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	rc := http.NewResponseController(w)
	if err := rc.EnableFullDuplex(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p == nil || p.Local || !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only another of your PCs sends its camera here")
		return
	}
	if _, ok := s.plink().useGrant(r.URL.Query().Get("stream"), p.DeviceID, linkPCCamera, s.opt.Now()); !ok {
		writeErr(w, http.StatusForbidden, "unknown or expired stream — ask with POST /api/pc/camera/ask first")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	u := &uploadStop{rc: rc, cancel: cancel}
	relay := newCamRelay()
	defer func() {
		u.finish() // the webcam's goroutine may still call stop: this connection has gone on to other requests by then
		relay.close()
	}()
	if err := s.webcamStart(p.DeviceID, relay, u.stop); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	rc.SetWriteDeadline(time.Time{})
	ok(w)
	rc.Flush()
	s.webcamSaid(p)
	logf("webcam: %s's camera", p.Name)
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
	case err = <-errc:
	case <-ctx.Done():
		select { // the reader ends at once: its read deadline has passed
		case err = <-errc:
		case <-time.After(readerWait):
		}
	}
	if err != nil && !errors.Is(err, io.EOF) && !u.wasStopped() {
		logf("webcam: %s's camera stopped: %v", p.Name, err)
	}
}

// webcamConfig ends the webcam when its device is unpaired or its permission for it is narrowed.
func (s *Server) webcamConfig(old, new config.Config) {
	for _, od := range old.Devices {
		nd, ok := new.Device(od.ID)
		if ok && (od.Perms[auth.PermMic] == nd.Perms[auth.PermMic] || nd.Perms[auth.PermMic] == auth.Allow) {
			continue
		}
		s.webcam().unwant(od.ID)
		if s.webcamStop(od.ID, "Stopped: "+od.Name+"'s permission changed") {
			logf("webcam: %s stopped (unpaired, or its permission changed)", od.Name)
		}
	}
}
