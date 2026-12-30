// SPDX-License-Identifier: GPL-3.0-or-later

package server

// Is the user at this PC? (docs/PRESENCE.md) Keyboard / mouse input settles it while they're typing. Once the PC is
// idle, the phone decides, against a benchmark the user records once ("Put your phone next to your PC"): the phone
// measures its Wi-Fi signal 20 times and checks it reaches this PC over Bluetooth. Later, while the PC is idle, the
// phone is asked again (a few samples): off Wi-Fi, another access point, out of Bluetooth range, or a signal outside
// the benchmark's band (weaker or stronger) means away; a matching phone means at the desk, unless the PC has been
// idle so long that the phone was probably left there. Agents use it to choose between a quiet notification on this
// screen and ringing the phone (MCP reach_me). Every inbox poll also carries the phone's signal, the fallback when
// the phone doesn't answer a probe. Before any of that, the user's other computers (a laptop, another PC) are asked
// how long they've been idle (computers.go): when one of them had input more recently, the user is at that computer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

const (
	MsgPresenceProbe = "presence_probe" // PC → paired phone: {id, pc, pcName, samples}; answered by POST /api/presence/report

	presenceFile        = "presence.json"
	presenceTyping      = 2 * time.Minute  // input this recent: at the PC, whatever the phone says
	presenceFresh       = 90 * time.Second // an inbox sample older than this says nothing
	presenceIdleOnly    = 10 * time.Minute // without a benchmark or phone data: at the PC until this much idle
	presenceDeskMax     = 30 * time.Minute // phone at the desk but no input this long: probably left on the desk
	presenceMinTol      = 5.0              // dB: the narrowest band around the benchmark
	presenceBLETol      = 12.0             // dB: a phone's BLE advertisements this much weaker than at the desk mean away
	presenceCalSamples  = 20
	presenceProbeSample = 3
	presenceCalWait     = 45 * time.Second
	presenceProbeWait   = 10 * time.Second
	presenceCardID      = "presence-calibrate"
)

// deskPrint is the benchmark: the phone's Wi-Fi signal next to this PC.
type deskPrint struct {
	Mean float64   `json:"mean"`
	SD   float64   `json:"sd"`
	Min  int       `json:"min"`
	Max  int       `json:"max"`
	N    int       `json:"n"`
	AP   string    `json:"ap,omitempty"`  // the access point it was on ("" = Android hid it)
	BT   bool      `json:"bt"`            // the phone reached this PC over Bluetooth
	BLE  *float64  `json:"ble,omitempty"` // median RSSI (dBm) of the phone's BLE advertisements as this PC heard them; nil = none heard
	At   time.Time `json:"at"`
}

// tolerance is the half-width of the band around Mean that still counts as "next to the PC".
func (d *deskPrint) tolerance() float64 { return math.Max(presenceMinTol, 3*d.SD) }

// newDeskPrint builds a benchmark from a calibration report; nil with fewer than 3 Wi-Fi samples.
func newDeskPrint(r probeReport, at time.Time) *deskPrint {
	var vals []float64
	for _, v := range r.Dbm {
		if v < 0 && v > -127 {
			vals = append(vals, float64(v))
		}
	}
	if len(vals) < 3 {
		return nil
	}
	d := &deskPrint{N: len(vals), AP: r.AP, BT: r.BT != nil && *r.BT, BLE: r.ble, At: at, Min: 0, Max: -127}
	for _, v := range vals {
		d.Mean += v
		d.Min, d.Max = min(d.Min, int(v)), max(d.Max, int(v))
	}
	d.Mean /= float64(len(vals))
	for _, v := range vals {
		d.SD += (v - d.Mean) * (v - d.Mean)
	}
	d.SD = math.Sqrt(d.SD / float64(len(vals)))
	return d
}

// phoneReading is one look at the phone: a probe's samples averaged, or an inbox poll's single one.
type phoneReading struct {
	Wifi   bool
	Dbm    float64
	AP     string
	BT     *bool    // nil: not checked (inbox poll) or the PC has no Bluetooth address
	BLE    *float64 // median RSSI of the phone's BLE advertisements this PC heard during the probe; nil = none
	Screen bool
	At     time.Time
	Probe  bool
}

