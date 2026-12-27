// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

type fakeScreen struct {
	mu     sync.Mutex
	inputs [][]platform.InputEvent
	mons   []int // monitor index per Input call
	open   int
	grabs  int
	err    error // what Input returns
}

func (f *fakeScreen) Monitors() ([]platform.Monitor, error) {
	return []platform.Monitor{{Index: 0, Width: 64, Height: 48, Primary: true}, {Index: 1, X: 64, Width: 32, Height: 32}}, nil
}

func (f *fakeScreen) Open(m platform.Monitor, scale float64) (platform.Grabber, error) {
	f.mu.Lock()
	f.open++
	f.mu.Unlock()
	return &fakeGrabber{f: f, img: image.NewRGBA(image.Rect(0, 0, int(float64(m.Width)*scale), int(float64(m.Height)*scale)))}, nil
}

func (f *fakeScreen) Input(m platform.Monitor, evs []platform.InputEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputs, f.mons = append(f.inputs, evs), append(f.mons, m.Index)
	return f.err
}

func (f *fakeScreen) opened() int { f.mu.Lock(); defer f.mu.Unlock(); return f.open }

type fakeGrabber struct {
	f   *fakeScreen
	img *image.RGBA // never changes: frames after the first are skipped
}

func (g *fakeGrabber) Grab() (*image.RGBA, error) {
	g.f.mu.Lock()
	g.f.grabs++
	g.f.mu.Unlock()
	return g.img, nil
}
func (g *fakeGrabber) Close() {
	g.f.mu.Lock()
	g.f.open--
	g.f.mu.Unlock()
}

