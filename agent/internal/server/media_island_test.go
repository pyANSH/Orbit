// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

func islandDev(id, src, state, title string) model.Device {
	d := model.Device{ID: id, Name: "Dev " + id, Source: src}
	if state != "" {
		d.Media = &model.Media{App: "Spotify", Title: title, Artist: "Artist", State: state, DurationMs: 1000}
	}
	return d
}

func TestIslandTrackerSource(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.Local)
	isl := config.Island{Media: true, ThisPC: true}
	tr := &islandTracker{}
	show := func(devs []model.Device, isl config.Island) *platform.MediaIslandItem {
		tr.observe(devs)
		return tr.pick(devs, isl, now)
	}
	id := func(it *platform.MediaIslandItem) string {
		if it == nil {
			return ""
		}
		return it.DeviceID
	}

	// paused media nobody started while we watched: nothing
	if it := show([]model.Device{islandDev("ph1", "report", "paused", "A")}, isl); it != nil {
		t.Fatalf("paused at start: %+v", it)
	}
	// the phone starts → it shows, expanded (a Start)
	devs := []model.Device{islandDev("self1", "self", "paused", "S"), islandDev("ph1", "report", "playing", "A")}
	it := show(devs, isl)
	if id(it) != "ph1" || !it.Playing || it.Start == 0 || it.Device != "Dev ph1" || it.Title != "A" || it.Local {
		t.Fatalf("phone playing: %+v", it)
	}
	start := it.Start
	// same track playing on: no new Start
	if it := show(devs, isl); it.Start != start {
		t.Fatalf("no change, new start: %d → %d", start, it.Start)
	}
	// this PC starts later → it wins, named "this PC"
	devs = []model.Device{islandDev("self1", "self", "playing", "S"), islandDev("ph1", "report", "playing", "A")}
	if it := show(devs, isl); id(it) != "self1" || it.Device != "this PC" || it.Start <= start || !it.Local {
		t.Fatalf("newest play-start: %+v", it)
	}
	// thisPc off → back to the phone (still playing)
	if it := tr.pick(devs, config.Island{Media: true}, now); id(it) != "ph1" {
		t.Fatalf("thisPc off: %+v", it)
	}
	// a new track on the phone makes it the newest
	devs[1] = islandDev("ph1", "report", "playing", "B")
	if it := show(devs, isl); id(it) != "ph1" || it.Title != "B" {
		t.Fatalf("new track: %+v", it)
	}
	// "Don't show for" the phone → this PC, which still plays
	if it := tr.pick(devs, config.Island{Media: true, ThisPC: true, SnoozedDevices: []string{"ph1"}}, now); id(it) != "self1" {
		t.Fatalf("snoozed device: %+v", it)
	}
	// everything paused: the last one started stays (paused) …
	devs = []model.Device{islandDev("self1", "self", "paused", "S"), islandDev("ph1", "report", "paused", "B")}
	if it := show(devs, isl); id(it) != "ph1" || it.Playing {
		t.Fatalf("paused last source: %+v", it)
	}
	// … unless it may not show
	if it := tr.pick(devs, config.Island{Media: true, ThisPC: true, SnoozedDevices: []string{"ph1"}}, now); it != nil {
		t.Fatalf("paused, hidden source: %+v", it)
	}
	// island off / snoozed
	if it := tr.pick(devs, config.Island{}, now); it != nil {
		t.Fatalf("island off: %+v", it)
	}
	later := now.Add(time.Hour)
	snoozed := config.Island{Media: true, ThisPC: true, SnoozeUntil: &later}
	if it := tr.pick(devs, snoozed, now); it != nil {
		t.Fatalf("snoozed: %+v", it)
	}
	if it := tr.pick(devs, snoozed, later); it == nil {
		t.Fatal("snooze over: nothing")
	}
	// Hide: nothing until the next play-start
	tr.hide()
	devs = []model.Device{islandDev("self1", "self", "paused", "S"), islandDev("ph1", "report", "playing", "B")}
	if it := show(devs, isl); id(it) != "ph1" {
		t.Fatalf("play after hide: %+v", it)
	}
	tr.hide()
	if it := show(devs, isl); it != nil {
		t.Fatalf("hidden: %+v", it)
	}
	devs[0] = islandDev("self1", "self", "playing", "S")
	if it := show(devs, isl); id(it) != "self1" {
		t.Fatalf("next play-start after hide: %+v", it)
	}
	// a device that left the list is forgotten
	devs = devs[:1]
	tr.observe(devs)
	if _, ok := tr.starts["ph1"]; ok {
		t.Fatal("gone device kept")
	}
	// accessories never show
	acc := islandDev("acc:bt:1", "accessory", "playing", "X")
	if it := show([]model.Device{acc}, config.Island{Media: true}); it != nil {
		t.Fatalf("accessory: %+v", it)
	}
}

