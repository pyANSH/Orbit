// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The media island (docs/SYNC.md 2, platform/mediaisland*.go): a native pill that shows what plays on any of the
// user's devices — PCs, phones, phone-link phones and (island.thisPc) this PC. The source is the device whose media
// most recently started playing (or changed track); island.media, snoozeUntil, snoozedDevices and the menu's Hide
// decide whether it shows. It listens to the same "devices" feed as the dashboard (an internal subscriber of the
// event hub, so the feed runs while the island is on even with no dashboard open) and its buttons go through the
// dashboard's own media paths (runMedia for this PC, deviceMedia for everything else).

// The island, as variables so tests can fake it.
var (
	mediaIslandShow    = platform.ShowMediaIsland
	mediaIslandHost    = platform.SetMediaIslandHost
	mediaIslandStop    = platform.CloseMediaIsland
	islandPrefsSet     = platform.SetIslandPrefs
	islandShortcutsSet = platform.SetIslandShortcuts
	islandListenSet    = platform.SetIslandListen
	mediaChangedSet    = platform.SetMediaChanged
	islandMediaDo      = platform.ControlIslandMedia
)

const (
	mediaIslandEvery = 2 * time.Second  // re-evaluated at least this often (snooze ends, the clock)
	mediaControlWait = 10 * time.Second // a control button's request
	// islandPressTTL: a press from the Mac or Windows island waits in a phone's inbox this long, so one that snapped
	// back (its pending press ran out) can't fire later. The dashboard's keep ringTTL (PROTOCOL 22.2).
	islandPressTTL = 10 * time.Second
)

// islandTracker remembers, per device, when its media last started playing, so the newest play-start wins.
type islandTracker struct {
	mu     sync.Mutex
	seq    int64                  // play-starts so far
	starts map[string]int64       // device id → seq of its latest play-start or new track
	seen   map[string]model.Media // device id → its media last time
	hideAt int64                  // the menu's Hide: hidden until a play-start newer than this
}

// observe records play-starts in devs: a device whose media turned playing, or changed track while playing.
func (t *islandTracker) observe(devs []model.Device) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.starts == nil {
		t.starts, t.seen = map[string]int64{}, map[string]model.Media{}
	}
	here := make(map[string]bool, len(devs))
	for _, d := range devs {
		here[d.ID] = true
		if d.Media == nil {
			delete(t.seen, d.ID)
			continue
		}
		m := *d.Media
		m.Art = "" // not needed to compare; don't keep 32 KB per device
		old, ok := t.seen[d.ID]
		if m.State == model.MediaPlaying && (!ok || old.State != model.MediaPlaying || !old.SameTrack(&m)) {
			t.seq++
			t.starts[d.ID] = t.seq
		}
		t.seen[d.ID] = m
	}
	for id := range t.starts {
		if !here[id] {
			delete(t.starts, id)
			delete(t.seen, id)
		}
	}
}

// hide is the menu's Hide: nothing shows until the next play-start.
func (t *islandTracker) hide() {
	t.mu.Lock()
	t.hideAt = t.seq
	t.mu.Unlock()
}

