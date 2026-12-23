// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"math"
	"slices"
	"sync/atomic"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// The other PCs on the plane (internal/sharemouse/world.go): every PC says its displays in its hello, this PC keeps
// where each PC's desktop lies beside its own (config.ShareSpot) and the two PCs tell each other, so both hold one
// arrangement: the newest one a person made, on either PC.

// shareMaxDisplays: more displays than a PC has (a bound on what a hello may say).
const shareMaxDisplays = 32

// shareDisp is one display in a hello or size message: the PC's own desktop pixels.
type shareDisp struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// primaryScale is the primary monitor's pixels to one of the system's own units (1 when it doesn't say).
func primaryScale(mons []platform.Monitor) float64 {
	scale := 1.0
	for i, m := range mons {
		if m.Primary || i == 0 {
			scale = m.LogicalScale()
		}
		if m.Primary {
			break
		}
	}
	return scale
}

// deskSays is this PC's displays and scale for a hello or size message.
func deskSays(mons []platform.Monitor) ([]shareDisp, float64) {
	out := make([]shareDisp, 0, len(mons))
	for _, m := range mons {
		out = append(out, shareDisp{m.X, m.Y, m.Width, m.Height})
	}
	return out, primaryScale(mons)
}

// shareScale is this PC's pixels to one of its own units.
func (s *Server) shareScale() float64 {
	if s.opt.Demo {
		return 1
	}
	mons, _ := s.smState().host.Monitors()
	return primaryScale(mons)
}

// shareSetDesk records the displays a PC said (nothing when the message has none: an Orbit from before).
func (s *Server) shareSetDesk(id string, m shareLine) {
	if len(m.DS) == 0 || len(m.DS) > shareMaxDisplays {
		return
	}
	d := sharemouse.Desk{Scale: m.DSc}
	for _, r := range m.DS {
		if r.W < 16 || r.H < 16 || r.W > 65536 || r.H > 65536 || r.X < -1<<20 || r.X > 1<<20 || r.Y < -1<<20 || r.Y > 1<<20 {
			return
		}
		d.Rects = append(d.Rects, sharemouse.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H})
	}
	if !finite(d.Scale) || d.Scale < 0.25 || d.Scale > 16 {
		d.Scale = 1
	}
	st := s.smState()
	st.mu.Lock()
	old := st.desks[id]
	changed := old.Scale != d.Scale || !slices.Equal(old.Rects, d.Rects)
	st.desks[id] = d
	st.mu.Unlock()
	s.shareKeepDesk(id, d) // (sharemouse_around.go)
	if changed {
		logf("sharemouse: %s has %d display(s), %v pixels to a unit: %v", id, len(d.Rects), d.Scale, d.Rects)
		s.shareKick()
	}
}

// deskOf is PC id's desktop as it last said (one display of the size it said, or the default one, until it does).
func (st *shareState) deskOf(id string) sharemouse.Desk {
	st.mu.Lock()
	defer st.mu.Unlock()
	if d := st.desks[id]; d.Known() {
		return d
	}
	return sharemouse.OneDisplay(st.sizes[id], st.logical[id])
}

// planePC is one PC on the plane.
type planePC struct {
	spot  sharemouse.Spot
	t     int64             // when a person arranged it (0: an arrangement from before the plane)
	rects []sharemouse.Rect // its displays on this PC's desktop
	// A PC whose displays can be laid out here (sharemouse_around.go): its own desktop, and the corners its displays
	// have in it as the person laid them out (nil: as they are).
	own sharemouse.Desk
	at  []sharemouse.Point
}

func spotOf(spots []config.ShareSpot, id string) (config.ShareSpot, bool) {
	i := slices.IndexFunc(spots, func(sp config.ShareSpot) bool { return sp.ID == id })
	if i < 0 {
		return config.ShareSpot{}, false
	}
	return spots[i], true
}

