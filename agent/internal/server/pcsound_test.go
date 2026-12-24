// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

const soundPCIP = "100.64.1.20"

func tone10ms() []byte {
	var tone []byte
	for range 480 {
		tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
		tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
	}
	return tone
}

// Another of the owner's PCs gets what this PC plays; a phone doesn't on this route, and a PC whose sound plays
// here doesn't either (the two would feed each other).
func TestPCListenStream(t *testing.T) {
	e := newLinkEnv(t)
	tok := e.pair(t, "pc2", "pc", soundPCIP)
	get := func(token, ip string) *http.Request {
		r := httptest.NewRequest("GET", "http://100.64.0.1:47800/api/pc/listen?mute=1", nil)
		r.RemoteAddr = ip + ":50000"
		r.Header.Set("Authorization", "Bearer "+token)
		return r
	}
	if w := e.req("GET", "/api/pc/listen", phoneIP+":50000", e.tok, ""); w.Code != http.StatusForbidden {
		t.Fatalf("a phone on the PC route: %d", w.Code)
	}

	rec := &syncRec{hdr: http.Header{}}
	done := make(chan struct{})
	go func() {
		e.srv.Handler().ServeHTTP(rec, get(tok, soundPCIP))
		close(done)
	}()
	running := func() bool { _, on := e.srv.plink().running("pc2", linkPCListen); return on }
	waitUntil(t, func() bool { return running() && len(rec.bytes()) > 0 })
	if ct := rec.Header().Get("Content-Type"); ct != "audio/L16; rate=48000; channels=2" {
		t.Fatalf("content type %q", ct)
	}
	if got := e.srv.listeningNames(); len(got) != 0 {
		t.Fatalf("a PC playing this PC's sound is on the banner: %v", got)
	}
	e.lastLoop().onPCM(tone10ms())
	waitUntil(t, func() bool { return bytes.Contains(rec.bytes(), []byte{0x20, 0x4e, 0x20, 0x4e}) })

	// This PC is told to play that PC's sound: the stream the other way ends, and a new one is refused.
	if _, err := e.cfg.Update(func(c *config.Config) error { c.ShareMouse.Sound = []string{"pc2"}; return nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream still runs")
	}
	if n := len(rec.bytes()); n%1920 != 0 {
		t.Fatalf("%d bytes is not whole packets", n)
	}
	if w := e.req("GET", "/api/pc/listen", soundPCIP+":50000", tok, ""); w.Code != http.StatusConflict {
		t.Fatalf("both ways at once: %d", w.Code)
	}
}

// The listening side plays what arrives, whole frames only, and says how the stream ended.
func TestPCSoundPlay(t *testing.T) {
	e := newLinkEnv(t)
	status := http.StatusOK
	stop := make(chan struct{})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pc/listen" || r.URL.Query().Get("mute") != "1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "audio/L16; rate=48000; channels=2")
		w.WriteHeader(http.StatusOK)
		b := tone10ms()
		w.Write(b[:1001]) // a frame split between writes
		w.(http.Flusher).Flush()
		w.Write(b[1001:])
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer src.Close()
	host, port, _ := net.SplitHostPort(src.Listener.Addr().String())
	pn, _ := strconv.Atoi(port)
	dev := model.Device{ID: "pc2", Name: "Desk", Host: host, Port: pn, Online: true}
	e.srv.opt.Client = src.Client()

	type result struct {
		state  string
		played bool
	}
	res := make(chan result, 1)
	go func() {
		st, played := e.srv.pcSoundPlay(context.Background(), dev)
		res <- result{st, played}
	}()
	waitUntil(t, func() bool { p := e.lastPlayer(); return p != nil && len(p.bytes()) == 1920 })
	if !bytes.Equal(e.lastPlayer().bytes(), tone10ms()) {
		t.Fatal("what was played isn't what was sent")
	}
	close(stop)
	select {
	case r := <-res:
		if r.state != soundWaiting || !r.played {
			t.Fatalf("after the stream ended: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still playing after the stream ended")
	}
	for code, want := range map[int]string{http.StatusForbidden: soundRefused, http.StatusConflict: soundCant, http.StatusNotFound: soundUpdate, http.StatusBadGateway: soundOffline} {
		status = code
		if st, played := e.srv.pcSoundPlay(context.Background(), dev); st != want || played {
			t.Errorf("answer %d: %q, played %v; want %q", code, st, played, want)
		}
	}
}

func TestPCSoundFormat(t *testing.T) {
	if r, c := pcSoundFormat("audio/L16; rate=48000; channels=2"); r != 48000 || c != 2 {
		t.Errorf("%d, %d", r, c)
	}
	if r, c := pcSoundFormat("text/html"); r != 0 || c != 0 {
		t.Errorf("a page: %d, %d", r, c)
	}
}

// Choosing whose sound plays here is checked against the paired devices and saved, and Orbithread goes on answering.
func TestPCSoundChosen(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	e.srv.smState()
	done := make(chan string, 1)
	go func() {
		w := e.req("PUT", "/api/sharemouse", local, "s", `{"sound":["peer1","nobody","peer1"]}`)
		done <- fmt.Sprint(w.Code, e.cfg.Get().ShareMouse.Sound)
	}()
	select {
	case got := <-done:
		if got != "200 [peer1]" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stuck")
	}
}
