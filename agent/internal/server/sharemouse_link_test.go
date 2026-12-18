// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// The mouse going to another PC makes the link ping at once: the answer is due within sharemouse.DeadDevice, and an
// idle link otherwise only pings every sharePingIdle (the visit used to end as "the device stopped answering").
func TestPCLinkPingsWhenTheMouseArrives(t *testing.T) {
	l := &pcLink{wake: make(chan struct{}, 1), out: make(chan shareLine, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.pinger(ctx)
	time.Sleep(20 * time.Millisecond) // the pinger is in its idle wait
	l.entered.Store(true)
	l.wake <- struct{}{}
	for i := 0; i < 2; i++ { // the first at once, the next after sharePing
		select {
		case m := <-l.out:
			if m.T != "ping" {
				t.Fatalf("sent %q", m.T)
			}
		case <-time.After(sharemouse.DeadDevice / 2):
			t.Fatalf("ping %d didn't come in time", i+1)
		}
	}
}

func TestMergeLine(t *testing.T) {
	var b []shareLine
	for _, m := range []shareLine{
		{T: "pos", X: 1}, {T: "pos", X: 2}, {T: "pos", X: 3, B: 1}, {T: "pos", X: 4, B: 1}, {T: "key", VK: 65},
		{T: "pos", X: 5, B: 1}, {T: "wheel", DY: 0.25, P: true}, {T: "wheel", DY: 0.5, P: true}, {T: "wheel", DY: 1},
	} {
		b = mergeLine(b, m)
	}
	want := []shareLine{{T: "pos", X: 2}, {T: "pos", X: 4, B: 1}, {T: "key", VK: 65}, {T: "pos", X: 5, B: 1},
		{T: "wheel", DY: 0.75, P: true}, {T: "wheel", DY: 1}}
	if len(b) != len(want) {
		t.Fatalf("merged to %+v", b)
	}
	for i := range want {
		if b[i].T != want[i].T || b[i].X != want[i].X || b[i].B != want[i].B || b[i].DY != want[i].DY || b[i].P != want[i].P {
			t.Fatalf("line %d: %+v, want %+v", i, b[i], want[i])
		}
	}
}

// A position of the tile here goes out as the matching pixel of the other PC's desktop.
func TestPCLinkMoveScalesToTheDesktop(t *testing.T) {
	l := &pcLink{out: make(chan shareLine, 4)}
	l.tile.Store(&sharemouse.Size{W: 3840, H: 2160}) // a 1920 × 1080 PC beside a Retina screen
	l.desk.Store(&sharemouse.Size{W: 1920, H: 1080})
	l.Move(sharemouse.FPoint{X: 1000, Y: 500}, 1)
	l.Move(sharemouse.FPoint{X: 3839, Y: 2159}, 0)
	if m := <-l.out; m.X != 500 || m.Y != 250 || m.B != 1 {
		t.Fatalf("sent %+v", m)
	}
	if m := <-l.out; m.X != 1919 || m.Y != 1079 {
		t.Fatalf("far corner sent %+v", m)
	}
}

// Another PC's tile is its desktop in its own logical units at this screen's scale; pixel for pixel when it didn't say.
func TestPCTileIsLogical(t *testing.T) {
	st := &shareState{sizes: map[string]sharemouse.Size{}, logical: map[string]sharemouse.Size{}}
	d := shareDevice{}
	d.dev.ID = "pc"
	st.sizes["pc"] = sharemouse.Size{W: 1920, H: 1080}
	if got := st.tile(d, 2); got != (sharemouse.Size{W: 1920, H: 1080}) {
		t.Fatalf("no logical size: %v", got)
	}
	st.logical["pc"] = sharemouse.Size{W: 1920, H: 1080}
	if got := st.tile(d, 2); got != (sharemouse.Size{W: 3840, H: 2160}) {
		t.Fatalf("beside a Retina screen: %v", got)
	}
	st.sizes["pc"], st.logical["pc"] = sharemouse.Size{W: 3840, H: 2160}, sharemouse.Size{W: 1920, H: 1080}
	if got := st.tile(d, 1); got != (sharemouse.Size{W: 1920, H: 1080}) {
		t.Fatalf("a Retina Mac beside a plain screen: %v", got)
	}
}

func TestLogicalSize(t *testing.T) {
	mons := []platform.Monitor{{Width: 2560, Height: 1664, Primary: true, Scale: 2}, {X: 0, Y: -2160, Width: 3840, Height: 2160, Scale: 2}}
	if got := logicalSize(mons, sharemouse.Size{W: 3840, H: 3824}); got != (sharemouse.Size{W: 1920, H: 1912}) {
		t.Fatalf("got %v", got)
	}
	if got := logicalSize([]platform.Monitor{{Width: 1920, Height: 1080}}, sharemouse.Size{W: 1920, H: 1080}); got != (sharemouse.Size{W: 1920, H: 1080}) {
		t.Fatalf("unknown scale: %v", got)
	}
}

// Smooth scrolling goes in as it comes where the system takes parts of a notch; whole notches are saved up as before.
func TestShareInFineWheel(t *testing.T) {
	in := &shareInSession{}
	if evs := in.wheel(0, 0.4, false); evs != nil {
		t.Fatalf("part of a notch went in as a notch: %+v", evs)
	}
	if evs := in.wheel(0, 0.7, false); len(evs) != 1 || evs[0].Kind != "scroll" || evs[0].DY != 1 {
		t.Fatalf("whole notch: %+v", evs)
	}
	per := platform.FineWheelPerNotch
	evs := in.wheel(0, 0.25, true)
	if per == 0 {
		if evs != nil {
			t.Fatalf("no fine wheel here, yet %+v", evs)
		}
		return
	}
	if len(evs) != 1 || evs[0].Kind != "wheel" || evs[0].DY != per/4 {
		t.Fatalf("fine: %+v (per notch %d)", evs, per)
	}
}

// Another PC lies on the plane: PUT "spots" puts the top left of its displays at a point of this PC's desktop.
func TestSharePlaneAPI(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, func() []model.Device {
		return []model.Device{
			{ID: "self1", Name: "Desk", Kind: "pc", Source: "self", Agent: true, Online: true},
			{ID: "peer1", Name: "Peer PC", Kind: "pc", OS: "windows", Source: "agent", Agent: true, Online: true},
		}
	})
	e := newEnv(t, nil)
	e.srv.smState()
	get := func() shareDeviceJSON {
		w := e.req("GET", "/api/sharemouse", local, "s", "")
		var v smView
		json.Unmarshal(w.Body.Bytes(), &v)
		if len(v.Devices) != 1 {
			t.Fatalf("devices %+v", v.Devices)
		}
		return v.Devices[0]
	}
	put := func(body string) (int, map[string]any) {
		w := e.req("PUT", "/api/sharemouse", local, "s", body)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	if d := get(); !d.Free || d.Spot != nil || len(d.Displays) != 1 || d.Tile != (shareSizeJSON{1920, 1080}) {
		t.Fatalf("not placed yet: %+v", d)
	}
	// Left of the big screen (2560 × 1440 at 0, 0), tops in line.
	if code, m := put(`{"places":[],"spots":[{"id":"peer1","x":-1920,"y":0}]}`); code != 200 {
		t.Fatalf("put %d %v", code, m)
	}
	if d := get(); d.Spot == nil || *d.Spot != (sharePointJSON{-1920, 0}) {
		t.Fatalf("placed: %+v", d.Spot)
	}
	sp := e.cfg.Get().ShareMouse.Spots
	if len(sp) != 1 || sp[0].X != -1920 || sp[0].Y != 0 || sp[0].T <= 0 || sp[0].Off {
		t.Fatalf("stored %+v", sp)
	}
	// Saved again where it is: not a newer arrangement.
	put(`{"places":[],"spots":[{"id":"peer1","x":-1920,"y":0}]}`)
	if again := e.cfg.Get().ShareMouse.Spots; again[0].T != sp[0].T {
		t.Fatalf("an unmoved PC got a new time: %d → %d", sp[0].T, again[0].T)
	}
	// On top of a screen: refused, nothing changes.
	if code, m := put(`{"spots":[{"id":"peer1","x":100,"y":100}]}`); code != 400 || m["code"] != "overlap" {
		t.Fatalf("on a screen: %d %v", code, m)
	}
	if code, m := put(`{"spots":[{"id":"nobody","x":-1920,"y":0}]}`); code != 400 || m["code"] != "unknown" {
		t.Fatalf("an unknown PC: %d %v", code, m)
	}
	if d := get(); d.Spot == nil || d.Spot.X != -1920 {
		t.Fatal("a refusal changed the arrangement")
	}
	// Taken out: kept as taken out, so the other PC's older arrangement doesn't bring it back.
	put(`{"spots":[]}`)
	if d := get(); d.Spot != nil {
		t.Fatalf("still placed: %+v", d.Spot)
	}
	if off := e.cfg.Get().ShareMouse.Spots; len(off) != 1 || !off[0].Off || off[0].T <= sp[0].T {
		t.Fatalf("taken out: %+v", off)
	}
}

// The two PCs hold one arrangement: the newer one, told over the link, seen from the other side.
func TestShareSpotMirrors(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	f := newShareFeat(t, &fakeScreen{})
	ts := inServer(t, f, "lap1")
	c := dialIn(t, ts.URL)
	hello := c.next(t)
	if len(hello.DS) != 2 || hello.DS[1] != (shareDisp{64, 0, 32, 32}) || hello.DSc != 1 {
		t.Fatalf("the hello says every display: %+v", hello)
	}
	spot := func() config.ShareSpot {
		sp, _ := spotOf(f.cfg.Get().ShareMouse.Spots, "lap1")
		return sp
	}
	wait := func(what string, ok func(config.ShareSpot) bool) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); !ok(spot()); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, spot())
			}
		}
	}
	c.send(t, shareLine{T: "spot", DX: 100, DY: -50, TS: 5})
	wait("took the arrangement", func(sp config.ShareSpot) bool { return sp.X == -100 && sp.Y == 50 && sp.T == 5 && !sp.Off })
	c.send(t, shareLine{T: "spot", DX: 700, DY: 700, TS: 3}) // older: ignored
	c.send(t, shareLine{T: "spot", TS: 9, Off: true})
	wait("taken out", func(sp config.ShareSpot) bool { return sp.Off && sp.T == 9 })
	// A new link hears what this PC holds.
	c2 := dialIn(t, ts.URL)
	if m := c2.next(t); m.T != "hello" {
		t.Fatalf("%+v", m)
	}
	if m := c2.next(t); m.T != "spot" || !m.Off || m.TS != 9 {
		t.Fatalf("the arrangement after the hello: %+v", m)
	}
}

