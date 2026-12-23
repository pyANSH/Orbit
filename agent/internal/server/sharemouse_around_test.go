// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// aroundEnv is a Windows PC with a screen above its main one, the PC "z" (system zOS) with two displays side by side,
// and two phones.
type aroundEnv struct {
	*env
	t    *testing.T
	devs []model.Device
}

func asWindows(t *testing.T) {
	t.Helper()
	old := goos
	goos = "windows"
	t.Cleanup(func() { goos = old })
}

func newAround(t *testing.T, zOS string) *aroundEnv {
	asWindows(t)
	a := &aroundEnv{t: t, devs: []model.Device{
		{ID: "z", Name: "Z", Kind: "laptop", OS: zOS, Source: "agent", Agent: true, Online: true},
		{ID: "m07", Name: "M07", Kind: "phone", OS: "android", Source: "report", Online: true},
		{ID: "q", Name: "Q", Kind: "phone", OS: "android", Source: "report", Online: true},
	}}
	useShareHost(t, &fakeShareHost{mons: []platform.Monitor{
		{Index: 0, Width: 1920, Height: 1080, Primary: true}, {Index: 1, Y: -1080, Width: 1920, Height: 1080}}},
		func() []model.Device { return a.devs })
	a.env = newEnv(t, nil)
	a.srv.smState()
	a.pair(t, "z", "laptop", "100.64.1.7")
	a.pair(t, "m07", "phone", "100.64.1.8")
	a.pair(t, "q", "phone", "100.64.1.9")
	a.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == "z" {
				c.Devices[i].OS = zOS
			}
		}
		c.ShareMouse.Places = []config.SharePlace{{ID: "m07", Screen: 1, Edge: "left", At: 120}, {ID: "q", Screen: 0, Edge: "right", At: 120}}
		c.ShareMouse.Spots = []config.ShareSpot{{ID: "z", X: 1920, Y: 108, T: 5}}
		return nil
	})
	a.says(shareDisp{0, 0, 1920, 1080}, shareDisp{1920, 0, 1920, 1080})
	return a
}

func (a *aroundEnv) says(ds ...shareDisp) { a.srv.shareSetDesk("z", shareLine{DS: ds, DSc: 1}) }

func (a *aroundEnv) get(id string) shareDeviceJSON {
	a.t.Helper()
	w := a.req("GET", "/api/sharemouse", local, "s", "")
	var v smView
	json.Unmarshal(w.Body.Bytes(), &v)
	for _, d := range v.Devices {
		if d.ID == id {
			return d
		}
	}
	a.t.Fatalf("no %s in %+v", id, v.Devices)
	return shareDeviceJSON{}
}

func (a *aroundEnv) put(want int, code, body string) {
	a.t.Helper()
	w := a.req("PUT", "/api/sharemouse", local, "s", body)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != want || code != "" && m["code"] != code {
		a.t.Fatalf("put %s: %d %v, want %d %s", body, w.Code, m, want, code)
	}
}

// links is where the mouse can go now, as the reconcile has it.
func (a *aroundEnv) links(id string) []sharemouse.Link {
	cfg, devs, screens := a.cfg.Get(), a.srv.shareDevices(), a.srv.shareScreens()
	phones := phonePlaces(cfg.ShareMouse.Places, devs)
	plane := a.srv.sharePlane(cfg, devs, screens)
	ls := sharePhoneLinks(screens, devs, plane, phones, a.srv.shareTiles(devs, phones))
	ls = append(ls, sharemouse.WorldLinks("z", screens, plane["z"].rects, ls)...)
	return slices.DeleteFunc(ls, func(l sharemouse.Link) bool { return l.ID != id })
}

const spotZ = `{"id":"z","x":1920,"y":108%s}`