// probeReport is the phone's answer to a presence_probe (POST /api/presence/report).
type probeReport struct {
	ID     string `json:"id"`
	Dbm    []int  `json:"dbm"` // empty: off Wi-Fi
	AP     string `json:"ap"`
	BT     *bool  `json:"bt"`
	BTWhy  string `json:"btWhy,omitempty"` // the phone's reason when BT is nil or false ("not bonded", the connect error…)
	Screen bool   `json:"screen"`

	ble *float64 // this PC's own BLE reading of the phone during the probe (not from the phone)
}

// btText is how a report's Bluetooth answer reads in the log and on the calibration card.
func (r probeReport) btText() string {
	why := ""
	if r.BTWhy != "" {
		why = " (" + clip(r.BTWhy, 160) + ")"
	}
	switch {
	case r.BT == nil:
		return "Bluetooth not checked" + why
	case *r.BT:
		return "Bluetooth reachable"
	}
	return "Bluetooth out of reach" + why
}

func (r probeReport) reading(now time.Time) phoneReading {
	out := phoneReading{AP: r.AP, BT: r.BT, BLE: r.ble, Screen: r.Screen, At: now, Probe: true}
	var sum float64
	n := 0
	for _, v := range r.Dbm {
		if v < 0 && v > -127 {
			sum += float64(v)
			n++
		}
	}
	if n > 0 {
		out.Wifi, out.Dbm = true, sum/float64(n)
	}
	return out
}

type presenceState struct {
	mu          sync.Mutex
	loaded      bool
	path        string
	inbox       map[string]phoneReading     // device id → last inbox poll
	desk        map[string]*deskPrint       // device id → benchmark
	probes      map[string]chan probeReport // probe id → waiting caller
	calibrating bool
}

// Presence is the answer of GET /api/x/v1/presence.
type Presence struct {
	AtPC       bool           `json:"atPC"`
	Confident  bool           `json:"confident"`
	Reason     string         `json:"reason"`
	IdleSec    int            `json:"idleSec"`
	Calibrated bool           `json:"calibrated"`
	Phone      *PresencePhone `json:"phone,omitempty"`
	// ActiveComputer is the computer with the most recent input (this one, a laptop, another PC); none had any for
	// presenceIdleOnly: nil
	ActiveComputer *ActiveComputer `json:"activeComputer,omitempty"`
	unsure         []string        // computers that can't tell, while none is known to be in use (agentRoute)
}

// Elsewhere: the user is at another of their computers, not this one.
func (p Presence) Elsewhere() bool { return p.ActiveComputer != nil && !p.ActiveComputer.Here }

// AtThisPC: the user is at this computer (and not at another one).
func (p Presence) AtThisPC() bool { return p.AtPC && !p.Elsewhere() }

type PresencePhone struct {
	Name     string   `json:"name,omitempty"`
	AgeSec   int      `json:"ageSec"`
	Wifi     bool     `json:"wifi"`
	Dbm      float64  `json:"dbm,omitempty"`
	DeskDbm  *float64 `json:"deskDbm,omitempty"`
	DeskTol  float64  `json:"deskTol,omitempty"`
	BT       *bool    `json:"bt,omitempty"`
	BLE      *float64 `json:"ble,omitempty"`     // dBm of its BLE advertisements as this PC hears them
	DeskBLE  *float64 `json:"deskBle,omitempty"` // the same at the desk benchmark
	ScreenOn bool     `json:"screenOn"`
	Probed   bool     `json:"probed"`
}

func (p *presenceState) load(path string) {
	if p.loaded {
		return
	}
	p.loaded, p.path = true, path
	p.inbox, p.desk, p.probes = map[string]phoneReading{}, map[string]*deskPrint{}, map[string]chan probeReport{}
	if path == "" {
		return
	}
	if b, err := os.ReadFile(path); err == nil {
		var d map[string]*deskPrint
		if json.Unmarshal(b, &d) == nil && d != nil {
			p.desk = d
		}
	}
}

