// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/cocoa"
)

// byHand: ORBIT_DRAG_BY_HAND=1 runs the tests that draw on this Mac's screen and post input, with the app's loop on
// the main thread (the process needs Accessibility, as Orbit does).
var byHand = os.Getenv("ORBIT_DRAG_BY_HAND") != ""

func TestMain(m *testing.M) {
	// Only this entry point runs on AppKit's initial thread. The offscreen
	// fixture never starts the event loop or orders a window on screen.
	if len(os.Args) >= 3 && os.Args[1] == "--render-shelf" {
		cocoa.Pool(func() { renderShelf(os.Args[2], os.Args[3:]) })
		os.Exit(0)
	}
	if !byHand && os.Getenv("ORBIT_TEST_SITE_WEBKIT") == "" {
		os.Exit(m.Run())
	}
	go func() { os.Exit(m.Run()) }()
	cocoa.SetPolicy(1) // accessory: no Dock icon
	cocoa.Run()
}

// The panel catches the press ShareDragHere posts, and a drag of the file begins. Esc ends it, so nothing is
// dropped wherever the pointer happens to be.
func TestShareDragHereByHand(t *testing.T) {
	if !byHand {
		t.Skip("posts a mouse press on this Mac: ORBIT_DRAG_BY_HAND=1 runs it")
	}
	f := filepath.Join(t.TempDir(), "orbit-drag-test.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(700 * time.Millisecond)
	old := shareHereHeld
	shareHereHeld = func() bool { return time.Now().Before(until) }
	defer func() { shareHereHeld = old }()
	start := time.Now()
	err := ShareDragHere([]string{f})
	if err == nil {
		time.Sleep(150 * time.Millisecond)
		ShareDragCancel()
		time.Sleep(100 * time.Millisecond)
	}
	if p, ok := pointerLocation(); ok { // the posted press comes up again, whatever took it
		if ev := cg.mouseEv(0, evLeftUp, p, 0); ev != 0 {
			cg.post(0, ev)
			cg.cfRelease(ev)
		}
	}
	if err != nil {
		t.Fatalf("no drag began: %v", err)
	}
	t.Logf("the drag began %s after the call", time.Since(start).Round(time.Millisecond))
}

// Every screen of this Mac goes two steps down and back up, the way each can be changed.
func TestScreenBrightByHand(t *testing.T) {
	if !byHand {
		t.Skip("changes this Mac's screens: ORBIT_DRAG_BY_HAND=1 runs it")
	}
	if err := loadBright(); err != nil {
		t.Fatal(err)
	}
	var ids [16]uint32
	var n uint32
	if e := cg.activeList(uint32(len(ids)), &ids[0], &n); e != 0 || n == 0 {
		t.Fatalf("no displays (%d)", e)
	}
	for _, id := range ids[:n] {
		down, err := macBrightStep(id, -2)
		if err != nil {
			t.Errorf("display %d: %v", id, err)
			continue
		}
		time.Sleep(600 * time.Millisecond)
		up, err := macBrightStep(id, 2)
		if err != nil {
			t.Errorf("display %d, back up: %v", id, err)
			continue
		}
		t.Logf("display %d %q by %q: down to %.3f, back to %.3f", id, down.Screen, down.How, down.Level, up.Level)
		if down.Level >= up.Level {
			t.Errorf("display %d didn't get darker and brighter again", id)
		}
	}
}

// A brightness key press, posted the way a keyboard's arrives, reaches the watch with its direction and is taken
// (so no screen changes); with the watch saying no, it would pass.
func TestBrightKeysByHand(t *testing.T) {
	if !byHand {
		t.Skip("posts brightness keys on this Mac: ORBIT_DRAG_BY_HAND=1 runs it")
	}
	var ups, downs atomic.Int32
	stop, err := WatchBrightKeys(func(up bool) bool {
		if up {
			ups.Add(1)
		} else {
			downs.Add(1)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for i := 0; i < 50 && macBrightKeysCur.Load().port.Load() == 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if macBrightKeysCur.Load().port.Load() == 0 {
		t.Fatal("macOS gave no tap (Accessibility)")
	}
	press := func(key int) {
		for _, state := range []int{nxKeyDown, 0x0B} {
			cocoa.Main(func() {
				e := cocoa.Send(cocoa.Class("NSEvent"), "otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
					uint64(evSystemDefined), cocoa.Point{}, uint64(state<<8), float64(0), 0, cocoa.ID(0), int16(sysSubtypeAuxKeys), key<<16|state<<8, -1)
				if ev := cocoa.Get[uintptr](e, "CGEvent"); ev != 0 {
					cg.post(0, ev)
				}
			})
			time.Sleep(60 * time.Millisecond)
		}
	}
	press(nxBrightnessDown)
	press(nxBrightnessDown)
	press(nxBrightnessUp)
	time.Sleep(300 * time.Millisecond)
	if ups.Load() != 1 || downs.Load() != 2 {
		t.Fatalf("the watch saw %d up and %d down, want 1 and 2", ups.Load(), downs.Load())
	}
}

// Every external screen is dimmed to a saved level the way a start does it, and goes back to full when the level
// is taken away.
func TestScreenDimRestoreByHand(t *testing.T) {
	if !byHand {
		t.Skip("changes this Mac's screens: ORBIT_DRAG_BY_HAND=1 runs it")
	}
	if err := loadBright(); err != nil {
		t.Fatal(err)
	}
	var ids [16]uint32
	var n uint32
	if e := cg.activeList(uint32(len(ids)), &ids[0], &n); e != 0 || n == 0 {
		t.Fatalf("no displays (%d)", e)
	}
	last := func(id uint32) float32 {
		tb, ok := macReadTable(id)
		if !ok {
			t.Fatalf("display %d: its table can't be read", id)
		}
		return tb[0][len(tb[0])-1]
	}
	levels, before := map[string]float64{}, map[uint32]float32{}
	for _, id := range ids[:n] {
		if sb.isBuiltin(id) == 0 {
			levels[macBrightKey(id)], before[id] = 0.5, last(id)
		}
	}
	if len(levels) == 0 {
		t.Skip("no external screen")
	}
	ScreenDimRestore(levels)
	time.Sleep(1500 * time.Millisecond)
	for id, was := range before {
		macBright.mu.Lock()
		sc := macBright.screens[id]
		macBright.mu.Unlock()
		if sc != nil && sc.how == BrightDDC {
			t.Logf("display %d answers brightness commands: left alone", id)
			continue
		}
		if got := last(id); got < was*0.45 || got > was*0.55 {
			t.Errorf("display %d: the table ends at %.3f after the restore, want half of %.3f", id, got, was)
		}
	}
	ScreenDimRestore(nil)
	for id, was := range before {
		if got := last(id); got < was*0.98 {
			t.Errorf("display %d: the table ends at %.3f with the level gone, want %.3f again", id, got, was)
		} else {
			t.Logf("display %d: half, then back to %.3f", id, got)
		}
	}
}

// The brightness bar shows on every screen at a level, and goes away by itself. ORBIT_BAR_SHOT names a folder for
// a picture of each screen with the bar on it.
func TestBrightBarByHand(t *testing.T) {
	if !byHand {
		t.Skip("draws on this Mac's screens: ORBIT_DRAG_BY_HAND=1 runs it")
	}
	if err := loadBright(); err != nil {
		t.Fatal(err)
	}
	var ids [16]uint32
	var n uint32
	if e := cg.activeList(uint32(len(ids)), &ids[0], &n); e != 0 || n == 0 {
		t.Fatalf("no displays (%d)", e)
	}
	visible := func() (v bool, r cocoa.Rect) {
		cocoa.Main(func() {
			if p := brightBarMac.panel; p != 0 {
				v = cocoa.Get[bool](p, "isVisible") && cocoa.Get[float64](p, "alphaValue") > 0.5
				r = cocoa.Get[cocoa.Rect](p, "frame")
			}
		})
		return v, r
	}
	for i, id := range ids[:n] {
		for _, lv := range []float64{0.15, 1, 0.69} {
			ShowBright(BrightResult{Level: lv, at: uintptr(id)})
			time.Sleep(250 * time.Millisecond)
		}
		v, r := visible()
		if !v {
			t.Fatalf("display %d: the bar isn't showing", id)
		}
		b := cg.bounds(id)
		t.Logf("display %d (%.0f×%.0f at %.0f,%.0f): the bar is at %+v", id, b.W, b.H, b.X, b.Y, r)
		if dir := os.Getenv("ORBIT_BAR_SHOT"); dir != "" {
			out, err := exec.Command("screencapture", "-x", "-D", strconv.Itoa(i+1), filepath.Join(dir, fmt.Sprintf("bar-%d.png", id))).CombinedOutput()
			if err != nil {
				t.Logf("no picture of display %d: %v %s", id, err, out)
			}
		}
	}
	time.Sleep(brightBarShown + 1500*time.Millisecond)
	if v, _ := visible(); v {
		t.Fatal("the bar stayed")
	}
}