// The arrangement of the bug: Q's stored side is where Z lies. Q is shown beside, Z can be reached, and nothing stored
// is rewritten.
func TestAroundClashOnLoad(t *testing.T) {
	a := newAround(t, "windows")
	z, q, m := a.get("z"), a.get("q"), a.get("m07")
	if !z.Around || z.Own != nil || z.Spot == nil || *z.Spot != (sharePointJSON{1920, 108}) || len(z.Displays) != 2 {
		t.Fatalf("Z %+v", z)
	}
	if *m.Place != (sharePlaceJSON{1, "left", 120, ""}) || *q.Place != (sharePlaceJSON{1, "right", 120, ""}) {
		t.Fatalf("M07 %+v, Q %+v", m.Place, q.Place)
	}
	if len(a.links("z")) == 0 || len(a.links("q")) == 0 {
		t.Fatal("not both reachable")
	}
	if p := a.cfg.Get().ShareMouse.Places[1]; p.Screen != 0 || p.At != 120 {
		t.Fatalf("rewritten: %+v", p)
	}
}

func TestAroundPhoneAtTheOtherPC(t *testing.T) {
	a := newAround(t, "windows")
	z := fmt.Sprintf(spotZ, "")
	a.put(200, "", `{"places":[{"id":"q","on":"z","screen":1,"edge":"right","at":100}],"spots":[`+z+`]}`)
	if q := a.get("q"); *q.Place != (sharePlaceJSON{1, "right", 100, "z"}) {
		t.Fatalf("Q %+v", q.Place)
	}
	if l := a.links("q"); len(l) != 1 || l[0].On != "z" {
		t.Fatalf("links %+v", l)
	}
	// Between Z's displays, or against this PC where Z lies: refused.
	a.put(400, "", `{"places":[{"id":"q","on":"z","screen":0,"edge":"right","at":100}],"spots":[`+z+`]}`)
	a.put(400, "", `{"places":[{"id":"q","screen":0,"edge":"right","at":100}],"spots":[`+z+`]}`)
	a.put(400, "", `{"places":[{"id":"q","on":"nobody","screen":0,"edge":"right","at":100}],"spots":[`+z+`]}`)
	// Z off: the phone stays where it is, and Z's displays are known after a restart too.
	a.devs[0].Online = false
	st := a.srv.smState()
	st.mu.Lock()
	delete(st.desks, "z")
	delete(st.sizes, "z")
	st.mu.Unlock()
	if q := a.get("q"); *q.Place != (sharePlaceJSON{1, "right", 100, "z"}) || len(a.get("z").Displays) != 2 {
		t.Fatalf("Z off: Q %+v", q.Place)
	}
	// Z has one display now: at that one. Both again: as before.
	a.says(shareDisp{0, 0, 1920, 1080})
	if q := a.get("q"); q.Place == nil || q.Place.On == "z" && q.Place.Screen != 0 {
		t.Fatalf("one display: %+v", q.Place)
	}
	a.says(shareDisp{0, 0, 1920, 1080}, shareDisp{1920, 0, 1920, 1080})
	if q := a.get("q"); *q.Place != (sharePlaceJSON{1, "right", 100, "z"}) {
		t.Fatalf("both again: %+v", q.Place)
	}
	// Z unpaired: the phone is at this PC.
	a.cfg.Update(func(c *config.Config) error {
		c.Devices = slices.DeleteFunc(c.Devices, func(d config.Device) bool { return d.ID == "z" })
		return nil
	})
	if q := a.get("q"); q.Place == nil || q.Place.On != "" {
		t.Fatalf("Z unpaired: %+v", q.Place)
	}
}

