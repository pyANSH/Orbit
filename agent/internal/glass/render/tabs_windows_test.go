// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

// Style B as its user meets it: the real shell with its real windows, clicked with messages to them. It runs while the PC is locked, and
// everything it does ends in the test's own host.

func workArea() (r box4) {
	procSystemParametersInfoW.Call(0x30, 0, uintptr(unsafe.Pointer(&r)), 0) // SPI_GETWORKAREA
	return r
}

// takers are the boxes of the screen where a window of this process takes the pointer, asked of Windows, not of the shell: a window that
// shows, isn't transparent to the pointer and has the point in its region.
type taker struct {
	r   box4
	rgn uintptr
}

func takers(t *testing.T) (out []taker) {
	visible, getRgn, newRgn := user32.NewProc("IsWindowVisible"), user32.NewProc("GetWindowRgn"), gdi32.NewProc("CreateRectRgn")
	style := user32.NewProc("GetWindowLongPtrW")
	for _, h := range ourWindows() {
		on, _, _ := visible.Call(h)
		ex, _, _ := style.Call(h, ^uintptr(19)) // GWL_EXSTYLE
		if on == 0 || ex&0x20 != 0 {            // WS_EX_TRANSPARENT
			continue
		}
		rgn, _, _ := newRgn.Call(0, 0, 0, 0)
		if kind, _, _ := getRgn.Call(h, rgn); kind == 0 { // it has none: all of it
			procDeleteObject.Call(rgn)
			rgn = 0
		} else {
			t.Cleanup(func() { procDeleteObject.Call(rgn) })
		}
		out = append(out, taker{windowRect(h), rgn})
	}
	return out
}

func (k taker) has(x, y int32) bool {
	if !k.r.has(x, y) {
		return false
	}
	if k.rgn == 0 {
		return true
	}
	in, _, _ := gdi32.NewProc("PtInRegion").Call(k.rgn, uintptr(x-k.r.l), uintptr(y-k.r.t))
	return in != 0
}

// Between the tabs every pixel belongs to the window below, from the screen's first row on, at every scale and in every rest mode; the
// tabs take theirs. The space that windows have is what it was.
func TestTabsLeaveTheRest(t *testing.T) {
	ownPointer(t, -9000, -9000)
	before := workArea()
	for _, rest := range core.Rests() {
		s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, quietDemo())
		for _, dpi := range []uint32{96, 120, 144, 168, 192} {
			var mon box4
			var tabs []box4
			s.wait(func() {
				env := s.env
				env.dpi = dpi
				s.readGeo = func() geometry { return env.geometry() }
				s.readEnv = func(bool) screenEnv { return env }
				s.rebuild(env)
				s.callIn(true)
				mon = env.mon
				s.stopTimer(timerLeave) // no pointer holds it here: it stays for the test
				s.stopTimer(timerRest)
			})
			eventually(t, fmt.Sprintf("%s, %d dpi: it stands", rest, dpi), func() (ok bool) {
				s.wait(func() { s.stopTimer(timerLeave); s.stopTimer(timerRest); ok = !s.moves() || s.k.still })
				return ok
			})
			s.wait(func() {
				for _, id := range []string{"bar", "island", "tray"} {
					if !s.shown(id) {
						t.Errorf("%s, %d dpi: no %s", rest, dpi, id)
						continue
					}
					tabs = append(tabs, s.phys(s.surfaces[id].R))
				}
			})
			if len(tabs) != 3 {
				continue
			}
			all := takers(t)
			high := tabs[0].b - tabs[0].t
			if want := int32(math.Round(40 * float64(dpi) / 96)); tabs[0].t != mon.t || high < want-1 || high > want+1 {
				t.Errorf("%s, %d dpi: a tab from %d to %d", rest, dpi, tabs[0].t-mon.t, tabs[0].b-mon.t)
			}
			free := 0
			for i, b := range tabs {
				for _, y := range []int32{mon.t, mon.t + high/2} { // the tab
					x := (b.l + b.r) / 2
					if !slices.ContainsFunc(all, func(k taker) bool { return k.has(x, y) }) {
						t.Errorf("%s, %d dpi: tab %d doesn't take the pointer at row %d", rest, dpi, i, y-mon.t)
					}
				}
				if i == 2 {
					break
				}
				for x := b.r + 1; x < tabs[i+1].l-1; x += 3 { // and what is after it
					free++
					for _, y := range []int32{mon.t, mon.t + 1, mon.t + high/2, mon.t + high - 1, mon.t + high + 2} {
						if slices.ContainsFunc(all, func(k taker) bool { return k.has(x, y) }) {
							t.Fatalf("%s, %d dpi: at column %d, row %d, between tab %d and the next, the shell takes the pointer", rest, dpi, x, y-mon.t, i)
						}
					}
				}
			}
			if free < 20 {
				t.Errorf("%s, %d dpi: only %d points between the tabs were tried", rest, dpi, free)
			}
			if a := workArea(); a != before {
				t.Errorf("%s, %d dpi: windows have %v, they had %v", rest, dpi, a, before)
			}
		}
		s.Close()
	}
}

