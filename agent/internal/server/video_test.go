// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/platform"
)

// ---- pure parts --------------------------------------------------------------------------------------------

func TestRateCtl(t *testing.T) {
	t0 := time.Unix(1000, 0)
	r := newRateCtl(8000, true, t0)
	if r.kbps != autoStart || r.max != 12000 || r.congested(t0) {
		t.Fatalf("start: %+v", r)
	}
	// Before any ack nothing is held back; a viewer that never acks (an older one) isn't waited for.
	for i := range 10 {
		r.sentFrame(uint32(i*16), t0.Add(time.Duration(i)*16*time.Millisecond), 1000)
	}
	if r.congested(t0.Add(time.Second)) || r.inflight != 10000 {
		t.Fatal("held back before the first ack")
	}
	// Acks: latency, best, frames dropped up to the acked one.
	r.ack(48, t0.Add(48*time.Millisecond+30*time.Millisecond))
	if !r.acked || r.lat != 30*time.Millisecond || r.best() != 30*time.Millisecond || len(r.sent) != 6 || r.sent[0].ms != 64 || r.inflight != 6000 {
		t.Fatalf("after ack: lat %v best %v sent %d inflight %d", r.lat, r.best(), len(r.sent), r.inflight)
	}
	if r.congested(t0.Add(64*time.Millisecond + 110*time.Millisecond)) { // 110 ms < 2 × 30 + 50 ms … and < 120 ms
		t.Fatal("congested within the limit")
	}
	now := t0.Add(64*time.Millisecond + 130*time.Millisecond) // the oldest out (64 ms) is 130 ms old
	if !r.congested(now) {
		t.Fatal("not congested with an overdue frame")
	}
	// A path stalled for long is still waited for (it used to be taken for a viewer that stopped acking).
	if !r.congested(now.Add(10 * time.Second)) {
		t.Fatal("gave up on a stalled path")
	}
	// Too many bytes out holds back too: 3000 kbps × (30 + 60 ms) = 33750 B.
	r.ack(144, now)
	r.sentFrame(200, now, 40000)
	if r.flight() != 33750 || !r.congested(now) {
		t.Fatalf("flight %d, inflight %d", r.flight(), r.inflight)
	}
	// Cuts follow what the path delivered; calm raises 20 % up to max.
	r2 := newRateCtl(8000, true, t0)
	r2.deliv = 2000
	r2.late = true
	if !r2.tick(t0.Add(time.Millisecond)) || r2.kbps != 1700 {
		t.Fatalf("cut to delivered: %d", r2.kbps)
	}
	r2.late = true
	if r2.tick(t0.Add(100 * time.Millisecond)) { // one cut per 500 ms
		t.Fatal("cut twice")
	}
	for i := range 20 {
		r2.tick(t0.Add(time.Duration(i+1) * calmRaise))
	}
	if r2.kbps != 12000 {
		t.Fatalf("raise: %d", r2.kbps)
	}
	// Wrap-around: ms past 2^32; a fixed rate never changes.
	w := newRateCtl(1000, false, t0)
	w.sentFrame(0xFFFFFFF0, t0, 10)
	w.sentFrame(0x10, t0.Add(32*time.Millisecond), 10)
	w.ack(0x10, t0.Add(50*time.Millisecond))
	w.late = true
	if len(w.sent) != 0 || w.inflight != 0 || w.tick(t0) {
		t.Fatalf("wrap: %d left; fixed rate changed", len(w.sent))
	}
}