func TestAroundLayout(t *testing.T) {
	a := newAround(t, "windows")
	// Swapped: Z's screen 2 beside this PC, screen 1 right of it.
	swap := fmt.Sprintf(spotZ, `,"displays":[{"x":1920,"y":0},{"x":0,"y":0}]`)
	a.put(200, "", `{"places":[],"spots":[`+swap+`]}`)
	z := a.get("z")
	if z.Displays[0].X != 1920 || z.Displays[1].X != 0 || len(z.Own) != 2 || z.Own[0].X != 0 || *z.Spot != (sharePointJSON{1920, 108}) {
		t.Fatalf("swapped: %+v", z)
	}
	sp := a.cfg.Get().ShareMouse.Spots[0]
	// The same again, and with the displays left out: nothing newer.
	a.put(200, "", `{"places":[],"spots":[`+swap+`]}`)
	a.put(200, "", `{"places":[],"spots":[`+fmt.Sprintf(spotZ, "")+`]}`)
	if now := a.cfg.Get().ShareMouse.Spots[0]; now != sp || a.get("z").Own == nil {
		t.Fatalf("changed: %+v → %+v", sp, now)
	}
	// Z hears a place that is right for its screens as its Windows has them: against this PC, not on it.
	line, ok := a.srv.shareSpotLine("z")
	if !ok || line.TS != sp.T {
		t.Fatalf("line %+v", line)
	}
	told := sharemouse.Spot{X: line.DX, Y: line.DY}
	rs := a.srv.smState().deskOf("z").On(told, 1)
	if screens := a.srv.shareScreens(); sharemouse.OnScreens(screens, rs) || len(sharemouse.WorldLinks("z", screens, rs, nil)) == 0 {
		t.Fatalf("Z told %+v", told)
	}
	// On two sides of this PC.
	a.put(200, "", `{"places":[],"spots":[{"id":"z","x":-1920,"y":0,"displays":[{"x":0,"y":0},{"x":3840,"y":0}]}]}`)
	if z := a.get("z"); z.Displays[1].X != 3840 || len(a.links("z")) != 2 {
		t.Fatalf("two sides: %+v, %+v", z, a.links("z"))
	}
	// One that nothing touches, one on a screen, a wrong number: refused.
	a.put(400, "apart", `{"places":[],"spots":[{"id":"z","x":-1920,"y":0,"displays":[{"x":0,"y":0},{"x":5000,"y":0}]}]}`)
	a.put(400, "apart", `{"places":[],"spots":[{"id":"z","x":-1920,"y":2000}]}`)
	a.put(400, "overlap", `{"places":[],"spots":[{"id":"z","x":-1920,"y":0,"displays":[{"x":0,"y":0},{"x":1920,"y":0}]}]}`)
	a.put(400, "bad", `{"places":[],"spots":[{"id":"z","x":-1920,"y":0,"displays":[{"x":0,"y":0}]}]}`)
	// Another number of displays: Z's own layout, on nothing. The same ones back: the person's.
	a.says(shareDisp{0, 0, 1920, 1080})
	if z := a.get("z"); len(z.Displays) != 1 || z.Own != nil {
		t.Fatalf("one display: %+v", z)
	}
	a.says(shareDisp{1920, 0, 1920, 1080}, shareDisp{0, 0, 1920, 1080}) // (in another order)
	if z := a.get("z"); z.Own == nil || z.Displays[0].X != 3840 || z.Displays[1].X != 0 {
		t.Fatalf("both again: %+v", z)
	}
	// Back to its own.
	a.put(200, "", `{"places":[],"spots":[`+fmt.Sprintf(spotZ, `,"displays":[]`)+`]}`)
	if z := a.get("z"); z.Own != nil || z.Displays[0].X != 1920 || a.cfg.Get().ShareMouse.Layouts[0].At != nil {
		t.Fatalf("own: %+v", z)
	}
}

// An arrangement made on the other PC is of its own layout: a newer one replaces what was laid out here.
func TestAroundNewerArrangementThere(t *testing.T) {
	a := newAround(t, "windows")
	a.put(200, "", `{"places":[],"spots":[`+fmt.Sprintf(spotZ, `,"displays":[{"x":1920,"y":0},{"x":0,"y":0}]`)+`]}`)
	a.srv.shareSpotHeard("z", "Z", shareLine{DX: -1920, DY: 0, TS: 4})
	if a.get("z").Own == nil {
		t.Fatal("an older one counted")
	}
	a.srv.shareSpotHeard("z", "Z", shareLine{DX: -1920, DY: 0, TS: a.cfg.Get().ShareMouse.Spots[0].T + 1})
	if z := a.get("z"); z.Own != nil || *z.Spot != (sharePointJSON{1920, 0}) {
		t.Fatalf("%+v", z)
	}
}

