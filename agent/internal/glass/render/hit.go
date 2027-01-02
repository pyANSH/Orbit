// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"math"
	"slices"
	"strconv"

	"orbit/internal/glass/core"
)

// place is a node with where it is: its rect on the screen and what its scrolling parents leave of it.
type place struct {
	core.Item
	r, seen core.Rect
}

// layout lists a surface's nodes with their places, in drawing order. scroll has how far each Scroll node (by key)
// is wound down.
func layout(s core.Surface, items []core.Item, scroll map[string]float64) []place {
	out := make([]place, len(items))
	at := make(map[string]int, len(items))
	for i, it := range items {
		n := it.Node
		p := place{Item: it, r: core.Rect{X: n.R.X + s.R.X, Y: n.R.Y + s.R.Y, W: n.R.W, H: n.R.H}}
		p.seen = core.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6}
		if j, ok := at[it.Parent]; ok && it.Parent != "" {
			up := out[j]
			p.r.X, p.r.Y = n.R.X+up.r.X, n.R.Y+up.r.Y
			p.seen = up.seen
			if up.Node.Scroll {
				p.r.Y -= scroll[up.Key]
			}
			if up.Node.Scroll || up.Node.Clip {
				p.seen = overlap(p.seen, up.r)
			}
		}
		out[i], at[it.Key] = p, i
	}
	return out
}

func overlap(a, b core.Rect) core.Rect {
	x, y := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	return core.Rect{X: x, Y: y, W: math.Max(0, math.Min(a.X+a.W, b.X+b.W)-x), H: math.Max(0, math.Min(a.Y+a.H, b.Y+b.H)-y)}
}

func canHit(n *core.Node) bool {
	return n.Click != nil || n.Toggle != "" || n.Drag != "" || n.Fly != "" || n.Call || n.Tip
}

// hit finds the front node under p that does something, by its key's index in ps; -1 without one.
func hit(ps []place, p core.Point) int {
	for i := len(ps) - 1; i >= 0; i-- {
		if canHit(ps[i].Node) && ps[i].r.Contains(p) && ps[i].seen.Contains(p) {
			return i
		}
	}
	return -1
}

// front finds the frontmost node under p that satisfies ok; -1 without one.
func front(ps []place, p core.Point, ok func(*core.Node) bool) int {
	for i := len(ps) - 1; i >= 0; i-- {
		if ok(ps[i].Node) && ps[i].r.Contains(p) && ps[i].seen.Contains(p) {
			return i
		}
	}
	return -1
}

// solid lists the parts of a surface that take the pointer: what is made of something, or does something. The gaps
// between them belong to the windows behind.
func solid(ps []place) []core.Rect {
	var out []core.Rect
	covered := map[string]bool{}
	for _, p := range ps {
		if covered[p.Parent] {
			covered[p.Key] = true
			continue
		}
		if p.Node.Mat != core.None || canHit(p.Node) || p.Node.Scroll {
			if r := overlap(p.r, p.seen); !r.Empty() {
				out = append(out, r)
			}
			covered[p.Key] = true
		}
	}
	return out
}

// scrollEnd is how far a Scroll node can be wound down.
func scrollEnd(n *core.Node) float64 {
	end := 0.0
	for _, k := range n.Kids {
		if k != nil {
			end = math.Max(end, k.R.Y+k.R.H)
		}
	}
	return math.Max(0, end-n.R.H)
}

// ---- panels --------------------------------------------------------------------------------------------

// desk is core.UI with the rules of opening and closing. It has nothing of Windows in it.
type desk struct {
	core.UI
	hover     map[string]bool // panels that opened because the pointer came: they go when it leaves
	switching bool            // Alt+Tab holds the hub open
}

func (d *desk) open(panel string, byPointer bool) {
	if panel == "" {
		return
	}
	d.Hidden = false
	d.UI.Called = d.Called || (core.UI{Open: []string{panel}}).In()
	if !d.IsOpen(panel) {
		for _, p := range d.Open { // first: what they showed goes with them
			if yields(p, panel) {
				d.close(p)
			}
		}
		d.Open = append(slices.Clone(d.Open), panel)
		if takesText(panel) {
			d.Query, d.Sel = "", 0
		}
	}
	if d.hover == nil {
		d.hover = map[string]bool{}
	}
	if byPointer {
		d.hover[panel] = true
	} else {
		delete(d.hover, panel)
	}
}

// takesText: typing goes into it.
func takesText(panel string) bool { return panel == core.PanelLauncher || panel == core.PanelHub }

