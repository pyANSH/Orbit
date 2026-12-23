// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"orbit/internal/adb"
	"orbit/internal/model"
)

// A phone's apps and icons without an open stream (PROTOCOL 24): the dashboard lists a phone's apps to open them in
// their own window, before any stream runs. The questions go to the injector of an open stream when there is one,
// else to one started just for them and ended after a minute without questions; answers are kept a few minutes.

// Swapped by tests.
var (
	mirrorHelperIdle  = time.Minute      // a helper injector nobody asked this long ends
	mirrorHelperStart = 10 * time.Second // how long a new helper may take to take questions
	mirrorAppsKeep    = 5 * time.Minute  // a phone's app list is kept this long
	mirrorIconsKeep   = 10 * time.Minute // its icons this long
)

type appsCache struct {
	at   time.Time
	list []phoneApp
}

type iconCache struct {
	at  time.Time
	png map[string][]byte // package → its PNG (nil = it has none)
}

func (s *Server) cachedApps(dev string) ([]phoneApp, bool) {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	c, ok := ms.apps[dev]
	if !ok || time.Since(c.at) > mirrorAppsKeep {
		return nil, false
	}
	return c.list, true
}

func (s *Server) keepApps(dev string, list []phoneApp) {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.apps == nil {
		ms.apps = map[string]appsCache{}
	}
	ms.apps[dev] = appsCache{at: time.Now(), list: list}
}

func (s *Server) cachedIcon(dev, pkg string) ([]byte, bool) {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	c := ms.icons[dev]
	if c == nil || time.Since(c.at) > mirrorIconsKeep {
		return nil, false
	}
	png, ok := c.png[pkg]
	return png, ok
}

func (s *Server) keepIcon(dev, pkg string, png []byte) {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.icons == nil {
		ms.icons = map[string]*iconCache{}
	}
	c := ms.icons[dev]
	if c == nil || time.Since(c.at) > mirrorIconsKeep || len(c.png) >= maxIcons {
		c = &iconCache{at: time.Now(), png: map[string][]byte{}}
		ms.icons[dev] = c
	}
	c.png[pkg] = png
}

func (m *mirror) inputReady() bool {
	m.inMu.Lock()
	defer m.inMu.Unlock()
	return m.in != nil
}

// phoneAsker: an injector of the phone that takes questions — its open screen's, an app window's, else a helper
// started for them; else the reply is written.
func (s *Server) phoneAsker(w http.ResponseWriter, r *http.Request, d model.Device) (*mirror, bool) {
	for _, m := range append([]*mirror{s.mirrorOf(d.ID)}, s.windowsOf(d.ID)...) {
		if m != nil && m.inputReady() {
			return m, true
		}
	}
	m, code, msg := s.helperFor(r.Context(), d)
	if m == nil {
		writeErr(w, code, msg)
		return nil, false
	}
	return m, true
}

// helperFor: the phone's helper injector, started when there's none, once it takes questions.
func (s *Server) helperFor(ctx context.Context, d model.Device) (*mirror, int, string) {
	ms := &s.ext().mirror
	ms.mu.Lock()
	h := ms.helpers[d.ID]
	ms.mu.Unlock()
	if h == nil || h.ctx.Err() != nil {
		c, serial, why := s.adbConnected(ctx, d)
		if why != "" {
			return nil, http.StatusConflict, why
		}
		apk, err := c.PackagePath(ctx, serial)
		if err != nil {
			if errors.Is(err, adb.ErrNotInstalled) {
				return nil, http.StatusConflict, "Install Orbithread on the phone to see its apps here."
			}
			return nil, http.StatusBadGateway, "adb: " + err.Error()
		}
		hctx, cancel := context.WithCancel(context.Background())
		nh := &mirror{dev: d.ID, serial: serial, ctx: hctx, cancel: cancel, done: make(chan struct{}), events: make(chan injEvent, 32),
			inWhy: "starting", replies: make(chan string, 256), apk: apk}
		nh.used.Store(time.Now().UnixNano())
		ms.mu.Lock()
		if cur := ms.helpers[d.ID]; cur != nil && cur.ctx.Err() == nil { // another request made one meanwhile
			ms.mu.Unlock()
			cancel()
			h = cur
		} else {
			if ms.helpers == nil {
				ms.helpers = map[string]*mirror{}
			}
			ms.helpers[d.ID] = nh
			ms.mu.Unlock()
			h = nh
			h.wg.Add(1)
			go h.runInjector(c)
			go s.runHelper(h)
		}
	}
	h.used.Store(time.Now().UnixNano())
	for deadline := time.Now().Add(mirrorHelperStart); ; {
		h.inMu.Lock()
		in, why := h.in, h.inWhy
		h.inMu.Unlock()
		switch {
		case in != nil:
			return h, 0, ""
		case why != "starting":
			if strings.Contains(why, "too old") {
				why = errOldApp.Error()
			}
			return nil, http.StatusBadGateway, why
		case time.Now().After(deadline) || ctx.Err() != nil:
			return nil, http.StatusBadGateway, errAskTimeout.Error()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// runHelper takes the helper's events (nobody streams them) and ends it when its injector stopped or nobody asked
// for a while.
func (s *Server) runHelper(h *mirror) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	defer s.endHelper(h)
	for {
		select {
		case e := <-h.events:
			if e.kind == "gone" {
				return
			}
		case <-t.C:
			if time.Since(time.Unix(0, h.used.Load())) > mirrorHelperIdle {
				return
			}
		case <-h.ctx.Done():
			return
		}
	}
}

func (s *Server) endHelper(h *mirror) {
	h.cancel()
	h.inMu.Lock()
	if h.in != nil {
		h.in.Close()
		h.in, h.inWhy = nil, "the phone's helper stopped"
	}
	h.inMu.Unlock()
	h.wg.Wait()
	ms := &s.ext().mirror
	ms.mu.Lock()
	if ms.helpers[h.dev] == h {
		delete(ms.helpers, h.dev)
	}
	ms.mu.Unlock()
	close(h.done)
}
