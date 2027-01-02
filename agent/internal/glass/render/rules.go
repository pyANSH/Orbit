// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/glass/core"
)

// What the shell decides without asking Windows: the numbers of the Win key, a look at the Windows taskbar, the menu, what
// the host is told about pages, when a style gives way to a window, what the middle button and the wheel do, when the keyboard is taken,
// how the shell's thread ends, and what is said when a click fails.

// ---- Win is held ---------------------------------------------------------------------------------------

const (
	numbersAfter = 350 * time.Millisecond
	numbersLook  = 200 * time.Millisecond // a release can get lost (the lock screen takes it), so it is asked for
)

// numbers is the Win key held down: after a moment the dock shows them.
type numbers struct {
	waits, on bool
	shown     bool // since Win was pressed: letting it go opens nothing then
}

func (n *numbers) down() { *n = numbers{waits: true} }

func (n *numbers) over() { *n = numbers{} }

// look is the timer's: held is what Windows says of the key, free that they can be seen: no full-screen app, and the shell isn't hidden.
// It says whether to look again.
func (n *numbers) look(held, free bool) (again bool) {
	if ok := held && free; n.waits {
		n.on, n.shown = ok, ok
	} else {
		n.on = n.on && ok
	}
	n.waits = false
	return n.on
}

// tap is the end of a lone Win: true when it opens what it always opens.
func (n *numbers) tap() bool {
	opens := !n.shown
	n.over()
	return opens
}

// ---- a look at the Windows taskbar ----------------------------------------------------------------------

const (
	peekGrace = 700 * time.Millisecond // of being nowhere near it
	peekLook  = 100 * time.Millisecond
)

// peeker is the Windows taskbar on the screen for a moment. It stays while the pointer is on what called it, on its way to the
// taskbar, or on that.
type peeker struct {
	on   bool
	from box4          // the button
	kept time.Duration // when the pointer was last where it keeps the taskbar
	far  int32         // from the taskbar, at the last look
}

func (p *peeker) begin(from box4, now time.Duration) {
	*p = peeker{on: true, from: from, kept: now, far: 1 << 30}
}

// look says whether the taskbar stays. has: the pointer is on it or on something of it.
func (p *peeker) look(x, y int32, bar box4, has bool, now time.Duration) bool {
	if !p.on {
		return false
	}
	far := max(bar.l-x, x-bar.r+1, bar.t-y, y-bar.b+1, 0)
	if has || p.from.has(x, y) || far < p.far {
		p.kept = now
	}
	p.far = far
	p.on = now-p.kept <= peekGrace
	return p.on
}

// ---- the menu ------------------------------------------------------------------------------------------

// menuItem is one entry; without words it is a line between two parts.
type menuItem struct {
	text    string
	act     core.Action
	checked bool
}

// shellMenu is the menu of the shell itself. hides: the shell hides the Windows taskbar, shown: which shows all the same now.
func shellMenu(hides, shown bool) (out []menuItem) {
	if hides {
		out = append(out, menuItem{"Show Windows taskbar", core.Action{Kind: "showTaskbar"}, shown})
	}
	return append(out, menuItem{"Hide\t" + HotkeyName, core.Action{Kind: "hideShell"}, false}, menuItem{}, menuItem{"Settings", core.Action{Kind: "settings"}, false})
}

// appMenu is the menu of an app. Windows lets no program pin or unpin one: its own taskbar does.
func appMenu(a core.App, hides, shown bool) (out []menuItem) {
	do := func(arg string) core.Action { return core.Action{Kind: "app", ID: a.ID, Arg: arg} }
	if a.Running {
		out = append(out, menuItem{"New window", do("new"), false})
	} else {
		out = append(out, menuItem{"Open", do("new"), false})
	}
	switch {
	case a.Windows == 1:
		out = append(out, menuItem{"Close window", do("close"), false})
	case a.Windows > 1:
		out = append(out, menuItem{fmt.Sprintf("Close all %d windows", a.Windows), do("close"), false})
	}
	if hides {
		out = append(out, menuItem{}, menuItem{"Show Windows taskbar\tto pin or unpin", core.Action{Kind: "showTaskbar"}, shown})
	}
	return out
}

