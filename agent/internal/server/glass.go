// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	_ "image/jpeg" // album art
	_ "image/png"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/glass/core"
	"orbit/internal/glass/run"
	"orbit/internal/glass/scene"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The Windows glass shell (PROTOCOL 70, docs/SHELL.md; internal/glass draws it and reads Windows): Orbithread's own dock,
// bar, rail or hub in place of the taskbar, the notification centre and the quick actions. Here: its settings, its
// switching on and off with them, and what the agent adds to it: what plays, the devices, phone and agent
// notifications, the island's cards (in style bar) and Coding mode. While it is off nothing of that is gathered.
//
//	GET  /api/app/glass → {"supported","reason"?,"style","rest","hideTaskbar","light","takeKeys","running","error"?,"hotkey",
//	                       "hotkeyError"?,"notices":"allowed"|"denied"|"unknown"|"unavailable","speed"?}
//	GET  /api/app/glass/perf → the running shell's record of its own speed (core.PerfReport)
//	PUT  /api/app/glass {"style"?,"rest"?,"hideTaskbar"?,"light"?,"takeKeys"?,"on"?} → the new state. "on":true without a style is
//	                       Float (or stays the style it has), false is off
//	POST /api/app/glass/notices → asks Windows for its notifications, or opens its settings page when it said no

// The shell, as variables so tests can fake it.
var (
	glassApply     = run.Apply
	glassStop      = run.Stop
	glassStatus    = run.GetStatus
	glassAsk       = run.AskNotices
	glassSupported = run.Supported
	glassPerf      = run.Perf
	glassOnChange  = run.OnChange
	glassRecover   = core.RecoverTaskbar
	glassDir       = platform.DataDir
	glassGuard     = func() string { return "" } // glass_windows.go
)

const (
	glassFresh       = 50 * time.Second // the state is built again after this long though nothing changed (countdowns)
	glassAgentMax    = 20               // agents' messages among the notifications
	glassArtMax      = 512              // px; what a phone reports as album art is far smaller
	intentGlass      = "settings:glass"
	glassFeedPrefix  = "feed:"
	glassAgentPrefix = "agent:"
)

type glassState struct {
	mu      sync.Mutex // one Apply at a time; the fields below
	started bool       // StartGlass ran, and its stop didn't
	set     core.Settings
	host    *glassHost

	telling sync.Mutex                 // the last glassChanged reads the last status
	bar     atomic.Bool                // the shell runs with a bar that has the island
	live    atomic.Pointer[glassHost]  // the host while the shell watches it
	isle    atomic.Pointer[func()]     // wakes the media island's loop (media_island.go)
	last    atomic.Pointer[run.Status] // the last one OnChange saw
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/app/glass", s.localOnly(s.getGlass))
		s.mux.Handle("PUT /api/app/glass", s.localOnly(s.putGlass))
		s.mux.Handle("GET /api/app/glass/perf", s.localOnly(s.getGlassPerf))
		s.mux.Handle("POST /api/app/glass/notices", s.localOnly(s.postGlassNotices))
	})
	g := settingGroups[0] // the settings file's keys (settingskeys.go) go through PUT too
	g.id, g.method, g.path, g.fill = "glass", http.MethodPut, "/api/app/glass", nil
	g.handle = func(s *Server) http.HandlerFunc { return s.putGlass }
	settingGroups = append(settingGroups, g)
	// The island's cards are the bar's too: hear of them where they are handed over.
	set := islandCardsSet
	islandCardsSet = func(cards []platform.IslandCard) {
		set(cards)
		if h := glassCards.Load(); h != nil {
			h.poke()
		}
	}
}

// glassCards is the host that shows the island's cards; cards are handed over without their Server.
var glassCards atomic.Pointer[glassHost]

// RecoverGlass puts the Windows taskbar back after an Orbithread that ended without doing it. cmd/orbit calls it at every
// start, as soon as it is the only one running, and after an uninstall ended the running one.
func RecoverGlass() {
	if goos != "windows" {
		return
	}
	if err := glassRecover(glassDir()); err != nil {
		logf("glass shell: the taskbar: %v", err)
	}
}

