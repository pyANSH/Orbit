// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// steadyCamera gives 30 grey pictures a second, as bright as y says at that moment.
type steadyCamera struct {
	once sync.Once
	done chan struct{}
	tick *time.Ticker
	y    *atomic.Int32
}

func (c *steadyCamera) Name() string          { return "Probe camera" }
func (c *steadyCamera) Size() (w, h, fps int) { return 1280, 720, 30 }
func (c *steadyCamera) Close()                { c.once.Do(func() { close(c.done) }) }
func (c *steadyCamera) Next() (*platform.Picture, error) {
	select {
	case <-c.done:
		return nil, os.ErrClosed
	case <-c.tick.C:
		return grey(1280, 720, byte(c.y.Load())), nil
	}
}

// seenWebcam is the real virtual camera and notes what is written to it.
type seenWebcam struct {
	platform.WebcamOut
	fakeWebcam
}

func (s *seenWebcam) Write(b []byte) error {
	s.fakeWebcam.Write(b)
	return s.WebcamOut.Write(b)
}
func (s *seenWebcam) Close() { s.fakeWebcam.Close(); s.WebcamOut.Close() }

// ORBIT_PROBE=webcam: another PC's camera through the real encoder, a real connection, the real decoder and the real
// virtual camera (OBS Studio installed, not running its camera). Only the camera itself is made up.
func TestProbeWebcamFromPC(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "webcam" {
		t.Skip("ORBIT_PROBE=webcam")
	}
	realOpen, realDecoder := webcamOpen, webcamDecoder
	e := newWebcamEnv(t)
	var out atomic.Pointer[seenWebcam]
	webcamDecoder = realDecoder
	webcamOpen = func(w, h, fps int) (platform.WebcamOut, error) {
		o, err := realOpen(w, h, fps)
		if err != nil {
			return nil, err
		}
		s := &seenWebcam{WebcamOut: o}
		out.Store(s)
		return s, nil
	}
	oldO := cameraOpen
	var y atomic.Int32
	y.Store(60)
	cameraOpen = func(string, int, int, int) (platform.CameraIn, error) {
		return &steadyCamera{done: make(chan struct{}), tick: time.NewTicker(time.Second / 30), y: &y}, nil
	}
	t.Cleanup(func() { e.srv.StopCameras(); cameraOpen = oldO })

	tok := e.pair(t, "pc2", "pc", soundPCIP)
	e.setPerm("pc2", auth.PermMic, auth.Allow)
	desk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr, r.Host = soundPCIP+":50000", "100.64.0.1:47800"
		r.Header.Set("Authorization", "Bearer "+tok)
		e.srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(desk.Close)
	host, port, _ := net.SplitHostPort(desk.Listener.Addr().String())
	pn, _ := strconv.Atoi(port)
	e.srv.opt.Client = desk.Client()
	began := time.Now()
	if _, aerr := e.srv.cameraTo(model.Device{ID: "desk", Name: "Desk", Host: host, Port: pn, Online: true, Agent: true}, ""); aerr != nil {
		t.Fatal(aerr.msg)
	}
	near := func(want int32) bool {
		o := out.Load()
		if o == nil {
			return false
		}
		mid, n, _ := o.state()
		return n > 0 && int32(mid) > want-8 && int32(mid) < want+8
	}
	wait := func(want int32) time.Duration {
		t.Helper()
		from := time.Now()
		for !near(want) {
			if time.Since(from) > 10*time.Second {
				t.Fatalf("no picture of brightness %d", want)
			}
			time.Sleep(time.Millisecond)
		}
		return time.Since(from)
	}
	wait(60)
	t.Logf("first picture after %v", time.Since(began).Round(time.Millisecond))
	time.Sleep(time.Second)
	_, before, _ := out.Load().state()
	from := time.Now()
	var late []time.Duration
	for i := range 10 {
		want := int32(180 - 120*(i%2))
		y.Store(want)
		late = append(late, wait(want).Round(time.Millisecond))
		time.Sleep(307 * time.Millisecond)
	}
	_, after, _ := out.Load().state()
	rate := float64(after-before) / time.Since(from).Seconds()
	slices.Sort(late)
	t.Logf("camera to webcam: %v; %.1f pictures a second", late, rate)
	if late[len(late)/2] > 250*time.Millisecond || rate < 25 {
		t.Error("too slow for a call")
	}
	e.srv.StopCameras()
	waitUntil(t, func() bool { _, _, closed := out.Load().state(); return closed })
}