// menuFor is what a right click on a node does: a menu, or for another program's icon an action of its own.
func menuFor(n *core.Node, apps []core.App, hides, shown bool) (items []menuItem, act *core.Action) {
	if n != nil && n.Click != nil {
		switch n.Click.Kind {
		case "tray":
			return nil, &core.Action{Kind: "tray", ID: n.Click.ID, Arg: "menu"}
		case "app":
			for _, a := range apps {
				if a.ID == n.Click.ID {
					return appMenu(a, hides, shown), nil
				}
			}
		}
	}
	return shellMenu(hides, shown), nil
}

// ---- what the host hears about pages -------------------------------------------------------------------

// sight is which lists of the host someone sees.
type sight struct {
	page string
	tray bool
}

func sightOf(ui core.UI, hidden bool) (s sight) {
	if hidden || ui.Hidden {
		return s
	}
	if paged(ui.Open) {
		s.page = ui.Page
	}
	s.tray = ui.IsOpen(core.PanelTray)
	return s
}

// pageTells is what the host is told when s becomes now: what left, then what came.
func (s sight) pageTells(now sight) (out []core.Action) {
	tell := func(id string, on float64) { out = append(out, core.Action{Kind: "page", ID: id, Value: on}) }
	if s.page != now.page && s.page != "" {
		tell(s.page, 0)
	}
	if s.tray && !now.tray {
		tell(core.PageTray, 0)
	}
	if s.page != now.page && now.page != "" {
		tell(now.page, 1)
	}
	if now.tray && !s.tray {
		tell(core.PageTray, 1)
	}
	return out
}

// teller hands actions to the host one after another, off the thread that has them: the end of a page mustn't pass its beginning.
type teller struct {
	act func(core.Action) error

	mu    sync.Mutex
	queue []core.Action
	idle  chan struct{} // closed when all is told; nil: it is
}

func (t *teller) tell(as []core.Action) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.queue = append(t.queue, as...); len(t.queue) == 0 || t.idle != nil {
		return
	}
	t.idle = make(chan struct{})
	go func() {
		for {
			t.mu.Lock()
			if len(t.queue) == 0 {
				close(t.idle)
				t.idle = nil
				t.mu.Unlock()
				return
			}
			a := t.queue[0]
			t.queue = t.queue[1:]
			t.mu.Unlock()
			t.act(a) // nothing anybody clicked: an error has nobody to go to
		}
	}()
}

// wait returns when all is told, or after d.
func (t *teller) wait(d time.Duration) {
	t.mu.Lock()
	idle := t.idle
	t.mu.Unlock()
	if idle == nil {
		return
	}
	select {
	case <-idle:
	case <-time.After(d):
	}
}

// ---- is a window where the style stands? ---------------------------------------------------------------

const (
	coverAfter = 120 * time.Millisecond // from the last that a window did to the look at it
	clearFor   = 500 * time.Millisecond // without a window before the style comes back
)

// cover is the rule of core.RestClear. The style gives way to a window at once, but it comes back only when its place was free for a while:
// between two windows, or while one is dragged along, it would come and go.
type cover struct {
	on   bool          // a window is there, or was until just now
	free time.Duration // since when none is, 0: one is there
}

// look takes in whether a window is there now. again is when to look once more though no window does anything, 0: no need.
func (c *cover) look(window bool, now time.Duration) (again time.Duration) {
	switch {
	case window:
		*c = cover{on: true}
	case !c.on:
	case c.free == 0:
		c.free = max(now, 1)
		return clearFor
	case now-c.free < clearFor:
		return clearFor - (now - c.free)
	default:
		*c = cover{}
	}
	return 0
}

// staysCalled says whether the style stays when a window comes under it, and goes by the rule of leaving then: somebody uses it. Without that
// the second click on an app's icon would hit the window that the first one brought.
func staysCalled(pointerOn, held bool, open []string) bool {
	return pointerOn || held || (core.UI{Open: open}).In()
}