// sharePlane is where the placed PCs lie: by their spot, or by the side of a screen an arrangement from before the
// plane put them on. A PC taken out of the arrangement, or never put in, isn't in it.
func (s *Server) sharePlane(cfg config.Config, devs []shareDevice, screens []sharemouse.Screen) map[string]planePC {
	st := s.smState()
	scale := s.shareScale()
	out := map[string]planePC{}
	var solid []sharemouse.Rect
	put := func(d shareDevice, desk sharemouse.Desk, spot sharemouse.Spot, t int64) {
		pc := planePC{spot: spot, rects: desk.On(spot, scale)}
		if d.around() {
			pc = s.placeAround(cfg, d, screens, spot, solid)
			solid = append(solid, pc.rects...)
		}
		pc.t = t
		out[d.dev.ID] = pc
	}
	for _, d := range devs {
		if d.phone {
			continue
		}
		desk := st.deskOf(d.dev.ID)
		if sp, ok := spotOf(cfg.ShareMouse.Spots, d.dev.ID); ok {
			if !sp.Off {
				put(d, desk, sharemouse.Spot{X: sp.X, Y: sp.Y}, sp.T)
			}
			continue
		}
		for _, p := range cfg.ShareMouse.Places {
			if p.ID != d.dev.ID {
				continue
			}
			place := sharemouse.Place{ID: p.ID, Screen: p.Screen, Edge: sharemouse.Edge(p.Edge), At: p.At}
			if spot, ok := sharemouse.SpotOfPlace(screens, place, desk, scale); ok {
				put(d, desk, spot, 0)
			}
		}
	}
	return out
}

// phonePlaces is the stored places of the phones in devs (a PC lies on the plane).
func phonePlaces(stored []config.SharePlace, devs []shareDevice) []sharemouse.Place {
	phone := map[string]bool{}
	for _, d := range devs {
		phone[d.dev.ID] = d.phone
	}
	return slices.DeleteFunc(toPlaces(stored), func(p sharemouse.Place) bool { return !phone[p.ID] })
}

// shareSpotJSON is one PC's place in a PUT: the top left of the box round its displays, this PC's desktop pixels.
type shareSpotJSON struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	// Displays (a PC that may be laid out, sharemouse_around.go): where each of its displays lies from there, in GET's
	// order. Missing: as they lie now. None: as its own system has them.
	Displays *[]sharePointJSON `json:"displays"`
}

