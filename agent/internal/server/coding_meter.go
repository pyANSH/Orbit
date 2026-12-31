// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"orbit/internal/codingmode"
	"orbit/internal/codingmode/meter"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Coding mode's power meter (phase 2): while the feature and codingMode.meter are on, the plug is read every
// meterEvery (a Tuya plug over the home network, or a fixed number of watts), the day's energy is counted (cheap
// hours apart, coding-meter.json keeps it across restarts) and Status.codingMode carries the watts and today's cost.
// The plug's local key stays in config.json; GET /api/coding never sends it back (hasKey says one is saved).

var (
	meterRead    = meter.Read // tests replace it
	ownWatts     = platform.SystemWatts
	meterEvery   = 30 * time.Second
	meterTimeout = 5 * time.Second
)

const (
	meterFresh     = 2 * time.Minute // older readings aren't shown
	meterSaveEvery = 2 * time.Minute
	meterMaxWait   = 5 * time.Minute // the longest wait between tries while the plug fails
)

type meterSrv struct {
	mu     sync.Mutex
	loaded bool
	energy meter.Energy
	cur    codingmode.Meter // the settings the last read used: a change reads at once
	watts  float64
	at     time.Time // the last good reading (zero: none yet)
	err    string
	fails  int
	next   time.Time
	saved  time.Time
}

var meterOf sync.Map // *Server → *meterSrv

func (s *Server) meter() *meterSrv {
	v, _ := meterOf.LoadOrStore(s, &meterSrv{})
	ms := v.(*meterSrv)
	ms.mu.Lock()
	if !ms.loaded {
		ms.loaded = true
		ms.energy = meter.Load(s.meterPath())
	}
	ms.mu.Unlock()
	return ms
}

func (s *Server) meterPath() string {
	if s.opt.Demo {
		return ""
	}
	return s.codingFile(platform.DataDir(), "coding-meter.json")
}

// meterSaveLocked writes today's totals (ms.mu held).
func (s *Server) meterSaveLocked(ms *meterSrv, now time.Time) {
	path := s.meterPath()
	if path == "" {
		return
	}
	if b, err := json.Marshal(ms.energy); err == nil && config.WriteAtomic(path, b) == nil {
		ms.saved = now
	}
}

