// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
	"orbit/internal/glass/render"
	"orbit/internal/glass/scene"
)

const (
	settleFor = 8 * time.Second // the toast of style D is gone after 6
	idleFor   = 20 * time.Second
	animFor   = 10 * time.Second
	patience  = 3 * time.Second
)

func eventually(ok func() bool) bool { return eventuallyIn(patience, ok) }

func eventuallyIn(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// ---- what every style does --------------------------------------------------------------------------------

type styleResult struct {
	Check      string     `json:"check"`
	Style      core.Style `json:"style"`
	OK         bool       `json:"ok"`
	Panels     []string   `json:"panels"`                   // opened by the pointer and closed again
	Whole      bool       `json:"whole"`                    // it reserves nothing: a maximised window reaches all four edges
	Notch      bool       `json:"notch"`                    // it comes in from its notch and goes back to it
	Room       float64    `json:"roomBackMs,omitempty"`     // -rest clear: it gave way to a window, and was back so long after that had gone
	FullScreen bool       `json:"fullScreen"`               // it hid for a full-screen window and came back after it
	Keys       []string   `json:"keys,omitempty"`           // combinations that open and close their panel
	Pages      []string   `json:"pages,omitempty"`          // of the quick actions, there and back
	Numbers    bool       `json:"numbers"`                  // Win held shows them on the dock
	Peek       bool       `json:"peek"`                     // the Windows taskbar came for its button and was hidden again
	Shown      float64    `json:"taskbarShownMs,omitempty"` // it was on the screen when it should have been hidden, and went so long after that
	Menu       bool       `json:"menu"`                     // a right click on an app opens its menu
	Bar        string     `json:"bar,omitempty"`            // B: from where to where each of its tabs is drawn, px
	Hotkey     string     `json:"hotkey,omitempty"`
	Failed     []string   `json:"failed,omitempty"`
	Untested   []string   `json:"untested,omitempty"`
}

func (w *worker) styles(s core.Style) error {
	r := styleResult{Check: "styles", Style: s, Panels: []string{}}
	bad := func(format string, a ...any) { r.Failed = append(r.Failed, fmt.Sprintf(format, a...)) }
	_, before := primary()
	w.lookAt(s, &r, before, bad)
	w.Stop()
	if left := own(); len(left) != 0 {
		bad("%d windows left after it closed", len(left))
	}
	if !eventually(func() bool { _, now := primary(); return now == before }) {
		_, now := primary()
		bad("the work area is %v after it closed, was %v", now, before)
	}
	r.OK = len(r.Failed) == 0 && len(r.Untested) == 0
	say(r)
	if !r.OK {
		return errors.New(strings.Join(append(r.Failed, r.Untested...), "; "))
	}
	return nil
}

func (w *worker) lookAt(s core.Style, r *styleResult, before rect, bad func(string, ...any)) {
	mon, _ := primary()
	// As people have it, without the Windows taskbar: the whole screen is the windows'.
	if err := w.open(s, true); err != nil {
		bad("it doesn't open: %v", err)
		return
	}
	full := func(when string) {
		if !eventually(func() bool { _, now := primary(); return now == mon }) {
			_, now := primary()
			bad("%s the work area is %v, not the whole screen %v", when, now, mon)
		} else if m := maximised(); !m.covers(mon) {
			bad("%s a maximised window is %v on a screen of %v", when, m, mon)
		} else {
			return
		}
		r.Whole = false
	}
	r.Whole = true
	full("at rest")
	form := core.Rest(*rest).Form(false, false)
	if form != core.FormFull { // else the hotkey hides it
		pressHotkey()
		full("while it is in")
	}
	w.peek(r, bad)
	full("after the look at the Windows taskbar")
	w.Stop()

	// The Windows taskbar stays in what follows: -check taskbar is about that.
	if !eventually(func() bool { _, now := primary(); return now == before }) {
		bad("the taskbar's strip isn't back")
	}
	if err := w.open(s, false); err != nil {
		bad("it doesn't open: %v", err)
		return
	}
	sh := w.shell()
	r.Hotkey = sh.Stats().Hotkey
	if *rest != string(core.RestNone) && !eventually(anyShown) {
		bad("nothing shows")
		return
	}
	screen, ui, idle := w.seen.now()
	if ui.Hidden {
		r.Untested = append(r.Untested, "a full-screen app is in front, the shell stays hidden")
		return
	}
	same := func(when string) {
		if _, now := primary(); now != before {
			bad("%s the work area is %v, was %v", when, now, before)
		}
	}
	same("at rest")
	if s != core.Hub && *rest == string(core.RestClear) {
		back, err := w.room(before, nil, func() error { same("under a window,"); return nil })
		if errors.Is(err, errUntested) {
			r.Untested = append(r.Untested, err.Error())
			return
		} else if err != nil {
			bad("%v", err)
			return
		}
		r.Room = millis(back)
		_, _, idle = w.seen.now()
	}

	px := func(p core.Point) (int32, int32) {
		return mon.l + int32(p.X*screen.Scale), mon.t + int32(p.Y*screen.Scale)
	}

	// In from the notch by the pointer, and back by itself.
	in := func() bool { _, ui, _ := w.seen.now(); return s == core.Hub || form == core.FormFull || ui.In() }
	back := func() bool { _, ui, _ := w.seen.now(); return s == core.Hub || !ui.In() }
	bring := func() bool {
		if in() {
			return true
		}
		var win ownWindow
		var x, y int32
		msg := wmMouseMove
		if !eventually(func() bool { // what is seen is the frame it was told, and its windows come a moment later
			_, _, now := w.seen.now()
			if form == core.FormSmall {
				b := buttons(now)
				if len(b) == 0 {
					return false
				}
				var ok bool
				x, y = px(b[0].at)
				win, ok = takes(x, y)
				return ok
			}
			// The handle and the edge wait for a pointer that stays, and the real one isn't there. So it is only looked whether the handle would
			// notice one, and something dragged to the edge is let go there: that brings the style at once.
			if at, ok := notch(now); ok {
				if _, ok := takes(px(at)); !ok {
					return false
				}
			} else if form == core.FormNotch {
				return false
			}
			at, ok := edgeOf(now, screen)
			if ok {
				x, y = px(at)
				win, ok = thin(x, y)
				msg = wmLButtonUp
			}
			return ok
		}) {
			return false
		}
		win.mouse(x, y, msg)
		return eventually(in)
	}
	whole := idle
	if s == core.Hub && *rest == string(core.RestNone) && slices.ContainsFunc(idle.Surfaces, func(su core.Surface) bool { return su.ID == "bead" }) {
		bad("the bead shows, though nothing should")
	}
	if s != core.Hub {
		if why := wrongForm(idle, core.Rest(*rest), false); why != "" {
			bad("at rest: %s", why)
		}
		if !bring() {
			bad("the pointer doesn't bring it in from what shows at rest (%s)", *rest)
			return
		}
		_, _, whole = w.seen.now()
		same("brought in")
		if r.Notch = eventually(back); !r.Notch && pointerOn() {
			r.Untested = append(r.Untested, "the user's pointer is on the shell: it stays for it")
		} else if !r.Notch {
			bad("it doesn't go back to what shows at rest (%s)", *rest)
		}
	}

	// Each panel by its button or edge, and back.
	closed := func() bool { _, ui, _ := w.seen.now(); return len(ui.Open) == 0 }
	try := func(panel, how string, at core.Point, msgs ...uintptr) {
		w.seen.wasOpen(panel)
		if how == "button" && !bring() {
			bad("%s: the style doesn't come in for its button", panel)
			return
		}
		x, y := px(at)
		// What was seen is the frame that the shell was told: its windows come a moment later in the same turn, 10 ms and more on a slow PC.
		var win ownWindow
		if !eventually(func() (ok bool) { win, ok = takes(x, y); return ok }) {
			bad("%s: no window of the shell takes the pointer at its %s (%d,%d)", panel, how, x, y)
			return
		}
		if win.mouse(x, y, msgs...); !eventually(func() bool { return w.seen.wasOpen(panel) }) {
			bad("%s didn't open by its %s", panel, how)
			return
		}
		same(panel + " open:")
		if _, ui, _ := w.seen.now(); ui.IsOpen(panel) { // the dock and the sidecar go by themselves: the pointer isn't really at the edge
			_, _, f := w.seen.now()
			if len(f.Surfaces) == 0 {
				bad("%s shows nothing", panel)
			}
			if panel != core.PanelDock && panel != core.PanelSide || slices.Contains(msgs, wmLButtonDown) {
				sh.Toggle(panel)
			}
		}
		if !eventually(closed) {
			if on := pointerOn(); on && (panel == core.PanelDock || panel == core.PanelSide) {
				r.Untested = append(r.Untested, "the user's pointer is on the shell: "+panel+" stays for it")
			} else {
				bad("%s didn't close", panel)
			}
			for range 2 { // one that the pointer opened is held by the first toggle and closed by the second
				_, ui, _ := w.seen.now()
				for _, p := range ui.Open {
					sh.Toggle(p)
				}
				time.Sleep(200 * time.Millisecond)
			}
			return
		}
		r.Panels = append(r.Panels, panel)
	}
	for _, b := range buttons(whole) {
		try(b.panel, "button", b.at, wmMouseMove, wmLButtonDown, wmLButtonUp)
	}
	for _, e := range idle.HotEdges {
		if e.Panel == "" || slices.Contains(r.Panels, e.Panel) {
			continue
		}
		at := core.Point{X: e.Span.X + e.Span.W/2, Y: e.Span.Y + e.Span.H/2}
		switch e.Edge {
		case "bottom":
			at.Y = screen.H - 1/screen.Scale
		case "top":
			at.Y = 0
		case "left":
			at.X = 0
		case "right":
			at.X = screen.W - 1/screen.Scale
		}
		try(e.Panel, "edge", at, wmLButtonUp)
	}
	if len(r.Panels) == 0 {
		bad("it has no panel to open")
	}

	w.keys(s, r, bad)
	// A backdrop made now lies over tabs that stand there already: only those that come after it can be looked at.
	if s == core.Bar && (form == core.FormNotch || form == core.FormNone) {
		w.tabs(r, bad)
	}
	w.menu(s, r, bad)

	// The hotkey: in from the notch, away, and back.
	eventually(back)
	gone := func() bool { _, ui, _ := w.seen.now(); return ui.Hidden && sh.Stats().Hidden && !anyShown() }
	here := func() bool { _, ui, _ := w.seen.now(); return !ui.Hidden && !sh.Stats().Hidden && anyShown() }
	hub := s == core.Hub && form == core.FormNone // then the hotkey opens it
	if s != core.Hub && form != core.FormFull || hub {
		open := func() bool { _, ui, _ := w.seen.now(); return ui.IsOpen(core.PanelHub) }
		if pressHotkey(); !eventually(func() bool { return in() && (!hub || open()) }) {
			bad("the hotkey doesn't bring it in")
		}
	}
	if pressHotkey(); !eventually(gone) {
		bad("the hotkey doesn't hide it")
	}
	same("hidden,")
	if pressHotkey(); !eventually(func() bool { return here() && in() }) {
		bad("the hotkey doesn't bring it back")
	}

	// A full-screen window of our own.
	h, end := backdrop(nil, true)
	for try := 1; try < 3 && !inFront(h); try++ { // the user clicked or typed elsewhere in that moment
		end()
		h, end = backdrop(nil, true)
	}
	defer func() { end() }()
	if !inFront(h) {
		why := "Windows didn't let the full-screen window come to the front"
		why += map[bool]string{true: ": the PC is locked", false: ": another program has it"}[locked()]
		r.Untested = append(r.Untested, why)
		return
	}
	hid := eventually(gone)
	if !hid {
		bad("it stays over a full-screen window")
	}
	end()
	if form == core.FormNone { // nothing is to be seen of it then
		here = func() bool { _, ui, _ := w.seen.now(); return !ui.Hidden && !sh.Stats().Hidden }
	}
	if !eventually(here) {
		bad("it isn't back after the full-screen window")
		return
	}
	same("after the full-screen window")
	r.FullScreen = hid
}

// edgeOf is the middle of the screen's edge that brings a style in.
func edgeOf(f core.Frame, sc core.Screen) (core.Point, bool) {
	for _, e := range f.HotEdges {
		if e.Panel == "" {
			at := core.Point{X: e.Span.X + e.Span.W/2, Y: e.Span.Y + e.Span.H/2}
			switch e.Edge {
			case "top":
				at.Y = 0
			case "bottom":
				at.Y = sc.H - 1/sc.Scale
			case "left":
				at.X = 0
			}
			return at, true
		}
	}
	return core.Point{}, false
}

// notch is the middle of what brings a style in.
func notch(f core.Frame) (core.Point, bool) {
	for _, s := range f.Surfaces {
		if s.Root != nil && s.Root.Call {
			return core.Point{X: s.R.X + s.R.W/2, Y: s.R.Y + s.R.H/2}, true
		}
	}
	return core.Point{}, false
}

type button struct {
	panel string
	at    core.Point
}

// buttons are the nodes of a frame that open a panel, one for each panel. A button may have others in it (the status capsule has the arrow
// and the bell): the point is one where the pointer is on no other.
func buttons(f core.Frame) (out []button) {
	var walk func(n *core.Node, x, y float64)
	walk = func(n *core.Node, x, y float64) {
		if n == nil {
			return
		}
		x, y = x+n.R.X, y+n.R.Y
		if n.Toggle != "" && !slices.ContainsFunc(out, func(b button) bool { return b.panel == n.Toggle }) {
			for in := math.Min(n.R.W/2, 12); in < n.R.W; in += 4 {
				if !slices.ContainsFunc(n.Kids, func(k *core.Node) bool { return takesAt(k, in, n.R.H/2) }) {
					out = append(out, button{n.Toggle, core.Point{X: x + in, Y: y + n.R.H/2}})
					break
				}
			}
		}
		for _, k := range n.Kids {
			walk(k, x, y)
		}
	}
	for _, s := range f.Surfaces {
		walk(s.Root, s.R.X, s.R.Y)
	}
	return out
}

// takesAt says whether a node, or one in it, is a button at a point of what it is in.
func takesAt(n *core.Node, x, y float64) bool {
	if n == nil {
		return false
	}
	if n.R.Contains(core.Point{X: x, Y: y}) && (n.Click != nil || n.Toggle != "" || n.Drag != "" || n.Fly != "") {
		return true
	}
	return slices.ContainsFunc(n.Kids, func(k *core.Node) bool { return takesAt(k, x-n.R.X, y-n.R.Y) })
}

// ---- budgets ---------------------------------------------------------------------------------------------

type loadResult struct {
	Check  string     `json:"check"`
	Style  core.Style `json:"style"`
	OK     bool       `json:"ok"`
	Device string     `json:"device"` // what draws text and icons: hardware or software
	Screen string     `json:"screen"` // "on", or "locked or off": Windows composes nothing then

	CPU           float64 `json:"cpuPercent"` // of one core
	CPUBudget     float64 `json:"cpuBudget"`
	PrivateMB     float64 `json:"privateMB"`
	PrivateBudget float64 `json:"privateBudgetMB"`
	Handles       uint32  `json:"handles"`

	Openings []opening `json:"openings,omitempty"` // seen on the screen
	Slowed   float64   `json:"slowed,omitempty"`   // -slow: how many times

	Frames      int     `json:"frames,omitempty"`
	P50         float64 `json:"frameP50ms,omitempty"`
	P95         float64 `json:"frameP95ms,omitempty"`
	P99         float64 `json:"frameP99ms,omitempty"`
	FrameBudget float64 `json:"frameP95BudgetMs,omitempty"`
	Missed      float64 `json:"missedPercent"` // of the display's frames, while panels open and close
	MissBudget  float64 `json:"missedBudget,omitempty"`
	FirstBudget float64 `json:"firstBudgetMs,omitempty"`
	WorstBudget float64 `json:"worstBudgetMs,omitempty"`

	// Where no graphics card draws the desktop the budgets of the frames are a plain window's own numbers and a little more.
	Draws    string  `json:"draws,omitempty"` // the adapter
	Relative bool    `json:"relative,omitempty"`
	Control  *drawn  `json:"control,omitempty"`  // the plain window, the worse of each of
	Controls []drawn `json:"controls,omitempty"` // before the shell and after it
	Shell    *drawn  `json:"shell,omitempty"`    // what is compared with it

	Over  []string `json:"over,omitempty"`
	Error string   `json:"error,omitempty"`
}

func megabytes(b uint64) float64 { return round(float64(b) / (1 << 20)) }

// drawn is how soon and how evenly something shows.
type drawn struct {
	Missed float64 `json:"missedPercent"`
	P95    float64 `json:"frameP95ms"`
	First  float64 `json:"firstMs"` // the median
	Worst  float64 `json:"worstMs"`
}

func (c plain) drawn() drawn {
	return drawn{round(c.missed), millis(c.p95), millis(c.first), millis(c.worst)}
}

func (r *loadResult) finish() (e error) {
	r.Screen = map[bool]string{true: "on", false: "locked or off"}[visible()]
	r.OK = len(r.Over) == 0 && r.Error == ""
	say(r)
	if !r.OK {
		return errors.New(strings.Join(append(r.Over, r.Error), "; "))
	}
	return nil
}

// unseen says why a measurement would be of a shell that nobody sees; "" when it is on the screen.
func unseen(hidden, shown bool) string {
	switch {
	case hidden:
		return "the shell is hidden (a full-screen app is in front?): there is nothing to measure"
	case !shown:
		return "nothing of the shell is on the screen: there is nothing to measure"
	}
	return ""
}

func (w *worker) unseen() string {
	return unseen(w.shell().Stats().Hidden, anyShown() || *rest == string(core.RestNone)) // nothing is what that shows
}

func (w *worker) idle(s core.Style) error {
	r := loadResult{Check: "idle", Style: s, CPUBudget: core.MaxIdleCPU, PrivateBudget: core.MaxPrivateMB}
	if err := w.open(s, true); err != nil {
		r.Error = err.Error()
		return r.finish()
	}
	time.Sleep(settleFor)
	if r.Error = w.unseen(); r.Error != "" {
		return r.finish()
	}
	rep := w.shell().Measure(idleFor, false)
	r.Device, r.CPU, r.PrivateMB, r.Handles = rep.Device, round(rep.IdleCPU), megabytes(rep.PrivateBytes), handles()
	r.Over, r.Error = core.Over(rep), cmp.Or(rep.Error, w.unseen())
	return r.finish()
}

func (w *worker) frames(s core.Style) error {
	r := loadResult{Check: "frames", Style: s, CPUBudget: core.MaxAnimCPU, PrivateBudget: core.MaxPrivateMB, FrameBudget: millis(core.MaxFrameP95), MissBudget: core.MaxMissed}
	w.host.heavy = true
	if !visible() {
		r.Error = errNoFrames.Error()
		return r.finish()
	}
	if *slow {
		r.Slowed = slowed()
	}
	var alone *plain
	software, draws := render.SoftwareDesktop() // before there is a shell, which the plain window would be measured with
	if r.Draws = draws; software {
		p, err := w.plain(s)
		if err != nil {
			r.Error = err.Error()
			return r.finish()
		}
		alone = &p
	}
	opens, err := w.openings(s)
	if err != nil {
		r.Error = err.Error()
		return r.finish()
	}
	r.Openings = opens.list
	time.Sleep(settleFor / 2)
	if r.Error = w.unseen(); r.Error != "" {
		return r.finish()
	}
	stop, got := make(chan struct{}), make(chan []time.Duration, 1)
	go func() { got <- intervals(stop) }()
	rep := w.shell().Measure(animFor, true)
	close(stop)
	all := <-got
	r.Device, r.CPU, r.PrivateMB, r.Handles = rep.Device, round(rep.AnimCPU), megabytes(rep.PrivateBytes), handles()
	rep.Opens, rep.OpenFirst, rep.OpenP95, rep.RestP95 = opens.report()
	r.Error = cmp.Or(rep.Error, w.unseen())
	if rep.Frames > 0 && software && r.Error == "" { // and once more without the shell: what else this desktop has to do isn't the same all the time
		w.Stop()
		after, err := w.plain(s)
		if err != nil {
			r.Error = err.Error()
			return r.finish()
		}
		r.Controls = []drawn{alone.drawn(), after.drawn()}
		both := alone.worse(after)
		alone = &both
	}
	if r.Over, err = judged(software, rep, alone, opens.panels); err != nil {
		r.Error = cmp.Or(r.Error, err.Error())
	}
	if rep.Frames == 0 || len(all) == 0 || !visible() {
		r.Error = errNoFrames.Error()
		return r.finish()
	}
	if err == nil && software {
		r.Relative = true
		control := alone.drawn()
		r.Control = &control
		r.Shell = &drawn{Missed: round(rep.Missed), P95: millis(rep.FrameP95)}
		for _, p := range opens.panels { // the slowest panel
			r.Shell.First = max(r.Shell.First, millis(core.Percentile(slices.Clone(p.took), 50)))
			r.Shell.Worst = max(r.Shell.Worst, millis(core.Percentile(slices.Clone(p.took), 100)))
		}
		r.MissBudget, r.FrameBudget, r.FirstBudget, r.WorstBudget = round(alone.mostMissed(rep.Frames)), millis(alone.mostP95()), millis(alone.mostFirst()), millis(alone.mostWorst())
	}
	r.Missed = round(rep.Missed)
	r.Frames, r.P50, r.P95, r.P99 = len(all), millis(core.Percentile(all, 50)), millis(core.Percentile(all, 95)), millis(core.Percentile(all, 99))
	return r.finish()
}

// ---- from the input to the picture ------------------------------------------------------------------------

// opening is how one panel opens, as the screen shows it. Times in ms from just before the shell is told.
type opening struct {
	Panel string  `json:"panel"`
	First float64 `json:"firstMs"` // the first frame that shows it, the very first time
	P95   float64 `json:"p95Ms"`   // the same, every time
	Rest  float64 `json:"restMs"`  // until it stands still, p95
	// To tell the shell's part from the display's and from this program's own: the 95th percentiles of the shell's record until Windows drew its first
	// frame and until it stood, its thread's longest turn, and the time between two looks at the screen, by which the numbers above may be late.
	Told  float64   `json:"shellFirstMs"`
	Stood float64   `json:"shellRestMs"`
	Busy  float64   `json:"shellStallMs"`
	Look  float64   `json:"lookMs"`
	Every []float64 `json:"eachFirstMs"`
}

type openings struct {
	panels             []panelFirsts
	list               []opening
	first, every, rest []time.Duration
}

func (o openings) report() (n int, first, p95, rest time.Duration) {
	return len(o.every), core.Percentile(o.first, 100), core.Percentile(o.every, 95), core.Percentile(o.rest, 95)
}

var errNothingSeen = errors.New("nothing was seen of it")

const (
	openRounds = 5
	firstAfter = 1500 * time.Millisecond // from the shell's start to the first opening
	watchFor   = 750 * time.Millisecond
)

// openings opens each panel a few times over a still picture and watches the screen.
func (w *worker) openings(s core.Style) (o openings, err error) {
	mon, _ := primary()
	_, end := backdrop(wallpaper(int(mon.r-mon.l), int(mon.b-mon.t)), false)
	defer end()
	w.host.play(false) // the music bars never stand still
	defer w.host.play(true)
	if err := w.open(s, true); err != nil {
		return o, err
	}
	time.Sleep(firstAfter)
	if why := w.unseen(); why != "" {
		return o, errors.New(why)
	}
	screen, _, _ := w.seen.now()
	panels := opens(s, core.Rest(*rest))
	comesIn := s != core.Hub && core.Rest(*rest).Form(false, false) != core.FormFull
	if comesIn {
		panels = append([]string{map[string]string{"small": "grown from the small form", "none": "in from nothing"}[*rest]}, panels...)
		if panels[0] == "" {
			panels[0] = "in from the notch"
		}
	}
	for _, p := range panels {
		ui := core.UI{Open: []string{p}}
		do := func() { w.shell().Toggle(p) }
		back := do
		if p == panels[0] && comesIn {
			ui = core.UI{Called: true}
			do, back = hotkey(), func() { w.shell().Hide(true); w.shell().Hide(false) }
		}
		r, ok := standsAt(scene.Build(core.Settings{Style: s, Rest: core.Rest(*rest)}, screen, w.host.State(), ui), p)
		if !ok {
			return o, fmt.Errorf("%s has no surface", p)
		}
		var every, rests, looks []time.Duration
		var each []float64
		for range openRounds {
			time.Sleep(untilStill(time.Now())) // the clock's minute would be a movement
			was, uiWas, from := own(), w.ui(), time.Now()
			first, rest, look, err := see(r, mon, screen.Scale, do)
			if err != nil {
				return o, fmt.Errorf("%s: %w: %s", p, err, w.whyNot(p, uiWas, was, from))
			}
			every, rests, looks = append(every, first), append(rests, rest), append(looks, look)
			each = append(each, millis(first))
			back()
			time.Sleep(900 * time.Millisecond) // the style is back in its notch too
		}
		o.first = append(o.first, every[0])
		o.panels = append(o.panels, panelFirsts{p, slices.Clone(every)})
		o.every, o.rest = append(o.every, every...), append(o.rest, rests...)
		it := opening{Panel: p, First: each[0], P95: millis(core.Percentile(every, 95)), Rest: millis(core.Percentile(rests, 95)), Look: millis(core.Percentile(looks, 50)), Every: each}
		kind := "open " + p
		if p == panels[0] && comesIn {
			if kind = "in"; *rest == string(core.RestSmall) {
				kind = "grow"
			}
		}
		for _, k := range w.shell().Perf().Kinds {
			if k.Kind == kind {
				it.Told, it.Stood, it.Busy = k.FirstP95, k.RestP95, k.StallMax
			}
		}
		o.list = append(o.list, it)
	}
	return o, nil
}

// whyNot says what is known of an opening that the screen showed nothing of: whether the shell had it open, whether it was made again
// meanwhile, and what its record has of it. ui and was are the shell and its windows just before, from is when that was.
func (w *worker) whyNot(panel string, ui core.UI, was []ownWindow, from time.Time) string {
	_, now, f := w.seen.now()
	var of core.PerfReport
	if s := w.shell(); s != nil {
		of = s.Perf()
	}
	return whyUnseen(panel, ui, now, f, was, own(), of, from)
}

func whyUnseen(panel string, ui, now core.UI, f core.Frame, was, is []ownWindow, of core.PerfReport, from time.Time) string {
	open := func(u core.UI) string {
		return map[bool]string{true: "open", false: "closed"}[u.IsOpen(panel) || panel != "" && !isPanel(panel) && u.In()]
	}
	why := []string{fmt.Sprintf("it was %s before and is %s now", open(ui), open(now))}
	if now.Hidden {
		why = append(why, "the shell is hidden")
	}
	if isPanel(panel) && panel != core.PanelDock {
		has := slices.ContainsFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == panel })
		why = append(why, map[bool]string{true: "its last frame has the panel", false: "its last frame has no such panel"}[has])
	}
	if madeAgain(was, is) {
		why = append(why, "all of the shell was made again meanwhile")
	} else {
		why = append(why, "the shell wasn't made again meanwhile")
	}
	return strings.Join(append(why, lately(of, from)), "; ")
}

