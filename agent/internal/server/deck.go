// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/music"
	"orbit/internal/platform"
)

// The deck (PROTOCOL 60): what a phone's launcher (and the dashboard's AI agents page) shows of this PC at a glance:
// how much of the AI agents' usage limits is gone, how many agent sessions work now, and the sound as 16 bars.
//
//	GET  /api/deck (perm notify) → deckView
//	GET  /api/deck/bands (perm media) → Server-Sent Events: "data: <32 hex digits>", 16 bands, at most 15 a second
//	POST /api/x/v1/agent/limits (this PC's agent connection) {"windows":{"five_hour":{"used","resetsAt"},"seven_day":…}}:
//	     Claude Code's limits, as `orbit statusline` reads them off its stdin (cmd/orbit/statusline.go)
//
// Both reads are devQuiet: a launcher asks on its own all the time, so "ask" never brings up a question here.
// The limits are numbers the agents' own programs hand out: no credentials are read, and only Claude Code asks its
// own account for them (deck_claude.go).

const (
	deckWorkingFor = 30 * time.Minute // a session "working" without a word for this long was most likely killed
	deckCodexEvery = 30 * time.Second // Codex's files are looked at this often at most
	deckProcsEvery = 10 * time.Second
	deckLimitRate  = 240 // a minute: Claude Code redraws its status line often, in every session

	deckBandGap    = time.Second / 15
	deckMaxReaders = 4 // streams at once…
	deckDevReaders = 2 // … of one device
)

// Variables so tests can replace them.
var (
	deckHeartbeat = 8 * time.Second
	deckCheck     = 2 * time.Second // how often a stream looks whether it may go on
	// deckBandsSupported: this PC can hear itself without asking the user for anything (a Mac asks for the screen
	// recording permission first).
	deckBandsSupported = sync.OnceValue(func() bool {
		return (runtime.GOOS == "windows" || runtime.GOOS == "linux") && audio.LoopbackAvailable()
	})
	deckCodexLimits = func() *deckLimits { return readCodexLimits(codexSessionsDir()) }
	// deckClaudeFile keeps Claude Code's last numbers over a restart of Orbit; "" keeps them in memory only.
	deckClaudeFile = func() string { return filepath.Join(platform.DataDir(), "deck-claude.json") }
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/deck", s.devQuiet(auth.PermNotify, s.getDeck))
		s.mux.Handle("GET /api/deck/bands", s.devQuiet(auth.PermMedia, s.deckBands))
		s.mux.Handle("POST /api/x/v1/agent/limits", s.linkAuth(s.linkAgentLimits)) // not for agent machines (raRoutes)
	})
}

// deckWindow is one usage window of an agent.
type deckWindow struct {
	ID       string `json:"id"`       // claude: 5h, week; codex: primary, secondary
	Label    string `json:"label"`    // "5 hours", "Week"
	Used     int    `json:"used"`     // percent, 0 to 100
	ResetsAt int64  `json:"resetsAt"` // epoch seconds
}

// deckLimits is one agent's windows, as known at At (epoch seconds).
type deckLimits struct {
	Agent   string       `json:"agent"`
	Name    string       `json:"name"`
	At      int64        `json:"at"`
	Windows []deckWindow `json:"windows"`
}

type deckView struct {
	Limits  []deckLimits `json:"limits"`
	Working int          `json:"working"`
	Bands   bool         `json:"bands"`
}

// deckState is what the deck remembers; Claude Code's numbers also in deckClaudeFile.
type deckState struct {
	mu     sync.Mutex
	claude deckLimits
	codex  *deckLimits
	// deck_claude.go
	accounts []deckLimits
	askedAt  time.Time
	asking   chan struct{}
	codexAt  time.Time
	procs    int
	procsAt  time.Time
}

var deckOf sync.Map // *Server → *deckState

func (s *Server) deck() *deckState {
	if d, ok := deckOf.Load(s); ok {
		return d.(*deckState)
	}
	fresh := &deckState{}
	if path := deckClaudeFile(); path != "" {
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &fresh.claude) == nil && fresh.claude.Agent != "claude" {
			fresh.claude = deckLimits{}
		}
	}
	d, _ := deckOf.LoadOrStore(s, fresh)
	return d.(*deckState)
}