// TestRateCtlRelay runs the controller against a simulated relayed path (the R ↔ Z case: ~35 ms each way plus up to
// 60 ms jitter, 4 → 1.5 → 3 Mbit/s, a 2.5 s stall) with an encoder that overshoots 1–3× while scrolling and sends a
// big key frame now and then. The delay must stay even: no multi-second pile-up, quick recovery after the stall.
func TestRateCtlRelay(t *testing.T) {
	t0 := time.Unix(0, 0)
	r := newRateCtl(12000, true, t0)
	rng := rand.New(rand.NewPCG(7, 9))
	type pkt struct {
		ms      uint32
		at      time.Time
		bytes   int
		done    time.Time // last byte received (the viewer acks then)
		ackBack time.Time
	}
	var queue []*pkt // on the link, in order
	var lats []struct {
		at  time.Duration
		lat time.Duration
	}
	linkFree := t0
	bw := func(at time.Duration) float64 { // bytes per ms
		switch {
		case at >= 22*time.Second && at < 24500*time.Millisecond:
			return 0
		case at < 10*time.Second:
			return 4000.0 / 8
		case at < 20*time.Second:
			return 1500.0 / 8
		}
		return 3000.0 / 8
	}
	var next time.Time
	for ms := 0; ms < 32000; ms++ {
		now := t0.Add(time.Duration(ms) * time.Millisecond)
		// deliver acks that came back by now
		for len(queue) > 0 && !queue[0].ackBack.IsZero() && !queue[0].ackBack.After(now) {
			p := queue[0]
			queue = queue[1:]
			r.ack(p.ms, now)
			lats = append(lats, struct{ at, lat time.Duration }{p.at.Sub(t0), p.done.Sub(p.at)})
		}
		// the link carries bytes in order
		if b := bw(now.Sub(t0)); b > 0 && !linkFree.After(now) {
			for _, p := range queue {
				if p.done.IsZero() {
					p.bytes -= int(b)
					if p.bytes <= 0 {
						p.done = now.Add(35*time.Millisecond + time.Duration(rng.IntN(30))*time.Millisecond)
						p.ackBack = p.done.Add(35*time.Millisecond + time.Duration(rng.IntN(30))*time.Millisecond)
					}
					break
				}
			}
		}
		cong := r.congested(now)
		r.tick(now)
		if cong || now.Before(next) {
			continue
		}
		next = now.Add(time.Second / 60)
		size := r.kbps * 1000 / 8 / 60 * (100 + rng.IntN(200)) / 100 // scrolling: 1–3× the budget
		if ms%8000 < 17 {
			size = 80000 // a key frame
		}
		r.sentFrame(uint32(ms), now, size)
		queue = append(queue, &pkt{ms: uint32(ms), at: now, bytes: size})
	}
	worst := func(from, to time.Duration) (w time.Duration, n int) {
		for _, l := range lats {
			if key := l.at % (8 * time.Second); key < 700*time.Millisecond { // a key frame and what queued behind it
				continue
			}
			if l.at >= from && l.at < to {
				w, n = max(w, l.lat), n+1
			}
		}
		return
	}
	for _, c := range []struct {
		from, to time.Duration
		max      time.Duration
	}{
		{2 * time.Second, 10 * time.Second, 300 * time.Millisecond},
		{12 * time.Second, 20 * time.Second, 300 * time.Millisecond}, // after the drop to 1.5 Mbit/s
		{26 * time.Second, 31 * time.Second, 200 * time.Millisecond}, // after the stall
	} {
		w, n := worst(c.from, c.to)
		t.Logf("%v–%v: %d frames, worst delay %v, kbps now %d", c.from, c.to, n, w, r.kbps)
		if n < 60 || w > c.max {
			t.Errorf("%v–%v: %d frames, worst delay %v (want ≤ %v)", c.from, c.to, n, w, c.max)
		}
	}
}

func TestEncSize(t *testing.T) {
	for _, c := range []struct {
		w, h      int
		scale     float64
		maxPixels int
		ww, wh    int
	}{
		{1920, 1080, 1, 0, 1920, 1080},
		{1601, 999, 1, 0, 1600, 998},
		{3840, 2160, 0.5, 0, 1920, 1080},
		{5120, 1440, 1, 0, 4096, 1152},
		{2560, 1440, 1, swMaxPixels, 1926, 1082},
		{10, 10, 1, 0, 16, 16},
	} {
		if w, h := encSize(c.w, c.h, c.scale, c.maxPixels); w != c.ww || h != c.wh {
			t.Errorf("encSize(%d,%d,%v,%d) = %d×%d, want %d×%d", c.w, c.h, c.scale, c.maxPixels, w, h, c.ww, c.wh)
		}
	}
}

