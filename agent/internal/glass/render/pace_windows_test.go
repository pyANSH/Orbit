// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
	"orbit/internal/platform"
)

// TestPace says how smoothly the panels open here with as much in them as a PC in use has: with the glass as it is, without blur, and with
// a glass for every notification, as it once was. It opens each panel over the desktop a dozen times, so it only runs when it is asked
// for: ORBIT_GLASS_PACE is what the graphics card does meanwhile, for the log ("idle", "busy": the caller has to see to that).
func TestPace(t *testing.T) {
	load := os.Getenv("ORBIT_GLASS_PACE")
	if load == "" {
		t.Skip("ORBIT_GLASS_PACE isn't set")
	}
	screenOn(t)
	st := demo.Heavy(time.Now())
	st.Media.Playing, st.Quiet = false, true
	apart := func(set core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
		f := scene.Build(set, sc, st, ui)
		var walk func(n *core.Node)
		walk = func(n *core.Node) {
			if n.ID == "news" {
				n.Mat = core.None
			}
			if strings.HasPrefix(n.ID, "n:") && !strings.Contains(n.ID, "/") {
				n.Mat = core.DarkGlass
			}
			for _, k := range n.Kids {
				walk(k)
			}
		}
		for _, s := range f.Surfaces {
			walk(s.Root)
		}
		return f
	}
	for _, c := range []struct {
		style core.Style
		panel string
	}{{core.Float, core.PanelStatus}, {core.Float, core.PanelLauncher}, {core.Hub, core.PanelHub}, {core.Rail, core.PanelSide}} {
		for _, glass := range []string{"a glass for each notification", "one glass", "without blur"} {
			if glass == "a glass for each notification" && c.panel != core.PanelStatus {
				continue
			}
			s, _ := openReal(t, core.Settings{Style: c.style, Light: glass == "without blur"}, st)
			if s.env.still || s.env.opaque {
				t.Skip("Windows' animation or transparency effects are off")
			}
			if strings.HasPrefix(glass, "a glass") {
				s.wait(func() { s.opt.Scene = apart; s.freeParked(); s.warmAll(0) })
			}
			eventually(t, "all is made ahead", func() (ok bool) {
				s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
				return ok
			})
			for range 12 {
				s.Toggle(c.panel)
				time.Sleep(600 * time.Millisecond)
				s.Toggle(c.panel)
				time.Sleep(500 * time.Millisecond)
			}
			for _, k := range s.Perf().Kinds {
				if k.Kind == "open "+c.panel {
					t.Logf("graphics card %s, %s, %s: %d openings, %.1f %% of the frames missing, longest frame %.1f ms, first frame %.0f ms, stands after %.0f ms, %d unfinished",
						load, c.panel, glass, k.Count, k.Missed, k.GapP95, k.FirstP95, k.RestP95, k.Cut)
				}
				if k.Kind == "close "+c.panel {
					line := fmt.Sprintf("graphics card %s, %s, %s: %d closings, %.1f %% of the frames missing, longest frame %.1f ms, first frame %.0f ms", load, c.panel, glass, k.Count, k.Missed, k.GapP95, k.FirstP95)
					t.Log(line)
					// With other work on the graphics card its frames aren't the shell's alone, and the openings' budgets hold. What the glass
					// once was is there to compare with.
					missed, gap := core.MaxCloseMissed, 2.1*1000/s.Perf().Around.Hz
					if load != "idle" {
						missed, gap = core.MaxMissed, float64(core.MaxGap/time.Millisecond)
					}
					if strings.HasPrefix(glass, "a glass") {
						continue
					}
					if k.Missed > missed || k.GapP95 > gap || k.FirstP95 > float64(core.MaxFirstFrame/time.Millisecond) {
						t.Errorf("over a budget: %s", line)
					}
				}
			}
			s.Close()
		}
	}
}

