// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/sharemouse"
)

const glideMS = time.Millisecond

// How late a position is doesn't depend on the two clocks: neither on what they show nor on one running faster.
func TestShareLateness(t *testing.T) {
	for _, offset := range []time.Duration{0, 72 * time.Hour, -72 * time.Hour} {
		var l shareLate
		for i := range 60 * 100 { // a minute, 100 positions a second; the other clock gains 200 ppm (12 ms in all)
			sent := time.Duration(i) * 10 * glideMS
			stamp := sent + sent/5000 + offset
			way := 4*glideMS + time.Duration(i%3)*glideMS
			if i%50 == 49 {
				way += 90 * glideMS
			}
			got := l.of(sent+way, stamp)
			if slow := i%50 == 49; slow != (got >= shareLateFrom) || slow && (got < 88*glideMS || got > 98*glideMS) {
				t.Fatalf("offset %v, position %d, %v on its way: %v late", offset, i, way, got)
			}
		}
	}
	// The other clock loses time instead: what was usual long ago is forgotten, so nothing looks late in the end.
	var l shareLate
	for i := range 10 * 60 * 100 {
		sent := time.Duration(i) * 10 * glideMS
		if got := l.of(sent+4*glideMS, sent-sent/5000); got >= shareLateFrom {
			t.Fatalf("position %d: %v late by drift alone", i, got)
		}
	}
	// A long rest (the PC may have slept meanwhile): it starts anew.
	if got := l.of(3*time.Hour, 0); got != 0 {
		t.Fatalf("after a rest: %v late", got)
	}
}

func TestShareGlideSteps(t *testing.T) {
	pos := func(x, y, b int) shareLine { return shareLine{T: "pos", X: x, Y: y, B: b} }
	var g shareGlide
	if g.take(pos(500, 500, 0), time.Second, 0) {
		t.Fatal("a glide from nowhere")
	}
	g.put(pos(100, 100, 0))
	if g.take(pos(900, 100, 0), shareLateFrom-1, 0) {
		t.Fatal("a position that is on time was held back")
	}
	if g.take(pos(108, 100, 0), 90*glideMS, 0) {
		t.Fatal("a glide over a few pixels")
	}
	if g.take(pos(900, 100, 1), 90*glideMS, 0) {
		t.Fatal("a press glides")
	}
	// Late: eight even steps, there after 32 ms.
	at := 5 * time.Second
	if !g.take(pos(900, 100, 0), 90*glideMS, at) || !g.on {
		t.Fatal("no glide")
	}
	var xs []int
	for g.on {
		at += shareGlideStep
		xs = append(xs, g.step(at).X)
	}
	if !slices.Equal(xs, []int{200, 300, 400, 500, 600, 700, 800, 900}) {
		t.Fatalf("steps %v", xs)
	}
	// A target that moves on meanwhile is met at the same moment, on the way without a turn back or a leap.
	began := at
	g.take(pos(1700, 100, 0), 90*glideMS, at)
	prev, target := 900, 1700
	for g.on {
		at += shareGlideStep
		m := g.step(at)
		if m.X <= prev || m.X-prev > 160 {
			t.Fatalf("from %d to %d in one step", prev, m.X)
		}
		if prev = m.X; g.on {
			target += 10
			g.take(pos(target, 100, 0), 0, at) // on time by now: still only the target
		}
	}
	if prev != target || at-began != shareGlideTime {
		t.Fatalf("ended at %d after %v, want %d", prev, at-began, target)
	}
	// Steps that come late still end on it, and ending it early puts it there.
	g.take(pos(0, 0, 0), 90*glideMS, at)
	g.step(at + 15*glideMS)
	if m := g.step(at + 200*glideMS); g.on || m.X != 0 || m.Y != 0 {
		t.Fatalf("late steps: %+v", m)
	}
	g.take(pos(300, 40, 0), 90*glideMS, at)
	if m := g.finish(); g.on || m.X != 300 || m.Y != 40 || g.x != 300 {
		t.Fatalf("finished at %+v", m)
	}
}