func TestToMonitorAndFront(t *testing.T) {
	m := platform.Monitor{X: 100, Y: 0, Width: 201, Height: 101}
	evs := []platform.InputEvent{{Kind: "move", X: 0, Y: 0}, {Kind: "move", X: 1, Y: 1}, {Kind: "down", Button: "left"}}
	toMonitor(evs, image.Rect(150, 50, 251, 101), m)
	if evs[0].X != 0.25 || evs[0].Y != 0.5 || evs[1].X != 0.75 || evs[1].Y != 1 {
		t.Fatalf("mapped %+v", evs)
	}
	if !needsFront(evs) || needsFront([]platform.InputEvent{{Kind: "move"}, {Kind: "vk", Up: true}}) {
		t.Fatal("needsFront")
	}
	mons := []platform.Monitor{{Index: 0, Width: 100, Height: 100}, {Index: 1, X: 100, Width: 100, Height: 100}}
	if got := bestMonitor(mons, image.Rect(80, 0, 180, 50), mons[0]); got.Index != 1 {
		t.Fatalf("bestMonitor = %d", got.Index)
	}
}

func TestControlEvents(t *testing.T) {
	var raw []rawEvent
	json.Unmarshal([]byte(`[{"t":"ack","ms":4294967295},{"t":"idr"},{"t":"rate","fps":120,"kbps":10,"auto":false,"scale":0.1},
		{"t":"target","monitor":1,"area":"work"},{"t":"fit","w":1600,"h":900}]`), &raw)
	vc := newVideoCtl()
	if err := applyControl(vc, raw, time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	if a := <-vc.acks; a.ms != 0xFFFFFFFF {
		t.Fatalf("ack %+v", a)
	}
	rate, target, fit, idr := vc.take()
	if !idr || *rate != (videoRate{fps: 60, kbps: minKbps, auto: false, scale: 0.25}) || *target != (videoTarget{monitor: 1, work: true}) || fit != [2]int{1600, 900} {
		t.Fatalf("took %+v %+v %v %v", rate, target, fit, idr)
	}
	if r2, t2, _, i2 := vc.take(); r2 != nil || t2 != nil || i2 {
		t.Fatal("take didn't clear")
	}
	for _, bad := range []string{`[{"t":"target","window":"xyz"}]`, `[{"t":"target","area":"half"}]`, `[{"t":"fit","w":10,"h":10}]`} {
		var r []rawEvent
		json.Unmarshal([]byte(bad), &r)
		if applyControl(vc, r, time.Now()) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	// vk events parse into raw keys.
	json.Unmarshal([]byte(`[{"t":"vk","vk":91,"sc":91,"ext":true},{"t":"vk","vk":91,"sc":91,"ext":true,"up":true}]`), &raw)
	evs, err := parseEvents(raw)
	if err != nil || evs[0].Kind != "vk" || evs[0].Keys[0] != (platform.Key{VK: 91, Ext: true}) || evs[0].Scan != 91 || evs[0].Up || !evs[1].Up {
		t.Fatalf("vk: %+v %v", evs, err)
	}
	if held := heldAfter(nil, evs[:1]); len(held) != 1 || len(heldAfter(held, evs[1:])) != 0 {
		t.Fatal("vk held keys")
	}
}

// ---- the stream against a fake capture and encoder ---------------------------------------------------------

type fakeVideo struct {
	*fakeScreen
	vmu      sync.Mutex
	encErr   error
	encs     []platform.EncoderOptions
	rates    []int
	win      image.Rectangle // the one window (id 0xabc); empty = closed
	focused  int
	fits     [][2]int
	restored int
	change   bool // the next Next reports a change
	locked   int  // OpenDuplicator fails with ErrCaptureLost this many more times (secure desktop)
}

const fakeWin = 0xabc

func (f *fakeVideo) VideoOK() bool { return true }
func (f *fakeVideo) OpenDuplicator(m platform.Monitor) (platform.Duplicator, error) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	if f.locked > 0 {
		f.locked--
		return nil, platform.ErrCaptureLost
	}
	return &fakeDup{f: f}, nil
}
func (f *fakeVideo) OpenH264(o platform.EncoderOptions) (platform.VideoEncoder, error) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	if f.encErr != nil {
		return nil, f.encErr
	}
	f.encs = append(f.encs, o)
	return &fakeEnc{f: f}, nil
}
func (f *fakeVideo) Windows() ([]platform.WindowInfo, error) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	return []platform.WindowInfo{{ID: fakeWin, Title: "T3 Code", App: "T3 Code", Icon: []byte{1, 2}, Rect: f.win}}, nil
}
func (f *fakeVideo) WindowState(id uint64) (image.Rectangle, bool, bool) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	return f.win, false, id == fakeWin && !f.win.Empty()
}
func (f *fakeVideo) WindowTitle(id uint64) string { return "T3 Code" }
func (f *fakeVideo) FocusWindow(id uint64) error {
	f.vmu.Lock()
	f.focused++
	f.vmu.Unlock()
	return nil
}
func (f *fakeVideo) IsFrontWindow(id uint64) bool { return false }
func (f *fakeVideo) FitWindow(id uint64, w, h int) (func(), error) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	f.fits = append(f.fits, [2]int{w, h})
	f.win = image.Rectangle{Min: f.win.Min, Max: f.win.Min.Add(image.Pt(w, h))}
	return func() { f.vmu.Lock(); f.restored++; f.vmu.Unlock() }, nil
}
func (f *fakeVideo) WorkArea(m platform.Monitor) image.Rectangle {
	return image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height-8)
}
func (f *fakeVideo) Cursor(prev uintptr) platform.Cursor {
	return platform.Cursor{X: 20, Y: 20, Visible: true, ID: 7, Shape: "text"}
}

