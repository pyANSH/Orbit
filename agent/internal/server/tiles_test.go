// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/platform"
)

func TestTileHeader(t *testing.T) {
	got := appendTileHeader(nil, true, 1920, 1080, 3, 0x01020304)
	want := []byte{'O', 'T', 1, 1, 0x07, 0x80, 0x04, 0x38, 0, 3, 1, 2, 3, 4}
	if !bytes.Equal(got, want) || len(got) != tileHeadLen {
		t.Fatalf("header % x", got)
	}
	if got := appendTileHeader(nil, false, 2, 1, 0, 0xFFFFFFFF); got[3] != 0 || !bytes.Equal(got[10:], []byte{0xFF, 0xFF, 0xFF, 0xFF}) {
		t.Fatalf("keep-alive header % x", got)
	}
	got = appendTileRec(nil, image.Rect(64, 128, 192, 192), 500)
	if want := []byte{0, 64, 0, 128, 0, 128, 0, 64, 0, 0, 1, 0xF4}; !bytes.Equal(got, want) || len(got) != tileRecLen {
		t.Fatalf("tile % x", got)
	}
}

func TestMergeRuns(t *testing.T) {
	// 200×100 → 4×2 blocks; edge runs are clipped to the frame.
	dirty := []bool{true, true, false, true, false, false, true, true}
	got := mergeRuns(dirty, 4, 2, 200, 100, nil)
	want := []image.Rectangle{image.Rect(0, 0, 128, 64), image.Rect(192, 0, 200, 64), image.Rect(128, 64, 200, 100)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("runs %v", got)
	}
	if got := mergeRuns(make([]bool, 8), 4, 2, 200, 100, got); len(got) != 0 {
		t.Fatalf("clean grid: %v", got)
	}
}

// tileFrame is one parsed tile frame.
type tileFrame struct {
	full  bool
	w, h  int
	ms    uint32
	rects []image.Rectangle
	jpegs [][]byte
}

func parseTiles(t *testing.T, b []byte) (frames []tileFrame) {
	t.Helper()
	be := binary.BigEndian
	for len(b) > 0 {
		if len(b) < tileHeadLen || b[0] != 'O' || b[1] != 'T' || b[2] != 1 {
			t.Fatalf("bad frame header % x", b[:min(len(b), tileHeadLen)])
		}
		f := tileFrame{full: b[3]&1 != 0, w: int(be.Uint16(b[4:])), h: int(be.Uint16(b[6:])), ms: be.Uint32(b[10:])}
		n := int(be.Uint16(b[8:]))
		b = b[tileHeadLen:]
		for range n {
			x, y, w, h, l := int(be.Uint16(b)), int(be.Uint16(b[2:])), int(be.Uint16(b[4:])), int(be.Uint16(b[6:])), int(be.Uint32(b[8:]))
			f.rects = append(f.rects, image.Rect(x, y, x+w, y+h))
			f.jpegs = append(f.jpegs, b[tileRecLen:tileRecLen+l])
			b = b[tileRecLen+l:]
		}
		frames = append(frames, f)
	}
	return frames
}

func frameOf(img *image.RGBA) platform.Frame {
	return platform.Frame{Pix: img.Pix, Stride: img.Stride, W: img.Rect.Dx(), H: img.Rect.Dy()}
}

// paint dirties block (bx, by).
func paint(img *image.RGBA, bx, by int, v byte) {
	img.Pix[img.PixOffset(bx*tileBlock+5, by*tileBlock+7)] = v
}