func isPanel(name string) bool {
	return slices.Contains([]string{core.PanelLauncher, core.PanelStatus, core.PanelDock, core.PanelIsland, core.PanelActions, core.PanelSide, core.PanelHub, core.PanelTray, core.PanelNews}, name)
}

// madeAgain says whether none of the windows that drew are left: only when the shell makes everything again do all of them go.
func madeAgain(was, is []ownWindow) bool {
	drew := false
	for _, a := range was {
		if a.draws {
			if drew = true; slices.ContainsFunc(is, func(b ownWindow) bool { return b.h == a.h }) {
				return false
			}
		}
	}
	return drew
}

// lately is what the shell's record has since a moment, in one line: kinds and times, never what was in it.
func lately(r core.PerfReport, from time.Time) string {
	var out []string
	since := func(at string) bool {
		t, err := time.Parse(time.RFC3339, at)
		return err == nil && !t.Before(from.Add(-40*time.Millisecond))
	}
	for i := len(r.Interactions) - 1; i >= 0; i-- { // the latest is the first
		if it := r.Interactions[i]; since(it.At) {
			out = append(out, fmt.Sprintf("%s %s by %s: first frame %.0f ms, stands %.0f ms, unfinished %.0f ms", it.Kind, it.What, it.By, it.First, it.Rest, it.Cut))
		}
	}
	for _, x := range r.Stalls {
		if since(x.At) {
			out = append(out, fmt.Sprintf("busy for %.0f ms with %s", x.Took, x.Turn))
		}
	}
	if len(out) == 0 {
		return "its record has nothing of it"
	}
	return "its record: " + strings.Join(out[max(0, len(out)-8):], ", ")
}