// glassWhyNot is why this Orbithread has no glass shell, "" when it has.
func (s *Server) glassWhyNot() string {
	switch {
	case goos != "windows":
		return core.ErrUnsupported.Error()
	case s.opt.Demo:
		return "the demo leaves the taskbar alone"
	case s.opt.DryRun:
		return "a dry run leaves the taskbar alone"
	}
	if err := glassSupported(); err != nil {
		return err.Error()
	}
	return ""
}

// StartGlass runs the shell as the settings say until stop is called (the Windows app, cmd/orbit/gui.go). Without it, as
// in a headless run, the settings are only kept. stop returns when the taskbar is back.
func (s *Server) StartGlass() (stop func()) {
	if s.glassWhyNot() != "" {
		return func() {}
	}
	RecoverGlass()
	g := &s.glass
	g.mu.Lock()
	g.started, g.host = true, &glassHost{s: s}
	g.mu.Unlock()
	glassOnChange(s.glassChanged)
	s.cfg.Watch(func(old, new config.Config) {
		if old.GlassShell != new.GlassShell {
			go s.applyGlass(false)
		} else if h := g.live.Load(); h != nil {
			h.poke() // features, the pause, the island's hidden devices…
		}
	})
	go s.applyGlass(false) // Explorer may be slow at sign-in
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.started = false
			glassStop()
			s.glassChanged()
		})
	}
}

// applyGlass makes the shell be as the settings say; unchanged settings do nothing. again also starts one that ended
// by itself, though nothing changed: someone asked for it.
func (s *Server) applyGlass(again bool) {
	g := &s.glass
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.started {
		return
	}
	c := s.cfg.Get().GlassShell
	set := core.Settings{Style: core.Off}
	if core.Style(c.Style) != core.Off {
		set = core.Settings{Style: core.Style(c.Style), Rest: core.Rest(c.Rest), HideTaskbar: c.HideTaskbar, Light: c.Light, TakeKeys: c.TakeKeys, Dir: glassDir(), Guard: glassGuard()}
	}
	was := g.set
	if was.Style == "" {
		was.Style = core.Off
	}
	if set == was && !(again && set.Style != core.Off && !glassStatus().Running) {
		return
	}
	g.set = set
	if err := glassApply(set, g.host); err != nil {
		logf("glass shell: %v", err)
	}
	s.glassChanged()
}

// glassChanged: the shell started, stopped, changed its style or says something else about itself.
func (s *Server) glassChanged() {
	s.glass.telling.Lock()
	defer s.glass.telling.Unlock()
	st := glassStatus()
	old := s.glass.last.Swap(&st)
	s.setGlassBar(st.Running && st.Style == core.Bar)
	if st.Error != "" && (old == nil || old.Error != st.Error) {
		logf("glass shell: %s", st.Error)
	}
}

func (s *Server) setGlassBar(on bool) {
	if s.glass.bar.Swap(on) == on {
		return
	}
	if f := s.glass.isle.Load(); f != nil {
		(*f)()
	}
	s.glassPoke()
}

// glassHasIsland: the shell's bar shows the island, so its own window stays away.
func (s *Server) glassHasIsland() bool { return s.glass.bar.Load() }

// glassIsland has poke called whenever glassHasIsland changes.
func (s *Server) glassIsland(poke func()) { s.glass.isle.Store(&poke) }

// glassPoke: something the shell may show has changed.
func (s *Server) glassPoke() {
	if h := s.glass.live.Load(); h != nil {
		h.poke()
	}
}

// ---- HTTP ------------------------------------------------------------------------------------------------

