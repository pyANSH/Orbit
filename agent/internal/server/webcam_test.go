// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// fakeWebcam is the virtual camera: it keeps the brightness in the middle of the last picture.
type fakeWebcam struct {
	mu     sync.Mutex
	mid    byte
	n      int
	closed bool
}

func (f *fakeWebcam) Write(b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(b) != webcamW*webcamH*3/2 {
		return errors.New("wrong size")
	}
	f.mid = b[webcamW*webcamH/2+webcamW/2]
	f.n++
	return nil
}
func (f *fakeWebcam) Close() { f.mu.Lock(); f.closed = true; f.mu.Unlock() }
func (f *fakeWebcam) state() (mid byte, n int, closed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mid, f.n, f.closed
}

func grey(w, h int, y byte) *platform.Picture {
	p := &platform.Picture{W: w, H: h, Stride: w, UV: w * h, Pix: make([]byte, w*h*3/2)}
	for i := range p.Pix {
		p.Pix[i] = 128
		if i < w*h {
			p.Pix[i] = y
		}
	}
	return p
}

// fakeDecoder shows a picture as bright as the access unit's last byte; 0xEE doesn't decode.
type fakeDecoder struct{ w, h int }

func (d fakeDecoder) Decode(au []byte, _ time.Duration) (*platform.Picture, error) {
	if au[len(au)-1] == 0xEE {
		return nil, errors.New("broken")
	}
	return grey(d.w, d.h, au[len(au)-1]), nil
}
func (fakeDecoder) Close() {}

type webcamEnv struct {
	*linkEnv
	mu   sync.Mutex
	outs []*fakeWebcam
	err  error // what opening the virtual camera says
}

func newWebcamEnv(t *testing.T) *webcamEnv {
	t.Helper()
	e := &webcamEnv{linkEnv: newLinkEnv(t)}
	oldS, oldR, oldO, oldD := webcamSupported, webcamReady, webcamOpen, webcamDecoder
	webcamSupported = func() bool { return true }
	webcamReady = func() bool { return true }
	webcamOpen = func(w, h, fps int) (platform.WebcamOut, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.err != nil {
			return nil, e.err
		}
		f := &fakeWebcam{}
		e.outs = append(e.outs, f)
		return f, nil
	}
	webcamDecoder = func(w, h, fps int) (platform.VideoDecoder, error) { return fakeDecoder{w, h}, nil }
	t.Cleanup(func() {
		e.srv.StopPhoneLinks()
		e.srv.StopWebcam()
		webcamSupported, webcamReady, webcamOpen, webcamDecoder = oldS, oldR, oldO, oldD
	})
	return e
}

func (e *webcamEnv) out() *fakeWebcam {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.outs) == 0 {
		return &fakeWebcam{}
	}
	return e.outs[len(e.outs)-1]
}

func (e *webcamEnv) shows(y byte) func() bool {
	return func() bool { mid, n, closed := e.out().state(); return n > 0 && !closed && mid == y }
}

func (e *webcamEnv) closed() bool { _, _, c := e.out().state(); return c }

type webcamStatus struct {
	Webcam struct {
		Supported, Ready bool
		Name, Hint       string
	}
	Links map[string]struct {
		On, Waiting, Webcam bool
		Error               string
	}
}

func (e *webcamEnv) status() (st webcamStatus) {
	json.Unmarshal(e.req("GET", "/api/devices/ph1/link", local, "session", "").Body.Bytes(), &st)
	return st
}

func (e *webcamEnv) dash(t *testing.T, body string, want int) string {
	t.Helper()
	w := e.req("POST", "/api/devices/ph1/link", local, "session", body)
	if w.Code != want {
		t.Fatalf("%s: %d %s, want %d", body, w.Code, w.Body, want)
	}
	return errText(w)
}

