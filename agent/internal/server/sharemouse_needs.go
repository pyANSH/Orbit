// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// Shared mouse and keyboard on every system (PROTOCOL 51, SHAREX-CONTRACT 3): how the mouse leaves this PC ("how":
// pushed against a side, or Ctrl+Alt and an arrow key where the system doesn't let Orbit see the pointer reach a side)
// and what the person must allow first ("needs": a Mac's Accessibility and Input Monitoring, Linux's input devices…).
//
//	POST /api/sharemouse/fix {"id"}   the dashboard (local only): opens the system page for one need
//
// While "needs" isn't empty the mouse doesn't leave this PC (shareBlockedNow). The needs are read from the system on
// every GET /api/sharemouse, and otherwise at most every shareNeedsEvery while the feature is on or the dashboard is
// open (its event stream is connected), so a permission given in System Settings shows within seconds and the
// "sharemouse" event tells the page. Between reads the guard uses the last answer: never a system call at the edge.

const shareNeedsEvery = 5 * time.Second

// shareByNeeds is why the mouse may not leave while something must still be allowed (the machine's "blocked").
const shareByNeeds = "this PC still needs a permission"

// The key that brings the mouse back, as the keys are written on this PC's keyboard: a Mac's Control and Option are
// the Ctrl and Alt the hook filter waits for.
const shareBackMac = "Control+Option+Esc"

// shareGOOS is the system the words are for (tests change it).
var shareGOOS = runtime.GOOS

// shareBackKey: --demo words the dashboard as Windows (PROTOCOL 19.4), so its back key is Windows' too.
func (s *Server) shareBackKey() string {
	if shareGOOS == "darwin" && !s.opt.Demo {
		return shareBackMac
	}
	return ShareBack
}

// shareNeedsState is the last answer of the system (under its own lock: read on the edge watcher's path).
type shareNeedsState struct {
	mu    sync.Mutex
	list  []platform.ShareNeed
	at    time.Time
	fixed map[string]bool // --demo: the needs "Open settings" was pressed for
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/sharemouse/fix", s.localOnly(s.fixShareMouse))
	})
}

// demoNeeds: what --demo shows, as the system it runs on would need (Windows needs nothing), so "Open settings" can be
// tried there; the rest of the demo page is worded as Windows, like all of --demo.
func demoNeeds() []platform.ShareNeed {
	switch shareGOOS {
	case "darwin":
		return []platform.ShareNeed{
			{ID: "mac-accessibility", Action: "open", Text: "Allow Orbithread to control this Mac: System Settings → Privacy & Security → Accessibility, turn on Orbithread."},
			{ID: "mac-input-monitoring", Action: "open", Text: "Allow Orbithread to read the keyboard and mouse: System Settings → Privacy & Security → Input Monitoring, turn on Orbithread."},
		}
	case "windows":
		return nil
	}
	return []platform.ShareNeed{{ID: "linux-input", Action: "copy",
		Text:    "Orbithread needs to read and hold this PC's keyboard and mouse while they're used on another device. Run this command once in a terminal (it asks for your password). It lets the programs you run read the keyboard and mouse while you're signed in at this PC.",
		Command: `printf '%s\n' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_KEYBOARD}=="1", TAG+="uaccess"' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_MOUSE}=="1", TAG+="uaccess"' 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_TOUCHPAD}=="1", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-orbit-input.rules >/dev/null && sudo udevadm control --reload && sudo udevadm trigger --subsystem-match=input --action=change`}}
}