type glassJSON struct {
	Supported   bool   `json:"supported"`
	Reason      string `json:"reason,omitempty"`
	Style       string `json:"style"`
	Rest        string `json:"rest"`
	HideTaskbar bool   `json:"hideTaskbar"`
	Light       bool   `json:"light"`
	TakeKeys    bool   `json:"takeKeys"`
	Running     bool   `json:"running"`
	Error       string `json:"error,omitempty"`
	Hotkey      string `json:"hotkey"`
	HotkeyError string `json:"hotkeyError,omitempty"`
	Notices     string `json:"notices"`

	Speed *glassSpeed `json:"speed,omitempty"` // while it runs
}

// glassSpeed is the shell's record of its own speed (core.PerfReport) in short.
type glassSpeed struct {
	Openings int     `json:"openings"`      // so many are in the record, with the glass and the style of now
	OpensIn  float64 `json:"opensInMs"`     // 0: none of them came to its end yet
	Missed   float64 `json:"missedPercent"` // of the display's frames
	Stutters int     `json:"stuttered"`     // openings that left out too many of them to be smooth
	Slow     bool    `json:"slow"`
	SlowMs   float64 `json:"slowMs,omitempty"`
	Cause    string  `json:"cause,omitempty"`
	Glass    string  `json:"glass"` // blur, tint or opaque
	GlassWhy string  `json:"glassWhy"`
}

func (s *Server) glassView() glassJSON {
	c := s.cfg.Get().GlassShell
	out := glassJSON{Style: c.Style, Rest: c.Rest, HideTaskbar: c.HideTaskbar, Light: c.Light, TakeKeys: c.TakeKeys, Notices: "unknown", Reason: s.glassWhyNot()}
	if out.Supported = out.Reason == ""; !out.Supported {
		return out
	}
	st := glassStatus()
	out.Running, out.Error, out.Hotkey, out.HotkeyError, out.Notices = st.Running, st.Error, st.Hotkey, st.HotkeyError, st.Notices
	if p, ok := glassPerf(); ok {
		out.Speed = &glassSpeed{p.Openings, p.OpensIn, p.Missed, p.Stuttered, p.Slow, p.SlowMs, p.Cause, p.Around.Glass, p.Around.GlassWhy}
	}
	return out
}

// getGlassPerf is the running shell's record of its own speed. It has times and counts, and nothing of what the shell shows.
func (s *Server) getGlassPerf(w http.ResponseWriter, r *http.Request) {
	p, ok := glassPerf()
	if !ok {
		writeErr(w, http.StatusNotFound, "the glass shell isn't running")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) getGlass(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.glassView())
}

