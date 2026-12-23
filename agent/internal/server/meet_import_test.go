// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/voice"
)

// testWav is a WAV file of frames (one value per channel each) at rate, as 16-bit PCM, 24-bit PCM or 32-bit float.
func testWav(rate, channels int, format string, frames [][]float64) []byte {
	bits, tag := 16, uint16(1)
	switch format {
	case "pcm24":
		bits = 24
	case "float":
		bits, tag = 32, 3
	}
	var data bytes.Buffer
	for _, fr := range frames {
		for c := range channels {
			x := fr[c]
			switch format {
			case "pcm24":
				v := int32(math.Round(x * (1 << 23)))
				data.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16)})
			case "float":
				binary.Write(&data, binary.LittleEndian, float32(x))
			default:
				binary.Write(&data, binary.LittleEndian, int16(math.Round(x*32768)))
			}
		}
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(4+8+16+8+4+8+data.Len()))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, tag)
	binary.Write(&b, binary.LittleEndian, uint16(channels))
	binary.Write(&b, binary.LittleEndian, uint32(rate))
	binary.Write(&b, binary.LittleEndian, uint32(rate*channels*bits/8))
	binary.Write(&b, binary.LittleEndian, uint16(channels*bits/8))
	binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.WriteString("LIST") // a chunk decoding skips
	binary.Write(&b, binary.LittleEndian, uint32(4))
	b.WriteString("INFO")
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(data.Len()))
	b.Write(data.Bytes())
	return b.Bytes()
}

func wavAll(t *testing.T, b []byte) []float32 {
	t.Helper()
	var out []float32
	if err := wavDecodeFrom(bytes.NewReader(b), func(s []float32) error { out = append(out, s...); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

// WAV files of other rates, channels and sample formats come out as 16 kHz mono: channels mixed, rates halved by
// averaging, raised by the line between samples.
func TestWavDecode(t *testing.T) {
	// 32 kHz stereo 16-bit: left 0.5, right 0.25 for 1 s, then -0.5 both
	var fr [][]float64
	for i := range 64000 {
		if i < 32000 {
			fr = append(fr, []float64{0.5, 0.25})
		} else {
			fr = append(fr, []float64{-0.5, -0.5})
		}
	}
	out := wavAll(t, testWav(32000, 2, "pcm16", fr))
	if len(out) != 32000 {
		t.Fatalf("32 kHz: %d samples", len(out))
	}
	if math.Abs(float64(out[100])-0.375) > 1e-4 || math.Abs(float64(out[20000])+0.5) > 1e-4 {
		t.Fatalf("32 kHz values %v %v", out[100], out[20000])
	}
	// 44.1 kHz mono 24-bit: a third fewer samples than… 16000 per second
	fr = fr[:0]
	for range 44100 {
		fr = append(fr, []float64{0.25})
	}
	out = wavAll(t, testWav(44100, 1, "pcm24", fr))
	if len(out) < 15999 || len(out) > 16001 || math.Abs(float64(out[8000])-0.25) > 1e-4 {
		t.Fatalf("44.1 kHz: %d samples, %v", len(out), out[8000])
	}
	// 8 kHz float: doubled, the in-between samples on the line
	fr = fr[:0]
	for i := range 8000 {
		fr = append(fr, []float64{float64(i%2) * 0.5})
	}
	out = wavAll(t, testWav(8000, 1, "float", fr))
	if len(out) < 15999 || len(out) > 16001 {
		t.Fatalf("8 kHz: %d samples", len(out))
	}
	if out[2] != 0.5 || out[4] != 0 || math.Abs(float64(out[3])-0.25) > 1e-6 {
		t.Fatalf("8 kHz values %v", out[:6])
	}
	if err := wavDecodeFrom(strings.NewReader("RIFF\x00\x00\x00\x00WAVEdata"), func([]float32) error { return nil }); err == nil {
		t.Fatal("no fmt chunk read")
	}
}

// importReq posts a recording to import.
func (re *recEnv) importReq(t *testing.T, name string, file []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(file)
	mw.Close()
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/voice/meeting/import", &body)
	r.RemoteAddr = local
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: re.session()})
	w := httptest.NewRecorder()
	re.srv.Handler().ServeHTTP(w, r)
	return w
}

// An imported WAV (32 kHz stereo) answers its id at once, becomes a recording with its kind and imported in the
// marker, the original kept as source.wav, its sound as audio-them.wav, and is read into transcript.md. Another format
// with no ffmpeg is refused with the words the page shows.
func TestImportWav(t *testing.T) {
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "the search box is slow", 2: "it should show results"} // no issue said: no report, the folder keeps its name
	oldPoll, oldFF := catchPoll, importFFmpeg
	t.Cleanup(func() { catchPoll, importFFmpeg = oldPoll, oldFF })
	catchPoll = 10 * time.Millisecond
	importFFmpeg = func() []string { return nil }

	if w := re.importReq(t, "talk.mp3", []byte("ID3 not really"), nil); w.Code != 400 || !strings.Contains(w.Body.String(), importNeedsFFmpeg) {
		t.Fatalf("mp3 with no ffmpeg: %d %s", w.Code, w.Body)
	}
	level := func(id int) float64 { return float64(id*328) / 32768 }
	var fr [][]float64
	for i := range 32000 * 12 {
		s := float64(i) / 32000
		x := 0.0
		switch {
		case s >= 1 && s < 4:
			x = level(1)
		case s >= 6 && s < 9:
			x = level(2)
		}
		fr = append(fr, []float64{x, x})
	}
	mod := time.Date(2026, 11, 3, 10, 15, 0, 0, time.Local)
	w := re.importReq(t, "checkout.wav", testWav(32000, 2, "pcm16", fr), map[string]string{"title": "Checkout test",
		"kind": "test", "modified": jsonInt(mod.UnixMilli())})
	var got struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 202 || !strings.HasPrefix(got.ID, "2026-11-03 10-15 Checkout test") {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	dir := re.v.recDirOf(got.ID)
	if dir == "" {
		t.Fatal("no folder")
	}
	mk, _ := catchMarkOf(dir)
	if mk.Kind != "test" || !mk.Imported || mk.Title != "Checkout test" || mk.Added == "" {
		t.Fatalf("marker %+v", mk)
	}
	meetWait(t, "the transcript", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, recTranscript))
		return strings.Contains(string(b), "it should show results")
	})
	b, _ := os.ReadFile(filepath.Join(dir, recTranscript))
	if !strings.Contains(string(b), "the search box is slow") || !strings.Contains(string(b), "imported") {
		t.Fatalf("transcript:\n%s", b)
	}
	if st, err := os.Stat(filepath.Join(dir, "source.wav")); err != nil || st.Size() < 32000*12*4 {
		t.Fatalf("source kept: %v", err)
	}
	f, err := recOpenWav(dir, recThemFile)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := wavLen(f)
	f.Close()
	if n != 12*voice.Rate {
		t.Fatalf("audio-them.wav: %d samples", n)
	}
	if got := importSources(dir); len(got) != 1 || got[0] != "source.wav" {
		t.Fatalf("sources %v", got)
	}
	l := re.list(t, "")
	found := false
	for _, m := range l.Meetings {
		if m.ID == got.ID {
			found = m.Kind == "test" && m.Imported
		}
	}
	if !found {
		t.Fatalf("list: %+v", l.Meetings)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }
