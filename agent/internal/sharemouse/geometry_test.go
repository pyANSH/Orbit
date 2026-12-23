// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"errors"
	"testing"
)

// Two screens: a 2560×1440 primary and a 1920×1080 to its right, 180 px lower (the contract's example).
var twoScreens = []Screen{
	{Index: 0, X: 0, Y: 0, W: 2560, H: 1440, Primary: true},
	{Index: 1, X: 2560, Y: 180, W: 1920, H: 1080},
}

func TestTiles(t *testing.T) {
	cases := []struct {
		name string
		got  Size
		want Size
	}{
		{"pc known", PCTile(Size{3840, 1080}), Size{3840, 1080}},
		{"pc unknown", PCTile(Size{}), Size{1920, 1080}},
		{"phone known", PhoneTile(Size{1080, 2400}), Size{432, 960}},
		{"phone unknown", PhoneTile(Size{}), Size{432, 960}},
		{"phone turned", PhoneTile(Size{2400, 1080}), Size{960, 432}},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %v, want %v", c.name, c.got, c.want)
		}
	}
	if Run(Size{432, 960}, Left) != 960 || Run(Size{432, 960}, Top) != 432 {
		t.Error("run: h along left / right, w along top / bottom")
	}
}

func TestClamp(t *testing.T) {
	cases := []struct{ at, n, run, want int }{
		{-50, 1440, 960, 0}, {100, 1440, 960, 100}, {900, 1440, 960, 480}, {300, 1080, 2400, 0}, {0, 100, 100, 0},
	}
	for _, c := range cases {
		if got := Clamp(c.at, c.n, c.run); got != c.want {
			t.Errorf("Clamp(%d,%d,%d) = %d, want %d", c.at, c.n, c.run, got, c.want)
		}
	}
}

func TestTouching(t *testing.T) {
	// The primary's right side meets screen 1 from y=180 to y=1260; screen 1's left side meets the primary along
	// its whole height (180..1260); nothing touches the other sides.
	got := Touching(twoScreens, 0, Right)
	if len(got) != 1 || got[0] != (Span{180, 1260}) {
		t.Errorf("primary right: %v", got)
	}
	if got := Touching(twoScreens, 1, Left); len(got) != 1 || got[0] != (Span{180, 1260}) {
		t.Errorf("screen 1 left: %v", got)
	}
	for _, e := range []Edge{Left, Top, Bottom} {
		if got := Touching(twoScreens, 0, e); len(got) != 0 {
			t.Errorf("primary %s: %v", e, got)
		}
	}
	// Stacked: a screen right below.
	stacked := []Screen{{Index: 0, W: 1920, H: 1080, Primary: true}, {Index: 1, X: 500, Y: 1080, W: 1920, H: 1080}}
	if got := Touching(stacked, 0, Bottom); len(got) != 1 || got[0] != (Span{500, 1920}) {
		t.Errorf("stacked bottom: %v", got)
	}
	if got := Touching(stacked, 1, Top); len(got) != 1 || got[0] != (Span{500, 1920}) {
		t.Errorf("stacked top: %v", got)
	}
	// A shared corner alone, or a screen one pixel away, isn't touching.
	corner := []Screen{{Index: 0, W: 1920, H: 1080, Primary: true}, {Index: 1, X: 1920, Y: 1080, W: 800, H: 600}}
	if got := Touching(corner, 0, Right); len(got) != 0 {
		t.Errorf("corner: %v", got)
	}
	if got := Touching(corner, 0, Bottom); len(got) != 0 {
		t.Errorf("corner bottom: %v", got)
	}
	gap := []Screen{{Index: 0, W: 1920, H: 1080, Primary: true}, {Index: 1, X: 1921, W: 800, H: 600}}
	if got := Touching(gap, 0, Right); len(got) != 0 {
		t.Errorf("gap: %v", got)
	}
}