func (p *presenceState) save() {
	if p.path == "" {
		return
	}
	b, _ := json.Marshal(p.desk)
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		if err = os.Rename(tmp, p.path); err != nil {
			os.Remove(tmp)
			logf("presence: couldn't save the desk benchmark: %v", err)
		}
	}
}

func (s *Server) presenceLocked() (*presenceState, func()) {
	p := &s.pres
	p.mu.Lock()
	path := ""
	if c := s.cfg.Path(); c != "" {
		path = filepath.Join(filepath.Dir(c), presenceFile)
	}
	p.load(path)
	return p, p.mu.Unlock
}

func (s *Server) userIdle() time.Duration {
	if s.opt.UserIdle == nil {
		return 0
	}
	return s.opt.UserIdle()
}

// notePhonePresence records what a phone's inbox poll says (?wifi=<dBm>&ap=<bssid>&screen=0|1). Polls without
// presence (older apps) are ignored.
func (s *Server) notePhonePresence(id string, r *http.Request) {
	q := r.URL.Query()
	if !q.Has("screen") {
		return
	}
	ph := phoneReading{Screen: q.Get("screen") == "1", AP: q.Get("ap"), At: s.now()}
	if v, err := strconv.Atoi(q.Get("wifi")); err == nil && v < 0 && v > -127 {
		ph.Wifi, ph.Dbm = true, float64(v)
	}
	p, unlock := s.presenceLocked()
	p.inbox[id] = ph
	unlock()
}

// probe asks phone id for n Wi-Fi samples (one a second) and a Bluetooth check, and waits for the answer.
func (s *Server) probe(ctx context.Context, id string, n int, wait time.Duration) (probeReport, bool) {
	pid := config.RandomHex(8)
	ch := make(chan probeReport, 1)
	p, unlock := s.presenceLocked()
	p.probes[pid] = ch
	unlock()
	defer func() {
		p, unlock := s.presenceLocked()
		delete(p.probes, pid)
		unlock()
	}()
	cfg := s.cfg.Get()
	ble := s.bleOf(ctx, id, time.Duration(n+1)*time.Second)
	s.sendFor(s.newMsg(MsgPresenceProbe, id, map[string]any{"id": pid, "pc": cfg.ID, "pcName": cfg.Name, "samples": n}), wait)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-ch:
		r.ble = <-ble
		return r, true
	case <-t.C:
	case <-ctx.Done():
	}
	return probeReport{}, false
}

// bleOf listens to BLE advertisements for d, in the background, and sends the median RSSI of those from phone
// id's Bluetooth address (nil: no address known, none heard, or no BLE radio). docs/PRESENCE.md 1.
func (s *Server) bleOf(ctx context.Context, id string, d time.Duration) <-chan *float64 {
	out := make(chan *float64, 1)
	key := ""
	for _, dev := range s.cfg.Get().Devices {
		if dev.ID == id {
			key = platform.BTAddrKey(dev.BtAddr)
		}
	}
	if key == "" || s.opt.BLERSSI == nil {
		out <- nil
		return out
	}
	go func() {
		r, err := s.opt.BLERSSI(ctx, d)
		if m, ok := platform.RSSIMedian(r[key]); err == nil && ok {
			v := float64(m)
			out <- &v
			return
		}
		out <- nil
	}()
	return out
}

// postPresenceReport: POST /api/presence/report (a paired phone) → the answer to a probe.
func (s *Server) postPresenceReport(w http.ResponseWriter, r *http.Request) {
	var in probeReport
	if !decode(w, r, &in) {
		return
	}
	p, unlock := s.presenceLocked()
	ch := p.probes[in.ID]
	unlock()
	if in.BT == nil || !*in.BT {
		logf("presence: probe %s: %s", clip(in.ID, 40), in.btText())
	}
	if ch == nil {
		writeErr(w, http.StatusNotFound, "no such probe (it timed out)")
		return
	}
	select {
	case ch <- in:
	default:
	}
	ok(w)
}