type fakeDup struct {
	f    *fakeVideo
	last image.Rectangle
	pix  []byte
}

func (d *fakeDup) Next(r image.Rectangle, timeout time.Duration) (platform.Frame, bool, error) {
	time.Sleep(min(timeout, 2*time.Millisecond))
	d.f.vmu.Lock()
	changed := r != d.last || d.f.change
	d.f.change = false
	d.f.vmu.Unlock()
	d.last = r
	if n := r.Dx() * r.Dy() * 4; len(d.pix) < n {
		d.pix = make([]byte, n)
	}
	return platform.Frame{Pix: d.pix, Stride: r.Dx() * 4, W: r.Dx(), H: r.Dy(), BGRA: true}, changed, nil
}
func (d *fakeDup) Close() {}

type fakeEnc struct{ f *fakeVideo }

var (
	fakeKeyAU   = []byte{0, 0, 0, 1, 0x67, 0x64, 0x00, 0x28, 0xAC, 0, 0, 0, 1, 0x68, 0xEE, 0, 0, 1, 0x65, 0x88, 0x84}
	fakeDeltaAU = []byte{0, 0, 0, 1, 0x41, 0x9A, 0x02}
)

func (e *fakeEnc) Encode(nv12 []byte, at time.Duration, key bool) ([]byte, error) {
	if key {
		return fakeKeyAU, nil
	}
	return fakeDeltaAU, nil
}
func (e *fakeEnc) SetBitrate(kbps int) error {
	e.f.vmu.Lock()
	e.f.rates = append(e.f.rates, kbps)
	e.f.vmu.Unlock()
	return nil
}
func (e *fakeEnc) Info() platform.EncoderInfo {
	return platform.EncoderInfo{Name: "Fake MFT", Hardware: true}
}
func (e *fakeEnc) Close() {}

type rec struct {
	typ, flags byte
	body       []byte
}

func (r rec) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("record %d: %v", r.typ, err)
	}
	return m
}

// readRecs parses video records from body onto a channel.
func readRecs(body io.Reader) chan rec {
	out := make(chan rec, 256)
	go func() {
		defer close(out)
		br := bufio.NewReader(body)
		for {
			var h [8]byte
			if _, err := io.ReadFull(br, h[:]); err != nil {
				return
			}
			b := make([]byte, binary.BigEndian.Uint32(h[4:]))
			if _, err := io.ReadFull(br, b); err != nil || h[0] != 'O' || h[1] != 'V' {
				return
			}
			out <- rec{h[2], h[3], b}
		}
	}()
	return out
}

