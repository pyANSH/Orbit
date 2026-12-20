// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/compat"
	"orbit/internal/config"
	"orbit/internal/model"
)

func TestCrossJunk(t *testing.T) {
	for name, want := range map[string]bool{".DS_Store": true, "._photo.jpg": true, "Icon\r": true, ".localized": true,
		"Thumbs.db": true, "desktop.ini": true, "Desktop.ini": true, "photo.jpg": false, ".gitignore": false, "Icon": false} {
		if got := crossJunk(name, false); got != want {
			t.Errorf("crossJunk(%q) = %v", name, got)
		}
	}
	if !crossJunk("$RECYCLE.BIN", true) || !crossJunk(".Trashes", true) || crossJunk("Photos", true) || crossJunk(".DS_Store", true) {
		t.Error("folders")
	}
}

// What a Windows PC and a Mac get from this PC (their pairs' compat profiles).
var (
	crossToWindows = compat.Lookup(compat.Mac, compat.Windows).Files
	crossToMac     = compat.Lookup(compat.Windows, compat.Mac).Files
)

func TestCrossNames(t *testing.T) {
	for in, want := range map[string]string{`A:B test`: `A／B test`, `Plan "B"?`: `Plan ＂B＂？`, `x<y>|*\z`: `x＜y＞｜＊＼z`,
		`ends.`: `ends．`, `plain.txt`: `plain.txt`, `...`: `...`} {
		got := crossNameTo(in, crossToWindows)
		if got != want {
			t.Errorf("to windows %q = %q, want %q", in, got, want)
		}
		if crossNameTo(in, crossToMac) != in {
			t.Errorf("to a Mac %q changed", in)
		}
		if runtime.GOOS == "darwin" && in != "..." {
			if back := crossNameHere(cleanName(got)); back != in {
				t.Errorf("back on a Mac %q → %q → %q", in, got, back)
			}
		}
	}
	if got := crossRelTo("Q: notes/sub?/a.txt", crossToWindows); got != "Q／ notes/sub？/a.txt" {
		t.Errorf("rel %q", got)
	}
}

func TestCrossLink(t *testing.T) {
	webloc := []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>URL</key><string>https://example.com/a?b=1&amp;c=2</string></dict></plist>`)
	rel, b, ok := crossLink("Links/Site.webloc", webloc, crossToWindows)
	if !ok || rel != "Links/Site.url" || !strings.Contains(string(b), "URL=https://example.com/a?b=1&c=2\r\n") {
		t.Fatalf("webloc → url: %v %q %q", ok, rel, b)
	}
	rel, b, ok = crossLink("Site.url", b, crossToMac)
	if !ok || rel != "Site.webloc" || weblocURL(b) != "https://example.com/a?b=1&c=2" {
		t.Fatalf("url → webloc: %v %q %q", ok, rel, b)
	}
	if _, _, ok := crossLink("x.webloc", webloc, crossToMac); ok {
		t.Error("a webloc going to a Mac was changed")
	}
	if _, _, ok := crossLink("run.url", []byte("[InternetShortcut]\r\nURL=file:///C:/Windows/System32/calc.exe\r\n"), crossToMac); ok {
		t.Error("a link that runs a file was turned into one")
	}
	if _, _, ok := crossLink("bad.webloc", []byte("not a plist"), crossToWindows); ok {
		t.Error("a broken webloc was turned into a link")
	}
}

// A folder going to Windows leaves the Mac's own files behind, gets names Windows takes, a .url for a .webloc, and
// keeps its files' times and hidden ones hidden. Arriving on a Mac, the names are the Mac's own again.
func TestShareFilesCrossSystems(t *testing.T) {
	e := newLinkEnv(t)
	tok := e.pair(t, "pc2", "pc", soundPCIP)
	if _, err := e.cfg.Update(func(c *config.Config) error { c.ShareMouse.Clipboard = true; return nil }); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = soundPCIP + ":50000"
		r.Host = "100.64.0.1:47800"
		r.Header.Set("Authorization", "Bearer "+tok)
		e.srv.Handler().ServeHTTP(w, r)
	}))
	defer front.Close()
	host, port, _ := net.SplitHostPort(front.Listener.Addr().String())
	pn, _ := strconv.Atoi(port)
	dev := model.Device{ID: "pc2", Name: "Desk", OS: "windows", Host: host, Port: pn, Online: true}
	e.srv.opt.Client = front.Client()
	stage := t.TempDir()
	oldDir, oldSet := clipDir, setClipFiles
	clipDir = func() string { return stage }
	setClipFiles = func([]string) error { return nil }
	t.Cleanup(func() { clipDir, setClipFiles = oldDir, oldSet })
	st := e.srv.smState()
	st.mu.Lock()
	st.ins["pc2"] = &shareInSession{}
	st.mu.Unlock()

	src := filepath.Join(t.TempDir(), "Trip: day 1")
	os.MkdirAll(filepath.Join(src, ".Trashes", "501"), 0o700)
	write := func(rel, body string) {
		os.WriteFile(filepath.Join(src, rel), []byte(body), 0o600)
	}
	write(".DS_Store", "junk")
	write("._photo.jpg", "junk")
	write(filepath.Join(".Trashes", "501", "old.jpg"), "junk")
	write("photo.jpg", "jpeg")
	write("what?.txt", "q")
	write(".notes", "hidden")
	write("Site.webloc", `<plist><dict><key>URL</key><string>https://example.com/</string></dict></plist>`)
	old := time.Date(2024, 3, 9, 10, 30, 0, 0, time.UTC)
	os.Chtimes(filepath.Join(src, "photo.jpg"), old, old)

	n, _, names, err := e.srv.shareFilesSend(context.Background(), dev, []string{src}, shareFilesAuto, maxClipFile, false)
	if err != nil || n != 4 {
		t.Fatalf("sent %d: %v", n, err)
	}
	if !slices.Equal(names, []string{crossNameTo("Trip: day 1", crossToWindows)}) {
		t.Fatalf("roots %q", names)
	}
	var got []string
	filepath.WalkDir(stage, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(stage, p)
			_, rel, _ = strings.Cut(filepath.ToSlash(rel), "/") // the batch's folder
			got = append(got, rel)
		}
		return nil
	})
	slices.Sort(got)
	// This test's receiver is this machine: on a Mac the Windows names are the Mac's own again.
	dir, q := crossNameHere(crossNameTo("Trip: day 1", crossToWindows)), crossNameHere(crossNameTo("what?.txt", crossToWindows))
	want := []string{dir + "/.notes", dir + "/Site.url", dir + "/photo.jpg", dir + "/" + q}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("arrived %q, want %q", got, want)
	}
	matches, _ := filepath.Glob(filepath.Join(stage, "*", dir, "photo.jpg"))
	if len(matches) != 1 {
		t.Fatal("photo.jpg not found")
	}
	if fi, err := os.Stat(matches[0]); err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("photo.jpg's time: %v", fi.ModTime())
	}
	url, _ := os.ReadFile(filepath.Join(filepath.Dir(matches[0]), "Site.url"))
	if !strings.Contains(string(url), "URL=https://example.com/") {
		t.Errorf("Site.url holds %q", url)
	}
	_ = auth.PermClipboard
}