// What is drawn and what is left out, by two sources that know nothing of each other: the compositor's statistics, as the shell's record
// has them, and Windows' screen capture, which gives every new picture of the desktop. A small window changes its colour at every
// refresh, but for a pause of ten. How many of those pictures Windows leaves out by itself is not ours to say, only that both sources
// have the same number. DwmFlush's time alone, which knows of no picture, has to fail that.
//
// It stands here because tests run in the order of their files: the capture loads the graphics card's driver into this process, some 12 MB
// that TestLoad would take for the shell's.
func TestFramesAgainstCapture(t *testing.T) {
	screenOn(t)
	software := drawnInSoftware(t, "whether the capture has as many pictures as the statistics: it gets only some of them. The pause is compared")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer procSetThreadDpiContext.Call(must1(procSetThreadDpiContext.Call(^uintptr(3))))
	m := mainScreen(t)
	f := framesOf(boxOf(m))
	if f == nil {
		t.Skip("this Windows doesn't say which screen got a picture")
	}
	if err := registerClass(); err != nil {
		t.Fatal(err)
	}
	_, end := curtain(boxOf(m)) // over whatever moves on the desktop
	defer end()
	time.Sleep(time.Second)
	const side, pause = 64, 10
	at := box4{int32(m.X) + 8, int32(m.Y) + 8, int32(m.X) + 8 + side, int32(m.Y) + 8 + side}
	h := newWindow(wsExToolWindow|wsExNoActivate|wsExTopmost, at)
	defer destroyWindow(h)
	procShowWindow.Call(h, 8) // without taking the focus
	paint := func(i int) {
		dc, _, _ := procGetDCTest.Call(h)
		brush, _, _ := procGetSysColorTest.Call(uintptr(5 + i%2*3)) // COLOR_WINDOW, COLOR_WINDOWTEXT
		r := box4{0, 0, side, side}
		procFillRectTest.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
		procReleaseDCTest.Call(h, dc)
	}
	d, err := platform.OpenDuplicator(m)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// agrees compares a count with what was captured: from the first picture to the last, those at every refresh but the captured ones were
	// left out.
	const few = 5
	agrees := func(seen core.FrameWatch, at []time.Duration, gap time.Duration) bool {
		if software {
			return (seen.Gap - gap).Abs() <= 3*f.every
		}
		left := int((at[len(at)-1]-at[0]+f.every/2)/f.every) + 1 - len(at)
		return math.Abs(float64(seen.Frames+1-len(at))) <= few && math.Abs(float64(seen.Missed-left)) <= few && (seen.Gap-gap).Abs() <= 3*f.every
	}
	good, blind := 0, 0
	for round := range 8 {
		var on atomic.Bool
		on.Store(true)
		caught := make(chan []time.Duration)
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			var at []time.Duration
			d.Next(image.Rect(0, 0, 1, 1), 50*time.Millisecond)
			close(ready)
			for on.Load() {
				if _, changed, err := d.Next(image.Rect(0, 0, 1, 1), 50*time.Millisecond); err != nil {
					break
				} else if changed {
					at = append(at, clock())
				}
			}
			caught <- at
		}()
		<-ready
		seen, pace := core.FrameWatch{Every: f.every}, core.FrameWatch{Every: f.every}
		f.next(func(frameLook) {})
		told := clock()
		last := told
		step := func(i int) {
			if i >= 0 {
				paint(i)
			}
			pump()
			procDwmFlush.Call()
			f.next(func(l frameLook) { seen.Frame(l.began, l.last, l.at, l.drew, told, 1<<62) })
			now := clock()
			pace.Frame(last, last, now, 1, told, 1<<62)
			last = now
		}
		for i := range 60 {
			step(i)
		}
		for range pause {
			step(-1)
		}
		for i := range 60 {
			step(i)
		}
		on.Store(false)
		at := <-caught
		var gap time.Duration
		for i := 1; i < len(at); i++ {
			gap = max(gap, at[i]-at[i-1])
		}
		if len(at) < 2 {
			continue
		}
		t.Logf("round %d: %d pictures and %d left out, the longest pause %v; captured %d in %d refreshes, the longest pause %v; by DwmFlush %d and %d, %v", round,
			seen.Frames, seen.Missed, seen.Gap, len(at), int((at[len(at)-1]-at[0]+f.every/2)/f.every)+1, gap, pace.Frames, pace.Missed, pace.Gap)
		if gap < (pause-2)*f.every { // something else on the desktop moved in the pause
			continue
		}
		if agrees(pace, at, gap) {
			blind++
		}
		if seen.Missed >= pause-3 && agrees(seen, at, gap) {
			good++
		}
	}
	if blind > 0 {
		t.Errorf("%d rounds agree with DwmFlush's time too: the comparison can't fail", blind)
	}
	if good < 4 {
		t.Errorf("only %d of 8 rounds agree", good)
	}
}