func TestParseEvents(t *testing.T) {
	var raw []rawEvent
	json.Unmarshal([]byte(`[{"t":"move","x":0.5,"y":1.4},{"t":"rel","dx":12.4,"dy":-4},{"t":"down"},{"t":"up","b":"right"},
		{"t":"click","b":"middle","n":5},{"t":"scroll","dy":-3},{"t":"scroll"},{"t":"text","s":"héllo"},{"t":"key","k":"ctrl+c"}]`), &raw)
	got, err := parseEvents(raw)
	want := []platform.InputEvent{{Kind: "move", X: 0.5, Y: 1}, {Kind: "rel", DX: 12, DY: -4}, {Kind: "down", Button: "left"},
		{Kind: "up", Button: "right"}, {Kind: "click", Button: "middle", Count: 2}, {Kind: "scroll", DY: -3},
		{Kind: "text", Text: "héllo"}, {Kind: "key", Keys: []platform.Key{{VK: 0x11}, {VK: 'C'}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("parseEvents = %+v, %v", got, err)
	}
	for _, bad := range []string{`[{"t":"move","x":0.5}]`, `[{"t":"down","b":"side"}]`, `[{"t":"scroll","dy":500}]`,
		`[{"t":"text","s":""}]`, `[{"t":"key","k":"hyper"}]`, `[{"t":"jump"}]`, `[{"t":"rel","dx":20000}]`} {
		var r []rawEvent
		json.Unmarshal([]byte(bad), &r)
		if _, err := parseEvents(r); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := parseEvents(make([]rawEvent, maxEvents+1)); err == nil {
		t.Error("too many events accepted")
	}
}

// bannerLog records the share banner.
type bannerLog struct {
	mu     sync.Mutex
	text   string // "" = hidden
	onStop func()
	onOpen func()
}

func stubBanner(t *testing.T) *bannerLog {
	b := &bannerLog{}
	oldShow, oldHide := showBanner, hideBanner
	showBanner = func(text string, stop, open func()) {
		b.mu.Lock()
		b.text, b.onStop, b.onOpen = text, stop, open
		b.mu.Unlock()
	}
	hideBanner = func() { b.mu.Lock(); b.text, b.onStop, b.onOpen = "", nil, nil; b.mu.Unlock() }
	t.Cleanup(func() { showBanner, hideBanner = oldShow, oldHide })
	return b
}

func (b *bannerLog) get() string { b.mu.Lock(); defer b.mu.Unlock(); return b.text }

// stubConsent answers consent prompts with allow (and counts them).
func stubConsent(t *testing.T, allow bool) *int {
	n := new(int)
	old := auth.Consent
	auth.Consent = func(peer, perm, detail string) (bool, bool) { *n++; return allow, false }
	t.Cleanup(func() { auth.Consent = old })
	return n
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("timed out")
}

// openStream runs screenStream for session tok in the background until cancel or the session ends.
func openStream(f *feat, p *auth.Peer, tok string) (cancel func(), done chan *httptest.ResponseRecorder) {
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:47800/api/screen/stream?fps=20&session="+tok, nil)
		r = r.WithContext(auth.WithPeer(r.Context(), p))
		w := httptest.NewRecorder()
		f.srv.screenStream(w, r)
		done <- w
	}()
	return cancel, done
}

// A viewer moving to another window (PROTOCOL 20.6): release ends the stream but not the session; a stream with
// takeover=1 replaces the running one on the same session; without it a second stream is refused.
func TestScreenStreamHandOver(t *testing.T) {
	banner := stubBanner(t)
	stubConsent(t, true)
	f := newFeat(t, func(o *Options) { o.Screen = &fakeScreen{} })
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)
	tok := out.Session
	cancel1, done1 := openStream(f, phonePeer, tok)
	defer cancel1()
	waitUntil(t, func() bool { return f.streaming(tok) })

	// release: answers once the stream ended; the session (and the banner) stay, with its idle expiry armed
	if w := as(phonePeer, f.srv.screenRelease, "POST", "/api/screen/release?session="+tok, "", nil); w.Code != 200 {
		t.Fatalf("release: %d %s", w.Code, w.Body)
	}
	select {
	case <-done1:
	default:
		t.Fatal("release answered before the stream ended")
	}
	if f.srv.ScreenSessions() != 1 || f.streaming(tok) || banner.get() == "" {
		t.Fatalf("after release: %d sessions, streaming %v, banner %q", f.srv.ScreenSessions(), f.streaming(tok), banner.get())
	}
	if w := as(phonePeer, f.srv.screenRelease, "POST", "/api/screen/release?session=nope", "", nil); w.Code != 403 {
		t.Fatalf("release of no session: %d", w.Code)
	}

	// the new window streams on the same session (no new session, no prompt)
	cancel2, done2 := openStream(f, phonePeer, tok)
	defer cancel2()
	waitUntil(t, func() bool { return f.streaming(tok) })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:47800/api/screen/stream?fps=20&session="+tok, nil)
	w = httptest.NewRecorder()
	f.srv.screenStream(w, r.WithContext(auth.WithPeer(r.Context(), phonePeer)))
	if w.Code != 409 {
		t.Fatalf("second stream without takeover: %d", w.Code)
	}

	// takeover: the running stream ends, the new one goes on, the session stays
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	done3 := make(chan struct{})
	go func() {
		r := httptest.NewRequestWithContext(ctx3, "GET", "http://127.0.0.1:47800/api/screen/stream?fps=20&takeover=1&session="+tok, nil)
		f.srv.screenStream(httptest.NewRecorder(), r.WithContext(auth.WithPeer(r.Context(), phonePeer)))
		close(done3)
	}()
	<-done2
	waitUntil(t, func() bool { return f.streaming(tok) })
	if f.srv.ScreenSessions() != 1 {
		t.Fatalf("%d sessions after takeover", f.srv.ScreenSessions())
	}

	// the last stream ending ends the session, as before
	cancel3()
	<-done3
	waitUntil(t, func() bool { return f.srv.ScreenSessions() == 0 })
	if banner.get() != "" {
		t.Fatalf("banner after the end: %q", banner.get())
	}
}

func (f *feat) streaming(tok string) bool {
	f.srv.screenMu.Lock()
	defer f.srv.screenMu.Unlock()
	ss, ok := f.srv.ext().screen.byHash[auth.HashToken(tok)]
	return ok && ss.streaming
}

func TestScreenSessionLifecycle(t *testing.T) {
	banner := stubBanner(t)
	fs := &fakeScreen{}
	var viewers []int
	var vmu sync.Mutex
	shown := 0
	f := newFeat(t, func(o *Options) {
		o.Screen = fs
		o.OnScreen = func(n int) { vmu.Lock(); viewers = append(viewers, n); vmu.Unlock() }
		o.OnShow = func() { shown++ }
	})
	start := func(p *auth.Peer, body string) (*httptest.ResponseRecorder, string) {
		w := as(p, f.srv.screenSession, "POST", "/api/screen/session", body, nil)
		var out struct{ Session string }
		json.Unmarshal(w.Body.Bytes(), &out)
		return w, out.Session
	}
	input := func(p *auth.Peer, tok string) *httptest.ResponseRecorder {
		return as(p, f.srv.screenInput, "POST", "/api/screen/input?session="+tok, `{"monitor":0,"events":[{"t":"click"}]}`, nil)
	}

	// "ask" + the user says no → refused; one prompt for control (it includes seeing).
	asked := stubConsent(t, false)
	if w, _ := start(phonePeer, `{"monitor":1,"control":true}`); w.Code != 403 || *asked != 1 {
		t.Fatalf("denied consent: %d %s, %d prompts", w.Code, w.Body, *asked)
	}
	if banner.get() != "" || f.srv.ScreenSessions() != 0 {
		t.Fatal("refused session left state behind")
	}
	if w, _ := start(phonePeer, `{"monitor":7}`); w.Code != 400 {
		t.Fatalf("bad monitor: %d", w.Code)
	}

	// Allowed: a session bound to the phone, the banner names it, a toast titled with the device.
	asked = stubConsent(t, true)
	w, tok := start(phonePeer, `{"monitor":1,"control":true}`)
	if w.Code != 200 || tok == "" || *asked != 1 {
		t.Fatalf("session: %d %s, %d prompts", w.Code, w.Body, *asked)
	}
	if banner.get() != "Screen shared with Pixel" {
		t.Fatalf("banner %q", banner.get())
	}
	if n := f.desk.all(); len(n) != 1 || n[0].Device != "Pixel" {
		t.Fatalf("toast %+v", n)
	}
	// Input needs the session, the same device, and an open stream.
	if w := input(phonePeer, ""); w.Code != 403 {
		t.Fatalf("input without session: %d", w.Code)
	}
	other := &auth.Peer{DeviceID: "lap1", Name: "Laptop", Kind: "laptop", Perms: auth.DefaultPerms("laptop")}
	if w := input(other, tok); w.Code != 403 {
		t.Fatalf("input with another device's session: %d", w.Code)
	}
	if w := input(phonePeer, tok); w.Code != 409 {
		t.Fatalf("input before the stream: %d %s", w.Code, w.Body)
	}

	cancel, done := openStream(f, phonePeer, tok)
	waitUntil(t, func() bool { return f.streaming(tok) && fs.opened() == 1 })
	second := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://127.0.0.1:47800/api/screen/stream?session="+tok, nil)
	f.srv.screenStream(second, r.WithContext(auth.WithPeer(r.Context(), phonePeer)))
	if second.Code != 409 {
		t.Fatalf("second stream on one session: %d", second.Code)
	}
	if w := input(phonePeer, tok); w.Code != 200 || len(fs.mons) != 1 || fs.mons[0] != 1 {
		t.Fatalf("input: %d %s, monitors %v (want the session's monitor 1)", w.Code, w.Body, fs.mons)
	}
	waitUntil(t, func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return fs.grabs >= 2 }) // the first frame was written
	cancel()
	if w := <-done; w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "multipart/x-mixed-replace") ||
		!strings.Contains(w.Body.String(), "Content-Type: image/jpeg") {
		t.Fatalf("stream: %d %v", w.Code, w.Header())
	}
	// The session ended with its stream.
	if f.srv.ScreenSessions() != 0 || banner.get() != "" || fs.opened() != 0 {
		t.Fatalf("after the stream: %d sessions, banner %q, %d grabbers", f.srv.ScreenSessions(), banner.get(), fs.opened())
	}
	if w := input(phonePeer, tok); w.Code != 403 {
		t.Fatalf("input after the stream: %d", w.Code)
	}
	vmu.Lock()
	if !reflect.DeepEqual(viewers, []int{1, 0}) {
		t.Errorf("viewer counts %v", viewers)
	}
	vmu.Unlock()

	// A view-only session: no input; unused for 60 s it expires.
	f.cfg.Update(func(c *config.Config) error { c.Devices[0].Perms[auth.PermScreenView] = auth.Allow; return nil })
	view := &auth.Peer{DeviceID: "phone1", Name: "Pixel", Kind: "phone", Perms: map[string]auth.Decision{auth.PermScreenView: auth.Allow}}
	*asked = 0
	_, vtok := start(view, `{"monitor":0}`)
	if vtok == "" || *asked != 0 {
		t.Fatalf("allowed view: %q, %d prompts", vtok, *asked)
	}
	if w := input(view, vtok); w.Code != 403 || !strings.Contains(errText(w), "view-only") {
		t.Fatalf("input on a view session: %d %s", w.Code, w.Body)
	}
	if w, _ := start(view, `{"monitor":0,"control":true}`); w.Code != 403 {
		t.Fatalf("control with screen_control deny: %d", w.Code)
	}
	f.clock.fire()
	if f.srv.ScreenSessions() != 0 || banner.get() != "" {
		t.Fatal("idle session not expired")
	}

	// A new session of the same device replaces the old one (ending its stream); Stop ends everything.
	_, t1 := start(phonePeer, `{"control":true}`)
	cancel1, done1 := openStream(f, phonePeer, t1)
	defer cancel1()
	waitUntil(t, func() bool { return f.streaming(t1) })
	_, t2 := start(phonePeer, `{"control":true}`)
	<-done1
	if f.srv.ScreenSessions() != 1 {
		t.Fatalf("%d sessions after replacing", f.srv.ScreenSessions())
	}
	cancel2, done2 := openStream(f, phonePeer, t2)
	defer cancel2()
	waitUntil(t, func() bool { return f.streaming(t2) })
	banner.mu.Lock()
	stop, open := banner.onStop, banner.onOpen
	banner.mu.Unlock()
	open() // the banner's Open Orbit button: the window comes up, sharing goes on
	if shown != 1 || !f.streaming(t2) {
		t.Fatalf("Open Orbithread: shown %d, streaming %v", shown, f.streaming(t2))
	}
	stop() // the banner's Stop button
	<-done2
	if f.srv.ScreenSessions() != 0 || banner.get() != "" {
		t.Fatal("Stop left a session")
	}

	// Deny is final (no prompt); the local dashboard needs no prompt and gets no banner; screen off refuses.
	deny := &auth.Peer{DeviceID: "lap1", Name: "Laptop", Perms: map[string]auth.Decision{auth.PermScreenView: auth.Deny, auth.PermScreenControl: auth.Allow}}
	*asked = 0
	if w, _ := start(deny, `{"control":true}`); w.Code != 403 || *asked != 0 {
		t.Fatalf("deny: %d, %d prompts", w.Code, *asked)
	}
	if w, ltok := start(localPeer, `{"control":true}`); w.Code != 200 || ltok == "" || banner.get() != "" {
		t.Fatalf("local: %d banner %q", w.Code, banner.get())
	}
	f.cfg.Update(func(c *config.Config) error { c.Screen = false; return nil })
	if w, _ := start(phonePeer, `{}`); w.Code != 403 {
		t.Fatalf("screen off: %d", w.Code)
	}
	if w := as(phonePeer, f.srv.screenInfo, "GET", "/api/screen/info", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("info: %d %s", w.Code, w.Body)
	}
}