func (s *Server) putGlass(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On          *bool   `json:"on"`
		Style       *string `json:"style"`
		Rest        *string `json:"rest"`
		HideTaskbar *bool   `json:"hideTaskbar"`
		Light       *bool   `json:"light"`
		TakeKeys    *bool   `json:"takeKeys"`
	}
	if !decode(w, r, &in) {
		return
	}
	switch why := s.glassWhyNot(); {
	case in.Style != nil && !core.ValidStyle(*in.Style):
		writeErr(w, http.StatusBadRequest, "style must be one of "+strings.Join(config.GlassStyles(), ", "))
		return
	case in.Rest != nil && !core.ValidRest(*in.Rest):
		writeErr(w, http.StatusBadRequest, "rest must be one of "+strings.Join(config.GlassRests(), ", "))
		return
	case in.On == nil && in.Style == nil && in.Rest == nil && in.HideTaskbar == nil && in.Light == nil && in.TakeKeys == nil:
		writeErr(w, http.StatusBadRequest, "style, rest, hideTaskbar, light or takeKeys is required")
		return
	case why != "":
		writeErr(w, http.StatusNotImplemented, why)
		return
	}
	_, err := s.cfgFor(r).Update(func(c *config.Config) error {
		g := &c.GlassShell
		if in.Style != nil {
			g.Style = *in.Style
		}
		if in.Rest != nil {
			g.Rest = *in.Rest
		}
		if in.On != nil && *in.On {
			g.TurnOn()
		} else if in.On != nil {
			g.Style = string(core.Off)
		}
		if in.HideTaskbar != nil {
			g.HideTaskbar = *in.HideTaskbar
		}
		if in.Light != nil {
			g.Light = *in.Light
		}
		if in.TakeKeys != nil {
			g.TakeKeys = *in.TakeKeys
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.applyGlass(true)
	writeJSON(w, http.StatusOK, s.glassView())
}

func (s *Server) postGlassNotices(w http.ResponseWriter, r *http.Request) {
	if why := s.glassWhyNot(); why != "" {
		writeErr(w, http.StatusNotImplemented, why)
		return
	}
	if _, err := glassAsk(); err != nil {
		logf("glass shell: notifications: %v", err)
	}
	writeJSON(w, http.StatusOK, s.glassView())
}

// ---- what the agent adds ---------------------------------------------------------------------------------

// glassHost is the agent's side of the shell. It listens to the live events like a dashboard does, and builds its part
// of the state again only when one of them came.
type glassHost struct {
	s      *Server
	tracks islandTracker

	changed atomic.Pointer[func()]
	dirty   atomic.Bool

	mu    sync.Mutex
	devs  []model.Device // from the last "devices" event; nil: none yet
	st    core.State     // as built last
	built time.Time
	item  *platform.MediaIslandItem // st.Media's
	cards map[string]platform.IslandCard
	art   *core.Image
	artOf string
}

func (h *glassHost) poke() {
	h.dirty.Store(true)
	if f := h.changed.Load(); f != nil {
		(*f)()
	}
}

// Watch follows the live events until stop.
func (h *glassHost) Watch(changed func()) (stop func()) {
	h.changed.Store(&changed)
	h.s.glass.live.Store(h)
	glassCards.Store(h)
	sub := h.s.events.subscribe(h.s.localPeer())
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case e := <-sub.ch:
				switch e.Type {
				case "devices":
					if de, ok := e.Data.(devicesEvent); ok {
						h.setDevices(de.Devices)
					}
				case "notify", "agentmsg", "privacy", "config":
				default:
					continue
				}
				h.poke()
			}
		}
	}()
	h.poke()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.s.events.unsubscribe(sub)
			close(quit)
			<-done
			if h.changed.CompareAndSwap(&changed, nil) { // else the next shell watches already
				h.s.glass.live.CompareAndSwap(h, nil)
				glassCards.CompareAndSwap(h, nil)
				h.mu.Lock() // nobody's messages are kept for a shell that is off
				h.devs, h.st, h.built, h.item, h.cards, h.art, h.artOf = nil, core.State{}, time.Time{}, nil, nil, nil, ""
				h.mu.Unlock()
			}
		})
	}
}

func (h *glassHost) setDevices(devs []model.Device) {
	h.mu.Lock()
	h.devs = devs
	h.mu.Unlock()
	h.tracks.observe(devs)
}

func (h *glassHost) State() core.State {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if h.dirty.Swap(false) || h.built.IsZero() || now.Sub(h.built) > glassFresh {
		h.build(now)
	}
	st := h.st
	st.Now = now
	return st
}

