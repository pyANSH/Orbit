// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

func TestShotScan(t *testing.T) {
	t0 := time.Date(2026, 11, 5, 1, 0, 0, 0, time.UTC)
	var sc shotScan
	old := shotEntry{"old.png", 10, t0.Add(-time.Hour)}
	if got := sc.step([]shotEntry{old}, t0, time.Minute); got != nil {
		t.Fatalf("first listing sent %v", got)
	}
	a := shotEntry{"a.png", 100, t0}
	if got := sc.step([]shotEntry{old, a}, t0.Add(time.Second), time.Minute); got != nil {
		t.Fatalf("a new file went before it settled: %v", got)
	}
	grow := a
	grow.Size, grow.Mod = 200, t0.Add(time.Second)
	if got := sc.step([]shotEntry{old, grow}, t0.Add(2*time.Second), time.Minute); got != nil {
		t.Fatalf("a growing file went: %v", got)
	}
	if got := sc.step([]shotEntry{old, grow}, t0.Add(3*time.Second), time.Minute); len(got) != 1 || got[0] != "a.png" {
		t.Fatalf("settled file: %v", got)
	}
	if got := sc.step([]shotEntry{old, grow}, t0.Add(4*time.Second), time.Minute); got != nil {
		t.Fatalf("sent twice: %v", got)
	}
	// empty files wait; a file restored with an old time never goes
	empty, restored := shotEntry{"e.png", 0, t0}, shotEntry{"r.png", 5, t0.Add(-time.Hour)}
	for i := range 3 {
		if got := sc.step([]shotEntry{old, grow, empty, restored}, t0.Add(time.Duration(5+i)*time.Second), time.Minute); got != nil {
			t.Fatalf("step %d: %v", i, got)
		}
	}
	// deleted, then the same name again: a new screenshot
	sc.step([]shotEntry{old}, t0.Add(10*time.Second), time.Minute)
	again := shotEntry{"a.png", 50, t0.Add(10 * time.Second)}
	sc.step([]shotEntry{old, again}, t0.Add(11*time.Second), time.Minute)
	if got := sc.step([]shotEntry{old, again}, t0.Add(12*time.Second), time.Minute); len(got) != 1 {
		t.Fatalf("re-created name: %v", got)
	}
}

func TestShotDedupe(t *testing.T) {
	var d shotDedupe
	t0 := time.Now()
	if !d.first("k", t0, 10*time.Minute) || d.first("k", t0.Add(9*time.Minute), 10*time.Minute) {
		t.Fatal("dedupe within 10 min")
	}
	if !d.first("k", t0.Add(20*time.Minute), 10*time.Minute) || !d.first("other", t0, 10*time.Minute) {
		t.Fatal("dedupe kept too long or mixed keys")
	}
}

// testShot is a small opaque image; the same pixels as a PNG and as a 32-bit DIB with alpha 0 (as tools copy it).
func testShot() (*image.RGBA, []byte, []byte) {
	img := image.NewRGBA(image.Rect(0, 0, 5, 3))
	for y := range 3 {
		for x := range 5 {
			img.Set(x, y, color.RGBA{uint8(x * 40), uint8(y * 60), 7, 255})
		}
	}
	var pb bytes.Buffer
	png.Encode(&pb, img)
	dib := make([]byte, 40+5*3*4)
	dib[0], dib[4], dib[8], dib[12], dib[14] = 40, 5, 3, 1, 32
	for y := range 3 {
		for x := range 5 {
			c := img.RGBAAt(x, y)
			o := 40 + (2-y)*20 + x*4 // bottom-up
			dib[o], dib[o+1], dib[o+2], dib[o+3] = c.B, c.G, c.R, 0
		}
	}
	return img, pb.Bytes(), dib
}

func TestPixelKeySavedAndCopied(t *testing.T) {
	img, pngData, dib := testShot()
	dec, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	fromClip, err := platform.DecodeDIB(dib)
	if err != nil {
		t.Fatal(err)
	}
	if pixelKey(dec) != pixelKey(img) || pixelKey(fromClip) != pixelKey(img) {
		t.Fatal("the saved PNG and the copied bitmap of one snip must dedupe")
	}
	other := image.NewRGBA(image.Rect(0, 0, 5, 3))
	if pixelKey(other) == pixelKey(img) {
		t.Fatal("different pictures share a key")
	}
}

// pcShotEnv: a paired, reporting phone ph1 and the watched folder in a temp dir.
type pcShotEnv struct {
	*env
	watch string
}

