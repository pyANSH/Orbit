// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"image"
	"math"
	"runtime"
	"slices"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

// The screen gets no picture for as long as an opening is watched, as when the graphics card is that busy: it is kept as one that
// never came. It once left no trace.
func TestNoPictureIsKept(t *testing.T) {
	defer func(l func() bool, n func(*screenFrames, func(frameLook)) bool) { locked, nextFrames = l, n }(locked, nextFrames)
	if !displayOn(t) || framesOf(boxOf(mainScreen(t))) == nil {
		t.Skip("the display is off, or this Windows doesn't say what it got")
	}
	locked = func() bool { return false }
	nextFrames = func(f *screenFrames, look func(frameLook)) bool {
		return f.next(func(l frameLook) { l.drew = 0; look(l) })
	}
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.Toggle(core.PanelStatus)
	time.Sleep(actForgotten + 500*time.Millisecond)
	r := s.Perf()
	i := slices.IndexFunc(r.Interactions, func(it core.ActJSON) bool { return it.Kind == "open" })
	if i < 0 {
		t.Fatalf("no trace of it: %+v", r.Interactions)
	}
	if it := r.Interactions[i]; it.First != 0 || it.Rest != 0 || it.Cut < float64(actForgotten/time.Millisecond) {
		t.Errorf("%+v", it)
	}
	if k := r.All; k.FirstP95 < float64(actForgotten/time.Millisecond) || k.Cut != 1 {
		t.Errorf("summed up: %+v", k)
	}
}

