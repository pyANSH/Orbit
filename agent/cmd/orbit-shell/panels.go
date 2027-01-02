// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/glass/render"
)

// The panels behind the keys, the pages in them, the numbers of the Win key and the look at the Windows taskbar. All by messages to the
// shell's own windows: no key is pressed and the user's pointer stays where it is.

const wmKey = 0x8000 + 2 // render's: what the keyboard hook posts

// winHeld is what the shell is told of the Win key.
var winHeld atomic.Bool

func init() {
	real := render.WinHeld
	render.WinHeld = func() bool { return winHeld.Load() || real() }
}

// control is the shell's window that takes messages, 0 without one.
func control() uintptr {
	for _, w := range own() {
		if w.r.r-w.r.l == 1 && w.r.b-w.r.t == 1 {
			return w.h
		}
	}
	return 0
}

func pressKey(m core.KeyMsg, arg uint8) {
	procPostMessage.Call(control(), wmKey, uintptr(m), uintptr(arg))
}

// spotOf is the middle of the first node of a frame that ok wants and that is in sight: no list around it has scrolled it away.
func spotOf(f core.Frame, ok func(*core.Node) bool) (at core.Point, found bool) {
	var walk func(n *core.Node, x, y float64, seen core.Rect)
	walk = func(n *core.Node, x, y float64, seen core.Rect) {
		if n == nil || found {
			return
		}
		x, y = x+n.R.X, y+n.R.Y
		p := core.Point{X: x + n.R.W/2, Y: y + n.R.H/2}
		if ok(n) && seen.Contains(p) {
			at, found = p, true
			return
		}
		if n.Scroll || n.Clip {
			seen = core.Rect{X: x, Y: y, W: n.R.W, H: n.R.H}
		}
		for _, k := range n.Kids {
			walk(k, x, y, seen)
		}
	}
	for i := len(f.Surfaces) - 1; i >= 0 && !found; i-- {
		s := f.Surfaces[i]
		walk(s.Root, s.R.X, s.R.Y, s.R)
	}
	return at, found
}

func clicks(kind, id string) func(*core.Node) bool {
	return func(n *core.Node) bool { return n.Click != nil && n.Click.Kind == kind && n.Click.ID == id }
}