// pick is what the island shows for devs under the settings isl at now (nil = nothing). Among the devices it may
// show, the playing one that started last wins; when nothing plays, the device that started last overall stays
// (paused — the island compacts and hides after a while) if it may show.
func (t *islandTracker) pick(devs []model.Device, isl config.Island, now time.Time) *platform.MediaIslandItem {
	if !isl.Media || isl.Snoozed(now) {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	allowed := func(d model.Device) bool {
		return d.Media != nil && !(d.Source == "self" && !isl.ThisPC) && !isl.HiddenFor(d.ID) && d.Source != "accessory"
	}
	var best, last *model.Device
	var bestAt, lastAt int64
	for i := range devs {
		d := &devs[i]
		at := t.starts[d.ID]
		if d.Media == nil || at == 0 {
			continue
		}
		if at > lastAt {
			last, lastAt = d, at
		}
		if d.Media.State == model.MediaPlaying && allowed(*d) && at > bestAt {
			best, bestAt = d, at
		}
	}
	if best == nil && last != nil && allowed(*last) {
		best, bestAt = last, lastAt
	}
	if best == nil || bestAt <= t.hideAt {
		return nil
	}
	m := best.Media
	name := best.Name
	if best.Source == "self" {
		name = "this PC"
	}
	item := &platform.MediaIslandItem{DeviceID: best.ID, Device: name, App: m.App, Title: m.Title, Artist: m.Artist, Album: m.Album,
		Playing: m.State == model.MediaPlaying, PositionMs: m.PositionMs, DurationMs: m.DurationMs, At: m.At,
		CanPrev: m.CanPrev, CanNext: m.CanNext, CanSeek: m.CanSeek && m.DurationMs > 0, Art: m.Art, Start: bestAt, Local: best.Source == "self"}
	if item.Local {
		platform.ReadIslandModes(item)
	}
	return item
}

// islandPos converts the saved position.
func islandPos(p *config.IslandPos) *platform.IslandPos {
	if p == nil {
		return nil
	}
	return &platform.IslandPos{Monitor: p.Monitor, X: p.X, Y: p.Y}
}

// islandPrefs are the settings both islands follow (docs/SYNC.md 2a).
func islandPrefs(isl config.Island, now time.Time) platform.IslandPrefs {
	return platform.IslandPrefs{On: isl.Media && !isl.Snoozed(now), HideAfter: time.Duration(isl.HideAfter) * time.Second,
		CallHideAfter: time.Duration(isl.CallHideAfter) * time.Second, Bar: isl.Bar, Reveal: isl.Reveal, PopUp: isl.PopUp,
		Shortcuts: isl.Shortcuts, Opening: isl.Opening, Side: isl.Side, Width: isl.Width, InShare: isl.InShare,
		Mini: isl.TimerPillOn(), Batteries: isl.BatteryRingPlace() == config.RingIsland,
		FloatSc: isl.FloatShortcutsOn(), FloatSt: isl.FloatStatusOn(), Listen: isl.ListenButtonsOn(), Look: isl.Look(), ShowTime: isl.ShowTime,
		ShowDate: isl.ShowDate}
}

// setIslandPrefs stores the settings the island itself changed (On is not one of them: Turn off is Off).
func (s *Server) setIslandPrefs(p platform.IslandPrefs) {
	secs := func(d time.Duration, min int) int {
		v := int(d / time.Second)
		if !config.ValidHideAfter(v, min) {
			v = min
		}
		return v
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		c.Island.HideAfter = secs(p.HideAfter, config.MinHideAfter)
		c.Island.CallHideAfter = secs(p.CallHideAfter, config.MinCallHideAfter)
		c.Island.Bar, c.Island.Reveal, c.Island.PopUp, c.Island.Shortcuts = p.Bar, p.Reveal, p.PopUp, p.Shortcuts
		if config.ValidOpening(p.Opening) { // the Windows island never changes it, and passes it back as it came
			c.Island.Opening = p.Opening
		}
		if config.ValidSide(p.Side) { // likewise
			c.Island.Side = p.Side
		}
		if config.ValidWidth(p.Width) { // likewise
			c.Island.Width = p.Width
		}
		if l := c.Island.Look(); slices.Contains(config.Players, p.Look.Player) && p.Look.Player != l.Player { // the Windows island's settings view
			l.Player = p.Look.Player
			c.Island.SetLook(l)
		}
		return nil
	})
	if err != nil {
		logf("media island: settings: %v", err)
	}
}

