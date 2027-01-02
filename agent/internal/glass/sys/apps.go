// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"

	"orbit/internal/glass/core"
)

// win is one open window as Windows has it, before it is grouped.
type win struct {
	h         uintptr
	title     string
	minimized bool
	topmost   bool   // always on top: it stands before the active window in Windows' list
	id        string // AppUserModelID, else the exe's path
	exe       string
}

// pin is one app on the user's taskbar.
type pin struct {
	id, name string
	exe      string
	link     string // the .lnk, what a click starts
}

// face is what a window says about itself that decides whether it is an app's window.
type face struct {
	class, title               string
	visible, cloaked           bool
	tool, app, noActivate      bool // WS_EX_TOOLWINDOW, WS_EX_APPWINDOW, WS_EX_NOACTIVATE
	topmost                    bool // WS_EX_TOPMOST
	owned, ownerShown, deleted bool // it has an owner, that one is visible; the taskbar was told to drop it
}

// shellClasses are windows of Windows' own shell and of this one. They have no tool style on every version.
// Shell_SystemDialogProxy is left out on purpose: it stands for a question of Windows (the firewall's, say) and asks for a
// taskbar button, so it gets one here too, although the window itself is 0x0 pixels.
var shellClasses = map[string]bool{
	"Progman": true, "WorkerW": true, "Shell_TrayWnd": true, "Shell_SecondaryTrayWnd": true,
	"NotifyIconOverflowWindow": true, "Windows.UI.Core.CoreWindow": true, "XamlExplorerHostIslandWindow": true,
	"TopLevelWindowForOverflowXamlIsland": true, "MultitaskingViewFrame": true, "TaskSwitcherWnd": true,
	"ForegroundStaging": true, "Windows.Internal.Shell.TabProxyWindow": true, "OrbitGlass": true,
}

// listed says whether Alt+Tab and the taskbar would show the window.
func listed(f face) bool {
	switch {
	case !f.visible, f.cloaked, f.deleted, shellClasses[f.class]:
		return false
	case f.app: // it asks for a taskbar button, whatever else it is
		return f.title != ""
	case f.tool, f.noActivate, f.title == "":
		return false
	}
	return !f.owned || !f.ownerShown
}

// ranks remembers in which order apps first appeared, so a dock icon keeps its place while windows come to the front.
type ranks struct {
	n    int
	rank map[string]int
}

func (r *ranks) of(id string) int {
	if r.rank == nil {
		r.rank = map[string]int{}
	}
	k, ok := r.rank[id]
	if !ok {
		r.n++
		k = r.n
		r.rank[id] = k
	}
	return k
}

// keep forgets the apps that are gone: one that is started again goes to the end, as on the taskbar.
func (r *ranks) keep(running map[string]bool) {
	for id := range r.rank {
		if !running[id] {
			delete(r.rank, id)
		}
	}
}

// recency remembers in which order windows were active.
type recency struct {
	n  int
	at map[uintptr]int
}

// sort puts the windows in Alt+Tab's order: the active one, then those that were active before it, latest first.
// Windows' own list can't be taken as it is: what is always on top stands before the active window there, used or not.
// It decides only among those that weren't active yet, and there the ones always on top come last. Minimized windows go
// to the end.
func (r *recency) sort(wins []win, active uintptr) []win {
	if r.at == nil {
		r.at = map[uintptr]int{}
	}
	open := make(map[uintptr]bool, len(wins))
	for _, w := range wins {
		open[w.h] = true
	}
	for h := range r.at {
		if !open[h] { // the number may be another window's next
			delete(r.at, h)
		}
	}
	if open[active] {
		r.touch(active)
	}
	last := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	out := slices.Clone(wins)
	slices.SortStableFunc(out, func(a, b win) int {
		return cmp.Or(last(a.minimized)-last(b.minimized), r.at[b.h]-r.at[a.h], last(a.topmost)-last(b.topmost))
	})
	return out
}

// touch says that a window comes to the front now.
func (r *recency) touch(h uintptr) {
	if r.at == nil {
		r.at = map[uintptr]int{}
	}
	r.n++
	r.at[h] = r.n
}

