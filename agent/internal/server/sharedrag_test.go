// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// dragFakes replaces the operating system's part of a drag for one test.
type dragFakes struct {
	mu      sync.Mutex
	seq     int
	files   []string
	cancels int
	can     bool
	window  uintptr
	begun   [][]string // the paths of each ShareDragBegin
	before  []string   // what was injected before the first one
	drag    *platform.ShareDrag
	screen  *fakeScreen
}

func useDragFakes(t *testing.T, screen *fakeScreen) *dragFakes {
	t.Helper()
	d := &dragFakes{seq: 5, can: true, window: 77, screen: screen}
	oSeq, oFiles, oCancel, oCan, oBegin, oWin, oSleep := shareDragSeq, shareDragFiles, shareDragCancel, shareDragCan, shareDragBegin, shareWindowAt, shareDragSleep
	oDir, oSet := clipDir, setClipFiles
	stage := t.TempDir()
	shareDragSeq = func() int { d.mu.Lock(); defer d.mu.Unlock(); return d.seq }
	shareDragFiles = func() []string { d.mu.Lock(); defer d.mu.Unlock(); return d.files }
	shareDragCancel = func() { d.mu.Lock(); d.cancels++; d.mu.Unlock() }
	shareDragCan = func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.can }
	shareWindowAt = func(x, y int) uintptr { d.mu.Lock(); defer d.mu.Unlock(); return d.window }
	shareDragSleep = func(time.Duration) {}
	shareDragBegin = func(paths []string) (*platform.ShareDrag, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.begun == nil {
			d.before = kinds(d.screen.all())
		}
		d.begun = append(d.begun, paths)
		d.drag = &platform.ShareDrag{Armed: make(chan struct{}), Done: make(chan struct{})}
		close(d.drag.Armed)
		return d.drag, nil
	}
	clipDir = func() string { return stage }
	setClipFiles = func([]string) error { return nil }
	t.Cleanup(func() {
		shareDragSeq, shareDragFiles, shareDragCancel, shareDragCan, shareDragBegin, shareWindowAt, shareDragSleep = oSeq, oFiles, oCancel, oCan, oBegin, oWin, oSleep
		clipDir, setClipFiles = oDir, oSet
	})
	return d
}

// The counter of the drag pasteboard moving while a button is held is a drag; what it held before is not.
func TestShareDragWatch(t *testing.T) {
	d := useDragFakes(t, &fakeScreen{})
	d.files = []string{"/tmp/old.txt"} // the last drag's files are still on the pasteboard
	var w shareDragWatch
	now := time.Now()
	if got := w.sample(false, true, now); got != nil {
		t.Fatalf("no button: %v", got)
	}
	if got := w.sample(true, true, now.Add(10*time.Millisecond)); got != nil {
		t.Fatalf("a held button and an old drag's files: %v", got)
	}
	d.mu.Lock()
	d.seq, d.files = 6, []string{"/tmp/new.txt"}
	d.mu.Unlock()
	if got := w.sample(true, false, now.Add(20*time.Millisecond)); got != nil {
		t.Fatalf("away from every side: %v", got)
	}
	if got := w.sample(true, true, now.Add(30*time.Millisecond)); !slices.Equal(got, d.files) {
		t.Fatalf("a drag of files: %v", got)
	}
	// Let go and pressed again at once: that drag is over, although the idle reading isn't due yet.
	w.sample(false, true, now.Add(40*time.Millisecond))
	if got := w.sample(true, true, now.Add(50*time.Millisecond)); got != nil {
		t.Fatalf("the next press still drags: %v", got)
	}
}

