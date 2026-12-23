// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"errors"
	"slices"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *fakeClock               { return &fakeClock{time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)} }
func ms(n int) time.Duration             { return time.Duration(n) * time.Millisecond }
func (s *fakeSource) Capture(p Point) error {
	s.captured++
	s.park = p
	if s.during != nil {
		s.during()
	}
	return s.err
}
func (s *fakeSource) Release(at Point) {
	s.released++
	s.at = at
	if s.during != nil {
		s.during()
	}
}
func (s *fakeSink) Enter(pos FPoint) bool     { s.entered++; s.pos = pos; return !s.refuse }
func (s *fakeSink) Wheel(dx, dy float64)      { s.wheel = append(s.wheel, [2]float64{dx, dy}) }
func (s *fakeSink) Key(k Key, up bool)        { s.keys = append(s.keys, keyEv{k, up}) }
func (s *fakeSink) Move(p FPoint, b uint8)    { s.pos, s.buttons, s.moves = p, b, s.moves+1 }
func (s *fakeSink) Leave(held []Key, b uint8) { s.left++; s.heldAtLeave, s.buttonsAtLeave = held, b }
func (s *fakeSink) Alive(time.Time) (bool, string) {
	if s.dead != "" {
		return false, s.dead
	}
	return true, ""
}

type fakeSource struct {
	captured, released int
	park, at           Point
	err                error
	during             func() // called inside Capture and Release (as the server's source may)
}

type keyEv struct {
	k  Key
	up bool
}

type fakeSink struct {
	refuse         bool
	entered, left  int
	moves          int
	pos            FPoint
	buttons        uint8
	wheel          [][2]float64
	keys           []keyEv
	heldAtLeave    []Key
	buttonsAtLeave uint8
	dead           string
}

// rig: a phone (432×960 tile) on the primary's left side, at 240 (stretch y 240..1200).
type rig struct {
	clock *fakeClock
	src   *fakeSource
	sink  *fakeSink
	m     *Machine
	knock int
	t     Target
}

func newRig(state string) *rig {
	r := &rig{clock: newClock(), src: &fakeSource{}, sink: &fakeSink{}}
	r.m = New(r.clock, r.src, func() (Point, error) { return Park(twoScreens) }, nil)
	l := Links(twoScreens, []Place{{"phone", 0, Left, 240, ""}}, map[string]Size{"phone": {432, 960}})[0]
	r.t = Target{Link: l, Sink: r.sink, State: state, Knock: func() { r.knock++ }}
	r.m.SetTargets([]Target{r.t})
	return r
}

// push holds the pointer at (0, y) for d, pushing left with raw input every 10 ms.
func (r *rig) push(y int, d time.Duration) {
	for el := time.Duration(0); el <= d; el += ms(10) {
		r.m.Poll(Sample{Pos: Point{0, y}, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
}

func (r *rig) away(t *testing.T) {
	t.Helper()
	r.push(600, ms(200))
	if ph, id := r.m.Where(); ph != Away || id != "phone" {
		t.Fatalf("not away: %v %q", ph, id)
	}
}

func TestPushCrossesAtOnce(t *testing.T) {
	r := newRig("ready")
	// One sample of 3 counts outward is under PushMin: still pushing.
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
	if ph, _ := r.m.Where(); ph != Pushing {
		t.Fatalf("after 3 counts: %v", ph)
	}
	// The next one makes 6: it crosses with no wait.
	r.clock.add(ms(10))
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatalf("after 6 counts: %v", ph)
	}
	if r.src.captured != 1 || r.sink.entered != 1 || r.src.park != (Point{2303, 1183}) {
		t.Errorf("capture %d enter %d park %v", r.src.captured, r.sink.entered, r.src.park)
	}
	if r.sink.pos.X != 431 || r.sink.pos.Y < 359 || r.sink.pos.Y > 361 { // y 600 is 3/8 down the stretch
		t.Errorf("entered at %v", r.sink.pos)
	}
	// A hand that arrives fast brings its push with it: the first sample at the side crosses.
	r = newRig("ready")
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -40})
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatalf("a fast arrival: %v", ph)
	}
}