func TestTilerFrames(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 320)) // 10×5 = 50 blocks
	tl := &tiler{quality: 60}
	frame := func() tileFrame {
		t.Helper()
		n, err := tl.frame(frameOf(img), 42)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return tileFrame{}
		}
		fs := parseTiles(t, tl.out.b)
		if len(fs) != 1 || len(fs[0].rects) != n {
			t.Fatalf("frames %+v", fs)
		}
		for i, j := range fs[0].jpegs {
			c, err := jpeg.DecodeConfig(bytes.NewReader(j))
			if r := fs[0].rects[i]; err != nil || c.Width != r.Dx() || c.Height != r.Dy() {
				t.Fatalf("tile %v: %+v %v", r, c, err)
			}
		}
		return fs[0]
	}

	// First frame: full.
	if f := frame(); !f.full || f.w != 640 || f.h != 320 || f.ms != 42 || !reflect.DeepEqual(f.rects, []image.Rectangle{img.Rect}) {
		t.Fatalf("first frame %+v", f)
	}
	// Unchanged: nothing.
	if n, _ := tl.frame(frameOf(img), 43); n != 0 {
		t.Fatalf("unchanged frame: %d tiles", n)
	}
	// Two neighbours and one more in another row: two runs.
	paint(img, 2, 1, 9)
	paint(img, 3, 1, 9)
	paint(img, 9, 4, 9)
	if f := frame(); f.full || !reflect.DeepEqual(f.rects, []image.Rectangle{image.Rect(128, 64, 256, 128), image.Rect(576, 256, 640, 320)}) {
		t.Fatalf("delta frame %+v", f)
	}
	// 27 of 50 blocks (54 %) stay tiles; 28 (56 %) become one full frame.
	dirtyN := func(k int, v byte) {
		for i := range k {
			paint(img, i%10, i/10, v)
		}
	}
	dirtyN(27, 1)
	if f := frame(); f.full || len(f.rects) != 3 {
		t.Fatalf("54%% dirty: full %v, %d tiles", f.full, len(f.rects))
	}
	dirtyN(28, 2)
	if f := frame(); !f.full || len(f.rects) != 1 {
		t.Fatalf("56%% dirty: full %v, %d tiles", f.full, len(f.rects))
	}
	if !fullFrame(28, 50) || fullFrame(27, 50) || fullFrame(0, 1) || !fullFrame(1, 1) {
		t.Fatal("fullFrame threshold")
	}
	// A resize: full again.
	img = image.NewRGBA(image.Rect(0, 0, 100, 70))
	if f := frame(); !f.full || f.w != 100 || f.h != 70 {
		t.Fatalf("after resize %+v", f)
	}
	// Keep-alive: no tiles, the stream size.
	tl.empty(7)
	if f := parseTiles(t, tl.out.b); len(f) != 1 || len(f[0].rects) != 0 || f[0].full || f[0].w != 100 || f[0].ms != 7 {
		t.Fatalf("keep-alive %+v", f)
	}
}

func TestTilerBGRA(t *testing.T) {
	pix := make([]byte, 64*64*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+1], pix[i+2], pix[i+3] = 10, 20, 30, 0 // B G R x
	}
	tl := &tiler{quality: 90}
	if n, err := tl.frame(platform.Frame{Pix: pix, Stride: 64 * 4, W: 64, H: 64, BGRA: true}, 0); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if got := tl.img.Pix[:4]; !bytes.Equal(got, []byte{30, 20, 10, 0xFF}) {
		t.Fatalf("converted % x", got)
	}
	if !bytes.Equal(tl.prev, pix) {
		t.Fatal("previous frame not kept raw")
	}
}

func TestGrabDue(t *testing.T) {
	now := time.Now()
	if !grabDue(now, now.Add(-time.Second), now.Add(-10*time.Millisecond)) {
		t.Error("changing screen not captured at full rate")
	}
	if grabDue(now, now.Add(-tileIdle), now.Add(-100*time.Millisecond)) {
		t.Error("idle screen captured at full rate")
	}
	if !grabDue(now, now.Add(-tileIdle), now.Add(-time.Second/tileIdleFPS)) {
		t.Error("idle screen not captured at 3 fps")
	}
}

// countedRecorder counts the writes as they come: the stream writes each frame in one.
type countedRecorder struct {
	*httptest.ResponseRecorder
	writes atomic.Int32
}

func (c *countedRecorder) Write(b []byte) (int, error) {
	n, err := c.ResponseRecorder.Write(b)
	c.writes.Add(1)
	return n, err
}