// This PC's own screens dragged in the arrangement: the system moves them, and a PC placed beside them stays where
// it is drawn (its spot moves the other way when the main screen is the one that moved).
func TestShareMoveScreens(t *testing.T) {
	// A MacBook (main, 2940 × 1912 pixels, 2 to a unit) under a monitor (3840 × 2160), left sides in line.
	host := &fakeShareHost{mons: []platform.Monitor{
		{Index: 0, Width: 2940, Height: 1912, Primary: true, Scale: 2},
		{Index: 1, X: 0, Y: -2160, Width: 3840, Height: 2160, Scale: 2},
	}}
	var moved map[int]sharemouse.Point
	host.arrange = func(at map[int]sharemouse.Point) error {
		host.mu.Lock()
		defer host.mu.Unlock()
		moved = at
		// as macOS does: the main screen stays at 0, 0 and the others move the other way
		d := at[0]
		host.mons = slices.Clone(host.mons)
		for i := range host.mons {
			if p, ok := at[host.mons[i].Index]; ok {
				host.mons[i].X, host.mons[i].Y = p.X, p.Y
			}
			host.mons[i].X -= d.X
			host.mons[i].Y -= d.Y
		}
		return nil
	}
	useShareHost(t, host, func() []model.Device {
		return []model.Device{
			{ID: "self1", Name: "Desk", Kind: "pc", Source: "self", Agent: true, Online: true},
			{ID: "peer1", Name: "Peer PC", Kind: "pc", OS: "windows", Source: "agent", Agent: true, Online: true},
		}
	})
	e := newEnv(t, nil)
	e.srv.smState()
	put := func(body string) (int, map[string]any) {
		w := e.req("PUT", "/api/sharemouse", local, "s", body)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	w := e.req("GET", "/api/sharemouse", local, "s", "")
	var v smView
	json.Unmarshal(w.Body.Bytes(), &v)
	if !v.Arrange {
		t.Fatal("the view doesn't say the screens can be moved")
	}
	// The other PC right of the monitor, tops in line (given in pixels, kept in units: half of them).
	if code, m := put(`{"spots":[{"id":"peer1","x":3840,"y":-2160}]}`); code != 200 {
		t.Fatalf("put %d %v", code, m)
	}
	before, _ := spotOf(e.cfg.Get().ShareMouse.Spots, "peer1")
	if before.X != 1920 || before.Y != -1080 {
		t.Fatalf("placed at %+v", before)
	}
	// On top of the monitor: refused, nothing asked of the system.
	if code, m := put(`{"screens":[{"index":0,"x":0,"y":-400}]}`); code != 400 || m["code"] != "overlap" || moved != nil {
		t.Fatalf("on another screen: %d %v %v", code, m, moved)
	}
	// The MacBook under the middle of the monitor and the PC together.
	if code, m := put(`{"screens":[{"index":0,"x":2370,"y":0},{"index":1,"x":0,"y":-2160}]}`); code != 200 {
		t.Fatalf("move %d %v", code, m)
	}
	if len(moved) != 1 || moved[0] != (sharemouse.Point{X: 2370, Y: 0}) {
		t.Fatalf("asked of the system: %v", moved)
	}
	after, _ := spotOf(e.cfg.Get().ShareMouse.Spots, "peer1")
	if after.X != 735 || after.Y != -1080 || after.T <= before.T || after.Off {
		t.Fatalf("the PC didn't stay where it is drawn: %+v (was %+v)", after, before)
	}
	// The PC lies against both screens now. The monitor alone moves away from it: the PC stays (its spot is from
	// the main screen).
	moved = nil
	if code, m := put(`{"screens":[{"index":1,"x":-2770,"y":-2160}]}`); code != 200 {
		t.Fatalf("move %d %v", code, m)
	}
	still, _ := spotOf(e.cfg.Get().ShareMouse.Spots, "peer1")
	if moved[1] != (sharemouse.Point{X: -2770, Y: -2160}) || still != after {
		t.Fatalf("the monitor alone: %v, %+v → %+v", moved, after, still)
	}
	// A screen onto the PC: refused.
	moved = nil
	if code, m := put(`{"screens":[{"index":1,"x":0,"y":-2160}]}`); code != 400 || m["code"] != "overlap" || moved != nil {
		t.Fatalf("onto the PC: %d %v %v", code, m, moved)
	}
	// The PC against the monitor alone (left of it, tops in line): it goes along when the monitor moves.
	if code, m := put(`{"spots":[{"id":"peer1","x":-6610,"y":-2160}]}`); code != 200 {
		t.Fatalf("put %d %v", code, m)
	}
	if code, m := put(`{"screens":[{"index":1,"x":-1770,"y":-2160}]}`); code != 200 {
		t.Fatalf("move %d %v", code, m)
	}
	if went, _ := spotOf(e.cfg.Get().ShareMouse.Spots, "peer1"); went.X != -2805 || went.Y != -1080 {
		t.Fatalf("the PC didn't go along with its screen: %+v", went)
	}
	// Where the system doesn't let Orbit: said so.
	host.mu.Lock()
	host.arrange = nil
	host.mu.Unlock()
	if code, _ := put(`{"screens":[{"index":1,"x":0,"y":-2160}]}`); code != 400 {
		t.Fatalf("moved where it can't be: %d", code)
	}
}

// A trackpad gesture from the other PC becomes what this system does for the same thing.
func TestShareGestureInput(t *testing.T) {
	vks := func(g string) (out []uint16) {
		for _, k := range gestureKeys("windows", g) {
			out = append(out, k.VK)
		}
		return
	}
	for g, want := range map[string][]uint16{
		sharemouse.GOverview:   {0x5B, 0x09},
		sharemouse.GDesktop:    {0x5B, 0x44},
		sharemouse.GSpaceLeft:  {0xA2, 0x5B, 0x25},
		sharemouse.GSpaceRight: {0xA2, 0x5B, 0x27},
		sharemouse.GLauncher:   {0x5B},
		sharemouse.GSmartZoom:  {0xA2, 0x30},
	} {
		if got := vks(g); !slices.Equal(got, want) {
			t.Errorf("%s on Windows: %#x, want %#x", g, got, want)
		}
	}
	if gestureKeys("windows", "nonsense") != nil || gestureKeys("plan9", sharemouse.GOverview) != nil {
		t.Error("keys for nothing")
	}
	// A pinch adds up: nothing until a notch's worth, then Ctrl + the wheel, and what is left over is kept.
	in := &shareInSession{}
	if evs := in.gesture("windows", sharemouse.GZoom, gestureZoomStep/2); evs != nil {
		t.Fatalf("half a notch: %+v", evs)
	}
	evs := in.gesture("windows", sharemouse.GZoom, gestureZoomStep*2)
	if len(evs) != 3 || evs[0].Kind != "keydown" || evs[1].Kind != "scroll" || evs[1].DY != 2 || evs[2].Kind != "keyup" {
		t.Fatalf("two and a half notches: %+v", evs)
	}
	if evs := in.gesture("windows", sharemouse.GZoom, -gestureZoomStep*1.6); len(evs) != 3 || evs[1].DY != -1 {
		t.Fatalf("back out: %+v", evs)
	}
	if in.gesture("darwin", sharemouse.GZoom, 1) != nil || in.gesture("windows", sharemouse.GZoom, math.NaN()) != nil {
		t.Error("a pinch where there is none to make")
	}
	if evs := in.gesture("windows", sharemouse.GOverview, 0); len(evs) != 1 || evs[0].Kind != "key" || len(evs[0].Keys) != 2 {
		t.Fatalf("overview: %+v", evs)
	}
	// A Mac's Command+Delete: the Delete key on a list of files, Shift+Home then Backspace in text.
	old := shareFocusOnFiles
	defer func() { shareFocusOnFiles = old }()
	shareFocusOnFiles = func() bool { return true }
	if evs := in.gesture("windows", sharemouse.GDeleteBack, 0); len(evs) != 1 || len(evs[0].Keys) != 1 || evs[0].Keys[0].VK != 0x2E {
		t.Fatalf("Command+Delete on files: %+v", evs)
	}
	shareFocusOnFiles = func() bool { return false }
	evs = in.gesture("windows", sharemouse.GDeleteBack, 0)
	if len(evs) != 2 || len(evs[0].Keys) != 2 || evs[0].Keys[1].VK != 0x24 || len(evs[1].Keys) != 1 || evs[1].Keys[0].VK != 0x08 {
		t.Fatalf("Command+Delete in text: %+v", evs)
	}
	if in.gesture("darwin", sharemouse.GDeleteBack, 0) != nil {
		t.Error("a Mac gets the keys themselves")
	}
	// A Mac's Delete key alone: Delete on the files themselves, Backspace everywhere else.
	oldList := shareFocusOnFileList
	defer func() { shareFocusOnFileList = oldList }()
	shareFocusOnFileList = func() (bool, string) { return true, "CabinetWClass > SHELLDLL_DefView > DirectUIHWND" }
	if evs := in.gesture("windows", sharemouse.GDelete, 0); len(evs) != 1 || len(evs[0].Keys) != 1 || evs[0].Keys[0].VK != 0x2E {
		t.Fatalf("Delete on files: %+v", evs)
	}
	for _, what := range []string{"", "CabinetWClass > CabinetWClass > Edit"} {
		shareFocusOnFileList = func() (bool, string) { return false, what }
		if evs := in.gesture("windows", sharemouse.GDelete, 0); len(evs) != 1 || len(evs[0].Keys) != 1 || evs[0].Keys[0].VK != 0x08 {
			t.Fatalf("Delete in %q: %+v", what, evs)
		}
	}
}