// shows is the part of a window that is seen. Windows counts an invisible border, some 7 px to resize it by, as a part of the window; frame is
// without that, and ok false when Windows doesn't say it.
func shows(window, frame box4, ok bool) box4 {
	if !ok || frame.empty() {
		return window
	}
	return frame
}

// ---- the middle button and the wheel -------------------------------------------------------------------

// middleClick is what the middle button does on a node, nil: nothing. An app opens another window, a window's preview closes the window,
// as in Windows' own taskbar.
func middleClick(n *core.Node) *core.Action {
	if n == nil || n.Click == nil {
		return nil
	}
	switch n.Click.Kind {
	case "app":
		return &core.Action{Kind: "app", ID: n.Click.ID, Arg: "new"}
	case "window", "closeWindow": // the preview, and the x on it
		return &core.Action{Kind: "closeWindow", ID: n.Click.ID}
	}
	return nil
}

// turnsVolume says whether the wheel at p changes the volume: on the status capsule (A), the status tab (B) or the rail's status (C).
func turnsVolume(surface string, ps []place, p core.Point) bool {
	want := map[string]string{"tray": "tray", "rail": "rail/status"}[surface]
	return want != "" && front(ps, p, func(n *core.Node) bool { return n.ID == want }) >= 0
}

// turned is a level after the wheel was turned by notches; false: it stays as it is. A notch down on a muted output would set a level above 0
// and so end the mute.
func turned(l core.Level, notches float64) (v float64, ok bool) {
	if !l.OK || l.Muted && notches < 0 {
		return l.Value, false
	}
	return clamp01(l.Value + notches*0.04), true
}

func volumeLine(v float64) string { return fmt.Sprintf("Volume %.0f %%", v*100) }

// ---- the keyboard --------------------------------------------------------------------------------------

const (
	keysAfter  = 16 * time.Millisecond // a frame
	keysSoon   = time.Millisecond
	frontAgain = 30 * time.Millisecond // to the second try, when Windows kept another window in front
)

// mayFly says whether pointing at an app shows its windows beside what is open. Not beside the launcher: there is no room for it, and the
// pointer only passes. In A and B not beside any panel, for the scene draws none there and one that nobody sees would count as open.
func mayFly(style core.Style, open []string) bool {
	for _, p := range open {
		if p == core.PanelLauncher || style != core.Rail && p != core.PanelFly {
			return false
		}
	}
	return true
}

// keysWait is how long after the frame of an open panel the keyboard is taken. Who opened it by a key and can type into it types on at once:
// what comes before the keyboard does goes to the program in front.
func keysWait(byKey bool, open []string) time.Duration {
	if byKey && slices.ContainsFunc(open, takesText) {
		return keysSoon
	}
	return keysAfter
}

// ---- the end of the shell's thread ---------------------------------------------------------------------

// errThread is the end of the shell's thread by something that neither returned nor failed (runtime.Goexit, as in a test's t.Fatal).
var errThread = errors.New("the shell's thread ended by itself")

// untilOver runs f and then over, however f ends: over gets f's error, what it panicked with, or errThread.
func untilOver(f func() error, over func(error)) {
	err := errThread
	defer func() {
		if r := recover(); r != nil {
			err = asError(r)
		}
		over(err)
	}()
	err = f()
}

func asError(r any) error {
	if e, ok := r.(error); ok {
		var re runtime.Error
		if errors.As(e, &re) {
			log.Printf("glass: %v\n%s", e, debug.Stack())
		}
		return e
	}
	return fmt.Errorf("%v", r)
}

// ---- a click that failed -------------------------------------------------------------------------------

const sayFor = 4 * time.Second

// sentence is what is said of an error: its own words when they are meant for people, else that it didn't work.
func sentence(err error) string {
	const plain = "That didn't work. Windows gave no reason"
	var no syscall.Errno
	what := strings.TrimSpace(err.Error())
	if what == "" || errors.As(err, &no) || len(what) > 160 || strings.ContainsAny(what, "\"\n\\") || strings.Contains(what, "0x") {
		return plain
	}
	r, n := utf8.DecodeRuneInString(what)
	return string(unicode.ToUpper(r)) + what[n:]
}