// dragPeerServer is PC f as another PC (id) reaches it: the mouse link and the files that follow the mouse.
func dragPeerServer(t *testing.T, f *feat, id string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, _ := f.cfg.Get().Device(id)
		r = r.WithContext(auth.WithPeer(r.Context(), peerFor(d)))
		switch r.URL.Path {
		case "/api/sharemouse/in":
			f.srv.shareIn(w, r)
		case "/api/sharemouse/files/file":
			f.srv.shareFileIn(w, r)
		case "/api/sharemouse/files/put":
			f.srv.shareFilesPut(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

// Files dragged against the side that leads to the other PC: the mouse crosses with the button held, the drag ends
// here, the files follow, and over there the button is pressed on them only once they arrived.
func TestShareDragCrossesWithFiles(t *testing.T) {
	fsB := &fakeScreen{}
	fakes := useDragFakes(t, fsB)
	h := &fakeShareHost{}
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	b := newShareFeat(t, fsB)
	b.srv.setPerm("lap1", auth.PermClipboard, auth.Allow)
	b.cfg.Update(func(c *config.Config) error { c.ShareMouse.Clipboard = true; return nil })
	u := dragPeerServer(t, b, "lap1").URL
	bURL.Store(&u)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.On, c.ShareMouse.Clipboard = true, true
		c.ShareMouse.Places = []config.SharePlace{{ID: "lap1", Screen: 0, Edge: "top", At: 200}}
		return nil
	})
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

	// A plain held button at the side stays here.
	h.mu.Lock()
	h.pos, h.buttons = sharemouse.Point{X: 220, Y: 0}, true
	h.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	if ph, _ := st.m.Where(); ph != sharemouse.Home {
		t.Fatal("crossed with a held button that drags nothing")
	}
	// The drag starts (the counter moves) with a file and a folder.
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("alpha"), 0o600)
	os.MkdirAll(filepath.Join(src, "dir"), 0o700)
	os.WriteFile(filepath.Join(src, "dir", "b.txt"), []byte("beta"), 0o600)
	fakes.mu.Lock()
	fakes.seq, fakes.files = 6, []string{filepath.Join(src, "a.txt"), filepath.Join(src, "dir")}
	fakes.mu.Unlock()
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })
	waitUntil(t, func() bool { return slices.Contains(kinds(fsB.all()), "down:left") })
	fakes.mu.Lock()
	cancels, begun, before, drag := fakes.cancels, fakes.begun, fakes.before, fakes.drag
	fakes.mu.Unlock()
	if cancels != 1 {
		t.Errorf("the drag was ended here %d times, want once", cancels)
	}
	if slices.Contains(before, "down:left") {
		t.Fatalf("the button was pressed over there before the files arrived: %v", before)
	}
	if len(begun) != 1 || len(begun[0]) != 2 || filepath.Base(begun[0][0]) != "a.txt" || filepath.Base(begun[0][1]) != "dir" {
		t.Fatalf("dragged over there: %q", begun)
	}
	if got, _ := os.ReadFile(filepath.Join(begun[0][1], "b.txt")); string(got) != "beta" {
		t.Errorf("dir/b.txt arrived as %q", got)
	}
	// The hand moves on and lets go: the button comes up over there, once.
	now := time.Now()
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: 3, DY: -5}, false, now)
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1, Up: true}, false, now)
	waitUntil(t, func() bool { return slices.Contains(kinds(fsB.all()), "up:left") })
	got := kinds(fsB.all())
	if n := strings.Count(strings.Join(got, " "), "down:left"); n != 1 {
		t.Fatalf("%d presses over there: %v", n, got)
	}
	drag.Dropped = true
	close(drag.Done)
}

