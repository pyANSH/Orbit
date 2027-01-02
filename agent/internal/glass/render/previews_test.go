// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// worked does all there is to do, each call taking so long, and says what was done. between is asked after each.
func worked(l *previewList, now *time.Duration, each time.Duration, between func(done string)) (did []string) {
	for range 500 {
		j, wait := l.next(*now)
		if j.do == previewNothing {
			if wait == 0 {
				return did
			}
			*now += wait
			continue
		}
		what := fmt.Sprintf("%s %d", [...]string{"", "free", "make", "place"}[j.do], j.p.id)
		if j.do == previewPlace {
			what += fmt.Sprintf(" %d", j.strength)
		}
		if between != nil {
			between(what) // while Windows is at it
		}
		*now += each
		l.did(j, uintptr(j.p.id)+100, true, *now)
		did = append(did, what)
	}
	return append(did, "no end")
}

// The previews of a panel that opens: made while it moves but not with its first frames, shown one after the other when it stands.
func TestPreviewOrder(t *testing.T) {
	const ms = time.Millisecond
	at := box4{0, 0, 100, 60}
	l, now := &previewList{}, time.Second
	began := now
	for i := range 3 {
		l.add(1, uintptr(10+i), now+aheadAfter)
	}
	if j, wait := l.next(now); j.do != previewNothing || wait != aheadAfter || l.busy() {
		t.Errorf("with the first frames: %+v, %v", j, wait)
	}
	if did := worked(l, &now, 5*ms, nil); !slices.Equal(did, []string{"make 1", "make 2", "make 3"}) || l.busy() {
		t.Errorf("while it moves: %v", did)
	}
	if now-began < aheadAfter {
		t.Error("too early")
	}
	for id := range uint64(3) {
		l.show(id+1, at, 2, false, now)
	}
	if !l.busy() {
		t.Error("nothing to wait for")
	}
	did := worked(l, &now, ms, nil)
	if !slices.Equal(did, []string{"place 1 85", "place 2 90", "place 3 96", "place 1 175", "place 2 181", "place 3 187", "place 1 255", "place 2 255", "place 3 255"}) || l.busy() {
		t.Errorf("fast: %v", did)
	}

	// On a slow PC the steps of the fade that nobody would see are left out.
	l.show(1, at, 2, false, now)
	l.drop([]uint64{2, 3})
	l.add(1, 20, 0)
	l.add(1, 21, 0)
	now += time.Second
	l.show(4, at, 2, false, now)
	l.show(5, at, 2, false, now)
	if did := worked(l, &now, 40*ms, nil); !slices.Equal(did, []string{"free 2", "free 3", "place 1 255", "make 4", "place 4 255", "make 5", "place 5 255"}) {
		t.Errorf("slow: %v", did)
	}
	// Without animations there is no fade.
	l.show(l.add(1, 22, 0), at, 2, true, now)
	if did := worked(l, &now, 0, nil); !slices.Equal(did, []string{"make 6", "place 6 255"}) {
		t.Errorf("still: %v", did)
	}
}

// The user does something while Windows is at work: what goes is next, whatever else there is to do, and nothing stays behind.
func TestPreviewsGoFirst(t *testing.T) {
	at, to := box4{0, 0, 100, 60}, box4{50, 0, 150, 60}
	for name, c := range map[string]struct {
		when string
		do   func(l *previewList)
		want []string
	}{
		"closed while one is made":   {"make 1", func(l *previewList) { l.drop([]uint64{1, 2}) }, []string{"make 1", "free 1"}},
		"closed while one comes":     {"place 1 255", func(l *previewList) { l.drop([]uint64{1, 2}) }, []string{"make 1", "place 1 255", "free 1"}},
		"closed before the last":     {"make 2", func(l *previewList) { l.drop([]uint64{1, 2}) }, []string{"make 1", "place 1 255", "make 2", "free 1", "free 2"}},
		"moved while it comes":       {"place 1 255", func(l *previewList) { l.show(1, to, 0, true, 2) }, []string{"make 1", "place 1 255", "place 1 255", "make 2", "place 2 255"}},
		"shown again after it went":  {"make 2", func(l *previewList) { l.drop([]uint64{1}); l.show(1, to, 0, true, 2) }, []string{"make 1", "place 1 255", "make 2", "free 1", "place 2 255"}},
		"closed when nobody has any": {"", nil, []string{"make 1", "place 1 255", "make 2", "place 2 255"}},
	} {
		l, now := &previewList{}, time.Second
		for i := range 2 {
			l.show(l.add(1, uintptr(10+i), 0), at, 0, true, now)
		}
		did := worked(l, &now, time.Millisecond, func(what string) {
			if what == "place 1 255" && !l.seen([]uint64{1}) {
				t.Errorf("%s: it may be on the screen already, and nobody would wait for it to go", name)
			}
			if what == c.when && c.do != nil {
				c.do(l)
				c.do = nil
			}
		})
		if !slices.Equal(did, c.want) || l.busy() {
			t.Errorf("%s: %v, want %v", name, did, c.want)
		}
		for _, p := range l.all {
			if p.gone {
				t.Errorf("%s: %d is left", name, p.id)
			}
		}
	}
}

// A window without a picture is told of once and keeps nobody waiting.
func TestPreviewFails(t *testing.T) {
	for _, when := range []previewDo{previewMake, previewPlace} {
		l := &previewList{}
		id := l.add(1, 2, 0)
		l.show(id, box4{0, 0, 9, 9}, 0, true, 1)
		freed := false
		for range 5 {
			j, _ := l.next(1)
			freed = freed || j.do == previewFree
			if j.do != previewNothing {
				l.did(j, 7, j.do != when, 1)
			}
		}
		if !slices.Equal(l.failed, []uint64{id}) || len(l.all) != 0 || l.busy() || freed != (when == previewPlace) {
			t.Errorf("%d: failed %v, %d left, freed %v", when, l.failed, len(l.all), freed)
		}
	}
}
