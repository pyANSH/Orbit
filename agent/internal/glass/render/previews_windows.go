// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"runtime"
	"slices"
	"sync"
	"time"

	"orbit/internal/glass/core"
)

// previews is the thread that talks to Windows about the live previews. Windows wants the window they show in to be this program's, not this
// thread's.
type previews struct {
	mu    sync.Mutex
	list  previewList
	quit  bool
	wake  chan struct{}
	did   chan struct{} // a job is done
	ended chan struct{}
	stand func(failed []uint64) // all that was asked for stands, or Windows has no picture of it; on that thread

	// Fields for the tests.
	register func(on, of uintptr) (h uintptr, ok bool)
	place    func(h uintptr, at box4, margin int32, opacity uint8) bool
	free     func(h uintptr)
}

func newPreviews(stand func(failed []uint64)) *previews {
	return &previews{wake: make(chan struct{}, 1), did: make(chan struct{}, 1), ended: make(chan struct{}), stand: stand,
		register: registerThumb, place: placeThumb, free: freeThumb}
}

func nudge(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (v *previews) run() {
	runtime.LockOSThread() // never unlocked: the thread ends with this
	defer close(v.ended)
	procSetThreadDpiContext.Call(^uintptr(3)) // the pixels of the thread that draws
	busy := false
	for {
		v.mu.Lock()
		job, wait := v.list.next(clock())
		was, failed := busy, v.list.failed
		busy, v.list.failed = v.list.busy(), nil
		over := v.quit && len(v.list.all) == 0
		v.mu.Unlock()
		if over {
			return
		}
		if was && !busy || len(failed) > 0 {
			v.stand(failed)
		}
		if job.do == previewNothing {
			var later <-chan time.Time
			if wait > 0 {
				later = time.After(wait)
			}
			select {
			case <-v.wake:
			case <-later:
			}
			continue
		}
		var h uintptr
		ok := true
		switch job.do {
		case previewFree:
			v.free(job.p.h)
		case previewMake:
			h, ok = v.register(job.p.on, job.p.of)
		case previewPlace:
			ok = v.place(job.p.h, job.p.at, job.p.margin, job.strength)
		}
		v.mu.Lock()
		v.list.did(job, h, ok, clock())
		busy = busy || job.do == previewPlace // what was asked for and done since the last look ends too
		v.mu.Unlock()
		nudge(v.did)
	}
}

func (v *previews) add(on, of uintptr, from time.Duration) uint64 {
	v.mu.Lock()
	id := v.list.add(on, of, from)
	v.mu.Unlock()
	nudge(v.wake)
	return id
}

func (v *previews) show(id uint64, at box4, margin int32, still bool) {
	v.mu.Lock()
	v.list.show(id, at, margin, still, clock())
	v.mu.Unlock()
	nudge(v.wake)
}

// drop takes previews away. It waits for those that are seen, but not longer than hideWait: then their panel goes first, and Windows is late.
func (v *previews) drop(ids ...uint64) {
	if len(ids) == 0 {
		return
	}
	v.mu.Lock()
	v.list.drop(ids)
	seen := v.list.seen(ids)
	v.mu.Unlock()
	nudge(v.wake)
	if !seen {
		return
	}
	end := time.NewTimer(hideWait)
	defer end.Stop()
	for seen {
		select {
		case <-v.did:
		case <-end.C:
			return
		}
		v.mu.Lock()
		seen = v.list.seen(ids)
		v.mu.Unlock()
	}
}

func (v *previews) since(from time.Duration) core.Previews {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.list.since(from)
}

func (v *previews) busy() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.list.busy()
}

// close takes all of them away and ends the thread, which has a moment for it.
func (v *previews) close() {
	v.mu.Lock()
	for _, p := range v.list.all {
		p.gone = true
	}
	v.quit = true
	v.mu.Unlock()
	nudge(v.wake)
	select {
	case <-v.ended:
	case <-time.After(500 * time.Millisecond):
	}
}

// ---- the shell's side, on the thread that draws --------------------------------------------------------

// thumb is a preview that was asked for.
type thumb struct {
	id   uint64
	hwnd uintptr // the window that is seen
	at   box4    // what it was put into
}

func (s *Shell) picturesOf() *previews {
	if s.pictures == nil {
		s.pictures = newPreviews(func(failed []uint64) { s.do(func() { s.thumbsStand(failed) }) })
		go s.pictures.run()
	}
	return s.pictures
}

// thumbsStand hears that the previews are on the screen. One that Windows has no picture for is asked for again with the next change.
func (s *Shell) thumbsStand(failed []uint64) {
	for _, f := range s.surfaces {
		for _, m := range []map[string]thumb{f.thumbs, f.ahead} {
			for k, t := range m {
				if slices.Contains(failed, t.id) {
					delete(m, k)
				}
			}
		}
	}
	s.pace.thumbs = s.alarms.at[timerThumbs] != 0 || s.picturesOf().busy()
}

// makeAhead has the previews of a panel that still moves made, unseen: when it is nearly there they only have to be shown.
func (s *Shell) makeAhead(f *surface) {
	for _, p := range f.places {
		n := p.Node
		if n.Kind != core.Thumb || n.HWND == 0 || overlap(p.r, p.seen) != p.r {
			continue
		}
		if t, ok := f.ahead[p.Key]; ok && t.hwnd == n.HWND {
			continue
		} else if ok {
			s.picturesOf().drop(t.id)
		}
		if t, ok := f.thumbs[p.Key]; ok && t.hwnd == n.HWND {
			continue
		}
		if f.ahead == nil {
			f.ahead = map[string]thumb{}
		}
		f.ahead[p.Key] = thumb{id: s.picturesOf().add(f.hwnd, n.HWND, clock()+aheadAfter), hwnd: n.HWND}
	}
}

// dropThumbs takes away all previews of a surface, also those that nobody has seen yet.
func (s *Shell) dropThumbs(f *surface) {
	var ids []uint64
	for _, m := range []map[string]thumb{f.thumbs, f.ahead} {
		for _, t := range m {
			ids = append(ids, t.id)
		}
		clear(m)
	}
	if len(ids) > 0 {
		defer s.pace.Enter(s.pace.Enter(core.PhaseThumbs))
		s.picturesOf().drop(ids...)
	}
}
