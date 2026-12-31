// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Which pictures of the desktop the shell's own screen was given, and when: the statistics that Windows' compositor keeps of
// each of its frames, by screen (Windows 11). DwmGetCompositionTimingInfo has a frame count too, but that only counts how often the
// process asked for it, and DwmFlush says that time for a frame went by, not that anything was drawn in it.

var (
	dcomp                = windows.NewLazySystemDLL("dcomp.dll")
	procFrameID          = dcomp.NewProc("DCompositionGetFrameId")
	procFrameStats       = dcomp.NewProc("DCompositionGetStatistics")
	procTargetStats      = dcomp.NewProc("DCompositionGetTargetStatistics")
	procDisplayPathSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	procDisplayPaths     = user32.NewProc("QueryDisplayConfig")
)

type luid struct{ low, high uint32 }

// frameTarget is COMPOSITION_TARGET_ID: a screen. unique is another one whenever its mode is set.
type frameTarget struct {
	display, renders       luid
	source, target, unique uint32
}

type pictureStats struct { // COMPOSITION_STATS
	drawn, refresh, virtual, _ uint32
	at                         uint64
}

type targetStats struct { // COMPOSITION_TARGET_STATS
	waiting, _   uint32
	sent, vblank uint64
	shown, done  pictureStats
}

// screenFrames follows the pictures of one screen.
type screenFrames struct {
	mon    box4
	to     frameTarget
	every  time.Duration // how often the screen shows one
	id     uint64        // the last frame of the compositor that was looked at
	drawn  uint32
	at     time.Duration
	passed int // frames of the compositor since the start
}

// frameLook is one frame of the compositor. drew is how many new pictures the screen got since the last one, nearly always 0 or 1.
type frameLook struct {
	began    time.Duration // when the compositor took what the picture is made of
	last, at time.Duration // the screen's refreshes that this is about
	drew     int
}

// framesOf starts with the frame after this moment. nil: this Windows doesn't say it, or the screen isn't there.
func framesOf(mon box4) *screenFrames {
	f := &screenFrames{mon: mon}
	var ok bool
	if f.id, ok = doneFrame(); !ok || !f.find() {
		return nil
	}
	return f
}

// doneFrame is the latest frame whose statistics are complete.
func doneFrame() (id uint64, ok bool) {
	if procFrameID.Find() != nil || procFrameStats.Find() != nil || procTargetStats.Find() != nil {
		return 0, false
	}
	const completed = 2
	hr, _, _ := procFrameID.Call(completed, uintptr(unsafe.Pointer(&id)))
	return id, int32(hr) >= 0
}

// find looks for the screen in the frame it is at.
func (f *screenFrames) find() bool {
	var stats [3]uint64
	var all [16]frameTarget
	n := uint32(0)
	hr, _, _ := procFrameStats.Call(uintptr(f.id), uintptr(unsafe.Pointer(&stats)), uintptr(len(all)), uintptr(unsafe.Pointer(&all)), uintptr(unsafe.Pointer(&n)))
	if int32(hr) < 0 || n == 0 {
		return false
	}
	display, source, ok := luid{}, uint32(0), false
	if n > 1 {
		if display, source, ok = sourceOf(f.mon); !ok {
			return false
		}
	}
	for _, to := range all[:min(int(n), len(all))] {
		if n > 1 && (to.display != display || to.source != source) {
			continue
		}
		if st, ok := statsOf(f.id, &to); ok && st.vblank > 0 {
			f.to, f.drawn, f.at, f.every = to, st.shown.drawn, ticks(st.shown.at), max(ticks(st.vblank), time.Millisecond)
			return true
		}
	}
	return false
}

func statsOf(id uint64, to *frameTarget) (st targetStats, ok bool) {
	hr, _, _ := procTargetStats.Call(uintptr(id), uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(&st)))
	return st, int32(hr) >= 0
}

// next calls look for each frame since the last call. false: the screen is gone. The compositor remembers more than a hundred
// frames, so nothing is lost when this thread comes late.
func (f *screenFrames) next(look func(frameLook)) bool {
	done, ok := doneFrame()
	if !ok {
		return false
	}
	for f.id < done {
		f.id = max(f.id+1, done-min(done, 100))
		f.passed++
		var stats [3]uint64
		n := uint32(0)
		hr, _, _ := procFrameStats.Call(uintptr(f.id), uintptr(unsafe.Pointer(&stats)), 0, 0, uintptr(unsafe.Pointer(&n)))
		st, ok := statsOf(f.id, &f.to)
		if !ok || int32(hr) < 0 {
			if f.id == done && !f.find() { // another mode of the same screen, or none
				return false
			}
			continue
		}
		l := frameLook{began: ticks(stats[0]), last: f.at, at: ticks(st.shown.at), drew: int(int32(st.shown.drawn - f.drawn))}
		if l.drew <= 0 && l.at <= f.at { // a frame without a picture is dated at the refresh before it, a picture at the one it shows in
			continue
		}
		l.at, l.drew = max(l.at, f.at), max(l.drew, 0)
		f.at, f.drawn = l.at, st.shown.drawn
		look(l)
	}
	return true
}

// ticks is a time of Windows' performance counter on the shell's clock.
func ticks(n uint64) time.Duration {
	f := uint64(qpf())
	return time.Duration(n/f)*time.Second + time.Duration(n%f*uint64(time.Second)/f)
}

type displayMode struct { // DISPLAYCONFIG_MODE_INFO with a source's mode in it
	kind, id     uint32
	display      luid
	w, h, format uint32
	x, y         int32
	_            [28]byte
}

// sourceOf is what the graphics driver calls the screen at mon.
func sourceOf(mon box4) (display luid, source uint32, ok bool) {
	const active, isSource, pathSize = 2, 1, 72
	for range 3 { // the screens may change between the two calls
		var paths, modes uint32
		if r, _, _ := procDisplayPathSizes.Call(active, uintptr(unsafe.Pointer(&paths)), uintptr(unsafe.Pointer(&modes))); r != 0 || paths == 0 || modes == 0 {
			return display, 0, false
		}
		p, m := make([]byte, paths*pathSize), make([]displayMode, modes)
		r, _, _ := procDisplayPaths.Call(active, uintptr(unsafe.Pointer(&paths)), uintptr(unsafe.Pointer(&p[0])), uintptr(unsafe.Pointer(&modes)), uintptr(unsafe.Pointer(&m[0])), 0)
		if windows.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER {
			continue
		}
		if r != 0 {
			return display, 0, false
		}
		for _, x := range m[:modes] {
			if x.kind == isSource && x.x == mon.l && x.y == mon.t {
				return x.display, x.id, true
			}
		}
		return display, 0, false
	}
	return display, 0, false
}

// byScreen says that frames are counted by the pictures the screen got.
func (s *Shell) byScreen() bool {
	e := s.seen.Load()
	return e != nil && framesOf(e.env.mon) != nil
}