// shareCheckSpots judges the PCs' places of a PUT and returns the spots to store: every PC in it where it was put,
// every other PC that was on the plane taken out. A place that didn't move keeps its time, so only what a person
// arranged just now counts as newer than the other PC's arrangement.
// layouts is the PCs' layouts to store with them.
func (s *Server) shareCheckSpots(cfg config.Config, in []shareSpotJSON) (out []config.ShareSpot, layouts []config.ShareLayout, err error) {
	if len(in) > config.MaxSharePlaces {
		return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: "That arrangement couldn't be read."}
	}
	st := s.smState()
	devs, screens, scale := s.shareDevices(), s.shareScreens(), s.shareScale()
	names, byID := map[string]string{}, map[string]shareDevice{}
	for _, d := range devs {
		if !d.phone {
			names[d.dev.ID], byID[d.dev.ID] = d.dev.Name, d
		}
	}
	layouts = cfg.ShareMouse.Layouts
	plane := s.sharePlane(cfg, devs, screens)
	now := s.now().UnixMilli()
	newer := func(id string) int64 { // a time after everything this PC has for id
		old, _ := spotOf(cfg.ShareMouse.Spots, id)
		return max(now, old.T+1)
	}
	type put struct {
		id    string
		rects []sharemouse.Rect
	}
	var puts []put
	for _, p := range in {
		name, known := names[p.ID]
		switch {
		case p.ID == "" || !finite(p.X) || !finite(p.Y) || math.Abs(p.X) > 1<<20 || math.Abs(p.Y) > 1<<20:
			return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: "That arrangement couldn't be read."}
		case !known:
			return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeUnknown, Msg: "One of the devices isn't one Orbithread can share the mouse with."}
		case slices.ContainsFunc(puts, func(q put) bool { return q.id == p.ID }):
			return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: "A device is in the arrangement twice."}
		}
		desk := st.deskOf(p.ID)
		at := sharemouse.Point{X: int(math.Round(p.X)), Y: int(math.Round(p.Y))}
		spot := desk.SpotAt(at, scale)
		same := true // its displays lie to each other as before
		if d := byID[p.ID]; d.around() {
			var pc *planePC
			if w, ok := plane[p.ID]; ok {
				pc = &w
			}
			drawn, sp, lay, err := s.shareCheckLayout(cfg, d, p, at, pc)
			if err != nil {
				return nil, nil, err
			}
			desk, spot = drawn, sp
			if p.Displays != nil && (pc == nil || !sameShape(desk.On(spot, scale), pc.rects)) {
				same = false
			}
			if !same || p.Displays != nil && len(*p.Displays) == 0 { // (else what is stored stays, to the pixel)
				layouts = setLayout(layouts, lay)
			}
			if len(lay.At) > 0 && (p.Displays != nil || pc != nil && pc.at != nil) && !sharemouse.Joined(screens, desk.On(spot, scale)) {
				return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeApart, Msg: fmt.Sprintf("Every screen of %s must lie against another screen, or the mouse can't get there.", name)}
			}
		}
		rects := desk.On(spot, scale)
		if sharemouse.OnScreens(screens, rects) {
			return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeOverlap, Msg: fmt.Sprintf("%s can't lie on top of this PC's screens.", name)}
		}
		for _, q := range puts {
			for _, a := range rects {
				for _, b := range q.rects {
					if sharemouse.Overlap(a, b, sharemouse.Touch) {
						return nil, nil, &sharemouse.PlaceError{Code: sharemouse.CodeOverlap, Msg: fmt.Sprintf("%s and %s can't lie on top of each other.", name, names[q.id])}
					}
				}
			}
		}
		puts = append(puts, put{p.ID, rects})
		t := newer(p.ID)
		if was, ok := plane[p.ID]; ok {
			if b := sharemouse.Box(was.rects); same && b.X == at.X && b.Y == at.Y {
				t, spot = was.t, was.spot // where it was
			}
		}
		out = append(out, config.ShareSpot{ID: p.ID, X: spot.X, Y: spot.Y, T: t})
	}
	placed := func(id string) bool { return slices.ContainsFunc(puts, func(q put) bool { return q.id == id }) }
	for _, sp := range cfg.ShareMouse.Spots { // the PCs left out: taken out now, or before
		if placed(sp.ID) {
			continue
		}
		if !sp.Off {
			sp.Off, sp.T = true, newer(sp.ID)
		}
		out = append(out, sp)
	}
	for id := range plane { // … and one that only had a side from before the plane
		if _, has := spotOf(out, id); !has {
			out = append(out, config.ShareSpot{ID: id, T: now, Off: true})
		}
	}
	return out, layouts, nil
}

// sameShape: a is b moved as a whole.
func sameShape(a, b []sharemouse.Rect) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].X-a[0].X != b[i].X-b[0].X || a[i].Y-a[0].Y != b[i].Y-b[0].Y {
			return false
		}
	}
	return true
}

// sharePointAt is one of this PC's screens in a PUT: its new top left, desktop pixels as GET gives them.
type sharePointAt struct {
	Index int `json:"index"`
	X     int `json:"x"`
	Y     int `json:"y"`
}