// yields says whether an open panel closes when another one opens. The switches and the notifications are in several of them, and
// the overview stands alone: only the other programs' icons are a part of it.
func yields(open, to string) bool {
	full := func(p string) bool {
		return p == core.PanelActions || p == core.PanelNews || p == core.PanelStatus || p == core.PanelSide
	}
	switch {
	case to == core.PanelHub:
		return true
	case open == core.PanelHub:
		return full(to) || to == core.PanelLauncher || to == core.PanelIsland
	}
	return full(open) && full(to)
}

// paged says whether one of the panels has the switches, in whose place a page stands.
func paged(open []string) bool {
	return slices.ContainsFunc(open, func(p string) bool {
		return p == core.PanelActions || p == core.PanelStatus || p == core.PanelSide || p == core.PanelHub
	})
}

// dated says whether one of them has the calendar.
func dated(open []string) bool {
	return slices.ContainsFunc(open, func(p string) bool {
		return p == core.PanelNews || p == core.PanelStatus || p == core.PanelIsland || p == core.PanelSide || p == core.PanelHub
	})
}

func (d *desk) close(panel string) {
	was := d.IsOpen(panel)
	d.Open = slices.DeleteFunc(slices.Clone(d.Open), func(p string) bool {
		return p == panel || panel == core.PanelHub && was && p == core.PanelTray // which was a part of it
	})
	delete(d.hover, panel)
	if panel == core.PanelFly {
		d.FlyApp = ""
	}
	if was && takesText(panel) {
		d.Query, d.Sel = "", 0
	}
	if !paged(d.Open) {
		d.Page = ""
	}
	if !dated(d.Open) {
		d.Month, d.Calendar = 0, false
	}
	if len(d.Open) == 0 {
		d.Query, d.Sel, d.switching = "", 0, false
	}
}

func (d *desk) closeAll() {
	for _, p := range d.Open {
		d.close(p)
	}
}

// leave closes what only the pointer held open.
func (d *desk) leave() {
	for _, p := range d.Open {
		if d.hover[p] {
			d.close(p)
		}
	}
}

func (d *desk) toggle(panel string) {
	if d.IsOpen(panel) && !d.hover[panel] {
		d.close(panel)
	} else {
		d.open(panel, false)
	}
}

// held says whether a panel is open that someone opened on purpose: that takes the keyboard, so that Esc and a
// click elsewhere close it.
func (d *desk) held() bool {
	for _, p := range d.Open {
		if !d.hover[p] {
			return true
		}
	}
	return false
}

func (d *desk) typed(r rune) {
	q := []rune(d.Query)
	switch {
	case r == '\b' && len(q) > 0:
		q = q[:len(q)-1]
	case r == 0x7F: // Ctrl+Backspace: the last word
		for len(q) > 0 && q[len(q)-1] == ' ' {
			q = q[:len(q)-1]
		}
		for len(q) > 0 && q[len(q)-1] != ' ' {
			q = q[:len(q)-1]
		}
	case r >= ' ' && len(q) < 200:
		q = append(q, r)
	default:
		return
	}
	d.Query, d.Sel = string(q), 0
}

