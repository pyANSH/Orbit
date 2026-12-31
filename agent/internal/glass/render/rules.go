// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/glass/core"
)

// What the shell decides without asking Windows: the numbers of the Win key, a look at the Windows taskbar, the menu, what
// the host is told about pages, and what is said when a click fails.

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