// StartMediaIsland runs the media island until stop is called (the Windows app, cmd/orbit/gui.go).
func (s *Server) StartMediaIsland() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	t := &islandTracker{}
	kick := make(chan struct{}, 1)
	poke := func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	s.glassIsland(poke) // the glass shell's bar has an island of its own (glass.go)
	s.cfg.Watch(func(old, new config.Config) {
		shelfChanged := goos == "darwin" && (!reflect.DeepEqual(old.IslandSites, new.IslandSites) ||
			!slices.Equal(old.ShareMouse.Sound, new.ShareMouse.Sound) ||
			!timeEq(old.Privacy.PausedUntil, new.Privacy.PausedUntil) ||
			old.Privacy.On != new.Privacy.On || old.Privacy.AutoOff != new.Privacy.AutoOff || !slices.Equal(old.FeaturesOff, new.FeaturesOff))
		if shelfChanged || !reflect.DeepEqual(old.Island, new.Island) || old.Name != new.Name || old.Privacy.Off != new.Privacy.Off {
			poke()
		}
	})
	mediaIslandHost(&platform.MediaIslandHost{
		Control: s.mediaIslandControl,
		ControlFor: func(item platform.MediaIslandItem, action string) error {
			if !islandTransport(action) {
				return errors.New("unknown media action")
			}
			return s.islandPlayerAction(t, item, action, 0)
		},
		Seek: func(item platform.MediaIslandItem, ms int64) error {
			return s.islandPlayerAction(t, item, model.MediaSeek, ms)
		},
		ToggleShuffle: func(item platform.MediaIslandItem) error {
			return s.islandPlayerAction(t, item, platform.IslandShuffle, 0)
		},
		ToggleRepeat: func(item platform.MediaIslandItem) error {
			return s.islandPlayerAction(t, item, platform.IslandRepeat, 0)
		},
		SetSound: s.setIslandSound,
		Open:     func(id string) { s.Show(DeviceIntent(id)) },
		Snooze: func(until time.Time) {
			if _, err := s.cfg.SnoozeIsland(until); err != nil {
				logf("media island: snooze: %v", err)
			}
		},
		HideFor: func(id string) {
			if _, err := s.cfg.HideIslandFor(id, true); err != nil {
				logf("media island: hide for %s: %v", id, err)
			}
		},
		Hide: func() {
			t.hide()
			poke()
		},
		Settings:    s.showIslandSettings,
		Prefs:       s.setIslandPrefs,
		Shortcut:    s.runIslandShortcut,
		Listen:      s.islandListen, // the Listen and Record group (meeting_keys.go)
		ListenFor:   s.islandListenFor,
		ListenSetup: s.showIslandListenSetup,
		Card:        s.cardClicked,
		CardFor:     s.cardClickedFor,
		Handoff:     s.islandHandoff,   // PROTOCOL 29.3 (phonelink.go)
		SendFiles:   s.islandDropFiles, // drop to send (island_idle.go)
		Off: func() {
			if _, err := s.cfg.Update(func(c *config.Config) error { c.Island.Media = false; return nil }); err != nil {
				logf("media island: turn off: %v", err)
			}
		},
		SavePos: func(p platform.IslandPos) {
			if _, err := s.cfg.SetIslandPos(&config.IslandPos{Monitor: p.Monitor, X: p.X, Y: p.Y}); err != nil {
				logf("media island: save position: %v", err)
			}
		},
	})
	// This PC's player reported a change (the Mac: Music's or Spotify's notification): drop the cached reading and
	// wake the island at once; the device feed for everything else keeps its coalescing.
	heard := make(chan struct{}, 1)
	mediaChangedSet(func() {
		s.staleMedia()
		select {
		case heard <- struct{}{}:
		default:
		}
	})
	done := make(chan struct{})
	islandRunning.Store(true) // cards can show (PROTOCOL 25)
	go func() {
		defer close(done)
		s.runMediaIsland(ctx, t, kick, heard)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			mediaChangedSet(nil)
			cancel()
			<-done
			islandRunning.Store(false)
			s.stopIslandSites()
			mediaIslandStop()
		})
	}
}

