// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/screenhelper"
)

// fakeAdmin is the elevated helper: dialing serves the protocol over a pipe with screen (in-process), checking the
// admin password against the record in dir (the shared test vector's, when the test sets it up).
type fakeAdmin struct {
	mu          sync.Mutex
	installed   bool
	installErr  error
	installs    int
	uninstalls  int
	password    bool // the marker: a password was set
	passwordErr error
	passwords   int
	dialErr     error
	screen      *fakeScreen
	unsupported bool
	gate        *screenhelper.Gate
}

func (a *fakeAdmin) Supported() bool { return !a.unsupported }
func (a *fakeAdmin) Installed() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.installed }
func (a *fakeAdmin) Install() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.installs++
	if a.installErr != nil {
		return a.installErr
	}
	a.installed = true
	return nil
}
func (a *fakeAdmin) Uninstall() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.uninstalls++
	a.installed, a.password = false, false
	return nil
}
func (a *fakeAdmin) HasPassword() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.password }
func (a *fakeAdmin) SetPassword() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.passwords++
	if a.passwordErr != nil {
		return a.passwordErr
	}
	a.installed, a.password = true, true
	return nil
}
func (a *fakeAdmin) Dial() (io.ReadWriteCloser, error) {
	a.mu.Lock()
	err, gate := a.dialErr, a.gate
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if gate == nil {
		gate = &screenhelper.Gate{Store: screenhelper.DirStore{Dir: "no such folder"}}
	}
	c, h := net.Pipe()
	go func() { screenhelper.Serve(h, a.screen, gate); h.Close() }()
	return c, nil
}

// The shared test vector (screenhelper/password_test.go and the phone's AdminProofTest.kt): 1000 iterations to keep
// tests fast; real records use 600000.
const (
	vecPassword = "orbit admin password"
	vecSalt     = "AAECAwQFBgcICQoLDA0ODw=="
	vecIter     = 1000
)

// withPassword gives a the shared vector's admin password (a record in a folder of its own).
func withPassword(t *testing.T, a *fakeAdmin) {
	t.Helper()
	salt, _ := base64.StdEncoding.DecodeString(vecSalt)
	key, err := screenhelper.DeriveKey(vecPassword, salt, vecIter)
	if err != nil {
		t.Fatal(err)
	}
	st := screenhelper.DirStore{Dir: t.TempDir()}
	if err := st.WriteRecord(screenhelper.PasswordRecord{V: 1, Salt: salt, Iter: vecIter, Key: key}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.password, a.gate = true, &screenhelper.Gate{Store: st}
	a.mu.Unlock()
}

func adminViewOf(t *testing.T, body []byte) adminView {
	t.Helper()
	var v adminView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("view %s: %v", body, err)
	}
	return v
}