// build gathers the agent's part. h.mu is held.
func (h *glassHost) build(now time.Time) {
	s := h.s
	h.built, h.item, h.cards = now, nil, nil
	cfg := s.cfg.Get()
	st := core.State{Switches: []core.Switch{s.glassCoding()}}
	defer func() { h.st = st }()
	// Before the pause's return: privacy mode keeps Windows' own notifications out of the shell too (run.joined),
	// and it does so while Orbithread is paused.
	private := s.privacyOn()
	st.Private = private
	if cfg.Privacy.Paused(s.opt.Now()) { // PROTOCOL 48.2: Orbithread shows nothing; Windows' part goes on
		st.Quiet = true
		return
	}
	st.Quiet = private || s.dndOn()
	if h.devs == nil {
		h.devs = s.reg.Snapshot(false)
		h.tracks.observe(h.devs)
	}
	st.Devices = glassDevices(h.devs)
	isl := cfg.Island
	isl.Media, isl.SnoozeUntil = true, nil // that switch and the snooze are the island window's; which devices count is both's
	if it := h.tracks.pick(h.devs, isl, s.opt.Now()); it != nil {
		h.item = it
		st.Media = &core.Media{Title: it.Title, Artist: it.Artist, Device: it.Device, DeviceID: it.DeviceID, Playing: it.Playing,
			PosMs: it.PositionMs, DurMs: it.DurationMs, At: it.At, Art: h.artwork(it.Art)}
	}
	have := map[string]platform.IslandCard{}
	for _, c := range s.Cards() {
		have[c.ID] = c
	}
	h.cards = have
	bar := s.glassHasIsland()
	if bar { // everywhere else the island itself shows them
		st.Cards = s.glassCardList(private, now)
		if p := s.voice().steadyPill(); p != nil {
			// Someone is being listened to or recorded: the bar's pill says so, whatever plays.
			st.Media, h.item = nil, nil
			st.Cards = slices.Insert(st.Cards, 0, core.Card{ID: "steady", Icon: glassIcon(p.Icon), Title: cmp.Or(p.Text, p.Title), Live: p.Accent == "live"})
		}
	}
	if private { // PROTOCOL 48: nobody's messages on a screen that others may see
		return
	}
	st.Notices = append(s.glassAgentNotices(have, bar, now), s.glassFeed(cfg, now)...)
	slices.SortStableFunc(st.Notices, func(a, b core.Notice) int { return b.At.Compare(a.At) })
}

func (s *Server) glassCoding() core.Switch {
	sw := core.Switch{ID: "coding", Label: "Coding mode", Icon: "code", Line: "Off"}
	if s.codingAvailable() != nil {
		sw.Missing, sw.Line = true, "Off in Orbithread's features"
		return sw
	}
	if s.coding().eng.Running() {
		sw.On, sw.Line = true, "On"
	}
	return sw
}

// glassDevices are the user's other PCs and phones, those that are there first.
func glassDevices(devs []model.Device) []core.Device {
	var out []core.Device
	for _, d := range devs {
		if d.Hidden || d.Source == "self" || d.Source == "accessory" || d.ParentID != "" || !(d.Agent || d.Source == "report") {
			continue
		}
		x := core.Device{ID: d.ID, Name: platform.CleanDisplay(d.Name, 40), Kind: d.Kind, Online: d.Online, Battery: -1, Line: "Offline"}
		if d.Battery != nil {
			x.Battery = min(max(d.Battery.Level, 0), 100)
		}
		switch {
		case d.Off:
			x.Line = "Orbithread is off there"
		case d.Online && (d.Via == "lan" || d.Via == "bt"):
			x.Line = "Nearby"
		case d.Online:
			x.Line = "Online"
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b core.Device) int {
		switch {
		case a.Online == b.Online:
			return 0
		case a.Online:
			return -1
		}
		return 1
	})
	return out
}

// artwork is the picture of a data: URI, kept until another comes. h.mu is held.
func (h *glassHost) artwork(uri string) *core.Image {
	if uri != h.artOf {
		h.artOf, h.art = uri, artImage(uri)
	}
	return h.art
}

func artImage(uri string) *core.Image {
	_, b64, ok := strings.Cut(uri, ";base64,")
	if !ok || !strings.HasPrefix(uri, "data:image/") {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > glassArtMax || c.Height > glassArtMax {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	px := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy())) // premultiplied, as the shell wants it
	draw.Draw(px, px.Bounds(), src, src.Bounds().Min, draw.Src)
	for i := 0; i+3 < len(px.Pix); i += 4 {
		px.Pix[i], px.Pix[i+2] = px.Pix[i+2], px.Pix[i]
	}
	f := fnv.New64a()
	f.Write(raw)
	return &core.Image{Key: "art:" + strconv.FormatUint(f.Sum64(), 16), W: px.Rect.Dx(), H: px.Rect.Dy(), Pix: px.Pix}
}

