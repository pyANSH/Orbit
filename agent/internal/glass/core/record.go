// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// The shell's record of its own speed in the running product. It is always on: it has no timer and no thread of its own, writes
// into rings of a fixed size, and has no content in it. No window title, app name, text or file name ever gets here.

// Phase is what the shell's UI thread is busy with.
type Phase uint8

const (
	PhaseOther    Phase = iota
	PhaseScene          // laying the frame out
	PhaseDiff           // comparing it with the last one and telling the compositor
	PhaseMaterial       // making glass, shadows and rims
	PhaseInk            // drawing text, icons and pictures
	PhaseWindows        // showing, hiding and stacking windows
	PhaseShape          // cutting the windows that take the pointer
	PhaseThumbs         // the previews of other windows
	PhaseKeyboard       // taking the keyboard and giving it back
	PhaseLock           // waiting for the shell's own lock
	PhaseRebuild        // making everything again
	PhaseFront          // looking at the window in front
	PhaseIdle           // Windows' own menu is open: not work
	phases
)

var phaseNames = [phases]string{"other", "scene", "diff", "material", "ink", "windows", "shape", "thumbs", "keyboard", "lock", "rebuild", "front", "idle"}

func (p Phase) String() string {
	if p < phases {
		return phaseNames[p]
	}
	return "other"
}

// Spent is the time for each phase.
type Spent [phases]time.Duration

// Total is the work in it.
func (s *Spent) Total() (d time.Duration) {
	for p, v := range s {
		if Phase(p) != PhaseIdle {
			d += v
		}
	}
	return d
}

// Worst is the phase that took longest.
func (s *Spent) Worst() Phase {
	best := PhaseOther
	for p, v := range s {
		if Phase(p) != PhaseIdle && v > s[best] {
			best = Phase(p)
		}
	}
	return best
}

func (s *Spent) add(o *Spent) {
	for p, v := range o {
		s[p] += v
	}
}

func (s *Spent) millis() map[string]float64 {
	out := map[string]float64{}
	for p, v := range s {
		if v >= 100*time.Microsecond {
			out[Phase(p).String()] = tenths(v)
		}
	}
	return out
}

// Work books one thread's time on phases. It belongs to that thread.
type Work struct {
	Now   func() time.Duration
	depth int
	cur   Phase
	since time.Duration
	spent Spent
}

// Begin starts a turn of the thread. A turn inside a turn (Windows calls back) belongs to the outer one. Its answer goes to End.
func (w *Work) Begin() Phase {
	if w.depth++; w.depth == 1 {
		w.spent, w.cur, w.since = Spent{}, PhaseOther, w.Now()
		return PhaseOther
	}
	return w.Enter(PhaseOther)
}

// On says that a turn is under way, Outer that it is not inside another one.
func (w *Work) On() bool    { return w.depth > 0 }
func (w *Work) Outer() bool { return w.depth == 1 }

// Enter goes over to a phase and gives the one it was, to be entered again after it.
func (w *Work) Enter(p Phase) (was Phase) {
	was = w.cur
	if w.depth == 0 || p == was {
		return was
	}
	now := w.Now()
	w.spent[was] += now - w.since
	w.cur, w.since = p, now
	return was
}

// End ends a turn. last: it was the outer one, and Spent has all of it.
func (w *Work) End(was Phase) (last bool) {
	if w.depth == 0 {
		return false
	}
	w.Enter(was)
	if w.depth--; w.depth > 0 {
		return false
	}
	w.spent[w.cur] += w.Now() - w.since
	return true
}

// Spent is the time of the last turn, or of this one so far.
func (w *Work) Spent() Spent {
	out := w.spent
	if w.depth > 0 {
		out[w.cur] += w.Now() - w.since
	}
	return out
}

