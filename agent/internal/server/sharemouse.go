// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// Shared mouse and keyboard (PROTOCOL 51): this PC's mouse goes off the side of a screen and carries on on one of the
// owner's other PCs or Android phones, placed around the screens in the dashboard; the keyboard follows the mouse,
// and copy and paste follows it too. All of it is set up here; the other side needs no setting.
//
//	GET /api/sharemouse, PUT /api/sharemouse   the dashboard (local only): the arrangement and the switches
//	POST /api/sharemouse/fix                   the dashboard (local only): a system permission page (sharemouse_needs.go)
//	POST /api/sharemouse/in                    another PC's mouse arriving here (sharemouse_pc.go)
//
// The decisions (geometry, the state machine, the hook filter) are in internal/sharemouse; the Windows hooks in
// platform/sharemouse_windows.go; the links to the devices in sharemouse_pc.go and sharemouse_phone.go.

// ShareBack is the key that always brings the mouse back (fixed in this version).
const ShareBack = "Ctrl+Alt+Esc"

const (
	shareTick       = time.Second            // the manager looks at config, devices and links this often
	sharePollNear   = 10 * time.Millisecond  // the edge watcher, pointer near a stretch that leads to a device
	sharePollFar    = 20 * time.Millisecond  // … elsewhere (a fast hand is seen before it reaches the side)
	shareWatch      = 100 * time.Millisecond // the watchdog while the mouse is away
	shareNear       = 200                    // "near": pixels from a stretch
	shareGuardEvery = 200 * time.Millisecond // the emergency guard
	shareStuck      = time.Second            // events waiting this long untaken: the Go side is stuck
	shareChordStuck = 700 * time.Millisecond // Ctrl+Alt+Esc pressed and the mouse not back yet: force it
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/sharemouse", s.localOnly(s.getShareMouse))
		s.mux.Handle("PUT /api/sharemouse", s.localOnly(s.putShareMouse))
		s.mux.Handle("POST /api/sharemouse/admin", s.localOnly(s.shareAdminPost)) // shareadmin.go
		s.mux.Handle("DELETE /api/sharemouse/admin", s.localOnly(s.shareAdminDelete))
		s.mux.Handle("POST /api/sharemouse/wifi", s.localOnly(s.shareWiFiPost)) // sharewifi.go
		// Exactly the gate of POST /api/screen/input: a paired device holding screen control ("ask" is asked by
		// the handler, on the first arrival), plus this PC's Accept switch (checked inside).
		s.mux.Handle("POST /api/sharemouse/in", s.devSoft(auth.PermScreenControl, s.shareIn))
	})
}

// ---- the operating system, behind an interface (tests: a fake) --------------------------------------------------

type shareHost interface {
	Supported() bool
	Monitors() ([]platform.Monitor, error)
	Pointer() (sharemouse.Point, bool, bool)
	Raw() platform.ShareRaw // nil: no raw input
	Blocked() string
	Capture(f *sharemouse.HookFilter, park sharemouse.Point) (func(), error)
	SetPointer(p sharemouse.Point)
	Health() sharemouse.Health
	Modifiers() (ctrl, alt bool)
	CapsLock() bool
	How() string                 // platform.ShareHowEdge | platform.ShareHowKeys
	Needs() []platform.ShareNeed // what the person must allow first (sharemouse_needs.go)
	Fix(id string) error         // opens the system page for one need
	CanArrange() bool            // this PC's own screens can be moved from here (sharemouse_plane.go)
	Arrange(at map[int]sharemouse.Point) error
}

type platformShareHost struct{ s *Server }

var shareRawOnce = sync.OnceValue(func() platform.ShareRaw {
	r, err := platform.NewShareRaw()
	if err != nil {
		return nil
	}
	return r
})

func (h platformShareHost) Supported() bool                       { return platform.ShareMouseSupported() }
func (h platformShareHost) Monitors() ([]platform.Monitor, error) { return h.s.opt.Screen.Monitors() }
func (h platformShareHost) Pointer() (sharemouse.Point, bool, bool) {
	p, b, ok := platform.SharePointer()
	return sharemouse.Point{X: p.X, Y: p.Y}, b, ok
}
func (h platformShareHost) Raw() platform.ShareRaw { return shareRawOnce() }
func (h platformShareHost) Blocked() string        { return platform.ShareBlocked() }
func (h platformShareHost) Capture(f *sharemouse.HookFilter, p sharemouse.Point) (func(), error) {
	return platform.ShareCapture(f, image.Pt(p.X, p.Y))
}
func (h platformShareHost) SetPointer(p sharemouse.Point) { platform.SetPointer(image.Pt(p.X, p.Y)) }
func (h platformShareHost) Health() sharemouse.Health {
	locked, admin, last := platform.ShareHealth()
	return sharemouse.Health{Locked: locked, Admin: admin, LastInput: last}
}
func (h platformShareHost) Modifiers() (bool, bool) { return platform.ShareModifiers() }
func (h platformShareHost) CapsLock() bool          { return platform.ShareCapsLock() }
func (h platformShareHost) How() string             { return platform.ShareHow() }
func (h platformShareHost) Needs() []platform.ShareNeed {
	return platform.ShareNeeds()
}
func (h platformShareHost) Fix(id string) error { return platform.ShareFix(id) }
func (h platformShareHost) CanArrange() bool    { return platform.CanArrangeMonitors() }
func (h platformShareHost) Arrange(at map[int]sharemouse.Point) error {
	m := map[int]image.Point{}
	for i, p := range at {
		m[i] = image.Pt(p.X, p.Y)
	}
	return platform.ArrangeMonitors(m)
}

// newShareHost makes the host; tests replace it.
var newShareHost = func(s *Server) shareHost { return platformShareHost{s} }

// ---- state -----------------------------------------------------------------------------------------------------

type shareSink interface {
	sharemouse.Sink
	state() string
	close()
	setTile(sharemouse.Size)
}

// shareSaid is the last "where the mouse can go" line logged.
var shareSaid atomic.Pointer[string]