// When the record says that a closing panel stands, nothing of it is seen any more, so no frame of it can be missing after that.
func TestClosedIsClear(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer procSetThreadDpiContext.Call(must1(procSetThreadDpiContext.Call(^uintptr(3))))
	_, end := curtain(readEnv(false).mon)
	defer end()
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	if s.env.still {
		t.Skip("Windows' animation effects are off")
	}
	for _, panel := range []string{core.PanelLauncher, core.PanelStatus} {
		var at box4
		s.wait(func() {
			s.toggle(panel)
			r := s.surfaces[panel].R
			at = s.phys(core.Rect{X: r.X + r.W/2 - 100, Y: r.Y + r.H/2, W: 200, H: 1})
		})
		time.Sleep(700 * time.Millisecond)
		open := grab(at)
		var from, faded, moves time.Duration
		s.wait(func() {
			f := s.surfaces[panel]
			from = clock()
			s.toggle(panel)
			faded, moves = f.rests(), f.st.top.zoom.rests(1/math.Max(1, math.Max(f.st.top.size.goal())))
		})
		if faded == 0 || faded-from > core.FadeClose+10*time.Millisecond || faded > moves {
			t.Errorf("%s: it stands %v after the closing, its movement %v", panel, faded-from, moves-from)
		}
		time.Sleep(faded - clock() + 20*time.Millisecond) // from this thread to the screen
		early := grab(at)
		time.Sleep(400 * time.Millisecond)
		late := grab(at)
		if differs(open, late) == 0 {
			t.Fatalf("%s wasn't seen", panel)
		}
		if n := differs(early, late); n > 0 {
			t.Errorf("%s: %d of %d points still show it when it is said to stand", panel, n, early.Rect.Dx())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// differs counts the points of two pictures that are not the same.
func differs(a, b *image.RGBA) (n int) {
	for i := 0; i < len(a.Pix); i += 4 {
		for c := range 3 {
			if d := int(a.Pix[i+c]) - int(b.Pix[i+c]); d > 3 || d < -3 {
				n++
				break
			}
		}
	}
	return n
}

// Before the notch is there, what it leads to is made: also when everything is made again.
func TestReadyBeforeShown(t *testing.T) {
	drawn := map[core.Style][]string{core.Float: {core.PanelLauncher, core.PanelStatus}, core.Hub: {core.PanelHub}, core.Rail: {core.PanelSide, core.PanelLauncher}}
	for style, panels := range drawn {
		early := 0
		h := &fakeHost{st: quietDemo()}
		s, err := Open(Options{Settings: core.Settings{Style: style}, Host: h, Scene: func(a core.Settings, b core.Screen, c core.State, ui core.UI) core.Frame {
			if s := current.Load(); !ui.Ahead && s != nil && len(s.surfaces) == 0 && !s.full { // about to be shown
				early++
				for _, p := range panels {
					if f := s.parked[p]; f == nil || len(f.st.late) > 0 {
						t.Errorf("%s shows itself, and %s isn't ready", style, p)
					}
				}
			}
			return scene.Build(a, b, c, ui)
		}})
		if err != nil {
			t.Fatal(err)
		}
		s.wait(func() { s.measuring++ })
		n := 0
		s.wait(func() { n = early; s.full = false; s.rebuild(s.env) })
		if early <= n {
			t.Errorf("%s: it wasn't made again", style)
		}
		s.Close()
	}
}

// After a wake all is made again in turns that leave room for the user in between: none of them is long, nothing shows before the panels
// are there, and a key pressed meanwhile is answered with them, and counts from when it was pressed.
func TestWakeInTurns(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for style, panel := range map[core.Style]string{core.Float: core.PanelLauncher, core.Hub: core.PanelHub, core.Rail: core.PanelLauncher, core.Bar: core.PanelLauncher} {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		s.wait(func() { // every glass window is another one afterwards
			s.stale = true
			s.lookAround()
		})
		begun, seen := time.Now(), false
		for !seen && time.Since(begun) < 3*time.Second {
			s.wait(func() {
				if seen = s.making != 0; !seen {
					return
				}
				if len(s.surfaces) != 0 {
					t.Errorf("%s: something shows before all is made", style)
				}
				procPostMessageW.Call(s.ctl, wmKey, uintptr(core.KeyToggle), 0)
			})
		}
		if !seen {
			t.Fatalf("%s: nobody can get in while all is made again", style)
		}
		var parked int
		eventually(t, string(style)+" is back, with the panel", func() (ok bool) {
			s.wait(func() { ok, parked = s.making == 0 && s.shown(panel), len(s.parked) })
			return ok
		})
		if style == core.Float && parked == 0 { // status is still to be opened
			t.Errorf("%s: it shows itself, and nothing else is ready", style)
		}
		time.Sleep(600 * time.Millisecond)
		r := s.Perf()
		for _, x := range r.Stalls {
			if x.Turn == "timer make" && x.Took > 50 {
				t.Errorf("%s: one turn of it takes %.0f ms", style, x.Took)
			}
		}
		if i := slices.IndexFunc(r.Interactions, func(it core.ActJSON) bool { return it.Kind == "open" && it.What == panel }); i >= 0 {
			if it := r.Interactions[i]; it.By != "key" || it.Cold {
				t.Errorf("%s: in the record: %+v", style, it)
			}
		} else if displayOn(t) && !locked() {
			t.Errorf("%s: the opening isn't in the record", style)
		}
		s.Close()
	}
}

// The minute ends in the middle of an opening: the clock is drawn anew, and all is brought up to date. The opening has the limits of any other.
func TestOpeningAcrossMinute(t *testing.T) {
	screenOn(t)
	ownPointer(t, -9000, -9000)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer procSetThreadDpiContext.Call(must1(procSetThreadDpiContext.Call(^uintptr(3))))
	_, end := curtain(readEnv(false).mon)
	defer end()
	for style, panel := range map[core.Style]string{core.Float: core.PanelStatus, core.Bar: core.PanelLauncher, core.Rail: core.PanelSide, core.Hub: core.PanelHub} {
		s, _ := openReal(t, core.Settings{Style: style, Rest: core.RestAlways}, quietDemo())
		if s.env.still {
			t.Skip("Windows' animation effects are off")
		}
		minutes := 0 // the UI thread's
		s.wait(func() {
			s.opt.Scene = func(a core.Settings, b core.Screen, st core.State, ui core.UI) core.Frame {
				st.Now = st.Now.Add(time.Duration(minutes) * time.Minute)
				return scene.Build(a, b, st, ui)
			}
		})
		ready := func() (ok bool) {
			s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
			return ok
		}
		const rounds = 4
		for range rounds {
			eventually(t, string(style)+": all is made ahead", ready)
			s.Toggle(panel)
			time.Sleep(80 * time.Millisecond)
			drawn := 0
			s.wait(func() {
				if s.surfaces[panel] == nil || s.surfaces[panel].rests() <= clock() {
					t.Errorf("%s: %s isn't opening any more", style, panel)
				}
				minutes++
				drawn = s.i.drawn
				s.timer(timerTick, 0)
			})
			time.Sleep(600 * time.Millisecond)
			s.wait(func() {
				if s.i.drawn == drawn {
					t.Errorf("%s: the clock wasn't drawn anew", style)
				}
			})
			s.Toggle(panel)
			time.Sleep(400 * time.Millisecond)
		}
		opened := 0
		r := s.Perf()
		for _, it := range r.Interactions {
			if it.Kind != "open" {
				continue
			}
			opened++
			share := 100 * float64(it.Missed) / float64(max(1, it.Frames+it.Missed))
			gap := max(float64(core.MaxGap)/1e6, 2.5*1000/max(r.Around.Hz, 1))
			t.Logf("%s, %s: first frame %.0f ms, stands %.0f ms, whole %.0f ms, %.0f %% of the frames missing, longest pause %.0f ms", style, it.What, it.First, it.Rest, it.Whole, share, it.Gap)
			if limit := float64(core.MaxRest / time.Millisecond); it.First <= 0 || it.First > float64(core.MaxFirstFrame/time.Millisecond) || it.Rest <= 0 || it.Rest > limit ||
				it.Whole <= 0 || it.Whole > limit || share > core.MaxMissed || it.Gap > gap || it.Cold {
				t.Errorf("%s: over a budget: %+v", style, it)
			}
		}
		if opened != rounds {
			t.Errorf("%s: %d openings in the record", style, opened)
		}
		s.Close()
	}
}
