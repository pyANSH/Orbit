// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"image/color"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

func TestMediaCover(t *testing.T) {
	cover := jpegOf(flatImage(300, 300, color.NRGBA{200, 80, 40, 255}, false))
	useFakeMedia(t, &fakeMedia{info: &platform.MediaInfo{App: "Music", Title: "Song", State: model.MediaPlaying,
		Art: "data:image/jpeg;base64,AAAA", Cover: []byte(cover)}})
	e := newEnv(t, nil)
	m := e.srv.nowPlaying()
	if m == nil || m.Cover != lookID([]byte(cover)) {
		t.Fatalf("media: %+v", m)
	}
	if w := e.req("GET", "/api/media/cover", tsPeer, testKey, ""); w.Code != 404 {
		t.Errorf("sent to a phone though it is off: %d", w.Code)
	}
	e.cfg.Update(func(c *config.Config) error { c.Look.Covers = true; return nil })
	if w := e.req("GET", "/api/media/cover", tsPeer, testKey, ""); w.Code != 200 || w.Body.String() != cover || w.Header().Get("ETag") != `"`+m.Cover+`"` {
		t.Errorf("a phone's: %d %v", w.Code, w.Header())
	}
	if w := e.req("GET", "/api/media/cover", tsPeer, "", ""); w.Code == 200 {
		t.Error("answered without a token")
	}
	item := e.srv.islandCover(&platform.MediaIslandItem{DeviceID: "self1", Title: "Song", Art: m.Art},
		[]model.Device{{ID: "self1", Source: "self", Media: m}}, func() { t.Error("waited for this PC's own cover") })
	if !strings.HasPrefix(item.Art, "data:image/jpeg;base64,/9j/") || len(item.Art) < len(cover) {
		t.Errorf("the island shows %.40q", item.Art)
	}
}

func TestPeerCover(t *testing.T) {
	good := jpegOf(flatImage(300, 300, color.NRGBA{20, 80, 140, 255}, false))
	answer, asked := good, 0
	pc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != "/api/media/cover" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.Write([]byte(answer))
	}))
	defer pc.Close()
	e := newEnv(t, nil)
	e.srv.opt.Client = pc.Client()
	host, port, _ := net.SplitHostPort(pc.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	dev := func(id string) model.Device {
		return model.Device{ID: "lap", Source: "agent", Agent: true, Host: host, Port: p, Media: &model.Media{Title: "Song", Cover: id}}
	}
	for range 2 {
		if b, err := e.srv.coverOf(context.Background(), dev("one")); err != nil || string(b) != good {
			t.Fatalf("%v, %d bytes", err, len(b))
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times for one cover", asked)
	}
	for name, bad := range map[string]string{"html": "<script>", "too big": good + strings.Repeat("x", platform.CoverBytes)} {
		answer = bad
		if _, err := e.srv.coverOf(context.Background(), dev(name)); err == nil {
			t.Errorf("%s: taken as a cover", name)
		}
	}
	// The island shows the small one until the other PC answered.
	answer = good
	ready := make(chan struct{})
	show := func() string {
		return e.srv.islandCover(&platform.MediaIslandItem{DeviceID: "lap", Title: "Song", Art: "small"}, []model.Device{dev("two")}, func() { close(ready) }).Art
	}
	if got := show(); got != "small" {
		t.Errorf("before the answer: %.20q", got)
	}
	<-ready
	if got := show(); !strings.HasPrefix(got, "data:image/jpeg") {
		t.Errorf("after it: %.20q", got)
	}
}