// Settings → Features → Remote control off: a phone's mouse and keyboard input answers 403 "module off" (and its
// input pipe), while the video stream's acks still pass, so the phone keeps seeing the screen.
func TestRemoteFeatureOffRefusesPhoneInput(t *testing.T) {
	stubBanner(t)
	fs := &fakeScreen{}
	f := newFeat(t, func(o *Options) { o.Screen = fs })
	tok, end, done := controlSession(t, f)
	defer func() { end(); <-done }()
	f.cfg.Update(func(c *config.Config) error { c.Modules.Remote = false; return nil })
	input := func(peer *auth.Peer, q, body string) *httptest.ResponseRecorder {
		return as(peer, f.srv.screenInput, "POST", "/api/screen/input?session="+tok+q, body, nil)
	}
	if w := input(phonePeer, "", `{"events":[{"t":"click"}]}`); w.Code != 403 || errorOf(t, w) != "module off" {
		t.Fatalf("click with remote off: %d %s", w.Code, w.Body)
	}
	if w := input(phonePeer, "&pipe=1", ""); w.Code != 403 {
		t.Fatalf("input pipe with remote off: %d %s", w.Code, w.Body)
	}
	if w := input(phonePeer, "", `{"events":[{"t":"ack","ms":5}]}`); w.Code != 200 {
		t.Fatalf("stream ack with remote off: %d %s", w.Code, w.Body)
	}
	f.cfg.Update(func(c *config.Config) error { c.Modules.Remote = true; return nil })
	if w := input(phonePeer, "", `{"events":[{"t":"click"}]}`); w.Code != 200 {
		t.Fatalf("click with remote on: %d %s", w.Code, w.Body)
	}
}