// calibrate records the benchmark: the island asks the user to put their phone next to the PC, every paired phone
// measures, and each that answers gets its own benchmark.
func (s *Server) calibrate(ctx context.Context) (map[string]any, error) {
	p, unlock := s.presenceLocked()
	if p.calibrating {
		unlock()
		return nil, errors.New("already measuring")
	}
	p.calibrating = true
	unlock()
	defer func() {
		p, unlock := s.presenceLocked()
		p.calibrating = false
		unlock()
	}()
	phones := s.phones()
	if len(phones) == 0 {
		return nil, errors.New("no paired phone")
	}
	now := s.now()
	s.ShowCard(platform.IslandCard{ID: presenceCardID, Kind: "alert", Icon: "phone", Title: "Put your phone next to your PC",
		Text: "Measuring its Wi-Fi and Bluetooth for about 20 seconds. Keep it there.", Sticky: true,
		Until: now.Add(presenceCalWait + 5*time.Second), Ends: now.Add(presenceCalSamples * time.Second)}, nil)
	type res struct {
		id, name string
		r        probeReport
		ok       bool
	}
	out := make(chan res, len(phones))
	for _, d := range phones {
		go func() {
			r, ok := s.probe(ctx, d.ID, presenceCalSamples, presenceCalWait)
			out <- res{d.ID, d.Name, r, ok}
		}()
	}
	saved := map[string]any{}
	var lines, offWifi []string
	for range phones {
		x := <-out
		if !x.ok {
			continue
		}
		d := newDeskPrint(x.r, s.now())
		if d == nil {
			offWifi = append(offWifi, x.name)
			continue
		}
		p, unlock := s.presenceLocked()
		p.desk[x.id] = d
		p.save()
		unlock()
		saved[x.id] = map[string]any{"name": x.name, "dbm": math.Round(d.Mean*10) / 10, "band": math.Round(d.tolerance()*10) / 10,
			"min": d.Min, "max": d.Max, "bluetooth": d.BT, "samples": d.N}
		line := fmt.Sprintf("%s: %.0f dBm ±%.0f · %s", x.name, d.Mean, d.tolerance(), x.r.btText())
		if d.BLE != nil {
			saved[x.id].(map[string]any)["ble"] = *d.BLE
			line += fmt.Sprintf(" · BLE %.0f dBm", *d.BLE)
		}
		lines = append(lines, line)
	}
	card := platform.IslandCard{ID: presenceCardID, Kind: "info", Icon: "phone", Until: s.now().Add(10 * time.Second)}
	if len(saved) == 0 {
		card.Title, card.Accent = "Couldn't measure your phone", "warn"
		card.Text = "It didn't answer. Is Orbithread running on it? Try again."
		if len(offWifi) > 0 {
			card.Text = offWifi[0] + " isn't on Wi-Fi. Connect it to your home Wi-Fi and try again."
		}
		s.ShowCard(card, nil)
		return nil, errors.New(card.Text)
	}
	card.Title, card.Text = "Desk benchmark saved", lines[0]
	s.ShowCard(card, nil)
	logf("presence: desk benchmark saved: %v", lines)
	return saved, nil
}

// presence decides whether the user is at one of their computers now, and at which (activeComputer): another computer
// with more recent input settles it (≤ computersWait), else this one decides (presenceHere).
func (s *Server) presence(ctx context.Context) Presence {
	a, unsure := s.lastUsedWithin(ctx, computersFresh)
	if a != nil && !a.Here {
		p, unlock := s.presenceLocked()
		calibrated := len(p.desk) > 0
		unlock()
		return decideElsewhere(*a, s.userIdle(), calibrated)
	}
	out := s.presenceHere(ctx)
	desk := &s.computers().desk
	switch {
	case !out.AtPC:
		if desk.Swap(0) != 0 { // the phone left since: a may be this computer only because it lay here
			a, unsure = s.lastUsedWithin(ctx, computersFresh)
		}
	case out.IdleSec >= int(presenceIdleOnly/time.Second): // the phone alone tells it: messages show here too (lastUsedWithin)
		desk.Store(time.Now().UnixNano())
		a, unsure = s.selfInUse(), nil
	}
	out.ActiveComputer, out.unsure = a, unsure
	return out
}