func TestMediaIslandControl(t *testing.T) {
	f := &fakeMedia{}
	useFakeMedia(t, f)
	e := newEnv(t, nil)
	if err := e.srv.mediaIslandControl("self1", model.MediaNext); err != nil || len(f.actions) != 1 || f.actions[0] != "next@0s" {
		t.Fatalf("this PC: %v %q", err, f.actions)
	}
	if err := e.srv.mediaIslandControl("self1", model.MediaSeek); err == nil {
		t.Fatal("the transport callback accepted a seek without a position")
	}
	phoneMedia(t, e, "ph1", &model.Media{App: "Spotify", Title: "Song", State: "playing"})
	if err := e.srv.mediaIslandControl("ph1", model.MediaPlayPause); err != nil {
		t.Fatalf("phone: %v", err)
	}
	if msgs := e.inbox(t, "ph1"); len(msgs) != 1 || msgs[0].Type != model.MsgMediaControl || !strings.Contains(string(msgs[0].Body), "play_pause") {
		t.Fatalf("phone inbox: %+v", msgs)
	}
	e.phone(t, "ph2") // nothing playing: the dashboard's answer comes back as the error
	if err := e.srv.mediaIslandControl("ph2", model.MediaNext); err == nil || !strings.Contains(err.Error(), "Nothing is playing") {
		t.Fatalf("phone without media: %v", err)
	}
	if err := e.srv.mediaIslandControl("nope", model.MediaNext); err == nil {
		t.Fatal("unknown device")
	}
	// the Mac island sends what its ⏯ shows: play or pause
	for _, act := range []string{model.MediaPlay, model.MediaPause} {
		if err := e.srv.mediaIslandControl("self1", act); err != nil || f.actions[len(f.actions)-1] != act+"@0s" {
			t.Fatalf("%s on this PC: %v %q", act, err, f.actions)
		}
	}
}

func TestShelfPlayerActions(t *testing.T) {
	f := &fakeMedia{info: &platform.MediaInfo{App: "Music", Title: "Song", Artist: "Artist", Album: "Album",
		State: model.MediaPlaying, Duration: 3 * time.Minute, CanSeek: true}}
	useFakeMedia(t, f)
	old := islandMediaDo
	t.Cleanup(func() { islandMediaDo = old })
	var sent []string
	islandMediaDo = func(item platform.MediaIslandItem, act string, pos time.Duration) error {
		sent = append(sent, item.DeviceID+" "+item.Album+" "+act+" "+pos.String())
		return nil
	}
	e := newEnv(t, nil)
	var tr islandTracker
	pick := func() platform.MediaIslandItem {
		t.Helper()
		devs := e.reg.Snapshot(false)
		tr.observe(devs)
		it := tr.pick(devs, e.cfg.Get().Island, e.srv.now())
		if it == nil {
			t.Fatal("no player")
		}
		return *it
	}
	do := func(it platform.MediaIslandItem, action string, ms int64, ok bool) {
		t.Helper()
		if err := e.srv.islandPlayerAction(&tr, it, action, ms); (err == nil) != ok {
			t.Fatalf("%s %d on %s: %v, want success %v", action, ms, it.DeviceID, err, ok)
		}
	}
	local := pick()
	if !local.Local || !local.CanSeek || local.Album != "Album" || local.CanRepeat || local.CanShuffle {
		t.Fatalf("local track: %+v", local)
	}
	do(local, model.MediaSeek, 90_500, true)
	do(local, model.MediaPause, 0, true)
	do(local, model.MediaSeek, -1, false)
	do(local, model.MediaSeek, local.DurationMs+1, false)
	do(local, platform.IslandRepeat, 0, false)
	do(local, platform.IslandShuffle, 0, false)
	other := local
	other.Start++
	do(other, model.MediaSeek, 0, false)
	other = local
	other.Album = "Other album"
	do(other, model.MediaNext, 0, false)
	do(other, model.MediaSeek, 500, false)
	f.info.CanSeek = false
	e.srv.staleMedia()
	do(local, model.MediaSeek, 500, false)
	phoneMedia(t, e, "ph1", &model.Media{App: "Cider", Title: "Song", State: model.MediaPlaying, DurationMs: 20_000, CanSeek: true})
	remote := pick()
	if remote.Local || remote.DeviceID != "ph1" || !remote.CanSeek || remote.CanRepeat || remote.CanShuffle {
		t.Fatalf("remote track: %+v", remote)
	}
	do(local, model.MediaPlay, 0, false)
	do(remote, platform.IslandRepeat, 0, false)
	do(remote, model.MediaSeek, 10_500, true)
	if msgs := e.inbox(t, "ph1"); len(msgs) != 1 || msgs[0].Type != model.MsgMediaControl || !strings.Contains(string(msgs[0].Body), `"positionMs":10500`) {
		t.Fatalf("remote seek: %+v", msgs)
	}
	if got := strings.Join(sent, "|"); got != "self1 Album seek 1m30.5s|self1 Album pause 0s" {
		t.Fatalf("local commands: %q", got)
	}
}