func TestCheck(t *testing.T) {
	tiles := map[string]Size{"phone": {432, 960}, "pc": {1920, 1080}, "tab": {400, 150}, "big": {1080, 2400}}
	names := map[string]string{"phone": "Pixel 9", "pc": "Studio Mac"}
	code := func(err error) string {
		var pe *PlaceError
		if errors.As(err, &pe) {
			return pe.Code
		}
		return ""
	}
	cases := []struct {
		name   string
		places []Place
		code   string
		at     []int
	}{
		{"phone on the left", []Place{{"phone", 0, Left, 240, ""}}, "", []int{240}},
		{"clamped", []Place{{"phone", 0, Left, 2000, ""}}, "", []int{480}},
		{"negative clamped", []Place{{"phone", 0, Left, -5, ""}}, "", []int{0}},
		{"longer than the edge", []Place{{"big", 0, Left, 99, ""}}, "", []int{0}},
		{"top of the primary", []Place{{"pc", 0, Top, 100, ""}}, "", []int{100}},
		{"primary right above screen 1: free", []Place{{"tab", 0, Right, 0, ""}}, "", []int{0}},
		{"primary right where screen 1 touches", []Place{{"tab", 0, Right, 100, ""}}, CodeInner, nil},
		{"primary right below screen 1: free", []Place{{"tab", 0, Right, 1260, ""}}, "", []int{1260}},
		{"screen 1 left: all inner", []Place{{"tab", 1, Left, 0, ""}}, CodeInner, nil},
		{"screen 1 right: free", []Place{{"pc", 1, Right, 0, ""}}, "", []int{0}},
		{"two on one stretch", []Place{{"phone", 0, Left, 0, ""}, {"tab", 0, Left, 500, ""}}, CodeOverlap, nil},
		{"two side by side", []Place{{"phone", 0, Left, 0, ""}, {"tab", 0, Left, 960, ""}}, "", []int{0, 960}},
		{"same stretch, other edges", []Place{{"phone", 0, Left, 0, ""}, {"tab", 0, Top, 0, ""}}, "", []int{0, 0}},
		{"unknown id", []Place{{"ghost", 0, Left, 0, ""}}, CodeUnknown, nil},
		{"no such screen", []Place{{"phone", 7, Left, 0, ""}}, CodeBad, nil},
		{"no such edge", []Place{{"phone", 0, "middle", 0, ""}}, CodeBad, nil},
		{"twice", []Place{{"phone", 0, Left, 0, ""}, {"phone", 0, Top, 0, ""}}, CodeBad, nil},
		{"no id", []Place{{"", 0, Left, 0, ""}}, CodeBad, nil},
	}
	for _, c := range cases {
		got, err := Check(twoScreens, c.places, tiles, names)
		if code(err) != c.code || (err != nil) != (c.code != "") {
			t.Errorf("%s: error %v, want code %q", c.name, err, c.code)
			continue
		}
		for i, at := range c.at {
			if got[i].At != at {
				t.Errorf("%s: place %d at %d, want %d", c.name, i, got[i].At, at)
			}
		}
	}
	if _, err := Check(twoScreens, []Place{{"phone", 0, Left, 0, ""}, {"tab", 0, Left, 500, ""}}, tiles, names); err == nil ||
		err.Error() != "Pixel 9 and That device can't share the same stretch of a screen's edge." {
		t.Errorf("overlap message: %v", err)
	}
}

func TestResolveMovesToPrimary(t *testing.T) {
	tiles := map[string]Size{"phone": {432, 960}}
	stored := []Place{{"phone", 1, Right, 500, ""}} // screen 1 was unplugged
	one := twoScreens[:1]
	got := Resolve(one, stored, tiles)
	if len(got) != 1 || got[0].Screen != 0 || got[0].Edge != Right || got[0].At != 480 {
		t.Fatalf("resolved: %+v", got)
	}
	if stored[0].Screen != 1 || stored[0].At != 500 {
		t.Error("the stored place must not change")
	}
	if Resolve(nil, stored, tiles) != nil {
		t.Error("no screens: nothing placed")
	}
	if len(Resolve(one, []Place{{"gone", 0, Left, 0, ""}}, tiles)) != 0 {
		t.Error("a device not listed is left out")
	}
}

func TestLinksSkipConflicts(t *testing.T) {
	tiles := map[string]Size{"a": {400, 300}, "b": {400, 300}}
	// b was on screen 1's right side, which is gone: it moves to the primary's right, where a already sits.
	ls := Links(twoScreens[:1], []Place{{"a", 0, Right, 0, ""}, {"b", 1, Right, 0, ""}}, tiles)
	if len(ls) != 1 || ls[0].ID != "a" {
		t.Fatalf("links: %+v", ls)
	}
	// On two screens, a stretch where screen 1 touches is never a link.
	ls = Links(twoScreens, []Place{{"a", 0, Right, 200, ""}}, tiles)
	if len(ls) != 0 {
		t.Fatalf("inner link: %+v", ls)
	}
}