// shareMoveScreens moves this PC's own screens to where the arrangement was dragged (where the system lets Orbit:
// a Mac). The other PCs stay where they are drawn: the desktop's origin is the primary screen, so when that is the
// one that moved, their spots move the other way, and the other PCs are told.
func (s *Server) shareMoveScreens(in []sharePointAt) error {
	bad := func(msg string) error { return &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: msg} }
	st := s.smState()
	if s.opt.Demo || !st.host.CanArrange() {
		return bad("This PC's own screens can't be moved from here. Use the system's display settings.")
	}
	if s.shareAway() {
		return bad("The mouse is on another device. Bring it back first.")
	}
	screens := s.shareScreens()
	next := slices.Clone(screens)
	at := map[int]sharemouse.Point{}
	for _, p := range in {
		i := slices.IndexFunc(next, func(sc sharemouse.Screen) bool { return sc.Index == p.Index })
		if i < 0 || p.X < -1<<20 || p.X > 1<<20 || p.Y < -1<<20 || p.Y > 1<<20 {
			return bad("That arrangement couldn't be read.")
		}
		if next[i].X != p.X || next[i].Y != p.Y {
			next[i].X, next[i].Y = p.X, p.Y
			at[p.Index] = sharemouse.Point{X: p.X, Y: p.Y}
		}
	}
	if len(at) == 0 {
		return nil
	}
	for i := range next {
		for j := i + 1; j < len(next); j++ {
			a, b := next[i], next[j]
			if sharemouse.Overlap(sharemouse.Rect{X: a.X, Y: a.Y, W: a.W, H: a.H}, sharemouse.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H}, sharemouse.Touch) {
				return &sharemouse.PlaceError{Code: sharemouse.CodeOverlap, Msg: "Two screens can't lie on top of each other."}
			}
		}
	}
	was, _ := sharemouse.Primary(screens)
	now, _ := sharemouse.Primary(next)
	cfg := s.cfg.Get()
	scale := s.shareScale()
	// The PCs as they are drawn now (one placed by a side from before the plane gets a spot here, so it stays there).
	// A PC that lies against a screen that moves, and against no other, goes along with it.
	plane := s.sharePlane(cfg, s.shareDevices(), screens)
	touches := func(scr []sharemouse.Screen, rects []sharemouse.Rect) bool {
		return len(sharemouse.WorldLinks("", scr, rects, nil)) > 0
	}
	along := map[string]sharemouse.Point{} // by PC: how far it goes along, pixels
	for id, pc := range plane {
		var on []sharemouse.Screen
		for _, sc := range screens {
			if touches([]sharemouse.Screen{sc}, pc.rects) {
				on = append(on, sc)
			}
		}
		if len(on) == 1 {
			if to, ok := at[on[0].Index]; ok {
				along[id] = sharemouse.Point{X: to.X - on[0].X, Y: to.Y - on[0].Y}
			}
		}
		rects := slices.Clone(pc.rects)
		for i := range rects {
			rects[i].X, rects[i].Y = rects[i].X+along[id].X, rects[i].Y+along[id].Y
		}
		if sharemouse.OnScreens(next, rects) {
			name := "A PC"
			if d, ok := cfg.Device(id); ok {
				name = d.Name
			}
			return &sharemouse.PlaceError{Code: sharemouse.CodeOverlap, Msg: fmt.Sprintf("A screen can't lie on top of %s. Move %s first.", name, name)}
		}
	}
	if err := st.host.Arrange(at); err != nil {
		return bad("The screens couldn't be moved: " + err.Error())
	}
	// the desktop's origin is the main screen: when it is the one that moved, everything else is that much the other way
	ox, oy := now.X-was.X, now.Y-was.Y
	stamp := s.now().UnixMilli()
	var told []string
	_, err := s.cfg.Update(func(c *config.Config) error {
		told = told[:0]
		for id, pc := range plane {
			dx, dy := float64(along[id].X-ox)/scale, float64(along[id].Y-oy)/scale
			sp, has := spotOf(c.ShareMouse.Spots, id)
			if has && (sp.Off || dx == 0 && dy == 0) {
				continue
			}
			if !has {
				sp = config.ShareSpot{ID: id, X: pc.spot.X, Y: pc.spot.Y}
			}
			if dx != 0 || dy != 0 {
				sp.X, sp.Y, sp.T = sp.X+dx, sp.Y+dy, max(stamp, sp.T+1)
				told = append(told, id)
			}
			if i := slices.IndexFunc(c.ShareMouse.Spots, func(o config.ShareSpot) bool { return o.ID == id }); i >= 0 {
				c.ShareMouse.Spots[i] = sp
			} else {
				c.ShareMouse.Spots = append(c.ShareMouse.Spots, sp)
			}
			c.ShareMouse.Places = slices.DeleteFunc(c.ShareMouse.Places, func(p config.SharePlace) bool { return p.ID == id })
		}
		return nil
	})
	if err != nil {
		return bad("couldn't save settings: " + err.Error())
	}
	logf("sharemouse: this PC's screens were moved from the arrangement (%d of them)", len(at))
	for _, id := range told {
		s.shareSpotTell(id)
	}
	return nil
}

