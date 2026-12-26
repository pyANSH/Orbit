// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The idle island: the next event, a phone's battery, devices online, else the date.
func TestIslandIdle(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.Local)
	date := platform.IdleDate(now) // "Wed 18 Nov"
	if date != "Wed 18 Nov" {
		t.Fatalf("date %q", date)
	}
	ev := func(title string, in, long time.Duration) model.CalendarEvent {
		return model.CalendarEvent{ID: title, Title: title, Start: now.Add(in), End: now.Add(in + long)}
	}
	phone := model.Device{ID: "p1", Name: "Pixel 8", Kind: "phone", Source: "report", Online: true, Battery: &model.Battery{Level: 82}}
	pc := model.Device{ID: "pc1", Name: "Desk", Kind: "desktop", Source: "agent", Agent: true, Online: true}
	self := model.Device{ID: "self1", Kind: "laptop", Source: "self", Online: true, Battery: &model.Battery{Level: 5}}
	off := model.Device{ID: "p2", Name: "Old", Kind: "phone", Source: "report", Battery: &model.Battery{Level: 50}}
	cases := []struct {
		name       string
		evs        []model.CalendarEvent
		devs       []model.Device
		title, sub string
	}{
		{"nothing: the date, the island adds Nothing playing", nil, nil, date, ""},
		{"soon", []model.CalendarEvent{ev("Standup", 25*time.Minute, 15*time.Minute)}, []model.Device{self, phone},
			"Standup in 25 min", date + " · Pixel 8 82%"},
		{"later today", []model.CalendarEvent{ev("Review", 3*time.Hour, time.Hour)}, nil, "Review at 13:00", date},
		{"running", []model.CalendarEvent{ev("1:1", -10*time.Minute, time.Hour)}, nil, "1:1 now", date},
		{"over and all-day ones are skipped", []model.CalendarEvent{ev("Done", -2*time.Hour, time.Hour), ev("Holiday", -time.Hour, 24*time.Hour),
			ev("Lunch", 2*time.Hour, time.Hour)}, nil, "Lunch at 12:00", date},
		{"tomorrow is not shown", []model.CalendarEvent{ev("Flight", 20*time.Hour, time.Hour)}, nil, date, ""},
		{"battery and devices online", nil, []model.Device{off, phone, pc, self}, date, "Pixel 8 82% · 2 devices online"},
		{"devices online only", nil, []model.Device{pc, self, off}, date, "1 device online"},
	}
	for _, c := range cases {
		got := islandIdle(now, c.evs, c.devs)
		if got.Title != c.title || got.Sub != c.sub {
			t.Errorf("%s: %q / %q, want %q / %q", c.name, got.Title, got.Sub, c.title, c.sub)
		}
	}
	long := ev(strings.Repeat("Quarterly planning ", 4), 5*time.Minute, time.Hour)
	if got := islandIdle(now, []model.CalendarEvent{long}, nil); len([]rune(got.Title)) > 28+len(" in 5 min") {
		t.Fatalf("long title not cut: %q", got.Title)
	}
	phone.Battery.Charging = true
	if got := idleBattery([]model.Device{phone}); got != "Pixel 8 82%, charging" {
		t.Fatalf("charging %q", got)
	}
}

// Exercise the real per-PC listener with offline PCs. No hardware or network.
func TestShelfDeviceSound(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "darwin"
	useFakeMedia(t, &fakeMedia{})
	useShareHost(t, &fakeShareHost{}, nil)
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, nil)
		s := e.srv
		if _, err := e.cfg.Update(func(c *config.Config) error {
			c.Devices[0].OutToken = "paired"
			c.Devices = append(c.Devices, config.Device{ID: "work", Kind: "laptop", OutToken: "paired"},
				config.Device{ID: "phone", Kind: "phone"})
			c.ShareMouse.Sound = []string{"peer1", "work"}
			c.ShareMouse.SoundVol = map[string]float64{"work": 0.5}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		e.reg.AddReport(model.Report{ID: "phone", Name: "Phone", Kind: "phone"})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.watchPCSound(ctx)
		check := func(want string) {
			t.Helper()
			synctest.Wait()
			states := map[string]string{}
			for _, d := range s.islandDevices(e.cfg.Get()) {
				states[d.ID] = d.Sound
			}
			if len(states) != 3 || states["phone"] != "" || states["peer1"] != soundOffline || states["work"] != want {
				t.Fatalf("expected work route %q, got %v", want, states)
			}
			if (s.pcSoundState("work") == "") != (want == "off") {
				t.Fatal("the listener did not follow the switch")
			}
		}
		check(soundOffline)
		if err := s.setIslandSound("work", false); err != nil {
			t.Fatal(err)
		}
		check("off")
		for _, id := range []string{"phone", "self1", "unpaired"} {
			if err := s.setIslandSound(id, true); err == nil {
				t.Fatalf("accepted %s as a PC sound source", id)
			}
		}
		for range 2 { // A second click on the same frame must not duplicate the route.
			if err := s.setIslandSound("work", true); err != nil {
				t.Fatal(err)
			}
		}
		check(soundOffline)
		if sm := e.cfg.Get().ShareMouse; !slices.Equal(sm.Sound, []string{"peer1", "work"}) || sm.SoundVol["work"] != 0.5 {
			t.Fatalf("unexpected routes or volume: %v %v", sm.Sound, sm.SoundVol)
		}
	})
}

