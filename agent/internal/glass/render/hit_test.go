// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"math"
	"strconv"
	"testing"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

func box2(x, y, w, h float64) core.Rect { return core.Rect{X: x, Y: y, W: w, H: h} }

func placesOf(s core.Surface, scroll map[string]float64) []place {
	return layout(s, core.Flatten(s.Root), scroll)
}

func testPanel() core.Surface {
	click := func(kind, id string) *core.Action { return &core.Action{Kind: kind, ID: id} }
	return core.Surface{ID: "p", R: box2(100, 50, 400, 300), Root: &core.Node{ID: "root", R: box2(0, 0, 400, 300), Kids: []*core.Node{
		{ID: "a", Mat: core.Glass, R: box2(0, 0, 180, 100), Kids: []*core.Node{
			{ID: "a1", R: box2(10, 10, 50, 50), Click: click("app", "1"), Pick: 1, Kids: []*core.Node{{ID: "icon", R: box2(0, 0, 50, 50)}}},
			{ID: "a2", R: box2(100, 10, 50, 50), Click: click("window", "2"), Pick: 2},
		}},
		{ID: "list", R: box2(200, 0, 200, 100), Scroll: true, Kids: []*core.Node{
			{ID: "r1", R: box2(0, 0, 200, 60), Click: click("notice", "1"), Pick: 4},
			{ID: "r2", R: box2(0, 60, 200, 60), Click: click("notice", "2"), Pick: 5},
			{ID: "r3", R: box2(0, 120, 200, 60), Click: click("window", "3"), Pick: 6},
		}},
		{ID: "b", Mat: core.Glass, R: box2(0, 200, 180, 100), Kids: []*core.Node{{ID: "b1", R: box2(110, 10, 50, 50), Toggle: "status", Pick: 3}}},
	}}}
}

func TestHit(t *testing.T) {
	s := testPanel()
	at := func(ps []place, x, y float64) string {
		if i := hit(ps, core.Point{X: x, Y: y}); i >= 0 {
			return ps[i].Key
		}
		return ""
	}
	ps := placesOf(s, nil)
	for _, c := range []struct {
		x, y float64
		want string
	}{{120, 70, "a1"}, {165, 70, ""}, {210, 70, "a2"}, {310, 60, "r1"}, {310, 140, "r2"}, {310, 155, ""}, {215, 265, "b1"}, {120, 265, ""}, {0, 0, ""}} {
		if got := at(ps, c.x, c.y); got != c.want {
			t.Errorf("%v,%v hits %q, want %q", c.x, c.y, got, c.want)
		}
	}
	ps = placesOf(s, map[string]float64{"list": 80})
	if got := at(ps, 310, 60); got != "r2" {
		t.Errorf("wound down: %q", got)
	}
	if got := at(ps, 310, 100); got != "r3" {
		t.Errorf("wound down: %q", got)
	}
	if e := scrollEnd(s.Root.Kids[1]); e != 80 {
		t.Errorf("ends at %v", e)
	}
	if e := scrollEnd(&core.Node{R: box2(0, 0, 10, 10)}); e != 0 {
		t.Errorf("an empty list ends at %v", e)
	}
}

func TestSolid(t *testing.T) {
	// The gap between the two glasses belongs to the windows behind.
	rs := solid(placesOf(testPanel(), nil))
	want := []core.Rect{box2(100, 50, 180, 100), box2(300, 50, 200, 100), box2(100, 250, 180, 100)}
	if len(rs) != len(want) {
		t.Fatalf("%v", rs)
	}
	for i := range want {
		if rs[i] != want[i] {
			t.Errorf("%v, want %v", rs[i], want[i])
		}
	}
}