// Trackpad gestures arriving from another PC (PROTOCOL 51.5, "ge"): each becomes what this system does for the same
// thing. gestureKeys is the keys pressed together for one (nil: this system has nothing for it).
func gestureKeys(goos, g string) []platform.Key {
	const ctrl, alt, win, tab, left, up, right, down, zero, d, f11 = 0xA2, 0xA4, 0x5B, 0x09, 0x25, 0x26, 0x27, 0x28, 0x30, 0x44, 0x7A
	k := func(vks ...uint16) []platform.Key {
		out := make([]platform.Key, len(vks))
		for i, vk := range vks {
			out[i] = platform.Key{VK: vk, Ext: vk == win || vk >= left && vk <= down}
		}
		return out
	}
	switch goos {
	case "windows":
		switch g {
		case sharemouse.GOverview:
			return k(win, tab) // Task View
		case sharemouse.GAppWindows, sharemouse.GDesktop:
			return k(win, d) // show the desktop
		case sharemouse.GSpaceLeft:
			return k(ctrl, win, left)
		case sharemouse.GSpaceRight:
			return k(ctrl, win, right)
		case sharemouse.GLauncher:
			return k(win) // Start
		case sharemouse.GSmartZoom:
			return k(ctrl, zero) // back to 100 %
		}
	case "darwin":
		switch g {
		case sharemouse.GOverview:
			return k(ctrl, up) // Mission Control
		case sharemouse.GAppWindows:
			return k(ctrl, down)
		case sharemouse.GSpaceLeft:
			return k(ctrl, left)
		case sharemouse.GSpaceRight:
			return k(ctrl, right)
		case sharemouse.GDesktop:
			return k(f11)
		}
	case "linux":
		switch g {
		case sharemouse.GOverview, sharemouse.GLauncher:
			return k(win)
		case sharemouse.GSpaceLeft:
			return k(ctrl, alt, left)
		case sharemouse.GSpaceRight:
			return k(ctrl, alt, right)
		}
	}
	return nil
}

// shareFocusOnFiles: the keyboard is on a list of files (tests say). shareFocusOnFileList: on the files themselves.
var (
	shareOpenScreenClip  = func() error { return platform.OpenBrowser("ms-screenclip:") }
	shareFocusOnFiles    = platform.ShareFocusOnFiles
	shareFocusOnFileList = platform.ShareFocusOnFileList
)

// shareDeleteSaid is the last window a Mac's Delete key stayed Backspace in although it lists files, so the log
// names each such place once and never a keystroke.
var shareDeleteSaid atomic.Pointer[string]

// gestureZoomStep: a pinch this much bigger or smaller is one notch of Ctrl + the wheel.
const gestureZoomStep = 0.12

// gesture turns one gesture into input here. A pinch adds up into notches of Ctrl + the wheel (what zooms in a
// browser, a document, a picture on Windows and Linux).
func (in *shareInSession) gesture(goos, g string, v float64) []platform.InputEvent {
	if g == sharemouse.GZoom {
		if goos == "darwin" || !finite(v) {
			return nil // a Mac zooms by its own pinch only
		}
		in.mu.Lock()
		in.zoom += max(min(v, 2), -2)
		n := int(in.zoom / gestureZoomStep)
		in.zoom -= float64(n) * gestureZoomStep
		in.mu.Unlock()
		if n == 0 {
			return nil
		}
		ctrl := []platform.Key{{VK: 0xA2}}
		return []platform.InputEvent{{Kind: "keydown", Keys: ctrl}, {Kind: "scroll", DY: n}, {Kind: "keyup", Keys: ctrl}}
	}
	if g == sharemouse.GDeleteBack {
		// A Mac's Command+Delete: a file goes to the bin, text is deleted back to the start of its line. Shift+Home
		// then Backspace on a list of files would pick every file above and go a folder up, so the two are told
		// apart by what has the keyboard.
		switch {
		case goos == "darwin":
			return nil // a Mac gets the keys themselves
		case shareFocusOnFiles():
			return []platform.InputEvent{{Kind: "key", Keys: []platform.Key{{VK: 0x2E, Ext: true}}}}
		}
		return []platform.InputEvent{{Kind: "key", Keys: []platform.Key{{VK: 0xA0}, {VK: 0x24, Ext: true}}},
			{Kind: "key", Keys: []platform.Key{{VK: 0x08}}}}
	}
	if g == sharemouse.GDelete {
		// A Mac's Delete key alone. It is Backspace by position, which goes a folder back in Explorer, so on the
		// files themselves it is Delete (to the bin, as Command+Delete does on the Mac). In text, in a name being
		// changed, in the address bar and everywhere else it stays Backspace.
		on, what := shareFocusOnFileList()
		if on {
			return []platform.InputEvent{{Kind: "key", Keys: []platform.Key{{VK: 0x2E, Ext: true}}}}
		}
		if last := shareDeleteSaid.Load(); what != "" && (last == nil || *last != what) {
			shareDeleteSaid.Store(&what)
			logf("sharemouse: the Mac's Delete key stays Backspace in %s", what)
		}
		return []platform.InputEvent{{Kind: "key", Keys: []platform.Key{{VK: 0x08}}}}
	}
	if g == sharemouse.GScreenClip {
		// Windows ignores Windows+Shift+S when the keys are injected, so the snipping overlay is opened by its
		// address instead. Off the input goroutine: the shell can take a moment.
		if goos == "windows" {
			go func() {
				if err := shareOpenScreenClip(); err != nil {
					logf("sharemouse: the snipping overlay didn't open: %v", err)
				}
			}()
		}
		return nil
	}
	if keys := gestureKeys(goos, g); len(keys) > 0 {
		return []platform.InputEvent{{Kind: "key", Keys: keys}}
	}
	return nil
}

