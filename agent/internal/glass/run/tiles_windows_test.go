// SPDX-License-Identifier: GPL-3.0-or-later

package run

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/sys"
)

// codingHost is the agent's part of the switches.
type codingHost struct{ *fakeHost }

func (codingHost) State() core.State {
	return core.State{Switches: []core.Switch{{ID: "coding", Label: "Coding mode", Icon: "code"}}}
}

// drawn is a node of a panel on the screen: its size, and whether the pointer can get at it, at once or after its list was scrolled.
type drawn struct {
	n     *core.Node
	r     core.Rect
	there bool
}

func drawnIn(f core.Frame, sc core.Screen, panel string) map[string]drawn {
	out := map[string]drawn{}
	var walk func(n *core.Node, x, y float64, view core.Rect, scrolls bool)
	walk = func(n *core.Node, x, y float64, view core.Rect, scrolls bool) {
		r := core.Rect{X: x + n.R.X, Y: y + n.R.Y, W: n.R.W, H: n.R.H}
		wide := r.X >= view.X-1 && r.X+r.W <= view.X+view.W+1
		high := r.Y >= view.Y-1 && r.Y+r.H <= view.Y+view.H+1
		out[n.ID] = drawn{n, r, wide && (high || scrolls)}
		if n.Scroll {
			view, scrolls = r, true
		}
		for _, k := range n.Kids {
			walk(k, r.X, r.Y, view, scrolls)
		}
	}
	for _, s := range f.Surfaces {
		if s.ID == panel {
			walk(s.Root, s.R.X, s.R.Y, core.Rect{W: sc.W, H: sc.H}, false)
		}
	}
	return out
}

// What this very PC says about itself, through the same way as in the agent, down to the panels as they are drawn: every tile stands in
// the quick actions of every style with its name, and with its reason where this PC doesn't have the thing. The lists of the pages
// are whole. It only reads, doesn't scan for networks, and says no names.
func TestRealTiles(t *testing.T) {
	s, err := sys.New()
	if err != nil {
		t.Fatal(err)
	}
	j := &joined{of: codingHost{&fakeHost{calls: &calls{}}}, sys: s, page: func(string) error { t.Error("a page of Windows was opened"); return nil }}
	s.Start(j.changed)
	defer j.end()
	s.Ready(10 * time.Second)
	screens := []core.Screen{{W: 1536, H: 864, Scale: 1.25}, {W: 1280, H: 720, Scale: 1}}
	all := []string{"wifi", "bluetooth", "focus", "coding", "airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock"}

	st := j.State()
	by, missing, opens := map[string]core.Switch{}, 0, 0
	for _, w := range st.Switches {
		if _, twice := by[w.ID]; twice {
			t.Errorf("%s is there twice", w.ID)
		}
		by[w.ID] = w
	}
	for _, id := range all {
		w, ok := by[id]
		if !ok {
			t.Errorf("Windows gives no %s", id)
		}
		if w.Missing {
			missing++
			if w.Line == "" {
				t.Errorf("%s is missing without a reason", id)
			}
		}
		if w.Opens {
			opens++
			if !strings.Contains(w.Line, "Windows") {
				t.Errorf("%s opens Windows' own and doesn't say so", id)
			}
		}
	}
	t.Logf("%d tiles, %d not in this PC, %d open Windows' own", len(all), missing, opens)
	if len(core.DockApps(st)) == 0 {
		t.Error("no app for Win+1")
	}

	styles := core.Styles()[1:]
	for _, sc := range screens {
		for _, style := range styles {
			f := scene.Build(core.Settings{Style: style}, sc, st, core.UI{Open: []string{core.PanelActions}})
			d := drawnIn(f, sc, core.PanelActions)
			for _, id := range all {
				p, ok := d["sw:"+id]
				if !ok || !p.there || p.r.W < 36 || p.r.H < 36 || p.n.Click == nil && !p.n.Tip {
					t.Errorf("%s, %.0fx%.0f: %s can't be reached", style, sc.W, sc.H, id)
				}
				if name := d["sw:"+id+"/t"]; name.n == nil || name.n.Text == "" {
					t.Errorf("%s, %.0fx%.0f: %s has no name", style, sc.W, sc.H, id)
				}
			}
		}
	}

	for _, c := range []struct {
		page, panel, row string
		n                func(core.State) (int, bool) // how many, and whether Windows has answered
	}{
		{core.PageBluetooth, core.PanelActions, "bt:", func(st core.State) (int, bool) { return len(st.Bluetooth), st.BluetoothTold != core.Told{} }},
		{core.PageSound, core.PanelActions, "out:", func(st core.State) (int, bool) { return len(st.Outputs), st.OutputsTold != core.Told{} }},
		{core.PageTray, core.PanelTray, "tray:", func(st core.State) (int, bool) { return len(st.Tray), len(st.Tray) > 0 || st.TrayWhy != "" }},
	} {
		if n, _ := c.n(j.State()); n != 0 {
			t.Errorf("%s: a list before the page is open", c.page)
		}
		if err := j.Act(core.Action{Kind: "page", ID: c.page, Value: 1}); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, ok := c.n(j.State()); ok {
				break
			} else if time.Now().After(end) {
				t.Fatalf("%s: Windows never answers", c.page)
			}
		}
		st := j.State()
		n, _ := c.n(st)
		for _, sc := range screens {
			for _, style := range styles {
				ui := core.UI{Open: []string{c.panel}}
				if c.panel == core.PanelActions {
					ui.Page = c.page
				}
				rows := 0
				for id, p := range drawnIn(scene.Build(core.Settings{Style: style}, sc, st, ui), sc, c.panel) {
					if strings.HasPrefix(id, c.row) && !strings.Contains(id, "/") {
						if rows++; !p.there {
							t.Errorf("%s, %s: one of the list can't be reached", style, c.page)
						}
					}
				}
				if rows != n {
					t.Errorf("%s, %.0fx%.0f, %s: %d drawn, Windows has %d", style, sc.W, sc.H, c.page, rows, n)
				}
			}
		}
		t.Logf("%s: %d", c.page, n)
		if err := j.Act(core.Action{Kind: "page", ID: c.page}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		if n, _ := c.n(j.State()); n != 0 {
			t.Errorf("%s: the list stays when the page is closed", c.page)
		}
	}
}