// watchMeter runs meterStep until ctx ends (Server.Start, not in demo).
func (s *Server) watchMeter(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		s.meterStep(ctx)
		select {
		case <-ctx.Done():
			ms := s.meter()
			ms.mu.Lock()
			s.meterSaveLocked(ms, s.opt.Now())
			ms.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

func meterSettings(m codingmode.Meter) meter.Settings {
	return meter.Settings{DeviceID: m.Tuya.DeviceID, LocalKey: m.Tuya.LocalKey, IP: m.Tuya.IP, Version: m.Tuya.Version}
}

// meterBackoff is the wait after fails failed reads in a row: 30 s, 1 min, 2 min, then 5 min.
func meterBackoff(fails int) time.Duration {
	d := meterEvery
	for i := 1; i < fails && d < meterMaxWait; i++ {
		d *= 2
	}
	return min(d, meterMaxWait)
}

// meterSource is the plug or number the user set up, else this computer's own reading.
func meterSource(m codingmode.Meter) string {
	if m.Enabled && (m.Source == codingmode.SourceTuyaLocal || m.Source == codingmode.SourceManual) {
		return m.Source
	}
	return codingmode.SourceComputer
}

// meterStep reads the meter when it is due and counts the energy.
func (s *Server) meterStep(ctx context.Context) {
	c := s.cfg.Get()
	m := c.CodingMode.Meter
	ms := s.meter()
	now := s.opt.Now()
	m.Source = meterSource(m)
	if !c.CodingOn {
		ms.mu.Lock()
		ms.err, ms.fails, ms.next = "", 0, time.Time{}
		ms.mu.Unlock()
		return
	}
	ms.mu.Lock()
	due := !now.Before(ms.next) || ms.cur != m
	if ms.cur != m {
		ms.fails = 0
	}
	ms.cur = m
	ms.mu.Unlock()
	if !due {
		return
	}
	var watts float64
	var err error
	if m.Source == codingmode.SourceManual {
		watts = m.ManualWatts
	} else if m.Source == codingmode.SourceComputer {
		if watts, err = ownWatts(); errors.Is(err, platform.ErrNoWatts) { // a desktop, or Windows on its charger
			ms.mu.Lock()
			ms.err, ms.fails, ms.next = "", 0, now.Add(meterEvery)
			ms.mu.Unlock()
			return
		}
	} else {
		rctx, cancel := context.WithTimeout(ctx, meterTimeout)
		var r meter.Reading
		r, err = meterRead(rctx, meterSettings(m))
		cancel()
		watts = r.Watts
	}
	now = s.opt.Now()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if err != nil {
		ms.fails++
		ms.err = err.Error()
		ms.next = now.Add(meterBackoff(ms.fails))
		if ms.fails == 1 || ms.fails%20 == 0 {
			logf("coding mode: power meter: %v (%d in a row)", err, ms.fails) // the errors never hold the key
		}
		return
	}
	ms.fails, ms.err = 0, ""
	ms.energy.AddState(now, watts, c.CodingMode.Schedule.CheapWindows, s.meterState())
	ms.watts, ms.at = watts, now
	ms.next = now.Add(meterEvery)
	if now.Sub(ms.saved) >= meterSaveEvery {
		s.meterSaveLocked(ms, now)
	}
}

// meterView is "meter" in GET /api/coding.
type meterView struct {
	Watts       *float64 `json:"watts,omitempty"` // only a reading under 2 minutes old
	KWhToday    float64  `json:"kwhToday"`
	CheapKWh    float64  `json:"cheapKWhToday"`
	CostToday   float64  `json:"costToday"`
	Currency    string   `json:"currency"`
	LastReading string   `json:"lastReading,omitempty"` // RFC 3339
	Error       string   `json:"error,omitempty"`       // the last read failed
	Source      string   `json:"source"`                // computer | tuya-local | manual-watts: where the watts come from
	HasKey      bool     `json:"hasKey"`                // a local key is saved (config.meter.tuya.localKey comes back empty)
}

func (s *Server) meterViewNow(m codingmode.Meter) meterView {
	ms := s.meter()
	now := s.opt.Now()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	cheap, normal := ms.energy.Today(now)
	v := meterView{KWhToday: cheap + normal, CheapKWh: cheap, CostToday: meter.Cost(cheap, normal, m), Currency: m.Currency,
		Error: ms.err, Source: meterSource(m), HasKey: m.Tuya.LocalKey != ""}
	if !ms.at.IsZero() {
		v.LastReading = ms.at.UTC().Format(time.RFC3339)
		if now.Sub(ms.at) < meterFresh {
			w := ms.watts
			v.Watts = &w
		}
	}
	if v.Source == codingmode.SourceComputer {
		v.Error = ""
	}
	return v
}

// meterNow is the fresh watts and today's cost for Status.codingMode (ok false: no reading under 2 minutes old).
func (s *Server) meterNow(m codingmode.Meter) (watts, cost float64, ok bool) {
	v := s.meterViewNow(m)
	if v.Watts == nil {
		return 0, 0, false
	}
	return *v.Watts, v.CostToday, true
}

// codingMeterTest: POST /api/coding/meter/test (dashboard) with the meter settings to try (any left out, and an
// empty local key, are the saved ones) → {"watts", "volts"?, "amps"?} or an error that says what's wrong.
func (s *Server) codingMeterTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in struct {
		Source      *string  `json:"source"`
		ManualWatts *float64 `json:"manualWatts"`
		Tuya        *struct {
			DeviceID *string `json:"deviceId"`
			LocalKey *string `json:"localKey"`
			IP       *string `json:"ip"`
			Version  *string `json:"version"`
		} `json:"tuya"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	m := s.cfg.Get().CodingMode.Meter
	if in.Source != nil {
		m.Source = *in.Source
	}
	if in.ManualWatts != nil {
		m.ManualWatts = *in.ManualWatts
	}
	if t := in.Tuya; t != nil {
		for _, f := range []struct {
			v   *string
			dst *string
		}{{t.DeviceID, &m.Tuya.DeviceID}, {t.IP, &m.Tuya.IP}, {t.Version, &m.Tuya.Version}} {
			if f.v != nil {
				*f.dst = *f.v
			}
		}
		if t.LocalKey != nil && *t.LocalKey != "" {
			m.Tuya.LocalKey = *t.LocalKey
		}
	}
	vc := codingmode.Defaults()
	vc.Meter = m
	vc, _ = codingmode.Validate(vc)
	m = vc.Meter
	switch m.Source {
	case codingmode.SourceManual:
		writeJSON(w, http.StatusOK, map[string]any{"watts": m.ManualWatts})
		return
	case codingmode.SourceTuyaLocal:
	default:
		writeErr(w, http.StatusBadRequest, "choose where the watts come from first")
		return
	}
	set := meterSettings(m)
	if err := set.Check(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), meterTimeout)
	defer cancel()
	rd, err := meterRead(ctx, set)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	out := map[string]any{"watts": rd.Watts}
	if rd.Volts != nil {
		out["volts"] = *rd.Volts
	}
	if rd.Amps != nil {
		out["amps"] = *rd.Amps
	}
	writeJSON(w, http.StatusOK, out)
}

// meterState is Coding mode on (and not a test) and nobody at the PC, for the savings history.
func (s *Server) meterState() meter.State {
	cs := s.coding()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return meter.State{On: cs.dec.On && cs.dec.Source != "test", Away: cs.away}
}

// meterBaselineDays is how far back the measured baseline looks.
const meterBaselineDays = 14

// meterHistory is GET /api/coding/meter/history: the PC's energy over the last 30 days and 24 hours, with the
// estimated saving from Coding mode (meter.Savings). baselineSource: "set" (meter.baselineWatts), "measured" (idle
// hours without Coding mode, idleHours of them) or "" (not enough yet: savings are 0).
type meterHistory struct {
	Currency       string           `json:"currency"`
	BaselineWatts  float64          `json:"baselineWatts"`
	BaselineSource string           `json:"baselineSource"`
	IdleHours      float64          `json:"idleHours"`
	Days           []meter.DaySum   `json:"days"`
	Hours          []meter.HourSum  `json:"hours"`
	OnWatts        float64          `json:"onWatts"`            // average watts while Coding mode was on, last 30 days (0: never on)
	Month          meterHistoryPart `json:"month"`              // this calendar month so far
	ProjectedSaved float64          `json:"projectedSavedCost"` // the month's saving at the last 7 days' pace
}

type meterHistoryPart struct {
	KWh       float64 `json:"kwh"`
	Cost      float64 `json:"cost"`
	SavedKWh  float64 `json:"savedKWh"`
	SavedCost float64 `json:"savedCost"`
}

func (s *Server) meterHistoryNow() meterHistory {
	m := s.cfg.Get().CodingMode.Meter
	ms := s.meter()
	now := s.opt.Now()
	ms.mu.Lock()
	e := ms.energy
	e.Hours = append([]meter.Hour(nil), e.Hours...)
	ms.mu.Unlock()
	out := meterHistory{Currency: m.Currency}
	bw, idle, ok := e.Baseline(now, meterBaselineDays)
	out.IdleHours = idle
	switch {
	case m.BaselineWatts > 0:
		out.BaselineWatts, out.BaselineSource = m.BaselineWatts, "set"
	case ok:
		out.BaselineWatts, out.BaselineSource = bw, "measured"
	}
	out.Days = e.Days(now, 30, m, out.BaselineWatts)
	out.Hours = e.LastHours(now, 24, out.BaselineWatts)
	var onH, onKWh, week float64
	month := now.Format("2006-01")
	for i, d := range out.Days {
		onH += d.OnH
		onKWh += d.OnKWh
		if i >= len(out.Days)-7 {
			week += d.SavedCost
		}
		if d.Day[:7] == month {
			out.Month.KWh += d.KWh
			out.Month.Cost += d.Cost
			out.Month.SavedKWh += d.SavedKWh
			out.Month.SavedCost += d.SavedCost
		}
	}
	if onH > 0 {
		out.OnWatts = onKWh * 1000 / onH
	}
	y, mo, _ := now.Date()
	daysIn := time.Date(y, mo+1, 0, 12, 0, 0, 0, now.Location()).Day()
	out.ProjectedSaved = week / 7 * float64(daysIn)
	return out
}

func (s *Server) codingMeterHistory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.meterHistoryNow())
}