func TestPanels(t *testing.T) {
	var d desk
	d.toggle("launcher")
	d.toggle("status")
	d.typed('a')
	d.typed('b')
	d.typed('\b')
	if !d.IsOpen("launcher") || !d.IsOpen("status") || !d.held() || d.Query != "a" {
		t.Errorf("%+v", d.UI)
	}
	d.toggle("launcher")
	if d.IsOpen("launcher") || d.Query != "" { // the text goes with what it was typed into
		t.Errorf("%+v", d.UI)
	}
	d.closeAll()
	if len(d.Open) != 0 || d.Query != "" {
		t.Errorf("%+v", d.UI)
	}

	d.open("dock", true)
	if d.held() {
		t.Error("the pointer alone took the keyboard")
	}
	d.toggle("dock") // a click on it keeps it
	if !d.IsOpen("dock") || !d.held() {
		t.Error("a click closed what the pointer opened")
	}
	d.open("fly", true)
	d.FlyApp = "x"
	d.leave()
	if !d.IsOpen("dock") || d.IsOpen("fly") || d.FlyApp != "" {
		t.Errorf("%+v", d.UI)
	}
	d.Hidden = true
	d.open("launcher", false)
	if d.Hidden {
		t.Error("asked for a panel, still hidden")
	}
	d.open("", false)
	was := d.Open
	d.close("dock")
	if len(was) != 2 { // a scene may still hold the old list
		t.Error("the list given out changed")
	}
	d.Query = "two words"
	if d.typed(0x7F); d.Query != "two " {
		t.Errorf("%q", d.Query)
	}
}

func TestSelection(t *testing.T) {
	all := [][]place{placesOf(testPanel(), nil)}
	ps := picks(all, false)
	if len(ps) != 6 || ps[2].Key != "b1" {
		t.Fatalf("%d picks", len(ps))
	}
	var d desk
	seq := func(f func(), want int) {
		t.Helper()
		if f(); d.Sel != want {
			t.Errorf("selection %d, want %d", d.Sel, want)
		}
	}
	seq(func() { d.step(ps, 1) }, 1)
	seq(func() { d.step(ps, -1) }, 0)
	seq(func() { d.step(ps, -1) }, 5)
	seq(func() { d.step(ps, 1) }, 0)
	seq(func() { d.step(nil, 1) }, 0)
	d.Sel = 1
	seq(func() { d.row(ps, 1) }, 4) // a2 to r2, the next row
	seq(func() { d.row(ps, 1) }, 5)
	seq(func() { d.row(ps, -1) }, 4)
	win := picks(all, true)
	if len(win) != 2 || win[0].Key != "a2" || win[1].Key != "r3" {
		t.Fatalf("windows %v", win)
	}
	d.Sel = 1
	seq(func() { d.step(win, 1) }, 5)
	seq(func() { d.step(win, 1) }, 1)
}

// Alt+Tab goes to the window used before, wherever the active one stands in the list and whatever is always on top.
func TestSwitchFromActive(t *testing.T) {
	win := func(hs ...uintptr) (out []core.Window) {
		for _, h := range hs {
			out = append(out, core.Window{HWND: h, Title: strconv.Itoa(int(h))})
		}
		return out
	}
	for _, c := range []struct {
		name   string
		list   []core.Window
		active uintptr
		step   int
		want   string
	}{
		{"next", win(1, 2, 3), 1, 1, "2"},
		{"previous", win(1, 2, 3), 1, -1, "3"},
		{"a topmost window ahead of the active one", win(3, 1, 2), 1, 1, "2"},
		{"back from there", win(3, 1, 2), 1, -1, "3"},
		{"the desktop in front", win(1, 2, 3), 0, 1, "1"},
		{"the desktop in front, back", win(1, 2, 3), 0, -1, "3"},
		{"only one", win(1), 1, 1, "1"},
	} {
		var d desk
		d.open(core.PanelHub, false)
		f := scene.Build(core.Settings{Style: core.Hub, TakeKeys: true}, core.Screen{W: 1920, H: 1080, Scale: 1},
			core.State{Windows: c.list, Active: c.active}, d.UI)
		var all [][]place
		for _, s := range f.Surfaces {
			all = append(all, placesOf(s, nil))
		}
		ps := picks(all, true)
		d.from(ps, c.active)
		d.step(ps, c.step)
		got := ""
		for _, p := range ps {
			if p.Node.Pick == d.Sel+1 {
				got = p.Node.Click.ID
			}
		}
		if got != c.want {
			t.Errorf("%s: goes to window %q, want %s", c.name, got, c.want)
		}
	}
	d := desk{UI: core.UI{Sel: 4}}
	if d.from(nil, 1); d.Sel != 0 {
		t.Errorf("no windows: %d", d.Sel)
	}
}