// Interaction is one thing the user did with the shell and how soon it showed. Times are from the input.
type Interaction struct {
	At     time.Time
	Kind   string        // in, grow, open, close, out, style, act
	What   string        // the panel, or the kind of the action; never what is in it
	By     string        // pointer, click, key, agent
	Wait   time.Duration // the moment the pointer has to stay at an edge or the bead, part of the times below
	Queue  time.Duration // until the UI thread took the input, as far as Windows says (steps of 16 ms)
	First  time.Duration // until the first frame that shows it; 0: not seen
	Rest   time.Duration // until nothing moves any more
	Whole  time.Duration // until all is drawn too, the letters, icons and previews
	Cut    time.Duration // it never stood: something else came, or it was given up, after so long. Rest and Whole are 0 then
	Act    time.Duration // of an action: how long Windows or Orbithread took for it
	Stall  time.Duration // the UI thread's longest turn meanwhile
	Spent  Spent
	Frames int           // that the display's compositor drew from the first one to the rest
	Missed int           // that it left out
	Gap    time.Duration // the longest time between two of them
	GapAt  time.Duration // when that began
	Every  time.Duration // how often the display shows one
	Cold   bool          // it wasn't made ahead
	Era    int           // Recorder.Era when it began

	Previews Previews
}

// Previews is when the live previews of an interaction came, each time from the input. Windows puts them up, one call after the other.
type Previews struct {
	Count int
	Made  time.Duration // the last one was made, unseen
	Asked time.Duration // the first was asked to show
	First time.Duration // the first was on its way to the screen
	Last  time.Duration // the last was, as strong as it gets
	Calls int           // that showed them: as many as there are previews when there was no time for a fade
	Call  time.Duration // the longest of these
}

func (p *Previews) json() PreviewsJSON {
	return PreviewsJSON{Count: p.Count, Made: tenths(p.Made), Asked: tenths(p.Asked), First: tenths(p.First), Last: tenths(p.Last), Calls: p.Calls, Call: tenths(p.Call)}
}

// atLeast is a time without the wait that is meant to be. One that never came counts as at least as long as it was waited for,
// when that alone is over the budget. A shorter one says nothing: 0.
func (i *Interaction) atLeast(d, budget time.Duration) time.Duration {
	if d > 0 {
		return d - i.Wait
	}
	if cut := i.Cut - i.Wait; i.Cut > 0 && cut > budget {
		return cut
	}
	return 0
}

func (i *Interaction) answered() time.Duration { return i.atLeast(i.First, MaxFirstFrame) }
func (i *Interaction) stood() time.Duration {
	return max(i.atLeast(i.Rest, MaxRest), i.atLeast(i.Whole, MaxRest))
}

func (i *Interaction) late() bool { return i.answered() > MaxFirstFrame || i.stood() > MaxRest }

// Stutters says that so many of the display's frames were left out that the movement isn't smooth.
func (i *Interaction) Stutters() bool {
	return i.enoughFrames() && i.missedShare() > MaxMissed || i.Gap > maxGap(i.Every)
}

func (i *Interaction) enoughFrames() bool { return i.Frames+i.Missed >= 5 }

// ShowsPace says that enough was seen of an opening to say how smoothly this PC draws one.
func (i *Interaction) ShowsPace() bool { return i.opening() && i.enoughFrames() }

func (i *Interaction) missedShare() float64 {
	if i.Frames+i.Missed == 0 {
		return 0
	}
	return 100 * float64(i.Missed) / float64(i.Frames+i.Missed)
}

// maxGap is MaxGap, or on a slow display what one frame left out makes.
func maxGap(every time.Duration) time.Duration { return max(MaxGap, every*5/2) }

// FrameWatch follows the frames of one interaction, from the first that shows it until it stands.
type FrameWatch struct {
	Every          time.Duration // how often the display shows a frame
	First, Stood   time.Duration // when; 0: not yet
	Frames, Missed int
	Gap, GapAt     time.Duration // the longest time without a new one, and when it began

	drew time.Duration // the last time that the compositor had drawn
}

// Frame takes one look at the display's refreshes from last to now: the desktop was drawn anew so many times in them, last from what
// the compositor had at began. told is when it was told of the interaction, rests until when anything moves. It says whether all has
// come to rest.
func (w *FrameWatch) Frame(began, last, now time.Duration, drew int, told, rests time.Duration) bool {
	if w.First == 0 {
		if began >= told && drew > 0 {
			w.First, w.drew = now, now
		}
	} else if w.Stood == 0 {
		w.Frames += drew
		w.Missed += max(0, int((now-last+w.Every/2)/w.Every)-drew)
		if gap := now - w.drew - time.Duration(max(0, drew-1))*w.Every; gap > w.Gap {
			w.Gap, w.GapAt = gap, w.drew
		}
		if drew > 0 {
			w.drew = now
		}
	}
	switch {
	case now < rests: // still, or again: the pause until now is no gap
		if w.Stood != 0 {
			w.Stood, w.drew = 0, now
		}
	case w.First != 0 && w.Stood == 0:
		w.Stood = now
	}
	return w.Stood != 0
}

