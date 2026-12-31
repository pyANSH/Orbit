// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"math"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

var (
	procGetDCTest       = user32.NewProc("GetDC")
	procReleaseDCTest   = user32.NewProc("ReleaseDC")
	procFillRectTest    = user32.NewProc("FillRect")
	procGetSysColorTest = user32.NewProc("GetSysColorBrush")
)

func mainScreen(t *testing.T) platform.Monitor {
	t.Helper()
	all, err := platform.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(m platform.Monitor) bool { return m.Primary })
	if i < 0 {
		t.Fatalf("no main screen in %+v", all)
	}
	return all[i]
}

func boxOf(m platform.Monitor) box4 {
	return box4{int32(m.X), int32(m.Y), int32(m.X + m.Width), int32(m.Y + m.Height)}
}

// The frames are looked up for the shell's own screen, not for a slower or faster one beside it, and time goes on in them at its
// pace, whether or not anything is drawn. A lock screen is as good as the desktop for this.
func TestFramesOf(t *testing.T) {
	if !displayOn(t) {
		t.Skip("the display is off")
	}
	defer procSetThreadDpiContext.Call(must1(procSetThreadDpiContext.Call(^uintptr(3))))
	f := framesOf(boxOf(mainScreen(t)))
	if f == nil {
		if major, build := windowsBuild(); major >= 10 && build >= 22000 {
			t.Fatal("this Windows has the statistics, and they aren't found")
		}
		t.Skip("this Windows doesn't say which screen got a picture")
	}
	_, hz, others := displays()
	if off := f.every.Seconds() * hz; math.Abs(off-1) > 0.05 {
		t.Errorf("a refresh is %v on a screen at %v Hz (others: %v)", f.every, hz, others)
	}
	from, began := f.at, clock()
	var last time.Duration
	looks := 0
	for clock()-began < 200*time.Millisecond {
		procDwmFlush.Call()
		if !f.next(func(l frameLook) {
			if looks++; l.at < l.last || l.last < last || l.drew < 0 || l.began <= 0 {
				t.Errorf("%+v after %v", l, last)
			}
			last = l.at
		}) {
			t.Fatal("the screen is gone")
		}
	}
	if went, took := f.at-from, clock()-began; looks == 0 || f.passed < looks || (went-took).Abs() > 30*time.Millisecond {
		t.Errorf("%d looks went %v on in %v", looks, went, took)
	}
	if n := math.Mod((f.at-from).Seconds()*hz+0.5, 1) - 0.5; math.Abs(n) > 0.2 {
		t.Errorf("%v isn't a whole number of refreshes", f.at-from)
	}
	if framesOf(box4{-30000, -30000, -29000, -29000}) != nil && len(others) > 0 {
		t.Error("frames of a screen that isn't there")
	}
}

func must1(r, _ uintptr, _ error) uintptr { return r }

func windowsBuild() (major, build uint32) {
	v := windows.RtlGetVersion()
	return v.MajorVersion, v.BuildNumber
}

// Behind a lock screen the display goes on while the shell's desktop stands. Frames that nobody drew are missing ones, whatever
// DwmFlush says, and none of it is kept while the PC is locked.
func TestBehindLockScreen(t *testing.T) {
	defer func(l func() bool) { locked = l }(locked)
	count := func(s *Shell) (open []core.ActJSON) {
		s.Toggle(core.PanelStatus)
		time.Sleep(actForgotten + 500*time.Millisecond)
		for _, it := range s.Perf().Interactions {
			if it.Kind == "open" {
				open = append(open, it)
			}
		}
		return open
	}
	locked = func() bool { return true }
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	if l := count(s); len(l) != 0 {
		t.Errorf("kept while locked: %+v", l)
	}
	s.Close()
	if !platform.ScreenLocked() || !displayOn(t) || framesOf(boxOf(mainScreen(t))) == nil {
		return
	}
	locked = func() bool { return false }
	s, _ = openReal(t, core.Settings{Style: core.Float}, quietDemo())
	for _, it := range count(s) { // the clock on the lock screen may have been drawn meanwhile
		if it.Frames+it.Missed > 0 && it.Missed < 3*it.Frames {
			t.Errorf("nothing was drawn, and %d frames count, %d are missing", it.Frames, it.Missed)
		}
		t.Logf("behind the lock screen: %d drawn, %d missing, the longest pause %.0f ms", it.Frames, it.Missed, it.Gap)
	}
}