// group makes the dock's apps and the window list. wins come in Alt+Tab's order (recency), and so does the list.
// The apps are the pins in their order, then the others in the order they were started. Names and icons are added by
// the caller.
func group(wins []win, pins []pin, active uintptr, flashing map[uintptr]bool, order *ranks) ([]core.App, []core.Window) {
	byID, byExe := map[string]int{}, map[string]int{}
	apps := make([]core.App, 0, len(pins)+4)
	for _, p := range pins {
		k := strings.ToLower(p.id)
		if _, dup := byID[k]; dup {
			continue
		}
		byID[k] = len(apps)
		if e := strings.ToLower(p.exe); e != "" {
			if _, dup := byExe[e]; dup {
				byExe[e] = -1 // two pins of one exe (browser profiles): only the id can tell
			} else {
				byExe[e] = len(apps)
			}
		}
		apps = append(apps, core.App{ID: p.id, Name: p.name, Pinned: true})
	}
	npins := len(apps)
	list := make([]core.Window, 0, len(wins))
	running := map[string]bool{}
	for _, w := range wins {
		k := strings.ToLower(w.id)
		i, ok := byID[k]
		if !ok {
			// A pin made before the app had an AppUserModelID, or one whose id is just its exe.
			if j, hit := byExe[strings.ToLower(w.exe)]; hit && j >= 0 && (w.id == "" || strings.EqualFold(w.id, w.exe) || plainID(pins, apps[j].ID)) {
				i, ok = j, true
			}
		}
		if !ok {
			i = len(apps)
			byID[k] = i
			apps = append(apps, core.App{ID: w.id})
		}
		a := &apps[i]
		a.Running = true
		a.Windows++
		if w.h == active {
			a.Active = true
		} else if flashing[w.h] { // no Badge: a number on an icon reads as so many unread messages
			a.Flash = true
		}
		if i >= npins {
			running[a.ID] = true
		}
		list = append(list, core.Window{HWND: w.h, App: a.ID, Title: w.title, Minimized: w.minimized})
	}
	order.keep(running)
	// New ones are ranked back to front: the app started last is the one in front.
	for i := len(apps) - 1; i >= npins; i-- {
		order.of(apps[i].ID)
	}
	rest := apps[npins:]
	sort.SliceStable(rest, func(i, j int) bool { return order.of(rest[i].ID) < order.of(rest[j].ID) })
	return apps, list
}

// plainID says whether the pin's id is only its exe: the link names no AppUserModelID.
func plainID(pins []pin, id string) bool {
	for _, p := range pins {
		if p.id == id {
			return strings.EqualFold(p.id, p.exe)
		}
	}
	return false
}

// sortPins puts the pins in the taskbar's order. The folder has none; Explorer keeps it in a binary value that holds
// the links' file names one after the other. Links that aren't in there go last, by name.
func sortPins(pins []pin, blob []byte) {
	at := make(map[string]int, len(pins))
	for _, p := range pins {
		at[p.link] = wideIndex(blob, base(p.link))
	}
	sort.SliceStable(pins, func(i, j int) bool {
		a, b := at[pins[i].link], at[pins[j].link]
		if (a < 0) != (b < 0) {
			return a >= 0
		}
		if a != b {
			return a < b
		}
		return strings.ToLower(pins[i].name) < strings.ToLower(pins[j].name)
	})
}

// wideIndex finds s as UTF-16 in blob, as a whole name (a zero follows); -1 when it isn't there.
func wideIndex(blob []byte, s string) int {
	if s == "" {
		return -1
	}
	pat := make([]byte, 0, len(s)*2+2)
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		pat = append(pat, byte(u), byte(u>>8))
	}
	// "Edge.lnk" is also the end of "Microsoft Edge.lnk": what stands before must not be a letter of the name.
	for from := 0; ; {
		i := strings.Index(string(blob[from:]), string(pat))
		if i < 0 {
			return -1
		}
		i += from
		if i < 2 || blob[i-1] != 0 || blob[i-2] < 0x20 {
			return i
		}
		from = i + 2
	}
}

// base is the last part of a Windows path; filepath.Base knows only the system it runs on.
func base(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// parent is the folder a file is in, by its own name.
func parent(p string) string {
	i := strings.LastIndexAny(p, `\/`)
	if i <= 0 {
		return ""
	}
	return base(p[:i])
}

func ext(p string) string {
	b := base(p)
	if i := strings.LastIndexByte(b, '.'); i >= 0 {
		return strings.ToLower(b[i+1:])
	}
	return ""
}
