// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/http"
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
	sharePollFar    = 50 * time.Millisecond  // … elsewhere
	shareWatch      = 100 * time.Millisecond // the watchdog while the mouse is away
	shareNear       = 64                     // "near": pixels from a stretch
	shareGuardEvery = 200 * time.Millisecond // the emergency guard
	shareStuck      = time.Second            // events waiting this long untaken: the Go side is stuck
	shareChordStuck = 700 * time.Millisecond // Ctrl+Alt+Esc pressed and the mouse not back yet: force it
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/sharemouse", s.localOnly(s.getShareMouse))
		s.mux.Handle("PUT /api/sharemouse", s.localOnly(s.putShareMouse))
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

// newShareHost makes the host; tests replace it.
var newShareHost = func(s *Server) shareHost { return platformShareHost{s} }

// ---- state -----------------------------------------------------------------------------------------------------

type shareSink interface {
	sharemouse.Sink
	state() string
	close()
	setTile(sharemouse.Size)
}

type shareState struct {
	once  sync.Once
	host  shareHost
	snap  func(*Server) []model.Device // shareSnapshot when the state was made
	m     *sharemouse.Machine
	q     *sharemouse.Queue
	f     *sharemouse.HookFilter
	hooks atomic.Pointer[func()] // takes the hooks out (nil while none are in)
	kick  chan struct{}

	mu      sync.Mutex
	links   map[string]shareSink       // device id → its link (open or opening)
	sizes   map[string]sharemouse.Size // device id → its desktop / screen size as it last said
	states  map[string]string          // device id → the state its last link attempt left
	current []sharemouse.Link          // what the edge watcher looks at
	warm    map[string]func()          // device id → open its link ahead of a visit (phones)
	ins     map[string]*shareInSession // open incoming sessions, by device
	in      *shareInSession            // the one whose mouse is here now
	sig     string                     // the last state published
	running bool                       // the watcher goroutine runs
	stopW   context.CancelFunc
	tiles   map[string]sharemouse.Size
	needs   shareNeedsState // what the person must allow first (sharemouse_needs.go)
}

func (s *Server) smState() *shareState {
	st := &s.ext().share
	st.once.Do(func() {
		st.host, st.snap = newShareHost(s), shareSnapshot
		st.q = sharemouse.NewQueue()
		st.f = &sharemouse.HookFilter{Q: st.q}
		st.kick = make(chan struct{}, 1)
		st.links, st.sizes, st.states = map[string]shareSink{}, map[string]sharemouse.Size{}, map[string]string{}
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
		case d.Kind == "phone" && strings.EqualFold(d.OS, "android"):
			out = append(out, shareDevice{dev: d, phone: true})
		}
	}
	return out
}

func (st *shareState) tile(d shareDevice) sharemouse.Size {
	st.mu.Lock()
	sz := st.sizes[d.dev.ID]
	st.mu.Unlock()
	if d.phone {
		return sharemouse.PhoneTile(sz)
	}
	return sharemouse.PCTile(sz)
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
		if v := l.state(); v != "" {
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
}

func (s *Server) shareCan() bool { return s.opt.Demo || s.smState().host.Supported() }

// demoPlaces: what --demo shows before anything was arranged (Pixel 8 on the left of the big screen).
var demoPlaces = []config.SharePlace{{ID: demoPixel, Screen: 0, Edge: "left", At: 240}}

func (s *Server) smView() smView {
	cfg := s.cfg.Get()
	v := smView{Can: s.shareCan(), On: cfg.ShareMouse.On, Clipboard: cfg.ShareMouse.Clipboard, Accept: cfg.ShareMouse.Accept,
		Back: s.shareBackKey(), How: platform.ShareHowEdge, Needs: []platform.ShareNeed{}, Screens: []shareScreenJSON{}, Devices: []shareDeviceJSON{}}
	if !v.Can {
		return v
	}
	v.How, v.Needs = s.shareHow(), s.shareNeedsKnown()
	screens := s.shareScreens()
	for _, sc := range screens {
		v.Screens = append(v.Screens, shareScreenJSON{sc.Index, sc.X, sc.Y, sc.W, sc.H, sc.Primary})
	}
	st := s.smState()
	devs := s.shareDevices()
	tiles := map[string]sharemouse.Size{}
	for _, d := range devs {
		tiles[d.dev.ID] = st.tile(d)
	}
	stored := cfg.ShareMouse.Places
	if s.opt.Demo && stored == nil {
		stored = demoPlaces
	}
	places := map[string]sharemouse.Place{}
	for _, p := range sharemouse.Resolve(screens, toPlaces(stored), tiles) {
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
			j.Place = &sharePlaceJSON{p.Screen, string(p.Edge), p.At}
		}
		v.Devices = append(v.Devices, j)
	}
	if _, id := st.m.Where(); id != "" {
		v.Now = id
	}
	return v
}

// maxSharePut: the largest PUT /api/sharemouse body (config.MaxSharePlaces places of about 100 bytes each).
const maxSharePut = 256 << 10