// A press from the Mac or Windows island sits in a phone's inbox for 10 s, so one that snapped back can't fire later;
// the dashboard's keep 2 minutes (SPEC 3.3, PROTOCOL 22.2).
func TestMediaIslandPhoneExpiry(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	e := newEnv(t, nil)
	phoneMedia(t, e, "ph1", &model.Media{App: "Spotify", Title: "Song", State: "playing"})
	queued := func(after time.Duration) int {
		msgs, _ := e.srv.inbox.take("ph1", e.srv.now().Add(after))
		return len(msgs)
	}
	press := func(os, act string) {
		t.Helper()
		goos = os
		if err := e.srv.mediaIslandControl("ph1", act); err != nil {
			t.Fatalf("%s island %s: %v", os, act, err)
		}
	}
	press("darwin", model.MediaPause)
	if n := queued(9 * time.Second); n != 1 {
		t.Fatalf("a Mac press 9 s on: %d queued, want 1", n)
	}
	press("darwin", model.MediaPause)
	if n := queued(11 * time.Second); n != 0 {
		t.Fatalf("a Mac press 11 s on: %d queued, want 0", n)
	}
	press("windows", model.MediaPlay)
	if n := queued(11 * time.Second); n != 0 {
		t.Fatalf("a Windows press 11 s on: %d queued, want 0", n)
	}
	goos = "darwin" // the dashboard on a Mac
	if w := e.req("POST", "/api/devices/ph1/media", local, "session", `{"action":"next"}`); w.Code != 200 {
		t.Fatalf("dashboard: %d %s", w.Code, w.Body)
	}
	if n := queued(time.Minute); n != 1 {
		t.Fatalf("a dashboard press a minute on: %d queued, want 1", n)
	}
}

// fakeIsland records what the media island was told.
type fakeIsland struct {
	mu    sync.Mutex
	host  *platform.MediaIslandHost
	items []*platform.MediaIslandItem
	pos   *platform.IslandPos
}

func (f *fakeIsland) last() (*platform.MediaIslandItem, *platform.IslandPos, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) == 0 {
		return nil, f.pos, 0
	}
	return f.items[len(f.items)-1], f.pos, len(f.items)
}

func (f *fakeIsland) wait(t *testing.T, what string, ok func(*platform.MediaIslandItem, *platform.IslandPos) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if it, pos, n := f.last(); n > 0 && ok(it, pos) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	it, pos, _ := f.last()
	t.Fatalf("%s: last %+v at %+v", what, it, pos)
}