type shareState struct {
	once  sync.Once
	host  shareHost
	snap  func(*Server) []model.Device // shareSnapshot when the state was made
	m     *sharemouse.Machine
	q     *sharemouse.Queue
	f     *sharemouse.HookFilter
	hooks atomic.Pointer[func()] // takes the hooks out (nil while none are in)
	kick  chan struct{}
	visit atomic.Int64 // counts the times the mouse left this PC

	mu      sync.Mutex
	links   map[string]shareSink       // device id → its link (open or opening)
	sizes   map[string]sharemouse.Size // device id → its desktop / screen size as it last said
	logical map[string]sharemouse.Size // PCs: that desktop in the PC's own units (points; zero: it didn't say)
	desks   map[string]sharemouse.Desk // PCs: every display as it last said (sharemouse_plane.go)
	states  map[string]string          // device id → the state its last link attempt left
	current []sharemouse.Link          // what the edge watcher looks at
	warm    map[string]func()          // device id → open its link ahead of a visit (phones)
	ins     map[string]*shareInSession // open incoming sessions, by device
	in      *shareInSession            // the one whose mouse is here now
	sig     string                     // the last state published
	running bool                       // the watcher goroutine runs
	stopW   context.CancelFunc
	tiles   map[string]sharemouse.Size
	needs   shareNeedsState   // what the person must allow first (sharemouse_needs.go)
	ptr     sharePointerState // one pointer size on every device (sharepointer.go)
	scroll  atomic.Int32      // ShareMouse.Scroll: read under the machine's lock, where the settings aren't asked for
}

func (s *Server) smState() *shareState {
	st := &s.ext().share
	st.once.Do(func() {
		st.host, st.snap = newShareHost(s), shareSnapshot
		st.q = sharemouse.NewQueue()
		st.f = &sharemouse.HookFilter{Q: st.q}
		st.kick = make(chan struct{}, 1)
		st.links, st.sizes, st.states = map[string]shareSink{}, map[string]sharemouse.Size{}, map[string]string{}
		st.logical, st.desks = map[string]sharemouse.Size{}, map[string]sharemouse.Desk{}
		st.warm, st.ins, st.tiles = map[string]func(){}, map[string]*shareInSession{}, map[string]sharemouse.Size{}
		st.m = sharemouse.New(clockFunc(s.now), &shareSource{s: s, st: st}, func() (sharemouse.Point, error) {
			return sharemouse.Park(s.shareScreens())
		}, logf)
		st.m.OnChange(func() { go s.sharePublish() }) // never from under the machine's lock
	})
	return st
}

type clockFunc func() time.Time

func (c clockFunc) Now() time.Time { return c() }

// shareKick makes the manager look now (a switch or the arrangement changed).
func (s *Server) shareKick() {
	select {
	case s.smState().kick <- struct{}{}:
	default:
	}
}

// shareSource is the machine's view of this PC's mouse and keyboard.
type shareSource struct {
	s  *Server
	st *shareState
}

func (src *shareSource) Capture(park sharemouse.Point) error {
	st := src.st
	now := src.s.now()
	st.visit.Add(1)
	ctrl, alt := st.host.Modifiers()
	st.f.Reset(ctrl, alt, now)
	st.q.Reset(now)
	stop, err := st.host.Capture(st.f, park)
	if err != nil {
		st.f.SetPass(true)
		return err
	}
	st.hooks.Store(&stop)
	return nil
}

func (src *shareSource) Release(at sharemouse.Point) {
	st := src.st
	st.f.SetPass(true)
	if stop := st.hooks.Swap(nil); stop != nil {
		(*stop)()
	}
	st.f.ClearChord()
	st.host.SetPointer(at)
}

// ---- screens and devices ---------------------------------------------------------------------------------------

func (s *Server) shareScreens() []sharemouse.Screen {
	if s.opt.Demo {
		return []sharemouse.Screen{{Index: 0, W: 2560, H: 1440, Primary: true}, {Index: 1, X: 2560, Y: 180, W: 1920, H: 1080}}
	}
	mons, err := s.smState().host.Monitors()
	if err != nil {
		return nil
	}
	out := make([]sharemouse.Screen, 0, len(mons))
	for _, m := range mons {
		out = append(out, sharemouse.Screen{Index: m.Index, X: m.X, Y: m.Y, W: m.Width, H: m.Height, Primary: m.Primary})
	}
	return out
}

// shareDevice is one device the mouse can go to (paired: one of the owner's other PCs, or an Android phone).
type shareDevice struct {
	dev   model.Device
	phone bool
}

// shareSnapshot is the device list (tests replace it).
var shareSnapshot = func(s *Server) []model.Device { return s.reg.Snapshot(false) }

// shareDevices lists the owner's other PCs (any OS) and Android phones: paired, never this PC, an iPhone or an
// accessory.
func (s *Server) shareDevices() []shareDevice {
	cfg := s.cfg.Get()
	var out []shareDevice
	for _, d := range s.smState().snap(s) {
		if d.Source == "self" || d.Source == "accessory" || d.ParentID != "" || d.ID == cfg.ID {
			continue
		}
		if _, paired := cfg.Device(d.ID); !paired && !s.opt.Demo {
			continue
		}
		switch {
		case d.Agent && auth.IsPC(d.Kind):
			out = append(out, shareDevice{dev: d})
		case d.Kind == "phone" && peerProfile(d.Kind, d.OS).ShareMouse.PhoneTarget:
			out = append(out, shareDevice{dev: d, phone: true})
		}
	}
	return out
}

// tile is d's tile on a screen of this PC with scale pixels to a logical unit. Another PC is drawn in its own
// logical units (points on a Mac, 96 dpi on Windows), so a 1920 × 1080 monitor is the same size beside a Retina
// display showing 1920 × 1080 as beside a plain one, and the mouse moves as fast there as here. A PC that didn't say
// (an Orbit from before) is drawn pixel for pixel.
func (st *shareState) tile(d shareDevice, scale float64) sharemouse.Size {
	st.mu.Lock()
	sz, lg := st.sizes[d.dev.ID], st.logical[d.dev.ID]
	st.mu.Unlock()
	if d.phone {
		return sharemouse.PhoneTile(sz)
	}
	if lg.W >= 16 && lg.H >= 16 {
		return sharemouse.PCTile(sharemouse.Size{W: int(math.Round(float64(lg.W) * scale)), H: int(math.Round(float64(lg.H) * scale))})
	}
	return sharemouse.PCTile(sz)
}