func newPCShotEnv(t *testing.T) *pcShotEnv {
	t.Helper()
	e := &pcShotEnv{env: newEnv(t, func(o *Options, _ *registry.Options) { o.Screen = &fakeScreen{} }), watch: t.TempDir()}
	oldD, oldP, oldS := pcShotDirs, pcShotPoll, pcShotIsSystem
	pcShotDirs = func() []string { return []string{e.watch} }
	pcShotPoll = 10 * time.Millisecond
	pcShotIsSystem = func(p string) bool { return strings.HasSuffix(p, ".png") }
	t.Cleanup(func() {
		e.cfg.Update(func(c *config.Config) error { c.PCShots = config.PCShots{}; return nil }) // stops the watchers
		pcShotDirs, pcShotPoll, pcShotIsSystem = oldD, oldP, oldS
	})
	e.phone(t, "ph1")
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = true; return nil })
	return e
}

func (e *pcShotEnv) put(body string) (int, pcShotsView) {
	w := e.req("PUT", "/api/pc/screenshots", local, "session", body)
	var v pcShotsView
	json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v
}

// One switch, "on"; the devices are all that take images, whatever was picked before.
func TestPCShotsSettings(t *testing.T) {
	e := newPCShotEnv(t)
	if w := e.req("GET", "/api/pc/screenshots", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("a paired PC read the settings: %d", w.Code)
	}
	if w := e.asPhone(t, "ph1", "PUT", "/api/pc/screenshots", `{"on":false}`); w.Code != 403 {
		t.Fatalf("a phone changed the settings: %d", w.Code)
	}
	if code, _ := e.put(`{"on":"yes"}`); code != 400 {
		t.Errorf("on as text: %d", code)
	}
	code, v := e.put(`{"on":true}`)
	if code != 200 || !v.On || !slices.Contains(v.Targets, "ph1") || !slices.Contains(v.Targets, "peer1") || len(v.Folders) != 1 {
		t.Fatalf("PUT: %d %+v", code, v)
	}
	e.cfg.Update(func(c *config.Config) error { c.PCShots.Targets = []string{"ph1"}; return nil })
	if code, v = e.put(`{"targets":[]}`); code != 200 || !v.On || len(v.Targets) < 2 || len(e.cfg.Get().PCShots.Targets) != 1 {
		t.Fatalf("picked devices: %d %+v, stored %+v", code, v, e.cfg.Get().PCShots)
	}
	if !e.cfg.Get().PCShots.On || !e.srv.featureOn("pc-shots") {
		t.Fatal("not on")
	}
	// Part of "Files and photos": with files off, the phones see pc-shots off and nothing is watched.
	e.cfg.Update(func(c *config.Config) error { c.FeaturesOff = []string{"files"}; return nil })
	watching := func() bool { st := e.srv.pcs(); st.mu.Lock(); defer st.mu.Unlock(); return st.stop != nil }
	if off := e.srv.offFeatures(e.cfg.Get()); !slices.Contains(off, "pc-shots") || watching() {
		t.Fatalf("files off: off features %v, watching %v", off, watching())
	}
	e.cfg.Update(func(c *config.Config) error { c.FeaturesOff = nil; return nil })
	if !e.srv.featureOn("pc-shots") || !watching() {
		t.Fatal("files back on")
	}
	if code, v := e.put(`{"on":false}`); code != 200 || v.On || e.cfg.Get().PCShots.On || watching() {
		t.Fatalf("off: %d %+v", code, v)
	}
}

// waitClips collects the clips for ph1 until n arrived (or d passed); nothing may come as a file.
func (e *pcShotEnv) waitClips(t *testing.T, n int, d time.Duration) []model.Msg {
	t.Helper()
	var got []model.Msg
	for end := time.Now().Add(d); time.Now().Before(end) && len(got) < n; time.Sleep(20 * time.Millisecond) {
		for _, m := range e.inbox(t, "ph1") {
			switch m.Type {
			case model.MsgClipboard:
				got = append(got, m)
			case model.MsgPCShot, model.MsgShare:
				t.Errorf("a screenshot went as a file: %+v", m)
			}
		}
	}
	return got
}