// decideElsewhere is presence while another computer (a) is the one in use (docs/PRESENCE.md 5); idle is this one's.
func decideElsewhere(a ActiveComputer, idle time.Duration, calibrated bool) Presence {
	return Presence{AtPC: true, Confident: true, IdleSec: int(idle / time.Second), Calibrated: calibrated, ActiveComputer: &a,
		Reason: fmt.Sprintf("Using their %s %q (last input %s ago), not this computer.", computerWord(a.Kind), a.Name,
			idleWords(time.Duration(a.IdleSec)*time.Second))}
}

// hereWords is decidePresence's reason on a computer that isn't a PC: a laptop is called a laptop.
func hereWords(reason, kind string) string {
	if w := computerWord(kind); w != "PC" {
		return strings.ReplaceAll(reason, "PC", w)
	}
	return reason
}

// idleWords is an idle time as a reason says it.
func idleWords(idle time.Duration) string {
	if idle < time.Minute {
		return idle.Round(time.Second).String()
	}
	return idle.Round(time.Minute).String()
}

// presenceHere decides whether the user is at this computer now, whatever the others say. While idle it probes the
// benchmarked phone (≤ 10 s).
func (s *Server) presenceHere(ctx context.Context) Presence {
	idle := s.userIdle()
	if idle < presenceTyping {
		out := decidePresence(idle, nil, nil, s.now())
		out.Reason = hereWords(out.Reason, s.cfg.Get().Kind)
		return out
	}
	p, unlock := s.presenceLocked()
	var id string
	var desk *deskPrint
	for k, d := range p.desk {
		if desk == nil || d.At.After(desk.At) {
			id, desk = k, d
		}
	}
	var last *phoneReading
	if id == "" { // no benchmark: the freshest inbox poll still tells "off Wi-Fi"
		for k, v := range p.inbox {
			if last == nil || v.At.After(last.At) {
				id, last = k, &v
			}
		}
	} else if v, ok := p.inbox[id]; ok {
		last = &v
	}
	if desk != nil {
		d := *desk
		desk = &d
	}
	unlock()
	var ph *phoneReading
	if desk != nil {
		if r, ok := s.probe(ctx, id, presenceProbeSample, presenceProbeWait); ok {
			x := r.reading(s.now())
			ph = &x
		}
	}
	if ph == nil && last != nil && s.now().Sub(last.At) <= presenceFresh {
		ph = last
	}
	out := decidePresence(idle, ph, desk, s.now())
	out.Reason = hereWords(out.Reason, s.cfg.Get().Kind)
	if out.Phone != nil && s.reg != nil {
		if d, ok := s.reg.Device(id); ok {
			out.Phone.Name = d.Name
		}
	}
	return out
}