// shareNeedsRead asks the system now and keeps the answer; it publishes the "sharemouse" event when it changed.
func (s *Server) shareNeedsRead() []platform.ShareNeed {
	var list []platform.ShareNeed
	st := s.smState()
	switch {
	case s.opt.Demo:
		st.needs.mu.Lock()
		for _, n := range demoNeeds() {
			if !st.needs.fixed[n.ID] {
				list = append(list, n)
			}
		}
		st.needs.mu.Unlock()
	case st.host.Supported():
		list = st.host.Needs()
	}
	if list == nil {
		list = []platform.ShareNeed{}
	}
	st.needs.mu.Lock()
	changed := !slices.Equal(st.needs.list, list)
	st.needs.list, st.needs.at = list, s.now()
	st.needs.mu.Unlock()
	if changed {
		go s.sharePublish() // the page and the guard follow; never from a caller holding the machine's lock
	}
	return list
}

// shareNeedsKnown is the last answer, read again when it is older than shareNeedsEvery (never empty-handed: the
// first call reads).
func (s *Server) shareNeedsKnown() []platform.ShareNeed {
	st := s.smState()
	st.needs.mu.Lock()
	list, at := st.needs.list, st.needs.at
	st.needs.mu.Unlock()
	if list == nil || s.now().Sub(at) >= shareNeedsEvery {
		return s.shareNeedsRead()
	}
	return list
}

// shareNeedsBlock is the guard's answer from the last read only (cheap: the edge watcher asks every 10 ms).
func (s *Server) shareNeedsBlock() string {
	st := s.smState()
	st.needs.mu.Lock()
	defer st.needs.mu.Unlock()
	if len(st.needs.list) > 0 {
		return shareByNeeds
	}
	return ""
}

// shareNeedsPoll runs on the manager's tick: the needs are read again every shareNeedsEvery while the feature is on
// or the dashboard is open; otherwise nothing is asked.
func (s *Server) shareNeedsPoll() {
	if !s.opt.Demo && !s.smState().host.Supported() {
		return
	}
	if !s.cfg.Get().ShareMouse.On && !s.events.localOpen() {
		return
	}
	s.shareNeedsKnown()
}

// shareHow is "keys" where this PC's mouse leaves with Ctrl+Alt and an arrow key, else "edge".
func (s *Server) shareHow() string {
	if !s.opt.Demo && s.smState().host.How() == platform.ShareHowKeys {
		return platform.ShareHowKeys
	}
	return platform.ShareHowEdge
}

// fixShareMouse: POST /api/sharemouse/fix {"id"} → 200 with the GET body, or 400 {"error"}: opens the system page for
// one of the needs this PC has now ("open" ones only; a "copy" one is a command the person runs).
func (s *Server) fixShareMouse(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.ID) == "" {
		writeErr(w, http.StatusBadRequest, "Orbithread couldn't read that.")
		return
	}
	if !s.shareCan() {
		writeErr(w, http.StatusBadRequest, "This PC can't share its mouse and keyboard.")
		return
	}
	needs := s.shareNeedsRead()
	i := slices.IndexFunc(needs, func(n platform.ShareNeed) bool { return n.ID == in.ID })
	if i < 0 {
		writeErr(w, http.StatusBadRequest, "That’s already allowed, or isn’t something this PC needs.")
		return
	}
	need := needs[i]
	if need.Action != "open" {
		writeErr(w, http.StatusBadRequest, "That one is a command to run in a terminal: copy it from the page.")
		return
	}
	st := s.smState()
	if s.opt.Demo {
		st.needs.mu.Lock()
		if st.needs.fixed == nil {
			st.needs.fixed = map[string]bool{}
		}
		st.needs.fixed[in.ID] = true
		st.needs.mu.Unlock()
		s.shareNeedsRead()
	} else if err := st.host.Fix(in.ID); err != nil {
		logf("sharemouse: couldn't open the settings for %s: %v", in.ID, err)
		writeErr(w, http.StatusBadRequest, "Orbithread couldn’t open that settings page. Open the system settings and allow Orbithread there.")
		return
	}
	writeJSON(w, http.StatusOK, s.smView())
}

// localOpen reports whether the dashboard on this PC has its event stream open (it is on screen or about to be).
func (h *eventHub) localOpen() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		if sub.local() {
			return true
		}
	}
	return false
}
