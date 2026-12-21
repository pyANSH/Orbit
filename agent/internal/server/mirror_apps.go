// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"orbit/internal/adb"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// On the phone mirror (PROTOCOL 24): files dropped on the viewer go into the phone's Download folder (adb push,
// then the phone's media scanner), and the phone's apps are listed and started from the viewer. Both ask the
// injector questions over its stdin (one at a time) and read its answer lines.

const maxPush = 2 << 30 // one file dropped on the phone, at most 2 GB

// Swapped by tests.
var (
	mirrorPushDir  = func() string { return filepath.Join(platform.DataDir(), "adb-push") }
	mirrorAskShort = 6 * time.Second  // exists, icon, scan
	mirrorAskLong  = 30 * time.Second // apps (labels load one by one), launch
	pushBase       = 2 * time.Minute  // adb push's time limit: this plus pushRate
	pushRate       = int64(256 << 10) // … at this many bytes a second (slow Wi-Fi)
)

const (
	maxPhoneApps = 3000
	maxIconBytes = 64 << 10
	maxIcons     = 1000
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/devices/{id}/mirror/push", s.localOnly(s.mirrorPush))
		s.mux.Handle("GET /api/devices/{id}/mirror/apps", s.localOnly(s.mirrorApps))
		s.mux.Handle("POST /api/devices/{id}/mirror/launch", s.localOnly(s.mirrorLaunch))
		s.mux.Handle("GET /api/devices/{id}/mirror/icon", s.localOnly(s.mirrorIcon))
	})
}

// ---- questions to the injector --------------------------------------------------------------------------------

// injectorReplyVerbs start the injector's answer lines (PROTOCOL 24); an injector that doesn't know a question
// answers "error unknown command: <verb>".
var injectorReplyVerbs = map[string]bool{"app": true, "apps": true, "launched": true, "launch-failed": true, "icon": true, "exists": true, "scanned": true}

func isInjectorReply(l string) bool {
	verb, _, _ := strings.Cut(strings.TrimSpace(l), " ")
	return injectorReplyVerbs[verb] || strings.HasPrefix(l, "error unknown command: ")
}

// reply hands an answer line to the question waiting for it; dropped when none is (or it's far behind).
func (m *mirror) reply(l string) {
	select {
	case m.replies <- strings.TrimSpace(l):
	default:
	}
}

var (
	errAskTimeout = errors.New("the phone didn't answer in time")
	errOldApp     = errors.New("Orbithread on the phone is too old for this — update it")
)