// next waits for the next record of type typ (others are skipped).
func nextRec(t *testing.T, recs chan rec, typ byte) rec {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case r, ok := <-recs:
			if !ok {
				t.Fatalf("stream ended waiting for record %d", typ)
			}
			if r.typ == typ {
				return r
			}
		case <-timeout:
			t.Fatalf("no record %d", typ)
		}
	}
}

// videoEnv serves the screen routes as phonePeer on a real listener (full duplex needs one).
func videoEnv(t *testing.T) (*feat, *fakeVideo, *httptest.Server, string) {
	stubBanner(t)
	stubConsent(t, true)
	oldKeep, oldRefine := videoKeep, videoRefine
	videoKeep, videoRefine = 50*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { videoKeep, videoRefine = oldKeep, oldRefine })
	fv := &fakeVideo{fakeScreen: &fakeScreen{}, win: image.Rect(10, 8, 42, 40)}
	f := newFeat(t, func(o *Options) { o.Screen = fv })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(auth.WithPeer(r.Context(), phonePeer))
		switch r.URL.Path {
		case "/api/screen/stream":
			f.srv.screenStream(w, r)
		case "/api/screen/input":
			f.srv.screenInput(w, r)
		case "/api/screen/windows":
			f.srv.screenWindows(w, r)
		case "/api/screen/info":
			f.srv.screenInfo(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Session == "" {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	return f, fv, srv, out.Session
}

func TestVideoStream(t *testing.T) {
	f, fv, srv, tok := videoEnv(t)
	resp, err := http.Get(srv.URL + "/api/screen/info")
	if err != nil {
		t.Fatal(err)
	}
	info, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(info), `"video":["h264"]`) || !strings.Contains(string(info), `"windows":true`) || !strings.Contains(string(info), `"pipe":true`) {
		t.Fatalf("info %s", info)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/screen/stream?fmt=h264&fps=60&kbps=4000&session="+tok, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != videoType {
		t.Fatalf("stream: %v %v", resp, err)
	}
	recs := readRecs(resp.Body)
	first := <-recs
	cfg := first.json(t)
	if first.typ != recConfig || cfg["codec"] != "avc1.640028" || cfg["w"] != 64.0 || cfg["h"] != 48.0 || cfg["encoder"] != "Fake MFT" {
		t.Fatalf("first record %d %s", first.typ, first.body)
	}
	if fr := nextRec(t, recs, recFrame); fr.flags&1 == 0 || string(fr.body[4:]) != string(fakeKeyAU) {
		t.Fatalf("first frame not a key frame: %x", fr.body)
	}
	if c := nextRec(t, recs, recCursor).json(t); c["shape"] != "text" || c["x"] != 20.0/64 || c["on"] != true {
		t.Fatalf("cursor %v", c)
	}
	// A change → a delta frame; refinements follow.
	fv.vmu.Lock()
	fv.change = true
	fv.vmu.Unlock()
	if fr := nextRec(t, recs, recFrame); fr.flags&1 != 0 {
		t.Fatal("change sent as a key frame")
	}

	// The window list needs the session.
	if r, _ := http.Get(srv.URL + "/api/screen/windows"); r.StatusCode != 403 {
		t.Fatalf("windows without session: %d", r.StatusCode)
	}
	r, _ := http.Get(srv.URL + "/api/screen/windows?session=" + tok)
	wl, _ := io.ReadAll(r.Body)
	if !strings.Contains(string(wl), `"id":"abc"`) || !strings.Contains(string(wl), `"icon":"data:image/png;base64,AQI="`) || !strings.Contains(string(wl), `"w":32`) {
		t.Fatalf("windows %s", wl)
	}

	// The pipe: answered at once, lines applied as they come.
	pr, pw := io.Pipe()
	preq, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/screen/input?pipe=1&session="+tok, pr)
	presp, err := http.DefaultClient.Do(preq)
	if err != nil || presp.StatusCode != 200 {
		t.Fatalf("pipe: %v %v", presp, err)
	}
	line := func(s string) {
		if _, err := pw.Write([]byte(s + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	// Share the window, sized to the viewer: a new config with it as the target, then a key frame.
	line(`{"events":[{"t":"target","window":"abc"},{"t":"fit","w":40,"h":30}]}`)
	var c map[string]any
	waitUntil(t, func() bool {
		c = nextRec(t, recs, recConfig).json(t)
		return c["w"] == 40.0 && c["h"] == 30.0
	})
	if tg := c["target"].(map[string]any); tg["window"] != "abc" || tg["title"] != "T3 Code" {
		t.Fatalf("config after target: %v", c)
	}
	if fr := nextRec(t, recs, recFrame); fr.flags&1 == 0 {
		t.Fatal("no key frame after the target change")
	}
	// Input lands on the window: 0..1 of it, in monitor coordinates; the window is brought to the front.
	line(`{"events":[{"t":"move","x":0.5,"y":0.5},{"t":"down"},{"t":"up"}]}`)
	waitUntil(t, func() bool {
		fv.fakeScreen.mu.Lock()
		defer fv.fakeScreen.mu.Unlock()
		return len(fv.fakeScreen.inputs) == 1
	})
	mv := fv.fakeScreen.inputs[0][0]
	wantX, wantY := (10+0.5*39)/63, (8+0.5*29)/47
	if d := mv.X - wantX + mv.Y - wantY; d > 1e-9 || d < -1e-9 {
		t.Fatalf("move %+v, want %v,%v", mv, wantX, wantY)
	}
	fv.vmu.Lock()
	focused, fits := fv.focused, len(fv.fits)
	fv.vmu.Unlock()
	if focused < 2 || fits != 1 {
		t.Fatalf("focused %d fits %d", focused, fits)
	}
	// Rate changes reach the encoder without a reconnect.
	line(`{"events":[{"t":"rate","fps":30,"kbps":2000,"auto":false}]}`)
	waitUntil(t, func() bool {
		fv.vmu.Lock()
		defer fv.vmu.Unlock()
		return len(fv.rates) > 0 && fv.rates[len(fv.rates)-1] == 2000
	})
	if c := nextRec(t, recs, recConfig).json(t); c["fps"] != 30.0 || c["kbps"] != 2000.0 {
		t.Fatalf("config after rate: %v", c)
	}
	// The window closes: the stream says so and goes on with its monitor.
	fv.vmu.Lock()
	fv.win = image.Rectangle{}
	fv.vmu.Unlock()
	if i := nextRec(t, recs, recInfo).json(t); i["closed"] != true {
		waitUntil(t, func() bool { return nextRec(t, recs, recInfo).json(t)["closed"] == true })
	}
	if c := nextRec(t, recs, recConfig).json(t); c["target"].(map[string]any)["window"] != "" || c["w"] != 64.0 {
		t.Fatalf("config after close: %v", c)
	}
	// The session ends with the stream: the pipe ends, the fitted window is put back.
	cancel()
	waitUntil(t, func() bool { return f.srv.ScreenSessions() == 0 })
	pw.Close()
	fv.vmu.Lock()
	restored := fv.restored
	fv.vmu.Unlock()
	if restored != 0 { // it had closed: nothing to put back
		t.Fatalf("restored a closed window %d×", restored)
	}
}

// No encoder → 409 and the session survives for the tiles fallback.
func TestVideoNoEncoder(t *testing.T) {
	f, fv, srv, tok := videoEnv(t)
	fv.encErr = errors.New("no MFT")
	resp, err := http.Get(srv.URL + "/api/screen/stream?fmt=h264&session=" + tok)
	if err != nil || resp.StatusCode != 409 {
		t.Fatalf("stream: %v %v", resp, err)
	}
	resp.Body.Close()
	if f.srv.ScreenSessions() != 1 || f.streaming(tok) {
		t.Fatal("the session didn't survive")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/screen/stream?fmt=tiles&cursor=0&session="+tok, nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("tiles after 409: %v %v", resp, err)
	}
}

// A stream asked for while the PC is locked (or a UAC prompt is up) starts and shows the desktop once it's back.
func TestVideoStartsLocked(t *testing.T) {
	_, fv, srv, tok := videoEnv(t)
	fv.locked = 3
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/screen/stream?fmt=h264&session="+tok, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("stream while locked: %v %v", resp, err)
	}
	recs := readRecs(resp.Body)
	// keep-alives and {"locked":true} come first while the desktop is away (the viewer says why it waits)
	locked := false
	for cfg := false; !cfg; {
		select {
		case r, ok := <-recs:
			if !ok {
				t.Fatal("stream ended before the config")
			}
			if r.typ == recInfo && r.json(t)["locked"] == true {
				locked = true
			}
			cfg = r.typ == recConfig
		case <-time.After(3 * time.Second):
			t.Fatal("no config")
		}
	}
	if !locked {
		t.Fatal("no locked info before the config")
	}
	if fr := nextRec(t, recs, recFrame); fr.flags&1 == 0 {
		t.Fatal("first frame after unlock not a key frame")
	}
	fv.vmu.Lock()
	defer fv.vmu.Unlock()
	if fv.locked != 0 {
		t.Fatalf("capture not retried: %d left", fv.locked)
	}
}

// Input the OS refuses (an admin window in front), or refused while a program holds the pointer (a game): the next
// info record says which, so the viewer can tell the user.
func TestVideoInputBlocked(t *testing.T) {
	for _, c := range []struct {
		err        error
		field, not string
	}{{platform.ErrInputBlocked, "blocked", "held"}, {fmt.Errorf("SendInput: %w", platform.ErrPointerHeld), "held", "blocked"}} {
		_, fv, srv, tok := videoEnv(t)
		fv.fakeScreen.err = c.err
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/screen/stream?fmt=h264&session="+tok, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("stream: %v %v", resp, err)
		}
		recs := readRecs(resp.Body)
		nextRec(t, recs, recFrame)
		r, _ := http.Post(srv.URL+"/api/screen/input?session="+tok, "application/json", strings.NewReader(`{"events":[{"t":"click"}]}`))
		if r.StatusCode != 500 {
			t.Fatalf("%s input: %d", c.field, r.StatusCode)
		}
		waitUntil(t, func() bool {
			info := nextRec(t, recs, recInfo).json(t)
			if info[c.not] != nil {
				t.Fatalf("%s input reported as %s", c.field, c.not)
			}
			return info[c.field] == true
		})
		cancel()
	}
}

// A fitted window is put back when the session's next stream shows something else, not when it shows it again.
func TestVideoRestoreOnNextStream(t *testing.T) {
	f, fv, srv, _ := videoEnv(t)
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":false}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)
	restored := func() int { fv.vmu.Lock(); defer fv.vmu.Unlock(); return fv.restored }
	for i, c := range []struct {
		query string
		want  int
	}{{"fmt=h264&window=abc&fitw=50&fith=40", 0}, {"fmt=h264&window=abc", 0}, {"fmt=tiles", 1}} {
		resp, err := http.Get(srv.URL + "/api/screen/stream?takeover=1&session=" + out.Session + "&" + c.query)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("stream %d: %v %v", i, resp, err)
		}
		defer resp.Body.Close()
		if n := restored(); n != c.want {
			t.Fatalf("stream %d: restored %d times, want %d", i, n, c.want)
		}
	}
}

// A view-only session may send acks and rate changes but no input; a fitted window is put back at the end.
func TestVideoViewOnlyAndRestore(t *testing.T) {
	f, fv, srv, _ := videoEnv(t)
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":false}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/screen/stream?fmt=h264&window=abc&fitw=50&fith=40&session="+out.Session, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("stream: %v %v", resp, err)
	}
	recs := readRecs(resp.Body)
	if c := nextRec(t, recs, recConfig).json(t); c["w"] != 50.0 || c["h"] != 40.0 {
		t.Fatalf("fitted config %v", c)
	}
	post := func(body string) int {
		r, _ := http.Post(srv.URL+"/api/screen/input?session="+out.Session, "application/json", strings.NewReader(body))
		return r.StatusCode
	}
	if c := post(`{"events":[{"t":"ack","ms":1},{"t":"idr"}]}`); c != 200 {
		t.Fatalf("control events in a view session: %d", c)
	}
	if c := post(`{"events":[{"t":"click"}]}`); c != 403 {
		t.Fatalf("input in a view session: %d", c)
	}
	cancel()
	waitUntil(t, func() bool { fv.vmu.Lock(); defer fv.vmu.Unlock(); return fv.restored == 1 })
}
