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
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/model"
)

const phoneAddr, phone2Addr = "100.64.1.7:50000", "100.64.1.8:50000"

// phoneUpload sends data as a paired phone through the resumable uploads (PROTOCOL 43.1): its fileId.
func phoneUpload(t *testing.T, e *env, remote, tok, name string, data []byte) string {
	t.Helper()
	w := e.req("POST", "/api/uploads", remote, tok, fmt.Sprintf(`{"name":%q,"size":%d,"to":%q}`, name, len(data), e.cfg.ID()))
	var up struct{ UploadID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &up) != nil {
		t.Fatalf("create %s: %d %s", name, w.Code, w.Body)
	}
	if w = e.req("PUT", "/api/uploads/"+up.UploadID+"?offset=0", remote, tok, string(data)); w.Code != 200 {
		t.Fatalf("put %s: %d %s", name, w.Code, w.Body)
	}
	sum := sha256.Sum256(data)
	w = e.req("POST", "/api/uploads/"+up.UploadID+"/done", remote, tok, `{"sha256":"`+hex.EncodeToString(sum[:])+`"}`)
	var fi struct {
		ID string `json:"fileId"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &fi) != nil || !validFileID(fi.ID) {
		t.Fatalf("done %s: %d %s", name, w.Code, w.Body)
	}
	return fi.ID
}

// phoneJPEG is a small picture of one colour.
func phoneJPEG(c uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 36))
	for i := range img.Pix {
		img.Pix[i] = c
	}
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// testSpeechWav is 80 s at 16 kHz mono: two stretches of speech the fake speech model reads as texts 1 and 2.
func testSpeechWav() []byte {
	var fr [][]float64
	for i := range 16000 * 80 {
		s := float64(i) / 16000
		x := 0.0
		switch {
		case s >= 1 && s < 37:
			x = float64(328) / 32768
		case s >= 40 && s < 76:
			x = float64(2*328) / 32768
		}
		fr = append(fr, []float64{x})
	}
	return testWav(16000, 1, "pcm16", fr)
}

// A phone records a test session with photos, a video and a mark, uploads the files and names them: the PC takes them
// (out of its uploads) into a meeting folder, makes the mark an issue with the photos around it and their sheet, reads
// it, writes the report, hands it to the routine chosen, and tells the phone. Asking again is the same meeting; another
// phone can't use those files, nor see the meeting; an unpaired device is refused; only routines that are on are
// offered.
func TestPhoneMeeting(t *testing.T) {
	stubDisk(t, 100<<30, new([]string))
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "the checkout total is wrong when I add a coupon", 2: "and the rest looks fine to me"}
	oldPoll, oldFF := catchPoll, importFFmpeg
	t.Cleanup(func() { catchPoll, importFFmpeg = oldPoll, oldFF })
	catchPoll = 10 * time.Millisecond
	importFFmpeg = func() []string { return nil }
	re.setSay(answers("# Checkout test\n\nThe total is wrong.\n\n## Issues\n\n### 1 Total\n\n```json\n" +
		`{"stories":[],"issues":[{"n":1,"title":"Total ignores the coupon","severity":"major","story":"","expected":"","actual":"","steps":[],"shots":[]}]}` +
		"\n```\n"))
	put := `{"routines":[{"id":"rfix1","name":"Fix what testing found","on":true,"when":"test","project":"/code/shop"},` +
		`{"id":"off1","name":"Sleeping","on":false,"when":"all","project":"/code/x"}]}`
	if code, body := re.call("PUT", "/api/meeting/routines", put); code != 200 {
		t.Fatalf("PUT routines: %d %s", code, body)
	}
	tok := re.pair(t, "phone1", "phone", "100.64.1.7")
	tok2 := re.pair(t, "phone2", "phone", "100.64.1.8")
	if w := re.req("POST", "/api/report", phoneAddr, tok, `{"id":"phone1","name":"Pixel"}`); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}

	// only the routines that are on
	w := re.req("GET", "/api/meeting/phone/routines", phoneAddr, tok, "")
	if w.Code != 200 || w.Body.String() != `{"routines":[{"id":"rfix1","name":"Fix what testing found","when":"test"}]}`+"\n" {
		t.Fatalf("routines: %d %q", w.Code, w.Body)
	}

	audio := phoneUpload(t, re.env, phoneAddr, tok, "rec.wav", testSpeechWav())
	video := phoneUpload(t, re.env, phoneAddr, tok, "rec.mp4", append([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00"), make([]byte, 64)...))
	ats := []int{60000, 10000, 20000, 21500} // out of order on purpose
	var photos []string
	for i, at := range ats {
		id := phoneUpload(t, re.env, phoneAddr, tok, fmt.Sprintf("p%d.jpg", i), phoneJPEG(uint8(40*i+20)))
		photos = append(photos, fmt.Sprintf(`{"fileId":%q,"at":%d}`, id, at))
	}
	started := time.Date(2026, 11, 3, 10, 15, 0, 0, time.Local).UnixMilli()
	body := func(client, audio string) string {
		return fmt.Sprintf(`{"client":%q,"title":"Checkout test","kind":"test","routine":"rfix1","started":%d,"duration":80000,`+
			`"audio":%q,"video":%q,"photos":[%s],"marks":[{"at":21000,"note":"total wrong"}],"camera":"video","device":"Pixel"}`,
			client, started, audio, video, strings.Join(photos, ","))
	}
	client := "0b7c1d1e-5d0e-4a4e-9a51-2f1f2b3c4d5e"

	// refused: unpaired, another phone's files, a photo out of the recording, a text file as the audio
	if w := re.req("POST", "/api/meeting/phone", "100.64.1.9:50000", "", body(client, audio)); w.Code != 401 && w.Code != 403 {
		t.Fatalf("unpaired: %d %s", w.Code, w.Body)
	}
	if w := re.req("POST", "/api/meeting/phone", phone2Addr, tok2, body("11111111-2222", audio)); w.Code != 404 {
		t.Fatalf("another phone's files: %d %s", w.Code, w.Body)
	}
	bad := strings.Replace(body("22222222-3333", audio), `"at":60000`, `"at":95000`, 1)
	if w := re.req("POST", "/api/meeting/phone", phoneAddr, tok, bad); w.Code != 400 || !strings.Contains(w.Body.String(), "outside") {
		t.Fatalf("photo out of time: %d %s", w.Code, w.Body)
	}
	txt := phoneUpload(t, re.env, phoneAddr, tok, "x.wav", []byte("not a wav at all, just words"))
	if w := re.req("POST", "/api/meeting/phone", phoneAddr, tok, body("33333333-4444", txt)); w.Code != 400 || !strings.Contains(w.Body.String(), "WAV") {
		t.Fatalf("not a wav: %d %s", w.Code, w.Body)
	}

	w = re.req("POST", "/api/meeting/phone", phoneAddr, tok, body(client, audio))
	var got struct{ ID string }
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID == "" {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	if !strings.HasPrefix(got.ID, "2026-11-03 10-15 Checkout test") {
		t.Fatalf("id %q", got.ID)
	}
	if w := re.req("POST", "/api/meeting/phone", phoneAddr, tok, body(client, audio)); w.Code != 202 || !strings.Contains(w.Body.String(), got.ID) {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
	if w := re.req("GET", "/api/meeting/phone/"+url.PathEscape(got.ID), phone2Addr, tok2, ""); w.Code != 404 {
		t.Fatalf("another phone's status: %d %s", w.Code, w.Body)
	}

	// the files left the uploads
	for _, id := range []string{audio, video} {
		if _, _, ok := re.srv.findFile(id); ok {
			t.Fatalf("upload %s still there", id)
		}
	}

	var dir string
	meetWait(t, "the hand-off", func() bool {
		for _, j := range re.v.jobsAll() {
			dir = j.dir
			return true
		}
		return false
	})
	for _, f := range []string{"source.mp4", recThemFile, "shots/0001.jpg", "shots/0004.jpg", "shots/issue-01-sheet.jpg",
		"shots/issue-01-moment.jpg", issuesFile, reportFile, jobBriefFile} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "source.wav")); err == nil {
		t.Error("source.wav kept beside audio-them.wav")
	}
	mk, _ := catchMarkOf(dir)
	if mk.Source != "phone" || mk.Device != "Pixel" || mk.Kind != meetKindTest || mk.Routine != "rfix1" || mk.Phone != got.ID {
		t.Fatalf("marker %+v", mk)
	}
	// the photos by their time: 0001 at 10 s, 0002 at 20 s, 0003 at 21.5 s
	st, _ := os.Stat(filepath.Join(dir, "shots", "0002.jpg"))
	if d := st.ModTime().Sub(time.UnixMilli(started)); d != 20*time.Second {
		t.Fatalf("0002.jpg's time %v", d)
	}
	list := issuesRead(dir)
	if len(list) != 1 || list[0].Source != "phone" || list[0].Said != "total wrong" || list[0].At != 21 ||
		list[0].Sheet != "issue-01-sheet.jpg" || list[0].Moment != "issue-01-moment.jpg" ||
		!slices.Equal(list[0].Shots, []string{"issue-01-sheet.jpg", "issue-01-moment.jpg", "0002.jpg", "0003.jpg"}) {
		t.Fatalf("issues %+v", list)
	}
	moment, _ := os.ReadFile(filepath.Join(dir, "shots", "issue-01-moment.jpg"))
	p3, _ := os.ReadFile(filepath.Join(dir, "shots", "0003.jpg"))
	if !bytes.Equal(moment, p3) {
		t.Fatal("the moment isn't the photo nearest the mark")
	}
	brief, _ := os.ReadFile(filepath.Join(dir, jobBriefFile))
	if !strings.Contains(string(brief), "recorded on a phone") {
		t.Fatalf("brief:\n%s", brief)
	}

	var st2 struct {
		State, Error, Title, Routine string
		Notes                        bool
	}
	meetWait(t, "done", func() bool {
		w := re.req("GET", "/api/meeting/phone/"+url.PathEscape(got.ID), phoneAddr, tok, "")
		json.Unmarshal(w.Body.Bytes(), &st2)
		return w.Code == 200 && st2.State == pmDone
	})
	if !st2.Notes || st2.Title != "Checkout test" || st2.Routine != "rfix1" || st2.Error != "" {
		t.Fatalf("status %+v", st2)
	}
	// the phone is told, once
	var alerts []model.AlertBody
	meetWait(t, "the phone's alert", func() bool {
		m, _ := re.srv.inbox.take("phone1", time.Now())
		for _, x := range m {
			if x.Type == model.MsgAlert {
				var a model.AlertBody
				json.Unmarshal(x.Body, &a)
				alerts = append(alerts, a)
			}
		}
		return len(alerts) > 0
	})
	if alerts[0].Text != "Notes ready for ‘Checkout test’" || alerts[0].Note == "" || alerts[0].DeviceID != "self1" {
		t.Fatalf("alert %+v", alerts[0])
	}
	// asked again after the notes (the folder renamed): still the same meeting
	if w := re.req("POST", "/api/meeting/phone", phoneAddr, tok, body(client, audio)); w.Code != 202 || !strings.Contains(w.Body.String(), got.ID) {
		t.Fatalf("again after: %d %s", w.Code, w.Body)
	}
}

// After a restart, a phone meeting being read is failed (nothing goes on with it) and the same client still answers
// the same id; the list survives on disk.
func TestPhoneMeetingRemembered(t *testing.T) {
	stubDisk(t, 100<<30, new([]string))
	re := newRecEnv(t)
	tok := re.pair(t, "phone1", "phone", "100.64.1.7")
	phoneMeets.Lock()
	phoneMeets.loaded = ""
	phoneMeets.list = nil
	phoneMeetsLoad()
	phoneMeets.list = append(phoneMeets.list, &phoneMeet{Client: "aaaaaaaa-bbbb", Device: "phone1", ID: "2026-01-01 10-00 X",
		Dir: filepath.Join(re.data, "2026-01-01 10-00 X"), State: pmReading, Ready: true, Created: time.Now()})
	phoneMeetsSave()
	phoneMeets.loaded = "" // as after a restart
	phoneMeets.list = nil
	phoneMeets.Unlock()
	w := re.req("GET", "/api/meeting/phone/"+url.PathEscape("2026-01-01 10-00 X"), phoneAddr, tok, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"failed"`) {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
}

// The files a request names are checked by their content.
func TestPhoneSniff(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, b, 0o600)
		return p
	}
	if why := phoneSniff(write("a.jpg", phoneJPEG(9)), "jpeg"); why != "" {
		t.Fatal(why)
	}
	if why := phoneSniff(write("b.jpg", []byte("<html>")), "jpeg"); why == "" {
		t.Fatal("html as a jpeg")
	}
	if why := phoneSniff(write("c.wav", testWav(44100, 2, "pcm16", [][]float64{{0, 0}, {0.1, 0.1}})), "wav"); why != "" {
		t.Fatal(why)
	}
	if why := phoneSniff(write("d.mp4", phoneJPEG(1)), "mp4"); why == "" {
		t.Fatal("jpeg as an mp4")
	}
}
