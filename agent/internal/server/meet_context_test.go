// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/voice"
)

func (me *meetEnv) ctxCall(t *testing.T, method, url, name string, body []byte) (int, meetCtxView) {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:47800/api/voice/meeting/context"+url, bytes.NewReader(body))
	r.RemoteAddr = local
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: me.session()})
	r.Header.Set("Content-Type", "application/json")
	if name != "" {
		r.Header.Set(nameHeader, name)
	}
	w := httptest.NewRecorder()
	me.srv.Handler().ServeHTTP(w, r)
	var out meetCtxView
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func officeZip(parts map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range parts {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

// What the owner gave before the meeting is in the session's first turn, which answers from it instead of searching;
// a change during the meeting is read in a silent turn, once; what is taken away is said.
func TestMeetContextSession(t *testing.T) {
	old := meetCtxNow
	meetCtxNow = 20 * time.Millisecond
	t.Cleanup(func() { meetCtxNow = old })
	se := newMeetSessEnv(t)
	meetPrepOn = true
	vt, err := se.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	vt.Write("Projects/Kestrel.md", "Kestrel ships in March.", "")
	if c, v := se.ctxCall(t, "PUT", "", "", []byte(`{"text":"Budget review. See [[Kestrel]]."}`)); c != 200 || v.Folder != meetCtxFolder {
		t.Fatal(c, v)
	}
	doc := officeZip(map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:p><w:r><w:t>The budget is </w:t></w:r><w:r><w:t>40k.</w:t></w:r></w:p></w:document>`})
	if c, _ := se.ctxCall(t, "POST", "/file", "Budget.docx", doc); c != 200 {
		t.Fatal(c)
	}
	if c, v := se.ctxCall(t, "POST", "/file", "Plan.pdf", []byte("%PDF-1.4 x")); c != 200 || len(v.Files) != 2 {
		t.Fatal(c, v)
	}
	if err := se.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	meetWait(t, "the first turn", func() bool { f := se.conv(0); return f != nil && len(f.questions()) == 1 })
	q := se.conv(0).questions()[0]
	for _, w := range []string{meetCtxHead, "Budget review.", "The budget is 40k.", "Kestrel ships in March.", "Plan.pdf", fmt.Sprintf(meetCtxPrep, "")} {
		if !strings.Contains(q, w) {
			t.Fatalf("no %q in\n%s", w, q)
		}
	}
	s := se.sess()
	pdf := filepath.Join(s.ctxDir, "Plan.pdf")
	if b, _ := os.ReadFile(pdf); string(b) != "%PDF-1.4 x" || !strings.Contains(q, "The file: "+pdf) {
		t.Fatalf("the PDF isn't there for Claude: %q\n%s", b, q)
	}
	// only the files' folder may be read, not the session's own (its token)
	if o := se.opts[0]; !slices.Contains(o.AddDirs, s.ctxDir) || slices.Contains(o.AddDirs, s.dir) {
		t.Fatal(o.AddDirs)
	}

	meetWait(t, "the first turn's end", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.silentOn == nil })
	se.ctxCall(t, "PUT", "", "", []byte(`{"text":"Hiring instead."}`))
	meetWait(t, "the change", func() bool { return len(se.conv(0).questions()) == 2 })
	if q := se.conv(0).questions()[1]; !strings.HasPrefix(q, meetCtxAgain) || !strings.Contains(q, "Hiring instead.") || strings.Contains(q, "Budget review") {
		t.Fatal(q)
	}
	if p := s.run.prompt(s, "", "And?"); p != "And?" && p != meetNoLines+"\n\nAnd?" && strings.Contains(p, "Hiring") {
		t.Fatalf("given twice: %s", p)
	}
	// a turn given up: the next one brings it again
	s.contextBack("")
	if p := s.run.prompt(s, "", "And?"); !strings.Contains(p, "Hiring instead.") {
		t.Fatal(p)
	}
	if c, v := se.ctxCall(t, "DELETE", "", "", nil); c != 200 || v.Text != "" || len(v.Files) != 0 {
		t.Fatal(c, v)
	}
	meetWait(t, "the removal", func() bool { n := se.conv(0).questions(); return strings.HasPrefix(n[len(n)-1], meetCtxGone) })
	if _, err := os.Stat(pdf); err == nil {
		t.Fatal("the PDF stayed after it was removed")
	}
}

// Kinds Claude can't read, names that lead out of the folder, too many files; two of one name both stay.
func TestMeetContextFiles(t *testing.T) {
	me := newMeetEnv(t, nil)
	if c, _ := me.ctxCall(t, "POST", "/file", "Numbers.xlsx", []byte("x")); c != 415 {
		t.Fatal(c)
	}
	if c, v := me.ctxCall(t, "POST", "/file", "..%2F..%2Fout.txt", []byte("one")); c != 200 || v.Files[0].Name != "out.txt" {
		t.Fatal(c, v)
	}
	if c, v := me.ctxCall(t, "POST", "/file", "out.txt", []byte("two")); c != 200 || len(v.Files) != 2 {
		t.Fatal(c, v)
	}
	if c, v := me.ctxCall(t, "DELETE", "?name=..%2F..%2Fconfig.json", "", nil); c != 200 || len(v.Files) != 2 {
		t.Fatal(c, v)
	}
	if c, v := me.ctxCall(t, "DELETE", "?name=out.txt", "", nil); c != 200 || len(v.Files) != 1 {
		t.Fatal(c, v)
	}
	for i := range meetCtxFiles - 1 {
		me.ctxCall(t, "POST", "/file", fmt.Sprintf("f%d.txt", i), []byte("x"))
	}
	if c, _ := me.ctxCall(t, "POST", "/file", "more.txt", []byte("x")); c != 409 {
		t.Fatal(c)
	}
}

func TestOfficeText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.pptx")
	sl := func(s string) string { return `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:t>` + s + `</a:t></a:p></p:sld>` }
	os.WriteFile(p, officeZip(map[string]string{"ppt/slides/slide10.xml": sl("Ten"), "ppt/slides/slide2.xml": sl("Two"), "ppt/slides/_rels/slide2.xml.rels": "<x/>"}), 0o600)
	if s, err := officeText(p); err != nil || s != "\nSlide 2\nTwo\n\nSlide 10\nTen\n" {
		t.Fatalf("%q %v", s, err)
	}
	os.WriteFile(p, []byte("not a zip"), 0o600)
	if _, err := officeText(p); err == nil {
		t.Fatal("no error")
	}
}

// A recorded meeting takes its context along, and its notes use it; one stopped within a minute leaves it.
func TestMeetContextKept(t *testing.T) {
	for _, secs := range []float64{5, 90} {
		re := newRecEnv(t)
		re.setSay(answers("# Budget\n\nDone."))
		re.ctxCall(t, "PUT", "", "", []byte(`{"text":"Priya Raman runs it."}`))
		if err := re.v.meetStart(); err != nil {
			t.Fatal(err)
		}
		r := re.v.meetNow()
		re.srv.cardClicked(recCardID, "start")
		r.rec.mu.Lock()
		r.rec.from -= int(secs * voice.Rate) // recording for that long
		r.rec.mu.Unlock()
		d := r.rec.dir
		re.v.meetStop("")
		re.v.meet.notes.Wait()
		_, v := re.ctxCall(t, "GET", "", "", nil)
		if secs < 60 {
			if v.Text == "" {
				t.Fatal("a short recording took the context")
			}
			continue
		}
		if v.Text != "" {
			t.Fatal("the context stayed", v)
		}
		kept, _ := filepath.Glob(filepath.Join(re.srv.vaultDir(), recMeetings, "*", meetCtxKept, meetCtxText))
		if len(kept) != 1 {
			t.Fatal(kept, d)
		}
		q := re.v.notesQuestion(recDone{dir: filepath.Dir(filepath.Dir(kept[0])), at: time.Now()}, claudecode.Options{}, "", notesSheets{}, false)
		if !strings.Contains(q, "Priya Raman runs it.") {
			t.Fatal(q)
		}
	}
}