func TestReveal(t *testing.T) {
	scroll := map[string]float64{}
	ps := placesOf(testPanel(), scroll)
	if _, _, move := reveal(ps, "r1", scroll); move {
		t.Error("it is in sight already")
	}
	if _, _, move := reveal(ps, "a1", scroll); move {
		t.Error("it is in no list")
	}
	list, y, move := reveal(ps, "r3", scroll)
	if list != "list" || y != 80 || !move {
		t.Errorf("%s %v %v", list, y, move)
	}
	scroll[list] = y
	if _, y, move = reveal(placesOf(testPanel(), scroll), "r1", scroll); y != 0 || !move {
		t.Errorf("back up: %v %v", y, move)
	}
}

func TestFullScreen(t *testing.T) {
	mon := box4{0, 0, 1920, 1080}
	for _, c := range []struct {
		name  string
		r     box4
		style uint32
		class string
		want  bool
	}{
		{"game", mon, 0x80000000, "UnityWndClass", true},
		{"browser, F11", mon, 0x16000000, "Chrome_WidgetWin_1", true},
		{"maximised", box4{-8, -8, 1928, 1088}, 0x15CF0000, "Chrome_WidgetWin_1", false},
		{"maximised without a caption", mon, wsMaximize | wsThickFrame, "X", false},
		{"one row short", box4{0, 0, 1920, 1079}, 0, "X", false},
		{"desktop", mon, 0, "Progman", false},
		{"lock screen, Start", mon, 0, "Windows.UI.Core.CoreWindow", false},
		{"both screens", box4{-1920, 0, 1920, 1080}, 0, "X", true},
	} {
		if got := fillsScreen(c.r, mon, c.style, c.class); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestWithout(t *testing.T) {
	mon := box4{0, 0, 1920, 1080}
	for _, c := range [][2]box4{
		{{0, 1032, 1920, 1080}, {0, 0, 1920, 1032}}, {{0, 0, 1920, 48}, {0, 48, 1920, 1080}},
		{{0, 0, 62, 1080}, {62, 0, 1920, 1080}}, {{1858, 0, 1920, 1080}, {0, 0, 1858, 1080}},
		{{1920, 1032, 3840, 1080}, mon}, {{}, mon},
	} {
		if got := without(mon, c[0]); got != c[1] {
			t.Errorf("without %v: %v, want %v", c[0], got, c[1])
		}
	}
}

// White text, also the fainter kind, stays readable on glass without transparency.
func TestContrastWhenOpaque(t *testing.T) {
	lum := func(c [3]float64) float64 {
		l := 0.0
		for i, k := range [3]float64{0.2126, 0.7152, 0.0722} {
			v := c[i] / 255
			if v <= 0.04045 {
				v /= 12.92
			} else {
				v = math.Pow((v+0.055)/1.055, 2.4)
			}
			l += k * v
		}
		return l
	}
	over := func(bg [3]float64, a float64) (c [3]float64) {
		for i := range c {
			c[i] = bg[i]*(1-a) + 255*a
		}
		return c
	}
	for m, solid := range opaqueTint {
		bg := [3]float64{float64(solid >> 16 & 0xFF), float64(solid >> 8 & 0xFF), float64(solid & 0xFF)}
		// Lighter glass lets a little of the desktop through: a white window behind it is the worst there is.
		thin := over(bg, 1-float64(lightTint)/255)
		for _, under := range [][3]float64{bg, over(bg, cellTint), thin, over(thin, cellTint)} {
			text := over(under, 0.65)
			if c := (lum(text) + 0.05) / (lum(under) + 0.05); c < 4.5 {
				t.Errorf("material %d: %.2f to 1", m, c)
			}
		}
	}
	// Nothing behind the quick actions can be read: black and white there are nearly the same through the frost, even without its blur.
	if (look{light: true}).tint(core.Frost)>>24 != 0xFF || (look{opaque: true}).tint(core.Frost)>>24 != 0xFF {
		t.Error("without the blur the frost isn't solid")
	}
	through := func(behind float64) (c [3]float64) {
		m := tone[core.Frost]
		for i := range c {
			tint := glasses[core.Frost].tint[0].argb
			a := float64(tint>>24) / 255
			c[i] = (behind*m[1]+m[2]*255)*(1-a) + float64(tint>>(16-8*i)&0xFF)*a
		}
		return c
	}
	white, black := lum(through(255))+0.05, lum(through(0))+0.05
	if white/black >= 1.3 {
		t.Errorf("black on white behind the frost has %.2f to 1", white/black)
	}
	if text := (lum(over(through(255), 0.65)) + 0.05) / white; text < 4.5 {
		t.Errorf("faint text on the frost over a white window has %.2f to 1", text)
	}
}

// The hotkey goes by what can be seen, and a shell that was brought over a full-screen app comes back after it.
func TestFlipped(t *testing.T) {
	for _, c := range []struct {
		what                      string
		hidden, full, away, front bool
		nowHidden, nowFull        bool
	}{
		{"on the desktop", false, false, false, false, true, false},
		{"only its notch shows", false, false, true, false, false, false},
		{"put away", true, false, false, false, false, false},
		{"a full-screen app hides it", false, true, false, true, false, false},
		{"put away, then a full-screen app", true, true, false, true, false, false},
		{"shown over the app", false, false, false, true, false, true},
	} {
		if h, f := flipped(c.hidden, c.full, c.away, c.front); h != c.nowHidden || f != c.nowFull {
			t.Errorf("%s: hidden %v, full %v", c.what, h, f)
		}
	}
}

// RestClear: which windows are in the way of the shell.
func TestCovers(t *testing.T) {
	place := box4{0, 990, 1920, 1080}
	for _, c := range []struct {
		name  string
		r     box4
		ex    uint32
		class string
		want  bool
	}{
		{"maximised", box4{-8, -8, 1928, 1088}, 0x100, "Chrome_WidgetWin_1", true},
		{"reaching into it", box4{100, 100, 900, 1000}, 0, "Notepad", true},
		{"above it", box4{100, 100, 900, 990}, 0, "Notepad", false},
		{"on the other screen", box4{1920, 0, 3840, 1080}, 0, "Notepad", false},
		{"the desktop", box4{0, 0, 1920, 1080}, 0, "Progman", false},
		{"the taskbar", box4{0, 1032, 1920, 1080}, 0, "Shell_TrayWnd", false},
		{"the shell itself", box4{0, 0, 1919, 1080}, 0, className, false},
		{"a tool window", box4{0, 0, 1920, 1080}, 0x80, "Overlay", false},
		{"lets the pointer through", box4{0, 0, 1920, 1080}, 0x20, "Overlay", false},
	} {
		if got := covers(c.r, place, c.ex, c.class); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A window's picture fills a tile of any shape without being stretched, and keeps its top.
func TestCropped(t *testing.T) {
	for _, c := range []struct {
		w, h, tw, th int32
		want         box4
	}{
		{1920, 1080, 240, 135, box4{0, 0, 1920, 1080}},
		{1920, 1080, 240, 120, box4{0, 0, 1920, 960}},
		{600, 900, 240, 120, box4{0, 0, 600, 300}},
		{1500, 300, 240, 120, box4{450, 0, 1050, 300}},
		{1, 5000, 240, 120, box4{0, 0, 1, 1}},
		{100, 100, 0, 0, box4{0, 0, 100, 100}},
	} {
		if got := cropped(c.w, c.h, c.tw, c.th); got != c.want {
			t.Errorf("%dx%d in %dx%d: %v, not %v", c.w, c.h, c.tw, c.th, got, c.want)
		}
	}
}