func TestPushNeedsRealPushing(t *testing.T) {
	r := newRig("ready")
	// Resting at the edge without pushing (raw input sees no outward movement) never crosses.
	for range 50 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph == Away {
		t.Fatal("crossed without pushing")
	}
	// Moving along the side, or away from it, is not a push either.
	for range 50 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: 4, RawDY: 9})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph == Away {
		t.Fatal("crossed while moving along the side")
	}
	// A push that pauses for more than 100 ms starts again: 3 counts, a pause, 3 counts don't add up.
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
	for range 12 {
		r.clock.add(ms(10))
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true})
	}
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
	if ph, _ := r.m.Where(); ph == Away {
		t.Fatal("the pause didn't restart the push")
	}
	r.clock.add(ms(10))
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("pushing again didn't cross")
	}
}

func TestPushWithoutRawInput(t *testing.T) {
	r := newRig("ready")
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Pushing {
		t.Fatalf("without raw input, 50 ms at the edge: %v", ph)
	}
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("without raw input, PushTime at the edge crosses")
	}
}

func TestNoCrossing(t *testing.T) {
	cases := []struct {
		name string
		prep func(r *rig)
		s    Sample
	}{
		{"button held", nil, Sample{Pos: Point{0, 600}, Buttons: true, Raw: true, RawDX: -5}},
		{"near the corner", nil, Sample{Pos: Point{0, 1430}, Raw: true, RawDX: -5}},
		{"outside the stretch", nil, Sample{Pos: Point{0, 100}, Raw: true, RawDX: -5}},
		{"not at the edge", nil, Sample{Pos: Point{1, 600}, Raw: true, RawDX: -5}},
		{"blocked", func(r *rig) { r.m.SetBlocked("locked") }, Sample{Pos: Point{0, 600}, Raw: true, RawDX: -5}},
		{"no targets", func(r *rig) { r.m.SetTargets(nil) }, Sample{Pos: Point{0, 600}, Raw: true, RawDX: -5}},
	}
	for _, c := range cases {
		r := newRig("ready")
		if c.prep != nil {
			c.prep(r)
		}
		for range 40 {
			r.m.Poll(c.s)
			r.clock.add(ms(10))
		}
		if ph, _ := r.m.Where(); ph == Away || r.src.captured != 0 {
			t.Errorf("%s: crossed", c.name)
		}
	}
}

func TestAskKnocksAndStaysHome(t *testing.T) {
	r := newRig("ask")
	r.push(600, ms(200))
	if ph, _ := r.m.Where(); ph == Away || r.knock != 1 || r.sink.entered != 0 {
		t.Fatalf("phase %v knock %d", ph, r.knock)
	}
	// Still at the edge: it must leave the edge first, and a knock repeats only after KnockAgain.
	r.push(600, ms(500))
	if r.knock != 1 {
		t.Fatalf("knocked again at once: %d", r.knock)
	}
	r.m.Poll(Sample{Pos: Point{50, 600}})
	r.clock.add(KnockAgain)
	r.push(600, ms(200))
	if r.knock != 2 {
		t.Fatalf("knocks %d", r.knock)
	}
}

func TestRefusedEntryAndCaptureFailure(t *testing.T) {
	r := newRig("ready")
	r.sink.refuse = true
	r.push(600, ms(200))
	if ph, _ := r.m.Where(); ph == Away || r.src.captured != 0 {
		t.Fatal("crossed to a device that said no")
	}
	r = newRig("ready")
	r.src.err = errors.New("no hook")
	r.push(600, ms(200))
	if ph, _ := r.m.Where(); ph == Away || r.sink.left != 1 {
		t.Fatalf("capture failed: phase %v left %d", ph, r.sink.left)
	}
}