// The receiving PC by itself: the button that came up before the files arrived, a click meanwhile, a PC that can't
// hold a drag, and the mouse leaving with the files still under it.
func TestShareDragTake(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	fs := &fakeScreen{}
	fakes := useDragFakes(t, fs)
	f := newShareFeat(t, fs)
	ts := inServer(t, f, "lap1")
	d, _ := f.cfg.Get().Device("lap1")
	peer := peerFor(d)
	enter := func(c *inClient, drag bool) {
		t.Helper()
		c.send(t, shareLine{T: "enter", Drag: drag})
		if m := c.next(t); m.T != "in" {
			t.Fatalf("enter %+v", m)
		}
	}
	synced := func(c *inClient) {
		t.Helper()
		c.send(t, shareLine{T: "ping", N: 1})
		c.next(t)
	}
	paths := []string{"/stage/a.txt"}

	c := dialIn(t, ts.URL)
	if hello := c.next(t); hello.V < shareHelloDrag {
		t.Fatalf("hello %+v", hello)
	}
	if f.srv.shareDragTake(peer, paths) {
		t.Fatal("files taken as a drag with no mouse here")
	}
	// The button comes up at (10, 12) before the files arrive: the drop is played there.
	enter(c, true)
	c.send(t, shareLine{T: "pos", X: 4, Y: 4, B: 1})
	c.send(t, shareLine{T: "pos", X: 10, Y: 12})
	c.send(t, shareLine{T: "pos", X: 40, Y: 30})
	synced(c)
	if got := kinds(fs.all()); slices.Contains(got, "down:left") || slices.Contains(got, "up:left") {
		t.Fatalf("the waiting button was pressed: %v", got)
	}
	n := len(fs.all())
	go func() { time.Sleep(50 * time.Millisecond); fakes.mu.Lock(); close(fakes.drag.Done); fakes.mu.Unlock() }()
	if !f.srv.shareDragTake(peer, paths) {
		t.Fatal("the late drop wasn't played")
	}
	if got, want := kinds(fs.all()[n:]), []string{"move", "down:left", "move", "move", "move", "up:left"}; !slices.Equal(got, want) {
		t.Fatalf("the late drop: %v, want %v", got, want)
	}
	fs.mu.Lock()
	first := fs.inputs[n][0]
	fs.mu.Unlock()
	if first.X < 0.15 || first.X > 0.18 { // 10 of the 64 px wide first monitor
		t.Errorf("the drop went to %v", first)
	}
	if f.srv.shareDragTake(peer, paths) {
		t.Fatal("a second batch was dragged with nothing waiting")
	}
	c.send(t, shareLine{T: "leave"})
	synced(c)

	// Another window lies there by the time the files arrive: the clipboard takes them.
	enter(c, true)
	c.send(t, shareLine{T: "pos", X: 4, Y: 4, B: 1})
	c.send(t, shareLine{T: "pos", X: 10, Y: 12})
	synced(c)
	fakes.mu.Lock()
	fakes.window = 78
	fakes.mu.Unlock()
	if f.srv.shareDragTake(peer, paths) {
		t.Fatal("dropped on another window")
	}
	c.send(t, shareLine{T: "leave"})
	synced(c)

	// The person clicks on while the files are on their way: the click works, the files aren't dropped under it.
	enter(c, true)
	c.send(t, shareLine{T: "pos", X: 4, Y: 4, B: 1})
	c.send(t, shareLine{T: "pos", X: 10, Y: 12})
	n = len(fs.all())
	c.send(t, shareLine{T: "pos", X: 10, Y: 12, B: 1})
	synced(c)
	if got := kinds(fs.all()[n:]); !slices.Contains(got, "down:left") {
		t.Fatalf("the next click didn't work: %v", got)
	}
	if f.srv.shareDragTake(peer, paths) {
		t.Fatal("dropped under a click")
	}
	c.send(t, shareLine{T: "leave"})
	synced(c)

	// Held all the way: pressed on the files when they arrive. The mouse leaving with them presses Esc first.
	enter(c, true)
	c.send(t, shareLine{T: "pos", X: 4, Y: 4, B: 1})
	synced(c)
	n = len(fs.all())
	if !f.srv.shareDragTake(peer, paths) {
		t.Fatal("the files weren't put under the held button")
	}
	if got := kinds(fs.all()[n:]); !slices.Equal(got, []string{"down:left"}) {
		t.Fatalf("under the held button: %v", got)
	}
	n = len(fs.all())
	c.send(t, shareLine{T: "leave"})
	synced(c)
	if got, want := kinds(fs.all()[n:]), []string{"vk:27", "vk:27:up", "up:left"}; !slices.Equal(got, want) {
		t.Fatalf("leaving with the files: %v, want %v", got, want)
	}

	// A PC that can't hold a drag: the button still waits, and the files go to the clipboard.
	fakes.mu.Lock()
	fakes.can = false
	fakes.mu.Unlock()
	enter(c, true)
	c.send(t, shareLine{T: "pos", X: 4, Y: 4, B: 1})
	synced(c)
	if f.srv.shareDragTake(peer, paths) {
		t.Fatal("a drag on a PC that can't hold one")
	}
}