// OtherScreen says that the compositor keeps the time of another screen than the one the shell is on. It has one for all
// screens. looks are the times for a frame while nothing moved, every is what this screen shows one in, others what the other
// screens do. A graphics card that is only slow keeps no other screen's time.
func OtherScreen(looks []time.Duration, every time.Duration, others []time.Duration) bool {
	half := Percentile(looks, 50)
	if half < every*3/2 {
		return false
	}
	return slices.ContainsFunc(others, func(o time.Duration) bool { return (half - o).Abs() <= o/25 })
}

// Stall is a turn of the UI thread of more than StallOver.
type Stall struct {
	At    time.Time
	Turn  string // what the thread was asked to do
	Took  time.Duration
	CPU   time.Duration // how much of it the thread really ran
	Spent Spent
	GC    bool // Go collected garbage meanwhile
	Busy  bool // while the user did something with the shell
}

const (
	StallOver  = 16 * time.Millisecond
	keepActs   = 200
	keepStalls = 20
	keepCalls  = 128
	keepMins   = 60
	fewest     = 10 // interactions before the log speaks of slowness
	fewestBad  = 2  // openings over a budget that make a slow PC, however few there were: one is a bad moment
)

// calls are the last durations of one kind of call.
type calls struct {
	last  [keepCalls]time.Duration
	n     int
	worst time.Duration
}

func (c *calls) add(d time.Duration) {
	c.last[c.n%keepCalls] = d
	c.n++
	c.worst = max(c.worst, d)
}

func (c *calls) sum() CallsJSON {
	ds := slices.Clone(c.last[:min(c.n, keepCalls)])
	return CallsJSON{Count: c.n, P50: tenths(Percentile(ds, 50)), P95: tenths(Percentile(ds, 95)), Worst: tenths(c.worst)}
}

// Call is what the Recorder counts besides interactions.
type Call uint8

const (
	CallState   Call = iota // Host.State, all of it
	CallAgent               // Orbithread's part of it
	CallWindows             // Windows' part of it
	CallAct                 // Host.Act
	CallUpdate              // one frame's work on the UI thread
	callKinds
)

var callNames = [callKinds]string{"state", "stateAgent", "stateWindows", "act", "update"}

// Tick is what is counted by the minute.
type Tick uint8

const (
	TickChanged Tick = iota // the host said that something changed
	TickIdle                // and it was all the same
	TickUpdate              // the scene was made
	TickSame                // and nothing in it was different
	ticks
)

type minute struct {
	of   int64
	n    [ticks]int
	work time.Duration
}

// Recorder keeps the record. Its methods may be called from any goroutine.
type Recorder struct {
	mu sync.Mutex
	recorded
	logged time.Time
	wrote  time.Time
	news   bool // since wrote
}

// recorded is all of the record. It has a fixed size, so that it is copied in no time: the UI thread never waits for a report.
type recorded struct {
	since   time.Time
	era     int
	flat    bool // the glass in use has no blur
	acts    [keepActs]Interaction
	nActs   int
	stalls  [keepStalls]Stall // unordered; when full, a longer one takes the shortest's place
	nStalls int
	allSt   int
	calls   [callKinds]calls
	minutes [keepMins]minute
}

func (r *Recorder) copy() *recorded {
	out := new(recorded)
	r.mu.Lock()
	*out = r.recorded
	r.mu.Unlock()
	return out
}

// NewRecorder starts a record.
func NewRecorder(now time.Time) *Recorder { return &Recorder{recorded: recorded{since: now}} }

// NewEra says that the glass or the style is another one from now on: whether the shell is slow is judged anew. flat: that glass
// has no blur.
func (r *Recorder) NewEra(flat bool) {
	r.mu.Lock()
	r.era++
	r.flat = flat
	r.mu.Unlock()
}

