// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// fakePointer is both test PCs' pointer: what was set (0: its own size again), in order.
type fakePointer struct {
	mu  sync.Mutex
	set []int
}

func (f *fakePointer) add(n int) { f.mu.Lock(); f.set = append(f.set, n); f.mu.Unlock() }
func (f *fakePointer) count(n int) (c int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.set {
		if v == n {
			c++
		}
	}
	return c
}

func useFakePointer(t *testing.T, grace time.Duration) *fakePointer {
	t.Helper()
	f := &fakePointer{}
	oSet, oReset, oGrace := setPointerSize, resetPointerSize, sharePointerGrace
	setPointerSize = func(n int) error { f.add(n); return nil }
	resetPointerSize = func() error { f.add(0); return nil }
	sharePointerGrace = grace
	t.Cleanup(func() { setPointerSize, resetPointerSize, sharePointerGrace = oSet, oReset, oGrace })
	return f
}

func ptrNow(f *feat) int { return int(f.srv.smState().ptr.now.Load()) }

// Two Windows PCs: a size chosen on one holds on both, the newest choice counts whichever PC it was made on, a reset
// too, and a link that ends gives each PC its own size back.
func TestPointerSizeOnBothPCs(t *testing.T) {
	asWindows(t)
	fp := useFakePointer(t, 150*time.Millisecond)
	useShareHost(t, &fakeShareHost{}, nil)
	pair := func(f *feat, id string) {
		f.cfg.Update(func(c *config.Config) error {
			for i := range c.Devices {
				if c.Devices[i].ID == id {
					c.Devices[i].Kind, c.Devices[i].OS = "laptop", "windows"
				}
			}
			return nil
		})
		if !f.srv.shareAroundID(id) {
			t.Fatalf("%s isn't a Windows PC here", id)
		}
	}
	b := newShareFeat(t, &fakeScreen{})
	pair(b, "lap1")
	ts := inServer(t, b, "lap1")
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	p, _ := strconv.Atoi(port)
	a := newShareFeat(t, &fakeScreen{})
	pair(a, "lap1")
	a.srv.opt.Client = http.DefaultClient
	choose := func(f *feat, n int) {
		t.Helper()
		if _, err := f.cfg.Update(func(c *config.Config) error { f.srv.sharePointerSet(c, n); return nil }); err != nil {
			t.Fatal(err)
		}
		f.srv.sharePointerApply()
		f.srv.sharePointerTell()
	}
	both := func(n int) {
		t.Helper()
		waitUntil(t, func() bool {
			a.srv.sharePointerApply()
			b.srv.sharePointerApply()
			return ptrNow(a) == n && ptrNow(b) == n
		})
	}

	choose(a, 5) // nothing is connected: nothing changes
	if ptrNow(a) != 0 || fp.count(5) != 0 {
		t.Fatal("the pointer changed with no device connected")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := newPCLink(ctx, a.srv, model.Device{ID: "lap1", Name: "B", Host: host, Port: p})
	st := a.srv.smState()
	st.mu.Lock()
	st.links["lap1"] = l
	st.mu.Unlock()
	both(5) // said when the link came up
	choose(a, 7)
	both(7)
	choose(b, 3) // chosen on the other PC, later
	both(3)
	if n := a.srv.sharePointerChosen(); n != 3 {
		t.Fatalf("the page says %d", n)
	}
	choose(a, 0)
	both(0)
	choose(a, 9)
	both(9)

	l.close()
	both(0)
	if n := a.srv.sharePointerChosen(); n != 9 {
		t.Fatalf("the choice is gone with the link: %d", n)
	}

	// Quitting: nothing changes the pointer any more.
	a.srv.sharePointerEnd()
	a.srv.smState().ptr.phones.Store(true)
	a.srv.sharePointerApply()
	if ptrNow(a) != 0 {
		t.Fatal("changed after the end")
	}
}

// A PC that isn't allowed to control this one doesn't change its pointer, and nonsense is ignored.
func TestPointerSizeRefused(t *testing.T) {
	asWindows(t)
	useFakePointer(t, time.Minute)
	useShareHost(t, &fakeShareHost{}, nil)
	f := newShareFeat(t, &fakeScreen{})
	f.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			c.Devices[i].Kind, c.Devices[i].OS = "laptop", "windows"
		}
		return nil
	})
	d, _ := f.cfg.Get().Device("lap1")
	in := &shareInSession{s: f.srv, p: peerFor(d)}
	in.handle(shareLine{T: "ptr", N: 5, TS: 10})
	if n := f.srv.sharePointerChosen(); n != 0 {
		t.Fatalf("taken without the permission: %d", n)
	}
	in.granted.Store(true)
	for _, m := range []shareLine{{N: 16, TS: 10}, {N: -1, TS: 10}, {N: 5}} {
		m.T = "ptr"
		in.handle(m)
		if n := f.srv.sharePointerChosen(); n != 0 {
			t.Fatalf("took %+v", m)
		}
	}
	in.handle(shareLine{T: "ptr", N: 5, TS: 10})
	if n := f.srv.sharePointerChosen(); n != 5 {
		t.Fatalf("not taken: %d", n)
	}
}

