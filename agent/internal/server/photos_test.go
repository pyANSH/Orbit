// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// A tiny but valid PNG and JPEG signature are all sniffImage looks at.
var (
	phPNG  = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 32)...)
	phJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{2}, 64)...)
)

// photoReq waits for the next photos_req queued for the phone.
func (e *linkEnv) photoReq(t *testing.T) (model.Msg, model.PhotosReqBody) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _ := e.srv.inbox.take("ph1", time.Now())
		for _, m := range msgs {
			if m.Type == model.MsgPhotosReq {
				var b model.PhotosReqBody
				if err := json.Unmarshal(m.Body, &b); err != nil {
					t.Fatal(err)
				}
				return m, b
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no photos_req for the phone")
	return model.Msg{}, model.PhotosReqBody{}
}

// dash runs a dashboard request in the background; the result arrives on the channel.
func (e *linkEnv) dash(method, target, body string) chan *httptest.ResponseRecorder {
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { ch <- e.req(method, target, local, "session", body) }()
	return ch
}

func waitDash(t *testing.T, ch chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case w := <-ch:
		return w
	case <-time.After(5 * time.Second):
		t.Fatal("dashboard request never answered")
		return nil
	}
}

// phoneFile posts a photo's bytes for req as the paired phone.
func (e *linkEnv) phoneFile(req, name, ctype string, data []byte) *httptest.ResponseRecorder {
	r := e.phoneReq("POST", "/api/phone/photos/"+req+"/file", bytes.NewReader(data))
	r.Header.Set("Content-Type", ctype)
	r.Header.Set("X-Orbit-Name", name)
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

func reply(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Who may use which route: the phone's answers only from paired phones, the dashboard's only on this PC.
func TestPhotosAuth(t *testing.T) {
	e := newLinkEnv(t)
	for _, c := range []struct {
		name, method, path, remote, key, body string
		want                                  int
	}{
		{"PC answers", "POST", "/api/phone/photos/0123456789abcdef", tsPeer, testKey, `{}`, 403},
		{"session answers", "POST", "/api/phone/photos/0123456789abcdef", local, "session", `{}`, 403},
		{"PC file", "POST", "/api/phone/photos/0123456789abcdef/file", tsPeer, testKey, `x`, 403},
		{"no token", "POST", "/api/phone/photos/0123456789abcdef", phoneIP + ":1", "", `{}`, 401},
		{"unknown request", "POST", "/api/phone/photos/0123456789abcdef", phoneIP + ":1", e.tok, `{}`, 404},
		{"bad request id", "POST", "/api/phone/photos/ZZZ", phoneIP + ":1", e.tok, `{}`, 404},
		{"phone lists", "GET", "/api/devices/ph1/photos", phoneIP + ":1", e.tok, "", 403},
		{"PC lists", "GET", "/api/devices/ph1/photos", tsPeer, testKey, "", 403},
		{"PC saves", "POST", "/api/devices/ph1/photos/i1/save", tsPeer, testKey, "", 403},
		{"PC deletes", "POST", "/api/devices/ph1/photos/delete", tsPeer, testKey, `{"ids":["i1"]}`, 403},
		{"PC thumb", "GET", "/api/devices/ph1/photos/i1/thumb", tsPeer, testKey, "", 403},
		{"PC show", "POST", "/api/photos/show", tsPeer, testKey, `{"name":"a.jpg"}`, 403},
		{"not a phone", "GET", "/api/devices/peer1/photos", local, "session", "", 404},
		{"unknown device", "GET", "/api/devices/nope/photos", local, "session", "", 404},
		{"bad photo id", "GET", "/api/devices/ph1/photos/x1", local, "session", "", 400},
		{"bad photo id save", "POST", "/api/devices/ph1/photos/i1x/save", local, "session", "", 400},
		{"no thumb yet", "GET", "/api/devices/ph1/photos/i1/thumb", local, "session", "", 404},
	} {
		if w := e.req(c.method, c.path, c.remote, c.key, c.body); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
	}
}

// Paging parameters are checked before anything is asked of the phone.
func TestPhotosListParams(t *testing.T) {
	e := newLinkEnv(t)
	for _, q := range []string{"limit=0", "limit=101", "limit=x", "filter=docs", "before=" + strings.Repeat("1", 65), "before=a%20b", "before=%3Cx%3E"} {
		if w := e.req("GET", "/api/devices/ph1/photos?"+q, local, "session", ""); w.Code != 400 {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	if msgs, _ := e.srv.inbox.take("ph1", time.Now()); len(msgs) != 0 {
		t.Fatalf("asked the phone anyway: %v", msgs)
	}
}

// A page: the request goes to the phone as a local photos_req; its answer is cleaned (ids, names, types, the
// limit), the thumbnails stay on this PC, next pages on.
func TestPhotosList(t *testing.T) {
	e := newLinkEnv(t)
	ch := e.dash("GET", "/api/devices/ph1/photos?filter=camera&limit=3&before=1700000000000_42", "")
	m, b := e.photoReq(t)
	if m.Origin != model.OriginLocal || m.From != "self1" || m.To != "ph1" {
		t.Fatalf("photos_req from %s to %s origin %s", m.From, m.To, m.Origin)
	}
	if b.Op != "list" || b.Filter != "camera" || b.Limit != 3 || b.Before != "1700000000000_42" || len(b.Req) != 16 {
		t.Fatalf("body %+v", b)
	}
	taken := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	w := e.phone("POST", "/api/phone/photos/"+b.Req, reply(t, model.PhotosReply{Next: "1699999999000_7", Items: []model.PhotoItem{
		{ID: "i9", Name: "../PXL_1.jpg", Mime: "image/jpeg", W: 4000, H: 3000, Size: 123, Taken: taken, Thumb: phJPEG, Album: "Camera"},
		{ID: "i9", Name: "dup.jpg"},
		{ID: "x1", Name: "bad id"},
		{ID: "v8", Name: "clip.mp4", Mime: "text/html", DurMs: 3000, Thumb: []byte("<html>not an image</html>")},
		{ID: "i7", Name: "a.png", Mime: "image/png", DurMs: 5, Thumb: phPNG},
		{ID: "i6", Name: "over the limit.jpg"},
	}}))
	if w.Code != 200 {
		t.Fatalf("phone answer: %d %s", w.Code, w.Body)
	}
	res := waitDash(t, ch)
	if res.Code != 200 {
		t.Fatalf("list: %d %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), `"thumb"`) {
		t.Fatalf("thumbnail bytes went to the dashboard: %s", res.Body)
	}
	var out struct {
		Items []model.PhotoItem
		Next  string
	}
	json.Unmarshal(res.Body.Bytes(), &out)
	if len(out.Items) != 3 || out.Next != "1699999999000_7" {
		t.Fatalf("page %+v", out)
	}
	a, v, p := out.Items[0], out.Items[1], out.Items[2]
	if a.ID != "i9" || a.Name != "PXL_1.jpg" || !a.HasTh || !a.Taken.Equal(taken) || a.Album != "Camera" || a.Video {
		t.Errorf("first %+v", a)
	}
	if v.ID != "v8" || !v.Video || v.Mime != "" || v.HasTh || v.DurMs != 3000 {
		t.Errorf("video %+v", v)
	}
	if p.ID != "i7" || p.DurMs != 0 || !p.HasTh {
		t.Errorf("png %+v", p)
	}
	th := e.req("GET", "/api/devices/ph1/photos/i9/thumb", local, "session", "")
	if th.Code != 200 || th.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(th.Body.Bytes(), phJPEG) {
		t.Fatalf("thumb: %d %q", th.Code, th.Header().Get("Content-Type"))
	}
	if th := e.req("GET", "/api/devices/ph1/photos/v8/thumb", local, "session", ""); th.Code != 404 {
		t.Fatalf("a bad thumbnail was kept: %d", th.Code)
	}
	// The request was used up.
	if w := e.phone("POST", "/api/phone/photos/"+b.Req, `{}`); w.Code != 404 {
		t.Fatalf("second answer: %d", w.Code)
	}
}

// A request is bound to its phone and op: another phone, or a file for a list, never answers it.
func TestPhotosBinding(t *testing.T) {
	e := newLinkEnv(t)
	tok2 := e.pair(t, "ph2", "phone", "100.64.1.11")
	ch := e.dash("GET", "/api/devices/ph1/photos", "")
	_, b := e.photoReq(t)
	if b.Limit != 60 || b.Filter != "all" {
		t.Fatalf("defaults %+v", b)
	}
	if w := e.req("POST", "/api/phone/photos/"+b.Req, "100.64.1.11:1", tok2, `{"items":[]}`); w.Code != 404 {
		t.Fatalf("other phone answered: %d", w.Code)
	}
	if w := e.phoneFile(b.Req, "x.jpg", "image/jpeg", phJPEG); w.Code != 404 {
		t.Fatalf("file for a list: %d", w.Code)
	}
	if w := e.phone("POST", "/api/phone/photos/"+b.Req, `{"items":[]}`); w.Code != 200 {
		t.Fatalf("own answer: %d %s", w.Code, w.Body)
	}
	if res := waitDash(t, ch); res.Code != 200 || !strings.Contains(res.Body.String(), `"items":[]`) {
		t.Fatalf("empty page: %d %s", res.Code, res.Body)
	}
}

// A phone that refuses (sharing off) or never answers.
func TestPhotosRefusedAndTimeout(t *testing.T) {
	e := newLinkEnv(t)
	ch := e.dash("GET", "/api/devices/ph1/photos", "")
	_, b := e.photoReq(t)
	e.phone("POST", "/api/phone/photos/"+b.Req, `{"error":"Photos aren't shared with Desk. Turn it on in Orbithread on the phone.","status":403}`)
	if res := waitDash(t, ch); res.Code != 403 || !strings.Contains(res.Body.String(), "aren't shared with Desk") {
		t.Fatalf("refused: %d %s", res.Code, res.Body)
	}
	ch = e.dash("GET", "/api/devices/ph1/photos", "")
	_, b = e.photoReq(t)
	e.phone("POST", "/api/phone/photos/"+b.Req, `{"error":"odd","status":200}`)
	if res := waitDash(t, ch); res.Code != 502 {
		t.Fatalf("odd status: %d %s", res.Code, res.Body)
	}

	old := photoListWait
	photoListWait = 50 * time.Millisecond
	t.Cleanup(func() { photoListWait = old })
	res := e.req("GET", "/api/devices/ph1/photos", local, "session", "")
	if res.Code != 504 || !strings.Contains(res.Body.String(), "didn't answer") {
		t.Fatalf("timeout: %d %s", res.Code, res.Body)
	}
	_, b = e.photoReq(t)
	if w := e.phone("POST", "/api/phone/photos/"+b.Req, `{"items":[]}`); w.Code != 404 {
		t.Fatalf("a late answer was taken: %d", w.Code)
	}
}

// Viewing streams the phone's upload straight to the dashboard, as a type it may show.
func TestPhotoView(t *testing.T) {
	e := newLinkEnv(t)
	ch := e.dash("GET", "/api/devices/ph1/photos/i5", "")
	_, b := e.photoReq(t)
	if b.Op != "get" || b.ID != "i5" || !b.View {
		t.Fatalf("body %+v", b)
	}
	if w := e.phoneFile(b.Req, "PXL%201.heic", "image/jpeg", phJPEG); w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	res := waitDash(t, ch)
	if res.Code != 200 || !bytes.Equal(res.Body.Bytes(), phJPEG) || res.Header().Get("Content-Type") != "image/jpeg" ||
		res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("view: %d %v", res.Code, res.Header())
	}
	// A type the dashboard shouldn't render goes out as bytes to download.
	ch = e.dash("GET", "/api/devices/ph1/photos/i6", "")
	_, b = e.photoReq(t)
	e.phoneFile(b.Req, "x.html", "text/html", []byte("<script>alert(1)</script>"))
	if res := waitDash(t, ch); res.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("html served as %q", res.Header().Get("Content-Type"))
	}
	// ?original=1 (a tile dragged out): the original, as an attachment.
	ch = e.dash("GET", "/api/devices/ph1/photos/i9?original=1", "")
	_, b = e.photoReq(t)
	if b.View {
		t.Fatal("original asked for a view copy")
	}
	e.phoneFile(b.Req, "IMG.heic", "image/heic", phJPEG)
	if res := waitDash(t, ch); !strings.HasPrefix(res.Header().Get("Content-Disposition"), "attachment;") ||
		res.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("original: %v", res.Header())
	}
	// A JSON answer to a get is a refusal (or a phone that sent no file).
	ch = e.dash("GET", "/api/devices/ph1/photos/i7", "")
	_, b = e.photoReq(t)
	e.phone("POST", "/api/phone/photos/"+b.Req, `{"error":"That photo is gone","status":404}`)
	if res := waitDash(t, ch); res.Code != 404 || !strings.Contains(res.Body.String(), "gone") {
		t.Fatalf("gone: %d %s", res.Code, res.Body)
	}
	ch = e.dash("GET", "/api/devices/ph1/photos/i8", "")
	_, b = e.photoReq(t)
	e.phone("POST", "/api/phone/photos/"+b.Req, `{}`)
	if res := waitDash(t, ch); res.Code != 502 {
		t.Fatalf("no file: %d %s", res.Code, res.Body)
	}
}

// Saving goes into Downloads\Orbit under a safe, unique name; the original, not a view copy.
func TestPhotoSave(t *testing.T) {
	e := newLinkEnv(t)
	dir := e.srv.downloadsDir()
	for i, c := range []struct{ name, mime, want string }{
		{"PXL_1.jpg", "image/jpeg", "PXL_1.jpg"},
		{"PXL_1.jpg", "image/jpeg", "PXL_1 (1).jpg"},
		{"..%2F..%2Fevil.jpg", "image/jpeg", "evil.jpg"},
		{"run.exe", "image/jpeg", "run.exe.download"},
		{"", "video/mp4", "Photo v3.mp4"},
		{"con.jpg", "image/jpeg", "_con.jpg"},
	} {
		id := "i1"
		if c.mime == "video/mp4" {
			id = "v3"
		}
		ch := e.dash("POST", "/api/devices/ph1/photos/"+id+"/save", "")
		_, b := e.photoReq(t)
		if b.View || b.ID != id {
			t.Fatalf("%d: body %+v", i, b)
		}
		if w := e.phoneFile(b.Req, c.name, c.mime, phJPEG); w.Code != 200 {
			t.Fatalf("%d: upload %d %s", i, w.Code, w.Body)
		}
		res := waitDash(t, ch)
		var out struct{ Name, Path string }
		json.Unmarshal(res.Body.Bytes(), &out)
		if res.Code != 200 || out.Name != c.want || filepath.Dir(out.Path) != dir {
			t.Fatalf("%d: %d %s (want %s in %s)", i, res.Code, res.Body, c.want, dir)
		}
		if got, _ := os.ReadFile(out.Path); !bytes.Equal(got, phJPEG) {
			t.Fatalf("%d: saved bytes differ", i)
		}
	}
}

// Show in folder: only a plain file directly in Downloads\Orbit.
func TestPhotoShowPath(t *testing.T) {
	e := newLinkEnv(t)
	var shown []string
	old := photoShow
	photoShow = func(p string) error { shown = append(shown, p); return nil }
	t.Cleanup(func() { photoShow = old })
	dir := e.srv.downloadsDir()
	os.WriteFile(filepath.Join(dir, "a.jpg"), phJPEG, 0o600)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	os.WriteFile(filepath.Join(filepath.Dir(dir), "outside.jpg"), phJPEG, 0o600)
	link := filepath.Join(dir, "link.jpg")
	symlinked := os.Symlink(filepath.Join(filepath.Dir(dir), "outside.jpg"), link) == nil
	for _, c := range []struct {
		name string
		want int
	}{
		{"a.jpg", 200}, {"", 404}, {"missing.jpg", 404}, {"sub", 404}, {"../outside.jpg", 404}, {"sub/../a.jpg", 404},
		{`..\a.jpg`, 404}, {"run.exe", 404}, {"link.jpg", 404},
	} {
		if c.name == "link.jpg" && !symlinked {
			continue
		}
		if w := e.req("POST", "/api/photos/show", local, "session", reply(t, map[string]string{"name": c.name})); w.Code != c.want {
			t.Errorf("%q: %d %s", c.name, w.Code, w.Body)
		}
	}
	if len(shown) != 1 || shown[0] != filepath.Join(dir, "a.jpg") {
		t.Fatalf("shown %v", shown)
	}
}

// Deleting: ids are checked here, the phone's user decides, only ids that were asked come back.
func TestPhotosDelete(t *testing.T) {
	e := newLinkEnv(t)
	for _, body := range []string{`{"ids":[]}`, `{"ids":["x1"]}`, `{}`, reply(t, map[string]any{"ids": make([]string, 101)})} {
		if w := e.req("POST", "/api/devices/ph1/photos/delete", local, "session", body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	e.srv.photos().thumbs.put("ph1", "i2", phJPEG)
	ch := e.dash("POST", "/api/devices/ph1/photos/delete", `{"ids":["i2","v3","i2"]}`)
	_, b := e.photoReq(t)
	if b.Op != "delete" || len(b.IDs) != 2 {
		t.Fatalf("body %+v", b)
	}
	e.phone("POST", "/api/phone/photos/"+b.Req, `{"deleted":["i2","i99"]}`)
	res := waitDash(t, ch)
	if res.Code != 200 || strings.TrimSpace(res.Body.String()) != `{"deleted":["i2"]}` {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if e.srv.photos().thumbs.get("ph1", "i2") != nil {
		t.Fatal("the deleted photo's thumbnail is still kept")
	}
	ch = e.dash("POST", "/api/devices/ph1/photos/delete", `{"ids":["i4"]}`)
	_, b = e.photoReq(t)
	e.phone("POST", "/api/phone/photos/"+b.Req, `{"error":"Not deleted","status":409}`)
	if res := waitDash(t, ch); res.Code != 409 {
		t.Fatalf("declined: %d %s", res.Code, res.Body)
	}
}

// Phones never ask each other (or a PC) for photos through this PC.
func TestPhotosReqOnlyFromPCs(t *testing.T) {
	e := newLinkEnv(t)
	m := `{"id":"0123456789abcdef","type":"photos_req","to":"ph1","body":{"op":"list","req":"0123456789abcdef"}}`
	if w := e.phone("POST", "/api/msg", m); w.Code != 403 {
		t.Fatalf("phone sent photos_req: %d %s", w.Code, w.Body)
	}
}

// Too many waiting requests for one phone → 429; the thumbnail cache stays within its budget; unpairing forgets.
func TestPhotosLimits(t *testing.T) {
	e := newLinkEnv(t)
	h := e.srv.photos()
	now := time.Now()
	for i := 0; i < maxPhotoReqs; i++ {
		if _, aerr := h.open("ph1", "list", time.Minute, now); aerr != nil {
			t.Fatal(aerr.msg)
		}
	}
	if _, aerr := h.open("ph1", "list", time.Minute, now); aerr == nil || aerr.code != http.StatusTooManyRequests {
		t.Fatalf("no limit: %v", aerr)
	}
	if _, aerr := h.open("ph1", "list", time.Minute, now.Add(2*time.Minute)); aerr != nil {
		t.Fatal("expired requests still count")
	}
	big := make([]byte, 1<<20)
	for i := range 60 {
		h.thumbs.put("ph1", "i"+string(rune('0'+i%10))+string(rune('0'+i/10)), big)
	}
	if h.thumbs.bytes > photoCacheBytes || h.thumbs.get("ph1", "i00") != nil || h.thumbs.get("ph1", "i95") == nil {
		t.Fatalf("cache %d bytes", h.thumbs.bytes)
	}
	e.cfg.Update(func(c *config.Config) error {
		c.Devices = c.Devices[:len(c.Devices)-1] // ph1 was paired last
		return nil
	})
	if _, ok := e.cfg.Get().Device("ph1"); ok {
		t.Fatal("ph1 still paired")
	}
	if h.thumbs.get("ph1", "i95") != nil || h.thumbs.bytes != 0 {
		t.Fatal("thumbnails of an unpaired phone kept")
	}
}