func TestAwayMovesAndComesBackThroughTheFacingSide(t *testing.T) {
	r := newRig("ready")
	r.away(t)
	r.m.Input([]Event{{Kind: EvMove, DX: -100, DY: 0}}, false)
	if r.sink.pos.X != 331 {
		t.Fatalf("moved to %v", r.sink.pos)
	}
	// The far sides hold.
	r.m.Input([]Event{{Kind: EvMove, DX: -5000, DY: -5000}}, false)
	if r.sink.pos != (FPoint{0, 0}) {
		t.Fatalf("held at %v", r.sink.pos)
	}
	// Dragging out through the facing side holds too.
	r.m.Input([]Event{{Kind: EvMove, DX: 0, DY: 480}, {Kind: EvButton, B: 1}, {Kind: EvMove, DX: 900}}, false)
	if ph, _ := r.m.Where(); ph != Away || r.sink.pos.X != 431 || r.sink.buttons != 1 {
		t.Fatalf("drag: %v %v %d", ph, r.sink.pos, r.sink.buttons)
	}
	r.m.Input([]Event{{Kind: EvButton, B: 1, Up: true}, {Kind: EvMove, DX: 3}}, false)
	if ph, _ := r.m.Where(); ph != Home {
		t.Fatalf("pushed out: %v", ph)
	}
	if r.src.released != 1 || r.sink.left != 1 {
		t.Fatalf("released %d left %d", r.src.released, r.sink.left)
	}
	// y 480 of 960 → the middle of the stretch (720), 1 + 3 px inside the left edge.
	if r.src.at != (Point{4, 720}) {
		t.Errorf("back at %v", r.src.at)
	}
	// Cooldown: no crossing for 300 ms.
	r.push(720, ms(250))
	if ph, _ := r.m.Where(); ph == Away {
		t.Fatal("crossed in the cooldown")
	}
}

func TestWheelButtonsKeys(t *testing.T) {
	r := newRig("ready")
	r.away(t)
	a, b := Key{VK: 'A', Scan: 0x1E}, Key{VK: VKLControl, Scan: 0x1D}
	r.m.Input([]Event{
		{Kind: EvWheel, WY: 1}, {Kind: EvButton, B: 2}, {Kind: EvButton, B: 8},
		{Kind: EvKey, K: b}, {Kind: EvKey, K: a}, {Kind: EvKey, K: a}, // a repeat
		{Kind: EvKey, K: a, Up: true},
		{Kind: EvKey, K: Key{VK: 'Q'}, Up: true}, // never went down here: not sent
	}, false)
	if len(r.sink.wheel) != 1 || r.sink.buttons != 2 {
		t.Fatalf("wheel %v buttons %d", r.sink.wheel, r.sink.buttons)
	}
	want := []keyEv{{b, false}, {a, false}, {a, false}, {a, true}}
	if !slices.Equal(r.sink.keys, want) {
		t.Fatalf("keys %v", r.sink.keys)
	}
	r.m.Return(ByOff)
	if !slices.Equal(r.sink.heldAtLeave, []Key{b}) || r.sink.buttonsAtLeave != 2 {
		t.Fatalf("released %v buttons %d", r.sink.heldAtLeave, r.sink.buttonsAtLeave)
	}
}