func TestPointerSizeAPI(t *testing.T) {
	useFakePointer(t, time.Minute)
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	e.srv.smState()
	for body, want := range map[string]int{`{"pointer":16}`: 400, `{"pointer":-1}`: 400, `{"pointer":6}`: 200} {
		if w := e.req("PUT", "/api/sharemouse", local, "s", body); w.Code != want {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := e.req("GET", "/api/sharemouse", local, "s", ""); !strings.Contains(w.Body.String(), `"pointer":6`) {
		t.Fatal(w.Body)
	}
}

// A phone hears the size before the pointer shows, once per connection and on a change.
func TestPointerSizeOnPhones(t *testing.T) {
	useFakePointer(t, time.Minute)
	useShareHost(t, &fakeShareHost{}, nil)
	f := newShareFeat(t, &fakeScreen{})
	now := &f.srv.smState().ptr.now
	now.Store(5)

	// Through the app: the control stream.
	c := newCtrlConn("ph1", time.Now())
	c.pointerSize(5)
	c.pointerSize(5)
	c.pointer(0.5, 0.5, 0)
	c.pointerSize(0)
	var got []string
	for _, l := range c.q {
		got = append(got, string(l.b))
	}
	want := []string{`{"n":5,"t":"ps"}`, `{"t":"p","x":0.5000,"y":0.5000,"b":0}`, `{"n":0,"t":"ps"}`}
	if !slices.Equal(got, want) {
		t.Fatalf("stream %q", got)
	}

	// Over adb: the pointer socket.
	mine, theirs := net.Pipe()
	defer mine.Close()
	lines := make(chan string, 8)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := theirs.Read(buf)
			if n > 0 {
				lines <- strings.TrimSpace(string(buf[:n]))
			}
			if errors.Is(err, net.ErrClosed) || err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := newPhoneLink(f.srv, model.Device{ID: "ph1", Name: "Pixel"})
	defer l.close()
	l.setTile(sharemouse.Size{W: 432, H: 960})
	ps := &phoneSess{l: l, ctx: ctx, cancel: cancel, in: make(chan string, 64), kick: make(chan struct{}, 1), conn: mine}
	go ps.pointerLoop()
	next := func(want string) {
		t.Helper()
		select {
		case s := <-lines:
			if s != want {
				t.Fatalf("got %q, want %q", s, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %q", want)
		}
	}
	ps.point(0.5, 0.5, true, false)
	next("s 5")
	next("m 0.5000 0.5000")
	now.Store(0)
	ps.resize()
	next("s 0")
	next("m 0.5000 0.5000")
}

// Saving a size holds the settings while it waits for the pointer's state; nothing that holds the pointer's state may
// wait for the settings meanwhile, or Orbithread stops answering for good.
func TestPointerSizeSavedMeanwhile(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	useFakePointer(t, time.Second)
	f := newShareFeat(t, &fakeScreen{})
	saving, saved := make(chan struct{}), make(chan struct{})
	save := func() { // comes while sharePointerApply holds the pointer's state
		go func() {
			defer close(saved)
			f.cfg.Update(func(c *config.Config) error {
				close(saving)
				f.srv.sharePointerSet(c, 5)
				return nil
			})
		}()
		<-saving
	}
	var once sync.Once
	resetPointerSize = func() error { once.Do(save); return nil }
	p := &f.srv.smState().ptr
	p.mu.Lock()
	p.cleaned = false
	p.mu.Unlock()
	applied := make(chan struct{})
	go func() { f.srv.sharePointerApply(); close(applied) }()
	for _, c := range []chan struct{}{applied, saved} {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("stuck")
		}
	}
	if n := f.srv.sharePointerChosen(); n != 5 {
		t.Fatalf("size %d", n)
	}
}