// Era is what an interaction that begins now belongs to.
func (r *Recorder) Era() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.era
}

func (r *Recorder) Interaction(i Interaction) {
	r.mu.Lock()
	r.acts[r.nActs%keepActs] = i
	r.nActs++
	r.news = true
	r.mu.Unlock()
}

func (r *Recorder) Stall(s Stall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.allSt++
	r.news = true
	if r.nStalls < keepStalls {
		r.stalls[r.nStalls] = s
		r.nStalls++
		return
	}
	least := 0
	for i := range r.stalls {
		if r.stalls[i].Took < r.stalls[least].Took {
			least = i
		}
	}
	if s.Took > r.stalls[least].Took {
		r.stalls[least] = s
	}
}

func (r *Recorder) Call(c Call, d time.Duration) {
	r.mu.Lock()
	r.calls[c].add(d)
	r.mu.Unlock()
}

func (r *Recorder) Tick(t Tick, now time.Time) {
	r.mu.Lock()
	r.minute(now).n[t]++
	r.mu.Unlock()
}

// Work adds time that a thread of the shell was busy.
func (r *Recorder) Work(d time.Duration, now time.Time) {
	r.mu.Lock()
	r.minute(now).work += d
	r.mu.Unlock()
}

func (r *Recorder) minute(now time.Time) *minute {
	m := now.Unix() / 60
	x := &r.minutes[m%keepMins]
	if x.of != m {
		*x = minute{of: m}
	}
	return x
}

// ---- the report ----------------------------------------------------------------------------------------

type ActJSON struct {
	At     string             `json:"at"`
	Kind   string             `json:"kind"`
	What   string             `json:"what,omitempty"`
	By     string             `json:"by,omitempty"`
	Wait   float64            `json:"waitMs,omitempty"`
	Queue  float64            `json:"queueMs,omitempty"`
	First  float64            `json:"firstMs"`
	Rest   float64            `json:"restMs"`
	Whole  float64            `json:"wholeMs,omitempty"`
	Cut    float64            `json:"unfinishedMs,omitempty"` // it never stood, and was watched for so long
	Act    float64            `json:"actMs,omitempty"`
	Stall  float64            `json:"stallMs"`
	Phases map[string]float64 `json:"phasesMs"`
	Frames int                `json:"frames"`
	Missed int                `json:"missed"`
	Gap    float64            `json:"longestFrameMs"`
	GapAt  float64            `json:"longestFrameAtMs"` // when it began, from the input
	Cold   bool               `json:"cold,omitempty"`

	Previews PreviewsJSON `json:"previews,omitzero"`
}

type PreviewsJSON struct {
	Count int     `json:"count"`
	Made  float64 `json:"madeMs"`
	Asked float64 `json:"askedMs"`
	First float64 `json:"firstMs"`
	Last  float64 `json:"lastMs"`
	Calls int     `json:"calls"`
	Call  float64 `json:"longestCallMs"`
}

type StallJSON struct {
	At     string             `json:"at"`
	Turn   string             `json:"turn"`
	Took   float64            `json:"ms"`
	CPU    float64            `json:"cpuMs"`
	Phase  string             `json:"phase"`
	Phases map[string]float64 `json:"phasesMs"`
	GC     bool               `json:"gc,omitempty"`
	Busy   bool               `json:"duringInteraction,omitempty"`
}

// KindJSON is one kind of interaction summed up, or all of them (Kind "").
type KindJSON struct {
	Kind     string  `json:"kind"`
	Count    int     `json:"count"`
	FirstP50 float64 `json:"firstP50Ms"` // without the wait
	FirstP95 float64 `json:"firstP95Ms"`
	FeltP95  float64 `json:"feltP95Ms"` // with it
	RestP50  float64 `json:"restP50Ms"`
	RestP95  float64 `json:"restP95Ms"`
	WholeP95 float64 `json:"wholeP95Ms"`
	StallMax float64 `json:"stallMaxMs"`
	Missed   float64 `json:"missedPercent"` // of the frames
	GapP95   float64 `json:"longestFrameP95Ms"`
	Cut      int     `json:"unfinished"` // never stood: something else came first. In restP95Ms only when that was over the budget already
}