func TestMediaIslandFeed(t *testing.T) {
	useFakeMedia(t, &fakeMedia{})
	f := &fakeIsland{}
	oldShow, oldHost, oldStop, oldPrefs := mediaIslandShow, mediaIslandHost, mediaIslandStop, islandPrefsSet
	var prefs struct {
		sync.Mutex
		p platform.IslandPrefs
	}
	islandPrefsSet = func(p platform.IslandPrefs) {
		prefs.Lock()
		prefs.p = p
		prefs.Unlock()
	}
	prefsNow := func(ok func(platform.IslandPrefs) bool) bool {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			prefs.Lock()
			p := prefs.p
			prefs.Unlock()
			if ok(p) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	mediaIslandShow = func(it *platform.MediaIslandItem, pos *platform.IslandPos) {
		f.mu.Lock()
		f.items, f.pos = append(f.items, it), pos
		f.mu.Unlock()
	}
	mediaIslandHost = func(h *platform.MediaIslandHost) { f.host = h }
	stopped := false
	mediaIslandStop = func() { stopped = true }
	t.Cleanup(func() {
		mediaIslandShow, mediaIslandHost, mediaIslandStop, islandPrefsSet = oldShow, oldHost, oldStop, oldPrefs
	})

	e := newEnv(t, nil)
	stop := e.srv.StartMediaIsland()
	defer stop()
	f.wait(t, "nothing yet", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })
	if n := e.srv.events.Subscribers(); n != 1 { // the island keeps the devices feed running
		t.Fatalf("subscribers: %d", n)
	}

	phoneMedia(t, e, "ph1", &model.Media{App: "Spotify", Title: "Song", State: "playing"})
	f.wait(t, "phone plays", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool {
		return it != nil && it.DeviceID == "ph1"
	})

	def := platform.DefaultIslandPrefs
	def.Batteries = false                                                                    // the ring is in the taskbar by default (4.9)
	def.Look, def.Opening = platform.DefaultLookOn(runtime.GOOS), e.cfg.Get().Island.Opening // one look per system (5.2)
	if !prefsNow(func(p platform.IslandPrefs) bool { return p == def }) {
		t.Fatalf("default prefs: %+v", prefs.p)
	}

	// the menu: snooze → nothing; position → saved and passed on
	f.host.Snooze(time.Now().Add(time.Hour))
	f.wait(t, "snoozed", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })
	if !prefsNow(func(p platform.IslandPrefs) bool { return !p.On && p.Bar }) {
		t.Fatal("snoozed: the island is still on")
	}
	f.host.Snooze(time.Time{})
	f.wait(t, "unsnoozed", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it != nil })
	f.host.SavePos(platform.IslandPos{Monitor: `\\.\DISPLAY2`, X: 0.25, Y: 0.9})
	if p := e.cfg.Get().Island.Pos; p == nil || p.Monitor != `\\.\DISPLAY2` || p.X != 0.25 || p.Y != 0.9 {
		t.Fatalf("pos saved: %+v", p)
	}
	f.wait(t, "pos", func(_ *platform.MediaIslandItem, p *platform.IslandPos) bool { return p != nil && p.X == 0.25 })
	f.host.HideFor("ph1")
	f.wait(t, "hidden for ph1", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })
	if !e.cfg.Get().Island.HiddenFor("ph1") {
		t.Fatal("hide for not saved")
	}
	e.cfg.HideIslandFor("ph1", false)
	f.wait(t, "shown again", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it != nil })
	f.host.Hide()
	f.wait(t, "hidden until next play", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })
	phoneMedia(t, e, "ph1", &model.Media{App: "Spotify", Title: "Next song", State: "playing"})
	f.wait(t, "next play-start", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool {
		return it != nil && it.Title == "Next song"
	})

	f.host.Settings()
	e.srv.intent.mu.Lock()
	open := e.srv.intent.open
	e.srv.intent.mu.Unlock()
	if open != intentIslandSettings {
		t.Fatalf("settings intent: %q", open)
	}

	// the island's own settings
	f.host.Prefs(platform.IslandPrefs{On: false, CallHideAfter: 10 * time.Second, Reveal: true})
	if c := e.cfg.Get().Island; !c.Media || c.HideAfter != 0 || c.CallHideAfter != 10 || c.Bar || !c.Reveal || c.PopUp {
		t.Fatalf("prefs saved: %+v", c)
	}
	if !prefsNow(func(p platform.IslandPrefs) bool { return p.On && p.CallHideAfter == 10*time.Second && !p.Bar }) {
		t.Fatalf("prefs passed on: %+v", prefs.p)
	}
	f.host.Prefs(platform.IslandPrefs{Opening: "snappy", Reveal: true})
	if o := e.cfg.Get().Island.Opening; o != "snappy" {
		t.Fatalf("opening saved: %q", o)
	}
	if !prefsNow(func(p platform.IslandPrefs) bool { return p.Opening == "snappy" }) {
		t.Fatalf("opening passed on: %+v", prefs.p)
	}
	f.host.Prefs(platform.IslandPrefs{Opening: "glow", Reveal: true}) // not a style (any more): kept as it was
	if o := e.cfg.Get().Island.Opening; o != "snappy" {
		t.Fatalf("an unknown opening was saved: %q", o)
	}
	f.host.Prefs(platform.IslandPrefs{Opening: "snappy", Side: "left", Reveal: true})
	if s := e.cfg.Get().Island.Side; s != "left" {
		t.Fatalf("side saved: %q", s)
	}
	if !prefsNow(func(p platform.IslandPrefs) bool { return p.Side == "left" }) {
		t.Fatalf("side passed on: %+v", prefs.p)
	}
	f.host.Prefs(platform.IslandPrefs{Opening: "snappy", Side: "top", Reveal: true}) // not a side: kept as it was
	if s := e.cfg.Get().Island.Side; s != "left" {
		t.Fatalf("an unknown side was saved: %q", s)
	}

	// Turn off (island.media off): unsubscribed, hidden
	f.host.Off()
	f.wait(t, "off", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })
	deadline := time.Now().Add(2 * time.Second)
	for e.srv.events.Subscribers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.srv.events.Subscribers(); n != 0 {
		t.Fatalf("still subscribed: %d", n)
	}
	stop()
	if !stopped {
		t.Fatal("island not closed")
	}
}