func TestEveryReturnReason(t *testing.T) {
	cases := []struct {
		name string
		do   func(r *rig)
	}{
		{"chord", func(r *rig) { r.m.Input([]Event{{Kind: EvChord}}, false) }},
		{"overflow", func(r *rig) { r.m.Input(nil, true) }},
		{"timeout", func(r *rig) { r.sink.dead = ByTimeout; r.m.Tick(Health{}) }},
		{"link", func(r *rig) { r.sink.dead = ByLink; r.m.Tick(Health{}) }},
		{"locked", func(r *rig) { r.m.Tick(Health{Locked: true}) }},
		{"admin", func(r *rig) { r.m.Tick(Health{Admin: true}) }},
		{"sleep", func(r *rig) { r.m.Tick(Health{}); r.clock.add(10 * time.Second); r.m.Tick(Health{}) }},
		{"hooks", func(r *rig) {
			r.clock.add(ms(800))
			r.m.Tick(Health{HookSeen: r.clock.t.Add(-ms(700)), LastInput: r.clock.t.Add(-ms(10))})
		}},
		{"unplaced", func(r *rig) { r.m.SetTargets(nil) }},
		{"off", func(r *rig) { r.m.Return(ByOff) }},
		{"paused", func(r *rig) { r.m.Return(ByPaused) }},
		{"quit", func(r *rig) { r.m.Return(ByQuit) }},
		{"device", func(r *rig) { r.m.Return(ByDevice) }},
	}
	for _, c := range cases {
		r := newRig("ready")
		r.away(t)
		r.m.Input([]Event{{Kind: EvKey, K: Key{VK: VKLControl}}, {Kind: EvButton, B: 1}}, false)
		c.do(r)
		if ph, _ := r.m.Where(); ph != Home {
			t.Errorf("%s: still %v", c.name, ph)
			continue
		}
		if r.src.released != 1 || r.sink.left != 1 || len(r.sink.heldAtLeave) != 1 || r.sink.buttonsAtLeave != 1 {
			t.Errorf("%s: released %d left %d held %v buttons %d", c.name, r.src.released, r.sink.left, r.sink.heldAtLeave, r.sink.buttonsAtLeave)
		}
	}
}

func TestWatchKeepsAHealthyDevice(t *testing.T) {
	r := newRig("ready")
	r.away(t)
	for range 30 {
		r.clock.add(ms(100))
		r.m.Tick(Health{HookSeen: r.clock.t.Add(-ms(50)), LastInput: r.clock.t.Add(-ms(40))})
	}
	// No input at all for a while: the hooks aren't blamed.
	quiet := r.clock.t
	for range 100 {
		r.clock.add(ms(100))
		r.m.Tick(Health{HookSeen: quiet, LastInput: quiet})
	}
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatalf("came back from a healthy device: %v", ph)
	}
}

func TestTargetsChangeKeepsTheMouseAway(t *testing.T) {
	r := newRig("ready")
	r.away(t)
	r.m.SetTargets([]Target{r.t}) // a refresh with the same device
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("a refresh brought it back")
	}
}

// Where never waits for the machine (the server asks it from inside Capture and the links), and OnChange hears
// every change of where the mouse is, outside the lock.
func TestWhereFromInsideAndOnChange(t *testing.T) {
	r := newRig("ready")
	var seen []string
	r.src.during = func() { ph, id := r.m.Where(); seen = append(seen, ph.String()+":"+id) }
	var changes []string
	r.m.OnChange(func() {
		r.m.SetBlocked("") // takes the lock: would hang if called under it
		ph, id := r.m.Where()
		changes = append(changes, ph.String()+":"+id)
	})
	r.away(t)
	r.m.Return(ByChord)
	// What was last let go of: pushing while it captures, away while it releases.
	if !slices.Equal(seen, []string{"pushing:", "away:phone"}) {
		t.Fatalf("seen inside %v", seen)
	}
	if !slices.Equal(changes, []string{"pushing:", "away:phone", "home:"}) {
		t.Fatalf("changes %v", changes)
	}
}