// glideIn is a session with the mouse in it, its first position (5, 5) injected, and what positions went in since.
func glideIn(t *testing.T) (*inClient, func() [][3]int, *feat) {
	useShareHost(t, &fakeShareHost{}, nil)
	fs := &fakeScreen{}
	f := newShareFeat(t, fs)
	c := dialIn(t, inServer(t, f, "lap1").URL)
	c.next(t)
	c.send(t, shareLine{T: "enter"})
	c.next(t)
	seen := func() (out [][3]int) { // desktop x, y and 1 for a press, 2 for a release, 3 for a key
		fs.mu.Lock()
		defer fs.mu.Unlock()
		for i, evs := range fs.inputs {
			x, y, w, h := 0, 0, 64, 48
			if fs.mons[i] == 1 {
				x, w, h = 64, 32, 32
			}
			p := [3]int{-1, -1, 0}
			for _, e := range evs {
				switch e.Kind {
				case "move":
					p[0], p[1] = x+int(math.Floor(e.X*float64(w))), y+int(math.Floor(e.Y*float64(h)))
				case "down":
					p[2] = 1
				case "up":
					p[2] = 2
				case "vk":
					p[2] = 3
				}
			}
			out = append(out, p)
		}
		return out
	}
	c.send(t, shareLine{T: "pos", X: 5, Y: 5, MS: 1000})
	waitUntil(t, func() bool { return len(seen()) == 1 })
	return c, seen, f
}

func glideSend(t *testing.T, c *inClient, ms ...shareLine) {
	t.Helper()
	var b []byte
	for _, m := range ms {
		b = append(b, encodeLine(m)...)
	}
	if _, err := c.pw.Write(b); err != nil {
		t.Fatal(err)
	}
}

func TestShareInGlides(t *testing.T) {
	c, seen, _ := glideIn(t)
	// What a pause of 90 ms leaves: a burst whose newest position is on time.
	var burst []shareLine
	for i := range 9 {
		burst = append(burst, shareLine{T: "pos", X: 5 + 10*(i+1), Y: 5, MS: 910 + 10*int64(i+1)})
	}
	began := time.Now()
	glideSend(t, c, burst...)
	waitUntil(t, func() bool { s := seen(); return s[len(s)-1][0] == 95 })
	if took := time.Since(began); took < shareGlideTime-shareGlideStep {
		t.Fatalf("jumped: there after %v", took)
	}
	s := seen()
	for i := 1; i < len(s); i++ {
		if s[i][0] < s[i-1][0] || s[i][1] != 5 {
			t.Fatalf("not straight there: %v", s)
		}
	}
	c.send(t, shareLine{T: "ping", N: 1})
	c.next(t)
	if after := seen(); len(after) != len(s) {
		t.Fatalf("went on after it was there: %v", after)
	}
}

// Without a stamp, or on time, a position goes in as it comes.
func TestShareInDoesNotGlide(t *testing.T) {
	for _, ms := range []int64{0, 1 << 40} {
		c, seen, _ := glideIn(t)
		c.send(t, shareLine{T: "pos", X: 60, Y: 40, MS: ms})
		waitUntil(t, func() bool { return len(seen()) == 2 })
		if s := seen(); s[1] != [3]int{60, 40, 0} {
			t.Fatalf("stamp %d: %v", ms, s)
		}
	}
}

// Whatever acts finds the pointer where the glide was going.
func TestShareInGlideEndsBeforeActing(t *testing.T) {
	c, seen, _ := glideIn(t)
	glideSend(t, c, shareLine{T: "pos", X: 60, Y: 40, MS: 910}, shareLine{T: "pos", X: 61, Y: 41, B: 1, MS: 915})
	pressed := func() int { return slices.IndexFunc(seen(), func(p [3]int) bool { return p[2] == 1 }) }
	waitUntil(t, func() bool { return pressed() > 0 })
	if s, i := seen(), pressed(); s[i-1] != [3]int{60, 40, 0} || s[i] != [3]int{61, 41, 1} {
		t.Fatalf("the press: %v", s)
	}
	c, seen, _ = glideIn(t)
	glideSend(t, c, shareLine{T: "pos", X: 60, Y: 40, MS: 910}, shareLine{T: "key", VK: 0x41, SC: 0x1E})
	keyed := func() int { return slices.IndexFunc(seen(), func(p [3]int) bool { return p[2] == 3 }) }
	waitUntil(t, func() bool { return keyed() > 0 })
	if s, i := seen(), keyed(); s[i-1] != [3]int{60, 40, 0} {
		t.Fatalf("the key: %v", s)
	}
}

func TestShareInLeaveDuringGlide(t *testing.T) {
	c, seen, f := glideIn(t)
	glideSend(t, c, shareLine{T: "pos", X: 60, Y: 40, MS: 910}, shareLine{T: "leave"})
	waitUntil(t, func() bool { return inNow(f.srv) == nil })
	s := seen()
	if s[len(s)-1] != [3]int{60, 40, 0} {
		t.Fatalf("left with the pointer at %v", s)
	}
	time.Sleep(2 * shareGlideTime)
	if after := seen(); len(after) != len(s) {
		t.Fatalf("moved after it left: %v", after[len(s):])
	}
}