type CallsJSON struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50Ms"`
	P95   float64 `json:"p95Ms"`
	Worst float64 `json:"worstMs"`
}

type MinuteJSON struct {
	At      string  `json:"at"`
	Changed int     `json:"changed"`
	Idle    int     `json:"changedNothing"`
	Updates int     `json:"updates"`
	Same    int     `json:"same"`
	Work    float64 `json:"workMs"` // of the shell's threads
}

// Around is the PC the shell runs on.
type Around struct {
	CPU       string   `json:"cpu"`
	Cores     int      `json:"cores"`
	Graphics  []string `json:"graphics"`
	Draws     string   `json:"draws"` // the adapter that draws the desktop
	Screens   int      `json:"screens"`
	Screen    string   `json:"screen"`
	Scale     int      `json:"scalePercent"`
	Hz        float64  `json:"hz"`
	Power     string   `json:"power"`     // mains or battery
	PowerMode string   `json:"powerMode"` // Windows' slider
	Saver     bool     `json:"energySaver"`
	Clear     bool     `json:"transparencyEffects"`
	Moves     bool     `json:"animationEffects"`
	Glass     string   `json:"glass"`
	GlassWhy  string   `json:"glassWhy"`
	Raster    string   `json:"raster"`
	Style     string   `json:"style"`
	Rest      string   `json:"rest"`
	TakeKeys  bool     `json:"takeKeys"`
	Throttled string   `json:"throttled,omitempty"` // a development switch slows this process
	MemoryMB  float64  `json:"memoryMB"`
	HeapMB    float64  `json:"heapMB"`
	CountsMs  float64  `json:"countsEveryMs,omitempty"` // by its pace, with screens of different rates: how long one of its frames takes at rest
	FramesBy  string   `json:"framesBy"`                // "screen": the pictures its screen got. "pace": how fast Windows' compositor goes on
}

// PerfReport is the record as JSON.
type PerfReport struct {
	At           string               `json:"at"`
	Since        string               `json:"since"`
	Openings     int                  `json:"openings"`         // of panels, and of the style coming in, since the glass or the style is what it is
	OpensIn      float64              `json:"opensInMs"`        // their median until they stand, without the wait at the edge
	Slow         bool                 `json:"slow"`             // the 95th percentile is over a budget
	SlowMs       float64              `json:"slowMs,omitempty"` // that percentile, 0 when it only stutters
	Missed       float64              `json:"missedPercent"`    // frames the display left out while they opened
	Stuttered    int                  `json:"stuttered"`        // openings that left out too many to be smooth
	Cause        string               `json:"cause,omitempty"`  // in plain words
	Phase        string               `json:"phase,omitempty"`  // the same as a name
	All          KindJSON             `json:"all"`
	Kinds        []KindJSON           `json:"kinds"`
	Interactions []ActJSON            `json:"interactions"` // the latest first
	StallCount   int                  `json:"stallCount"`
	Stalls       []StallJSON          `json:"stalls"` // the worst first
	Calls        map[string]CallsJSON `json:"calls"`
	Minutes      []MinuteJSON         `json:"minutes"` // the latest first
	Around       Around               `json:"around"`
}

func tenths(d time.Duration) float64 { return math.Round(ms(d)*10) / 10 }

const stamp = "2006-01-02T15:04:05.000Z07:00"

func sumUp(kind string, list []Interaction) KindJSON {
	k := KindJSON{Kind: kind, Count: len(list)}
	var first, felt, rest, whole, gaps []time.Duration
	add := func(to *[]time.Duration, d time.Duration) {
		if d > 0 {
			*to = append(*to, d)
		}
	}
	frames, missed := 0, 0
	for i := range list {
		it := &list[i]
		add(&first, it.answered())
		if it.answered() > 0 {
			add(&felt, it.answered()+it.Wait)
		}
		add(&rest, it.atLeast(it.Rest, MaxRest))
		add(&whole, it.atLeast(it.Whole, MaxRest))
		add(&gaps, it.Gap)
		if it.Cut > 0 {
			k.Cut++
		}
		k.StallMax = max(k.StallMax, tenths(it.Stall))
		frames, missed = frames+it.Frames, missed+it.Missed
	}
	k.FirstP50, k.FirstP95, k.FeltP95 = tenths(Percentile(first, 50)), tenths(Percentile(first, 95)), tenths(Percentile(felt, 95))
	k.RestP50, k.RestP95, k.WholeP95 = tenths(Percentile(rest, 50)), tenths(Percentile(rest, 95)), tenths(Percentile(whole, 95))
	k.GapP95 = tenths(Percentile(gaps, 95))
	if frames+missed > 0 {
		k.Missed = math.Round(1000*float64(missed)/float64(frames+missed)) / 10
	}
	return k
}

