// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// Covers in full (PROTOCOL 22.1): Media.Art is small enough to travel with every device list; the whole cover is kept
// in memory while its track is current and fetched on its own, once per track. This PC's island and dashboard always
// have it. Other devices get it when "Send full-size album covers" is on (config look.covers), else 404.

const coverWait = 10 * time.Second

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/media/cover", s.dev("", s.getCover))
		s.mux.Handle("GET /api/devices/{id}/media/cover", s.localOnly(s.getDeviceCover))
	})
}

// myCover is the current track's cover; nil = none.
func (s *Server) myCover() ([]byte, string) {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	return s.media.cover, s.media.coverID
}

func (s *Server) getCover(w http.ResponseWriter, r *http.Request) {
	if !peerOf(r).Local && !s.cfg.Get().Look.Covers {
		serveLook(w, r, nil, "")
		return
	}
	b, id := s.myCover()
	serveLook(w, r, b, id)
}

// getDeviceCover is the dashboard's way to the cover of any PC.
func (s *Server) getDeviceCover(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.reg.Device(r.PathValue("id"))
	if !ok || dev.Media == nil || dev.Media.Cover == "" {
		serveLook(w, r, nil, "")
		return
	}
	b, err := s.coverOf(r.Context(), dev)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "couldn't get the cover from "+dev.Name)
		return
	}
	serveLook(w, r, b, dev.Media.Cover)
}

// coverStore keeps the last cover of each other PC.
type coverStore struct {
	fetch sync.Mutex // one at a time
	mu    sync.Mutex
	of    map[string]peerCover // device id →
	uri   string               // the island's, as a data URI …
	uriID string               // … and whose it is
}

type peerCover struct {
	id string
	b  []byte
}

func (c *coverStore) get(dev, id string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p := c.of[dev]; p.id == id {
		return p.b
	}
	return nil
}

// coverOf is the cover dev.Media.Cover names, from memory or from the PC that plays it.
func (s *Server) coverOf(ctx context.Context, dev model.Device) ([]byte, error) {
	want := dev.Media.Cover
	if dev.Source == "self" {
		if b, id := s.myCover(); id == want {
			return b, nil
		}
		return nil, errors.New("the track changed")
	}
	c := &s.covers
	if b := c.get(dev.ID, want); b != nil {
		return b, nil
	}
	c.fetch.Lock()
	defer c.fetch.Unlock()
	if b := c.get(dev.ID, want); b != nil {
		return b, nil
	}
	if !dev.Agent || dev.Host == "" {
		return nil, errors.New("no address")
	}
	ctx, cancel := context.WithTimeout(ctx, coverWait)
	defer cancel()
	u := "http://" + net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))) + "/api/media/cover"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, platform.CoverBytes+1))
	switch {
	case err != nil:
		return nil, err
	case resp.StatusCode != http.StatusOK:
		return nil, errors.New(resp.Status)
	case len(b) > platform.CoverBytes || sniffImage(b) != "jpg":
		return nil, errors.New("not a cover")
	}
	c.mu.Lock()
	if c.of == nil {
		c.of = map[string]peerCover{}
	}
	c.of[dev.ID] = peerCover{want, b}
	c.mu.Unlock()
	return b, nil
}

// islandCover gives item, which shows one of devs, its cover in full. Another PC's is fetched first, once: the small one
// shows until then, and ready is called.
func (s *Server) islandCover(item *platform.MediaIslandItem, devs []model.Device, ready func()) *platform.MediaIslandItem {
	if item == nil {
		return nil
	}
	var dev model.Device
	for _, d := range devs {
		if d.ID == item.DeviceID {
			dev = d
		}
	}
	if dev.Media == nil || dev.Media.Cover == "" || dev.Media.Title != item.Title {
		return item
	}
	id := dev.Media.Cover
	c := &s.covers
	c.mu.Lock()
	known := c.uriID == id
	if known && c.uri != "" {
		item.Art = c.uri
	}
	if !known {
		c.uri, c.uriID = "", id
	}
	c.mu.Unlock()
	if known {
		return item
	}
	get := func() {
		b, err := s.coverOf(context.Background(), dev)
		if err != nil { // the small one stays
			return
		}
		uri := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
		c.mu.Lock()
		if c.uriID == id {
			c.uri = uri
		}
		c.mu.Unlock()
	}
	if dev.Source != "self" {
		go func() { get(); ready() }()
		return item
	}
	get()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uriID == id && c.uri != "" {
		item.Art = c.uri
	}
	return item
}