// Every position says when it was made, on a clock that starts with the link.
func TestPCLinkStampsPositions(t *testing.T) {
	l := &pcLink{out: make(chan shareLine, 4), made: shareClock()}
	l.Move(sharemouse.FPoint{X: 1}, 0)
	time.Sleep(20 * time.Millisecond)
	l.Move(sharemouse.FPoint{X: 2}, 0)
	a, b := <-l.out, <-l.out
	if a.MS < 1 || b.MS-a.MS < 19 || b.MS > 60_000 {
		t.Fatalf("stamps %d and %d", a.MS, b.MS)
	}
}

func TestShareRTT(t *testing.T) {
	var r shareRTT
	r.ping(1, 0) // idle: not of a visit
	r.start()
	r.pong(1, time.Hour)
	for i := range 40 {
		at, took := time.Duration(i)*sharePing, 4*glideMS
		if i%6 == 5 {
			took = 60 * glideMS
		}
		if i == 11 {
			took = 91 * glideMS
		}
		r.ping(10+i, at)
		r.pong(10+i, at+took)
	}
	r.ping(90, 0) // never answered
	if got := r.end(); got != "4 ms typical, 91 ms at worst, 6 of 40 answers took over 50 ms" {
		t.Fatalf("said %q", got)
	}
	if got := r.end(); got != "" {
		t.Fatalf("said twice: %q", got)
	}
	r.start()
	for i := range shareRTTFew - 1 {
		r.ping(i, 0)
		r.pong(i, glideMS)
	}
	if got := r.end(); got != "" {
		t.Fatalf("too few answers: %q", got)
	}
}

// slowHealthHost doesn't answer its first Health until gate is closed, and then that the PC is locked; every later
// answer is a good one.
type slowHealthHost struct {
	*fakeShareHost
	gate  chan struct{}
	calls atomic.Int32
}

func (h *slowHealthHost) Health() sharemouse.Health {
	if h.calls.Add(1) == 1 {
		<-h.gate
		return sharemouse.Health{Locked: true}
	}
	return sharemouse.Health{}
}

type countSink struct {
	moves atomic.Int32
	dead  atomic.Bool
}

func (s *countSink) Enter(sharemouse.FPoint) bool         { return true }
func (s *countSink) Move(sharemouse.FPoint, uint8)        { s.moves.Add(1) }
func (s *countSink) Wheel(dx, dy float64)                 {}
func (s *countSink) Key(sharemouse.Key, bool)             {}
func (s *countSink) Leave([]sharemouse.Key, uint8)        {}
func (s *countSink) Alive(time.Time) (ok bool, by string) { return !s.dead.Load(), sharemouse.ByLink }

// A system that doesn't say how it is holds nothing up: events go on, a dead device still gives the mouse back, and
// the answer that comes in a later visit isn't taken for that one's.
func TestShareHealthHangs(t *testing.T) {
	h := &slowHealthHost{fakeShareHost: &fakeShareHost{}, gate: make(chan struct{})}
	letGo := sync.OnceFunc(func() { close(h.gate) })
	defer letGo()
	useShareHost(t, h.fakeShareHost, nil)
	newShareHost = func(*Server) shareHost { return h }
	f := newShareFeat(t, &fakeScreen{})
	st, sink := f.srv.smState(), &countSink{}
	links := sharemouse.Links(f.srv.shareScreens(), []sharemouse.Place{{ID: "d", Edge: sharemouse.Top, At: 200}},
		map[string]sharemouse.Size{"d": {W: 960, H: 480}})
	st.m.SetTargets([]sharemouse.Target{{Link: links[0], Sink: sink, State: "ready"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { f.srv.shareWatcher(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	point := func(x, y int) { h.mu.Lock(); h.pos = sharemouse.Point{X: x, Y: y}; h.mu.Unlock() }
	at := func(want sharemouse.Phase) func() bool {
		return func() bool { ph, _ := st.m.Where(); return ph == want }
	}
	point(500, 0)
	waitUntil(t, at(sharemouse.Away))
	waitUntil(t, func() bool { return h.calls.Load() == 1 })
	for range 5 {
		was := sink.moves.Load()
		st.f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: 3, DY: -3}, false, time.Now())
		waitUntil(t, func() bool { return sink.moves.Load() > was })
	}
	sink.dead.Store(true)
	waitUntil(t, at(sharemouse.Home))
	sink.dead.Store(false)
	point(500, 700) // away from the side once, then against it again
	time.Sleep(sharemouse.Cooldown + 3*sharePollFar)
	point(500, 0)
	waitUntil(t, at(sharemouse.Away))
	if h.calls.Load() != 1 {
		t.Fatalf("asked %d times at once", h.calls.Load())
	}
	letGo()
	waitUntil(t, func() bool { return h.calls.Load() >= 3 }) // the second answer has been taken
	if !at(sharemouse.Away)() {
		t.Fatal("the last visit's answer ended this one")
	}
}