// shareTiles is every device's tile as places puts it: at the scale of the screen it sits on (the primary screen's
// while it isn't placed).
func (s *Server) shareTiles(devs []shareDevice, places []sharemouse.Place) map[string]sharemouse.Size {
	st := s.smState()
	scales, primary := map[int]float64{}, 1.0
	if !s.opt.Demo {
		mons, _ := st.host.Monitors()
		for i, m := range mons {
			scales[m.Index] = m.LogicalScale()
			if m.Primary || i == 0 {
				primary = m.LogicalScale()
			}
		}
	}
	on := map[string]int{}
	for _, p := range places {
		if p.On == "" { // (at another PC's display: the primary screen's scale)
			on[p.ID] = p.Screen
		}
	}
	tiles := map[string]sharemouse.Size{}
	for _, d := range devs {
		scale := primary
		if i, placed := on[d.dev.ID]; placed {
			if v, ok := scales[i]; ok {
				scale = v
			}
		}
		tiles[d.dev.ID] = st.tile(d, scale)
	}
	return tiles
}

// deviceState is a device's state for the dashboard (PROTOCOL 51.2).
func (s *Server) deviceState(d shareDevice) string {
	if s.opt.Demo {
		return "ready"
	}
	st := s.smState()
	st.mu.Lock()
	l, known := st.links[d.dev.ID], st.states[d.dev.ID]
	st.mu.Unlock()
	if d.phone {
		if s.viaApp(d.dev.ID) { // PROTOCOL 52: the Orbit app on the phone does it
			switch appStatus(d.dev) {
			case "offline":
				return "offline"
			case "update":
				return "update"
			case "off":
				return "setup"
			}
		} else if c := s.adbClient(); c.Path == "" || s.cfg.Get().Adb[d.dev.ID] == "" {
			return "setup"
		}
	}
	if l != nil {
		if v := l.state(); v == "offline" && d.around() && d.dev.Online {
			return "linking" // it is there; only the link isn't, and is tried again every few seconds
		} else if v != "" {
			return v
		}
	}
	if !d.dev.Online {
		return "offline"
	}
	if known != "" && !(d.phone && s.viaApp(d.dev.ID)) { // the Orbit app way has no link attempt: its report decides
		return known
	}
	return "ready"
}

// ---- GET / PUT /api/sharemouse ------------------------------------------------------------------------------

type shareScreenJSON struct {
	Index   int  `json:"index"`
	X       int  `json:"x"`
	Y       int  `json:"y"`
	W       int  `json:"w"`
	H       int  `json:"h"`
	Primary bool `json:"primary"`
}

type shareSizeJSON struct {
	W int `json:"w"`
	H int `json:"h"`
}

type sharePlaceJSON struct {
	Screen int    `json:"screen"`
	Edge   string `json:"edge"`
	At     int    `json:"at"`
	On     string `json:"on,omitempty"` // the PC whose display Screen is (sharemouse_around.go); "" = this PC's own
}

type shareRectJSON struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type sharePointJSON struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type shareDeviceJSON struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Kind  string          `json:"kind"`
	OS    string          `json:"os"`
	Tile  shareSizeJSON   `json:"tile"`
	State string          `json:"state"`
	Via   string          `json:"via,omitempty"` // phones: "app" | "adb" (PROTOCOL 52.2)
	Why   string          `json:"why,omitempty"` // a phone in "setup": "app" | "adb", the way that needs setting up
	Place *sharePlaceJSON `json:"place,omitempty"`
	// Another PC lies on the plane instead of on one side (sharemouse_plane.go): Free says so, Displays are its
	// displays from the top left of the box round them (this PC's pixels; Tile is that box) and Spot is where that
	// top left lies on this PC's desktop (missing: not placed).
	Free     bool            `json:"free,omitempty"`
	Displays []shareRectJSON `json:"displays,omitempty"`
	Spot     *sharePointJSON `json:"spot,omitempty"`
	// Around: this PC's displays can be laid out here, and phones can sit at them (sharemouse_around.go). Own: they lie
	// as the person drew them now; these are its displays as its own system has them.
	Around bool            `json:"around,omitempty"`
	Own    []shareRectJSON `json:"own,omitempty"`
	// Sound: this PC plays that PC's sound (pcsound.go): "playing", "waiting", "offline", "refused", "cant",
	// "update" or "nooutput". Missing: not asked for.
	Sound string `json:"sound,omitempty"`
	// Admin: this PC keeps that PC's admin password (its key), so its mouse works on UAC prompts there
	// (shareadmin.go). AdminCan: that PC is Windows and its Orbit takes one.
	Admin    bool `json:"admin,omitempty"`
	AdminCan bool `json:"adminCan,omitempty"`
}

type smView struct {
	Can       bool                 `json:"can"`
	On        bool                 `json:"on"`
	Clipboard bool                 `json:"clipboard"`
	Accept    bool                 `json:"accept"`
	Back      string               `json:"back"`
	How       string               `json:"how"`   // "edge" | "keys" (SHAREX-CONTRACT 3)
	Needs     []platform.ShareNeed `json:"needs"` // what the person must allow first; always an array
	Screens   []shareScreenJSON    `json:"screens"`
	Devices   []shareDeviceJSON    `json:"devices"`
	Now       string               `json:"now"`
	Arrange   bool                 `json:"arrange,omitempty"` // this PC's own screens can be dragged too (PUT "screens")
	// Bright: brightness keys act on the screen the pointer is on (sharebright.go): this PC's own, and those of
	// another PC whose mouse is here.
	Bright bool `json:"bright"`
	// Pointer: the pointer's size on every connected device (sharepointer.go), 1..15; 0: each device's own.
	Pointer int `json:"pointer"`
	// Scroll: how far this PC's mouse scrolls on the other devices, in percent (shareScrollMin..shareScrollMax).
	Scroll int `json:"scroll"`
	// WiFi: "on" | "off", only on a Mac: AirDrop's direct link goes off while a mouse is shared (sharewifi.go).
	WiFi string `json:"wifi,omitempty"`
}