func TestScreenAdminAPI(t *testing.T) {
	// not Windows: unsupported, and turning it on says so
	f := newFeat(t, func(o *Options) { o.Admin = &fakeAdmin{unsupported: true} })
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminGet, "GET", "/api/screen/admin", "", nil).Body.Bytes()); v.Supported || v.Installed || v.On {
		t.Fatalf("unsupported view: %+v", v)
	}
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":true}`, nil).Body.Bytes()); v.On || v.Error == "" {
		t.Fatalf("unsupported on: %+v", v)
	}

	// declined UAC prompt: stays off, with Windows' answer
	a := &fakeAdmin{installErr: platform.ErrScreenAdminDeclined}
	f = newFeat(t, func(o *Options) { o.Admin = a })
	v := adminViewOf(t, as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":true}`, nil).Body.Bytes())
	if v.On || v.Installed || !strings.Contains(v.Error, "Windows didn't allow it") || f.cfg.Get().ScreenAdmin {
		t.Fatalf("declined: %+v (config %v)", v, f.cfg.Get().ScreenAdmin)
	}

	// accepted: set up once, on; then off and on again without another prompt
	a.installErr = nil
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":true}`, nil).Body.Bytes()); !v.On || !v.Installed || v.Error != "" {
		t.Fatalf("on: %+v", v)
	}
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":false}`, nil).Body.Bytes()); v.On || !v.Installed {
		t.Fatalf("off: %+v", v)
	}
	as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":true}`, nil)
	if a.installs != 2 || !f.cfg.Get().ScreenAdmin {
		t.Fatalf("installs %d (want 2: one declined, one accepted), config %v", a.installs, f.cfg.Get().ScreenAdmin)
	}
	if w := as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{}`, nil); w.Code != 400 {
		t.Fatalf("no on: %d", w.Code)
	}

	// set up without a password (a 5.1.0 setup, or the prompt closed): the view says so; setting one
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminGet, "GET", "/api/screen/admin", "", nil).Body.Bytes()); !v.On || v.Password {
		t.Fatalf("no password: %+v", v)
	}
	if !strings.Contains(as(localPeer, f.srv.screenAdminGet, "GET", "/api/screen/admin", "", nil).Body.String(), `"password":false`) {
		t.Fatal("the view doesn't say there is no password")
	}
	a.passwordErr = platform.ErrScreenAdminNoPassword
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPassword, "POST", "/api/screen/admin/password", "", nil).Body.Bytes()); v.Password || v.Error != "No new password was set" {
		t.Fatalf("password prompt closed: %+v", v)
	}
	a.passwordErr = platform.ErrScreenAdminDeclined
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPassword, "POST", "/api/screen/admin/password", "", nil).Body.Bytes()); v.Password || !strings.Contains(v.Error, "Windows didn't allow it") {
		t.Fatalf("password, UAC declined: %+v", v)
	}
	a.passwordErr = nil
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPassword, "POST", "/api/screen/admin/password", "", nil).Body.Bytes()); !v.Password || !v.On || v.Error != "" || a.passwords != 3 {
		t.Fatalf("password set: %+v (%d)", v, a.passwords)
	}
	// turning admin mode off keeps the password
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":false}`, nil).Body.Bytes()); v.On || !v.Password {
		t.Fatalf("off: %+v", v)
	}

	// remove: off and uninstalled (the password with it)
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminDelete, "DELETE", "/api/screen/admin", "", nil).Body.Bytes()); v.On || v.Installed || v.Password || a.uninstalls != 1 {
		t.Fatalf("delete: %+v, %d uninstalls", v, a.uninstalls)
	}
	// unsupported: no password endpoint either
	f = newFeat(t, func(o *Options) { o.Admin = &fakeAdmin{unsupported: true} })
	if v := adminViewOf(t, as(localPeer, f.srv.screenAdminPassword, "POST", "/api/screen/admin/password", "", nil).Body.Bytes()); v.Password || v.Error == "" {
		t.Fatalf("unsupported password: %+v", v)
	}
}

// adminFeat is a PC with admin mode on and a control session for the phone, not in admin mode yet; it returns the
// session token.
func adminFeat(t *testing.T, a *fakeAdmin) (*feat, *fakeScreen, string) {
	t.Helper()
	stubBanner(t)
	stubConsent(t, true)
	old := adminLeaseCheck
	adminLeaseCheck = 10 * time.Millisecond
	t.Cleanup(func() { adminLeaseCheck = old })
	normal := &fakeScreen{}
	f := newFeat(t, func(o *Options) { o.Screen, o.Admin = normal, a })
	f.cfg.Update(func(c *config.Config) error { c.ScreenAdmin = true; return nil })
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":true}`, nil)
	var out struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || out.Session == "" {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	f.srv.screenMu.Lock() // a session starts in admin mode only after the password (PROTOCOL 48.4)
	f.srv.ext().screen.byHash[auth.HashToken(out.Session)].admin = false
	f.srv.screenMu.Unlock()
	return f, normal, out.Session
}

func inputs(s *fakeScreen) int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.inputs) }

type adminChallenge struct {
	Error     string
	TriesLeft *int
	Challenge *struct {
		Salt  []byte
		Iter  int
		Nonce []byte
	}
}