// A display that sleeps is turned on for a viewer that may see it, before anything is asked of it; "wake" sent to
// this PC itself does the same.
func TestScreenWakesTheDisplay(t *testing.T) {
	oAsleep, oWake := displayAsleep, wakeDisplay
	t.Cleanup(func() { displayAsleep, wakeDisplay = oAsleep, oWake })
	asleep, woke := true, 0
	displayAsleep = func() bool { return asleep }
	wakeDisplay = func() error { asleep = false; woke++; return nil }
	stubBanner(t)
	stubConsent(t, true)
	f := newShareFeat(t, &fakeScreen{})

	if w := as(phonePeer, f.srv.screenInfo, "GET", "/api/screen/info", "", nil); w.Code != 200 || woke != 1 {
		t.Fatalf("info: %d, woke %d", w.Code, woke)
	}
	asleep = true
	if w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil); w.Code != 200 || woke != 2 {
		t.Fatalf("session: %d, woke %d", w.Code, woke)
	}
	if as(phonePeer, f.srv.screenInfo, "GET", "/api/screen/info", "", nil); woke != 2 {
		t.Error("a display that is on was woken")
	}
	if res, _, aerr := f.srv.runLocal(model.ActionRequest{Action: model.ActWake}); aerr != nil || !res.OK || woke != 3 {
		t.Errorf("wake: %+v %+v, woke %d", res, aerr, woke)
	}
}

