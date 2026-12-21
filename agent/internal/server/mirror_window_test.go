// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"orbit/internal/adb"
)

// ---- the fake phone's side of an app window ---------------------------------------------------------------------

// fakeWindow plays dev.orbit.app.mirror.AppWindow: a new display (ids 2, 3, … across runs), its id in an info packet
// before any picture, the app's start, then pictures; a `capture size` sent to its injector gives a new config at the
// new size. "oldwin": an Orbit app without it; "oldandroid": Android 10; "winhang": quiet after the first pictures.
func fakeWindow(f fakeADB, args []string) {
	if f.has("oldwin") {
		fmt.Println("Exception in thread \"main\" java.lang.ClassNotFoundException: dev.orbit.app.mirror.AppWindow")
		os.Exit(1)
	}
	if f.has("oldandroid") {
		fmt.Println("app window stopped: IllegalStateException: phone app windows need Android 11 or newer")
		os.Exit(1)
	}
	n, _ := strconv.Atoi(f.read("display"))
	display := max(n, 1) + 1
	os.WriteFile(f.path("display"), []byte(strconv.Itoa(display)), 0o600)
	w, _ := strconv.Atoi(args[2])
	h, _ := strconv.Atoi(args[3])
	dpi, _ := strconv.Atoi(args[4])
	app := ""
	for _, a := range args[5:] {
		if v, ok := strings.CutPrefix(a, "app="); ok {
			app = v
		}
	}
	out := bufio.NewWriter(os.Stdout)
	pkt := func(typ byte, b []byte) {
		out.Write(adbHeader(typ, len(b), time.Now().UnixMicro()))
		out.Write(b)
		out.Flush()
	}
	info := func(s string) { pkt(adb.PktInfo, []byte(s)) }
	out.WriteString(adb.FramedMagic)
	here := func() {
		info(fmt.Sprintf(`{"display":%d,"w":%d,"h":%d,"dpi":%d,"flags":"public,trusted","ime":"hidden"}`, display, w, h, dpi))
	}
	here()
	if app == "com.missing.app" {
		info(`{"app":"com.missing.app","error":"no launcher activity"}`)
	} else if app != "" {
		info(`{"app":"` + app + `","launched":true}`)
	}
	config := func() {
		pkt(adb.PktConfig, append(append([]byte{0, 0, 0, 1}, testSPS(w, h)...), 0, 0, 0, 1, 0x68, 0xce, 0x38, 0x80))
		pkt(adb.PktKey, []byte{0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21})
	}
	config()
	resize := f.path("resize-" + strconv.Itoa(display))
	sec := time.Now()
	for i := 0; ; i++ {
		time.Sleep(20 * time.Millisecond)
		if f.has("winhang") && i >= 3 {
			time.Sleep(time.Minute)
			return
		}
		if b, err := os.ReadFile(resize); err == nil {
			os.Remove(resize)
			fmt.Sscan(string(b), &w, &h, &dpi)
			here()
			config()
			continue
		}
		pkt(adb.PktFrame, []byte{0, 0, 0, 1, 0x41, 0x9a, byte(i + 1)})
		if time.Since(sec) >= 300*time.Millisecond {
			sec = time.Now()
			info(fmt.Sprintf(`{"display":%d,"dpi":%d,"enc":"c2.fake.avc.encoder","hw":true,"w":%d,"h":%d,"fps":60,"kbps":6000,"lag":12,"mono":1,"wall":1}`, display, dpi, w, h))
		}
	}
}

// fakeWindowInjector plays the injector started with display=N: it logs its lines to input-N and passes a `capture
// size` on to that display's capture.
func fakeWindowInjector(f fakeADB, display string) {
	fmt.Println("ready")
	fmt.Println("size 720 1600 0")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		lf, _ := os.OpenFile(f.path("input-"+display), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(lf, in.Text())
		lf.Close()
		if size, ok := strings.CutPrefix(in.Text(), "capture size "); ok {
			os.WriteFile(f.path("resize-"+display), []byte(size), 0o600)
			continue
		}
		if !strings.HasPrefix(in.Text(), "capture ") {
			fakeInjectorAsk(f, in.Text())
		}
	}
}

// ---- tests ----------------------------------------------------------------------------------------------------

const winQuery = "?win=win-one&app=com.android.chrome&w=1080&h=2400&dpi=420"