// A new screenshot lands on every device's clipboard as a copied image: once, never as a file.
func TestPCShotDelivery(t *testing.T) {
	e := newPCShotEnv(t)
	if code, _ := e.put(`{"on":true}`); code != 200 {
		t.Fatal(code)
	}
	time.Sleep(50 * time.Millisecond) // the first listing
	_, data, _ := testShot()
	os.WriteFile(filepath.Join(e.watch, "Screenshot 2026-11-05 013210.png"), data, 0o600)
	os.WriteFile(filepath.Join(e.watch, "notes.txt"), []byte("x"), 0o600)
	msgs := e.waitClips(t, 1, 3*time.Second)
	if len(msgs) != 1 {
		t.Fatalf("want one clip, got %+v", msgs)
	}
	var b model.ClipboardBody
	json.Unmarshal(msgs[0].Body, &b)
	sum := sha256.Sum256(data)
	if b.Image == nil || !b.Auto || b.Image.Size != int64(len(data)) || b.Image.SHA256 != hex.EncodeToString(sum[:]) || b.Image.Via != "self1" ||
		b.Hash != mustKey(t, data) {
		t.Fatalf("clip %+v %+v", b, b.Image)
	}
	if w := e.asPhone(t, "ph1", "GET", "/api/files/"+b.Image.FileID, ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatalf("fetching it: %d", w.Code)
	}
	// the same pixels again (the Snipping Tool's copy, another name) within 10 min: not sent again
	img, _ := png.Decode(bytes.NewReader(data))
	var again bytes.Buffer
	(&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&again, img)
	os.WriteFile(filepath.Join(e.watch, "copy.png"), again.Bytes(), 0o600)
	if m := e.waitClips(t, 1, 400*time.Millisecond); len(m) != 0 {
		t.Fatalf("a duplicate went: %+v", m)
	}
	// one that clipboard sync already carried (copied, then saved) isn't sent twice
	shot := func(w int) []byte {
		var ob bytes.Buffer
		png.Encode(&ob, image.NewRGBA(image.Rect(0, 0, w, 2)))
		return ob.Bytes()
	}
	e.srv.clip.remember(mustKey(t, shot(7)))
	os.WriteFile(filepath.Join(e.watch, "copied.png"), shot(7), 0o600)
	if m := e.waitClips(t, 1, 400*time.Millisecond); len(m) != 0 {
		t.Fatalf("a copied one went twice: %+v", m)
	}
	// a link in the folder is never followed
	outside := filepath.Join(t.TempDir(), "secret.png")
	os.WriteFile(outside, shot(2), 0o600)
	if os.Symlink(outside, filepath.Join(e.watch, "link.png")) == nil {
		if m := e.waitClips(t, 1, 400*time.Millisecond); len(m) != 0 {
			t.Fatalf("followed a link: %+v", m)
		}
	}
	// clipboard sync off: nothing goes, though the setting stays on
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = false; return nil })
	e.srv.sendShotFile(outside)
	if m := e.waitClips(t, 1, 200*time.Millisecond); len(m) != 0 || !e.srv.featureOn("pc-shots") {
		t.Fatalf("sent with clipboard sync off: %+v", m)
	}
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = true; return nil })
	// off: nothing more goes
	e.put(`{"on":false}`)
	os.WriteFile(filepath.Join(e.watch, "later.png"), shot(3), 0o600)
	if m := e.waitClips(t, 1, 400*time.Millisecond); len(m) != 0 {
		t.Fatalf("sent while off: %+v", m)
	}
}