// runMediaIsland feeds the island from the "devices" feed while island.media is on. heard is this PC's player
// reporting a change: its media is read again at once.
func (s *Server) runMediaIsland(ctx context.Context, t *islandTracker, kick, heard <-chan struct{}) {
	var sub *eventSub
	defer func() {
		if sub != nil {
			s.events.unsubscribe(sub)
		}
	}()
	tick := time.NewTicker(mediaIslandEvery)
	defer tick.Stop()
	var devs []model.Device
	covered := make(chan struct{}, 1) // another PC's cover arrived (mediacover.go)
	sharp := func() {
		select {
		case covered <- struct{}{}:
		default:
		}
	}
	for {
		cfg := s.cfg.Get()
		if cfg.Privacy.Off { // Orbit off (PROTOCOL 48.2): the island shows nothing, like island.media off
			cfg.Island.Media = false
		}
		switch {
		case cfg.Island.Media && sub == nil:
			sub = s.events.subscribe(nil) // keeps the devices feed running (v3_devices.go) — public view
			devs = s.reg.Snapshot(false)
			t.observe(devs)
		case !cfg.Island.Media && sub != nil:
			s.events.unsubscribe(sub)
			sub, devs = nil, nil
		}
		now := s.opt.Now()
		prefs := islandPrefs(cfg.Island, now)
		if s.glassHasIsland() { // the bar shows it (glass.go): no window, no edge, no peeks here meanwhile
			prefs.On = false
		}
		if goos == "darwin" {
			prefs.SendBlocked = s.shelfSendBlocked(cfg, now)
		}
		prefs.Meeting = s.inMeeting(now) // the call island folds sooner during a meeting (PROTOCOL 25.1)
		islandPrefsSet(prefs)
		shortcuts := islandShortcuts(cfg.HomeShortcuts, s.featureOn)
		if goos == "darwin" && len(cfg.IslandSites) != 0 {
			shortcuts = s.islandSiteStep(shortcuts)
		}
		islandShortcutsSet(shortcuts)
		islandListenSet(s.voice().listenNow())
		all := devs
		if all == nil { // island.media off: the devices without the feed
			all = s.reg.Snapshot(false)
		}
		batts := islandBatteries(all)
		islandIdleSet(islandIdle(now, s.calEvents(now), all))                                                                      // what the open island says while nothing plays
		islandDevicesSet(s.islandDevices(cfg))                                                                                     // drop to send
		islandBatteriesSet(batts)                                                                                                  // the battery ring
		trayBatteriesSet(batts, cfg.Island.BatteryRingPlace() == config.RingTaskbar)                                               // … or in the taskbar
		mediaIslandShow(s.withHandoff(s.islandCover(t.pick(devs, cfg.Island, now), devs, sharp), devs), islandPos(cfg.Island.Pos)) // PROTOCOL 29.3 (phonelink.go)
		var events <-chan Event
		if sub != nil {
			events = sub.ch
		}
		select {
		case <-ctx.Done():
			return
		case e := <-events:
			if de, ok := e.Data.(devicesEvent); ok && e.Type == "devices" {
				devs = de.Devices
				t.observe(devs)
			}
		case <-tick.C:
		case <-kick:
		case <-covered:
		case <-heard:
			if sub != nil {
				devs = withSelfMedia(devs, s.nowPlaying())
				t.observe(devs)
			}
		}
	}
}

// withSelfMedia is devs with this PC's media replaced by m (a copy; devs is not changed).
func withSelfMedia(devs []model.Device, m *model.Media) []model.Device {
	out := slices.Clone(devs)
	for i := range out {
		if out[i].Source == "self" {
			out[i].Media = m
		}
	}
	return out
}

// pressTTLKey carries an inbox lifetime for the media_control a request queues (phoneMedia).
type pressTTLKey struct{}

// mediaIslandControl runs an island button the way the dashboard's media buttons do: this PC's session directly,
// other PCs (relayed), phones (media_control) and phone-link phones through POST /api/devices/{id}/media as this
// PC's own session. Both islands send play or pause (what their ⏯ shows); play_pause is still accepted.
func (s *Server) mediaIslandControl(id, action string) error {
	if !islandTransport(action) {
		return errors.New("unknown media action")
	}
	req := model.MediaRequest{Action: action}
	if dev, ok := s.reg.Device(id); ok && dev.Source == "self" {
		if aerr := s.runMedia(req); aerr != nil {
			return errors.New(aerr.msg)
		}
		return nil
	}
	return s.sendIslandMedia(id, req)
}

