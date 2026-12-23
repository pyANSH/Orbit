// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// A PC this one sent a wake packet to is told so over the mouse link, and turns its screen on: at once when the
// link stands, on a link that comes up soon after, not for an older Orbit, and not long after the packet.
func TestWokenPCTurnsItsScreenOn(t *testing.T) {
	var woke atomic.Int32
	oWake := wakeDisplay
	wakeDisplay = func() error { woke.Add(1); return nil }
	t.Cleanup(func() { wakeDisplay = oWake })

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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.srv.watchShareMouse(ctx)
	st := a.srv.smState()
	waitUntil(t, func() bool {
		a.srv.shareKick()
		st.mu.Lock()
		defer st.mu.Unlock()
		l, _ := st.links["lap1"].(*pcLink)
		return l != nil && l.state() == "ready"
	})
	st.mu.Lock()
	l := st.links["lap1"].(*pcLink)
	st.mu.Unlock()

	// No packet was sent: a link says nothing.
	a.srv.shareWokeTell(l)
	time.Sleep(80 * time.Millisecond)
	if n := woke.Load(); n != 0 {
		t.Fatalf("a PC nobody woke turned its screen on %d times", n)
	}

	// The packet goes out with the link standing: the PC is told at once.
	a.srv.shareWoke("lap1")
	waitUntil(t, func() bool { return woke.Load() == 1 })

	// The link that comes up next says it again (the first may have been a dead one); heard twice, done once.
	a.srv.shareWokeTell(l)
	time.Sleep(80 * time.Millisecond)
	if n := woke.Load(); n != 1 {
		t.Fatalf("two lines in a moment turned the screen on %d times, want once", n)
	}
	b.srv.wokeSt().mu.Lock()
	b.srv.wokeSt().heard = time.Time{}
	b.srv.wokeSt().mu.Unlock()
	a.srv.shareWokeTell(l)
	waitUntil(t, func() bool { return woke.Load() == 2 })

	// An older Orbit doesn't understand the line: it isn't sent.
	b.srv.wokeSt().mu.Lock()
	b.srv.wokeSt().heard = time.Time{}
	b.srv.wokeSt().mu.Unlock()
	l.peerV.Store(shareHelloBright)
	a.srv.shareWokeTell(l)
	time.Sleep(80 * time.Millisecond)
	if n := woke.Load(); n != 2 {
		t.Fatalf("a PC with an older Orbithread was sent the line (%d)", n)
	}
	l.peerV.Store(shareHelloWoke)

	// Long after the packet: a link that comes up has nothing to do with it.
	w := a.srv.wokeSt()
	w.mu.Lock()
	w.at["lap1"] = time.Now().Add(-wokeFor - time.Second)
	w.mu.Unlock()
	a.srv.shareWokeTell(l)
	time.Sleep(80 * time.Millisecond)
	if n := woke.Load(); n != 2 {
		t.Fatalf("a link long after the packet turned the screen on (%d)", n)
	}
}