// adminOn turns admin mode on for the session with proof (nil: none); → status and the answer.
func adminOn(t *testing.T, f *feat, tok string, proof []byte) (int, adminChallenge) {
	t.Helper()
	body := `{"on":true}`
	if proof != nil {
		body = `{"on":true,"proof":"` + base64.StdEncoding.EncodeToString(proof) + `"}`
	}
	w := as(phonePeer, f.srv.screenAdminSession, "POST", "/api/screen/admin/session?session="+tok, body, nil)
	var out adminChallenge
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// proofFor answers a challenge with password.
func proofFor(t *testing.T, ch adminChallenge, password string) []byte {
	t.Helper()
	if ch.Challenge == nil {
		t.Fatalf("no challenge: %+v", ch)
	}
	key, err := screenhelper.DeriveKey(password, ch.Challenge.Salt, ch.Challenge.Iter)
	if err != nil {
		t.Fatal(err)
	}
	return screenhelper.Proof(key, ch.Challenge.Nonce)
}

// login turns admin mode on for the session with the right password.
func login(t *testing.T, f *feat, tok string) {
	t.Helper()
	code, ch := adminOn(t, f, tok, nil)
	if code != 401 || ch.Error != "Admin password needed" {
		t.Fatalf("challenge: %d %+v", code, ch)
	}
	if code, out := adminOn(t, f, tok, proofFor(t, ch, vecPassword)); code != 200 {
		t.Fatalf("proof: %d %+v", code, out)
	}
}

func (f *feat) adminOf(tok string) bool {
	f.srv.screenMu.Lock()
	defer f.srv.screenMu.Unlock()
	ss, ok := f.srv.ext().screen.byHash[auth.HashToken(tok)]
	return ok && ss.admin
}

// The admin password (PROTOCOL 48.4): the route answers 401 with the helper's challenge, 403 for a wrong proof, 200
// for a right one; then the session's input and capture go through its authorised helper connection.
func TestScreenAdminPassword(t *testing.T) {
	a := &fakeAdmin{installed: true, screen: &fakeScreen{}}
	withPassword(t, a)
	f, normal, tok := adminFeat(t, a)
	var info struct{ Admin bool }
	json.Unmarshal(as(phonePeer, f.srv.screenInfo, "GET", "/api/screen/info", "", nil).Body.Bytes(), &info)
	if !info.Admin {
		t.Fatal("info: admin not available")
	}

	// a 5.1.0 viewer ({"on":true} only) and a new one alike: 401 with the challenge, admin mode stays off
	code, ch := adminOn(t, f, tok, nil)
	if code != 401 || ch.Error != "Admin password needed" || ch.Challenge == nil || ch.Challenge.Iter != vecIter ||
		base64.StdEncoding.EncodeToString(ch.Challenge.Salt) != vecSalt || len(ch.Challenge.Nonce) != 32 || f.adminOf(tok) {
		t.Fatalf("no proof: %d %+v", code, ch)
	}
	// wrong password: 403 with the tries left; the challenge is used up
	code, out := adminOn(t, f, tok, proofFor(t, ch, "not the password"))
	if code != 403 || out.Error != "Wrong admin password" || out.TriesLeft == nil || *out.TriesLeft != 4 || f.adminOf(tok) {
		t.Fatalf("wrong: %d %+v", code, out)
	}
	code, out = adminOn(t, f, tok, proofFor(t, ch, vecPassword)) // a proof for a challenge already answered
	if code != 401 || !strings.Contains(out.Error, "took too long") || out.Challenge == nil || f.adminOf(tok) {
		t.Fatalf("replayed challenge: %d %+v", code, out)
	}
	// right: admin mode on for this session, through its authorised connection
	if code, out := adminOn(t, f, tok, proofFor(t, out, vecPassword)); code != 200 || !f.adminOf(tok) {
		t.Fatalf("right: %d %+v", code, out)
	}
	if code, _ := adminOn(t, f, tok, nil); code != 200 { // already on: no new challenge
		t.Fatalf("on again: %d", code)
	}
	cancel, done := openStream(f, phonePeer, tok)
	waitUntil(t, func() bool { return f.streaming(tok) })
	if w := as(phonePeer, f.srv.screenInput, "POST", "/api/screen/input?session="+tok, `{"events":[{"t":"click"}]}`, nil); w.Code != 200 {
		t.Fatalf("input: %d %s", w.Code, w.Body)
	}
	if inputs(a.screen) != 1 || inputs(normal) != 0 {
		t.Fatalf("input went to helper %d, normal %d", inputs(a.screen), inputs(normal))
	}
	hash := auth.HashToken(tok)
	g, err := f.srv.screenForSession(true, hash).Open(platform.Monitor{Width: 64, Height: 48}, 1)
	if err != nil || a.screen.opened() != 1 {
		t.Fatalf("capture through the helper: %v (%d)", err, a.screen.opened())
	}
	g.Close() // the connection stays: the session's input uses it too
	if f.srv.lease(hash) == nil {
		t.Fatal("closing a capture closed the session's connection")
	}
	// another session (or none known) never uses it
	if _, err := f.srv.screenForSession(true, "another").Open(platform.Monitor{Width: 64, Height: 48}, 1); err != nil || a.screen.opened() != 1 {
		t.Fatal("another session captured through this one's connection")
	}

	// off for the session: the connection closes; on again asks again
	if w := as(phonePeer, f.srv.screenAdminSession, "POST", "/api/screen/admin/session?session="+tok, `{"on":false}`, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"admin":false`) {
		t.Fatalf("admin off: %d %s", w.Code, w.Body)
	}
	<-done
	cancel()
	if f.srv.lease(hash) != nil || f.srv.ScreenSessions() != 1 {
		t.Fatal("off kept the authorised connection (or ended the session)")
	}
	if code, _ := adminOn(t, f, tok, nil); code != 401 {
		t.Fatalf("on after off: %d", code)
	}

	// the session ends: its connection closes
	login(t, f, tok)
	c := f.srv.lease(hash)
	f.srv.endScreenSession(hash)
	waitUntil(t, func() bool { return f.srv.lease(hash) == nil })
	if err := c.Input(platform.Monitor{}, nil); !errors.Is(err, screenhelper.ErrGone) {
		t.Fatalf("the ended session's connection still works: %v", err)
	}
}

// Five wrong passwords lock admin mode out (429), counted by the helper across connections.
func TestScreenAdminLockout(t *testing.T) {
	a := &fakeAdmin{installed: true, screen: &fakeScreen{}}
	withPassword(t, a)
	f, _, tok := adminFeat(t, a)
	for i := 4; i >= 1; i-- {
		_, ch := adminOn(t, f, tok, nil)
		if code, out := adminOn(t, f, tok, proofFor(t, ch, "wrong password")); code != 403 || *out.TriesLeft != i {
			t.Fatalf("try: %d %+v", code, out)
		}
	}
	_, ch := adminOn(t, f, tok, nil)
	if code, out := adminOn(t, f, tok, proofFor(t, ch, "wrong password")); code != 429 || out.Error != "Too many wrong tries. Try again in 5 minutes" {
		t.Fatalf("fifth: %d %+v", code, out)
	}
	if code, out := adminOn(t, f, tok, nil); code != 429 || !strings.HasPrefix(out.Error, "Too many wrong tries. Try again in ") || f.adminOf(tok) {
		t.Fatalf("while locked: %d %+v", code, out)
	}
}

// 409 when admin mode is off, not set up, or has no password; 503 when the helper doesn't start; view-only 403.
func TestScreenAdminRefused(t *testing.T) {
	a := &fakeAdmin{installed: true, screen: &fakeScreen{}}
	f, _, tok := adminFeat(t, a)
	if code, out := adminOn(t, f, tok, nil); code != 409 || !strings.Contains(out.Error, "Set an admin password in Orbithread on Desk") {
		t.Fatalf("no password: %d %+v", code, out)
	}
	a.mu.Lock()
	a.password = true // the marker says so, but the helper has no record
	a.mu.Unlock()
	if code, out := adminOn(t, f, tok, nil); code != 409 || !strings.Contains(out.Error, "Set an admin password") {
		t.Fatalf("no record: %d %+v", code, out)
	}
	withPassword(t, a)
	a.mu.Lock()
	a.dialErr = errors.New("the admin screen helper didn't start")
	a.mu.Unlock()
	if code, out := adminOn(t, f, tok, nil); code != 503 || !strings.Contains(out.Error, "didn't start") {
		t.Fatalf("no helper: %d %+v", code, out)
	}
	as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":false}`, nil)
	if code, out := adminOn(t, f, tok, nil); code != 409 || !strings.Contains(out.Error, "Turn on Admin mode once in Orbithread on Desk") {
		t.Fatalf("admin mode off: %d %+v", code, out)
	}
	w := as(phonePeer, f.srv.screenSession, "POST", "/api/screen/session", `{"monitor":0,"control":false}`, nil)
	var view struct{ Session string }
	json.Unmarshal(w.Body.Bytes(), &view)
	f.cfg.Update(func(c *config.Config) error { c.ScreenAdmin = true; return nil })
	if code, out := adminOn(t, f, view.Session, nil); code != 403 {
		t.Fatalf("view-only: %d %+v", code, out)
	}
}

// Admin mode turned off on the PC ends it for running sessions and closes their connections.
func TestScreenAdminSwitch(t *testing.T) {
	a := &fakeAdmin{installed: true, screen: &fakeScreen{}}
	withPassword(t, a)
	f, normal, tok := adminFeat(t, a)
	login(t, f, tok)
	cancel, done := openStream(f, phonePeer, tok)
	defer func() { cancel(); <-done }()
	waitUntil(t, func() bool { return f.streaming(tok) })
	as(localPeer, f.srv.screenAdminPut, "PUT", "/api/screen/admin", `{"on":false}`, nil)
	if f.adminOf(tok) || f.srv.lease(auth.HashToken(tok)) != nil {
		t.Fatal("a session kept admin mode after it was turned off")
	}
	waitUntil(t, func() bool { return !f.streaming(tok) }) // handed over
	cancel2, done2 := openStream(f, phonePeer, tok)
	defer func() { cancel2(); <-done2 }()
	waitUntil(t, func() bool { return f.streaming(tok) })
	if w := as(phonePeer, f.srv.screenInput, "POST", "/api/screen/input?session="+tok, `{"events":[{"t":"click"}]}`, nil); w.Code != 200 {
		t.Fatalf("input: %d %s", w.Code, w.Body)
	}
	if inputs(normal) != 1 || inputs(a.screen) != 0 {
		t.Fatalf("input: normal %d, helper %d", inputs(normal), inputs(a.screen))
	}
}

// The helper gone: capture and input fall back to the normal screen.
func TestScreenAdminFallback(t *testing.T) {
	a := &fakeAdmin{installed: true, screen: &fakeScreen{}}
	withPassword(t, a)
	f, normal, tok := adminFeat(t, a)
	login(t, f, tok)
	hash := auth.HashToken(tok)
	s := f.srv.screenForSession(true, hash)
	g, err := s.Open(platform.Monitor{Width: 64, Height: 48}, 1)
	if err != nil {
		t.Fatal(err)
	}
	ag := g.(*adminGrabber)
	if _, err := ag.GrabRaw(); err != nil {
		t.Fatal(err)
	}
	ag.c.Close() // the helper's end goes away
	if _, err := ag.GrabRaw(); err != nil || ag.local == nil {
		t.Fatalf("after the helper stopped: %v (fallback %v)", err, ag.local != nil)
	}
	g.Close()
	if err := s.Input(platform.Monitor{}, []platform.InputEvent{{Kind: "click"}}); err != nil || inputs(normal) != 1 {
		t.Fatalf("input after the helper stopped: %v (%d)", err, inputs(normal))
	}
	if !strings.Contains(f.srv.admin().lastErr, "no authorised connection") {
		t.Fatalf("last error %q", f.srv.admin().lastErr)
	}
}

// A helper set up without an admin password (5.1.0 set it up so, and that copy serves programs running as the user)
// raises a security notification on this PC; with a password, without the helper, or where there is no admin mode,
// nothing.
func TestScreenAdminLeftOpenWarns(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    *fakeAdmin
		warn bool
	}{
		{"set up, no password", &fakeAdmin{installed: true}, true},
		{"set up, password", &fakeAdmin{installed: true, password: true}, false},
		{"not set up", &fakeAdmin{}, false},
		{"unsupported", &fakeAdmin{installed: true, unsupported: true}, false},
	} {
		f := newFeat(t, func(o *Options) { o.Admin = tc.a })
		if got := f.srv.warnAdminOpen(); got != tc.warn {
			t.Fatalf("%s: warned %v", tc.name, got)
		}
		notes := f.desk.all()
		if !tc.warn {
			if len(notes) != 0 {
				t.Fatalf("%s: %+v", tc.name, notes)
			}
			continue
		}
		if len(notes) != 1 || !notes[0].Security || !strings.Contains(notes[0].Text, "older Orbithread is still open to programs on this PC") ||
			!strings.Contains(notes[0].Text, "Set a password or remove admin mode") {
			t.Fatalf("%s: %+v", tc.name, notes)
		}
	}
}
