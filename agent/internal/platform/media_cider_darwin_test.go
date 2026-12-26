// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"orbit/internal/cider"
)

func TestCiderIslandModes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/playback":
			fmt.Fprint(w, `{"data":{"state":"playing","nowPlaying":{"name":"Song","albumName":"Album"},"shuffleMode":false,"repeatMode":"one"}}`)
		case "PUT /api/v2/playback/shuffle", "PUT /api/v2/playback/repeat":
			fmt.Fprint(w, "{}")
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	old := ciderClient
	defer func() { ciderClient = old }()
	ciderClient = &cider.Client{Addr: srv.Listener.Addr().String(), Token: func() string { return "test" }}
	item := MediaIslandItem{App: "Cider", Title: "Song", Album: "Album", Local: true}
	ReadIslandModes(&item)
	if item.CanShuffle || item.CanRepeat {
		t.Fatal("controls without permission")
	}
	if err := ciderClient.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []MediaIslandItem{
		{App: "Cider", Title: "Song", Album: "Album"},
		{App: "Cider", Title: "Song", Album: "Other", Local: true},
		{App: "Music", Title: "Song", Album: "Album", Local: true},
	} {
		ReadIslandModes(&stale)
		if stale.CanShuffle || stale.CanRepeat {
			t.Fatalf("modes leaked to %+v", stale)
		}
	}
	ReadIslandModes(&item)
	if !item.CanShuffle || item.Shuffle || !item.CanRepeat || item.RepeatMode != 1 {
		t.Fatalf("missing modes: %+v", item)
	}
	for _, action := range []string{IslandShuffle, IslandRepeat} {
		if err := ciderMode(action, item); err != nil {
			t.Fatal(err)
		}
		if err := ciderMode(action, item); err == nil {
			t.Fatal("reapplied an old mode")
		}
	}
	ReadIslandModes(&item)
	if !item.Shuffle || item.RepeatMode != 2 {
		t.Fatalf("wrong modes: %+v", item)
	}
}