// untilStill is how long to wait so that no minute ends while an opening is watched: every style shows the time.
func untilStill(now time.Time) time.Duration {
	const after = 300 * time.Millisecond // the new minute is drawn by then
	if left := now.Truncate(time.Minute).Add(time.Minute).Sub(now); left < watchFor+250*time.Millisecond {
		return left + after
	}
	return max(0, after-now.Sub(now.Truncate(time.Minute)))
}

// see looks at a row and a column through a panel's middle, from the screen's edge to beyond the panel, while do opens
// it. first: something shows. rest: from then on nothing moves by more than a pixel. look: the time from one look to the next.
func see(at core.Rect, mon rect, scale float64, do func()) (first, rest, look time.Duration, err error) {
	px := func(v float64) int32 { return int32(v * scale) }
	cut := func(r rect) rect { return rect{max(r.l, mon.l), max(r.t, mon.t), min(r.r, mon.r), min(r.b, mon.b)} }
	const beyond = 40
	x, y := mon.l+px(at.X+at.W/2), mon.t+px(at.Y+at.H/2)
	row := cut(rect{mon.l + px(at.X) - beyond, y - 4, mon.l + px(at.X+at.W) + beyond, y + 4})
	col := cut(rect{x - 12, mon.t + px(at.Y) - beyond, x + 12, mon.t + px(at.Y+at.H) + beyond})
	type sample struct {
		at       time.Duration
		row, col []float64
	}
	var freq int64
	procQPF.Call(uintptr(unsafe.Pointer(&freq)))
	now := func() time.Duration {
		var c int64
		procQPC.Call(uintptr(unsafe.Pointer(&c)))
		return time.Duration(float64(c) / float64(freq) * float64(time.Second))
	}
	var from time.Duration
	take := func() sample {
		r, c := profile(grabRect(row), false), profile(grabRect(col), true)
		return sample{now() - from, r, c}
	}
	before := take()
	from = now()
	do()
	var all []sample
	for len(all) == 0 || all[len(all)-1].at < watchFor {
		all = append(all, take())
	}
	last := all[len(all)-1]
	for _, s := range all {
		if first == 0 && (differ(s.row, before.row, 0) || differ(s.col, before.col, 0)) {
			first = s.at
		}
		if differ(s.row, last.row, 1) || differ(s.col, last.col, 1) {
			rest = s.at
		}
	}
	if first == 0 {
		return 0, 0, 0, errNothingSeen
	}
	return first, rest, last.at / time.Duration(len(all)), nil
}

