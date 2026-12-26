// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

type siteFixture struct {
	*env
	now                               time.Time
	opens, hides, removes             int
	locked, busy, sharing, failRemove bool
	idle                              time.Duration
}

func newSiteFixture(t *testing.T) *siteFixture {
	t.Helper()
	os, lock, detect, busy, focus := goos, screenLocked, shareDetect, siteBusy, dndRead
	open, hide, remove, cards := siteOpen, siteHide, siteRemove, islandCardsSet
	f := &siteFixture{env: newEnv(t, nil), now: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	t.Cleanup(func() {
		f.srv.stopIslandSites()
		goos, screenLocked, shareDetect, siteBusy, dndRead = os, lock, detect, busy, focus
		siteOpen, siteHide, siteRemove, islandCardsSet = open, hide, remove, cards
	})
	goos = "darwin"
	f.srv.opt.Now = func() time.Time { return f.now }
	f.srv.opt.UserIdle = func() time.Duration { return f.idle }
	screenLocked = func() bool { return f.locked }
	shareDetect = func() string {
		if f.sharing {
			return "Meeting"
		}
		return ""
	}
	siteBusy = func() bool { return f.busy }
	dndRead = func() (bool, bool) { return false, true }
	islandCardsSet = func([]platform.IslandCard) {}
	siteOpen = func(instance string, spec platform.IslandSiteSpec) error {
		if instance == "" || instance != f.cfg.Get().IslandSites[spec.ID].Instance {
			t.Fatal("opened an unexpected profile")
		}
		if !reflect.DeepEqual(spec, boardSpec()) {
			t.Fatalf("unexpected site %+v", spec)
		}
		f.opens++
		return nil
	}
	siteHide = func(id string) { f.hides++ }
	siteRemove = func(id string) error {
		f.removes++
		if f.failRemove {
			return errors.New("private platform detail")
		}
		return nil
	}
	f.update(t, func(c *config.Config) { c.Island.Media = true })
	return f
}

func (f *siteFixture) update(t *testing.T, change func(*config.Config)) {
	t.Helper()
	if _, err := f.cfg.Update(func(c *config.Config) error { change(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

func boardSpec() platform.IslandSiteSpec {
	return platform.IslandSiteSpec{Version: 1, ID: "board", Name: "Board", Title: "Open board", URL: "https://board.example.org",
		LoginHosts: []string{"login.example.org"}, Window: &platform.IslandSiteWindow{Width: 480, Height: 600}}
}

const siteManifest = `{"version":1,"id":"board","name":"Board","title":"Open board","url":"https://board.example.org","loginHosts":["login.example.org"],"window":{"width":480,"height":600}}`

func (f *siteFixture) path() string {
	return islandSitesPath + "/" + f.cfg.Get().IslandSites["board"].Instance
}

const sitePut = `{"enabled":true,"schedule":{"enabled":false,"start":"09:00","end":"18:00","gapMinutes":90,"limit":3}}`

func (f *siteFixture) request(t *testing.T, method, path, body string, code int) string {
	t.Helper()
	w := f.req(method, path, local, testKey, body)
	if w.Code != code || strings.Contains(w.Body.String(), "private platform detail") {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestIslandSiteAPI(t *testing.T) {
	sitePath := islandSitesPath + "/board"
	f := newSiteFixture(t)
	for _, req := range [][2]string{{"GET", islandSitesPath}, {"POST", islandSitesPath}, {"PUT", sitePath}, {"DELETE", sitePath}, {"POST", sitePath + "/open"}} {
		if w := f.req(req[0], req[1], tsPeer, testKey, siteManifest); w.Code != 403 || strings.Contains(w.Body.String(), "board.example.org") {
			t.Fatalf("remote %s: %d %s", req[0], w.Code, w.Body)
		}
	}
	goos = "windows"
	f.request(t, "GET", islandSitesPath, "", 404)
	f.request(t, "POST", islandSitesPath, siteManifest, 404)
	goos = "darwin"
	check := func(body string, installed bool) {
		t.Helper()
		var got struct{ Extensions []islandSiteView }
		want := []islandSiteView{}
		if installed {
			want = append(want, islandSiteView{boardSpec(), f.cfg.Get().IslandSites["board"].Instance, true, true, config.DefaultSiteSchedule()})
		}
		if json.Unmarshal([]byte(body), &got) != nil || !reflect.DeepEqual(got.Extensions, want) {
			t.Fatalf("unexpected registry %s", body)
		}
	}
	check(f.request(t, "GET", islandSitesPath, "", 200), false)
	f.request(t, "POST", sitePath+"/open", "{}", 404)
	f.request(t, "PUT", sitePath, sitePut, 404)
	check(f.request(t, "POST", islandSitesPath, siteManifest, 200), true)
	f.request(t, "POST", sitePath+"/open", "{}", 404) // the reusable manifest ID cannot launch the site
	sitePath = f.path()
	f.request(t, "POST", islandSitesPath, strings.Replace(siteManifest, "board.example.org", "other.example.org", 1), 409)
	check(f.request(t, "GET", islandSitesPath, "", 200), true)
	f.request(t, "PUT", islandSitesPath+"/other", sitePut, 404)
	for _, body := range []string{sitePut + "{}", strings.Replace(sitePut, "90", "14", 1), strings.Replace(sitePut, "{", `{"url":"https://example.org/",`, 1)} {
		f.request(t, "PUT", sitePath, body, 400)
	}
	check(f.request(t, "PUT", sitePath, sitePut, 200), true)
	home := platform.IslandShortcut{ID: "find", Label: "Find phone"}
	got := f.srv.islandSiteStep([]platform.IslandShortcut{home})
	if len(got) != 2 || got[0] != home || got[1].Label != "Open board" || f.opens != 0 || len(f.srv.Cards()) != 0 {
		t.Fatalf("manual shortcuts: %+v", got)
	}
	f.request(t, "POST", sitePath+"/open", `{"url":"https://example.org/"}`, 400)
	f.request(t, "POST", sitePath+"/open", "{}", 200)
	if err := f.srv.runIslandShortcut(got[1].ID); err != nil || f.opens != 2 {
		t.Fatalf("shortcut: %v, %d starts", err, f.opens)
	}
	for _, v := range []any{publicConfig(f.cfg.Get()), f.srv.configEvent(f.cfg.Get()), f.srv.settingsNow(f.cfg.Get())} {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), "board.example.org") || strings.Contains(string(b), `"board"`) || strings.Contains(string(b), "islandSites") {
			t.Fatal("site exposed through general settings")
		}
	}
	f.request(t, "PUT", sitePath, strings.Replace(sitePut, "true", "false", 1), 200)
	if f.hides != 1 || f.srv.runIslandShortcut(got[1].ID) == nil || len(f.srv.islandSiteStep(nil)) != 0 {
		t.Fatal("disabled shortcut still available")
	}
	f.failRemove = true
	f.request(t, "DELETE", sitePath, "", 500)
	if site, ok := f.cfg.Get().IslandSites["board"]; !ok || site.Enabled {
		t.Fatal("failed deletion must remain disabled and retryable")
	}
	f.failRemove = false
	check(f.request(t, "DELETE", sitePath, "", 200), false)
	check(f.request(t, "DELETE", sitePath, "", 200), false)
	if f.removes != 2 || len(f.cfg.Get().IslandSites) != 0 {
		t.Fatal("unexpected profile cleanup")
	}
	check(f.request(t, "POST", islandSitesPath, siteManifest, 200), true)
	if f.path() == sitePath {
		t.Fatal("reused the previous installation profile")
	}
	f.request(t, "PUT", sitePath, sitePut, 404)
	f.request(t, "POST", sitePath+"/open", "{}", 404)
	check(f.request(t, "DELETE", sitePath, "", 200), true)
	if f.removes != 2 {
		t.Fatal("a stale tab removed the new profile")
	}
	reinstalled := f.srv.islandSiteStep(nil)
	if len(reinstalled) != 1 || reinstalled[0].ID == got[1].ID || f.srv.runIslandShortcut(got[1].ID) == nil || f.opens != 2 {
		t.Fatal("reinstalled extension accepted the old shortcut")
	}
	f.update(t, func(c *config.Config) { c.Lock.Mode, c.Lock.PinHash = config.LockPIN, "test" })
	f.srv.LockSessions()
	f.request(t, "GET", islandSitesPath, "", 423)
	f.request(t, "POST", islandSitesPath, siteManifest, 423)
}

func TestIslandSiteRemoval(t *testing.T) {
	f := newSiteFixture(t)
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	s := f.srv
	path := f.path()
	s.opt.Demo = true
	f.request(t, "DELETE", path, "", 409)
	s.opt.Demo, s.opt.DryRun = false, true
	f.request(t, "DELETE", path, "", 409)
	s.opt.DryRun = false
	if f.removes != 0 || !f.cfg.Get().IslandSites["board"].Enabled {
		t.Fatal("demo or dry run modified a real installation")
	}
	f.request(t, "POST", path+"/open", "{}", 200)
	second := strings.Replace(siteManifest, `"id":"board"`, `"id":"other"`, 1)
	f.request(t, "POST", islandSitesPath, second, 200)
	other := f.cfg.Get().IslandSites["other"].Instance
	if other == "" || other == f.cfg.Get().IslandSites["board"].Instance {
		t.Fatal("two installations of one domain must have different profiles")
	}
	siteRemove = func(instance string) error {
		if instance != other {
			t.Fatal("wrong profile")
		}
		// Simulate a privacy change during WebKit cleanup. The unrelated
		// site must disappear immediately, with no opportunity to reopen
		// or repeat the removal of the revoked site.
		if !s.sites.mu.TryLock() {
			t.Fatal("cleanup blocks privacy withdrawal")
		}
		s.sites.mu.Unlock()
		s.stopIslandSites()
		if f.hides != 1 {
			t.Fatal("active page was not withdrawn")
		}
		f.request(t, "PUT", islandSitesPath+"/"+other, sitePut, 409)
		f.request(t, "DELETE", islandSitesPath+"/"+other, "", 409)
		return nil
	}
	f.request(t, "DELETE", islandSitesPath+"/"+other, "", 200)
	if sites := f.cfg.Get().IslandSites; len(sites) != 1 || !sites["board"].Enabled {
		t.Fatal("wrong installation removed")
	}
}

func TestIslandSiteSchedule(t *testing.T) {
	site := config.IslandSite{Enabled: true, Schedule: config.DefaultSiteSchedule()}
	site.Schedule.Enabled = true
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 12, day, hour, minute, 0, 0, time.FixedZone("Local", 19800))
	}
	check := func(when time.Time, want bool) {
		t.Helper()
		next, _, due := siteDue(site, when)
		if due != want {
			t.Fatalf("%s due=%v, site=%+v", when, due, site)
		}
		if due {
			site = next
		}
	}
	check(at(26, 8, 59), false)
	check(at(26, 9, 0), true)
	check(at(26, 11, 59), false)
	check(at(26, 12, 0), true)
	check(at(26, 15, 0), true)
	site.Schedule.Limit = 6
	check(at(26, 16, 30), true)
	site.Schedule.Limit = 3
	check(at(26, 17, 59), false)
	check(at(26, 18, 0), false)
	check(at(27, 14, 55), true) // wake with only the current slot eligible
	check(at(27, 15, 0), false)
	check(at(27, 16, 25), true)
	check(at(27, 10, 0), false)
	check(at(26, 17, 59), false)
	site.Schedule.Start, site.Schedule.End = "22:00", "04:00"
	check(at(28, 22, 0), true)
	check(at(29, 0, 0), true)
	if site.Day != "2026-12-28" || site.Count != 2 {
		t.Fatalf("overnight history %+v", site)
	}
	site.Skip = true
	site.Schedule.End = "05:00"
	check(at(29, 3, 0), false)
	check(at(29, 5, 0), false)
	check(at(29, 22, 0), true)

	// The two 01:30s are an hour apart but belong to one wall-clock slot.
	site = config.IslandSite{Enabled: true, Schedule: config.SiteSchedule{Enabled: true, Start: "00:00", End: "03:00", Limit: 3, GapMinutes: 15}}
	check(time.Date(2026, 11, 1, 1, 30, 0, 0, time.FixedZone("EDT", -4*3600)), true)
	check(time.Date(2026, 11, 1, 1, 30, 0, 0, time.FixedZone("EST", -5*3600)), false)
}

func TestIslandSiteInvitation(t *testing.T) {
	f := newSiteFixture(t)
	s := f.srv
	body := strings.Replace(sitePut, "false", "true", 1)
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	sitePath := f.path()
	f.request(t, "PUT", sitePath, body, 200)
	step := func(want int) []platform.IslandCard {
		t.Helper()
		s.islandSiteStep(nil)
		got := s.Cards()
		if len(got) != want {
			t.Fatalf("%s: got %d cards, want %d", f.now, len(got), want)
		}
		return got
	}
	f.idle = 5 * time.Minute
	step(0)
	f.idle = 0
	f.busy = true
	step(0)
	f.busy = false
	s.game().inCall.Store(true)
	step(0)
	s.game().inCall.Store(false)
	later := f.now.Add(time.Hour)
	f.update(t, func(c *config.Config) { c.Agents.Gaming.Until = &later })
	step(0)
	f.update(t, func(c *config.Config) { c.Agents.Gaming.Until = nil; c.Popups.Quiet.Until = &later })
	step(0)
	f.update(t, func(c *config.Config) { c.Popups.Quiet.Until = nil })
	s.ShowCard(platform.IslandCard{ID: "other", Kind: "meeting"}, nil)
	step(1)
	if f.cfg.Get().IslandSites["board"].Count != 0 {
		t.Fatal("occupied card queue consumed an invitation")
	}
	s.HideCard("other")
	first := step(1)[0]
	if f.opens != 0 || first.Kind != "info" || first.Sticky || len(first.Buttons) != 3 || first.Buttons[0].Label != "Open board" || first.Buttons[1].Label != "In 20 min" || first.Buttons[2].Label != "Skip today" {
		t.Fatalf("unexpected scheduled action %+v", first)
	}
	s.cardClicked(first.ID, "later")
	f.now = f.now.Add(19 * time.Minute)
	step(0)
	f.now = f.now.Add(time.Minute)
	follow := step(1)[0]
	if len(follow.Buttons) != 2 || f.cfg.Get().IslandSites["board"].Count != 1 {
		t.Fatal("follow-up repeated snooze or counted twice")
	}
	s.cardClicked(follow.ID, "skip")
	f.now = f.now.Add(3 * time.Hour)
	step(0)
	f.now = f.now.AddDate(0, 0, 1)
	f.cookie = "" // yesterday's dashboard session has expired
	step(1)
	s.cardClicked(s.Cards()[0].ID, "later")
	f.request(t, "POST", sitePath+"/open", "{}", 200)
	f.now = f.now.Add(20 * time.Minute)
	step(0)
	if site := f.cfg.Get().IslandSites["board"]; !site.Later.IsZero() || site.Count != 1 || f.opens != 1 {
		t.Fatalf("manual start %+v, opened %d", site, f.opens)
	}
	f.now = f.now.Add(3 * time.Hour)
	card := step(1)[0]
	s.cardClicked(card.ID, "open")
	if f.opens != 2 {
		t.Fatal("explicit start did not open")
	}
	f.now = f.now.AddDate(0, 0, 1)
	f.cookie = "" // yesterday's dashboard session has expired
	step(1)
	stale := s.sites.invite
	f.request(t, "DELETE", sitePath, "", 200)
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	f.request(t, "PUT", f.path(), body, 200)
	s.answerIslandSite(stale, "open")
	if f.opens != 2 {
		t.Fatal("stale action ran after reinstall")
	}
}

func TestIslandSitePrivacy(t *testing.T) {
	f := newSiteFixture(t)
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	sitePath := f.path()
	f.request(t, "PUT", sitePath, strings.Replace(sitePut, "false", "true", 1), 200)
	s := f.srv
	s.islandSiteStep(nil)
	cards := s.Cards()
	if len(cards) != 1 {
		t.Fatal("missing invitation")
	}
	f.locked = true
	s.cardClicked(cards[0].ID, "open")
	if f.opens != 0 {
		t.Fatal("stale click opened a locked site")
	}
	f.request(t, "POST", sitePath+"/open", "{}", 409)
	f.locked = false
	f.sharing = true
	f.request(t, "POST", sitePath+"/open", "{}", 409)
	f.sharing = false
	until := f.now.Add(time.Hour)
	for _, apply := range []func(*config.Config){
		func(c *config.Config) { c.Privacy.Off = true },
		func(c *config.Config) { c.Privacy.PausedUntil = &until },
		func(c *config.Config) { c.Privacy.On = true },
		func(c *config.Config) { c.Island.Media = false },
		func(c *config.Config) { c.Island.SnoozeUntil = &until },
	} {
		f.update(t, func(c *config.Config) {
			c.Privacy = config.Privacy{}
			c.Island.Media = true
			c.Island.SnoozeUntil = nil
			apply(c)
		})
		f.request(t, "POST", sitePath+"/open", "{}", 409)
		if len(s.islandSiteStep(nil)) != 0 {
			t.Fatal("private shortcut remained visible")
		}
	}
	f.update(t, func(c *config.Config) { c.Island.SnoozeUntil = nil; c.Popups.Quiet.Until = &until })
	f.idle = time.Hour
	f.request(t, "POST", sitePath+"/open", "{}", 200)
	f.update(t, func(c *config.Config) { c.Privacy.On = true })
	s.publishPrivacy()
	if f.hides != 1 || f.opens != 1 {
		t.Fatalf("privacy transition: %d opens, %d hides", f.opens, f.hides)
	}
}

func TestIslandSiteImport(t *testing.T) {
	f := newSiteFixture(t)
	for _, body := range []string{
		"", "null", "{}", siteManifest + "{}", `{"manifest":` + siteManifest + `}`,
		strings.Replace(siteManifest, `"version":1`, `"version":2`, 1),
		strings.Replace(siteManifest, `"id":`, `"ID":`, 1),
		strings.Replace(siteManifest, `"id":`, `"id":"other","id":`, 1),
		strings.Replace(siteManifest, `"title":`, `"enabled":true,"title":`, 1),
		strings.Replace(siteManifest, `"width":`, `"x":0,"width":`, 1),
		strings.Replace(siteManifest, `"width":`, `"width":700,"width":`, 1),
		strings.Replace(siteManifest, `{"width":480,"height":600}`, "null", 1),
		strings.Replace(siteManifest, `["login.example.org"]`, "null", 1),
		strings.Replace(siteManifest, `["login.example.org"]`, "[]", 1),
		strings.Replace(siteManifest, `Board`, `\ud800`, 1),
	} {
		if reply := f.request(t, "POST", islandSitesPath, body, 400); strings.Contains(reply, "board.example.org") {
			t.Fatal("manifest echoed in error")
		}
	}
	exact := siteManifest + strings.Repeat(" ", (16<<10)-len(siteManifest))
	f.request(t, "POST", islandSitesPath, exact+" ", 413)
	if len(f.cfg.Get().IslandSites) != 0 {
		t.Fatal("invalid manifest installed")
	}
	f.request(t, "POST", islandSitesPath, exact, 200)
	f.request(t, "POST", islandSitesPath, `{"version":1,"id":"a","name":"Tasks","title":"Open tasks","url":"https://tasks.example.org"}`, 200)
	var got struct{ Extensions []islandSiteView }
	body := f.request(t, "GET", islandSitesPath, "", 200)
	if json.Unmarshal([]byte(body), &got) != nil || len(got.Extensions) != 2 || got.Extensions[0].ID != "a" || got.Extensions[1].ID != "board" {
		t.Fatalf("wrong installation order %s", body)
	}
	if f.opens != 0 || len(f.srv.Cards()) != 0 {
		t.Fatal("import launched a site or scheduled a prompt")
	}
}

func TestIslandSiteVisibility(t *testing.T) {
	f := newSiteFixture(t)
	s := f.srv
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	sitePath := f.path()
	f.request(t, "PUT", sitePath, strings.Replace(sitePut, "false", "true", 1), 200)
	record := func() config.IslandSite { return f.cfg.Get().IslandSites["board"] }
	s.islandSiteStep(nil)
	first := s.Cards()[0]
	if first.Visible == nil || record().Count != 0 || record().Slot == 0 {
		t.Fatal("admission should reserve the slot without counting delivery")
	}
	if _, _, due := siteDue(record(), f.now); due {
		t.Fatal("a restart could replay the reserved slot")
	}
	f.busy = true
	s.islandSiteStep(nil)
	if record().Slot != 0 || record().Count != 0 || !record().Last.IsZero() || len(s.Cards()) != 0 {
		t.Fatal("unseen invitation consumed a slot")
	}
	f.busy = false
	s.islandSiteStep(nil)
	second := s.Cards()[0]
	first.Visible.Store(true)
	s.islandSiteStep(nil)
	if record().Count != 0 || first.ID == second.ID {
		t.Fatal("late receipt accepted")
	}
	second.Visible.Store(true)
	f.now = f.now.Add(time.Second)
	s.islandSiteStep(nil)
	s.islandSiteStep(nil)
	if record().Count != 1 || !record().Last.Equal(f.now) {
		t.Fatal("visible offer should count once")
	}
	f.busy = true
	s.islandSiteStep(nil)
	if record().Count != 1 || len(s.Cards()) != 0 {
		t.Fatal("lost a delivered offer during a call")
	}
	f.busy = false
	f.now = f.now.Add(3 * time.Hour)
	s.islandSiteStep(nil)
	for i := range maxCards {
		s.ShowCard(platform.IslandCard{ID: string(rune('a' + i)), Kind: "info"}, nil)
	}
	if len(s.Cards()) != maxCards {
		t.Fatal("lost a notification")
	}
	for _, c := range s.Cards() {
		if c.Visible != nil {
			t.Fatal("scheduled invitation displaced a regular notification")
		}
		s.HideCard(c.ID)
	}
	f.now = f.now.Add(6 * time.Minute)
	s.islandSiteStep(nil)
	if record().Count != 1 || len(s.Cards()) != 1 {
		t.Fatal("evicted offer should be eligible again")
	}
	s.cardClicked(s.Cards()[0].ID, "")
	if record().Count != 2 {
		t.Fatal("dismissal before the next refresh is also a receipt")
	}
}

func TestIslandSiteEndOfWindow(t *testing.T) {
	f := newSiteFixture(t)
	f.now = f.now.Add(8*time.Hour + 50*time.Minute)
	f.request(t, "POST", islandSitesPath, siteManifest, 200)
	sitePath := f.path()
	f.request(t, "PUT", sitePath, strings.Replace(sitePut, "false", "true", 1), 200)
	s := f.srv
	s.islandSiteStep(nil)
	c := s.Cards()[0]
	if len(c.Buttons) != 2 || c.Buttons[1].ID != "skip" {
		t.Fatal("snooze offered outside the window")
	}
	s.cardClicked(c.ID, "open")
	s.game().inCall.Store(true)
	s.islandSiteStep(nil)
	if f.hides != 1 || f.opens != 1 {
		t.Fatal("call should withdraw a visible page")
	}
}