// A phone's old "off there" answer (PROTOCOL 31.1 until 5.2) is taken and does nothing.
func TestPCShotRefusedMsg(t *testing.T) {
	e := newPCShotEnv(t)
	e.put(`{"on":true}`)
	raw, _ := json.Marshal(map[string]any{"sha256": "ab", "name": "x.png", "status": 409, "error": "Off on Phone"})
	m, _ := json.Marshal(model.Msg{ID: "r1", Type: model.MsgPCShot, To: "self1", Body: raw})
	if w := e.asPhone(t, "ph1", "POST", "/api/msg", string(m)); w.Code != 200 {
		t.Fatalf("msg: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	if n := len(e.srv.Cards()); n != 0 || !e.cfg.Get().PCShots.On {
		t.Fatalf("%d cards, on %v", n, e.cfg.Get().PCShots.On)
	}
}

func TestInFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	os.WriteFile(filepath.Join(dir, "sub", "b.png"), []byte("x"), 0o600)
	out := filepath.Join(t.TempDir(), "c.png")
	os.WriteFile(out, []byte("x"), 0o600)
	link := filepath.Join(dir, "l.png")
	os.Symlink(out, link)
	for path, want := range map[string]bool{
		filepath.Join(dir, "a.png"):                  true,
		filepath.Join(dir, "sub", "b.png"):           false,
		filepath.Join(dir, "sub"):                    false,
		filepath.Join(dir, "..", filepath.Base(out)): false,
		out:                               false,
		link:                              false,
		dir:                               false,
		filepath.Join(dir, "missing.png"): false,
	} {
		if got := inFolder(dir, path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestLatestShot(t *testing.T) {
	e := newShotEnv(t)
	if w := e.req("GET", "/api/phone/screenshots/latest", local, "session", ""); w.Code != 404 {
		t.Fatalf("empty: %d", w.Code)
	}
	if w := e.phone("GET", "/api/phone/screenshots/latest", ""); w.Code != 403 {
		t.Fatalf("a phone read it: %d", w.Code)
	}
	if w := e.phone("POST", "/api/phone/screenshots/latest/open", ""); w.Code != 403 {
		t.Fatalf("a phone opened it: %d", w.Code)
	}
	if w := e.shot("Screenshot_1.png", testPNG(t)); w.Code != 200 {
		t.Fatalf("shot: %d %s", w.Code, w.Body)
	}
	dir := e.srv.shotFolder(e.cfg.Get().Screenshots)
	var l struct{ Name, Path, From string }
	w := e.req("GET", "/api/phone/screenshots/latest", local, "session", "")
	json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != 200 || l.Name != "Screenshot_1.png" || l.From != "Dev ph1" || filepath.Dir(l.Path) != dir {
		t.Fatalf("latest: %d %s", w.Code, w.Body)
	}
	// remembered outside the folder (a hand-edited state) or a newer link: never served
	e.srv.noteLatestShot(filepath.Join(t.TempDir(), "x.png"), "evil")
	out := filepath.Join(t.TempDir(), "secret.png")
	os.WriteFile(out, testPNG(t), 0o600)
	os.Symlink(out, filepath.Join(dir, "zz.png"))
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "zz.png"), future, future)
	w = e.req("GET", "/api/phone/screenshots/latest", local, "session", "")
	json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != 200 || l.Name != "Screenshot_1.png" || l.From != "" {
		t.Fatalf("fallback: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/phone/screenshots/latest/open", local, "session", ""); w.Code != 200 {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.opened) != 1 || e.opened[0] != filepath.Join(dir, "Screenshot_1.png") {
		t.Fatalf("opened %v", e.opened)
	}
}

func TestShotCardShow(t *testing.T) {
	e := newShotEnv(t)
	var shown []string
	old := shotShow
	shotShow = func(p string) error { shown = append(shown, p); return nil }
	t.Cleanup(func() { shotShow = old })
	if w := e.shot("a.png", testPNG(t)); w.Code != 200 {
		t.Fatal(w.Code)
	}
	cards := e.srv.Cards()
	if len(cards) != 1 || len(cards[0].Buttons) != 3 || cards[0].Buttons[0].ID != "copy" || !cards[0].Buttons[0].Primary ||
		cards[0].Buttons[1].Primary || cards[0].Buttons[2].ID != "show" { // Copy first (PROTOCOL 31.4)
		t.Fatalf("card %+v", cards)
	}
	e.srv.cardClicked(cards[0].ID, "show")
	if len(shown) != 1 || filepath.Base(shown[0]) != "a.png" {
		t.Fatalf("shown %v", shown)
	}
}

func TestShotPin(t *testing.T) {
	e := newShotEnv(t)
	var mu sync.Mutex
	var calls []string
	oldP, oldOS := shotPin, pinOS
	shotPin = func(dir string, pin bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, map[bool]string{true: "pin ", false: "unpin "}[pin]+filepath.Base(dir))
		return nil
	}
	pinOS = true
	t.Cleanup(func() { shotPin, pinOS = oldP, oldOS })
	e.shot("a.png", testPNG(t))
	e.srv.bg.Wait()
	e.shot("b.png", testPNG(t)) // once
	e.srv.bg.Wait()
	if w := e.req("PUT", "/api/phone/screenshots", local, "session", `{"save":false}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	e.srv.bg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(calls, ",") != "pin Orbit Screenshots,unpin Orbit Screenshots" || e.cfg.Get().Screenshots.Pinned != "" {
		t.Fatalf("calls %v, pinned %q", calls, e.cfg.Get().Screenshots.Pinned)
	}
}

// ---- POST /api/screen/shot ----

func grabEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Screen = &fakeScreen{} })
	e.cfg.Update(func(c *config.Config) error { c.Screen = true; return nil })
	oldL := screenLocked
	screenLocked = func() bool { return false }
	t.Cleanup(func() { screenLocked = oldL })
	return e
}

func TestScreenShotPerms(t *testing.T) {
	e := grabEnv(t)
	oldC := auth.Consent
	answer := false
	var asked []string
	auth.Consent = func(peer, perm, detail string) (bool, bool) { asked = append(asked, perm); return answer, false }
	t.Cleanup(func() { auth.Consent = oldC })

	e.setPerm("peer1", auth.PermScreenView, auth.Deny)
	if w := e.req("POST", "/api/screen/shot", tsPeer, testKey, `{}`); w.Code != 403 || len(asked) != 0 {
		t.Fatalf("deny: %d, asked %v", w.Code, asked)
	}
	e.setPerm("peer1", auth.PermScreenView, auth.Ask)
	if w := e.req("POST", "/api/screen/shot", tsPeer, testKey, `{}`); w.Code != 403 || len(asked) != 1 || asked[0] != auth.PermScreenView {
		t.Fatalf("ask refused: %d, asked %v", w.Code, asked)
	}
	answer = true
	w := e.req("POST", "/api/screen/shot", tsPeer, testKey, `{"format":"png"}`)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || sniffImage(w.Body.Bytes()) != "png" {
		t.Fatalf("ask allowed: %d %s", w.Code, w.Header())
	}
	cfg, _ := png.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if cfg.Width != 64 || cfg.Height != 48 {
		t.Fatalf("primary is %dx%d", cfg.Width, cfg.Height)
	}
	found := false
	for _, c := range e.srv.Cards() {
		found = found || c.Title == "Screenshot taken by Peer PC"
	}
	if !found {
		t.Fatalf("no island card: %+v", e.srv.Cards())
	}
	// a full island (e.g. a burst of phone screenshots' cards) can't push the notice out
	for i := range maxCards {
		e.srv.ShowCard(platform.IslandCard{ID: fmt.Sprint("shot:", i), Kind: "info", Until: time.Now().Add(time.Minute)}, nil)
	}
	if w := e.req("POST", "/api/screen/shot", tsPeer, testKey, `{}`); w.Code != 200 {
		t.Fatalf("grab, island full: %d", w.Code)
	}
	n := 0
	for _, c := range e.srv.Cards() {
		if c.Title == "Screenshot taken by Peer PC" {
			n++
		}
	}
	if cs := e.srv.Cards(); n != 2 || cs[0].Title != "Screenshot taken by Peer PC" || len(cs) > maxCards {
		t.Fatalf("island full: %d notices, %+v", n, cs)
	}
	// a phone (allow) and this PC's own dashboard; JPEG, one display, all of them
	if w := e.asPhone(t, "ph1", "POST", "/api/screen/shot", `{"format":"jpeg","display":"1"}`); w.Code != 200 || sniffImage(w.Body.Bytes()) != "jpg" {
		t.Fatalf("phone: %d %s", w.Code, w.Body.String()[:min(80, w.Body.Len())])
	}
	w = e.req("POST", "/api/screen/shot", local, "session", `{"display":"all"}`)
	cfg, _ = png.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if w.Code != 200 || cfg.Width != 96 || cfg.Height != 48 {
		t.Fatalf("all: %d %dx%d", w.Code, cfg.Width, cfg.Height)
	}
	for _, bad := range []string{`{"display":"9"}`, `{"display":"left"}`, `{"format":"gif"}`, `nope`} {
		if w := e.req("POST", "/api/screen/shot", local, "session", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	// screen control off on this PC
	e.cfg.Update(func(c *config.Config) error { c.Screen = false; return nil })
	if w := e.asPhone(t, "ph1", "POST", "/api/screen/shot", ``); w.Code != 403 {
		t.Fatalf("screen off: %d", w.Code)
	}
}

func TestScreenShotLockedAndRate(t *testing.T) {
	e := grabEnv(t)
	screenLocked = func() bool { return true }
	w := e.asPhone(t, "ph1", "POST", "/api/screen/shot", ``)
	if w.Code != 409 || errorOf(t, w) != "Desk is locked" {
		t.Fatalf("locked: %d %s", w.Code, w.Body)
	}
	screenLocked = func() bool { return false }
	for i := range 5 { // the locked try counted too
		if w := e.asPhone(t, "ph1", "POST", "/api/screen/shot", ``); w.Code != 200 {
			t.Fatalf("grab %d: %d", i, w.Code)
		}
	}
	if w := e.asPhone(t, "ph1", "POST", "/api/screen/shot", ``); w.Code != 429 {
		t.Fatalf("7th in a minute: %d", w.Code)
	}
	if w := e.req("POST", "/api/screen/shot", tsPeer, testKey, ``); w.Code != 200 { // per device
		t.Fatalf("another device: %d", w.Code)
	}
	if w := e.asPhone(t, "ph1", "POST", "/api/devices/self1/screen/shot", ``); w.Code != 403 {
		t.Fatalf("device route from a phone: %d", w.Code)
	}
}

func TestComposeShots(t *testing.T) {
	a, b := image.NewRGBA(image.Rect(0, 0, 4, 2)), image.NewRGBA(image.Rect(0, 0, 2, 3))
	a.Set(0, 0, color.RGBA{255, 0, 0, 255})
	b.Set(0, 0, color.RGBA{0, 255, 0, 255})
	mons := []platform.Monitor{{X: 0, Y: 0}, {X: -2, Y: 1}}
	out := composeShots([]*image.RGBA{a, b}, mons, true)
	if out.Rect.Dx() != 6 || out.Rect.Dy() != 4 || out.RGBAAt(2, 0).R != 255 || out.RGBAAt(0, 1).G != 255 {
		t.Fatalf("at desktop positions: %v", out.Rect)
	}
	out = composeShots([]*image.RGBA{a, b}, mons, false)
	if out.Rect.Dx() != 6 || out.Rect.Dy() != 3 || out.RGBAAt(0, 0).G != 255 || out.RGBAAt(2, 0).R != 255 {
		t.Fatalf("side by side: %v", out.Rect)
	}
}

// A grabbed PC screenshot keeps its seconds and the PC's name as is (PROTOCOL 31.2).
func TestGrabName(t *testing.T) {
	now := time.Date(2026, 11, 5, 15, 4, 5, 0, time.Local)
	for _, c := range []struct {
		dev  model.Device
		want string
	}{
		{model.Device{Name: "Desk PC"}, "Desk PC 2026-11-05 15.04.05.png"},
		{model.Device{Name: "100%25 PC/x:y"}, "100%25 PC xy 2026-11-05 15.04.05.png"},
		{model.Device{Name: `..\..\Lab`}, "Lab 2026-11-05 15.04.05.png"},
		{model.Device{ID: "pc9"}, "pc9 2026-11-05 15.04.05.png"},
	} {
		if got := grabName(c.dev, "png", now); got != c.want {
			t.Errorf("%q: %q, want %q", c.dev.Name, got, c.want)
		}
	}
}

func TestIOSImageOptIn(t *testing.T) {
	e := newPCShotEnv(t)
	e.put(`{"on":true}`)
	r := model.Report{ID: "ph1", Kind: "phone", OS: "ios"}
	e.reg.AddReport(r)
	img, data, _ := testShot()
	clip := func() error { return e.srv.sendClipImage("", []string{"ph1"}, data, img, true) }
	if clip() == nil {
		t.Fatal("old iPhone received a clip")
	}
	r.ClipImages = true
	e.reg.AddReport(r)
	if err := clip(); err != nil {
		t.Fatal(err)
	}
	if got := e.inbox(t, "ph1"); len(got) != 1 || got[0].Type != model.MsgClipboard {
		t.Fatalf("clip: %+v", got)
	}
	if _, phones := e.srv.shotRecipients(e.cfg.Get()); len(phones) != 0 {
		t.Fatal("screenshots are opt-in")
	}
	r.PCShots = true
	e.reg.AddReport(r)
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	e.srv.clip.remember(pixelKey(img))
	e.srv.sendShotFile(path)
	e.srv.sendShotFile(path)
	got := e.inbox(t, "ph1")
	if len(got) != 1 || got[0].Type != model.MsgPCShot {
		t.Fatalf("expected just the saved screenshot, got %+v", got)
	}
	var b model.PCShotBody
	sum := sha256.Sum256(data)
	if json.Unmarshal(got[0].Body, &b) != nil || b.SHA256 != hex.EncodeToString(sum[:]) || b.Via != e.cfg.ID() || b.Size != int64(len(data)) || !e.srv.clipDownloadOK(b.FileID, "ph1") || e.srv.clipDownloadOK(b.FileID, "peer1") {
		t.Fatalf("bad shot: %+v", b)
	}
	if err := clip(); err != nil {
		t.Fatal(err)
	}
	r.ClipImages = false
	e.reg.AddReport(r)
	if msgs := e.inbox(t, "ph1"); len(msgs) != 0 {
		t.Fatal("queued image after downgrade")
	}
}