// glassIcons are the shell's names for the dashboard's icons it calls otherwise.
var glassIcons = map[string]string{"sparkles": "spark", "message": "chat", "calendar": "cal", "alert": "bell", "monitor": "pc",
	"leaf": "battery", "list_checks": "check", "app_window": "expand", "clipboard": "copy", "file": "note", "send": "plane",
	"record": "mic", "download": "folder"}

func glassIcon(name string) string {
	if core.HasIcon(name) {
		return name
	}
	return glassIcons[name]
}

// glassCardList are the island's cards for the bar. While the screen may be shared only those that may show then.
func (s *Server) glassCardList(private bool, now time.Time) []core.Card {
	var out []core.Card
	cards := s.Cards()
	slices.SortStableFunc(cards, func(a, b platform.IslandCard) int { // controls after news, as on the island
		switch {
		case a.Quiet == b.Quiet:
			return 0
		case a.Quiet:
			return 1
		}
		return -1
	})
	for _, c := range cards {
		if private && !c.Shared || !c.Until.IsZero() && !now.Before(c.Until) {
			continue
		}
		x := core.Card{ID: c.ID, Icon: glassIcon(c.Icon), Title: c.Title, Text: c.Text, Live: c.Accent == "live", Secret: c.Secret}
		if x.Title == "" { // what was said, or an answer without a title
			x.Title, x.Text = x.Text, ""
		}
		if left := c.Ends.Sub(now); !c.Ends.IsZero() && left > 0 {
			when := "in under a minute"
			if m := int(left / time.Minute); m > 0 {
				when = fmt.Sprintf("in %d min", m)
			}
			x.Text = strings.TrimPrefix(x.Text+" · "+when, " · ")
		}
		for _, b := range c.Buttons {
			x.Buttons = append(x.Buttons, core.Button{ID: b.ID, Label: b.Label, Primary: b.Primary})
		}
		out = append(out, x)
	}
	return out
}

// glassSeen is the time of a notification that may not pop up, only collect: the shell shows an older one no more.
func glassSeen(at, now time.Time) time.Time {
	if seen := now.Add(-scene.ToastFor); at.After(seen) {
		return seen
	}
	return at
}

// glassFeed are the phones' and agents' notifications Orbithread keeps (GET /api/notifications).
func (s *Server) glassFeed(cfg config.Config, now time.Time) []core.Notice {
	if !cfg.Modules.Notifications {
		return nil
	}
	s.feedMu.Lock()
	feed := slices.Clone(s.feed)
	s.feedMu.Unlock()
	pops := cfg.Notify && !s.notifsElsewhere()
	out := make([]core.Notice, 0, len(feed))
	for _, it := range feed {
		text := it.Title + "\n" + it.Text
		n := core.Notice{ID: glassFeedPrefix + it.ID, Source: "orbit", App: cmp.Or(it.App, it.FromName), Title: cmp.Or(it.Title, it.App), Text: it.Text, At: it.Time}
		if phone := !strings.HasPrefix(it.From, "x:"); phone && !(pops && s.popsUp(it.Pkg, "", text)) {
			n.At = glassSeen(n.At, now)
		}
		if otpCode(text) != "" {
			n.Buttons = append(n.Buttons, core.Button{ID: "code", Label: "Copy code", Primary: true})
		}
		for _, a := range it.Actions {
			id := "act" + strconv.Itoa(a.Index)
			if a.Reply { // typed in Orbithread's window
				id = "open"
			}
			n.Buttons = append(n.Buttons, core.Button{ID: id, Label: a.Title})
		}
		n.Buttons = append(n.Buttons[:min(len(n.Buttons), 4)], core.Button{ID: "dismiss", Label: "Dismiss"})
		out = append(out, n)
	}
	return out
}