func islandTransport(action string) bool {
	return slices.Contains([]string{model.MediaPrevious, model.MediaPlayPause, model.MediaPlay, model.MediaPause, model.MediaNext}, action)
}

// Recheck the selected player on release, including a command that waited
// behind a previous press. Don't seek the next song or another device.
func (s *Server) islandPlayerAction(t *islandTracker, seen platform.MediaIslandItem, action string, ms int64) error {
	cfg := s.cfg.Get()
	if cfg.Privacy.Off {
		return platform.ErrNoMedia
	}
	cur := t.pick(s.reg.Snapshot(false), cfg.Island, s.opt.Now())
	if cur == nil || cur.DeviceID != seen.DeviceID || cur.Local != seen.Local || cur.App != seen.App ||
		cur.Title != seen.Title || cur.Artist != seen.Artist || cur.Album != seen.Album {
		return platform.ErrNoMedia
	}
	req := model.MediaRequest{Action: action}
	switch action {
	case model.MediaSeek:
		if !seen.CanSeek || !cur.CanSeek || seen.Start != cur.Start || ms < 0 || ms > min(seen.DurationMs, cur.DurationMs, maxSeek.Milliseconds()) {
			return errors.New("cannot seek to that position")
		}
		req.PositionMs = &ms
	case platform.IslandShuffle, platform.IslandRepeat:
		if !cur.Local || seen.Start != cur.Start ||
			action == platform.IslandShuffle && (!seen.CanShuffle || !cur.CanShuffle || seen.Shuffle != cur.Shuffle) ||
			action == platform.IslandRepeat && (!seen.CanRepeat || !cur.CanRepeat || seen.RepeatMode != cur.RepeatMode) {
			return platform.ErrUnsupported
		}
	default:
		if !islandTransport(action) {
			return errors.New("unknown media action")
		}
	}
	if !cur.Local {
		return s.sendIslandMedia(cur.DeviceID, req)
	}
	if s.opt.Demo || s.opt.DryRun {
		if aerr := s.runMedia(req); aerr != nil {
			return errors.New(aerr.msg)
		}
		return nil
	}
	s.markOrbitMedia()
	err := islandMediaDo(seen, action, time.Duration(ms)*time.Millisecond)
	s.staleMedia()
	return err
}

func (s *Server) sendIslandMedia(id string, req model.MediaRequest) error {
	body, _ := json.Marshal(req)
	ctx := auth.WithPeer(context.Background(), s.localPeer())
	if goos == "darwin" || goos == "windows" {
		ctx = context.WithValue(ctx, pressTTLKey{}, islandPressTTL)
	}
	ctx, cancel := context.WithTimeout(ctx, mediaControlWait)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/devices/"+url.PathEscape(id)+"/media", bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("id", id)
	w := &bufferWriter{h: http.Header{}}
	s.deviceMedia(w, r)
	if w.code >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(w.body.Bytes(), &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return errors.New(http.StatusText(w.code))
	}
	return nil
}

// bufferWriter is an http.ResponseWriter that keeps the answer (an in-process call of a handler).
type bufferWriter struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (b *bufferWriter) Header() http.Header { return b.h }
func (b *bufferWriter) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}
func (b *bufferWriter) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = http.StatusOK
	}
	return b.body.Write(p)
}

// intentIslandSettings opens the dashboard's settings at the island section (POST /api/app/intent).
const intentIslandSettings = "settings:island"

// showIslandSettings shows the window with the island settings open.
func (s *Server) showIslandSettings() {
	s.showSettingsIntent(intentIslandSettings)
}

func (s *Server) showIslandListenSetup(act string) {
	switch act {
	case platform.ListenDictate:
		s.showSettingsIntent("settings:voice-dictate")
	case platform.ListenRecord:
		if !s.featureOn("meetings") {
			s.showSettingsIntent("settings:feature-meetings")
		} else {
			s.showSettingsIntent("settings:voice")
		}
	}
}

func (s *Server) showSettingsIntent(intent string) {
	s.want(intent)
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
}