// picks are the nodes the keyboard walks over, by Node.Pick; with windows only those that switch to a window.
func picks(all [][]place, windows bool) []place {
	var out []place
	for _, ps := range all {
		for _, p := range ps {
			if p.Node.Pick > 0 && (!windows || p.Node.Click != nil && p.Node.Click.Kind == "window") {
				out = append(out, p)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b place) int { return a.Node.Pick - b.Node.Pick })
	return out
}

// from starts the selection at the active window, so that a step goes to its neighbour. Without one (the desktop is in
// front) nothing is selected yet, and a step goes to the first window or the last.
func (d *desk) from(windows []place, active uintptr) {
	d.Sel = -1
	if len(windows) == 0 {
		d.Sel = 0
	}
	for _, p := range windows {
		if h, err := strconv.ParseUint(p.Node.Click.ID, 0, 64); err == nil && active != 0 && h == uint64(active) {
			d.Sel = p.Node.Pick - 1
			return
		}
	}
}

// step moves the selection by n places, around the end.
func (d *desk) step(ps []place, n int) {
	if len(ps) == 0 {
		return
	}
	at := slices.IndexFunc(ps, func(p place) bool { return p.Node.Pick == d.Sel+1 })
	if at < 0 && n < 0 {
		at = 0
	}
	d.Sel = ps[((at+n)%len(ps)+len(ps))%len(ps)].Node.Pick - 1
}

// row moves the selection to the nearest node in the row above (-1) or below (1).
func (d *desk) row(ps []place, dir float64) {
	at := slices.IndexFunc(ps, func(p place) bool { return p.Node.Pick == d.Sel+1 })
	if at < 0 {
		d.step(ps, int(dir))
		return
	}
	from, best, near := ps[at].r, -1, math.Inf(1)
	for i, p := range ps {
		dy := (p.r.Y + p.r.H/2 - from.Y - from.H/2) * dir
		if dy < from.H/2 {
			continue
		}
		dx := math.Abs(p.r.X + p.r.W/2 - from.X - from.W/2)
		if dist := dy*4 + dx; dist < near {
			best, near = i, dist
		}
	}
	if best >= 0 {
		d.Sel = ps[best].Node.Pick - 1
	}
}

// reveal says how far the list around a node has to be wound so that the node is in sight.
func reveal(ps []place, key string, scroll map[string]float64) (list string, y float64, move bool) {
	at := make(map[string]place, len(ps))
	for _, p := range ps {
		at[p.Key] = p
	}
	p, ok := at[key]
	if !ok {
		return "", 0, false
	}
	for up, ok := at[p.Parent]; ok; up, ok = at[up.Parent] {
		if !up.Node.Scroll {
			if up.Parent == "" {
				break
			}
			continue
		}
		y = scroll[up.Key]
		if over := up.r.Y - p.r.Y; over > 0 {
			y -= over
		} else if under := p.r.Y + p.r.H - up.r.Y - up.r.H; under > 0 {
			y += under
		} else {
			return "", 0, false
		}
		return up.Key, math.Max(0, math.Min(scrollEnd(up.Node), y)), true
	}
	return "", 0, false
}

// cropped is the part of a window's picture (w by h) that fills a tile of another shape (tw by th): all of its width and as
// much from the top as fits, there is what tells windows apart, or all of its height and the middle.
func cropped(w, h, tw, th int32) box4 {
	if tw <= 0 || th <= 0 {
		return box4{0, 0, w, h}
	}
	if high := int32(int64(w) * int64(th) / int64(tw)); high <= h {
		return box4{0, 0, w, max(1, high)}
	}
	wide := max(1, int32(int64(h)*int64(tw)/int64(th)))
	return box4{(w - wide) / 2, 0, (w-wide)/2 + wide, h}
}

// covers says whether a window, of which r shows, hides what is behind it at a place: a common one, no tool window and nothing of the desktop's.
func covers(r, place box4, ex uint32, class string) bool {
	switch class {
	case className, "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return false
	}
	const tool, through, noActivate = 0x80, 0x20, 0x08000000
	return !r.empty() && ex&(tool|through|noActivate) == 0 && r.l < place.r && place.l < r.r && r.t < place.b && place.t < r.b
}

// closes says whether an action leaves the shell: then its panels close.
func closes(a core.Action) bool {
	switch a.Kind {
	case "notice":
		return a.Arg != "dismiss" // that one goes, and the next is under the pointer
	case "app":
		return a.Arg != "close"
	case "window", "result", "recent", "ask", "settings", "hideShell", "showTaskbar", "wifiMore", "btMore", "soundMore":
		return true
	}
	return false
}

// flipped is what the hotkey makes of the shell: what can't be seen comes, over a full-screen app too, and what can be
// seen goes. hidden is that the user put it away, full that a full-screen app hides it, away that only its notch shows,
// front that a full-screen app is in front now. Put away over such an app it is hidden by that again, and so comes back
// after it.
func flipped(hidden, full, away, front bool) (nowHidden, nowFull bool) {
	if hidden || full || away {
		return false, false
	}
	return !front, front
}

// ---- full screen ---------------------------------------------------------------------------------------

// className is the class of all the shell's windows.
const className = "OrbitGlass"

type box4 struct{ l, t, r, b int32 }

// without cuts the strip bar, which lies along one edge, off mon.
func without(mon, bar box4) box4 {
	if bar.l >= mon.r || bar.r <= mon.l || bar.t >= mon.b || bar.b <= mon.t {
		return mon // on another monitor
	}
	if bar.r-bar.l >= bar.b-bar.t { // lies along the top or bottom
		if bar.t <= mon.t {
			mon.t = bar.b
		} else {
			mon.b = bar.t
		}
	} else if bar.l <= mon.l {
		mon.l = bar.r
	} else {
		mon.r = bar.l
	}
	return mon
}

const (
	wsMaximize   = 0x01000000
	wsCaption    = 0x00C00000
	wsThickFrame = 0x00040000
)

// fillsScreen says whether a window is a full-screen one: it covers the whole monitor and isn't just maximised (a
// maximised window covers it too while no taskbar takes a strip, and keeps its frame).
func fillsScreen(w, mon box4, style uint32, class string) bool {
	switch class {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Windows.UI.Core.CoreWindow", "XamlExplorerHostIslandWindow",
		"MultitaskingViewFrame", "ForegroundStaging":
		return false // the desktop, Start, Task View
	}
	if w.l > mon.l || w.t > mon.t || w.r < mon.r || w.b < mon.b {
		return false
	}
	return style&wsMaximize == 0 || style&(wsCaption|wsThickFrame) == 0
}