// How far this PC's mouse may scroll on the other devices, in percent of what it does by itself.
const shareScrollMin, shareScrollMax = 25, 400

func shareScrollPercent(c config.Config) int {
	if n := c.ShareMouse.Scroll; n != 0 {
		return min(max(n, shareScrollMin), shareScrollMax)
	}
	return 100
}

func (s *Server) shareCan() bool { return s.opt.Demo || s.smState().host.Supported() }

// demoPlaces: what --demo shows before anything was arranged (Pixel 8 on the left of the big screen).
var demoPlaces = []config.SharePlace{{ID: demoPixel, Screen: 0, Edge: "left", At: 240}}

func (s *Server) smView() smView {
	cfg := s.cfg.Get()
	v := smView{Can: s.shareCan(), On: cfg.ShareMouse.On, Clipboard: cfg.ShareMouse.Clipboard, Accept: cfg.ShareMouse.Accept,
		Back: s.shareBackKey(), How: platform.ShareHowEdge, Needs: []platform.ShareNeed{}, Screens: []shareScreenJSON{}, Devices: []shareDeviceJSON{}}
	v.Bright = !cfg.ShareMouse.BrightOff
	v.Pointer = s.sharePointerChosen()
	v.Scroll = shareScrollPercent(cfg)
	if !v.Can {
		return v
	}
	if shareWiFiAsks && !s.opt.Demo {
		v.WiFi = "off"
		if cfg.ShareMouse.WiFi {
			v.WiFi = "on"
		}
	}
	v.How, v.Needs = s.shareHow(), s.shareNeedsKnown()
	screens := s.shareScreens()
	v.Arrange = !s.opt.Demo && len(screens) > 1 && s.smState().host.CanArrange()
	for _, sc := range screens {
		v.Screens = append(v.Screens, shareScreenJSON{sc.Index, sc.X, sc.Y, sc.W, sc.H, sc.Primary})
	}
	st := s.smState()
	devs := s.shareDevices()
	stored := cfg.ShareMouse.Places
	if s.opt.Demo && stored == nil {
		stored = demoPlaces
	}
	tiles := s.shareTiles(devs, toPlaces(stored))
	plane, scale := s.sharePlane(cfg, devs, screens), s.shareScale()
	places := map[string]sharemouse.Place{} // a PC has one only from before the plane, or from a client of then
	sides := toPlaces(stored)
	if shareAround(devs) {
		sides = phonePlaces(stored, devs)
	}
	for _, p := range shareResolve(screens, devs, plane, sides, tiles) {
		places[p.ID] = p
	}
	for _, d := range devs {
		kind, os := "pc", strings.ToLower(d.dev.OS)
		if d.phone {
			kind = "phone"
		}
		t := tiles[d.dev.ID]
		j := shareDeviceJSON{ID: d.dev.ID, Name: d.dev.Name, Kind: kind, OS: os, Tile: shareSizeJSON{t.W, t.H}, State: s.deviceState(d)}
		if d.phone {
			j.Via, _ = phoneVia(cfg, d.dev.ID)
			if j.State == "setup" {
				j.Why = j.Via
			}
		}
		if p, ok := places[d.dev.ID]; ok {
			j.Place = &sharePlaceJSON{p.Screen, string(p.Edge), p.At, p.On}
		}
		if !d.phone {
			rects := st.deskOf(d.dev.ID).On(sharemouse.Spot{}, scale)
			if j.Around = d.around(); j.Around {
				own, at := s.deskAround(cfg, d)
				rects = own.Arranged(at).On(sharemouse.Spot{}, scale)
			}
			if pc, ok := plane[d.dev.ID]; ok {
				rects = pc.rects
				if pc.at != nil {
					j.Own = rectsFromBox(pc.own.On(sharemouse.Spot{}, scale))
				}
				b := sharemouse.Box(rects)
				j.Spot = &sharePointJSON{b.X, b.Y}
			}
			b := sharemouse.Box(rects)
			j.Free, j.Tile, j.Displays = true, shareSizeJSON{b.W, b.H}, rectsFromBox(rects)
			_, j.Admin = cfg.ShareMouse.Admin[d.dev.ID]
			j.AdminCan = os == "windows" && st.peerV(d.dev.ID) >= shareHelloAdmin
			if slices.Contains(cfg.ShareMouse.Sound, d.dev.ID) {
				j.Sound = nonEmpty(s.pcSoundState(d.dev.ID), soundWaiting)
			}
		}
		v.Devices = append(v.Devices, j)
	}
	if _, id := st.m.Where(); id != "" {
		v.Now = id
	}
	return v
}

// rectsFromBox is rects from the top left of the box round them.
func rectsFromBox(rects []sharemouse.Rect) []shareRectJSON {
	b, out := sharemouse.Box(rects), []shareRectJSON{}
	for _, r := range rects {
		out = append(out, shareRectJSON{r.X - b.X, r.Y - b.Y, r.W, r.H})
	}
	return out
}

// maxSharePut: the largest PUT /api/sharemouse body (config.MaxSharePlaces places of about 100 bytes each).
const maxSharePut = 256 << 10

func toPlaces(ps []config.SharePlace) []sharemouse.Place {
	out := make([]sharemouse.Place, 0, len(ps))
	for _, p := range ps {
		out = append(out, sharemouse.Place{ID: p.ID, Screen: p.Screen, Edge: sharemouse.Edge(p.Edge), At: p.At, On: p.On})
	}
	return out
}

func (s *Server) getShareMouse(w http.ResponseWriter, r *http.Request) {
	if s.shareCan() {
		s.shareNeedsRead() // the page opened or got focus: back from System Settings, a need may be gone
	}
	writeJSON(w, http.StatusOK, s.smView())
}

func shareRefuse(w http.ResponseWriter, code, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg, "code": code})
}