func toPlaces(ps []config.SharePlace) []sharemouse.Place {
	out := make([]sharemouse.Place, 0, len(ps))
	for _, p := range ps {
		out = append(out, sharemouse.Place{ID: p.ID, Screen: p.Screen, Edge: sharemouse.Edge(p.Edge), At: p.At})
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
	var in struct {
		Clipboard *bool               `json:"clipboard"`
		Accept    *bool               `json:"accept"`
		Places    *[]sharemouse.Place `json:"places"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSharePut)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		shareRefuse(w, sharemouse.CodeBad, "That arrangement couldn't be read.")
		return
	}
	var places []config.SharePlace
	if in.Places != nil {
		if !s.shareCan() {
			shareRefuse(w, sharemouse.CodeBad, "This PC can't share its mouse and keyboard yet.")
			return
		}
		if len(*in.Places) > config.MaxSharePlaces { // an abuse bound, not a device limit
			shareRefuse(w, sharemouse.CodeBad, "That arrangement couldn't be read.")
			return
		}
		st := s.smState()
		tiles, names := map[string]sharemouse.Size{}, map[string]string{}
		for _, d := range s.shareDevices() {
			tiles[d.dev.ID], names[d.dev.ID] = st.tile(d), d.dev.Name
		}
		ok, err := sharemouse.Check(s.shareScreens(), *in.Places, tiles, names)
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
			places = append(places, config.SharePlace{ID: p.ID, Screen: p.Screen, Edge: string(p.Edge), At: p.At})
		}
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		if in.Clipboard != nil {
			c.ShareMouse.Clipboard = *in.Clipboard
		}
		if in.Accept != nil {
			c.ShareMouse.Accept = *in.Accept
		}
		if in.Places != nil {
			c.ShareMouse.Places = places
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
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
	kicked := true
	for {
		s.shareNeedsPoll()
		s.shareReconcile(ctx, kicked)
		select {
		case <-ctx.Done():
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
	cfg := s.cfg.Get()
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
	tiles := map[string]sharemouse.Size{}
	for _, d := range devs {
		byID[d.dev.ID] = d
		tiles[d.dev.ID] = st.tile(d)
	}
	links := sharemouse.Links(screens, toPlaces(cfg.ShareMouse.Places), tiles)
	var targets []sharemouse.Target
	want := map[string]bool{}
	warm := map[string]func(){}
	for _, l := range links {
		d := byID[l.ID]
		want[l.ID] = true
		if !d.phone && !d.dev.Online {
			continue // an offline PC: no link to try
		}
		sink := s.shareLink(ctx, d)
		sink.setTile(l.Tile)
		state := s.deviceState(d)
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
		os := strings.ToLower(d.dev.OS)
		if d.phone && os == "" {
			os = "android"
		}
		t := sharemouse.Target{Link: l, Sink: osSink{Sink: sink, os: os}, State: state}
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-st.q.Signal():
			evs, over := st.q.Take(buf, s.now())
			st.m.Input(evs, over)
			buf = evs[:0]
			continue
		case <-timer.C:
		}
		if ph, _ := st.m.Where(); ph == sharemouse.Away {
			if raw != nil && near {
				raw.Arm(false)
				near = false
			}
			h := st.host.Health()
			h.HookSeen = st.f.Seen()
			st.m.Tick(h)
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
			if l.Near(p, shareNear) {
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

// shareSetSize records a device's desktop or screen size and lets the manager re-tile when it changed.
func (s *Server) shareSetSize(id string, sz sharemouse.Size) {
	st := s.smState()
	st.mu.Lock()
	changed := st.sizes[id] != sz
	st.sizes[id] = sz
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
func (s *Server) shareClipOut() (string, bool) {
	cfg := s.cfg.Get()
	if !cfg.ShareMouse.Clipboard || s.opt.Demo {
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
func (s *Server) shareClipIn(text, fromID, fromName string) {
	if !s.cfg.Get().ShareMouse.Clipboard || strings.TrimSpace(text) == "" || len(text) > maxClipboard {
		return
	}
	h := clipHash(text)
	if s.clip.isLast(h) {
		return
	}
	s.clip.bump()
	s.applyClip(text, "") // remembers the hash: the clipboard listener doesn't sync it straight back out
	s.recordClip(text, fromID, fromName)
}

// clampShareText keeps the device side's text inside what it takes.
func clampShareText(t string) string {
	if r := []rune(t); len(r) > maxShareClip {
		return string(r[:maxShareClip])
	}
	return t
}

// osSink tells this PC's capture which kind of device the mouse just went onto (platform.ShareTargetOS), so a
// Mac sends Command as Command to another Mac and as Ctrl everywhere else. A comparable value: the machine finds
// the current target again by comparing sinks.
type osSink struct {
	sharemouse.Sink
	os string
}

func (o osSink) Enter(pos sharemouse.FPoint) bool {
	platform.ShareTargetOS(o.os)
	if !o.Sink.Enter(pos) {
		platform.ShareTargetOS("")
		return false
	}
	return true
}