// Just after arriving, a pixel or two backwards doesn't send the mouse home: the facing side holds until the pointer
// went ArriveIn pixels in or ArriveGuard passed.
func TestArrivalGuard(t *testing.T) {
	r := newRig("ready")
	r.away(t)
	enter := r.sink.pos
	r.m.Input([]Event{{Kind: EvMove, DX: 3}}, false) // the device is on the left: +x is back towards this PC
	if ph, _ := r.m.Where(); ph != Away || r.sink.pos != enter {
		t.Fatalf("bounced straight back: %v at %v", ph, r.sink.pos)
	}
	r.m.Input([]Event{{Kind: EvMove, DX: -ArriveIn}, {Kind: EvMove, DX: ArriveIn + 2}}, false)
	if ph, _ := r.m.Where(); ph != Home {
		t.Fatalf("didn't come back after going in: %v", ph)
	}
	r = newRig("ready")
	r.away(t)
	r.clock.add(ArriveGuard)
	r.m.Input([]Event{{Kind: EvMove, DX: 1}}, false)
	if ph, _ := r.m.Where(); ph != Home {
		t.Fatalf("didn't come back after the guard time: %v", ph)
	}
}

// A sink that takes smooth scrolling gets it as it comes; whole notches and other sinks get Wheel.
func TestFineWheel(t *testing.T) {
	r := newRig("ready")
	fs := &fineSink{fakeSink: r.sink}
	r.t.Sink = fs
	r.m.SetTargets([]Target{r.t})
	r.away(t)
	r.m.Input([]Event{{Kind: EvWheel, WY: 0.3, Fine: true}, {Kind: EvWheel, WY: 1}}, false)
	if len(fs.fine) != 1 || fs.fine[0][1] != 0.3 || len(r.sink.wheel) != 1 || r.sink.wheel[0][1] != 1 {
		t.Fatalf("fine %v wheel %v", fs.fine, r.sink.wheel)
	}
}

type fineSink struct {
	*fakeSink
	fine [][2]float64
}

func (f *fineSink) WheelFine(dx, dy float64) { f.fine = append(f.fine, [2]float64{dx, dy}) }

// A pointer another PC's mouse left at the edge isn't a push: it must leave the edge first.
func TestRearmAfterAnotherMouseLeft(t *testing.T) {
	r := newRig("ready")
	r.m.Rearm()
	r.clock.add(Cooldown + ms(10))
	r.push(600, ms(400))
	if ph, _ := r.m.Where(); ph != Home {
		t.Fatalf("crossed from where it was left: %v", ph)
	}
	r.m.Poll(Sample{Pos: Point{500, 600}}) // moved off the edge
	r.push(600, ms(200))
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatalf("didn't cross after leaving the edge and coming back: %v", ph)
	}
}

// dragSink is a device that takes dragged files along.
type dragSink struct {
	fakeSink
	drags int
}

func (s *dragSink) EnterDrag(pos FPoint) bool { s.drags++; s.pos = pos; return !s.refuse }

