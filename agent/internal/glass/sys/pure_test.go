// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"orbit/internal/glass/core"
)

func TestListed(t *testing.T) {
	ok := face{class: "Notepad", title: "a.txt", visible: true}
	with := func(f func(*face)) face { x := ok; f(&x); return x }
	for _, c := range []struct {
		name string
		f    face
		want bool
	}{
		{"ordinary", ok, true},
		{"hidden", with(func(f *face) { f.visible = false }), false},
		{"cloaked", with(func(f *face) { f.cloaked = true }), false},
		{"tool window", with(func(f *face) { f.tool = true }), false},
		{"tool window that wants a button", with(func(f *face) { f.tool, f.app = true, true }), true},
		{"cloaked one that wants a button", with(func(f *face) { f.cloaked, f.app = true, true }), false},
		{"never active", with(func(f *face) { f.noActivate = true }), false},
		{"no title", with(func(f *face) { f.title = "" }), false},
		{"dialog of a visible window", with(func(f *face) { f.owned, f.ownerShown = true, true }), false},
		{"owner is hidden", with(func(f *face) { f.owned = true }), true},
		{"taken off the taskbar", with(func(f *face) { f.deleted = true }), false},
		{"the desktop", with(func(f *face) { f.class = "Progman" }), false},
		{"the taskbar", with(func(f *face) { f.class = "Shell_TrayWnd" }), false},
		{"a question of Windows", with(func(f *face) { f.class, f.app = "Shell_SystemDialogProxy", true }), true},
		{"the shell itself", with(func(f *face) { f.class, f.app = "OrbitGlass", true }), false},
	} {
		if got := listed(c.f); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func ids(apps []core.App) string {
	var s []string
	for _, a := range apps {
		s = append(s, a.ID)
	}
	return strings.Join(s, " ")
}

func TestGroup(t *testing.T) {
	pins := []pin{
		{id: "Files", name: "Files", exe: `C:\Windows\explorer.exe`},
		{id: "Chrome", name: "Browser", exe: `C:\chrome.exe`},
		{id: `C:\tool.exe`, name: "Tool", exe: `C:\tool.exe`},
	}
	wins := []win{
		{h: 1, title: "page", id: "chrome", exe: `C:\chrome.exe`},                  // the id in another case
		{h: 2, title: "web app", id: "Chrome._crx_x", exe: `C:\chrome.exe`},        // the same exe, an app of its own
		{h: 3, title: "t", id: "Vendor.Tool", exe: `c:\TOOL.exe`, minimized: true}, // pinned by its exe
		{h: 4, title: "more", id: "Chrome", exe: `C:\chrome.exe`},                  //
		{h: 5, title: "edit", id: `C:\edit.exe`, exe: `C:\edit.exe`},               //
	}
	var order ranks
	apps, list := group(wins, pins, 4, map[uintptr]bool{1: true, 4: true, 5: true}, &order)
	if got := ids(apps); got != `Files Chrome C:\tool.exe C:\edit.exe Chrome._crx_x` {
		t.Fatalf("order: %s", got)
	}
	files, chrome, tool, edit := apps[0], apps[1], apps[2], apps[3]
	if files.Running || !files.Pinned || files.Name != "Files" {
		t.Errorf("files %+v", files)
	}
	if !chrome.Running || !chrome.Active || chrome.Windows != 2 || !chrome.Flash || chrome.Badge != 0 {
		t.Errorf("chrome %+v: want 2 windows, active, and the mark without a number for the one that isn't in front", chrome)
	}
	if tool.Windows != 1 || !tool.Pinned || !edit.Flash || edit.Badge != 0 || edit.Pinned {
		t.Errorf("tool %+v edit %+v", tool, edit)
	}
	want := []core.Window{{HWND: 1, App: "Chrome", Title: "page"}, {HWND: 2, App: "Chrome._crx_x", Title: "web app"},
		{HWND: 3, App: `C:\tool.exe`, Title: "t", Minimized: true}, {HWND: 4, App: "Chrome", Title: "more"}, {HWND: 5, App: `C:\edit.exe`, Title: "edit"}}
	if !slices.Equal(list, want) {
		t.Errorf("windows %+v", list)
	}
}

func TestNextWindow(t *testing.T) {
	w := func(h uintptr) core.Window { return core.Window{HWND: h} }
	away := func(h uintptr) core.Window { return core.Window{HWND: h, Minimized: true} }
	at := map[uintptr]int{1: 5, 2: 9, 3: 2} // 4 and 5 were never in front
	for _, c := range []struct {
		name   string
		open   []core.Window
		active uintptr
		want   uintptr
	}{
		{"none", nil, 7, 0},
		{"one", []core.Window{w(1)}, 7, 1},
		{"another app is in front: the last used", []core.Window{w(2), w(1), w(3)}, 7, 2},
		{"nothing is in front", []core.Window{w(2), w(1), w(3)}, 0, 2},
		{"the list is older than the last click", []core.Window{w(1), w(3), w(2)}, 7, 2},
		{"never used: as Windows stacks them", []core.Window{w(5), w(4)}, 7, 5},
		{"in front: the one unused for longest", []core.Window{w(2), w(1), w(3)}, 2, 3},
		{"in front, and one was never used", []core.Window{w(2), w(1), w(4), w(5)}, 2, 5},
		{"in front: also one that was put away", []core.Window{w(2), w(1), away(3)}, 2, 3},
		{"what was put away comes last", []core.Window{w(1), w(3), away(2)}, 7, 1},
		{"all were put away: the last used", []core.Window{away(3), away(2), away(1)}, 7, 2},
		{"Windows still calls the one put away active", []core.Window{w(1), away(2)}, 2, 1},
	} {
		if got := nextWindow(c.open, at, c.active); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestGroupKeepsPlaces(t *testing.T) {
	var order ranks
	w := func(ids ...string) (out []win) {
		for i, id := range ids {
			out = append(out, win{h: uintptr(i + 1), id: id, title: id})
		}
		return out
	}
	for _, c := range []struct{ front, want string }{
		{"b a", "a b"},     // b was started last, it is in front
		{"a b", "a b"},     // a comes to the front, nothing moves
		{"c a b", "a b c"}, // a new one goes to the end
		{"c b", "b c"},     // a is closed
		{"a c b", "b c a"}, // and started again
	} {
		apps, _ := group(w(strings.Fields(c.front)...), nil, 1, nil, &order)
		if got := ids(apps); got != c.want {
			t.Errorf("%s: %s, want %s", c.front, got, c.want)
		}
	}
}

// The list is Alt+Tab's order, not Windows' stacking: an always-on-top window stands before the active one there.
func TestRecency(t *testing.T) {
	var r recency
	top := map[uintptr]bool{3: true}
	for _, c := range []struct {
		stack  []uintptr // front to back
		active uintptr
		want   []uintptr
	}{
		{[]uintptr{3, 1, 2, 4}, 1, []uintptr{1, 2, 4, 3}}, // at the start only the stacking is known
		{[]uintptr{3, 2, 1, 4}, 2, []uintptr{2, 1, 4, 3}},
		{[]uintptr{3, 2, 1, 4}, 3, []uintptr{3, 2, 1, 4}}, // the one on top is used
		{[]uintptr{3, 1, 2, 4}, 1, []uintptr{1, 3, 2, 4}},
		{[]uintptr{3, 1, 2, 4}, 0, []uintptr{1, 3, 2, 4}}, // the desktop is in front
		{[]uintptr{3, 5, 1, 4}, 1, []uintptr{1, 3, 5, 4}}, // 2 closed, 5 opened behind
		{[]uintptr{3, 5, 1, 2}, 5, []uintptr{5, 1, 3, 2}}, // 2 is another window now
	} {
		var wins []win
		for _, h := range c.stack {
			wins = append(wins, win{h: h, topmost: top[h]})
		}
		var got []uintptr
		for _, w := range r.sort(wins, c.active) {
			got = append(got, w.h)
		}
		if !slices.Equal(got, c.want) || wins[0].h != c.stack[0] {
			t.Errorf("%v with %d active: %v, want %v", c.stack, c.active, got, c.want)
		}
	}
	got := r.sort([]win{{h: 1, minimized: true}, {h: 5}, {h: 2}}, 5)
	if got[0].h != 5 || got[1].h != 2 || got[2].h != 1 {
		t.Errorf("minimized ones go last: %v", got)
	}
}

func TestGroupSharedExe(t *testing.T) {
	pins := []pin{{id: "Chrome.A", exe: `C:\chrome.exe`}, {id: "Chrome.B", exe: `C:\chrome.exe`}, {id: "chrome.a"}}
	apps, _ := group([]win{{h: 1, id: "Chrome.B", exe: `C:\chrome.exe`, title: "x"}, {h: 2, id: `C:\chrome.exe`, exe: `C:\chrome.exe`, title: "y"}}, pins, 0, nil, &ranks{})
	if got := ids(apps); got != `Chrome.A Chrome.B C:\chrome.exe` || !apps[1].Running || apps[0].Running {
		t.Errorf("%s %+v", got, apps)
	}
}

func TestSortPins(t *testing.T) {
	var blob []byte
	for _, s := range []string{"x", "Microsoft Edge.lnk", "Zed.lnk", "Edge.lnk"} {
		blob = append(blob, 0x14, 0x00, 0x1f, 0x00)
		for _, u := range append(utf16.Encode([]rune(s)), 0) {
			blob = append(blob, byte(u), byte(u>>8))
		}
	}
	pins := []pin{{name: "b"}, {name: "A"}, {name: "Edge"}, {name: "Zed"}, {name: "Microsoft Edge"}}
	for i := range pins {
		pins[i].link = `C:\pins\` + pins[i].name + ".lnk"
	}
	sortPins(pins, blob)
	var got []string
	for _, p := range pins {
		got = append(got, p.name)
	}
	if s := strings.Join(got, ","); s != "Microsoft Edge,Zed,Edge,A,b" {
		t.Error(s)
	}
	sortPins(pins, nil) // no order known: by name
	if pins[0].name != "A" || pins[4].name != "Zed" {
		t.Errorf("%+v", pins)
	}
}

func index(names ...string) (out []entry) {
	for _, n := range names {
		out = append(out, newEntry("id:"+n, n))
	}
	return out
}

func TestSearch(t *testing.T) {
	x := index("Visual Studio Code", "Codex", "Code", "Barcode Reader", "PowerPoint", "Paint", "Notepad", "Zed", "Settings", "Ümlaut Editor", "Calculator")
	names := func(q string) string {
		var s []string
		for _, r := range search(x, q, nil) {
			s = append(s, r.Title)
		}
		return strings.Join(s, ",")
	}
	for q, want := range map[string]string{
		"code":      "Code,Codex,Visual Studio Code,Barcode Reader", // whole, start, word start, inside
		" CODE ":    "Code,Codex,Visual Studio Code,Barcode Reader",
		"vsc":       "Visual Studio Code", // first letters
		"point":     "PowerPoint",         // a capital starts a word
		"pp":        "PowerPoint",
		"ntpd":      "Notepad", // letters in order
		"clclt":     "Calculator",
		"ü":         "Ümlaut Editor",
		"":          "",
		"   ":       "",
		"qqq":       "",
		"notepadxy": "",
	} {
		if got := names(q); got != want {
			t.Errorf("%q: %s, want %s", q, got, want)
		}
	}
	if r := search(index("Zeta One", "Zeta Two"), "zeta", func(id string) bool { return id == "id:Zeta Two" }); r[0].Title != "Zeta Two" {
		t.Errorf("the app on the dock comes first: %+v", r)
	}
	if r := search(x, "code", nil)[0]; r.ID != "id:Code" || !core.HasIcon(r.Icon) || r.Line == "" {
		t.Errorf("%+v", r)
	}
}

func bigIndex() []entry {
	var many []string
	for i := range 2000 {
		many = append(many, fmt.Sprintf("Some Application Suite %d Professional Edition", i))
	}
	return index(many...)
}

func TestSearchLimits(t *testing.T) {
	x := bigIndex()
	if n := len(search(x, "s", nil)); n != maxResults {
		t.Errorf("%d results", n)
	}
	for _, q := range []string{"s", "suite 1999", "sapen", "zzzz"} {
		best := time.Hour
		for range 5 { // the fastest: the machine may be busy with something else
			at := time.Now()
			search(x, q, nil)
			best = min(best, time.Since(at))
		}
		if best > 10*time.Millisecond {
			t.Errorf("%q took %v", q, best)
		}
	}
}

func TestStartApp(t *testing.T) {
	for _, c := range []struct {
		name, id string
		want     bool
	}{{"Zed", "dev.zed.Zed", true}, {"Uninstall Zed", "x", false}, {"Zed on the web", "https://zed.dev", false},
		{"Manual", `{6D8}\zed\manual.pdf`, false}, {"Installer Studio", "a.b", true}} {
		if got := startApp(c.name, c.id); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestHoldBack(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	for _, c := range []struct{ last, now, want int }{{0, 0, 100}, {0, 60, 40}, {90, 100, 90}, {290, 295, 5}, {290, 400, 0}} {
		if got := holdBack(t0, at(c.last), at(c.now), 100*time.Millisecond, 300*time.Millisecond); got != time.Duration(c.want)*time.Millisecond {
			t.Errorf("last %d now %d: %v, want %d ms", c.last, c.now, got, c.want)
		}
	}
}

func TestFollow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stop, kick := make(chan struct{}), make(chan struct{}, 1)
		start := time.Now()
		var reads []time.Duration
		done := make(chan struct{})
		go func() {
			follow(stop, kick, 100*time.Millisecond, 300*time.Millisecond, func() { reads = append(reads, time.Since(start)) })
			close(done)
		}()
		poke := func() {
			select {
			case kick <- struct{}{}:
			default:
			}
		}
		poke() // the first at once
		time.Sleep(time.Second)
		for range 3 { // a burst: once, 100 ms after its last
			poke()
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(850 * time.Millisecond) // 2 s
		for range 100 {                    // a flood of 5 s: every 300 ms, not never
			poke()
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(reads) < 3 || reads[0] != 0 || reads[1] != 1200*time.Millisecond {
			t.Fatalf("%v", reads)
		}
		if n := len(reads) - 2; n < 13 || n > 18 {
			t.Errorf("%d reads in the flood: %v", n, reads)
		}
		poke()
		synctest.Wait()
		close(stop) // while it holds one back
		<-done
	})
}

func TestEcho(t *testing.T) {
	var e echo
	read := func(length, writes int) bool {
		e.begin()
		for range writes {
			if e.wrote(1) {
				t.Error("a write during a listing is no news yet")
			}
		}
		return e.end(length)
	}
	if !e.wrote(1) {
		t.Error("a write while nothing reads is news")
	}
	for i, c := range []struct {
		length, writes int
		again          bool
	}{
		{25, 60, true},  // unknown how many are the listing's own
		{25, 39, false}, // fewer than before: nothing came in between
		{25, 39, false},
		{25, 40, false}, // one more is nothing
		{25, 43, true},  // a new one came meanwhile
		{26, 40, true},
		{26, 40, false},
		{0, 0, false}, // nothing written, nothing to doubt
	} {
		if got := read(c.length, c.writes); got != c.again {
			t.Errorf("%d: %d writes for %d: again %v", i, c.writes, c.length, got)
		}
	}
	n := 0
	for i := 50; i < 100 && read(i, 2*i); i++ { // it never settles
		n++
	}
	if n > maxAgain {
		t.Errorf("read %d times in a row", n)
	}
}

// The writes of a listing are reported long after it: they are waited for, but not for ever.
func TestEchoSettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var e echo
		took := func(writes int) time.Duration {
			from := time.Now()
			e.begin()
			go func() {
				for range writes {
					time.Sleep(100 * time.Millisecond)
					e.wrote(1)
				}
			}()
			e.settle(nil)
			return time.Since(from)
		}
		if d := took(0); d != echoQuiet {
			t.Errorf("without a write %v", d)
		}
		if d := took(8); d != 800*time.Millisecond+echoQuiet {
			t.Errorf("after 8 writes %v", d)
		}
		if d := took(100); d < echoMost || d > echoMost+echoQuiet {
			t.Errorf("writes without end: %v", d)
		}
		halt := make(chan struct{})
		close(halt)
		from := time.Now()
		e.begin()
		if e.settle(halt); time.Since(from) != 0 {
			t.Error("it waits though the shell ends")
		}
		time.Sleep(20 * time.Second)
	})
}

func TestLatest(t *testing.T) {
	var l latest
	var wrote []float64
	first, goOn := make(chan struct{}), make(chan struct{})
	boom := errors.New("boom")
	end := make(chan error)
	go func() {
		end <- l.put(0.1, func(v float64) error {
			if wrote = append(wrote, v); len(wrote) == 1 {
				close(first)
				<-goOn
				return nil
			}
			return boom
		})
	}()
	<-first
	for _, v := range []float64{0.2, 0.3, 0.4} { // the drag goes on meanwhile
		if err := l.put(v, func(float64) error { t.Error("a second writer"); return nil }); err != nil {
			t.Error(err)
		}
	}
	close(goOn)
	if err := <-end; err != boom {
		t.Errorf("the last write's error is lost: %v", err)
	}
	if !slices.Equal(wrote, []float64{0.1, 0.4}) {
		t.Errorf("wrote %v", wrote)
	}
}

func TestSwitches(t *testing.T) {
	get := func(f facts) map[string]core.Switch {
		m := map[string]core.Switch{}
		for _, s := range switches(&f) {
			if !core.HasIcon(s.Icon) || s.Label == "" || s.Line == "" || switchOrder[s.ID] == 0 {
				t.Errorf("%+v", s)
			}
			m[s.ID] = s
		}
		return m
	}
	none := get(facts{})
	for _, id := range []string{"wifi", "bluetooth", "focus", "airplane", "mic"} {
		if !none[id].Missing || none[id].On {
			t.Errorf("%s isn't here: %+v", id, none[id])
		}
	}
	if len(none) != 13 || none["shot"].Missing || none["lock"].Opens || !none["night"].Opens || !none["cast"].Opens || !none["airplane"].Opens {
		t.Errorf("%+v", none)
	}
	on := radio{present: true, on: true}
	all := get(facts{wifi: on, bt: on, btNames: []string{"Buds", "Mouse", "Keys"}, focusOK: true, focus: true, micOK: true, mic: true,
		net: core.Net{Kind: "wifi", Name: "Home"}, busy: map[string]bool{"focus": true}})
	if w := all["wifi"]; w.Line != "Home" || !w.On || w.Missing {
		t.Errorf("%+v", w)
	}
	if b := all["bluetooth"]; b.Line != "Buds, Mouse" || !b.On {
		t.Errorf("%+v", b)
	}
	if f, m := all["focus"], all["mic"]; !f.On || !f.Busy || !m.On || m.Line != "Muted" || m.Busy {
		t.Errorf("%+v %+v", f, m)
	}
	off := get(facts{wifi: radio{present: true, blocked: true}, bt: radio{present: true}, net: core.Net{Kind: "ethernet", Name: "Ethernet"}})
	if !off["wifi"].Missing || off["bluetooth"].Missing || off["bluetooth"].On || off["bluetooth"].Line != "Off" {
		t.Errorf("%+v", off)
	}
}

func TestMerge(t *testing.T) {
	have := []core.Switch{{ID: "coding"}, {ID: "extra"}, {ID: "mic", Label: "the host's"}}
	out := mergeSwitches(have, switches(&facts{}))
	var got []string
	for _, s := range out {
		got = append(got, s.ID)
		if s.ID == "mic" && s.Label != "the host's" {
			t.Error("the host's switch was replaced")
		}
	}
	if s := strings.Join(got, " "); s != "wifi bluetooth focus coding airplane night energy hotspot project cast accessibility shot mic lock extra" {
		t.Error(s)
	}
	at := time.Unix(1000, 0)
	hosts := []core.Notice{{ID: "o1", At: at.Add(3)}, {ID: "o2", At: at.Add(1)}}
	n := mergeNotices(hosts, []core.Notice{{ID: "w1", At: at.Add(4)}, {ID: "w2", At: at.Add(2)}})
	if n[0].ID+n[1].ID+n[2].ID+n[3].ID != "w1o1w2o2" || hosts[0].ID != "o1" {
		t.Errorf("%+v", n)
	}
	if mergeNotices(nil, nil) != nil {
		t.Error("nothing is nil")
	}
}

func TestNotices(t *testing.T) {
	at := time.Unix(1000, 0)
	icon := &core.Image{Key: "k"}
	in := []note{
		{id: 1, app: "Chat", appName: "Chat", texts: []string{" Priya ", "Hello", "there"}, at: at},
		{id: 2, app: "ORBIT", texts: []string{"ours"}, at: at.Add(1)},
		{id: 3, app: "Mail", texts: []string{strings.Repeat("ä", 5000), strings.Repeat("b", 5000)}, at: at.Add(2)},
		{id: 4, at: at.Add(3)},
	}
	out := notices(in, "Orbit", func(id string) (string, *core.Image) { return id + " app", icon })
	if len(out) != 3 || out[0].ID != "win:4" || out[2].ID != "win:1" {
		t.Fatalf("%+v", out)
	}
	if n := out[2]; n.Title != "Priya" || n.Text != "Hello\nthere" || n.App != "Chat" || n.Icon != icon || n.Source != "windows" {
		t.Errorf("%+v", n)
	}
	if n := out[1]; n.App != "Mail app" || len([]rune(n.Title)) != maxTitle+1 || len([]rune(n.Text)) != maxText+1 {
		t.Errorf("app %q, %d and %d long", n.App, len(n.Title), len(n.Text))
	}
	var many []note
	for i := range 80 {
		many = append(many, note{id: uint32(i), at: at.Add(time.Duration(i))})
	}
	if out := notices(many, "", nil); len(out) != maxNotices || out[0].ID != "win:79" {
		t.Errorf("%d, first %s", len(out), out[0].ID)
	}
}

func TestRecentLines(t *testing.T) {
	now := time.Unix(1e6, 0)
	r := recentLines([]recentFile{
		{link: `C:\r\a.lnk`, target: `C:\Users\me\Notes\plan.md`, at: now.Add(-5 * time.Minute)},
		{link: "b", target: `C:\Pictures\x.PNG`, at: now.Add(-90 * time.Minute)},
		{link: "c", target: `C:\src`, folder: true, at: now.Add(-30 * time.Hour)},
		{link: "d", target: `C:\src\deck.go`, at: now.Add(-80 * time.Hour)},
	}, now)
	want := []core.Recent{{ID: `recent:C:\r\a.lnk`, Icon: "note", Title: "plan.md", Line: "Notes · 5 min ago"},
		{ID: "recent:b", Icon: "image", Title: "x.PNG", Line: "Pictures · 1 h ago"},
		{ID: "recent:c", Icon: "folder", Title: "src", Line: "C: · yesterday"},
		{ID: "recent:d", Icon: "code", Title: "deck.go", Line: "src · 3 days ago"}}
	if !slices.Equal(r, want) {
		t.Errorf("%+v", r)
	}
	for _, f := range []string{"a.mp3", "a.mkv", "a.ps1", "a.eml", "a", ""} {
		if i := fileIcon(recentFile{target: f}); !core.HasIcon(i) {
			t.Errorf("%q: no icon %q", f, i)
		}
	}
}

func TestBars(t *testing.T) {
	for s, want := range map[int]int{0: 1, 1: 1, 25: 1, 26: 2, 60: 3, 76: 4, 100: 4, 200: 4} {
		if got := bars(s); got != want {
			t.Errorf("%d: %d, want %d", s, got, want)
		}
	}
}

func TestPanel(t *testing.T) {
	steps := []byte{10, 20, 40, 60, 100}
	for level, want := range map[float64]byte{0: 10, 0.05: 10, 0.1: 20, 0.5: 60, 0.7: 60, 1: 100} {
		if got := panelStep(steps, level); got != want {
			t.Errorf("%v: %d, want %d", level, got, want)
		}
	}
	for cur, want := range map[byte]float64{10: 0, 55: 0.5, 100: 1, 0: 0, 200: 1} {
		if got := panelLevel(steps, cur); got != want {
			t.Errorf("%d: %v, want %v", cur, got, want)
		}
	}
	if panelLevel([]byte{5}, 5) != 1 || panelStep([]byte{5}, 0.3) != 5 {
		t.Error("a panel with one step")
	}
}