// putShareMouse: PUT /api/sharemouse {"clipboard"?, "accept"?, "places"?} → the GET body, or 400 {"error","code"}.
// places replaces the whole arrangement; this PC judges it (sharemouse.Check) and clamps each at.
func (s *Server) putShareMouse(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Clipboard *bool               `json:"clipboard"`
		Accept    *bool               `json:"accept"`
		Bright    *bool               `json:"bright"`
		Pointer   *int                `json:"pointer"` // 1..15, or 0: each device's own size (sharepointer.go)
		Scroll    *int                `json:"scroll"`  // percent
		Places    *[]sharemouse.Place `json:"places"`
		Spots     *[]shareSpotJSON    `json:"spots"`
		Screens   *[]sharePointAt     `json:"screens"`
		Sound     *[]string           `json:"sound"` // the PCs whose sound plays here (pcsound.go)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSharePut)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		shareRefuse(w, sharemouse.CodeBad, "That arrangement couldn't be read.")
		return
	}
	if in.Pointer != nil && (*in.Pointer < 0 || *in.Pointer > platform.PointerSizeMax) {
		shareRefuse(w, sharemouse.CodeBad, "That pointer size doesn't exist.")
		return
	}
	if in.Scroll != nil && (*in.Scroll < shareScrollMin || *in.Scroll > shareScrollMax) {
		shareRefuse(w, sharemouse.CodeBad, "That scroll speed doesn't exist.")
		return
	}
	if in.Screens != nil { // this PC's own screens were dragged: nothing else comes with that
		if err := s.shareMoveScreens(*in.Screens); err != nil {
			var pe *sharemouse.PlaceError
			if errors.As(err, &pe) {
				shareRefuse(w, pe.Code, pe.Msg)
			} else {
				shareRefuse(w, sharemouse.CodeBad, err.Error())
			}
			return
		}
		s.shareKick()
		s.sharePublish()
		writeJSON(w, http.StatusOK, s.smView())
		return
	}
	var places []config.SharePlace
	var spots []config.ShareSpot
	var layouts []config.ShareLayout
	cfg := st.Get()
	if in.Spots != nil {
		if !s.shareCan() {
			shareRefuse(w, sharemouse.CodeBad, "This PC can't share its mouse and keyboard yet.")
			return
		}
		ok, lays, err := s.shareCheckSpots(cfg, *in.Spots)
		if err != nil {
			var pe *sharemouse.PlaceError
			if errors.As(err, &pe) {
				shareRefuse(w, pe.Code, pe.Msg)
			} else {
				shareRefuse(w, sharemouse.CodeBad, err.Error())
			}
			return
		}
		spots, layouts = ok, lays
	}
	if in.Places != nil {
		if !s.shareCan() {
			shareRefuse(w, sharemouse.CodeBad, "This PC can't share its mouse and keyboard yet.")
			return
		}
		if len(*in.Places) > config.MaxSharePlaces { // an abuse bound, not a device limit
			shareRefuse(w, sharemouse.CodeBad, "That arrangement couldn't be read.")
			return
		}
		devs, names, isPC := s.shareDevices(), map[string]string{}, map[string]bool{}
		for _, d := range devs {
			names[d.dev.ID], isPC[d.dev.ID] = d.dev.Name, !d.phone
		}
		list := slices.Clone(*in.Places)
		if in.Spots != nil { // the PCs lie on the plane ("spots"): a side for one says nothing
			list = slices.DeleteFunc(list, func(p sharemouse.Place) bool { return isPC[p.ID] })
		}
		tiles := s.shareTiles(devs, list)
		with := cfg // what holds with these places
		if in.Spots != nil {
			with.ShareMouse.Spots, with.ShareMouse.Layouts = spots, layouts
		} else {
			with.ShareMouse.Spots, with.ShareMouse.Places = nil, nil // (below: the PCs' sides count, and are judged as sides)
		}
		ok, err := s.shareCheckPlaces(with, devs, list, tiles, names)
		if err != nil {
			var pe *sharemouse.PlaceError
			if errors.As(err, &pe) {
				shareRefuse(w, pe.Code, pe.Msg)
			} else {
				shareRefuse(w, sharemouse.CodeBad, err.Error())
			}
			return
		}
		places = []config.SharePlace{}
		for _, p := range ok {
			places = append(places, config.SharePlace{ID: p.ID, Screen: p.Screen, Edge: string(p.Edge), At: p.At, On: p.On})
		}
	}
	if _, err := st.Update(func(c *config.Config) error {
		if in.Clipboard != nil {
			c.ShareMouse.Clipboard = *in.Clipboard
		}
		if in.Accept != nil {
			c.ShareMouse.Accept = *in.Accept
		}
		if in.Bright != nil {
			c.ShareMouse.BrightOff = !*in.Bright
		}
		if in.Pointer != nil {
			s.sharePointerSet(c, *in.Pointer)
		}
		if in.Scroll != nil {
			c.ShareMouse.Scroll = *in.Scroll
		}
		if in.Sound != nil {
			c.ShareMouse.Sound = pcSoundCheck(*c, *in.Sound)
		}
		if in.Places != nil {
			c.ShareMouse.Places = places
			if in.Spots == nil { // a client from before the plane arranged everything by sides: those count
				c.ShareMouse.Spots = nil
			}
		}
		if in.Spots != nil {
			c.ShareMouse.Spots, c.ShareMouse.Layouts = spots, layouts
			c.ShareMouse.Places = slices.DeleteFunc(c.ShareMouse.Places, func(p config.SharePlace) bool {
				_, has := spotOf(spots, p.ID)
				return has
			})
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	for _, sp := range spots { // the other PCs take what a person just arranged here
		if old, had := spotOf(cfg.ShareMouse.Spots, sp.ID); !had || old != sp {
			s.shareSpotTell(sp.ID)
		}
	}
	if in.Pointer != nil {
		s.sharePointerApply()
		s.sharePointerTell()
	}
	if in.Accept != nil && !*in.Accept {
		s.shareInEndAll() // the other PCs' mice leave at once
	}
	s.shareKick()
	s.sharePublish()
	writeJSON(w, http.StatusOK, s.smView())
}

// sharePublish sends the "sharemouse" event when the states, the device the mouse is on, the screens or the device
// list changed since the last one (the dashboard refetches GET /api/sharemouse on it).
func (s *Server) sharePublish() {
	v := s.smView()
	v.Clipboard, v.Accept, v.On = false, false, false // their changes come with the config event
	b, _ := json.Marshal(v)
	st := s.smState()
	st.mu.Lock()
	changed := st.sig != string(b)
	st.sig = string(b)
	st.mu.Unlock()
	if changed {
		s.events.PublishLocal("sharemouse", nil)
	}
}

// ---- the manager -------------------------------------------------------------------------------------------

// watchShareMouse keeps the links, the targets and the edge watcher in line with the switch, the arrangement and
// the devices, until ctx ends (Orbit quits: the mouse comes back).
func (s *Server) watchShareMouse(ctx context.Context) {
	st := s.smState()
	t := time.NewTicker(shareTick)
	defer t.Stop()
	go s.shareGuard(ctx)
	wifi := shareWiFi{set: s.shareWiFiSet, every: platform.SteadyWiFiEvery, keep: platform.SteadyWiFiKeep} // (sharewifi.go)
	defer wifi.end()
	kicked := true
	for {
		s.shareNeedsPoll()
		s.shareReconcile(ctx, kicked)
		wifi.tick(s.shareWiFiMay(), s.shareBusy(), time.Now())
		select {
		case <-ctx.Done():
			s.sharePointerEnd()
			s.shareStop(sharemouse.ByQuit)
			return
		case <-st.kick:
			kicked = true
		case <-t.C:
			kicked = false
		}
	}
}

// shareStop brings the mouse back and closes every link.
func (s *Server) shareStop(why string) {
	st := s.smState()
	st.m.Return(why)
	st.m.SetTargets(nil)
	st.mu.Lock()
	links := st.links
	st.links, st.warm, st.current = map[string]shareSink{}, map[string]func(){}, nil
	if st.stopW != nil {
		st.stopW()
		st.stopW, st.running = nil, false
	}
	st.mu.Unlock()
	for _, l := range links {
		l.close()
	}
}

// shareReconcile runs on every kick and once a second. Off (or paused) it costs nothing once everything is
// stopped: the dashboard hears only of changes (kicked).
func (s *Server) shareReconcile(ctx context.Context, kicked bool) {
	st := s.smState()
	toPhone := false // the mouse can go to a phone now
	defer func() {
		st.ptr.phones.Store(toPhone)
		s.sharePointerApply()
	}()
	cfg := s.cfg.Get()
	st.scroll.Store(int32(shareScrollPercent(cfg)))
	why := ""
	switch {
	case !cfg.ShareMouse.On || !st.host.Supported() || s.opt.Demo:
		why = sharemouse.ByOff
	case s.paused():
		why = sharemouse.ByPaused
	}
	if why != "" {
		st.mu.Lock()
		busy := len(st.links) > 0 || st.running
		st.mu.Unlock()
		if ph, _ := st.m.Where(); ph != sharemouse.Home {
			busy = true
		}
		if busy {
			s.shareStop(why)
		}
		if busy || kicked {
			s.sharePublish()
		}
		return
	}
	screens := s.shareScreens()
	devs := s.shareDevices()
	byID := map[string]shareDevice{}
	for _, d := range devs {
		byID[d.dev.ID] = d
	}
	phones := phonePlaces(cfg.ShareMouse.Places, devs)
	tiles := s.shareTiles(devs, phones)
	var targets []sharemouse.Target
	want := map[string]bool{}
	warm := map[string]func(){}
	// The PCs on the plane: a link for every stretch where a side of a screen and a side of a display meet. A placed
	// PC keeps its connection even when nothing meets (it says its displays there, and takes the arrangement).
	plane := s.sharePlane(cfg, devs, screens)
	links := sharePhoneLinks(screens, devs, plane, phones, tiles)
	for _, d := range devs {
		pc, placed := plane[d.dev.ID]
		if !placed {
			continue
		}
		want[d.dev.ID] = true
		st.mu.Lock()
		l, _ := st.links[d.dev.ID].(*pcLink)
		st.mu.Unlock()
		if l != nil {
			l.seen(d.dev.Online)
		}
		ls := sharemouse.WorldLinks(d.dev.ID, screens, pc.rects, links)
		if len(ls) == 0 && d.dev.Online {
			s.shareLink(ctx, d)
		}
		links = append(links, ls...)
	}
	said := fmt.Sprintf("%d placed", len(want)) // what the mouse can cross to now, logged when it changes
	if len(links) == 0 {
		said += ", no side of a screen meets one of theirs"
	}
	defer func() {
		if last := shareSaid.Swap(&said); last == nil || *last != said {
			logf("sharemouse: where the mouse can go: %s", said)
		}
	}()
	for _, l := range links {
		d := byID[l.ID]
		want[l.ID] = true
		if !d.phone && !d.dev.Online {
			said += fmt.Sprintf("; %s: offline", l.ID)
			continue // an offline PC: no link to try
		}
		sink := s.shareLink(ctx, d)
		sink.setTile(l.Tile)
		if pc, ok := sink.(*pcLink); ok {
			var r *sharemouse.Remap
			if at := plane[l.ID]; at.at != nil {
				r = sharemouse.NewRemap(at.rects, at.own.Rects)
			}
			pc.remap.Store(r)
		}
		state := s.deviceState(d)
		said += fmt.Sprintf("; %s: %s, through the %s side of the screen at (%d, %d) from %d to %d", l.ID, state,
			l.Edge, l.Screen.X, l.Screen.Y, l.Span.From, l.Span.To)
		if d.phone {
			switch ph := sink.(type) {
			case *phoneLink:
				warm[l.ID] = ph.warm
			case *appLink:
				warm[l.ID] = ph.warm
			}
		}
		if state != "ready" && state != "ask" {
			continue
		}
		toPhone = toPhone || d.phone
		t := sharemouse.Target{Link: l, Sink: osSink{Sink: sink, keys: shareKeys(d.dev), scroll: &st.scroll}, State: state}
		if pc, ok := sink.(*pcLink); ok && state == "ask" {
			t.Knock = pc.knock
		}
		targets = append(targets, t)
	}
	// Unplaced or gone: close their links (PCs that aren't placed keep none: their state comes from a probe).
	st.mu.Lock()
	var drop []shareSink
	for id, l := range st.links {
		if !want[id] {
			drop = append(drop, l)
			delete(st.links, id)
		}
	}
	st.current, st.warm = links, warm
	st.mu.Unlock()
	st.m.SetTargets(targets)
	for _, l := range drop {
		l.close()
	}
	s.shareProbe(ctx, devs, want)
	st.m.SetBlocked(s.shareBlockedNow(false))
	st.mu.Lock()
	start := !st.running && len(targets) > 0
	stop := st.running && len(targets) == 0
	if start {
		wctx, cancel := context.WithCancel(ctx)
		st.running, st.stopW = true, cancel
		go s.shareWatcher(wctx)
	}
	if stop {
		st.stopW()
		st.running, st.stopW = false, nil
	}
	st.mu.Unlock()
	s.sharePublish()
}

// shareLink returns d's link, making it first (a PC's link connects at once and stays open while it is placed; a
// phone's opens on the first visit and stays open).
func (s *Server) shareLink(ctx context.Context, d shareDevice) shareSink {
	st := s.smState()
	app := d.phone && s.viaApp(d.dev.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if l := st.links[d.dev.ID]; l != nil {
		if _, isApp := l.(*appLink); !d.phone || isApp == app {
			return l
		}
		// the way to control the phone changed (PROTOCOL 52.2): its other link goes, and with it the state that way's
		// last attempt left
		go l.close()
		delete(st.states, d.dev.ID)
	}
	var l shareSink
	switch {
	case app:
		l = newAppLink(s, d.dev)
	case d.phone:
		l = newPhoneLink(s, d.dev)
	default:
		l = newPCLink(ctx, s, d.dev)
	}
	st.links[d.dev.ID] = l
	return l
}

// shareBlockedNow says why the mouse may not leave now ("" = it may). os: ask the system too (only near an edge).
func (s *Server) shareBlockedNow(os bool) string {
	st := s.smState()
	st.mu.Lock()
	in := st.in != nil
	st.mu.Unlock()
	switch {
	case in:
		return sharemouse.ByIncoming
	case s.paused():
		return sharemouse.ByPaused
	case s.shareNeedsBlock() != "": // something must still be allowed (sharemouse_needs.go): the one guard
		return shareByNeeds
	case os:
		return st.host.Blocked()
	}
	return ""
}

// shareJumpKeys watches Ctrl+Alt+arrow when this system's way is keys (platform.ShareHowKeys); nil stop = not
// needed (edge systems, a test host). Tests replace it.
var shareJumpKeys = func(h shareHost, onSide func(side string)) (stop func(), err error) {
	if _, real := h.(platformShareHost); !real || platform.ShareHow() != platform.ShareHowKeys {
		return nil, nil
	}
	return platform.ShareJumps(onSide)
}

// shareWatcher runs while there are devices to go to: the edge watcher while the mouse is home, the hand-over of
// captured events and the watchdog while it is away.
func (s *Server) shareWatcher(ctx context.Context) {
	st := s.smState()
	// Keys mode (SHAREX-CONTRACT 3): where the system doesn't let Orbit see the pointer reach an edge (Linux under
	// Wayland), Ctrl+Alt+arrow sends the mouse to the device on that side.
	if stop, err := shareJumpKeys(st.host, func(side string) {
		if ctx.Err() != nil {
			return
		}
		st.m.SetBlocked(s.shareBlockedNow(true))
		p, _, ok := st.host.Pointer()
		st.m.Jump(sharemouse.Edge(side), p, ok)
	}); err != nil {
		logf("sharemouse: the Ctrl+Alt+arrow keys can't be watched: %v", err)
	} else if stop != nil {
		defer stop()
	}
	raw := st.host.Raw()
	if raw != nil {
		defer raw.Arm(false)
	}
	timer := time.NewTimer(sharePollFar)
	defer timer.Stop()
	var buf []sharemouse.Event
	near := false
	var drags shareDragWatch
	// The system is asked how this PC is on a goroutine of its own, one question at a time: an answer takes up to
	// 30 ms on a Mac, and no captured event would go on meanwhile.
	type health struct {
		sharemouse.Health
		visit int64 // the visit it was asked in
	}
	healths := make(chan health, 1)
	asking := false
	tick := func(h sharemouse.Health) {
		h.HookSeen = st.f.Seen()
		st.m.Tick(h)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-st.q.Signal():
			evs, over := st.q.Take(buf, s.now())
			st.m.Input(evs, over)
			buf = evs[:0]
			continue
		case h := <-healths:
			asking = false
			if h.visit == st.visit.Load() { // (the machine takes no tick while the mouse is home)
				tick(h.Health)
			}
			continue
		case <-timer.C:
		}
		if ph, _ := st.m.Where(); ph == sharemouse.Away {
			if raw != nil && near {
				raw.Arm(false)
				near = false
			}
			if asking { // still no answer: the device, the link and the time since the last tick are looked at without it
				tick(sharemouse.Health{})
			} else {
				asking = true
				go func(visit int64) { healths <- health{st.host.Health(), visit} }(st.visit.Load())
			}
			for _, id := range st.m.NearNext(shareNear) { // a phone at that PC's screen may be next
				st.mu.Lock()
				f := st.warm[id]
				st.mu.Unlock()
				if f != nil {
					f()
				}
			}
			timer.Reset(shareWatch)
			continue
		}
		p, buttons, ok := st.host.Pointer()
		if !ok {
			timer.Reset(sharePollFar)
			continue
		}
		st.mu.Lock()
		nowNear := false
		var warmUp []func()
		for _, l := range st.current {
			if l.On == "" && l.Near(p, shareNear) {
				nowNear = true
				if f := st.warm[l.ID]; f != nil {
					warmUp = append(warmUp, f)
				}
			}
		}
		st.mu.Unlock()
		for _, f := range warmUp {
			f()
		}
		if raw != nil && nowNear != near {
			raw.Arm(nowNear)
		}
		near = nowNear
		sample := sharemouse.Sample{Pos: p, Buttons: buttons}
		if paths := drags.sample(buttons, near, s.now()); len(paths) > 0 { // the held button drags files (sharedrag.go)
			sample.Drag = true
			s.shareDragSeen(paths)
		}
		if near {
			st.m.SetBlocked(s.shareBlockedNow(true))
			if raw != nil {
				sample.RawDX, sample.RawDY, sample.Raw = raw.Take()
			}
		}
		st.m.Poll(sample)
		if ph, _ := st.m.Where(); ph == sharemouse.Away {
			timer.Reset(shareWatch)
		} else if near {
			timer.Reset(sharePollNear)
		} else {
			timer.Reset(sharePollFar)
		}
	}
}

// shareGuard is the emergency exit, on a goroutine of its own that touches neither the machine nor the hook
// thread: when captured events wait untaken (the Go side is stuck) or Ctrl+Alt+Esc doesn't bring the mouse back in
// time, the hook filter lets everything through at once and the hooks are taken out. The person is never left with
// a dead mouse and keyboard.
func (s *Server) shareGuard(ctx context.Context) {
	st := s.smState()
	t := time.NewTicker(shareGuardEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if st.hooks.Load() == nil {
			continue
		}
		now := s.now()
		chord := st.f.ChordAt()
		if !st.q.Stuck(now, shareStuck) && (chord.IsZero() || now.Sub(chord) < shareChordStuck) {
			continue
		}
		st.f.SetPass(true)
		if stop := st.hooks.Swap(nil); stop != nil {
			(*stop)()
		}
		logf("sharemouse: the mouse was given back to this PC by force (the hand-over stopped)")
		go st.m.Return(sharemouse.ByHooks) // may wait for a stuck machine: never here
	}
}

// shareProbe connects once to the PCs that aren't placed, so the dashboard can say "update", "ask" or "refused"
// before they are (at most once a minute each).
func (s *Server) shareProbe(ctx context.Context, devs []shareDevice, placed map[string]bool) {
	for _, d := range devs {
		if d.phone || placed[d.dev.ID] || !d.dev.Online {
			continue
		}
		probePC(ctx, s, d.dev)
	}
}

// shareAway reports whether this PC's mouse is on another device now.
func (s *Server) shareAway() bool {
	ph, _ := s.smState().m.Where()
	return ph == sharemouse.Away
}

// shareSetSize records a device's desktop or screen size (and, for a PC that says it, that desktop in its own
// logical units) and lets the manager re-tile when it changed.
func (s *Server) shareSetSize(id string, sz sharemouse.Size, logical ...sharemouse.Size) {
	var lg sharemouse.Size
	if len(logical) > 0 && logical[0].W >= 16 && logical[0].H >= 16 && logical[0].W <= 65536 && logical[0].H <= 65536 {
		lg = logical[0]
	}
	st := s.smState()
	st.mu.Lock()
	changed := st.sizes[id] != sz || st.logical[id] != lg
	st.sizes[id], st.logical[id] = sz, lg
	st.mu.Unlock()
	if changed {
		s.shareKick()
	}
}

// shareSetState records the state a link attempt left for a device.
func (s *Server) shareSetState(id, state string) {
	s.shareSetLinkState(nil, id, state)
}

// shareSetLinkState records the state link l's attempt left for a device, only while l is still the device's link: an
// attempt that ends after its link was closed (the way to control the phone changed, it was unplaced) says nothing.
// nil l: a probe without a link.
func (s *Server) shareSetLinkState(l shareSink, id, state string) {
	st := s.smState()
	st.mu.Lock()
	if l != nil && st.links[id] != l {
		st.mu.Unlock()
		return
	}
	changed := st.states[id] != state
	st.states[id] = state
	st.mu.Unlock()
	if changed {
		s.sharePublish()
	}
}

// ---- copy and paste follows the mouse ----------------------------------------------------------------------------

// maxShareClip: what goes over with the mouse (the phone takes at most 16384 characters).
const maxShareClip = 16384

// shareClipOut is this PC's clipboard for a device the mouse is arriving on: text only, never what the system marks
// sensitive, nothing when clipboard sync already carried it (its hash is the last one sent or received).
func (s *Server) shareClipOut(dev model.Device) (string, bool) {
	cfg := s.cfg.Get()
	if !s.shareClipOn(dev, false) || s.opt.Demo {
		return "", false
	}
	text, sensitive, err := s.opt.Desktop.ClipboardSnapshot()
	if err != nil || sensitive || strings.TrimSpace(text) == "" || len([]rune(text)) > maxShareClip || len(text) > maxClipboard {
		return "", false
	}
	h := clipHash(text)
	if cfg.ClipboardSync && s.clip.isLast(h) {
		return "", false
	}
	s.clip.remember(h) // what we hand over: the same text coming back isn't new
	return text, true
}

// shareClipIn takes the device's clipboard when the mouse comes back, if it changed while the mouse was there.
func (s *Server) shareClipIn(text string, dev model.Device) {
	fromID, fromName := dev.ID, dev.Name
	if !s.shareClipOn(dev, false) || strings.TrimSpace(text) == "" || len(text) > maxClipboard {
		return
	}
	h := clipHash(text)
	if s.clip.isLast(h) {
		return
	}
	s.clip.bump()
	s.applyClip(text, "") // remembers the hash: the clipboard listener doesn't sync it straight back out
	s.recordClip(text, fromID, fromName)
	// The mouse went on to another device meanwhile (sharemouse_around.go): what was copied goes with it.
	st := s.smState()
	if _, id := st.m.Where(); id != "" && id != fromID {
		st.mu.Lock()
		l, _ := st.links[id].(interface{ giveClip(string) })
		st.mu.Unlock()
		if to, known := s.shareDevice(id); known && l != nil && s.shareClipOn(to, false) {
			l.giveClip(text)
		}
	}
}

// clampShareText keeps the device side's text inside what it takes.
func clampShareText(t string) string {
	if r := []rune(t); len(r) > maxShareClip {
		return string(r[:maxShareClip])
	}
	return t
}