// ask writes one question and passes each answer line to each until it returns done (or an error).
func (m *mirror) ask(ctx context.Context, line string, timeout time.Duration, each func(l string) (done bool, err error)) error {
	m.qMu.Lock()
	defer m.qMu.Unlock()
	for len(m.replies) > 0 { // late answers to a question that timed out
		<-m.replies
	}
	verb, _, _ := strings.Cut(line, " ")
	if err := m.send([]string{line}); err != nil {
		return err
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	alive := time.NewTicker(250 * time.Millisecond) // the injector stopped: no answer will come
	defer alive.Stop()
	for {
		select {
		case <-alive.C:
			m.inMu.Lock()
			in, why := m.in, m.inWhy
			m.inMu.Unlock()
			if in == nil {
				return fmt.Errorf("%w: %s", errNoInput, why)
			}
		case l := <-m.replies:
			if l == "error unknown command: "+verb {
				return errOldApp
			}
			if done, err := each(l); done || err != nil {
				return err
			}
		case <-t.C:
			return errAskTimeout
		case <-ctx.Done():
			return ctx.Err()
		case <-m.ctx.Done():
			return errors.New("the phone's screen closed")
		}
	}
}

// jsonLine: s as one JSON string (one line, HTML characters as they are).
func jsonLine(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}

func unJSON(s string) (string, bool) {
	var v string
	return v, json.Unmarshal([]byte(strings.TrimSpace(s)), &v) == nil
}

// phoneApp is one launchable app on the phone.
type phoneApp struct {
	Pkg   string `json:"pkg"`
	Label string `json:"label"`
}

// parseAppLine reads `app <package> <JSON label>`; ok=false for anything else.
func parseAppLine(l string) (phoneApp, bool) {
	rest, found := strings.CutPrefix(l, "app ")
	if !found {
		return phoneApp{}, false
	}
	pkg, lab, _ := strings.Cut(rest, " ")
	if !adb.ValidPackage(pkg) {
		return phoneApp{}, false
	}
	label, ok := unJSON(lab)
	if label = cleanLabel(label, 80); !ok || label == "" || label == pkg || classLike(label) {
		label = pkgName(pkg)
	}
	return phoneApp{Pkg: pkg, Label: label}, true
}

// classLike: a label that is really a Java class name (older Orbit apps on Android 12+ couldn't read app names and
// sent the launcher activity's class instead): dotted, no spaces.
func classLike(s string) bool {
	return strings.Count(s, ".") >= 2 && !strings.ContainsAny(s, " \t")
}

// pkgGeneric are package name parts that say nothing about the app.
var pkgGeneric = map[string]bool{"com": true, "org": true, "net": true, "in": true, "co": true, "io": true, "dev": true, "app": true,
	"apps": true, "android": true, "mobile": true, "google": true, "client": true, "main": true, "activity": true, "ui": true}

// pkgName: a readable name from a package when the phone gave none ("com.google.android.keep" → "Keep").
func pkgName(pkg string) string {
	parts := strings.Split(pkg, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		if p := parts[i]; len(p) > 1 && !pkgGeneric[strings.ToLower(p)] {
			return strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return pkg
}

// sortApps: by label (case-insensitive), then package; each package once.
func sortApps(apps []phoneApp) []phoneApp {
	slices.SortStableFunc(apps, func(a, b phoneApp) int {
		if c := strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)); c != 0 {
			return c
		}
		return strings.Compare(a.Pkg, b.Pkg)
	})
	return slices.CompactFunc(apps, func(a, b phoneApp) bool { return a.Pkg == b.Pkg })
}

// numberedName: "photo.jpg", 2 → "photo (2).jpg" (n = 1: the name itself; "x.tar.gz" → "x (2).tar.gz"). The stem
// is cut so the result stays within adb.MaxNameBytes.
func numberedName(name string, n int) string {
	if n <= 1 {
		return name
	}
	ext := filepath.Ext(name)
	if strings.HasSuffix(strings.ToLower(name), ".tar"+strings.ToLower(ext)) && len(ext) <= 5 {
		ext = name[len(name)-len(ext)-4:]
	}
	if len(ext) > 20 || ext == name {
		ext = ""
	}
	stem, suffix := strings.TrimSuffix(name, ext), " ("+strconv.Itoa(n)+")"
	for len(stem)+len(suffix)+len(ext) > adb.MaxNameBytes && stem != "" {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	return strings.TrimRight(stem, " .") + suffix + ext
}

// pushName: the dropped file's name made safe for the phone (cleanName, then adb's rules); "file" when nothing's left.
func pushName(raw string) string {
	n := cleanName(raw)
	if strings.HasPrefix(n, "-") {
		n = "_" + n
	}
	for len(n) > adb.MaxNameBytes-10 {
		_, size := utf8.DecodeLastRuneInString(n)
		n = n[:len(n)-size]
	}
	if n = strings.TrimRight(n, " ."); !adb.ValidName(n) {
		return "file"
	}
	return n
}

// ---- endpoints ---------------------------------------------------------------------------------------------

// mirrorAsking: the phone's open mirror (or with ?win= that app window) with its injector taking input, else the
// reply is written (409).
func (s *Server) mirrorAsking(w http.ResponseWriter, r *http.Request) (*mirror, model.Device, bool) {
	d, found := s.adbPhone(w, r)
	if !found || !s.adbOnly(w, d) {
		return nil, d, false
	}
	var m *mirror
	if r.URL.Query().Has("win") {
		if m, found = s.mirrorTarget(w, r); !found {
			return nil, d, false
		}
	} else if m = s.mirrorOf(d.ID); m == nil {
		writeErr(w, http.StatusConflict, "open "+nameOrID(d)+"’s screen first")
		return nil, d, false
	}
	m.inMu.Lock()
	why := ""
	if m.in == nil {
		why = m.inWhy
	}
	m.inMu.Unlock()
	if why != "" {
		if why == "starting" {
			why = "the phone's input helper is still starting — try again in a moment"
		}
		writeErr(w, http.StatusConflict, why)
		return nil, d, false
	}
	return m, d, true
}

func askErr(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	if errors.Is(err, errNoInput) {
		code = http.StatusConflict
	}
	writeErr(w, code, strings.TrimPrefix(err.Error(), errNoInput.Error()+": "))
}

// mirrorApps: GET …/mirror/apps → {"apps":[{"pkg","label"}]}, the phone's launchable apps by name. Without an open
// stream the list of the last few minutes is used, else a short-lived injector is asked.
func (s *Server) mirrorApps(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found || !s.adbOnly(w, d) {
		return
	}
	if s.anyStream(d.ID) == nil {
		if apps, ok := s.cachedApps(d.ID); ok {
			writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
			return
		}
	}
	m, ok := s.phoneAsker(w, r, d)
	if !ok {
		return
	}
	var apps []phoneApp
	err := m.ask(r.Context(), "apps", mirrorAskLong, func(l string) (bool, error) {
		if l == "apps end" {
			return true, nil
		}
		if a, ok := parseAppLine(l); ok && len(apps) < maxPhoneApps {
			apps = append(apps, a)
		}
		return false, nil
	})
	if err != nil {
		askErr(w, err)
		return
	}
	apps = append([]phoneApp{}, sortApps(apps)...)
	s.keepApps(d.ID, apps)
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

// mirrorLaunch: POST …/mirror/launch {"pkg"} → the app's launch activity on the phone's screen.
func (s *Server) mirrorLaunch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Pkg string `json:"pkg"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !adb.ValidPackage(in.Pkg) {
		writeErr(w, http.StatusBadRequest, "not an app's package name")
		return
	}
	m, _, found := s.mirrorAsking(w, r)
	if !found {
		return
	}
	err := m.ask(r.Context(), "launch "+in.Pkg, mirrorAskLong, func(l string) (bool, error) { // an app window: on its display
		if l == "launched "+in.Pkg {
			return true, nil
		}
		if msg, found := strings.CutPrefix(l, "launch-failed "+in.Pkg+" "); found {
			why, _ := unJSON(msg)
			if why = cleanLabel(why, 200); why == "" {
				why = "it has nothing to open"
			}
			return true, errors.New("couldn't open the app: " + why)
		}
		return false, nil
	})
	if err != nil {
		askErr(w, err)
		return
	}
	if m.win != "" { // its capture opens this app again if it has to start over
		m.setWindow(func(ws *winState) { ws.pkg = in.Pkg })
	}
	ok(w)
}

// mirrorIcon: GET …/mirror/icon?pkg=… → the app's icon (PNG, 48 px), 404 when it has none. Kept a few minutes per phone.
func (s *Server) mirrorIcon(w http.ResponseWriter, r *http.Request) {
	pkg := r.URL.Query().Get("pkg")
	if !adb.ValidPackage(pkg) {
		writeErr(w, http.StatusBadRequest, "not an app's package name")
		return
	}
	d, found := s.adbPhone(w, r)
	if !found || !s.adbOnly(w, d) {
		return
	}
	png, cached := s.cachedIcon(d.ID, pkg)
	if !cached {
		m, found := s.phoneAsker(w, r, d)
		if !found {
			return
		}
		err := m.ask(r.Context(), "icon "+pkg, mirrorAskShort, func(l string) (bool, error) {
			data, found := strings.CutPrefix(l, "icon "+pkg+" ")
			if !found {
				return false, nil
			}
			if data != "-" && base64.StdEncoding.DecodedLen(len(data)) <= maxIconBytes {
				if b, err := base64.StdEncoding.DecodeString(data); err == nil && bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
					png = b
				}
			}
			return true, nil
		})
		if err != nil {
			askErr(w, err)
			return
		}
		s.keepIcon(d.ID, pkg, png)
	}
	if png == nil {
		writeErr(w, http.StatusNotFound, "no icon")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("X-Content-Type-Options", "nosniff")
	w.Write(png)
}

// pushExists asks the injector whether path is taken.
func (m *mirror) pushExists(ctx context.Context, path string) (bool, error) {
	q := jsonLine(path)
	exists := false
	err := m.ask(ctx, "exists "+q, mirrorAskShort, func(l string) (bool, error) {
		rest, found := strings.CutPrefix(l, "exists ")
		if !found {
			return false, nil
		}
		ans, p, _ := strings.Cut(rest, " ")
		if got, ok := unJSON(p); !ok || got != path || (ans != "yes" && ans != "no") {
			return false, nil
		}
		exists = ans == "yes"
		return true, nil
	})
	return exists, err
}

// mirrorPush: POST …/mirror/push (body = the file, X-Orbit-Name = its URL-encoded name) → adb push into the phone's
// Download folder under a free name ("photo (2).jpg" when "photo.jpg" is there), then the media scanner.
// → {"ok":true,"name","path","size"}.
func (s *Server) mirrorPush(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxPush {
		writeErr(w, http.StatusRequestEntityTooLarge, "files are limited to 2 GB")
		return
	}
	m, d, found := s.mirrorAsking(w, r)
	if !found {
		return
	}
	c := s.adbClient()
	if c.Path == "" {
		writeErr(w, http.StatusConflict, "adb isn't on this PC — install Android platform-tools")
		return
	}
	longTransfer(w)
	raw, err := url.QueryUnescape(r.Header.Get(nameHeader))
	if err != nil {
		raw = r.Header.Get(nameHeader)
	}
	name := pushName(raw)

	dir := mirrorPushDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't make a temporary folder: "+err.Error())
		return
	}
	cleanPushDir(dir)
	f, err := os.CreateTemp(dir, "push-*.part")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't make a temporary file: "+err.Error())
		return
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	n, err := io.Copy(f, io.LimitReader(r.Body, maxPush+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxPush {
		err = &http.MaxBytesError{Limit: maxPush}
	}
	if err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			writeErr(w, http.StatusRequestEntityTooLarge, "files are limited to 2 GB")
		} else {
			writeErr(w, http.StatusBadRequest, "the upload didn't finish")
		}
		return
	}

	m.pushMu.Lock()
	defer m.pushMu.Unlock()
	target := ""
	for i := 1; i <= 999 && target == ""; i++ {
		p := adb.DownloadDir + numberedName(name, i)
		taken, err := m.pushExists(r.Context(), p)
		if err != nil {
			askErr(w, err)
			return
		}
		if !taken {
			target = p
		}
	}
	if target == "" {
		writeErr(w, http.StatusConflict, "the phone's Download folder already has 999 files called that")
		return
	}
	timeout := pushBase + time.Duration(n/pushRate)*time.Second
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + time.Minute))
	if err := c.Push(r.Context(), m.serial, tmp, target, timeout); err != nil {
		writeErr(w, http.StatusBadGateway, "couldn't copy it to the phone: "+err.Error())
		return
	}
	// best effort: the gallery and file apps see it now (Android 11+ mostly index pushes by themselves)
	if err := m.ask(r.Context(), "scan "+jsonLine(target), mirrorAskShort, func(l string) (bool, error) {
		p, found := strings.CutPrefix(l, "scanned ")
		got, _ := unJSON(p)
		return found && got == target, nil
	}); err != nil {
		logf("mirror: media scan on %s: %v", nameOrID(d), err)
	}
	logf("mirror: a file (%d bytes) saved to %s's Download folder", n, nameOrID(d))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": strings.TrimPrefix(target, adb.DownloadDir), "path": target, "size": n})
}

// cleanPushDir removes temporary files a crash left behind (older than a day).
func cleanPushDir(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.Type().IsRegular() && time.Since(info.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// adbOnly refuses what needs Wireless debugging (the phone's app list, launching apps, files dropped on it) for a
// phone this PC controls through the Orbit app (PROTOCOL 52.5); false when the reply is written.
func (s *Server) adbOnly(w http.ResponseWriter, d model.Device) bool {
	if s.viaApp(d.ID) {
		writeErr(w, http.StatusConflict, "This needs Wireless debugging. Choose Wireless debugging for this phone to use it.")
		return false
	}
	return true
}