func TestHitAndCorners(t *testing.T) {
	l := Links(twoScreens, []Place{{"phone", 0, Left, 240, ""}}, map[string]Size{"phone": {432, 960}})[0]
	if l.Span != (Span{240, 1200}) {
		t.Fatalf("span %v", l.Span)
	}
	cases := []struct {
		p    Point
		want bool
	}{
		{Point{0, 600}, true}, {Point{1, 600}, false}, {Point{0, 239}, false}, {Point{0, 240}, true},
		{Point{0, 1199}, true}, {Point{0, 1200}, false}, {Point{-1, 600}, false},
	}
	for _, c := range cases {
		if got := l.Hit(c.p); got != c.want {
			t.Errorf("Hit(%v) = %v", c.p, got)
		}
	}
	// A tile from the very top: never within 24 px of the corner.
	top := Links(twoScreens, []Place{{"phone", 0, Left, 0, ""}}, map[string]Size{"phone": {432, 960}})[0]
	if top.Hit(Point{0, 23}) || !top.Hit(Point{0, 24}) {
		t.Error("corner rule at the top")
	}
	// The bottom side of the primary, a tile at its right end: the last 24 px are the corner.
	bot := Links(twoScreens, []Place{{"phone", 0, Bottom, 5000, ""}}, map[string]Size{"phone": {432, 960}})[0]
	if bot.Hit(Point{2559 - 23, 1439}) || !bot.Hit(Point{2559 - 24, 1439}) {
		t.Error("corner rule at the end")
	}
	if !l.Near(Point{30, 600}, 64) || l.Near(Point{100, 600}, 64) || l.Near(Point{0, 100}, 64) {
		t.Error("near")
	}
}

func TestEnterBackRoundTrip(t *testing.T) {
	tiles := map[string]Size{"d": {432, 960}}
	for _, e := range []Edge{Left, Right, Top, Bottom} {
		l := Links(twoScreens, []Place{{"d", 0, e, 100, ""}}, tiles)
		if e == Right { // the primary's right side is free only above y=180
			l = Links(twoScreens[:1], []Place{{"d", 0, e, 100, ""}}, tiles)
		}
		if len(l) != 1 {
			t.Fatalf("%s: no link", e)
		}
		k := l[0]
		var p Point
		mid := (k.Span.From + k.Span.To) / 2
		switch e {
		case Left:
			p = Point{0, mid}
		case Right:
			p = Point{2559, mid}
		case Top:
			p = Point{mid, 0}
		case Bottom:
			p = Point{mid, 1439}
		}
		in := k.Enter(p)
		// The middle of the stretch enters at the middle of the facing side.
		var along, run float64
		if e == Left || e == Right {
			along, run = in.Y, 960
		} else {
			along, run = in.X, 432
		}
		if along < run/2-2 || along > run/2+2 {
			t.Errorf("%s: entered at %v", e, in)
		}
		if out, _ := k.Out(in); out {
			t.Errorf("%s: entering is already out", e)
		}
		// One pixel back through the facing side is out; the pointer returns next to where it left.
		step := map[Edge]FPoint{Left: {1, 0}, Right: {-1, 0}, Top: {0, 1}, Bottom: {0, -1}}[e]
		back := FPoint{in.X + step.X, in.Y + step.Y}
		out, over := k.Out(back)
		if !out || over != 1 {
			t.Errorf("%s: out=%v over=%d", e, out, over)
		}
		bp := k.Back(back, over)
		if k.Hit(bp) || !k.Near(bp, 3) {
			t.Errorf("%s: back at %v, want just inside the edge", e, bp)
		}
		if d := k.along(bp) - k.along(p); d < -2 || d > 2 {
			t.Errorf("%s: back at %v, crossed at %v", e, bp, p)
		}
		// Every other side holds.
		far := FPoint{-5000, -5000}
		if e == Right || e == Bottom {
			far = FPoint{5000, 5000}
		}
		kept := k.Keep(far)
		if kept.X < 0 || kept.Y < 0 || kept.X > 431 || kept.Y > 959 {
			t.Errorf("%s: kept %v", e, kept)
		}
	}
}

func TestStretchMapsOntoWholeSide(t *testing.T) {
	// A 1920×1080 PC on the primary's left side: its 1080 px side runs along 1080 px of the edge, 1:1.
	l := Links(twoScreens, []Place{{"pc", 0, Left, 200, ""}}, map[string]Size{"pc": {1920, 1080}})[0]
	if in := l.Enter(Point{0, 200}); in.X != 1919 || in.Y > 1 {
		t.Errorf("top of the stretch: %v", in)
	}
	if in := l.Enter(Point{0, 1279}); in.Y < 1078 {
		t.Errorf("bottom of the stretch: %v", in)
	}
	// A PC longer than the edge: the whole edge maps onto its whole side.
	tall := Links(twoScreens, []Place{{"pc", 0, Left, 0, ""}}, map[string]Size{"pc": {1080, 2400}})[0]
	if tall.Span != (Span{0, 1440}) {
		t.Fatalf("span %v", tall.Span)
	}
	if in := tall.Enter(Point{0, 720}); in.Y < 1195 || in.Y > 1205 {
		t.Errorf("middle: %v", in)
	}
	if x, y := tall.Norm(FPoint{540, 1200}); x != 0.5 || y != 0.5 {
		t.Errorf("norm %v %v", x, y)
	}
}

func TestPark(t *testing.T) {
	p, err := Park(twoScreens)
	if err != nil || p != (Point{2559 - 256, 1439 - 256}) {
		t.Errorf("park %v %v", p, err)
	}
	if _, err := Park(nil); err == nil {
		t.Error("no screen")
	}
}