// The dashboard makes a phone's camera this PC's webcam: the picture reaches the virtual camera, is shown again while
// nothing new comes, survives a picture that doesn't decode, and the phone's camera goes off with the webcam.
func TestWebcamFromPhone(t *testing.T) {
	e := newWebcamEnv(t)
	e.dash(t, `{"kind":"camera","op":"start","webcam":true}`, 200)
	msgs := e.mediaLinks(t)
	if len(msgs) != 1 || !msgs[0].Webcam {
		t.Fatalf("msgs %+v", msgs)
	}
	pw, done := e.startUpload("/api/phone/link/camera?stream=" + e.grant(t, "camera", msgs[0].Ticket, false))
	pw.Write(camRec(camConfig, 0, []byte(camCfg)))
	pw.Write(camFrameRec(true, 100, 1))
	waitUntil(t, e.shows(100))
	_, n, _ := e.out().state()
	waitUntil(t, func() bool { _, m, _ := e.out().state(); return m > n+1 }) // held
	if st := e.status(); !st.Links["camera"].On || !st.Links["camera"].Webcam || !st.Webcam.Ready || st.Webcam.Name != platform.WebcamName {
		t.Fatalf("status %+v", st)
	}
	pw.Write(camFrameRec(false, 110, 1))
	waitUntil(t, e.shows(110))
	pw.Write(camFrameRec(false, 0xEE, 1))
	pw.Write(camFrameRec(false, 120, 1)) // nothing to build on: skipped
	pw.Write(camFrameRec(true, 130, 1))
	waitUntil(t, e.shows(130))

	e.dash(t, `{"kind":"camera","op":"webcam"}`, 400)
	e.dash(t, `{"kind":"camera","op":"webcam","on":false}`, 200)
	if w := <-done; w.Code != 200 {
		t.Fatalf("upload: %d", w.Code)
	}
	if !e.closed() {
		t.Fatal("the virtual camera is still open")
	}
	if m := e.mediaLinks(t); len(m) != 1 || m[0].Op != "stop" || m[0].Kind != "camera" {
		t.Fatalf("the phone wasn't told: %+v", m)
	}
	if st := e.status(); st.Links["camera"].On || st.Links["camera"].Webcam || st.Links["camera"].Error != "" {
		t.Fatalf("after off: %+v", st)
	}
}

// A camera the dashboard shows becomes the webcam and stops being it without going off.
func TestWebcamOfWatchedCamera(t *testing.T) {
	e := newWebcamEnv(t)
	e.dash(t, `{"kind":"camera","op":"start"}`, 200)
	pw, done := e.startUpload("/api/phone/link/camera?stream=" + e.grant(t, "camera", e.mediaLinks(t)[0].Ticket, false))
	pw.Write(camRec(camConfig, 0, []byte(camCfg)))
	pw.Write(camRec(camKeepAlive, 0, nil))
	relay := e.srv.plink().camera("ph1")
	v := relay.join() // the dashboard's viewer
	if e.status().Links["camera"].Webcam {
		t.Fatal("watching alone made it the webcam")
	}
	e.dash(t, `{"kind":"camera","op":"webcam","on":true}`, 200)
	pw.Write(camFrameRec(true, 90, 1))
	waitUntil(t, e.shows(90))
	e.dash(t, `{"kind":"camera","op":"webcam","on":false}`, 200)
	if !e.closed() || !e.running("camera") {
		t.Fatalf("closed %v, camera running %v", e.closed(), e.running("camera"))
	}
	relay.leave(v)
	pw.Close()
	<-done
}

// The phone starts it itself: with the "mic" permission, only as a webcam. Its next stream (the network came back) is
// the webcam again, and narrowing the permission ends it.
func TestWebcamPhoneStarts(t *testing.T) {
	e := newWebcamEnv(t)
	ask := func(body string, want int) (stream string) {
		t.Helper()
		w := e.phone("POST", "/api/phone/link", body)
		if w.Code != want {
			t.Fatalf("%s: %d %s, want %d", body, w.Code, w.Body, want)
		}
		var out struct{ Stream, Webcam string }
		json.Unmarshal(w.Body.Bytes(), &out)
		if want == 200 && out.Webcam != platform.WebcamName {
			t.Fatalf("answer %s", w.Body)
		}
		return out.Stream
	}
	e.setPerm("ph1", auth.PermMic, auth.Deny)
	ask(`{"kind":"camera","webcam":true}`, 403)
	e.setPerm("ph1", auth.PermMic, auth.Allow)
	ask(`{"kind":"camera"}`, 403)
	webcamReady = func() bool { return false }
	if w := e.phone("POST", "/api/phone/link", `{"kind":"camera","webcam":true}`); w.Code != 409 || !strings.Contains(errText(w), "OBS Studio") {
		t.Fatalf("no virtual camera: %d %s", w.Code, w.Body)
	}
	if msg := e.dash(t, `{"kind":"camera","op":"start","webcam":true}`, 409); !strings.Contains(msg, "OBS Studio") {
		t.Fatalf("hint %q", msg)
	}
	if st := e.status(); st.Webcam.Ready || !strings.Contains(st.Webcam.Hint, "obsproject.com") {
		t.Fatalf("status %+v", st.Webcam)
	}
	webcamReady = func() bool { return true }

	first, firstDone := e.startUpload("/api/phone/link/camera?stream=" + ask(`{"kind":"camera","webcam":true}`, 200))
	first.Write(camRec(camConfig, 0, []byte(camCfg)))
	first.Write(camFrameRec(true, 60, 1))
	waitUntil(t, e.shows(60))
	pw, done := e.startUpload("/api/phone/link/camera?stream=" + ask(`{"kind":"camera","webcam":true}`, 200))
	pw.Write(camRec(camConfig, 0, []byte(camCfg)))
	pw.Write(camFrameRec(true, 70, 1))
	waitUntil(t, e.shows(70))
	first.Close()
	<-firstDone
	if m := e.mediaLinks(t); len(m) != 0 {
		t.Fatalf("the replaced stream told the phone to stop: %+v", m)
	}
	e.setPerm("ph1", auth.PermMic, auth.Ask)
	<-done
	if !e.closed() || !strings.Contains(e.status().Links["camera"].Error, "permission changed") {
		t.Fatalf("permission narrowed: closed %v, %+v", e.closed(), e.status().Links["camera"])
	}
}