// percent is a used share as the deck has it; false for what can't be one.
func percent(v float64) (int, bool) {
	if math.IsNaN(v) || v < 0 || v > 1000 {
		return 0, false
	}
	return int(math.Round(min(v, 100))), true
}

func (s *Server) getDeck(w http.ResponseWriter, r *http.Request) {
	v := deckView{Limits: []deckLimits{}}
	if s.featureOn("agents") {
		if done := s.askClaude(); done != nil && s.deckNoClaude() && onThisPC(r) {
			select { // the dashboard's first look: better a moment later than without them
			case <-done:
			case <-time.After(deckClaudeWait):
			case <-r.Context().Done():
			}
		}
		v.Limits, v.Working = s.deckLimits(), s.deckWorking()
	}
	p := peerOf(r)
	v.Bands = s.deckCanBands() && p != nil && p.Can(auth.PermMedia) == auth.Allow
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deckNoClaude() bool {
	d := s.deck()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.accounts == nil && d.askedAt.IsZero()
}

// deckLimits is every agent with a window that still runs.
func (s *Server) deckLimits() []deckLimits {
	d, now := s.deck(), s.opt.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.codexAt.IsZero() || now.Sub(d.codexAt) >= deckCodexEvery || now.Before(d.codexAt) {
		d.codex, d.codexAt = deckCodexLimits(), now
	}
	out := []deckLimits{}
	var known []*deckLimits
	for i := range d.accounts {
		known = append(known, &d.accounts[i])
	}
	if len(known) == 0 {
		known = append(known, &d.claude)
	}
	for _, l := range append(known, d.codex) {
		if l == nil {
			continue
		}
		live := *l
		live.Windows = nil
		for _, x := range l.Windows {
			if x.ResetsAt > now.Unix() {
				live.Windows = append(live.Windows, x)
			}
		}
		if len(live.Windows) > 0 {
			out = append(out, live)
		}
	}
	return out
}

// ---- Claude Code: the status line's numbers ---------------------------------------------------------------------

// claudeWindows are the windows Claude Code tells, in the order shown; max: no reset is further away than this.
var claudeWindows = []struct {
	key, id, label string
	max            time.Duration
}{{"five_hour", "5h", "5 hours", 6 * time.Hour}, {"seven_day", "week", "Week", 8 * 24 * time.Hour}}

// linkAgentLimits: POST /api/x/v1/agent/limits. Every Claude Code session sends what it was last told, so an idle one
// brings old numbers: within a window only a higher share counts, and a window never goes back to an earlier one.
func (s *Server) linkAgentLimits(w http.ResponseWriter, r *http.Request) {
	if !onThisPC(r) {
		writeErr(w, http.StatusForbidden, "only available on this PC")
		return
	}
	var in struct {
		Windows map[string]struct {
			Used     float64 `json:"used"`
			ResetsAt int64   `json:"resetsAt"`
		} `json:"windows"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !s.linkRate(w, r, "limits", deckLimitRate) {
		return
	}
	d, now := s.deck(), s.opt.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	var next []deckWindow
	took := false
	for _, c := range claudeWindows {
		var cur *deckWindow
		for _, x := range d.claude.Windows {
			if x.ID == c.id && x.ResetsAt > now.Unix() {
				cur = &x
			}
		}
		if n, ok := in.Windows[c.key]; ok {
			used, good := percent(n.Used)
			if good && n.ResetsAt > now.Unix() && n.ResetsAt <= now.Add(c.max).Unix() {
				fresh := deckWindow{ID: c.id, Label: c.label, Used: used, ResetsAt: n.ResetsAt}
				switch {
				case cur == nil || n.ResetsAt > cur.ResetsAt+60: // the next window
					cur, took = &fresh, true
				case n.ResetsAt >= cur.ResetsAt-60 && used >= cur.Used:
					cur, took = &fresh, true
				}
			}
		}
		if cur != nil {
			next = append(next, *cur)
		}
	}
	if took {
		d.claude = deckLimits{Agent: "claude", Name: "Claude Code", At: now.Unix(), Windows: next}
		if path := deckClaudeFile(); path != "" {
			if b, err := json.Marshal(d.claude); err == nil {
				_ = config.WriteAtomic(path, b)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- sessions at work -------------------------------------------------------------------------------------------

// deckWorking counts the agent sessions at work on this PC: those the hooks told of, or, when no hook ever spoke, the
// agents' own processes (Coding mode's names; they may be waiting for the user: there is no telling).
func (s *Server) deckWorking() int {
	l, now := &s.amsg.live, s.now()
	l.mu.Lock()
	s.hookPruneLocked(now)
	n, hooks := 0, false
	for _, x := range s.hookListLocked() {
		if !strings.HasPrefix(x.ID, linkID+":") { // on another machine (PROTOCOL 46)
			continue
		}
		hooks = true
		if x.State == "working" && now.Sub(x.Updated) < deckWorkingFor {
			n++
		}
	}
	l.mu.Unlock()
	if hooks {
		return n
	}
	d := s.deck()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.procsAt.IsZero() || now.Sub(d.procsAt) >= deckProcsEvery || now.Before(d.procsAt) {
		d.procs, d.procsAt = agentRoots(s.codingProcs(), s.cfg.Get().CodingMode.Agents.ProcessNames), now
	}
	return d.procs
}

// agentRoots counts the processes named like names that no other such process started.
func agentRoots(procs map[int]codingmode.Proc, names []string) int {
	n := 0
	for _, p := range procs {
		if !codingmode.MatchAny(names, p.Name) {
			continue
		}
		if up, ok := procs[p.PPID]; ok && up.PID != p.PID && codingmode.MatchAny(names, up.Name) {
			continue
		}
		n++
	}
	return n
}

// ---- the sound as bars ------------------------------------------------------------------------------------------

// deckCanBands: this PC can stream its sound levels now.
func (s *Server) deckCanBands() bool { return !s.opt.Demo && deckBandsSupported() && !s.saverOn() }

type deckReader struct {
	ch     chan [music.NumBands]uint8
	device string
}

// deckBands streams the levels of what this PC plays: numbers only, the audio never leaves soundAnalyse
// (deckbands.go), whose loopback runs while somebody reads.
func (s *Server) deckBands(w http.ResponseWriter, r *http.Request) {
	if s.opt.Demo || !deckBandsSupported() {
		writeErr(w, http.StatusNotFound, "this PC can't hear what it plays")
		return
	}
	if s.saverOn() {
		writeErr(w, http.StatusServiceUnavailable, "power saver is on")
		return
	}
	p := peerOf(r)
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	h := s.soundHub()
	sub := &deckReader{ch: make(chan [music.NumBands]uint8, 1), device: p.DeviceID}
	h.mu.Lock()
	mine := 0
	for o := range h.deck {
		if o.device == sub.device {
			mine++
		}
	}
	if len(h.deck) >= deckMaxReaders || mine >= deckDevReaders {
		h.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, "too many sound level streams")
		return
	}
	h.deck[sub] = struct{}{}
	h.mu.Unlock()
	s.syncSound()
	defer func() {
		h.mu.Lock()
		delete(h.deck, sub)
		h.mu.Unlock()
		s.syncSound()
	}()

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Time{})
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	write := func(line string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteWait))
		_, err := w.Write([]byte(line + "\n\n"))
		return err == nil && rc.Flush() == nil
	}
	if !write(": hb") {
		return
	}
	dev, _ := s.cfg.Get().Device(p.DeviceID)
	check, hb := time.NewTicker(deckCheck), time.NewTicker(deckHeartbeat)
	defer check.Stop()
	defer hb.Stop()
	var next time.Time
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-sub.ch:
			now := time.Now()
			if b == ([music.NumBands]uint8{}) || now.Before(next) {
				continue
			}
			if next = next.Add(deckBandGap); next.Before(now) {
				next = now.Add(deckBandGap)
			}
			if !write("data: " + hex.EncodeToString(b[:])) {
				return
			}
			hb.Reset(deckHeartbeat)
		case <-hb.C:
			if !write(": hb") {
				return
			}
		case <-check.C:
			if s.saverOn() || !p.Local && s.paused() {
				return
			}
			if !p.Local { // unpaired, paired again, other permissions: it has to ask anew
				if d, ok := s.cfg.Get().Device(p.DeviceID); !ok || d.TokenHash != dev.TokenHash || !maps.Equal(d.Perms, dev.Perms) {
					return
				}
			}
		}
	}
}