// decidePresence is the rule (docs/PRESENCE.md 2); ph and desk may be nil.
func decidePresence(idle time.Duration, ph *phoneReading, desk *deskPrint, now time.Time) Presence {
	out := Presence{IdleSec: int(idle / time.Second), Calibrated: desk != nil}
	idleText := idleWords(idle)
	if ph != nil {
		out.Phone = &PresencePhone{AgeSec: int(now.Sub(ph.At) / time.Second), Wifi: ph.Wifi, Dbm: math.Round(ph.Dbm*10) / 10,
			BT: ph.BT, BLE: ph.BLE, ScreenOn: ph.Screen, Probed: ph.Probe}
		if desk != nil {
			m := math.Round(desk.Mean*10) / 10
			out.Phone.DeskDbm, out.Phone.DeskTol, out.Phone.DeskBLE = &m, math.Round(desk.tolerance()*10)/10, desk.BLE
		}
	}
	away := func(why string) Presence {
		out.Confident = true
		out.Reason = fmt.Sprintf("%s; no keyboard or mouse input for %s.", why, idleText)
		return out
	}
	switch {
	case idle < presenceTyping:
		out.AtPC, out.Confident = true, true
		out.Reason = fmt.Sprintf("Using this PC (last input %s ago).", idleText)
		return out
	case ph != nil && !ph.Wifi:
		return away("Phone is off Wi-Fi (left home?)")
	case ph == nil || desk == nil:
		why := "the phone didn't answer"
		if desk == nil {
			why = "no desk benchmark yet (calibrate: \"Put your phone next to your PC\")"
		}
		out.AtPC = idle < presenceIdleOnly
		if out.AtPC {
			out.Reason = fmt.Sprintf("No input for %s; %s, so going by the PC only.", idleText, why)
		} else {
			out.Reason = fmt.Sprintf("No keyboard or mouse input for %s (%s).", idleText, why)
		}
		return out
	case desk.AP != "" && ph.AP != "" && ph.AP != desk.AP:
		return away("Phone is on another Wi-Fi access point than at the desk")
	case desk.BT && ph.BT != nil && !*ph.BT:
		return away("Phone can't reach this PC over Bluetooth (it could at the desk)")
	case desk.BLE != nil && ph.BLE != nil && *ph.BLE < *desk.BLE-presenceBLETol:
		return away(fmt.Sprintf("Phone's Bluetooth signal %.0f dBm is %.0f dB weaker than next to the PC (%.0f dBm)",
			*ph.BLE, *desk.BLE-*ph.BLE, *desk.BLE))
	}
	if diff := ph.Dbm - desk.Mean; math.Abs(diff) > desk.tolerance() {
		dir := "weaker"
		if diff > 0 {
			dir = "stronger"
		}
		return away(fmt.Sprintf("Phone signal %.0f dBm is %.0f dB %s than next to the PC (%.0f ±%.0f dBm)",
			ph.Dbm, math.Abs(diff), dir, desk.Mean, desk.tolerance()))
	}
	if idle > presenceDeskMax {
		out.Reason = fmt.Sprintf("Phone is next to the PC (%.0f dBm) but no input for %s: probably left on the desk.", ph.Dbm, idleText)
		return out
	}
	out.AtPC, out.Confident = true, true
	out.Reason = fmt.Sprintf("Phone signal %.0f dBm matches the desk (%.0f ±%.0f dBm); no input for %s.", ph.Dbm, desk.Mean, desk.tolerance(), idleText)
	return out
}

// Presence calls of the AI agents a minute: while the PC is idle each one asks the phone to measure for up to
// 10 s, and a calibration puts a card in front of the user.
const (
	linkRatePresence  = 12
	linkRateCalibrate = 3
)

// linkPresence: GET /api/x/v1/presence → Presence (≤ 10 s while the PC is idle: the phone is asked).
func (s *Server) linkPresence(w http.ResponseWriter, r *http.Request) {
	if !s.linkRate(w, r, "presence", linkRatePresence) {
		return
	}
	writeJSON(w, http.StatusOK, s.presence(r.Context()))
}

// calibrateHTTP: POST /api/presence/calibrate (local), POST /api/x/v1/presence/calibrate → {saved} after ≤ 45 s.
func (s *Server) calibrateHTTP(w http.ResponseWriter, r *http.Request) {
	longTransfer(w) // up to presenceCalWait: past the listener's 30 s write timeout (the caller got EOF)
	saved, err := s.calibrate(r.Context())
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": saved})
}

// getPresence: GET /api/presence (local) → Presence and the benchmarks.
func (s *Server) getPresence(w http.ResponseWriter, r *http.Request) {
	pr := s.presence(r.Context())
	p, unlock := s.presenceLocked()
	desk := map[string]deskPrint{}
	for k, d := range p.desk {
		desk[k] = *d
	}
	unlock()
	writeJSON(w, http.StatusOK, map[string]any{"presence": pr, "desk": desk})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/x/v1/presence", s.linkAuth(s.linkPresence)) // Orbit's MCP server (agentlink.go)
		s.mux.Handle("POST /api/x/v1/presence/calibrate", s.linkAuth(func(w http.ResponseWriter, r *http.Request) {
			if s.linkRate(w, r, "calibrate", linkRateCalibrate) {
				s.calibrateHTTP(w, r)
			}
		}))
		s.mux.Handle("GET /api/presence", s.localOnly(s.getPresence))
		s.mux.Handle("POST /api/presence/calibrate", s.localOnly(s.calibrateHTTP))
		s.mux.Handle("POST /api/presence/report", s.dev("", s.postPresenceReport))
	})
}

// clip cuts s to at most n runes (log lines carry text the phone sent).
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