// A change this PC's player reports (platform.SetMediaChanged: Music's or Spotify's notification) reaches the
// island directly, not through the device feed's coalescing window.
func TestMediaIslandHearsThisPC(t *testing.T) {
	fm := &fakeMedia{}
	useFakeMedia(t, fm)
	f := &fakeIsland{}
	oldShow, oldHost, oldStop, oldChanged, oldEvery := mediaIslandShow, mediaIslandHost, mediaIslandStop, mediaChangedSet, devicesEvery
	var hook struct {
		sync.Mutex
		f func()
	}
	mediaChangedSet = func(h func()) {
		hook.Lock()
		hook.f = h
		hook.Unlock()
	}
	changed := func() {
		t.Helper()
		hook.Lock()
		h := hook.f
		hook.Unlock()
		if h == nil {
			t.Fatal("the island doesn't listen for this PC's media changes")
		}
		h()
	}
	mediaIslandShow = func(it *platform.MediaIslandItem, pos *platform.IslandPos) {
		f.mu.Lock()
		f.items, f.pos = append(f.items, it), pos
		f.mu.Unlock()
	}
	mediaIslandHost = func(h *platform.MediaIslandHost) { f.host = h }
	mediaIslandStop = func() {}
	devicesEvery = time.Hour // the device feed can't bring the change in time
	t.Cleanup(func() {
		mediaIslandShow, mediaIslandHost, mediaIslandStop, mediaChangedSet, devicesEvery = oldShow, oldHost, oldStop, oldChanged, oldEvery
	})

	e := newEnv(t, nil)
	stop := e.srv.StartMediaIsland()
	f.wait(t, "nothing yet", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool { return it == nil })

	fm.info = &platform.MediaInfo{AUMID: "com.apple.Music", App: "Music", Title: "Song", Artist: "Band",
		State: model.MediaPlaying, Duration: 3 * time.Minute, At: time.Now()}
	changed()
	f.wait(t, "this PC plays", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool {
		return it != nil && it.Title == "Song" && it.Playing && it.Device == "this PC"
	})

	paused := *fm.info
	paused.State = model.MediaPaused
	fm.info = &paused
	changed() // within the server's 2 s cache: the change drops it
	f.wait(t, "this PC paused", func(it *platform.MediaIslandItem, _ *platform.IslandPos) bool {
		return it != nil && it.Title == "Song" && !it.Playing
	})

	stop()
	hook.Lock()
	defer hook.Unlock()
	if hook.f != nil {
		t.Fatal("still listening after the island stopped")
	}
}
