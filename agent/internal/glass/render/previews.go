// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"slices"
	"time"

	"orbit/internal/glass/core"
)

// What has to be done for the live previews, and in which order. Every call for one waits for Windows' compositor, on a slow PC for some 50 ms,
// so a thread of their own does them, one at a time: the order is asked for anew before each, and what the user did meanwhile counts.

const (
	thumbStep  = 15 * time.Millisecond // of a preview's fade
	aheadAfter = 32 * time.Millisecond // a panel's own first frames come before its previews are made
	hideWait   = 8 * time.Millisecond  // at most, for the previews to go before their panel moves: half a refresh
)

// nearPx is how far a panel may still be off its place when its previews come, which are in theirs from the start. It is past its overshoot
// then. The last swing back is less than that on nearly all screens, and takes another 90 ms that nobody sees as movement.
const nearPx = 3

// preview is one window's picture in a window of the shell.
type preview struct {
	id     uint64
	on, of uintptr // the shell's window and the one that is seen in it
	h      uintptr // HTHUMBNAIL, 0: not made yet
	from   time.Duration
	at     box4 // where it shows, px of on
	margin int32
	asked  time.Duration // when it was asked to show, 0: it is only made ahead
	still  bool          // at once, without the fade
	dirty  bool          // its place or its window may have changed
	shown  uint8         // the opacity it has now
	stepAt time.Duration // when it got that
	gone   bool

	// For the record.
	made, first, last time.Duration // when it was made, when it was first on its way to the screen, and when as strong as it gets
	calls             int           // that placed it
	call              time.Duration // the longest of them
}

// strength is the opacity at a time. It goes by the time and not by steps: what came late is no longer faint.
func (p *preview) strength(now time.Duration) uint8 {
	if p.still {
		return 255
	}
	return uint8(255 * clamp01(float64(now-p.asked+thumbStep)/float64(core.FadeThumb)))
}

type previewDo int

const (
	previewNothing previewDo = iota
	previewFree
	previewMake
	previewPlace
)

// previewJob is one piece of work, with what it needs: the list may change while it is done.
type previewJob struct {
	do       previewDo
	p        preview
	strength uint8
	began    time.Duration
}

// toPlace also notes that it may be on the screen from now on.
func (l *previewList) toPlace(p *preview, now time.Duration) previewJob {
	j := previewJob{do: previewPlace, p: *p, strength: p.strength(now), began: now}
	if p.shown == 0 && l.tooSlow(p) {
		j.strength = 255
	}
	p.shown = max(p.shown, 1)
	j.p.shown = p.shown
	return j
}

// tooSlow says whether there is no time for a fade: it takes two rounds through all that come with this one, and by the last call's time these
// outlast it. Each then comes at once, and all of them stand a round earlier.
func (l *previewList) tooSlow(p *preview) bool {
	n := time.Duration(0)
	for _, o := range l.all {
		if !o.gone && o.asked != 0 && (o.asked-p.asked).Abs() < core.FadeThumb {
			n++
		}
	}
	return 2*n*l.took > core.FadeThumb
}

type previewList struct {
	all    []*preview
	last   uint64
	took   time.Duration // the last call that put one in its place
	failed []uint64      // Windows has no picture of them: the icon under them stays
}

func (l *previewList) find(id uint64) *preview {
	for _, p := range l.all {
		if p.id == id {
			return p
		}
	}
	return nil
}

// add takes in a preview that is made, unseen, from a time on.
func (l *previewList) add(on, of uintptr, from time.Duration) uint64 {
	l.last++
	l.all = append(l.all, &preview{id: l.last, on: on, of: of, from: from})
	return l.last
}

func (l *previewList) show(id uint64, at box4, margin int32, still bool, now time.Duration) {
	p := l.find(id)
	if p == nil || p.gone {
		return
	}
	if p.asked == 0 {
		p.asked = max(now, 1)
	}
	p.at, p.margin, p.still, p.dirty = at, margin, still, true
}

func (l *previewList) drop(ids []uint64) {
	for _, p := range l.all {
		p.gone = p.gone || slices.Contains(ids, p.id)
	}
}

// seen says whether any of these is still on the screen.
func (l *previewList) seen(ids []uint64) bool {
	return slices.ContainsFunc(l.all, func(p *preview) bool { return p.shown > 0 && slices.Contains(ids, p.id) })
}

// next is what to do now, or how long there is nothing to do, 0: until somebody asks for something. What has to go is first, then each preview
// that is to show for its first time, in the order they were asked for, then the fades, then what is made ahead.
func (l *previewList) next(now time.Duration) (job previewJob, wait time.Duration) {
	l.all = slices.DeleteFunc(l.all, func(p *preview) bool { return p.gone && p.h == 0 })
	for _, p := range l.all {
		if p.gone {
			return previewJob{do: previewFree, p: *p}, 0
		}
	}
	for _, p := range l.all {
		switch {
		case p.asked == 0 || p.h != 0 && !p.dirty:
		case p.h == 0:
			return previewJob{do: previewMake, p: *p}, 0
		default:
			return l.toPlace(p, now), 0
		}
	}
	later := func(at time.Duration) {
		if wait == 0 || at-now < wait {
			wait = at - now
		}
	}
	for _, p := range l.all {
		if p.asked == 0 || p.shown == 255 {
			continue
		}
		if at := p.stepAt + thumbStep; at > now {
			later(at)
		} else {
			return l.toPlace(p, now), 0
		}
	}
	for _, p := range l.all {
		if p.asked != 0 || p.h != 0 {
			continue
		}
		if p.from > now {
			later(p.from)
		} else {
			return previewJob{do: previewMake, p: *p}, 0
		}
	}
	return previewJob{}, wait
}

// did takes in how a job went: h is the preview that was made. One that has to go since then is found by the next next.
func (l *previewList) did(j previewJob, h uintptr, ok bool, now time.Duration) {
	took := now - j.began
	if j.do == previewPlace {
		l.took = took
	}
	p := l.find(j.p.id)
	if p == nil {
		return
	}
	switch {
	case j.do == previewFree:
		p.h, p.shown = 0, 0
	case !ok:
		l.failed = append(l.failed, p.id)
		p.gone = true
	case j.do == previewMake:
		p.h, p.made = h, now
	case j.do == previewPlace:
		p.shown, p.stepAt = j.strength, now
		p.calls, p.call = p.calls+1, max(p.call, took)
		if p.first == 0 {
			p.first = now
		}
		if p.last == 0 && p.shown == 255 {
			p.last = now
		}
		if p.at == j.p.at && p.margin == j.p.margin {
			p.dirty = false
		}
	}
}

// since is when the previews came that were asked to show from then on, counted from then.
func (l *previewList) since(from time.Duration) (r core.Previews) {
	for _, p := range l.all {
		if p.gone || p.asked < from || p.last == 0 {
			continue
		}
		if r.Count++; r.Count == 1 {
			r.Asked, r.First = p.asked-from, p.first-from
		}
		r.Asked, r.First = min(r.Asked, p.asked-from), min(r.First, p.first-from)
		r.Made, r.Last = max(r.Made, p.made-from), max(r.Last, p.last-from)
		r.Calls, r.Call = r.Calls+p.calls, max(r.Call, p.call)
	}
	return r
}

// busy says whether something that was asked to show doesn't stand there yet.
func (l *previewList) busy() bool {
	return slices.ContainsFunc(l.all, func(p *preview) bool { return !p.gone && p.asked != 0 && (p.dirty || p.shown < 255) })
}