// opening says that an interaction brings something onto the screen: that is what feels slow.
func (i *Interaction) opening() bool { return i.Kind == "open" || i.Kind == "in" || i.Kind == "grow" }

// Causes in the words of the dashboard. "missed" and "queue" are no phases.
var causes = map[string]string{
	"scene":    "working out what to show takes long",
	"diff":     "handing the picture to Windows takes long",
	"material": "making the glass takes long",
	"ink":      "drawing text and icons takes long",
	"windows":  "Windows takes long to show the shell's windows",
	"shape":    "Windows takes long to make room for the pointer",
	"thumbs":   "the previews of your windows take long",
	"keyboard": "Windows takes long to hand over the keyboard",
	"lock":     "Orbithread waits for itself",
	"rebuild":  "the glass was made again",
	"front":    "looking at the window in front takes long",
	"other":    "the processor is busy with other things",
	"queue":    "the processor is busy with other things",
	"missed":   "the graphics card is too slow for the blur",
}

const missedAnyway = "the graphics card is busy or too slow" // there is no blur to blame

func causeOf(phase string, flat bool) string {
	if phase == "missed" && flat {
		return missedAnyway
	}
	return causes[phase]
}

// list gives all that is in the ring, the latest first, and the openings in it that were made with today's glass and style.
func (r *recorded) list() (all, open []Interaction) {
	n := min(r.nActs, keepActs)
	for i := range n {
		it := r.acts[(r.nActs-1-i)%keepActs]
		all = append(all, it)
		if it.opening() && it.Era == r.era {
			open = append(open, it)
		}
	}
	return all, open
}

// stuttered is how many of them did.
func stuttered(open []Interaction) (n int) {
	for i := range open {
		if open[i].Stutters() {
			n++
		}
	}
	return n
}

// slowness says whether the openings are over a budget, and why. ms is the time that is over it, 0 when only frames are missing.
func slowness(open []Interaction) (ms float64, phase string) {
	k := sumUp("", open)
	late := 0
	for i := range open {
		if open[i].late() {
			late++
		}
	}
	rest := max(k.RestP95, k.WholeP95) > tenths(MaxRest)
	if late < fewestBad || !rest && k.FirstP95 <= tenths(MaxFirstFrame) {
		if n := stuttered(open); n >= fewestBad && n > len(open)/20 { // as the 95th percentile of the times
			return 0, "missed"
		}
		return 0, ""
	}
	var spent Spent
	var queue time.Duration
	missed, frames := 0, 0
	for i := range open {
		it := &open[i]
		if !it.late() {
			continue
		}
		spent.add(&it.Spent)
		queue += it.Queue
		missed, frames = missed+it.Missed, frames+it.Frames
	}
	phase = spent.Worst().String()
	if missed*3 > frames+missed {
		phase = "missed"
	} else if queue > spent[spent.Worst()] {
		phase = "queue"
	}
	if rest {
		return max(k.RestP95, k.WholeP95), phase
	}
	return k.FirstP95, phase
}

