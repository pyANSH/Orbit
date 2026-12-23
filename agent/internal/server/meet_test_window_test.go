// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"image"
	"testing"
	"time"

	"orbit/internal/platform"
)

// The window a test session captures: the app picked (found again by program and title, then program, when it
// opened again; the front one that isn't a tool's while it's gone or minimised), else the front window that isn't a
// coding tool's, a terminal's, the Claude app's or one of Orbithread's own overlays.
func TestTestPick(t *testing.T) {
	exes := map[uint64]string{1: "T3 Code.exe", 2: "WindowsTerminal.exe", 3: "claude.exe", 4: "Code.exe", 5: "", 6: "msedge.exe",
		7: "Orbithread.exe", 8: "Orbithread.exe", 9: "", 10: "Cursor", 11: "chrome.exe", 12: "Orbithread.exe", 13: "orbit.exe"}
	exeOf := func(id uint64) string { return exes[id] }
	tools := []platform.WindowInfo{
		{ID: 1, Title: "orbit-mr-server", App: "T3 Code"},
		{ID: 2, Title: "Windows PowerShell", App: "Windows Terminal"},
		{ID: 3, Title: "Claude", App: "Claude"},
		{ID: 4, Title: "deck.go - orbit - Visual Studio Code", App: "Visual Studio Code"},
		{ID: 9, Title: "Orbit island"},
		{ID: 10, Title: "meet.go — orbit", App: "Cursor"},
	}
	app := platform.WindowInfo{ID: 7, Title: "Orbithread", App: "Orbithread"}
	other := platform.WindowInfo{ID: 6, Title: "Shop – Checkout", App: "Microsoft Edge"}
	list := append(append([]platform.WindowInfo{}, tools...), platform.WindowInfo{ID: 11, Title: "Old", Minimized: true}, other, app)
	for _, c := range []struct {
		name   string
		list   []platform.WindowInfo
		want   *testApp
		id     uint64
		picked bool
		ok     bool
	}{
		{"no app: the front one that isn't a tool's", list, nil, 6, false, true},
		{"only tools", tools, nil, 0, false, false},
		{"untitled program, a tool's title", []platform.WindowInfo{{ID: 5, Title: "Administrator: Command Prompt"}, other}, nil, 6, false, true},
		{"the app picked, behind the tools", list, &testApp{ID: 7, Exe: "Orbithread.exe", Name: "Orbithread", Title: "Orbithread"}, 7, true, true},
		{"a tool picked is captured all the same", list, &testApp{ID: 1, Exe: "T3 Code.exe", Name: "T3 Code"}, 1, true, true},
		{"opened again: the same program and title",
			append(append([]platform.WindowInfo{}, tools...), platform.WindowInfo{ID: 8, Title: "Settings", App: "Orbithread"}, other,
				platform.WindowInfo{ID: 12, Title: "Orbithread", App: "Orbithread"}),
			&testApp{ID: 7, Exe: "Orbithread.exe", Name: "Orbithread", Title: "Orbithread"}, 12, true, true},
		{"opened again, another title: the program's front window",
			append(append([]platform.WindowInfo{}, tools...), other, platform.WindowInfo{ID: 8, Title: "Settings", App: "Orbithread"}),
			&testApp{ID: 7, Exe: "Orbithread.exe", Name: "Orbithread", Title: "Orbithread"}, 8, true, true},
		{"the id taken by another program", []platform.WindowInfo{{ID: 6, Title: "Orbithread", App: "Microsoft Edge"}, app},
			&testApp{ID: 6, Exe: "Orbithread.exe", Name: "Orbithread", Title: "Orbithread"}, 7, true, true},
		{"minimised: the front one that isn't a tool's", append(append([]platform.WindowInfo{}, tools...), other,
			platform.WindowInfo{ID: 7, Title: "Orbithread", App: "Orbithread", Minimized: true}),
			&testApp{ID: 7, Exe: "Orbithread.exe", Name: "Orbithread", Title: "Orbithread"}, 6, false, true},
		{"Orbithread's own dashboard behind the tools", append(append([]platform.WindowInfo{}, tools...),
			platform.WindowInfo{ID: 13, Title: "Orbit", App: "Orbit"}, other), nil, 13, false, true},
		{"Orbithread's own dashboard picked", append(append([]platform.WindowInfo{}, tools...), other,
			platform.WindowInfo{ID: 13, Title: "Orbit", App: "Orbit"}), &testApp{ID: 13, Exe: "orbit.exe", Name: "Orbit", Title: "Orbit"}, 13, true, true},
		{"gone: the front one that isn't a tool's", list[:len(list)-1], &testApp{ID: 99, Exe: "Figma.exe", Name: "Figma", Title: "Design"}, 6, false, true},
	} {
		w, picked, ok := testPick(c.list, exeOf, c.want)
		if w.ID != c.id || picked != c.picked || ok != c.ok {
			t.Errorf("%s: got %d picked %v ok %v, want %d %v %v", c.name, w.ID, picked, ok, c.id, c.picked, c.ok)
		}
	}
	for _, title := range []string{"Orbit", "Orbithread", "Orbit Notes"} { // the app itself is never a tool's
		if testTool("", "", title) {
			t.Errorf("%q is a tool's", title)
		}
	}
}