// OBS has the virtual camera: the phone's camera goes off again and the dashboard says why.
func TestWebcamBusy(t *testing.T) {
	e := newWebcamEnv(t)
	e.err = platform.ErrWebcamBusy
	e.dash(t, `{"kind":"camera","op":"start","webcam":true}`, 200)
	_, done := e.startUpload("/api/phone/link/camera?stream=" + e.grant(t, "camera", e.mediaLinks(t)[0].Ticket, false))
	<-done
	if st := e.status(); st.Links["camera"].On || !strings.Contains(st.Links["camera"].Error, "OBS is using") {
		t.Fatalf("status %+v", st.Links["camera"])
	}
}

// ---- another PC's camera ----------------------------------------------------------------------------------------

// fakeCamera gives a picture every 5 ms until it is closed.
type fakeCamera struct {
	once sync.Once
	done chan struct{}
	y    byte
}

func (c *fakeCamera) Name() string          { return "Laptop camera" }
func (c *fakeCamera) Size() (w, h, fps int) { return 640, 360, 30 }
func (c *fakeCamera) Close()                { c.once.Do(func() { close(c.done) }) }
func (c *fakeCamera) Next() (*platform.Picture, error) {
	select {
	case <-c.done:
		return nil, errors.New("the camera stopped")
	case <-time.After(5 * time.Millisecond):
		return grey(640, 360, c.y), nil
	}
}

// fakeCamEncoder's access units end with the picture's brightness in the middle.
type fakeCamEncoder struct{}

func (fakeCamEncoder) Encode(b []byte, _ time.Duration, key bool) ([]byte, error) {
	y := b[webcamW*webcamH/2+webcamW/2]
	if key {
		return []byte{0, 0, 0, 1, 0x67, 0x42, 0xE0, 0x1F, 0, 0, 0, 1, 0x68, 0xCE, 0, 0, 0, 1, 0x65, 0x88, y}, nil
	}
	return []byte{0, 0, 0, 1, 0x41, 0x9A, y}, nil
}
func (fakeCamEncoder) SetBitrate(int) error       { return nil }
func (fakeCamEncoder) Info() platform.EncoderInfo { return platform.EncoderInfo{} }
func (fakeCamEncoder) Close()                     {}