// glassAgentNotices are what agents ask (until it's answered) and tell (until it's read), newest first. The bar has those
// with a card on its island already.
func (s *Server) glassAgentNotices(cards map[string]platform.IslandCard, bar bool, now time.Time) []core.Notice {
	if !s.featureOn("agents") {
		return nil
	}
	s.amsg.mu.Lock()
	defer s.amsg.mu.Unlock()
	list := s.agentLocked().list
	var out []core.Notice
	for i := len(list) - 1; i >= 0 && len(out) < glassAgentMax; i-- {
		m := list[i]
		if m.Quiet || m.Kind == "question" && m.State != "open" || m.Kind != "question" && m.Read {
			continue
		}
		card, has := cards[glassAgentPrefix+m.ID]
		if has && bar {
			continue
		}
		n := core.Notice{ID: glassAgentPrefix + m.ID, Source: "orbit", App: "orbit", Title: m.Agent, Text: m.Title, At: m.Created}
		if s.agentStep(m.Agent, urgencyOf(m)) < stepNotify { // the user's ladder: the island's card, no notification
			n.At = glassSeen(n.At, now)
		}
		if w := msgWhere(m); w != "" {
			n.Title += " · " + w
		}
		switch {
		case m.Kind == "question" && m.Tool != "": // a permission: the card knows which answers may be given without reading it all
			for _, b := range card.Buttons {
				n.Buttons = append(n.Buttons, core.Button{ID: "card:" + b.ID, Label: b.Label, Primary: b.Primary})
			}
			if !has {
				n.Buttons = []core.Button{{ID: "open", Label: "Review", Primary: true}}
			}
		case m.Kind == "question":
			if m.Questions == nil { // a form is answered on its page
				for j, o := range m.Options[:min(len(m.Options), 4)] {
					n.Buttons = append(n.Buttons, core.Button{ID: "a" + strconv.Itoa(j), Label: o})
				}
			}
			n.Buttons = append(n.Buttons, core.Button{ID: "open", Label: "Answer", Primary: true})
		default:
			n.Buttons = []core.Button{{ID: "open", Label: "Open", Primary: true}, {ID: "dismiss", Label: "Dismiss"}}
		}
		out = append(out, n)
	}
	return out
}

// ---- what a click does -----------------------------------------------------------------------------------

// Search: Windows' apps are all there is to find here; what else Orbithread can do is in its quick search.
func (h *glassHost) Search(string) []core.Result { return nil }

// errGlassAct: neither Windows nor Orbithread has a use for that click. It doesn't say for which: the shell shows and logs it,
// and an action's ID may be the name of a network or an app.
var errGlassAct = errors.New("that can't be done from here")

func (h *glassHost) Act(a core.Action) error {
	s := h.s
	switch a.Kind {
	case "media":
		return h.media(a.ID)
	case "switch":
		if a.ID != "coding" {
			break
		}
		if err := s.codingAvailable(); err != nil {
			return err
		}
		defer h.poke()
		return s.setCodingManual(a.Value != 0, 0, "")
	case "card":
		return h.card(a.ID, a.Arg)
	case "notice", "noticeButton":
		defer h.poke()
		if id, ok := strings.CutPrefix(a.ID, glassAgentPrefix); ok {
			return s.glassAgentClick(id, a.Arg)
		}
		if id, ok := strings.CutPrefix(a.ID, glassFeedPrefix); ok {
			return s.glassFeedClick(id, a.Arg)
		}
	case "clearNotices":
		defer h.poke()
		return h.clear()
	case "ask": // the quick launcher, as its shortcut, with what was typed here
		s.launcherText.put(a.Arg)
		if !openLauncher(s.LauncherURL) {
			s.Show(IntentPalette)
		}
		return nil
	case "settings":
		s.showSettingsIntent(intentGlass)
		return nil
	}
	return errGlassAct
}

// media runs a button on what is shown, the way the island's do.
func (h *glassHost) media(id string) error {
	h.mu.Lock()
	it := h.item
	h.mu.Unlock()
	if it == nil {
		return platform.ErrNoMedia
	}
	action := map[string]string{"prev": model.MediaPrevious, "next": model.MediaNext, "toggle": model.MediaPlay}[id]
	if id == "toggle" && it.Playing {
		action = model.MediaPause
	}
	return h.s.mediaIslandControl(it.DeviceID, action)
}

