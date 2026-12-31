// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/codingmode/meter"
	"orbit/internal/model"
	"orbit/internal/platform"
)

func TestCodingMeter(t *testing.T) {
	ce := newCodingEnv(t)
	ce.featureOn(t)
	var mu sync.Mutex
	var got []meter.Settings
	watts, fail := 200.0, error(nil)
	defer func(f func(context.Context, meter.Settings) (meter.Reading, error)) { meterRead = f }(meterRead)
	meterRead = func(_ context.Context, s meter.Settings) (meter.Reading, error) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
		if fail != nil {
			return meter.Reading{}, fail
		}
		return meter.Reading{Watts: watts}, nil
	}
	status := func() *model.CodingStatus { return ce.srv.codingStatus() }

	// no plug, and this computer doesn't report what it draws: nothing read, nothing shown
	defer func(f func() (float64, error)) { ownWatts = f }(ownWatts)
	ownWatts = func() (float64, error) { return 0, platform.ErrNoWatts }
	ce.srv.meterStep(context.Background())
	if len(got) != 0 || status().Watts != nil || status().Currency != "" {
		t.Fatalf("meter off: %d reads, %+v", len(got), status())
	}

	key := "0123456789abcdef"
	w := ce.req("PUT", "/api/coding", local, testKey, `{"meter":{"enabled":true,"source":"tuya-local","tuya":{"deviceId":"dev1","localKey":"`+key+`","ip":"10.0.0.9","version":"3.4"}}}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), key) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if ce.cfg.Get().CodingMode.Meter.Tuya.LocalKey != key {
		t.Fatal("key not saved")
	}
	v := ce.view(t)
	if v.Config.Meter.Tuya.LocalKey != "" || !v.Meter.HasKey || v.Config.Meter.Tuya.DeviceID != "dev1" {
		t.Errorf("GET: %+v %+v", v.Config.Meter.Tuya, v.Meter)
	}
	// the dashboard sends the whole tuya object back with an empty key: the key stays
	if w := ce.req("PUT", "/api/coding", local, testKey, `{"meter":{"tuya":{"deviceId":"dev2","localKey":"","ip":"10.0.0.9","version":"3.4"}}}`); w.Code != 200 ||
		ce.cfg.Get().CodingMode.Meter.Tuya.LocalKey != key || ce.cfg.Get().CodingMode.Meter.Tuya.DeviceID != "dev2" {
		t.Errorf("put empty key: %d %+v", w.Code, ce.cfg.Get().CodingMode.Meter.Tuya)
	}

	// readings every 30 s: 1 h at 200 W outside the cheap hours (12:00 is inside 09–17: move to 18:00)
	ce.advance(6 * time.Hour)
	for range 121 {
		ce.srv.meterStep(context.Background())
		ce.advance(30 * time.Second)
	}
	ce.advance(-30 * time.Second)
	if len(got) != 121 || got[0].LocalKey != key || got[0].IP != "10.0.0.9" || got[0].Version != "3.4" {
		t.Fatalf("reads %d %+v", len(got), got[0])
	}
	st := status()
	if st.Watts == nil || *st.Watts != 200 || st.CostToday == nil || abs(*st.CostToday-0.2*15) > 1e-6 || st.Currency != "INR" {
		t.Errorf("status %+v", st)
	}
	v = ce.view(t)
	if abs(v.Meter.KWhToday-0.2) > 1e-6 || v.Meter.LastReading == "" || v.Meter.Error != "" || v.Meter.Watts == nil {
		t.Errorf("view meter %+v", v.Meter)
	}
	// not due yet: no read
	ce.srv.meterStep(context.Background())
	if len(got) != 121 {
		t.Errorf("read before it was due: %d", len(got))
	}

	// the plug fails: an error, backoff, the reading goes stale after 2 minutes
	mu.Lock()
	fail = errors.New("can't reach the plug at 10.0.0.9:6668")
	mu.Unlock()
	ce.advance(30 * time.Second)
	ce.srv.meterStep(context.Background())
	ce.advance(30 * time.Second)
	ce.srv.meterStep(context.Background()) // waits 30 s after the first failure… this is it
	ce.advance(30 * time.Second)
	ce.srv.meterStep(context.Background()) // …then 1 min: not yet
	if n := len(got); n != 123 {
		t.Errorf("backoff: %d reads", n)
	}
	ce.advance(time.Minute)
	if st := status(); st.Watts != nil || st.CostToday != nil {
		t.Errorf("stale reading shown: %+v", st)
	}
	if v := ce.view(t); !strings.Contains(v.Meter.Error, "can't reach") || v.Meter.Watts != nil || v.Meter.KWhToday == 0 {
		t.Errorf("error view %+v", v.Meter)
	}

	// the totals are saved and read back after a restart
	ms := ce.srv.meter()
	ms.mu.Lock()
	ce.srv.meterSaveLocked(ms, ce.srv.opt.Now())
	ms.mu.Unlock()
	b, err := os.ReadFile(ce.srv.meterPath())
	if err != nil || strings.Contains(string(b), key) {
		t.Fatalf("saved: %v %s", err, b)
	}
	var e meter.Energy
	if json.Unmarshal(b, &e) != nil || abs(e.NormalKWh-0.2) > 1e-6 {
		t.Errorf("file %s", b)
	}
	if filepath.Base(ce.srv.meterPath()) != "coding-meter.json" {
		t.Error(ce.srv.meterPath())
	}

	// a fixed number of watts
	mu.Lock()
	fail = nil
	mu.Unlock()
	ce.req("PUT", "/api/coding", local, testKey, `{"meter":{"source":"manual-watts","manualWatts":90}}`)
	n := len(got)
	ce.srv.meterStep(context.Background())
	if st := status(); len(got) != n || st.Watts == nil || *st.Watts != 90 {
		t.Errorf("manual: %d reads, %+v", len(got)-n, st)
	}
}

func TestOwnMeter(t *testing.T) {
	ce := newCodingEnv(t)
	ce.featureOn(t)
	defer func(f func() (float64, error)) { ownWatts = f }(ownWatts)
	ownWatts = func() (float64, error) { return 35, nil }
	for range 121 {
		ce.srv.meterStep(context.Background())
		ce.advance(30 * time.Second)
	}
	if v := ce.view(t).Meter; v.Source != "computer" || v.Watts == nil || *v.Watts != 35 || abs(v.KWhToday-0.035) > 1e-6 {
		t.Errorf("%+v", v)
	}
}

func TestCodingMeterTest(t *testing.T) {
	ce := newCodingEnv(t)
	ce.featureOn(t)
	defer func(f func(context.Context, meter.Settings) (meter.Reading, error)) { meterRead = f }(meterRead)
	var last meter.Settings
	meterRead = func(_ context.Context, s meter.Settings) (meter.Reading, error) {
		last = s
		if s.IP == "10.0.0.66" {
			return meter.Reading{}, errors.New("can't reach the plug at 10.0.0.66:6668")
		}
		v := 230.5
		return meter.Reading{Watts: 87.5, Volts: &v}, nil
	}
	ce.req("PUT", "/api/coding", local, testKey, `{"meter":{"tuya":{"deviceId":"dev1","localKey":"0123456789abcdef","ip":"10.0.0.9","version":"3.3"}}}`)

	if w := ce.req("POST", "/api/coding/meter/test", local, testKey, `{}`); w.Code != 400 {
		t.Errorf("no source: %d %s", w.Code, w.Body)
	}
	w := ce.req("POST", "/api/coding/meter/test", local, testKey, `{"source":"tuya-local","tuya":{"deviceId":"dev1","localKey":"","ip":"10.0.0.9","version":"3.4"}}`)
	var out struct {
		Watts float64  `json:"watts"`
		Volts *float64 `json:"volts"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Watts != 87.5 || out.Volts == nil || last.LocalKey != "0123456789abcdef" || last.Version != "3.4" {
		t.Errorf("test: %d %s %+v", w.Code, w.Body, last)
	}
	if w := ce.req("POST", "/api/coding/meter/test", local, testKey, `{"source":"tuya-local","tuya":{"ip":"10.0.0.66"}}`); w.Code != 502 || !strings.Contains(errorOf(t, w), "can't reach") {
		t.Errorf("unreachable: %d %s", w.Code, w.Body)
	}
	if w := ce.req("POST", "/api/coding/meter/test", local, testKey, `{"source":"tuya-local","tuya":{"localKey":"short"}}`); w.Code != 400 || !strings.Contains(errorOf(t, w), "16 characters") {
		t.Errorf("short key: %d %s", w.Code, w.Body)
	}
	if w := ce.req("POST", "/api/coding/meter/test", local, testKey, `{"source":"manual-watts","manualWatts":75}`); w.Code != 200 || !strings.Contains(w.Body.String(), "75") {
		t.Errorf("manual: %d %s", w.Code, w.Body)
	}
	// saved settings are untouched by a test
	if c := ce.cfg.Get().CodingMode.Meter; c.Tuya.Version != "3.3" || c.Source != "none" {
		t.Errorf("test saved settings: %+v", c)
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