func TestWebcamFromPC(t *testing.T) {
	e := newWebcamEnv(t)
	tok := e.pair(t, "pc2", "pc", soundPCIP)
	oldS, oldO, oldE := cameraSupported, cameraOpen, cameraEncoder
	var cam *fakeCamera
	opened := 0
	cameraSupported = func() bool { return true }
	cameraOpen = func(id string, w, h, fps int) (platform.CameraIn, error) {
		if id == "taken" {
			return nil, errors.New("another app is using the camera")
		}
		opened++
		cam = &fakeCamera{done: make(chan struct{}), y: 150}
		return cam, nil
	}
	cameraEncoder = func(platform.EncoderOptions) (platform.VideoEncoder, error) { return fakeCamEncoder{}, nil }
	t.Cleanup(func() {
		e.srv.StopCameras()
		cameraSupported, cameraOpen, cameraEncoder = oldS, oldO, oldE
	})
	// The PC with the call, reached over a real connection as pc2. This server also plays the laptop.
	desk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr, r.Host = soundPCIP+":50000", "100.64.0.1:47800"
		r.Header.Set("Authorization", "Bearer "+tok)
		e.srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(desk.Close)
	host, port, _ := net.SplitHostPort(desk.Listener.Addr().String())
	pn, _ := strconv.Atoi(port)
	dev := model.Device{ID: "desk", Name: "Desk", Host: host, Port: pn, Online: true, Agent: true}
	e.srv.opt.Client = desk.Client()
	status := func() (st struct {
		On            bool
		Camera, Error string
	}) {
		json.Unmarshal(e.req("GET", "/api/devices/desk/webcam", local, "session", "").Body.Bytes(), &st)
		return st
	}

	if w := e.phone("POST", "/api/pc/camera/ask", ""); w.Code != 403 {
		t.Fatalf("a phone on the PC route: %d", w.Code)
	}
	e.setPerm("pc2", auth.PermMic, auth.Ask) // nobody allows it
	if _, aerr := e.srv.cameraTo(dev, ""); aerr == nil || aerr.code != 403 || opened != 0 {
		t.Fatalf("refused: %+v, camera opened %d times", aerr, opened)
	}
	e.setPerm("pc2", auth.PermMic, auth.Allow)
	if _, aerr := e.srv.cameraTo(dev, "taken"); aerr == nil || !strings.Contains(aerr.msg, "another app") {
		t.Fatalf("camera taken: %+v", aerr)
	}
	name, aerr := e.srv.cameraTo(dev, "")
	if aerr != nil || name != "Laptop camera" {
		t.Fatalf("%q %+v", name, aerr)
	}
	waitUntil(t, e.shows(150))
	if st := status(); !st.On || st.Camera != "Laptop camera" || st.Error != "" {
		t.Fatalf("status %+v", st)
	}

	// stopped here
	if w := e.req("DELETE", "/api/devices/desk/webcam", local, "session", ""); w.Code != 200 {
		t.Fatalf("stop: %d", w.Code)
	}
	waitUntil(t, e.closed)
	if st := status(); st.On || st.Error != "" {
		t.Fatalf("after stop: %+v", st)
	}

	// a phone takes over: the laptop's camera closes and the laptop says why
	if _, aerr := e.srv.cameraTo(dev, ""); aerr != nil {
		t.Fatal(aerr.msg)
	}
	waitUntil(t, e.shows(150))
	laptop := e.out()
	e.dash(t, `{"kind":"camera","op":"start","webcam":true}`, 200)
	pw, done := e.startUpload("/api/phone/link/camera?stream=" + e.grant(t, "camera", e.mediaLinks(t)[0].Ticket, false))
	pw.Write(camRec(camConfig, 0, []byte(camCfg)))
	pw.Write(camFrameRec(true, 40, 1))
	waitUntil(t, e.shows(40))
	waitUntil(t, func() bool { return !status().On })
	if _, _, closed := laptop.state(); !closed || !strings.Contains(status().Error, "Desk stopped using") {
		t.Fatalf("taken over: closed %v, %+v", closed, status())
	}
	select {
	case <-cam.done:
	default:
		t.Fatal("the laptop's camera is still on")
	}
	pw.Close()
	<-done

	// unpaired: over at once
	if _, aerr := e.srv.cameraTo(dev, ""); aerr != nil {
		t.Fatal(aerr.msg)
	}
	waitUntil(t, e.shows(150))
	e.cfg.Update(func(c *config.Config) error {
		c.Devices = c.Devices[:0]
		return nil
	})
	waitUntil(t, func() bool { return e.closed() && !status().On })
}

func TestCameraRate(t *testing.T) {
	r := cameraRate{kbps: cameraKbps}
	r.waited = time.Second
	if k, changed := r.next(2 * time.Second); !changed || k != cameraKbps*7/10 {
		t.Fatalf("slow: %d", k)
	}
	for range 20 {
		r.waited = 2 * time.Second
		r.next(2 * time.Second)
	}
	if r.kbps != cameraMinKbps {
		t.Fatalf("floor: %d", r.kbps)
	}
	for i := range 4 {
		if _, changed := r.next(2 * time.Second); changed != (i == 3) {
			t.Fatalf("step %d changed %v", i, changed)
		}
	}
	for range 100 {
		r.next(2 * time.Second)
	}
	if r.kbps != cameraKbps {
		t.Fatalf("ceiling: %d", r.kbps)
	}
}