// card is a click on a card (button "") or on one of its buttons. The card's own click opens what it is about, or
// takes one away that asks nothing; it never answers.
func (h *glassHost) card(id, button string) error {
	h.mu.Lock()
	c, ok := h.cards[id]
	h.mu.Unlock()
	if !ok {
		return errors.New("that card is gone")
	}
	if button == "" {
		switch {
		case slices.ContainsFunc(c.Buttons, func(b platform.IslandButton) bool { return b.ID == "open" }):
			button = "open"
		case c.Quiet || len(c.Buttons) > 0:
			return nil
		}
	}
	h.s.cardClickedFor(c, button)
	return nil
}

func (h *glassHost) clear() error {
	h.mu.Lock()
	list := h.st.Notices
	h.mu.Unlock()
	h.s.removeFeed(func(model.FeedItem) bool { return true }) // as the dashboard's Clear
	var errs []error
	for _, n := range list {
		if id, ok := strings.CutPrefix(n.ID, glassAgentPrefix); ok && h.s.glassReport(id) {
			errs = append(errs, h.s.glassDismiss(id))
		}
	}
	return errors.Join(errs...)
}

// glassReport: the agent's message asks nothing. A question stays until it is answered.
func (s *Server) glassReport(id string) bool {
	s.amsg.mu.Lock()
	defer s.amsg.mu.Unlock()
	s.agentLocked()
	m := s.agentFind(id)
	return m != nil && m.Kind != "question"
}

// glassDismiss puts an agent's message away through the dashboard's own route.
func (s *Server) glassDismiss(id string) error {
	ctx := auth.WithPeer(context.Background(), s.localPeer())
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/agent/messages/"+url.PathEscape(id)+"/dismiss", nil)
	if err != nil {
		return err
	}
	r.SetPathValue("id", id)
	w := &bufferWriter{h: http.Header{}}
	s.agentDismiss(w, r)
	if w.code >= 400 {
		var e struct{ Error string }
		_ = json.Unmarshal(w.body.Bytes(), &e)
		return errors.New(cmp.Or(e.Error, http.StatusText(w.code)))
	}
	return nil
}

func (s *Server) glassAgentClick(id, button string) error {
	if b, ok := strings.CutPrefix(button, "card:"); ok {
		s.cardClicked(glassAgentPrefix+id, b)
		return nil
	}
	switch button {
	case "", "open":
		s.agentOpen(id)
		return nil
	case "dismiss":
		return s.glassDismiss(id)
	}
	i, err := strconv.Atoi(strings.TrimPrefix(button, "a"))
	s.amsg.mu.Lock()
	s.agentLocked()
	answer := ""
	if m := s.agentFind(id); m != nil && m.Tool == "" && m.Questions == nil && err == nil && i >= 0 && i < len(m.Options) {
		answer = m.Options[i]
	}
	s.amsg.mu.Unlock()
	if answer == "" {
		return errors.New("that question is gone")
	}
	_, err = s.agentSetAnswer(id, answer, s.cfg.Get().Name)
	return err
}

func (s *Server) glassFeedClick(id, button string) error {
	switch button {
	case "", "open":
		s.ShowNotifications()
		return nil
	case "code", "dismiss": // as the toast's buttons
		s.feedToast("notif:" + button + ":" + id)
		return nil
	}
	i, err := strconv.Atoi(strings.TrimPrefix(button, "act"))
	if err != nil {
		return errors.New("that button is gone")
	}
	it, a, text, perr := s.prepareNotifAction(id, i, "")
	if perr != nil {
		return errors.New(perr.msg)
	}
	req, dup := s.nacts.begin(openKey(it, a, text), s.now())
	if !dup { // else the phone still has the last press
		s.sendNotifAction(req, it, a, text, model.OriginLocal)
	}
	return nil
}