// errClass is what the log says of an error: never its words, which could name something of the user's.
func errClass(err error) string {
	var no syscall.Errno
	switch {
	case errors.Is(err, core.ErrTaskbar):
		return "it needs Windows' own taskbar"
	case errors.As(err, &no):
		return fmt.Sprintf("Windows' error %d", uint32(no))
	case strings.Contains(err.Error(), "0x"):
		return "a call of Windows failed"
	}
	return "refused"
}

// ---- what a press was meant for ------------------------------------------------------------------------

// youngFor is how long a button that came up under the pointer takes no click: nobody has seen it yet.
const youngFor = 250 * time.Millisecond

// isBelow says whether the node key is top or inside it.
func isBelow(ps []place, key, top string) bool {
	for i := at(ps, key); i >= 0; i = at(ps, ps[i].Parent) {
		if ps[i].Key == top {
			return true
		}
	}
	return false
}

func at(ps []place, key string) int {
	if key != "" {
		for i := range ps {
			if ps[i].Key == key {
				return i
			}
		}
	}
	return -1
}

// buttonsIn are the nodes inside top that do something, without top itself.
func buttonsIn(ps []place, top string) map[string]bool {
	out, in := map[string]bool{}, map[string]bool{top: top != ""}
	for i := range ps { // parents come before their kids
		if in[ps[i].Parent] {
			in[ps[i].Key] = true
			if canHit(ps[i].Node) {
				out[ps[i].Key] = true
			}
		}
	}
	return out
}

// meant is the node a hit is for: one that has only just come up isn't, what it lies on is.
func meant(ps []place, i int, young func(key string) bool) int {
	for i >= 0 && young(ps[i].Key) {
		for i = at(ps, ps[i].Parent); i >= 0 && !canHit(ps[i].Node); i = at(ps, ps[i].Parent) {
		}
	}
	return i
}

// released says whether letting go on node i ends the click that began on press: on the same node, or on something in it that wasn't
// there when it began (had are the buttons that were).
func released(ps []place, i int, press string, had map[string]bool) bool {
	return i >= 0 && press != "" && (ps[i].Key == press || !had[ps[i].Key] && isBelow(ps, ps[i].Key, press))
}

// layer is a surface as the pointer finds it: where it takes it, and what lies over what.
type layer struct {
	takes       []box4
	order       int
	born        time.Duration
	sunk, aside bool
}

// frontmost is the layer that has a point, -1: none. A sunk one has nothing any more, even if its window is still told of a click. One
// that stepped aside comes last.
func frontmost(all []layer, x, y int32) int {
	top := -1
	for i, l := range all {
		if l.sunk || !slices.ContainsFunc(l.takes, func(b box4) bool { return b.has(x, y) }) {
			continue
		}
		if top >= 0 {
			t := all[top]
			if l.aside != t.aside {
				if l.aside {
					continue
				}
			} else if l.order < t.order || l.order == t.order && l.born <= t.born {
				continue
			}
		}
		top = i
	}
	return top
}

// takesPointer says whether the input window of a surface has to show: takes is where it has the pointer.
func takesPointer(takes []box4, sunk, aside bool) bool { return len(takes) > 0 && !sunk && !aside }

const (
	inputStays = iota
	inputHides
	inputShows
	inputMoves // into its place, and it shows there
)

// settle is what an input window needs to be what it has to be: shows says that it is on the screen, there that it has its place and shape,
// lingers that it has sunk and waits behind its heir for what Windows has given to it already.
func settle(wants, shows, there, lingers bool) int {
	switch {
	case lingers:
		return inputStays
	case !wants && shows:
		return inputHides
	case !wants:
		return inputStays
	case !there:
		return inputMoves
	case !shows:
		return inputShows
	}
	return inputStays
}

// carried is a mouse message's place, two signed halves from the corner of one window, from that of another.
func carried(at uint32, from, to box4) uint32 {
	x, y := int32(int16(at))+from.l-to.l, int32(int16(at>>16))+from.t-to.t
	return uint32(uint16(x)) | uint32(uint16(y))<<16
}