// shareSpotLine is what this PC tells PC id about where it lies here (ok false: nothing a person arranged).
func (s *Server) shareSpotLine(id string) (shareLine, bool) {
	cfg := s.cfg.Get()
	sp, ok := spotOf(cfg.ShareMouse.Spots, id)
	if !ok || sp.T <= 0 {
		return shareLine{}, false
	}
	sp = s.spotTold(cfg, id, sp)
	return shareLine{T: "spot", DX: sp.X, DY: sp.Y, TS: sp.T, Off: sp.Off}, true
}

// shareSpotTell tells PC id where it lies here, on every link the two PCs have open (its mouse's link into this PC
// and this PC's link into it).
func (s *Server) shareSpotTell(id string) {
	m, ok := s.shareSpotLine(id)
	if !ok {
		return
	}
	st := s.smState()
	st.mu.Lock()
	l, in := st.links[id], st.ins[id]
	st.mu.Unlock()
	if pc, ok := l.(*pcLink); ok {
		pc.send(m)
	}
	if in != nil {
		in.write(m)
	}
}

// shareSpotHeard: PC id says where this PC lies on its desktop. When a person arranged that after anything this PC
// has for it, this PC takes the same arrangement, seen from here.
func (s *Server) shareSpotHeard(id, name string, m shareLine) {
	if m.TS <= 0 || !finite(m.DX) || !finite(m.DY) || math.Abs(m.DX) > 1<<20 || math.Abs(m.DY) > 1<<20 {
		return
	}
	took := false
	_, err := s.cfg.Update(func(c *config.Config) error {
		took = false
		i := slices.IndexFunc(c.ShareMouse.Spots, func(sp config.ShareSpot) bool { return sp.ID == id })
		if i >= 0 && c.ShareMouse.Spots[i].T >= m.TS {
			return errShareSpotOld
		}
		mine := sharemouse.Spot{X: m.DX, Y: m.DY}.Mirror()
		sp := config.ShareSpot{ID: id, X: mine.X, Y: mine.Y, T: m.TS, Off: m.Off}
		if i >= 0 {
			c.ShareMouse.Spots[i] = sp
		} else {
			c.ShareMouse.Spots = append(c.ShareMouse.Spots, sp)
		}
		if lay := layoutOf(c.ShareMouse.Layouts, id); len(lay.At) > 0 && !m.Off {
			// That PC was arranged from there, with its screens as its Windows has them: the newer arrangement counts whole.
			lay.For, lay.At = nil, nil
			c.ShareMouse.Layouts = setLayout(c.ShareMouse.Layouts, lay)
		}
		c.ShareMouse.Places = slices.DeleteFunc(c.ShareMouse.Places, func(p config.SharePlace) bool { return p.ID == id })
		took = true
		return nil
	})
	if err != nil || !took {
		return
	}
	if m.Off {
		logf("sharemouse: %s took this PC out of its arrangement; so does this PC", name)
	} else {
		logf("sharemouse: took %s's arrangement (this PC lies at %.0f, %.0f there)", name, m.DX, m.DY)
	}
	s.shareKick()
	s.sharePublish()
}

var errShareSpotOld = fmt.Errorf("an older arrangement")
