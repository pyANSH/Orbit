// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// The volume keys change the other PC's sound as it plays here, only while the mouse is there and that sound plays
// here; the PC the mouse is on shows the level, and the level is kept.
func TestVolumeKeysFollowTheMouse(t *testing.T) {
	var mu sync.Mutex
	var shown []string
	oShow, oWait := volumeShow, volumeSaveWait
	volumeShow = func(level float64, muted bool) {
		mu.Lock()
		defer mu.Unlock()
		shown = append(shown, strconv.Itoa(int(math.Round(level*100)))+map[bool]string{true: " muted"}[muted])
	}
	volumeSaveWait = 20 * time.Millisecond
	t.Cleanup(func() { volumeShow, volumeSaveWait = oShow, oWait })
	saw := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), shown...) }

	h := &fakeShareHost{}
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	b := newShareFeat(t, &fakeScreen{})
	u := dragPeerServer(t, b, "lap1").URL
	bURL.Store(&u)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.On = true
		c.ShareMouse.Places = []config.SharePlace{{ID: "lap1", Screen: 0, Edge: "top", At: 200}}
		return nil
	})
	setSound := func(state string) { h := a.srv.pcSound(); h.mu.Lock(); h.state["lap1"] = state; h.mu.Unlock() }
	setSound(soundPlaying) // as if the stream from lap1 played

	// The mouse here: the system's keys.
	if a.srv.volumeKey(-1) {
		t.Fatal("a press with the mouse here was taken")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 800, Y: 600}
	h.mu.Unlock()
	go a.srv.watchShareMouse(ctx)
	st := a.srv.smState()
	waitUntil(t, func() bool {
		a.srv.shareKick()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.running && len(st.current) == 1
	})
	waitUntil(t, func() bool { l, _ := st.links["lap1"].(*pcLink); return l != nil && l.state() == "ready" })
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 220, Y: 0}
	h.mu.Unlock()
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })

	for range 4 {
		if !a.srv.volumeKey(-1) {
			t.Fatal("a press with the mouse on the other PC was left to the system")
		}
	}
	if g := a.srv.pcVolGain("lap1"); math.Abs(g-0.75*0.75) > 1e-9 {
		t.Fatalf("gain %v after four steps down", g)
	}
	waitUntil(t, func() bool { s := saw(); return len(s) == 4 && s[3] == "75" })
	a.srv.volumeKey(0)
	if a.srv.pcVolGain("lap1") != 0 {
		t.Fatal("mute let sound through")
	}
	waitUntil(t, func() bool { s := saw(); return len(s) == 5 && s[4] == "75 muted" })
	a.srv.volumeKey(1) // a step unmutes
	waitUntil(t, func() bool { l, ok := a.cfg.Get().ShareMouse.SoundVol["lap1"]; return ok && l == 13.0/16 })

	// That PC's sound not playing here: the system's keys.
	setSound(soundWaiting)
	if a.srv.volumeKey(1) {
		t.Fatal("a press was taken while that PC's sound doesn't play here")
	}
}

func TestVolApplyRamps(t *testing.T) {
	b := make([]byte, 8)
	for i := range 4 {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(10000)))
	}
	last := 1.0
	volApply(b, &last, 0)
	got := []int16{}
	for i := range 4 {
		got = append(got, int16(binary.LittleEndian.Uint16(b[2*i:])))
	}
	if got[0] != 7500 || got[3] != 0 || last != 0 {
		t.Fatalf("ramp %v, last %v", got, last)
	}
	volApply(b, &last, 0)
	if int16(binary.LittleEndian.Uint16(b)) != 0 {
		t.Fatal("muted samples came through")
	}
}