// probeFakes replaces the look under the pointer for a drag of files (Windows' drop window).
type probeFakes struct {
	mu      sync.Mutex
	at      [][2]int
	probes  []*platform.ShareDropProbe
	here    [][]string // ShareDragHere's paths
	hereErr error
}

func useProbeFakes(t *testing.T) *probeFakes {
	t.Helper()
	p := &probeFakes{}
	oProbe, oHere := shareDropProbe, shareDragHere
	shareDropProbe = func(x, y int) (*platform.ShareDropProbe, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		pr := &platform.ShareDropProbe{Files: make(chan []string, 1), Done: make(chan struct{})}
		p.at, p.probes = append(p.at, [2]int{x, y}), append(p.probes, pr)
		return pr, nil
	}
	shareDragHere = func(paths []string) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.here = append(p.here, paths)
		return p.hereErr
	}
	t.Cleanup(func() { shareDropProbe, shareDragHere = oProbe, oHere })
	return p
}

func (p *probeFakes) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.probes) }

func (p *probeFakes) last() *platform.ShareDropProbe {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.probes[len(p.probes)-1]
}

// nextOf reads lines until one of type typ.
func (c *inClient) nextOf(t *testing.T, typ string) shareLine {
	t.Helper()
	for range 20 {
		if m := c.next(t); m.T == typ {
			return m
		}
	}
	t.Fatalf("no %q line", typ)
	return shareLine{}
}

// The way back, on the PC the mouse is on: the left button held at a side looks for a drag of files there once,
// says what it found, says so again when the button comes up, and a "leave" with "drag" ends the drag here with Esc.
func TestShareDragOutAtTheSide(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	fs := &fakeScreen{}
	useDragFakes(t, fs)
	pf := useProbeFakes(t)
	f := newShareFeat(t, fs)
	ts := inServer(t, f, "lap1")
	c := dialIn(t, ts.URL)
	c.next(t) // hello
	enter := func(v int) {
		t.Helper()
		c.send(t, shareLine{T: "enter", V: v})
		c.nextOf(t, "in")
	}
	synced := func() {
		t.Helper()
		c.send(t, shareLine{T: "ping", N: 1})
		c.nextOf(t, "pong")
	}

	// A PC that takes no files back: nothing is looked for.
	enter(0)
	c.send(t, shareLine{T: "pos", X: 0, Y: 20, B: 1})
	synced()
	if pf.count() != 0 {
		t.Fatal("looked for files for a PC that takes none back")
	}
	c.send(t, shareLine{T: "leave"})
	synced()

	enter(shareHelloDragBack)
	for _, p := range [][2]int{{30, 20}, {0, 20}, {0, 21}} { // held in the middle: nothing; at the left side; still: once
		c.send(t, shareLine{T: "pos", X: p[0], Y: p[1], B: 1})
		synced() // (positions waiting together are merged into the newest)
	}
	if pf.count() != 1 || pf.at[0] != [2]int{0, 20} {
		t.Fatalf("looked %d times, at %v", pf.count(), pf.at)
	}
	pf.last().Files <- []string{`C:\Users\me\a.png`}
	if m := c.nextOf(t, "drag"); !m.OK {
		t.Fatalf("the drag wasn't told: %+v", m)
	}
	n := len(fs.all())
	c.send(t, shareLine{T: "leave", Drag: true})
	synced()
	if got := kinds(fs.all()[n:]); len(got) < 3 || got[0] != "vk:27" || got[1] != "vk:27:up" || got[len(got)-1] != "up:left" {
		t.Fatalf("going back with the files: %v, want Esc, then the button up", got)
	}

	// Found, then let go here: the other PC hears the drag is over, and leaving is a plain leave.
	enter(shareHelloDragBack)
	c.send(t, shareLine{T: "pos", X: 95, Y: 10, B: 1})
	synced()
	waitUntil(t, func() bool { return pf.count() == 2 })
	pf.last().Files <- []string{`C:\a.png`}
	c.nextOf(t, "drag")
	c.send(t, shareLine{T: "pos", X: 90, Y: 10})
	if m := c.nextOf(t, "drag"); m.OK {
		t.Fatalf("letting go said %+v", m)
	}
	n = len(fs.all())
	c.send(t, shareLine{T: "leave", Drag: true})
	synced()
	if got := kinds(fs.all()[n:]); slices.Contains(got, "vk:27") {
		t.Fatalf("Esc after the drag was let go: %v", got)
	}

	// Nothing found: no word, and a new press at the side looks again.
	enter(shareHelloDragBack)
	c.send(t, shareLine{T: "pos", X: 0, Y: 5, B: 1})
	synced()
	waitUntil(t, func() bool { return pf.count() == 3 })
	close(pf.last().Done)
	c.send(t, shareLine{T: "pos", X: 10, Y: 5})
	synced()
	c.send(t, shareLine{T: "pos", X: 0, Y: 5, B: 1})
	synced()
	waitUntil(t, func() bool { return pf.count() == 4 })
}