// Report is all of it. The surroundings are the caller's to fill in.
func (rec *Recorder) Report(now time.Time) PerfReport {
	r := rec.copy()
	all, open := r.list()
	out := PerfReport{At: now.Format(stamp), Since: r.since.Format(stamp), Openings: len(open), All: sumUp("", all), StallCount: r.allSt, Calls: map[string]CallsJSON{},
		Kinds: []KindJSON{}, Interactions: []ActJSON{}, Stalls: []StallJSON{}, Minutes: []MinuteJSON{}}
	k := sumUp("", open)
	out.OpensIn, out.Missed, out.Stuttered = k.RestP50, k.Missed, stuttered(open)
	if ms, phase := slowness(open); phase != "" && len(open) >= 3 {
		out.Slow, out.SlowMs, out.Phase, out.Cause = true, ms, phase, causeOf(phase, r.flat)
	}
	groups, names := map[string][]Interaction{}, []string(nil)
	for _, it := range all {
		name := strings.TrimSpace(it.Kind + " " + it.What)
		if groups[name] == nil {
			names = append(names, name)
		}
		groups[name] = append(groups[name], it)
		out.Interactions = append(out.Interactions, ActJSON{At: it.At.Format(stamp), Kind: it.Kind, What: it.What, By: it.By, Wait: tenths(it.Wait), Queue: tenths(it.Queue),
			First: tenths(it.First), Rest: tenths(it.Rest), Whole: tenths(it.Whole), Cut: tenths(it.Cut), Act: tenths(it.Act), Stall: tenths(it.Stall), Phases: it.Spent.millis(), Frames: it.Frames, Missed: it.Missed, Gap: tenths(it.Gap), GapAt: tenths(it.GapAt), Cold: it.Cold,
			Previews: it.Previews.json()})
	}
	slices.Sort(names)
	for _, n := range names {
		out.Kinds = append(out.Kinds, sumUp(n, groups[n]))
	}
	stalls := slices.Clone(r.stalls[:r.nStalls])
	slices.SortFunc(stalls, func(a, b Stall) int { return int(b.Took - a.Took) })
	for _, s := range stalls {
		out.Stalls = append(out.Stalls, StallJSON{At: s.At.Format(stamp), Turn: s.Turn, Took: tenths(s.Took), CPU: tenths(s.CPU), Phase: s.Spent.Worst().String(), Phases: s.Spent.millis(), GC: s.GC, Busy: s.Busy})
	}
	for c := range callKinds {
		if r.calls[c].n > 0 {
			out.Calls[callNames[c]] = r.calls[c].sum()
		}
	}
	mins := slices.DeleteFunc(slices.Clone(r.minutes[:]), func(m minute) bool { return m.of == 0 || m.of <= now.Unix()/60-keepMins })
	slices.SortFunc(mins, func(a, b minute) int { return int(b.of - a.of) })
	for _, m := range mins {
		out.Minutes = append(out.Minutes, MinuteJSON{At: time.Unix(m.of*60, 0).Format("15:04"), Changed: m.n[TickChanged], Idle: m.n[TickIdle], Updates: m.n[TickUpdate], Same: m.n[TickSame], Work: tenths(m.work)})
	}
	return out
}

// Complain is the line for the log when this session is slow: "" when it isn't, or when one was given in the last hour.
func (rec *Recorder) Complain(now time.Time) string {
	r := rec.copy()
	_, open := r.list()
	if len(open) < fewest {
		return ""
	}
	over, phase := slowness(open)
	if phase == "" {
		return ""
	}
	rec.mu.Lock()
	early := !rec.logged.IsZero() && now.Sub(rec.logged) < time.Hour
	if !early {
		rec.logged = now
	}
	rec.mu.Unlock()
	if early {
		return ""
	}
	k := sumUp("", open)
	worst := phase
	if over > 0 {
		worst = fmt.Sprintf("%s, %.0f ms", phase, over)
	}
	return fmt.Sprintf("the shell is slow: of %d openings 95 %% show within %.0f ms and stand within %.0f ms (at most %.0f and %.0f), and %d stuttered (95 %% of all went at most %.0f ms without a frame); the worst of it: %s",
		len(open), k.FirstP95, max(k.RestP95, k.WholeP95), ms(MaxFirstFrame), ms(MaxRest), stuttered(open), k.GapP95, worst)
}

// Due says that the record should be written to its file now: there is news, and the last time was a minute ago. last: the
// shell ends, so it is.
func (r *Recorder) Due(now time.Time, last bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !last && (!r.news || now.Sub(r.wrote) < time.Minute) {
		return false
	}
	r.news, r.wrote = false, now
	return true
}