// profile is the brightness along a strip, averaged across it.
func profile(img *image.RGBA, down bool) []float64 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := make([]float64, map[bool]int{true: h, false: w}[down])
	for i := 0; i < w*h; i++ {
		at := i % w
		if down {
			at = i / w
		}
		out[at] += float64(img.Pix[i*4]) + float64(img.Pix[i*4+1]) + float64(img.Pix[i*4+2])
	}
	for i := range out {
		out[i] /= 3 * float64(w*h/len(out))
	}
	return out
}

// differ says whether two profiles are of different pictures; slack is by how many pixels an edge may be off.
func differ(a, b []float64, slack int) bool {
	const shade = 6 // of 255
	for i := range a {
		lo, hi := b[i], b[i]
		for j := max(0, i-slack); j <= min(len(b)-1, i+slack); j++ {
			lo, hi = min(lo, b[j]), max(hi, b[j])
		}
		if a[i] < lo-shade || a[i] > hi+shade {
			return true
		}
	}
	return false
}

// ---- pictures --------------------------------------------------------------------------------------------

func (w *worker) shoot(s core.Style) error {
	if !visible() {
		return errScreen
	}
	if err := os.MkdirAll(*shot, 0o755); err != nil {
		return err
	}
	mon, _ := primary()
	_, end := backdrop(wallpaper(int(mon.r-mon.l), int(mon.b-mon.t)), false) // nothing of the user's is in the pictures
	defer end()
	if err := w.open(s, true); err != nil {
		return err
	}
	time.Sleep(settleFor)
	room := s != core.Hub && *rest == string(core.RestClear)
	if room {
		if _, err := w.room(mon, func() error { return save(s, "room") }, func() error {
			time.Sleep(700 * time.Millisecond)
			return save(s, "covered")
		}); err != nil {
			return err
		}
	} else if err := save(s, "rest"); err != nil {
		return err
	}
	if s != core.Hub && core.Rest(*rest).Form(false, false) != core.FormFull { // else it is in, and the hotkey hides it
		pressHotkey()
		time.Sleep(700 * time.Millisecond)
		if err := save(s, "in"); err != nil {
			return err
		}
	}
	for _, p := range openWith[s] {
		w.shell().Toggle(p)
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(1200 * time.Millisecond)
	if err := save(s, "open"); err != nil {
		return err
	}
	names, bring, back := w.scenes(s)
	for _, name := range names {
		back()
		time.Sleep(400 * time.Millisecond)
		bring[name]()
		time.Sleep(1200 * time.Millisecond)
		if _, _, f := w.seen.now(); name == "fly" && !slices.ContainsFunc(f.Surfaces, func(su core.Surface) bool { return su.ID == core.PanelFly }) {
			return errors.New("no names and previews over the dock")
		}
		if err := save(s, name); err != nil {
			return err
		}
	}
	back()
	if s == core.Hub || room { // D has no small form, and the pictures of the other ways to rest have it
		return nil
	}
	w.Stop()
	*rest = string(core.RestSmall)
	if err := w.open(s, true); err != nil {
		return err
	}
	time.Sleep(700 * time.Millisecond)
	return save(s, "small")
}

func save(s core.Style, what string) error {
	path := filepath.Join(*shot, string(s)+"-"+what+".png")
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, grab()); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}