// A viewer that vanished mid-drag must not leave the mouse button (or Shift) pressed on the PC.
func TestScreenLetsGoWhenTheSessionEnds(t *testing.T) {
	stubBanner(t)
	stubConsent(t, true)
	fs := &fakeScreen{}
	f := newFeat(t, func(o *Options) { o.Screen = fs })
	var out struct{ Session string }
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	json.Unmarshal(w.Body.Bytes(), &out)
	cancel, done := openStream(f, phonePeer, out.Session)
	waitUntil(t, func() bool { return f.streaming(out.Session) })
	w = as(phonePeer, f.srv.screenInput, "POST", "/api/screen/input?session="+out.Session,
		`{"events":[{"t":"keydown","k":"shift"},{"t":"down","b":"right"},{"t":"up","b":"right"},{"t":"down"},{"t":"move","x":0.5,"y":0.5}]}`, nil)
	if w.Code != 200 {
		t.Fatalf("input: %d %s", w.Code, w.Body)
	}
	cancel()
	<-done
	waitUntil(t, func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return len(fs.inputs) == 2 })
	want := []platform.InputEvent{{Kind: "up", Button: "left"}, {Kind: "keyup", Keys: []platform.Key{{VK: 0x10}}}}
	if fs.mu.Lock(); !reflect.DeepEqual(fs.inputs[1], want) {
		t.Errorf("released %+v, want %+v", fs.inputs[1], want)
	}
	fs.mu.Unlock()
}

type noClipDesk struct{ *fakeDesktop }

func (noClipDesk) SetClipboard(string) error { return errors.New("busy") }

// A paste that fails must not hide what went down before it in the same batch.
func TestScreenLetsGoAfterAFailedPaste(t *testing.T) {
	stubBanner(t)
	stubConsent(t, true)
	fs := &fakeScreen{}
	f := newFeat(t, func(o *Options) { o.Screen, o.Desktop = fs, noClipDesk{&fakeDesktop{}} })
	var out struct{ Session string }
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	json.Unmarshal(w.Body.Bytes(), &out)
	cancel, done := openStream(f, phonePeer, out.Session)
	waitUntil(t, func() bool { return f.streaming(out.Session) })
	w = as(phonePeer, f.srv.screenInput, "POST", "/api/screen/input?session="+out.Session,
		`{"events":[{"t":"down"},{"t":"paste","s":"x"}]}`, nil)
	if w.Code == 200 {
		t.Fatal("a failed paste answered 200")
	}
	cancel()
	<-done
	waitUntil(t, func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return len(fs.inputs) == 2 })
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if want := []platform.InputEvent{{Kind: "up", Button: "left"}}; !reflect.DeepEqual(fs.inputs[1], want) {
		t.Errorf("released %+v, want %+v", fs.inputs[1], want)
	}
}

func TestParseWheel(t *testing.T) {
	got, err := parseEvents([]rawEvent{{T: "wheel", DY: 30, DX: -4}, {T: "wheel"}})
	if platform.FineWheelPerNotch == 0 {
		if err == nil {
			t.Fatal("wheel accepted where only whole notches work")
		}
		return
	}
	if want := []platform.InputEvent{{Kind: "wheel", DX: -4, DY: 30}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("wheel = %+v, %v", got, err)
	}
	if _, err := parseEvents([]rawEvent{{T: "wheel", DY: 100*platform.FineWheelPerNotch + 1}}); err == nil {
		t.Fatal("a wheel event past the limit was accepted")
	}
}