// clickOn clicks a node; false when it isn't there or no window of the shell takes the pointer at it.
func (w *worker) clickOn(ok func(*core.Node) bool) bool {
	mon, _ := primary()
	return eventually(func() bool {
		sc, _, f := w.seen.now()
		at, found := spotOf(f, ok)
		if !found {
			return false
		}
		x, y := mon.l+int32(at.X*sc.Scale), mon.t+int32(at.Y*sc.Scale)
		win, takes := takes(x, y)
		if takes {
			win.mouse(x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
		}
		return takes
	})
}

func (w *worker) ui() core.UI { _, ui, _ := w.seen.now(); return ui }

func (w *worker) closeAll() bool {
	return eventually(func() bool {
		open := w.ui().Open
		for _, p := range open {
			w.shell().Toggle(p)
		}
		if len(open) > 0 {
			time.Sleep(60 * time.Millisecond)
		}
		return len(w.ui().Open) == 0
	})
}

// keys goes through what the Win key's combinations do, and through the pages.
func (w *worker) keys(s core.Style, r *styleResult, bad func(string, ...any)) {
	for name, m := range map[string]core.KeyMsg{"Win+A": core.KeyActions, "Win+N": core.KeyNotices, "Win+Tab": core.KeyOverview} {
		panel := core.KeyPanel(s, m)
		if pressKey(m, 0); !eventually(func() bool {
			_, ui, f := w.seen.now()
			return ui.IsOpen(panel) && slices.ContainsFunc(f.Surfaces, func(su core.Surface) bool { return su.ID == panel })
		}) {
			bad("%s doesn't open %s", name, panel)
			w.closeAll()
			continue
		}
		if m == core.KeyActions {
			w.pages(r, bad)
		}
		if pressKey(m, 0); !eventually(func() bool { return !w.ui().IsOpen(panel) }) {
			bad("%s pressed again leaves %s open", name, panel)
		}
		r.Keys = append(r.Keys, name)
		w.closeAll()
	}
	slices.Sort(r.Keys)

	numbered := func() bool {
		_, ui, f := w.seen.now()
		_, found := spotOf(f, func(n *core.Node) bool { return strings.HasSuffix(n.ID, "/num") })
		return ui.Numbers && found
	}
	winHeld.Store(true)
	pressKey(core.KeyWinDown, 0)
	if r.Numbers = eventually(numbered); !r.Numbers {
		bad("Win is held, and the dock has no numbers")
	}
	winHeld.Store(false)
	pressKey(core.KeyToggle, 0) // the release of a lone Win
	if !eventually(func() bool { return !w.ui().Numbers }) {
		bad("the numbers stay after Win")
	}
	if open := w.ui().Open; len(open) != 0 {
		bad("letting go of Win after the numbers opens %v", open)
		w.closeAll()
	}
}

// pages opens every page of the quick actions and goes back. The host has to hear of each once as it comes and once as it goes.
func (w *worker) pages(r *styleResult, bad func(string, ...any)) {
	for _, p := range []string{core.PageWifi, core.PageBluetooth, core.PageSound} {
		came, went := w.host.told(p, 1), w.host.told(p, 0)
		if !w.clickOn(clicks("page", p)) || !eventually(func() bool { return w.ui().Page == p }) {
			bad("the page %s doesn't open by its button", p)
			continue
		}
		if !w.clickOn(clicks("page", "")) || !eventually(func() bool { return w.ui().Page == "" }) {
			bad("no way back from the page %s", p)
			w.shell().Toggle(core.PanelActions)
			w.shell().Toggle(core.PanelActions)
		}
		if !eventually(func() bool { return w.host.told(p, 1) == came+1 && w.host.told(p, 0) == went+1 }) {
			bad("the host heard %d times that %s came and %d times that it went, not once", w.host.told(p, 1)-came, p, w.host.told(p, 0)-went)
		}
		r.Pages = append(r.Pages, p)
	}
}

const hiddenWithin = time.Second // from a look that finds the Windows taskbar shown

func classOf(h windows.HWND) string {
	var name [64]uint16
	n, _, _ := procClassName.Call(uintptr(h), uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	return windows.UTF16ToString(name[:n])
}

// peek has the button in the panel of the other programs' icons show the real Windows taskbar. The user's pointer isn't on the button, so it
// is hidden again a moment later.
func (w *worker) peek(r *styleResult, bad func(string, ...any)) {
	if !visible() {
		r.Untested = append(r.Untested, "the look at the Windows taskbar: the PC is locked or the display is off")
		return
	}
	// Explorer shows its taskbar by itself now and then, as for an app that wants attention, and hides it in its own time when the shell says so.
	before, from := look(), time.Now()
	if !before.hidden() {
		first := before
		if !eventuallyIn(hiddenWithin, func() bool { before = look(); return before.hidden() }) {
			bad("the taskbar isn't hidden, and not %v later either: %+v, %s is in front", hiddenWithin, before, classOf(windows.GetForegroundWindow()))
			return
		}
		r.Shown = millis(time.Since(from))
		fmt.Fprintf(os.Stderr, "orbit-shell: styles: the taskbar showed for %.0f ms more: %+v, then hidden\n", r.Shown, first)
	}
	w.shell().Toggle(core.PanelTray)
	if !w.clickOn(clicks("peekTaskbar", "")) {
		bad("no button for the Windows taskbar")
		w.closeAll()
		return
	}
	came := eventually(func() bool { return slices.Contains(look().shown, true) })
	if !came {
		bad("the button doesn't bring the Windows taskbar")
	}
	if r.Peek = came && eventually(func() bool { return look().same(before) }); came && !r.Peek {
		if pointerOn() || !look().hidden() {
			bad("the Windows taskbar isn't hidden again: %+v, was %+v (is the pointer on it?)", look(), before)
		} else {
			bad("after the look the taskbar is %+v, was %+v", look(), before)
		}
	}
	w.closeAll()
}

// menu opens the right-click menu of an app and closes it again. Nothing in it is chosen. It comes at the user's pointer, which stays where it is.
func (w *worker) menu(s core.Style, r *styleResult, bad func(string, ...any)) {
	panel := map[core.Style]string{core.Bar: core.PanelDock, core.Hub: core.PanelHub}[s] // B's tabs, with the apps in the left one
	if panel == "" {
		panel = core.PanelLauncher
	}
	defer w.closeAll()
	if !w.ui().IsOpen(panel) {
		w.shell().Toggle(panel)
	}
	mon, _ := primary()
	app := func(n *core.Node) bool { return n.Click != nil && n.Click.Kind == "app" }
	if !eventually(func() bool {
		sc, _, f := w.seen.now()
		at, found := spotOf(f, app)
		if !found {
			return false
		}
		x, y := mon.l+int32(at.X*sc.Scale), mon.t+int32(at.Y*sc.Scale)
		win, ok := takes(x, y)
		if ok { // posted: the shell's thread is in the menu until that closes
			win.mouse(x, y, wmMouseMove)
			procPostMessage.Call(win.h, 0x204, 2, win.at(x, y)) // WM_RBUTTONDOWN
			procPostMessage.Call(win.h, 0x205, 0, win.at(x, y))
		}
		return ok
	}) {
		bad("no app to click with the right button")
		return
	}
	var h uintptr
	if !eventually(func() bool { h = ownMenu(); return h != 0 }) {
		bad("a right click on an app opens no menu")
		return
	}
	first, n := menuSays(h)
	if first != "New window" && first != "Open" || n < 1 {
		bad("the menu on an app has %d entries and begins with %q", n, first)
	} else {
		r.Menu = true
	}
	procPostMessage.Call(control(), 0x1F, 0, 0) // WM_CANCELMODE
	if !eventually(func() bool { return ownMenu() == 0 }) {
		procPostMessage.Call(h, 0x100, 27, 0) // Esc, to the menu's own window
		if !eventually(func() bool { return ownMenu() == 0 }) {
			r.Menu = false
			bad("the menu doesn't close")
		}
	}
}

// scenes are the pictures of what a style shows besides its mockup's panels: how to bring each, and its name.
func (w *worker) scenes(s core.Style) (names []string, bring map[string]func(), back func()) {
	key := func(m core.KeyMsg) func() { return func() { pressKey(m, 0) } }
	bring = map[string]func(){
		"actions": key(core.KeyActions),
		"wifi":    func() { pressKey(core.KeyActions, 0); w.clickOn(clicks("page", core.PageWifi)) },
		"news":    func() { pressKey(core.KeyNotices, 0); w.clickOn(clicks("calendar", "")) },
		"tray":    func() { w.shell().Toggle(core.PanelTray) },
		"windows": key(core.KeyOverview),
		"fly": func() { // for the real pointer on the icon, which stays where it is: the app it would be on is put in
			w.seen.pointAt(flyApp(w.host.State()))
			w.shell().Toggle(core.PanelFly)
		},
		"numbers": func() { winHeld.Store(true); pressKey(core.KeyWinDown, 0) },
	}
	back = func() {
		winHeld.Store(false)
		pressKey(core.KeyWinOver, 0)
		w.closeAll()
	}
	names = []string{"actions", "wifi", "news", "tray", "windows", "numbers"}
	if s == core.Hub { // its own picture has that
		names = slices.DeleteFunc(names, func(n string) bool { return n == "windows" })
	}
	if s == core.Float || s == core.Bar {
		names = append(names, "fly")
	}
	return names, bring, back
}