func TestTileStream(t *testing.T) {
	stubBanner(t)
	old := tileKeep
	tileKeep = 30 * time.Millisecond
	t.Cleanup(func() { tileKeep = old })
	fs := &fakeScreen{}
	f := newFeat(t, func(o *Options) { o.Screen = fs })
	stubConsent(t, true)
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)

	if w := as(phonePeer, f.srv.screenStream, "GET", "/api/screen/stream?fmt=png&session="+out.Session, "", nil); w.Code != 400 {
		t.Fatalf("unknown fmt: %d", w.Code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	rec := &countedRecorder{ResponseRecorder: httptest.NewRecorder()}
	go func() {
		r := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:47800/api/screen/stream?fmt=tiles&fps=20&scale=1&session="+out.Session, nil)
		f.srv.screenStream(rec, r.WithContext(auth.WithPeer(r.Context(), phonePeer)))
		done <- rec.ResponseRecorder
	}()
	waitUntil(t, func() bool { return f.streaming(out.Session) })
	// Input stamps the session, which takes an idle stream back to full rate.
	if w := as(phonePeer, f.srv.screenInput, "POST", "/api/screen/input?session="+out.Session, `{"events":[{"t":"click"}]}`, nil); w.Code != 200 {
		t.Fatalf("input: %d %s", w.Code, w.Body)
	}
	f.srv.screenMu.Lock()
	stamped := f.srv.ext().screen.byHash[auth.HashToken(out.Session)].input.Load()
	f.srv.screenMu.Unlock()
	if stamped == 0 {
		t.Fatal("input not stamped on the session")
	}
	waitUntil(t, func() bool { return rec.writes.Load() >= 4 }) // not a fixed time: a busy machine streams slower
	cancel()
	got := <-done
	if got.Code != 200 || got.Header().Get("Content-Type") != tilesType {
		t.Fatalf("stream: %d %v", got.Code, got.Header())
	}
	frames := parseTiles(t, got.Body.Bytes())
	// The fake screen never changes: one full frame, then only keep-alives.
	if len(frames) < 3 || !frames[0].full || frames[0].w != 64 || frames[0].h != 48 || len(frames[0].rects) != 1 {
		t.Fatalf("%d frames, first %+v", len(frames), frames[0])
	}
	for _, fr := range frames[1:] {
		if len(fr.rects) != 0 || fr.full {
			t.Fatalf("frame after the first carries tiles: %+v", fr)
		}
	}
}

func TestAppWindow(t *testing.T) {
	var got []platform.WindowView
	old := setWindowView
	setWindowView = func(v platform.WindowView) bool { got = append(got, v); return v.Mode == "full" }
	t.Cleanup(func() { setWindowView = old })
	f := newFeat(t, nil)
	for _, body := range []string{`{"mode":"screen"}`, `{"mode":"normal"}`, `{"mode":"app","title":"T3 Code\u0007 — Z","w":1600,"h":900}`, `{"mode":"full"}`} {
		w := as(localPeer, f.srv.appWindow, "POST", "/api/app/window", body, nil)
		if w.Code != 200 || strings.Contains(body, "full") != strings.Contains(w.Body.String(), `"native":true`) {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := as(localPeer, f.srv.appWindow, "POST", "/api/app/window", `{"mode":"huge"}`, nil); w.Code != 400 {
		t.Fatalf("bad mode: %d", w.Code)
	}
	want := []platform.WindowView{{Mode: "screen"}, {Mode: "normal"}, {Mode: "app", Title: "T3 Code — Z", W: 1600, H: 900}, {Mode: "full"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("modes %+v", got)
	}
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/app/window", nil)
	if _, pat := f.srv.mux.Handler(r); pat != "POST /api/app/window" {
		t.Fatalf("route %q", pat)
	}
}

func TestAppPopout(t *testing.T) {
	var opened []string
	closed, shown := 0, 0
	oldOpen, oldClose := openPopout, closePopout
	openPopout = func(u string) bool { opened = append(opened, u); return true }
	closePopout = func() { closed++ }
	t.Cleanup(func() { openPopout, closePopout = oldOpen, oldClose })
	f := newFeat(t, func(o *Options) { o.OnShow = func() { shown++ } })
	w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", `{"kind":"screen","device":"lap 1&x"}`, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"native":true`) || len(opened) != 1 {
		t.Fatalf("open: %d %s %v", w.Code, w.Body, opened)
	}
	// a fresh one-time launch token, then what to show (escaped)
	u := opened[0]
	if !strings.HasPrefix(u, "http://127.0.0.1:") || !strings.Contains(u, "/#launch=") || !strings.HasSuffix(u, "&pop=screen&dev=lap+1%26x") {
		t.Fatalf("url %q", u)
	}
	tok := strings.TrimSuffix(u[strings.Index(u, "#launch=")+8:], "&pop=screen&dev=lap+1%26x")
	if l, ok := f.srv.useLaunch(tok); !ok || l.unlocked || l.launcher {
		t.Fatalf("launch token: usable %v, unlocked %v, launcher %v (no session here)", ok, l.unlocked, l.launcher)
	}
	// the screen session the Orbit window let go of rides along for the pop-out to stream on
	if w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", `{"kind":"screen","device":"lap1","session":"aB3-_x"}`, nil); w.Code != 200 || !strings.HasSuffix(opened[1], "&pop=screen&dev=lap1&ses=aB3-_x") {
		t.Fatalf("with a session: %d %v", w.Code, opened)
	}
	for _, body := range []string{`{"kind":"files","device":"lap1"}`, `{"kind":"screen"}`, `{"kind":"mirror","device":"` + strings.Repeat("x", 129) + `"}`,
		`{"kind":"screen","device":"lap1","session":"a&pop=x"}`, `{"kind":"screen","device":"lap1","session":"` + strings.Repeat("x", 129) + `"}`} {
		if w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", body, nil); w.Code != 400 {
			t.Fatalf("%s: %d", body, w.Code)
		}
	}
	if w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", `{"close":true}`, nil); w.Code != 200 || closed != 1 {
		t.Fatalf("close: %d %d", w.Code, closed)
	}
	if w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", `{"show":"orbit"}`, nil); w.Code != 200 || shown != 1 {
		t.Fatalf("show: %d %d", w.Code, shown)
	}
	openPopout = func(string) bool { return false }
	if w := as(localPeer, f.srv.appPopout, "POST", "/api/app/popout", `{"kind":"mirror","device":"phone1"}`, nil); !strings.Contains(w.Body.String(), `"native":false`) {
		t.Fatalf("no pop-out here: %s", w.Body)
	}
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/app/popout", nil)
	if _, pat := f.srv.mux.Handler(r); pat != "POST /api/app/popout" {
		t.Fatalf("route %q", pat)
	}
}