// The way back, on the PC the mouse belongs to: files sent after its mouse came home holding them are held under
// its pointer, once, from that PC only; a drag that can't start leaves them to the clipboard.
func TestShareDragHome(t *testing.T) {
	pf := useProbeFakes(t)
	f := newShareFeat(t, &fakeScreen{})
	lap := &auth.Peer{DeviceID: "lap1", Name: "Laptop"}
	paths := []string{"/stage/a.png"}
	if f.srv.shareDragHome(lap, paths) {
		t.Fatal("held files nobody brought")
	}
	f.srv.shareDragBackWait("lap1")
	if f.srv.shareDragHome(&auth.Peer{DeviceID: "other"}, paths) {
		t.Fatal("held files from another PC")
	}
	if !f.srv.shareDragHome(lap, paths) || len(pf.here) != 1 || pf.here[0][0] != paths[0] {
		t.Fatalf("the files weren't held: %v", pf.here)
	}
	if f.srv.shareDragHome(lap, paths) {
		t.Fatal("a second batch was held")
	}
	f.srv.shareDragBackWait("lap1")
	pf.hereErr = platform.ErrUnsupported
	if f.srv.shareDragHome(lap, paths) {
		t.Fatal("a drag that couldn't start said yes")
	}
}

// The way back through the watcher's own targets: files dragged on the other PC against the side that leads home
// bring the mouse home with the button held. That PC ends its drag with Esc and this one waits for the files.
func TestShareDragComesHomeWithFiles(t *testing.T) {
	fsB := &fakeScreen{}
	useDragFakes(t, fsB)
	pf := useProbeFakes(t)
	h := &fakeShareHost{}
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	b := newShareFeat(t, fsB)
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
	st.mu.Lock()
	link := st.links["lap1"].(*pcLink)
	st.mu.Unlock()
	defer link.clipOut.Wait()

	// The mouse goes over with no button held, the folder is pressed there and dragged down to the side.
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 220, Y: 0}
	h.mu.Unlock()
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })
	now := time.Now()
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DY: -60}, false, now)
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1}, false, now)
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DY: 200}, false, now)
	waitUntil(t, func() bool { return pf.count() == 1 })
	if ph, _ := st.m.Where(); ph != sharemouse.Away {
		t.Fatal("came home with a held button nobody said drags files")
	}
	pf.last().Files <- []string{`C:\Users\me\New folder`}

	// Told that the button drags files, pushing on through the side brings the mouse home.
	waitUntil(t, func() bool {
		h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DY: 20}, false, time.Now())
		ph, _ := st.m.Where()
		return ph == sharemouse.Home
	})
	waitUntil(t, func() bool { return slices.Contains(kinds(fsB.all()), "vk:27") })
	if v, ok := shareDragBack.Load(a.srv); !ok || v.(shareBackWait).dev != "lap1" {
		t.Fatalf("this PC doesn't wait for the files: %v", v)
	}
}