// A held button keeps the mouse here, except the one that drags files to a device that takes them: the mouse then
// crosses with the button held, and it comes up over there.
func TestDragCrossesWithTheButtonHeld(t *testing.T) {
	r := newRig("ready")
	for range 30 { // a held button, files or not: a plain device isn't crossed to
		r.m.Poll(Sample{Pos: Point{0, 600}, Buttons: true, Drag: true, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Home || r.sink.entered != 0 {
		t.Fatalf("crossed to a device that takes no files: %v, entered %d", ph, r.sink.entered)
	}

	ds := &dragSink{}
	tg := r.t
	tg.Sink = ds
	r.m.SetTargets([]Target{tg})
	for range 30 { // a held button that drags nothing
		r.m.Poll(Sample{Pos: Point{0, 600}, Buttons: true, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Home || ds.drags != 0 || ds.entered != 0 {
		t.Fatalf("crossed with a button held and no files: %v", ph)
	}
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Buttons: true, Drag: true, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Away || ds.drags != 1 || ds.entered != 0 {
		t.Fatalf("the drag didn't cross: %v, drags %d, entered %d", ph, ds.drags, ds.entered)
	}
	if ds.buttons != 1 {
		t.Fatalf("over there the button is %d, want held", ds.buttons)
	}
	// Dragging: the side it came through holds, the button comes up there.
	r.clock.add(time.Second)
	r.m.Input([]Event{{Kind: EvMove, DX: 400}}, false)
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("went back while dragging")
	}
	r.m.Input([]Event{{Kind: EvButton, B: 1, Up: true}}, false)
	if ds.buttons != 0 {
		t.Fatalf("after letting go the button is %d", ds.buttons)
	}
	// Without files the same Sink is entered the plain way.
	r.m.Return(ByOff)
	r.clock.add(time.Second)
	r.m.Poll(Sample{Pos: Point{300, 600}})
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Away || ds.entered != 1 || ds.drags != 1 || ds.buttons != 0 {
		t.Fatalf("plain crossing: %v, entered %d, drags %d, buttons %d", ph, ds.entered, ds.drags, ds.buttons)
	}
}

// backSink is a device whose dragged files can come back with the mouse.
type backSink struct {
	dragSink
	backs int
}

func (s *backSink) LeaveDrag(held []Key) { s.backs++; s.heldAtLeave = held }

// A button held over there keeps the mouse there, until the device says it drags files: pushing back then brings
// the mouse home with the button held, and the device is told to send the files (LeaveDrag, not Leave).
func TestDragComesBackWithTheButtonHeld(t *testing.T) {
	r := newRig("ready")
	bs := &backSink{}
	tg := r.t
	tg.Sink = bs
	r.m.SetTargets([]Target{tg})
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatalf("didn't cross: %v", ph)
	}
	r.clock.add(time.Second)
	r.m.Input([]Event{{Kind: EvButton, B: 1}}, false)
	r.m.Input([]Event{{Kind: EvMove, DX: 400}}, false)
	if ph, _ := r.m.Where(); ph != Away || bs.backs != 0 || bs.left != 0 {
		t.Fatalf("a held button that drags nothing came back: %v", ph)
	}
	r.m.AwayDrag("someone else", true) // another device's word changes nothing
	r.m.Input([]Event{{Kind: EvMove, DX: 400}}, false)
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("came back on another device's drag")
	}
	// Let go away from the side and press again: the drag the device spoke of is over.
	r.m.AwayDrag(tg.Link.ID, true)
	r.m.Input([]Event{{Kind: EvMove, DX: -100}, {Kind: EvButton, B: 1, Up: true}, {Kind: EvButton, B: 1}, {Kind: EvMove, DX: 400}}, false)
	if ph, _ := r.m.Where(); ph != Away {
		t.Fatal("came back on a drag that was let go")
	}
	r.m.AwayDrag(tg.Link.ID, true)
	r.m.Input([]Event{{Kind: EvMove, DX: 400}}, false)
	if ph, _ := r.m.Where(); ph != Home || bs.backs != 1 || bs.left != 0 {
		t.Fatalf("the drag didn't come back: %v, backs %d, left %d", ph, bs.backs, bs.left)
	}
}

func TestDragComesBackWhenLetGoAtTheSide(t *testing.T) {
	r := newRig("ready")
	bs := &backSink{}
	tg := r.t
	tg.Sink = bs
	r.m.SetTargets([]Target{tg})
	for range 5 {
		r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -3})
		r.clock.add(ms(10))
	}
	r.clock.add(time.Second)
	// Pressed, dragged to the side that leads back, the device said files go along, then the finger lifts.
	r.m.Input([]Event{{Kind: EvButton, B: 1}, {Kind: EvMove, DX: -50}, {Kind: EvMove, DX: 400}}, false)
	r.m.AwayDrag(tg.Link.ID, true)
	r.m.Input([]Event{{Kind: EvButton, B: 1, Up: true}}, false)
	if ph, _ := r.m.Where(); ph != Home || bs.backs != 1 || bs.left != 0 {
		t.Fatalf("letting go at the side didn't bring the files: %v, backs %d, left %d", ph, bs.backs, bs.left)
	}
}