// waitInput waits until the window's injector takes input.
func waitWindowInput(t *testing.T, e *env, win string) *mirror {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; {
		if m := e.srv.windowOf("android-1", win); m != nil && m.inputReady() {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("window %s: input never ready", win)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func adbWindows(t *testing.T, e *env) []adbWindow {
	t.Helper()
	var st adbStatus
	w := e.req("GET", "/api/devices/android-1/adb", local, testKey, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Windows == nil {
		t.Fatalf("adb status: %d %s", w.Code, w.Body)
	}
	return st.Windows
}

func waitFile(t *testing.T, f fakeADB, name, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(f.read(name), want); {
		if time.Now().After(deadline) {
			t.Fatalf("%s: no %q in %q", name, want, f.read(name))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Two app windows and the phone's screen at once: each its own display, capture and injector; ?win= sends input,
// key frames, launches and sizes to the right one; closing one leaves the others.
func TestWindowStreams(t *testing.T) {
	shortMirrorTimes(t)
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	f := useFakeADB(t)
	connectFake(t, e)
	if ws := adbWindows(t, e); len(ws) != 0 {
		t.Fatalf("windows before any: %+v", ws)
	}
	code, recs, stop := openMirror(t, e, winQuery)
	defer stop()
	if code != 200 {
		t.Fatalf("window: %d", code)
	}
	var infos []map[string]any
	cfg := mirrorNext(t, recs, recConfig, &infos)
	var c struct {
		W, H    int
		Encoder string
	}
	if json.Unmarshal(cfg.body, &c) != nil || c.W != 720 || c.H != 1600 || c.Encoder != "Orbithread capture" {
		t.Fatalf("config (1080×2400 fitted within 1600): %s", cfg.body)
	}
	if k := mirrorNext(t, recs, recFrame, &infos); k.flags&1 == 0 {
		t.Fatal("no key frame first")
	}
	// the app's start, then the readout with the window and its display
	for deadline := time.Now().Add(10 * time.Second); !slices.ContainsFunc(infos, func(m map[string]any) bool { return m["win"] == "win-one" && m["display"] == 2.0 }); {
		mirrorNext(t, recs, recInfo, &infos)
		if time.Now().After(deadline) {
			t.Fatalf("no window readout: %v", infos)
		}
	}
	if !slices.ContainsFunc(infos, func(m map[string]any) bool { return m["app"] == "com.android.chrome" && m["launched"] == true }) {
		t.Errorf("no launched info: %v", infos)
	}
	if !slices.ContainsFunc(f.calls(), func(l string) bool {
		return l == "-s 100.64.9.1:41237 exec-out CLASSPATH=/data/app/~~a==/dev.orbit-b==/base.apk app_process / dev.orbit.app.mirror.AppWindow win=win-one 6000 720 1600 280 max=1600 fps=60 app=com.android.chrome"
	}) {
		t.Errorf("window args: %q", f.calls())
	}
	waitWindowInput(t, e, "win-one")
	if !slices.Contains(f.calls(), "-s 100.64.9.1:41237 shell CLASSPATH=/data/app/~~a==/dev.orbit-b==/base.apk app_process / dev.orbit.app.mirror.Injector display=2") {
		t.Errorf("window injector args: %q", f.calls())
	}

	// a second window (an app that won't open: told, the window stays) and the phone's screen, side by side
	code2, recs2, stop2 := openMirror(t, e, "?win=win-two&app=com.missing.app&w=720&h=1280&dpi=320")
	defer stop2()
	if code2 != 200 {
		t.Fatalf("second window: %d", code2)
	}
	var infos2 []map[string]any
	mirrorNext(t, recs2, recConfig, &infos2)
	for deadline := time.Now().Add(10 * time.Second); !slices.ContainsFunc(infos2, func(m map[string]any) bool {
		return strings.Contains(fmt.Sprint(m["error"]), "couldn’t open the app: no launcher activity") && m["fatal"] == nil
	}); {
		mirrorNext(t, recs2, recInfo, &infos2)
		if time.Now().After(deadline) {
			t.Fatalf("no launch error: %v", infos2)
		}
	}
	code3, recs3, stop3 := openMirror(t, e, "")
	defer stop3()
	if code3 != 200 {
		t.Fatalf("phone's screen: %d", code3)
	}
	go func() {
		for range recs3 {
		}
	}()
	waitWindowInput(t, e, "win-two")

	// input goes to the window named, the phone's screen keeps its own
	if w := e.req("POST", "/api/devices/android-1/mirror/input?win=win-two", local, testKey, `{"events":[{"t":"down","x":0.5,"y":0.5},{"t":"up","x":0.5,"y":0.5},{"t":"text","s":"hi"}]}`); w.Code != 200 {
		t.Fatalf("window input: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/devices/android-1/mirror/input?win=win-one", local, testKey, `{"events":[{"t":"key","k":"back"}]}`); w.Code != 200 {
		t.Fatalf("window key: %d %s", w.Code, w.Body)
	}
	waitFile(t, f, "input-3", "down 0.5000 0.5000\nup 0.5000 0.5000\ntext \"hi\"\n")
	waitFile(t, f, "input-2", "key back\n")
	if strings.Contains(f.read("input-2"), "text") || strings.Contains(f.read("input"), "key back") {
		t.Errorf("input went to the wrong place: %q / %q", f.read("input-2"), f.read("input"))
	}
	for q, code := range map[string]int{"?win=nope-nope": 409, "?win=a%3Bb": 400, "?win=x": 400} {
		if w := e.req("POST", "/api/devices/android-1/mirror/input"+q, local, testKey, `{"events":[]}`); w.Code != code {
			t.Errorf("input %s: %d", q, w.Code)
		}
	}
	if w := e.req("POST", "/api/devices/android-1/mirror/key?win=win-one", local, testKey, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"sent":true`) {
		t.Errorf("window key frame: %d %s", w.Code, w.Body)
	}
	waitFile(t, f, "input-2", "capture key\n")
	if w := e.req("POST", "/api/devices/android-1/mirror/launch?win=win-two", local, testKey, `{"pkg":"com.android.chrome"}`); w.Code != 200 {
		t.Errorf("window launch: %d %s", w.Code, w.Body)
	}
	waitFile(t, f, "input-3", "launch com.android.chrome\n")

	// zoom: a new density, then a new size; a new config follows on that stream
	if w := e.req("POST", "/api/devices/android-1/mirror/window?win=win-one", local, testKey, `{"dpi":560}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"dpi":373`) {
		t.Errorf("zoom: %d %s", w.Code, w.Body)
	}
	waitFile(t, f, "input-2", "capture size 720 1600 373\n")
	w := e.req("POST", "/api/devices/android-1/mirror/window?win=win-one", local, testKey, `{"w":1000,"h":1000}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"w":1000`) || !strings.Contains(w.Body.String(), `"dpi":560`) {
		t.Errorf("resize: %d %s", w.Code, w.Body)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		cfg = mirrorNext(t, recs, recConfig, &infos)
		if json.Unmarshal(cfg.body, &c) == nil && c.W == 1000 && c.H == 1000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no resized config: %s", cfg.body)
		}
	}
	for body, code := range map[string]int{`{"w":1001}`: 400, `{"w":100}`: 400, `{"dpi":10}`: 400, `{"w":"x"}`: 400} {
		if w := e.req("POST", "/api/devices/android-1/mirror/window?win=win-one", local, testKey, body); w.Code != code {
			t.Errorf("window %s: %d", body, w.Code)
		}
	}
	if w := e.req("POST", "/api/devices/android-1/mirror/window?win=nope-nope", local, testKey, `{"dpi":300}`); w.Code != 409 {
		t.Errorf("window not open: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/android-1/mirror/window", local, testKey, `{"dpi":300}`); w.Code != 400 {
		t.Errorf("window without win: %d", w.Code)
	}
	ws := adbWindows(t, e)
	if len(ws) != 2 || ws[0] != (adbWindow{Win: "win-one", Pkg: "com.android.chrome", Display: 2, W: 1000, H: 1000, DPI: 560}) ||
		ws[1].Win != "win-two" || ws[1].Pkg != "com.android.chrome" || ws[1].Display != 3 {
		t.Errorf("windows: %+v", ws)
	}

	// close the first: its display's capture is stopped by id, the other window and the phone's screen go on
	stop()
	if !slices.Contains(f.calls(), "-s 100.64.9.1:41237 shell pkill -f 'dev.orbit.app.mirror.AppWindo[w] win=win-one '") {
		t.Errorf("no clean-up of the window: %q", f.calls())
	}
	if ws := adbWindows(t, e); len(ws) != 1 || ws[0].Win != "win-two" {
		t.Errorf("windows after closing one: %+v", ws)
	}
	if e.srv.mirrorOf("android-1") == nil {
		t.Error("the phone's screen ended with a window")
	}
	mirrorNext(t, recs2, recFrame, nil)
}

// The same window id again takes over its stream; a fifth window of one phone is refused; bad requests and phones
// that can't are refused before the stream starts.
func TestWindowLimitsAndRefusals(t *testing.T) {
	shortMirrorTimes(t)
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	f := useFakeADB(t)
	// No Wireless debugging endpoint here yet: the phone goes through the Orbit app (PROTOCOL 52.2), whose windows
	// need Wireless debugging.
	if w := e.req("GET", "/api/devices/android-1/mirror/stream"+winQuery, local, testKey, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "need Wireless debugging") {
		t.Errorf("not connected: %d %s", w.Code, w.Body)
	}
	connectFake(t, e)
	for q, code := range map[string]int{
		"?win=ab&app=com.android.chrome&w=720&h=1600&dpi=320":          400,
		"?win=abcd;reboot&app=com.android.chrome&w=720&h=1600&dpi=320": 400,
		"?win=abcd&app=chrome&w=720&h=1600&dpi=320":                    400,
		"?win=abcd&app=com.x;reboot&w=720&h=1600&dpi=320":              400,
		"?win=abcd&app=com.android.chrome&w=721&h=1600&dpi=320":        400,
		"?win=abcd&app=com.android.chrome&w=720&h=100&dpi=320":         400,
		"?win=abcd&app=com.android.chrome&w=720&h=1600&dpi=1000":       400,
		"?win=abcd&app=com.android.chrome&w=720&h=1600":                400,
		"?app=com.android.chrome&w=720&h=1600&dpi=320":                 400,
	} {
		if w := e.req("GET", "/api/devices/android-1/mirror/stream"+q, local, testKey, ""); w.Code != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	for flag, want := range map[string]string{"oldwin": "too old for this — update it", "oldandroid": "Android 11 or newer", "noapp": "Install Orbithread on the phone"} {
		f.touch(flag)
		if w := e.req("GET", "/api/devices/android-1/mirror/stream"+winQuery, local, testKey, ""); w.Code != 409 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", flag, w.Code, w.Body)
		}
		os.Remove(f.path(flag))
	}
	if ws := adbWindows(t, e); len(ws) != 0 {
		t.Errorf("refused windows listed: %+v", ws)
	}

	// four windows open; a fifth is refused; the same id again replaces its stream
	var stops []func()
	var first chan mrec
	for i := range 4 {
		code, recs, stop := openMirror(t, e, fmt.Sprintf("?win=w-%d0&app=com.android.chrome&w=720&h=1600&dpi=320", i))
		if code != 200 {
			t.Fatalf("window %d: %d", i, code)
		}
		stops = append(stops, stop)
		if i == 0 {
			first = recs
		} else {
			go func() {
				for range recs {
				}
			}()
		}
	}
	defer func() {
		for _, s := range stops {
			s()
		}
	}()
	if w := e.req("GET", "/api/devices/android-1/mirror/stream?win=w-50&app=com.android.chrome&w=720&h=1600&dpi=320", local, testKey, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "close a phone app window first") {
		t.Errorf("fifth window: %d %s", w.Code, w.Body)
	}
	code, recs, stop := openMirror(t, e, "?win=w-00&app=com.android.chrome&w=720&h=1600&dpi=320")
	defer stop()
	if code != 200 {
		t.Fatalf("takeover: %d", code)
	}
	for range first { // the old stream of that window ends
	}
	mirrorNext(t, recs, recConfig, nil)
	if ws := adbWindows(t, e); len(ws) != 4 {
		t.Errorf("windows after a takeover: %+v", ws)
	}
}

// A window whose phone goes quiet is connected again: a new display, the app opened on it again, input moved there.
func TestWindowStall(t *testing.T) {
	shortMirrorTimes(t)
	old := [2]time.Duration{mirrorStallInfo, mirrorStallDead}
	mirrorStallInfo, mirrorStallDead = 300*time.Millisecond, 900*time.Millisecond
	t.Cleanup(func() { mirrorStallInfo, mirrorStallDead = old[0], old[1] })
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	f := useFakeADB(t)
	connectFake(t, e)
	f.touch("winhang")
	code, recs, stop := openMirror(t, e, winQuery)
	defer stop()
	if code != 200 {
		t.Fatalf("window: %d", code)
	}
	var infos []map[string]any
	mirrorNext(t, recs, recFrame, &infos)
	for deadline := time.Now().Add(10 * time.Second); !slices.ContainsFunc(infos, func(m map[string]any) bool { return m["stall"] == true }); {
		mirrorNext(t, recs, recInfo, &infos)
		if time.Now().After(deadline) {
			t.Fatalf("no stall info: %v", infos)
		}
	}
	os.Remove(f.path("winhang"))
	mirrorNext(t, recs, recConfig, &infos)
	calls := f.calls()
	if !slices.Contains(calls, "disconnect 100.64.9.1:41237") || !slices.Contains(calls, "-s 100.64.9.1:41237 shell pkill -f 'dev.orbit.app.mirror.AppWindo[w] win=win-one '") {
		t.Errorf("no reconnect and clean-up: %q", calls)
	}
	for deadline := time.Now().Add(10 * time.Second); !slices.Contains(f.calls(), "-s 100.64.9.1:41237 shell CLASSPATH=/data/app/~~a==/dev.orbit-b==/base.apk app_process / dev.orbit.app.mirror.Injector display=3"); {
		mirrorNext(t, recs, recInfo, &infos)
		if time.Now().After(deadline) {
			t.Fatalf("input didn't move to the new display: %q", f.calls())
		}
	}
	if ws := adbWindows(t, e); len(ws) != 1 || ws[0].Display != 3 || ws[0].Pkg != "com.android.chrome" {
		t.Errorf("window after reconnecting: %+v", ws)
	}
}

// Apps and icons answer without any stream (a helper injector, kept a few minutes); the phone's sound plays while
// only an app window is open.
func TestWindowAppsWithoutStreamAndAudio(t *testing.T) {
	shortMirrorTimes(t)
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	f := useFakeADB(t)
	if w := e.req("GET", "/api/devices/android-1/mirror/apps", local, testKey, ""); w.Code != 409 {
		t.Errorf("apps, not connected: %d %s", w.Code, w.Body)
	}
	connectFake(t, e)
	f.touch("noapp")
	if w := e.req("GET", "/api/devices/android-1/mirror/apps", local, testKey, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "Install Orbithread") {
		t.Errorf("apps, no Orbithread app: %d %s", w.Code, w.Body)
	}
	os.Remove(f.path("noapp"))
	for range 2 {
		w := e.req("GET", "/api/devices/android-1/mirror/apps", local, testKey, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `{"pkg":"com.android.chrome","label":"Chrome"}`) {
			t.Fatalf("apps: %d %s", w.Code, w.Body)
		}
	}
	if n := strings.Count(f.read("input"), "apps\n"); n != 1 {
		t.Errorf("apps asked %d times (the list is kept)", n)
	}
	for range 2 {
		if w := e.req("GET", "/api/devices/android-1/mirror/icon?pkg=com.android.chrome", local, testKey, ""); w.Code != 200 || w.Body.String() != "\x89PNG\r\n\x1a\nfake" {
			t.Errorf("icon: %d %q", w.Code, w.Body)
		}
	}
	if n := strings.Count(f.read("input"), "icon com.android.chrome\n"); n != 1 {
		t.Errorf("icon asked %d times", n)
	}
	if !slices.Contains(f.calls(), "-s 100.64.9.1:41237 shell CLASSPATH=/data/app/~~a==/dev.orbit-b==/base.apk app_process / dev.orbit.app.mirror.Injector") {
		t.Errorf("no helper injector: %q", f.calls())
	}
	// an old app on the phone: told, not a timeout
	ms := &e.srv.ext().mirror
	ms.mu.Lock()
	delete(ms.apps, "android-1")
	ms.mu.Unlock()
	f.touch("oldinj")
	if w := e.req("GET", "/api/devices/android-1/mirror/apps", local, testKey, ""); w.Code != 502 || !strings.Contains(w.Body.String(), "too old") {
		t.Errorf("old injector: %d %s", w.Code, w.Body)
	}
	os.Remove(f.path("oldinj"))

	if w := e.req("GET", "/api/devices/android-1/mirror/audio", local, testKey, ""); w.Code != 409 {
		t.Errorf("audio with nothing open: %d", w.Code)
	}
	code, recs, stop := openMirror(t, e, winQuery)
	defer stop()
	if code != 200 {
		t.Fatalf("window: %d", code)
	}
	mirrorNext(t, recs, recFrame, nil)
	if w := e.req("GET", "/api/devices/android-1/mirror/audio", local, testKey, ""); w.Code != 200 || w.Body.Len() != 3840 {
		t.Errorf("audio with an app window: %d %d bytes", w.Code, w.Body.Len())
	}
}
