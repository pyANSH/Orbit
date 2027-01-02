// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"fmt"
	"math"
	"runtime"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene/demo"
)

// The plain window that the shell is compared with where no graphics card draws the desktop: what it can't do there, nobody can.

const (
	plainFor   = animFor                // as long as the shell is measured
	plainEvery = 420 * time.Millisecond // as render.Shell.Measure opens and closes the panels
)

// plain measures a window of the size of the style's largest panel, in its place, while there is no shell.
func (w *worker) plain(s core.Style) (p plain, err error) {
	mon, _ := primary()
	_, end := backdrop(wallpaper(int(mon.r-mon.l), int(mon.b-mon.t)), false)
	defer end()
	sc := core.Screen{Scale: scaleNow()}
	sc.W, sc.H = float64(mon.r-mon.l)/sc.Scale, float64(mon.b-mon.t)/sc.Scale
	at := largest(s, core.Rest(*rest), sc, demo.Heavy(time.Now()))
	toggle, gone := plainWindow(stripOf(at, sc.Scale, mon), sc.Scale)
	defer gone()
	time.Sleep(firstAfter)

	var firsts []time.Duration
	for range openRounds {
		first, _, _, err := see(at, mon, sc.Scale, toggle)
		if err != nil {
			return p, fmt.Errorf("the plain window: %w", err)
		}
		firsts = append(firsts, first)
		toggle()
		time.Sleep(2 * plainMoves)
	}

	stop, got := make(chan struct{}), make(chan []time.Duration, 1)
	go func() { got <- intervals(stop) }()
	tick := time.NewTicker(plainEvery)
	defer tick.Stop()
	for over := time.After(plainFor); over != nil; {
		select {
		case <-tick.C:
			toggle()
		case <-over:
			over = nil
		}
	}
	close(stop)
	frames := <-got
	p.frame = frameTime()
	if len(frames) == 0 || p.frame == 0 {
		return p, errNoFrames
	}
	p.missed, p.p95 = core.MissedOf(frames, p.frame), core.Percentile(frames, 95)
	p.frames = int(math.Round(float64(len(frames)) / (1 - p.missed/100)))
	p.first, p.worst = core.Percentile(firsts, 50), core.Percentile(firsts, 100)
	return p, nil
}

// plainWindow makes that window, which nobody sees yet. toggle has it come or go, moving and fading.
func plainWindow(at rect, scale float64) (toggle, end func()) {
	made, turns, quit, gone := make(chan struct{}), make(chan struct{}, 4), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procThreadDpi.Call(perMonitorV2)
		registerBack()
		const ex, popup = 0x8 | 0x80 | 0x20 | 0x08000000 | layeredStyle, 0x80000000 // topmost, a tool window, nothing for the pointer, never active
		long, high := at.r-at.l, at.b-at.t
		h, _, _ := procCreateWindow.Call(ex, uintptr(unsafe.Pointer(wide(backClass))), uintptr(unsafe.Pointer(wide("orbit-shell"))), popup, uintptr(at.l), uintptr(at.t), uintptr(long), uintptr(high), 0, 0, 0, 0)
		defer procDestroy.Call(h)
		put := func(off float64, alpha uint8) {
			const byAlpha, noSize, noOrder, noActivate = 2, 0x1, 0x4, 0x10
			procSetLayered.Call(h, 0, uintptr(alpha), byAlpha)
			procSetWindowPos.Call(h, 0, uintptr(at.l), uintptr(at.t+int32(off*scale)), 0, 0, noSize|noOrder|noActivate)
		}
		put(0, 0)
		procShow.Call(h, 4)
		paintOn(h, page(int(long), int(high)), long, high)
		close(made)
		comes, moves, from := false, false, time.Time{}
		for {
			for m := (message{}); ; {
				if r, _, _ := procPeek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
					break
				}
				procDispatch.Call(uintptr(unsafe.Pointer(&m)))
			}
			wait := 10 * time.Millisecond // for the messages
			if moves {
				wait = 0
			}
			select {
			case <-quit:
				return
			case <-turns:
				comes, moves, from = !comes, true, time.Now()
			case <-time.After(wait):
			}
			if moves {
				since := time.Since(from)
				put(plainAt(since, comes))
				moves = since < plainMoves
				procDwmFlush.Call() // one step for each frame
			}
		}
	}()
	<-made
	return func() { turns <- struct{}{} }, func() { close(quit); <-gone }
}