func TestShelfSendAvailability(t *testing.T) {
	f := newFeat(t, nil)
	until := f.now.Add(time.Hour)
	cfg := f.cfg.Get()
	if why := f.srv.shelfSendBlocked(cfg, f.now); why != "" {
		t.Fatalf("sending should be available by default: %s", why)
	}
	cfg.Privacy.PausedUntil = &until
	if f.srv.shelfSendBlocked(cfg, f.now) == "" || f.srv.shelfSendBlocked(cfg, until) != "" {
		t.Fatal("a timed pause should block sending only until it expires")
	}
	cfg.Privacy.PausedUntil = nil
	if f.srv.shelfSendBlocked(cfg, f.now) != "" {
		t.Fatal("manual resume did not restore sending")
	}
	cfg.FeaturesOff = []string{"files"}
	if f.srv.shelfSendBlocked(cfg, f.now) == "" {
		t.Fatal("disabled Files and sending still allows sends")
	}
	cfg.FeaturesOff = nil
	if f.srv.shelfSendBlocked(cfg, f.now) != "" {
		t.Fatal("enabling Files and sending did not restore sending")
	}
}

// The pane was allowed when drawn. The callback runs later, with a new policy or pairing.
func TestShelfSendFilesBlocked(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "darwin"
	stubCards(t)
	path := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(path, []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"timed pause", "off", "files disabled", "privacy", "screen sharing", "unpaired"} {
		t.Run(reason, func(t *testing.T) {
			f := newFeat(t, nil)
			s := f.srv
			defer s.HideCard(dropCardPrefix + "phone1")
			s.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"})
			if _, err := s.sendTarget("phone1"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.cfg.Update(func(c *config.Config) error {
				switch reason {
				case "timed pause":
					until := f.now.Add(time.Hour)
					c.Privacy.PausedUntil = &until
				case "off":
					c.Privacy.Off = true
				case "files disabled":
					c.FeaturesOff = []string{"files"}
				case "privacy":
					c.Privacy.On = true
				case "unpaired":
					c.Devices = nil
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if reason == "screen sharing" {
				s.priv().sharing = "Meeting"
			}
			if reason != "unpaired" && len(s.SendTargets()) != 1 {
				t.Fatal("a send restriction hid the device")
			}
			s.islandDropFiles("phone1", []string{path})
			if staged, err := os.ReadDir(s.filesDir()); err != nil || len(staged) != 0 {
				t.Fatalf("blocked send staged files or a queue entry: %d, %v", len(staged), err)
			}
			if s.inbox.count("phone1", f.now) != 0 {
				t.Fatal("blocked send reached the phone inbox")
			}
			cards := s.Cards()
			if s.paused() {
				if len(cards) != 0 {
					t.Fatal("a card appeared while paused")
				}
			} else if len(cards) != 1 || cards[0].Accent != "bad" || cards[0].Title != "Files not sent" || cards[0].Text == "" {
				t.Fatal("a blocked send needs a failure reason")
			}
		})
	}
}

// Files dropped on a device's circle go there; a card says how it went.
func TestIslandDropFiles(t *testing.T) {
	f := newFeat(t, nil)
	stubDisk(t, 100<<30, new([]string))
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"})
	if got := f.srv.islandDevices(f.cfg.Get()); len(got) != 1 || got[0].ID != "phone1" || got[0].Name != "Pixel" || got[0].Kind != "phone" {
		t.Fatalf("drop targets %+v", got)
	}
	p := filepath.Join(t.TempDir(), "report.pdf")
	os.WriteFile(p, []byte("x"), 0o600)
	f.srv.islandDropFiles("phone1", []string{p})
	cards := f.srv.Cards()
	if len(cards) != 1 || cards[0].ID != "drop:phone1" || cards[0].Title != "Sent to Pixel" || cards[0].Text != "report.pdf" || cards[0].Accent != "" {
		t.Fatalf("cards %+v", cards)
	}
	waitUntil(t, func() bool {
		m, _ := f.srv.inbox.take("phone1", f.now)
		return len(m) == 1 && m[0].Type == model.MsgShare
	})
	f.srv.islandDropFiles("phone1", []string{filepath.Dir(p)}) // a folder goes as its files (PROTOCOL 43.3)
	if c := f.srv.Cards()[0]; c.Title != "Sent to Pixel" || c.Accent != "" {
		t.Fatalf("folder card %+v", c)
	}
	waitUntil(t, func() bool {
		m, _ := f.srv.inbox.take("phone1", f.now)
		var b model.ShareBody
		return len(m) == 1 && json.Unmarshal(m[0].Body, &b) == nil && b.Rel == "report.pdf" && b.Count == 1 && b.Folder != ""
	})
	f.srv.islandDropFiles("phone1", []string{t.TempDir()}) // an empty folder
	if c := f.srv.Cards()[0]; c.Title != "Couldn't send to Pixel" || c.Accent != "bad" || !strings.Contains(c.Text, "no files") {
		t.Fatalf("failed card %+v", c)
	}
	f.srv.islandDropFiles("phone9", []string{p}) // not paired
	if c := f.srv.Cards(); c[len(c)-1].Accent != "bad" {
		t.Fatalf("unpaired %+v", c)
	}
}

func TestDropCards(t *testing.T) {
	if got := dropWhat([]string{"/a/report.pdf", "/a/b.png", "/a/c.txt"}); got != "report.pdf + 2 more" {
		t.Fatalf("what %q", got)
	}
	now := time.Now()
	c := dropResultCard("drop:x", "Pixel", "a + 2 more", 3, 2, errors.New("b.png: larger than 512 MB\nc.txt: can't be read"), now)
	if c.Title != "Sent 2 of 3 to Pixel" || c.Text != "b.png: larger than 512 MB" || c.Accent != "bad" || !c.Until.After(now) {
		t.Fatalf("partial %+v", c)
	}
}

// The battery ring's devices: phones first, then this PC (a laptop), other PCs, accessories; offline, hidden and
// battery-less devices left out (docs/SYNC.md 2e).
func TestIslandBatteries(t *testing.T) {
	bat := func(l int, ch bool) *model.Battery { return &model.Battery{Level: l, Charging: ch} }
	devs := []model.Device{
		{ID: "buds", Name: "Buds Pro", Kind: "headphones", Source: "accessory", ParentID: "p1", Online: true, Battery: bat(40, false)},
		{ID: "self1", Name: "MY-LAPTOP", Kind: "laptop", Source: "self", Battery: bat(130, true)},
		{ID: "pc2", Name: "Studio", Kind: "laptop", Source: "agent", Agent: true, Online: true, Battery: bat(70, false)},
		{ID: "p1", Name: "Pixel 8", Kind: "phone", Source: "report", Online: true, Battery: bat(82, false)},
		{ID: "p2", Name: "Old", Kind: "phone", Source: "report", Battery: bat(50, false)}, // offline
		{ID: "p3", Name: "Hidden", Kind: "phone", Source: "report", Online: true, Hidden: true, Battery: bat(9, false)},
		{ID: "pc3", Name: "Desk", Kind: "desktop", Source: "agent", Agent: true, Online: true}, // no battery
	}
	got := islandBatteries(devs)
	want := []platform.IslandBattery{{ID: "p1", Name: "Pixel 8", Kind: "phone", Level: 82},
		{ID: "self1", Name: "This PC", Kind: "pc", Level: 100, Charging: true},
		{ID: "pc2", Name: "Studio", Kind: "pc", Level: 70},
		{ID: "buds", Name: "Buds Pro", Kind: "accessory", Level: 40}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if len(islandBatteries(nil)) != 0 {
		t.Fatal("no devices, no rings")
	}
}