// clickOn is one click on the middle of a node, as Windows sends it. For the UI thread.
func (s *Shell) clickOn(t *testing.T, p *pointer, key string) {
	t.Helper()
	h, x, y := s.middle(t, key)
	p.put(x, y)
	send(h, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
}

func (s *Shell) nodeOf(key string) *core.Node {
	for _, f := range s.surfaces {
		if i := at(f.places, key); i >= 0 && f.gone == 0 {
			return f.places[i].Node
		}
	}
	return nil
}

// The quick actions through the tab: every switch is pressed and tells the host, the three pages open and lead back, the pointer's place on
// a slider is its value, and a muted output says so.
func TestQuickByClicks(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	s, h := openReal(t, core.Settings{Style: core.Bar, Rest: core.RestAlways}, st)
	open := func() { // it is there and old enough to be clicked
		t.Helper()
		s.wait(func() {
			if !s.shown(core.PanelActions) {
				s.clickOn(t, p, "bar/status")
			}
		})
		eventually(t, "the quick actions", func() (ok bool) {
			s.wait(func() { ok = s.shown(core.PanelActions) && s.nodeOf("sw:wifi") != nil && (!s.moves() || s.k.still) })
			return ok
		})
	}
	for _, sw := range st.Switches {
		if sw.Missing {
			continue
		}
		open()
		s.wait(func() { s.clickOn(t, p, "sw:"+sw.ID) })
		eventually(t, "the switch "+sw.ID+" is told", func() bool {
			return slices.ContainsFunc(h.all(), func(a core.Action) bool { return a.Kind == "switch" && a.ID == sw.ID })
		})
	}
	for key, page := range map[string]string{"sw:wifi/page": core.PageWifi, "sw:bluetooth/page": core.PageBluetooth, "sound/page": core.PageSound} {
		open()
		s.wait(func() { s.clickOn(t, p, key) })
		eventually(t, "the page "+page, func() (ok bool) {
			s.wait(func() {
				ok = s.desk.Page == page && s.shown(core.PanelActions) && s.nodeOf("page/head") != nil && s.nodeOf("sl:bright") == nil
			})
			return ok
		})
		s.wait(func() { s.toggle(core.PanelActions) })
		eventually(t, "it is closed", func() (ok bool) { s.wait(func() { ok = !s.desk.IsOpen(core.PanelActions) }); return ok })
	}
	open()
	s.wait(func() {
		for _, f := range s.surfaces {
			if i := at(f.places, "sl:volume"); i >= 0 && f.gone == 0 {
				r := s.phys(f.places[i].r)
				x, y := r.l+(r.r-r.l)/4, (r.t+r.b)/2
				p.put(x, y)
				send(f.input, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
			}
		}
	})
	eventually(t, "a quarter of the track is a quarter of the volume", func() bool {
		return slices.ContainsFunc(h.all(), func(a core.Action) bool { return a.Kind == "volume" && math.Abs(a.Value-0.25) < 0.02 })
	})
	h.change(func(st *core.State) { st.Volume.Muted = true })
	eventually(t, "it says Muted", func() (ok bool) {
		s.wait(func() { n := s.nodeOf("sl:volume/v"); ok = n != nil && n.Text == "Muted" })
		return ok
	})
	if e := s.Stats().Error; e != "" {
		t.Error(e)
	}
}

// The other programs' panel through the tab: the name comes with the pointer and goes with it, the panel keeps its size, and a click is the
// program's.
func TestTrayByClicks(t *testing.T) {
	for _, n := range []int{0, 1, 7} {
		p := ownPointer(t, -9000, -9000)
		st := quietDemo()
		st.Tray, st.TrayWhy = nil, "Nothing here can be read"
		for i := range n {
			st.Tray = append(st.Tray, core.TrayItem{ID: fmt.Sprint("t", i), Name: fmt.Sprint("Program ", i), CanMenu: true})
		}
		s, h := openReal(t, core.Settings{Style: core.Bar, Rest: core.RestAlways}, st)
		s.wait(func() { s.clickOn(t, p, "bar/more") })
		eventually(t, "the panel", func() (ok bool) {
			s.wait(func() { ok = s.shown(core.PanelTray) && (!s.moves() || s.k.still) })
			return ok
		})
		says := func(what string) (ok bool) {
			for _, q := range s.surfaces[core.PanelTray].places {
				ok = ok || strings.Contains(q.Node.Text, what)
			}
			return ok
		}
		if n == 0 {
			s.wait(func() {
				if !says(st.TrayWhy) || !says("Windows taskbar") {
					t.Error("without icons it has no sentence, or no way to the taskbar")
				}
			})
			s.Close()
			continue
		}
		last := fmt.Sprint("t", n-1)
		var was, glass core.Rect
		s.wait(func() {
			f := s.surfaces[core.PanelTray]
			was, glass = f.R, f.places[at(f.places, "others/glass")].r
			if says("Program") {
				t.Errorf("%d icons: names without the pointer", n)
			}
			if n == 1 && (glass.W > 200 || glass.H > 110) {
				t.Errorf("one icon has a panel of %.0f", glass)
			}
			in, x, y := s.middle(t, "tray:"+last)
			p.put(x, y)
			// Looked at before anything else: Windows sees that the real pointer isn't there, and says so with the next message.
			send(in, x, y, wmMouseMove)
			f = s.surfaces[core.PanelTray]
			if !says("Program "+fmt.Sprint(n-1)) || n > 1 && says("Program 0") {
				t.Errorf("%d icons: the pointer is on the last, and its name isn't there, or another's is", n)
			}
			if f.R != was || f.places[at(f.places, "others/glass")].r != glass {
				t.Errorf("%d icons: the pointer makes it %.0f, it was %.0f", n, f.R, was)
			}
		})
		p.put(-9000, -9000)
		eventually(t, "the name goes with the pointer", func() (ok bool) { s.wait(func() { ok = !says("Program") }); return ok })
		s.wait(func() { s.clickOn(t, p, "tray:"+last) })
		eventually(t, "the click is the program's", func() bool {
			return slices.ContainsFunc(h.all(), func(a core.Action) bool { return a.Kind == "tray" && a.ID == last })
		})
		if a := slices.DeleteFunc(h.all(), func(a core.Action) bool { return a.Kind == "page" }); len(a) != 1 { // that it is open is told too
			t.Errorf("%d icons: %+v", n, a)
		}
		s.Close()
	}
}

// More apps than the tab has room for: the entry with the rest opens the launcher, the one in front shows, the island is left alone.
func TestTooManyByClicks(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	st.Apps = nil
	for i := range 60 {
		st.Apps = append(st.Apps, core.App{ID: fmt.Sprint("a", i), Name: "App", Running: true, Active: i == 59})
	}
	s, h := openReal(t, core.Settings{Style: core.Bar, Rest: core.RestAlways}, st)
	s.wait(func() {
		if b, i := s.surfaces["bar"].R, s.surfaces["island"].R; b.X+b.W > i.X-23.99 || s.nodeOf("app:a59") == nil || s.nodeOf("more") == nil {
			t.Errorf("the tab is %.0f, the island %.0f, the entry %v", b, i, s.nodeOf("more") != nil)
		}
		s.clickOn(t, p, "more")
		if !slices.Equal(s.desk.Open, []string{core.PanelLauncher}) {
			t.Errorf("the entry opens %v", s.desk.Open)
		}
		s.desk.closeAll()
		s.update()
	})
	time.Sleep(50 * time.Millisecond)
	s.wait(func() { procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyApp), 1) })
	eventually(t, "Win+1 is the first app", h.did(core.Action{Kind: "app", ID: core.DockApps(st)[0].ID}))
}