// A test session with an app picked captures that window itself (not the screen in front), follows it when it opens
// again, and records its title; with it gone, the front screen of a window that isn't a tool's.
func TestTestCapturePicked(t *testing.T) {
	re := newRecEnv(t)
	oldScreen, oldCapture, oldLocked, oldWins, oldProc := recScreen, recCapture, recLocked, testWins, recWindowProc
	t.Cleanup(func() {
		recScreen, recCapture, recLocked, testWins, recWindowProc = oldScreen, oldCapture, oldLocked, oldWins, oldProc
	})
	var screens, windows []uint64
	recScreen = func(id uint64) (*image.RGBA, error) { screens = append(screens, id); return solid(10), nil }
	recCapture = func(id uint64) (*image.RGBA, error) { windows = append(windows, id); return solid(200), nil }
	recLocked = func() bool { return false }
	exes := map[uint64]string{1: "T3 Code.exe", 2: "Orbithread.exe", 3: "Orbithread.exe", 4: "msedge.exe"}
	recWindowProc = func(id uint64) (uint32, string) { return 1, exes[id] }
	list := []platform.WindowInfo{{ID: 1, Title: "orbit", App: "T3 Code"}, {ID: 4, Title: "Docs", App: "Microsoft Edge"},
		{ID: 2, Title: "Orbithread", App: "Orbithread"}}
	testWins = func() ([]platform.WindowInfo, error) { return list, nil }
	ts := &testRun{app: testAppOf("2", "", "")}
	if ts.app == nil || ts.app.Exe != "Orbithread.exe" || ts.app.Title != "Orbithread" || ts.app.Name != "Orbithread" {
		t.Fatalf("app %+v", ts.app)
	}
	r := &meetRun{v: re.v, start: time.Now(), rec: &meetRec{state: recOn, dir: t.TempDir()}, test: ts}
	if f, ok := testCapture(r); !ok || f.window != "Orbithread" || len(windows) != 1 || windows[0] != 2 || len(screens) != 0 {
		t.Fatalf("picked: %q %v windows %v screens %v", f.window, ok, windows, screens)
	}
	list = []platform.WindowInfo{list[0], list[1], {ID: 3, Title: "Orbithread", App: "Orbithread"}} // opened again
	if f, ok := testCapture(r); !ok || f.window != "Orbithread" || windows[1] != 3 || ts.app.ID != 3 {
		t.Fatalf("opened again: %q windows %v app %+v", f.window, windows, ts.app)
	}
	list = list[:2] // closed
	if f, ok := testCapture(r); !ok || f.window != "Docs" || len(screens) != 1 || screens[0] != 4 {
		t.Fatalf("gone: %q screens %v", f.window, screens)
	}
	if testAppOf("zz", "", "") != nil {
		t.Fatal("not an id")
	}
}
