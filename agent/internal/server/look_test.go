// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// flatImage is a w×h image of one colour, its left half see-through when half is set.
func flatImage(w, h int, c color.NRGBA, half bool) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	if half {
		draw.Draw(m, image.Rect(0, 0, w/2, h), image.Transparent, image.Point{}, draw.Src)
	}
	return m
}

func pngOf(m image.Image) string {
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.String()
}

func jpegOf(m image.Image) string {
	var b bytes.Buffer
	jpeg.Encode(&b, m, nil)
	return b.String()
}

func lookAnswer(t *testing.T, w *httptest.ResponseRecorder) model.Look {
	t.Helper()
	var l model.Look
	if err := json.Unmarshal(w.Body.Bytes(), &l); w.Code != 200 || err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return l
}

// ifNone is a peer's GET with If-None-Match.
func (e *env) ifNone(target, etag string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://127.0.0.1:47800"+target, nil)
	r.RemoteAddr = tsPeer
	r.Header.Set("Authorization", "Bearer "+testKey)
	r.Header.Set("If-None-Match", etag)
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

func TestLookPicture(t *testing.T) {
	e := newEnv(t, nil)
	if w := e.req("GET", "/api/look/picture", tsPeer, testKey, ""); w.Code != 404 {
		t.Fatalf("no picture: %d", w.Code)
	}
	red := color.NRGBA{200, 30, 30, 255}
	first := lookAnswer(t, e.req("PUT", "/api/look/picture", tsPeer, testKey, pngOf(flatImage(2000, 1000, red, true))))
	if first.Picture == "" || len(first.Picture) > model.MaxLookID {
		t.Fatalf("look: %+v", first)
	}
	w := e.req("GET", "/api/look/picture", tsPeer, testKey, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("ETag") != `"`+first.Picture+`"` {
		t.Fatalf("picture: %d %v", w.Code, w.Header())
	}
	img, err := png.Decode(w.Body)
	if err != nil || img.Bounds().Dx() != 1600 || img.Bounds().Dy() != 800 {
		t.Fatalf("picture: %v %v", err, img.Bounds())
	}
	if _, _, _, a := img.At(10, 400).RGBA(); a != 0 {
		t.Error("the see-through half isn't")
	}
	if c := color.NRGBAModel.Convert(img.At(801, 400)).(color.NRGBA); c != red {
		t.Errorf("the edge changed colour: %v", c)
	}
	if w := e.ifNone("/api/look/picture", `"`+first.Picture+`"`); w.Code != 304 || w.Body.Len() != 0 {
		t.Errorf("same id: %d", w.Code)
	}
	if w := e.ifNone("/api/look/picture", `"older"`); w.Code != 200 {
		t.Errorf("another id: %d", w.Code)
	}

	// one without transparent parts is a JPEG, a new id, and the only file left, private
	second := lookAnswer(t, e.req("PUT", "/api/look/picture", local, "session", pngOf(flatImage(40, 30, red, false))))
	if w := e.req("GET", "/api/look/picture", tsPeer, testKey, ""); second.Picture == first.Picture || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("second: %+v %v", second, w.Header())
	}
	des, _ := os.ReadDir(e.srv.lookDir())
	if len(des) != 1 || des[0].Name() != second.Picture {
		t.Errorf("files: %v", des)
	} else if fi, _ := des[0].Info(); goos != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if st := e.reg.SelfStatus(); st.Look == nil || st.Look.Picture != second.Picture {
		t.Errorf("status: %+v", st.Look)
	}

	if l := lookAnswer(t, e.req("DELETE", "/api/look/picture", tsPeer, testKey, "")); l.Picture != "" {
		t.Errorf("deleted: %+v", l)
	}
	if des, _ := os.ReadDir(e.srv.lookDir()); len(des) != 0 || e.req("GET", "/api/look/picture", tsPeer, testKey, "").Code != 404 {
		t.Errorf("still there: %v", des)
	}
}

func TestLookPictureLimits(t *testing.T) {
	e := newEnv(t, nil)
	// a PNG that says it is w×h: refused by its header, before any of it is decoded
	claims := func(w, h uint32) string {
		b := []byte(pngOf(flatImage(1, 1, color.NRGBA{A: 255}, false)))
		for i := range 4 {
			b[16+i], b[20+i] = byte(w>>(24-8*i)), byte(h>>(24-8*i))
		}
		sum := crc32.ChecksumIEEE(b[12:29])
		for i := range 4 {
			b[29+i] = byte(sum >> (24 - 8*i))
		}
		return string(b)
	}
	for _, c := range []struct {
		what, body string
		code       int
	}{
		{"over 12 MB", strings.Repeat("x", lookPictureMax+1), 413},
		{"over 40 megapixels", claims(8000, 5001), 413},
		{"a progressive JPEG over 10 megapixels", "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xc2\x00\x11\x08\x0b\xb8\x0f\xa0\x03\x01\x11\x00\x02\x11\x00\x03\x11\x00", 413}, // 4000×3000
		{"sides that overflow", claims(1<<31-1, 1<<31-1), 0},
		{"not an image", "<svg/>", 400},
		{"empty", "", 400},
		{"cut short", pngOf(flatImage(50, 50, color.NRGBA{A: 255}, false))[:60], 400},
	} {
		w := e.req("PUT", "/api/look/picture", tsPeer, testKey, c.body)
		if w.Code != c.code && !(c.code == 0 && (w.Code == 400 || w.Code == 413)) {
			t.Errorf("%s: %d %s", c.what, w.Code, w.Body)
		}
	}
	if e.cfg.Get().Look.Picture != "" {
		t.Error("a refused picture was kept")
	}
}

func TestLookPermissions(t *testing.T) {
	e := newEnv(t, nil)
	e.setPerm("peer1", auth.PermFiles, auth.Deny)
	pic := pngOf(flatImage(4, 4, color.NRGBA{A: 255}, false))
	for _, c := range [][3]string{{"PUT", "/api/look", `{"form":"mini"}`}, {"PUT", "/api/look/picture", pic}, {"DELETE", "/api/look/picture", ""}} {
		if w := e.req(c[0], c[1], tsPeer, testKey, c[2]); w.Code != 403 {
			t.Errorf("%s %s without files: %d", c[0], c[1], w.Code)
		}
	}
	if w := e.req("GET", "/api/look/picture", tsPeer, testKey, ""); w.Code != 404 { // reading needs none
		t.Errorf("read: %d", w.Code)
	}
	if w := e.req("GET", "/api/look", tsPeer, testKey, ""); w.Code != 403 && w.Code != 401 {
		t.Errorf("the dashboard's route from another device: %d", w.Code)
	}
}

func TestLookForm(t *testing.T) {
	old := lookMachine
	lookMachine = func() platform.Machine {
		return platform.Machine{Form: "mini", Finish: "graphite", Model: "NUC11", Maker: "Intel"}
	}
	t.Cleanup(func() { lookMachine = old })
	e := newEnv(t, nil)
	if l := lookAnswer(t, e.req("GET", "/api/look", local, "session", "")); l != (model.Look{Form: "mini", Finish: "graphite", Model: "NUC11", Maker: "Intel", Devices: true, PhoneWallpapers: true}) {
		t.Errorf("found: %+v", l)
	}
	if l := lookAnswer(t, e.req("PUT", "/api/look", tsPeer, testKey, `{"form":"tower","finish":"black"}`)); l.Form != "tower" || l.Finish != "black" {
		t.Errorf("chosen: %+v", l)
	}
	if l := lookAnswer(t, e.req("PUT", "/api/look", tsPeer, testKey, `{"form":""}`)); l.Form != "mini" || l.Finish != "black" {
		t.Errorf("found again, the finish kept: %+v", l)
	}
	for _, body := range []string{`{"form":"phone"}`, `{"finish":"gold"}`, `{"form":"laptop","finish":"gold"}`} {
		if w := e.req("PUT", "/api/look", tsPeer, testKey, body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	if l := e.srv.look(); l.Form != "mini" {
		t.Errorf("a refused change: %+v", l)
	}
}

// A chassis that says nothing: the form is what the PC is set up as.
func TestLookFormOfKind(t *testing.T) {
	e := newEnv(t, nil)
	e.cfg.Update(func(c *config.Config) error { c.Kind = "pc"; return nil })
	if l := lookAnswer(t, e.req("GET", "/api/look", local, "session", "")); l.Form != "tower" {
		t.Errorf("a pc: %+v", l)
	}
	e.cfg.Update(func(c *config.Config) error { c.Kind = "laptop"; return nil })
	if l := e.srv.look(); l.Form != "laptop" {
		t.Errorf("a laptop: %+v", l)
	}
}

func TestLookWallpaper(t *testing.T) {
	file := filepath.Join(t.TempDir(), "wallpaper.png")
	write := func(c color.NRGBA) {
		if err := os.WriteFile(file, []byte(pngOf(flatImage(3200, 1800, c, false))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(color.NRGBA{20, 40, 160, 255})
	var looks, reads atomic.Int32
	oldEvery, oldWall, oldRead := lookEvery, lookWallpaper, lookRead
	lookEvery = 5 * time.Millisecond
	lookWallpaper = func() ([]string, bool) { looks.Add(1); return []string{file}, true }
	lookRead = func(p string) ([]byte, error) { reads.Add(1); return os.ReadFile(p) }
	var e *env
	stopped := func() { // nothing looks at the wallpaper any more
		t.Helper()
		time.Sleep(50 * time.Millisecond)
		n := looks.Load()
		time.Sleep(50 * time.Millisecond)
		if looks.Load() != n {
			t.Error("still looking")
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	unpair := func() { e.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil }) }
	t.Cleanup(func() {
		stop()
		stopped()
		lookEvery, lookWallpaper, lookRead = oldEvery, oldWall, oldRead
	})

	e = newEnv(t, nil)
	e.srv.startLook(ctx)
	id := func() string { return e.srv.look().Wallpaper }
	waitFor(t, "the wallpaper", func() bool { return id() != "" })
	first := id()
	w := e.req("GET", "/api/look/wallpaper", tsPeer, testKey, "")
	conf, err := jpeg.DecodeConfig(w.Body)
	if w.Code != 200 || w.Header().Get("ETag") != `"`+first+`"` || err != nil || conf.Width != 1600 || conf.Height != 900 {
		t.Fatalf("wallpaper: %d %v %v %+v", w.Code, w.Header(), err, conf)
	}
	if w := e.ifNone("/api/look/wallpaper", `"`+first+`"`); w.Code != 304 {
		t.Errorf("same id: %d", w.Code)
	}
	n := looks.Load()
	waitFor(t, "more looks", func() bool { return looks.Load() > n+2 })
	if reads.Load() != 1 {
		t.Errorf("an unchanged wallpaper was read %d times", reads.Load())
	}
	write(color.NRGBA{160, 40, 20, 255})
	os.Chtimes(file, time.Now(), time.Now().Add(time.Hour))
	waitFor(t, "the new wallpaper", func() bool { return id() != "" && id() != first })

	if w := e.req("PUT", "/api/config", local, "session", `{"look":{"wallpaper":false}}`); w.Code != 200 {
		t.Fatalf("sharing off: %d %s", w.Code, w.Body)
	}
	if id() != "" || e.req("GET", "/api/look/wallpaper", tsPeer, testKey, "").Code != 404 {
		t.Error("still shared")
	}
	stopped()
	e.req("PUT", "/api/config", local, "session", `{"look":{"wallpaper":true}}`)
	waitFor(t, "the wallpaper again", func() bool { return id() != "" })
	unpair()
	if id() != "" {
		t.Error("kept with nobody paired")
	}
	stopped()
}

func TestLookAgent(t *testing.T) {
	e := newEnv(t, nil)
	tok := linkTokenPrefix + strings.Repeat("a", 43)
	e.cfg.Update(func(c *config.Config) error { c.AgentLink = &config.AgentLink{Token: auth.HashToken(tok)}; return nil })
	pic := pngOf(flatImage(8, 8, color.NRGBA{A: 255}, false))
	if w := e.xreq("PUT", "/api/x/v1/look/picture", "", pic, "X-Orbit-Extension", "1"); w.Code != 401 {
		t.Errorf("without the token: %d", w.Code)
	}
	if l := lookAnswer(t, e.xreq("PUT", "/api/x/v1/look/picture", tok, pic, "X-Orbit-Extension", "1")); l.Picture == "" {
		t.Errorf("picture: %+v", l)
	}
	if l := lookAnswer(t, e.xreq("DELETE", "/api/x/v1/look/picture", tok, "", "X-Orbit-Extension", "1")); l.Picture != "" {
		t.Errorf("removed: %+v", l)
	}
	if raRoute("PUT /api/x/v1/look/picture") || raRoute("GET /api/x/v1/look") {
		t.Error("open to agents on other machines")
	}
}

// A photo a camera stored on its side comes out upright.
func TestLookOrientation(t *testing.T) {
	m := flatImage(40, 20, color.NRGBA{255, 255, 255, 255}, false)
	draw.Draw(m, image.Rect(0, 0, 20, 20), image.NewUniform(color.Black), image.Point{}, draw.Src) // the left half is black
	exif := "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"
	j := jpegOf(m)
	turned := j[:2] + "\xff\xe1\x00" + string(rune(len(exif)+2)) + exif + j[2:]
	out, err := lookImage([]byte(turned), false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || got.Bounds().Dx() != 20 || got.Bounds().Dy() != 40 {
		t.Fatalf("%v %v", err, got.Bounds())
	}
	top, _, _, _ := got.At(10, 5).RGBA() // 6 = turn it clockwise: the left half is on top now
	bottom, _, _, _ := got.At(10, 35).RGBA()
	if top > 0x4000 || bottom < 0xC000 {
		t.Errorf("top %x, bottom %x", top, bottom)
	}
	if bytes.Contains(out, []byte("Exif")) {
		t.Error("the metadata is still there")
	}
}

// A slow upload holds up nobody: the picture can be removed meanwhile.
func TestLookSlowUpload(t *testing.T) {
	e := newEnv(t, nil)
	body, send := io.Pipe()
	r := httptest.NewRequest("PUT", "/api/look/picture", body)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.srv.putLookPicture(httptest.NewRecorder(), r)
	}()
	io.WriteString(send, "\x89PNG") // it is being read
	if w := e.req("DELETE", "/api/look/picture", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("remove: %d", w.Code)
	}
	send.Close()
	<-done
}

// A wallpaper that can't be read is tried again, three times in all.
func TestLookWallpaperTriedAgain(t *testing.T) {
	file := filepath.Join(t.TempDir(), "w.png")
	if err := os.WriteFile(file, []byte(pngOf(flatImage(4, 4, color.NRGBA{A: 255}, false))), 0o600); err != nil {
		t.Fatal(err)
	}
	reads, fails := 0, 2
	oldWall, oldRead := lookWallpaper, lookRead
	t.Cleanup(func() { lookWallpaper, lookRead = oldWall, oldRead })
	e := newEnv(t, nil)
	// no watch runs here: the checks below are the only ones
	lookWallpaper = func() ([]string, bool) { return []string{file}, true }
	lookRead = func(p string) ([]byte, error) {
		if reads++; reads <= fails {
			return nil, errors.New("not now")
		}
		return os.ReadFile(p)
	}
	for range 4 {
		e.srv.checkWallpaper(t.Context())
	}
	if e.srv.look().Wallpaper == "" || reads != 3 {
		t.Errorf("wallpaper %q after %d reads", e.srv.look().Wallpaper, reads)
	}
}