// A Mac beside a Windows PC keeps the older rules: its own layout, phones at this PC only, and nothing new stored.
func TestAroundMacUnchanged(t *testing.T) {
	a := newAround(t, "darwin")
	z, q := a.get("z"), a.get("q")
	if z.Around || z.Own != nil || *z.Spot != (sharePointJSON{1920, 108}) || *q.Place != (sharePlaceJSON{0, "right", 120, ""}) {
		t.Fatalf("Z %+v, Q %+v", z, q.Place)
	}
	a.put(200, "", `{"places":[{"id":"q","screen":0,"edge":"right","at":120}],"spots":[`+fmt.Sprintf(spotZ, `,"displays":[{"x":1920,"y":0},{"x":0,"y":0}]`)+`]}`)
	if z := a.get("z"); z.Displays[0].X != 0 || z.Own != nil || a.cfg.Get().ShareMouse.Layouts != nil {
		t.Fatalf("a Mac laid out: %+v", z)
	}
	// "on" says nothing here: the side is this PC's.
	a.put(200, "", `{"places":[{"id":"q","on":"z","screen":1,"edge":"right","at":120}],"spots":[`+fmt.Sprintf(spotZ, "")+`]}`)
	if q := a.get("q"); *q.Place != (sharePlaceJSON{1, "right", 120, ""}) {
		t.Fatalf("Q %+v", q.Place)
	}
}

// What is drawn is what is crossed: a position on a display as drawn is the same position on it in that PC's desktop.
func TestPCLinkMoveRemaps(t *testing.T) {
	l := &pcLink{out: make(chan shareLine, 4)}
	l.setTile(sharemouse.Size{W: 3840, H: 1080})
	l.desk.Store(&sharemouse.Size{W: 3840, H: 1080})
	own := []sharemouse.Rect{{X: 0, Y: 0, W: 1920, H: 1080}, {X: 1920, Y: 0, W: 1920, H: 1080}}
	l.remap.Store(sharemouse.NewRemap([]sharemouse.Rect{{X: 3840, Y: 108, W: 1920, H: 1080}, {X: 1920, Y: 108, W: 1920, H: 1080}}, own))
	for _, c := range [][2]int{{10, 1930}, {1930, 10}} {
		l.Move(sharemouse.FPoint{X: float64(c[0]), Y: 500}, 1)
		if m := <-l.out; m.T != "pos" || m.X != c[1] || m.Y != 500 || m.B != 1 {
			t.Fatalf("%d drawn: %+v, want x %d", c[0], m, c[1])
		}
	}
	l.remap.Store(nil)
	l.Move(sharemouse.FPoint{X: 10, Y: 500}, 0)
	if m := <-l.out; m.X != 10 {
		t.Fatalf("own layout: %+v", m)
	}
}

// "Will ask first" goes away when the person allows it in this PC's settings while the link is open; only then, and
// not for a Mac.
func TestShareAllowedWhileLinked(t *testing.T) {
	for _, os := range []string{"windows", "darwin"} {
		t.Run(os, func(t *testing.T) {
			asWindows(t)
			useShareHost(t, &fakeShareHost{}, nil)
			f := newShareFeat(t, &fakeScreen{})
			f.cfg.Update(func(c *config.Config) error {
				for i := range c.Devices {
					if c.Devices[i].ID == "lap1" {
						c.Devices[i].OS = os
					}
				}
				return nil
			})
			f.srv.setPerm("lap1", auth.PermScreenControl, auth.Ask)
			c := dialIn(t, inServer(t, f, "lap1").URL)
			if h := c.next(t); h.Consent != "ask" {
				t.Fatalf("hello %+v", h)
			}
			got := make(chan shareLine, 8)
			go func() {
				for {
					m, ok := readShareLine(c.br)
					if !ok {
						return
					}
					if m.T == "consent" {
						got <- m
					}
				}
			}()
			select {
			case m := <-got:
				t.Fatalf("still to ask: %+v", m)
			case <-time.After(700 * time.Millisecond):
			}
			f.srv.setPerm("lap1", auth.PermScreenControl, auth.Allow)
			select {
			case m := <-got:
				if !m.OK || os != "windows" {
					t.Fatalf("%+v", m)
				}
			case <-time.After(1500 * time.Millisecond):
				if os == "windows" {
					t.Fatal("not told")
				}
			}
		})
	}
}
