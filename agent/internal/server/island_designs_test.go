// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// The look's choices (GET /api/island/look) serve every choice with its previews' data and the default look; "Try
// it" (POST /api/island/try) puts one sample card on the island, and refuses while the island is off.
func TestIslandDesignsAPI(t *testing.T) {
	f := newFeat(t, nil)
	for _, rt := range []struct{ method, path string }{{"GET", "/api/island/look"}, {"POST", "/api/island/try"}} {
		if _, pat := f.srv.mux.Handler(httptest.NewRequest(rt.method, "http://127.0.0.1:47800"+rt.path, nil)); pat != rt.method+" "+rt.path {
			t.Fatalf("%s %s not routed (%q)", rt.method, rt.path, pat)
		}
	}
	w := as(localPeer, f.srv.getIslandLook, "GET", "/api/island/look", "", nil)
	var got struct {
		Choices struct {
			Rest, Player, ShortcutsAt, ShortcutStyle, Background, Outline, Corners []struct {
				ID, Name string
				Preview  json.RawMessage
			}
			Openings, Widths []string
		}
		Default platform.IslandLook
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("look: %d %s", w.Code, w.Body)
	}
	c := got.Choices
	if len(c.Rest) != 4 || len(c.Player) != 4 || len(c.ShortcutsAt) != 3 || len(c.ShortcutStyle) != 2 || len(c.Background) != 5 ||
		len(c.Outline) != 4 || len(c.Corners) != 3 || len(c.Openings) == 0 || len(c.Widths) != 3 || got.Default != platform.DefaultLookOn(runtime.GOOS) {
		t.Fatalf("look: %s", w.Body)
	}
	if c.Rest[0].ID != platform.RestNotch || c.Player[1].Name != "Card" || len(c.Player[0].Preview) < 10 {
		t.Fatalf("look's choices: %+v %+v", c.Rest[0], c.Player[1])
	}

	var mu sync.Mutex
	var cur []platform.IslandCard
	old := islandCardsSet
	islandCardsSet = func(c []platform.IslandCard) { mu.Lock(); cur = c; mu.Unlock() }
	t.Cleanup(func() { f.srv.HideCard(islandTryCard); islandCardsSet = old })
	cards := func() []platform.IslandCard { mu.Lock(); defer mu.Unlock(); return cur }

	islandRunning.Store(true)
	t.Cleanup(func() { islandRunning.Store(false) })
	f.cfg.Update(func(c *config.Config) error { c.Island.Media = false; return nil })
	if w := as(localPeer, f.srv.postIslandTry, "POST", "/api/island/try", "", nil); w.Code != http.StatusConflict || len(cards()) != 0 {
		t.Fatalf("try with the island off: %d, cards %v", w.Code, cards())
	}
	f.cfg.Update(func(c *config.Config) error { c.Island.Media = true; return nil })
	if w := as(localPeer, f.srv.postIslandTry, "POST", "/api/island/try", "", nil); w.Code != http.StatusOK {
		t.Fatalf("try: %d %s", w.Code, w.Body)
	}
	if c := cards(); len(c) != 1 || c[0].ID != islandTryCard || c[0].Title != "Your island" || c[0].Until.IsZero() {
		t.Fatalf("try card %+v", c)
	}
	f.srv.cardClicked(islandTryCard, "ok")
	if len(cards()) != 0 {
		t.Fatal("“Looks good” left the sample card up")
	}
	// DELETE takes it down early, and is fine when it's gone already
	as(localPeer, f.srv.postIslandTry, "POST", "/api/island/try", "", nil)
	for i := 0; i < 2; i++ {
		if w := as(localPeer, f.srv.deleteIslandTry, "DELETE", "/api/island/try", "", nil); w.Code != http.StatusOK || len(cards()) != 0 {
			t.Fatalf("delete %d: %d, cards %v", i, w.Code, cards())
		}
	}
}
