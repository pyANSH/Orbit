// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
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

// Four previews, and Windows takes its time for each call. The first time nobody knows that. After that they come without a fade if it
// would take longer than it is meant to, and only then.
func TestPreviewFadeFits(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		each, most time.Duration
		calls      int
	}{{ms, 45 * ms, 12}, {5 * ms, 50 * ms, 10}, {12 * ms, 48 * ms, 4}, {30 * ms, 120 * ms, 4}} {
		l, now := &previewList{}, time.Second
		for round := range 3 {
			var ids []uint64
			for i := range 4 {
				ids = append(ids, l.add(1, uintptr(10+i), 0))
			}
			worked(l, &now, 0, nil) // made ahead
			from := now
			for _, id := range ids {
				l.show(id, box4{0, 0, 100, 60}, 0, false, now)
			}
			did := worked(l, &now, c.each, nil)
			if round > 0 && (len(did) != c.calls || now-from > c.most) || l.busy() {
				t.Errorf("%v a call, round %d: whole after %v: %v", c.each, round, now-from, did)
			}
			if r := l.since(from); r.Count != 4 || r.Asked != 0 || r.Made > 0 || r.First != c.each || r.Last > now-from || r.Last <= now-from-4*c.each || r.Calls != len(did) || r.Call != c.each {
				t.Errorf("%v a call, round %d: %v, in the record %+v", c.each, round, did, r)
			}
			if r := l.since(now + 1); r != (core.Previews{}) {
				t.Errorf("what came before is in the record: %+v", r)
			}
			l.drop(ids)
			worked(l, &now, 0, nil)
		}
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

// A panel that grows out of a handle below it: its upper side has the longest way, and no side a longer one than that.
func TestReach(t *testing.T) {
	for _, c := range []struct{ x, y, w, h, want float64 }{
		{440, 669, 880, 590, 669}, {440, 295, 880, 590, 440}, {0, 0, 880, 590, 880}, {440, -85, 880, 590, 675}, {0, 0, 0, 0, 1},
	} {
		if d := reach(c.x, c.y, c.w, c.h); d != c.want {
			t.Errorf("%+v: %v", c, d)
		}
	}
}

// Previews come while their panel still has nearPx to go, and Windows may draw that a little late. So they are far enough from the
// panel's sides to be inside of it all the same.
func TestPreviewsInside(t *testing.T) {
	const room = 2 * nearPx
	found := map[core.Style]int{}
	for style, ui := range map[core.Style]core.UI{
		core.Hub:   {Open: []string{core.PanelHub}},
		core.Float: {Called: true, Open: []string{core.PanelFly}, FlyApp: "code"},
		core.Bar:   {Called: true, Open: []string{core.PanelFly}, FlyApp: "code"},
		core.Rail:  {Called: true, Open: []string{core.PanelFly}, FlyApp: "code"},
	} {
		for _, sc := range []core.Screen{{W: 1024, H: 728, Scale: 1}, {W: 1920, H: 1080, Scale: 1}, {W: 2560, H: 1440, Scale: 1.5}} {
			for _, s := range scene.Build(core.Settings{Style: style}, sc, demo.State(time.Now()), ui).Surfaces {
				for _, p := range placesOf(s, nil) {
					if p.Node.Kind != core.Thumb || overlap(p.r, p.seen) != p.r { // one that is cut has no preview
						continue
					}
					found[style]++
					if p.r.X-s.R.X < room || p.r.Y-s.R.Y < room || s.R.X+s.R.W-p.r.X-p.r.W < room || s.R.Y+s.R.H-p.r.Y-p.r.H < room {
						t.Errorf("%s on %vx%v: %s at %v is too near to the sides of %s at %v", style, sc.W, sc.H, p.Key, p.r, s.ID, s.R)
					}
				}
			}
		}
	}
	if len(found) != 4 {
		t.Errorf("previews were only in %v", found)
	}
}
