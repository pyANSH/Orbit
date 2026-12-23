// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/home/tuya"
)

// Polling: devices on the home network every 30 s; cloud-only devices every 5 min; the cloud sensors (one batched
// request for all of them) every SensorEvery while a routine needs them or one is armed. The Tuya cloud counts
// requests, so it is asked as little as that allows.
const (
	localEvery   = 30 * time.Second
	cloudEvery   = 5 * time.Minute
	SensorEvery  = 20 * time.Second
	exchangeWait = 6 * time.Second
	// InverterEvery is how often a cloud-only inverter is read; InverterFast while a routine waits for a power cut.
	InverterEvery = time.Minute
	InverterFast  = 15 * time.Second
)

// DeviceState is a device's last known state.
type DeviceState struct {
	ID         string         `json:"id"`
	Online     bool           `json:"online"`
	On         *bool          `json:"on,omitempty"`
	Brightness *int           `json:"brightness,omitempty"` // 0–100
	Temp       *int           `json:"temp,omitempty"`       // colour temperature 0 (warm) – 100 (cool)
	Color      *HSV           `json:"color,omitempty"`
	Mode       string         `json:"mode,omitempty"`  // white | colour | scene | … (lights), the device's own words otherwise
	Light      *LightCaps     `json:"light,omitempty"` // a light: white and/or colour, warmth (light.go)
	Power      *float64       `json:"power,omitempty"`
	Sensor     string         `json:"sensor,omitempty"` // motion | still | open | closed | alarm | normal
	Battery    *int           `json:"battery,omitempty"`
	Values     map[string]any `json:"values,omitempty"`   // every data point by code (or number when the code isn't known)
	Position   *int           `json:"position,omitempty"` // a cover: 0 closed – 100 open
	Locked     *bool          `json:"locked,omitempty"`   // a lock
	Target     *float64       `json:"target,omitempty"`   // a thermostat's target temperature
	Current    *float64       `json:"current,omitempty"`  // the temperature it reads
	Text       string         `json:"text,omitempty"`     // a reading in words ("21.5 °C", "Heating"), for read-only kinds
	Inverter   *Inverter      `json:"inverter,omitempty"` // an inverter or UPS (inverter.go)
	Via        string         `json:"via,omitempty"`      // local | cloud
	At         time.Time      `json:"at"`
	Error      string         `json:"error,omitempty"`
}

// HSV is a colour: hue 0–360, saturation and value 0–100.
type HSV struct {
	H int `json:"h"`
	S int `json:"s"`
	V int `json:"v"`
}

// Command is what to change on a device; nil fields stay as they are.
type Command struct {
	On         *bool          `json:"on,omitempty"`
	Toggle     bool           `json:"toggle,omitempty"`
	Brightness *int           `json:"brightness,omitempty"`
	Temp       *int           `json:"temp,omitempty"`
	Color      *HSV           `json:"color,omitempty"`
	Mode       string         `json:"mode,omitempty"`
	Values     map[string]any `json:"values,omitempty"`   // data points by code (or number)
	Position   *int           `json:"position,omitempty"` // a cover: 0 closed – 100 open
	Locked     *bool          `json:"locked,omitempty"`   // a lock: true locks, false unlocks
	Target     *float64       `json:"target,omitempty"`   // a thermostat's target temperature
}

// Empty reports whether the command changes nothing.
func (c Command) Empty() bool {
	return c.On == nil && !c.Toggle && c.Brightness == nil && c.Temp == nil && c.Color == nil && c.Mode == "" && len(c.Values) == 0 &&
		c.Position == nil && c.Locked == nil && c.Target == nil
}

// Data point codes, most likely first.
var (
	switchCodes = []string{"switch_led", "switch_1", "switch", "switch_fan", "switch_on"}
	brightCodes = []string{"bright_value_v2", "bright_value", "bright_value_1"}
	tempCodes   = []string{"temp_value_v2", "temp_value"}
	colourCodes = []string{"colour_data_v2", "colour_data"}
	powerCodes  = []string{"cur_power"}
)

func dpByCode(d Device, codes ...string) (tuya.DP, bool) {
	for _, c := range codes {
		for _, dp := range d.DPs {
			if dp.Code == c {
				return dp, true
			}
		}
	}
	return tuya.DP{}, false
}

// toRange maps 0–100 onto a data point's range.
func toRange(dp tuya.DP, pct int) int {
	lo, hi := 0.0, 1000.0
	if dp.Min != nil {
		lo = *dp.Min
	}
	if dp.Max != nil {
		hi = *dp.Max
	}
	pct = max(0, min(100, pct))
	return int(math.Round(lo + (hi-lo)*float64(pct)/100))
}

func fromRange(dp tuya.DP, v float64) int {
	lo, hi := 0.0, 1000.0
	if dp.Min != nil {
		lo = *dp.Min
	}
	if dp.Max != nil {
		hi = *dp.Max
	}
	if hi <= lo {
		return 0
	}
	return max(0, min(100, int(math.Round((v-lo)*100/(hi-lo)))))
}

// values builds the data points (by code) a command sets.
func values(d Device, st DeviceState, c Command) (map[string]any, error) {
	out := map[string]any{}
	on := c.On
	if c.Toggle {
		v := st.On == nil || !*st.On
		on = &v
	}
	if on != nil {
		dp, ok := dpByCode(d, switchCodes...)
		if !ok && len(d.DPs) > 0 {
			return nil, errors.New(d.Name + " has no on/off switch")
		}
		code := dp.Code
		if !ok {
			code = "1" // no model: data point 1 is the switch on almost every device
		}
		out[code] = *on
	}
	modeDone, err := lightValues(d, st, c, out)
	if err != nil {
		return nil, err
	}
	if c.Mode != "" && !modeDone {
		dp, ok := dpByCode(d, "work_mode", "mode", "fan_mode")
		if !ok {
			return nil, errors.New(d.Name + " has no modes")
		}
		if len(dp.Range) > 0 && !slices.Contains(dp.Range, c.Mode) {
			return nil, fmt.Errorf("%s's modes are %s", d.Name, strings.Join(dp.Range, ", "))
		}
		out[dp.Code] = c.Mode
	}
	for k, v := range c.Values {
		k = strings.TrimSpace(k)
		if k == "" || len(k) > 48 {
			return nil, errors.New("a data point name isn't valid")
		}
		switch v.(type) {
		case bool, float64, int, string:
		default:
			return nil, errors.New("data point values are true/false, numbers or text")
		}
		if s, ok := v.(string); ok && len(s) > 256 {
			return nil, errors.New("a data point value is too long")
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil, errors.New("nothing to change")
	}
	return out, nil
}

// byNumber turns code → value into number → value with the device's model (numbers pass as they are).
func byNumber(d Device, v map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(v))
	for k, x := range v {
		if _, err := strconv.Atoi(k); err == nil {
			out[k] = x
			continue
		}
		dp, ok := dpByCode(d, k)
		if !ok {
			return nil, fmt.Errorf("%s has no data point %q", d.Name, k)
		}
		out[strconv.Itoa(dp.ID)] = x
	}
	return out, nil
}

// byCode turns number → value (from the device) into code → value.
func byCode(d Device, v map[string]any) map[string]any {
	out := make(map[string]any, len(v))
	for k, x := range v {
		code := k
		if n, err := strconv.Atoi(k); err == nil {
			for _, dp := range d.DPs {
				if dp.ID == n {
					code = dp.Code
					break
				}
			}
		}
		out[code] = x
	}
	return out
}

// stateOf reads the usual things out of data points by code.
func stateOf(d Device, vals map[string]any) DeviceState {
	st := DeviceState{ID: d.ID, Online: true, Values: vals}
	for _, c := range append(switchCodes, "1") {
		if b, ok := vals[c].(bool); ok {
			st.On = &b
			break
		}
	}
	if dp, ok := dpByCode(d, brightCodes...); ok {
		if v, ok := tuya.Number(vals[dp.Code]); ok {
			p := fromRange(dp, v)
			st.Brightness = &p
		}
	}
	if dp, ok := dpByCode(d, tempCodes...); ok {
		if v, ok := tuya.Number(vals[dp.Code]); ok {
			p := fromRange(dp, v)
			st.Temp = &p
		}
	}
	for _, c := range colourCodes {
		if v, ok := vals[c]; ok {
			if hsv, ok := parseColour(colourFormat(d, c), v); ok {
				st.Color = &hsv
			}
			break
		}
	}
	if s, ok := vals["work_mode"].(string); ok {
		st.Mode = s
	} else if s, ok := vals["mode"].(string); ok {
		st.Mode = s
	}
	if st.Light = tuyaLight(d); st.Light != nil {
		if only := st.Light.onlyMode(); only != "" && st.Mode == "" {
			st.Mode = only
		}
		if st.Mode == ModeColour && st.Color != nil { // the colour LEDs' brightness is the colour's V
			st.Brightness = &st.Color.V
		}
	}
	for _, c := range powerCodes {
		if v, ok := tuya.Number(vals[c]); ok {
			w := v
			if dp, ok := dpByCode(d, c); ok && dp.Scale > 0 {
				w = v / math.Pow10(dp.Scale)
			}
			st.Power = &w
			break
		}
	}
	switch {
	case vals["pir"] != nil:
		st.Sensor = map[bool]string{true: "motion", false: "still"}[vals["pir"] == "pir"]
	case vals["doorcontact_state"] != nil:
		st.Sensor = map[bool]string{true: "open", false: "closed"}[vals["doorcontact_state"] == true]
	case vals["watersensor_state"] != nil:
		st.Sensor = map[bool]string{true: "alarm", false: "normal"}[vals["watersensor_state"] == "alarm"]
	case vals["smoke_sensor_status"] != nil:
		st.Sensor = map[bool]string{true: "alarm", false: "normal"}[vals["smoke_sensor_status"] == "alarm"]
	}
	if v, ok := tuya.Number(vals["battery_percentage"]); ok {
		b := int(v)
		st.Battery = &b
	} else if s, ok := vals["battery_state"].(string); ok {
		b := map[string]int{"low": 10, "middle": 50, "high": 100}[s]
		st.Battery = &b
	}
	if IsInverter(d) {
		inv := inverterOf(d, vals)
		st.Inverter, st.Battery = inv, inv.Battery
		if inv.LoadW != nil {
			st.Power = inv.LoadW
		}
	}
	return st
}

func (m *Manager) devLock(id string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.devMu[id]
	if l == nil {
		l = &sync.Mutex{}
		m.devMu[id] = l
	}
	return l
}

func (m *Manager) local(d Device) tuya.Device {
	return tuya.Device{ID: d.ID, Key: m.store.Secret(SecretDeviceKey(d.ID)), IP: d.IP, Version: d.Version}
}

// canLocal: the device can be reached on the home network.
func (m *Manager) canLocal(d Device) bool {
	return !d.Cloud && d.IP != "" && d.Version != "" && (d.Version == "3.1" || m.store.HasSecret(SecretDeviceKey(d.ID)))
}

// States is every device's last known state.
func (m *Manager) States() map[string]DeviceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.states)
}

// State is one device's last known state.
func (m *Manager) State(id string) (DeviceState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.states[id]
	return st, ok
}

// setState records a new state and raises a routine event when it switched or a sensor changed.
func (m *Manager) setState(d Device, st DeviceState) {
	st.At = m.now()
	m.mu.Lock()
	old, had := m.states[d.ID]
	if st.Error != "" && had { // keep the last good values, with the error
		keep := old
		keep.Error, keep.Online, keep.At = st.Error, false, st.At
		st = keep
	}
	m.states[d.ID] = st
	m.mu.Unlock()
	m.hooks.Changed()
	if !had || st.Error != "" {
		return
	}
	if st.On != nil && old.On != nil && *st.On != *old.On {
		m.event(Event{Type: "device_state", ID: d.ID, Name: d.Name, State: map[bool]string{true: "on", false: "off"}[*st.On],
			Detail: d.Name + " turned " + map[bool]string{true: "on", false: "off"}[*st.On]})
	}
	if st.Sensor != "" && st.Sensor != old.Sensor {
		m.event(Event{Type: "sensor", ID: d.ID, Name: d.Name, State: st.Sensor, Detail: d.Name + ": " + st.Sensor})
	}
	if n, o := st.Inverter, old.Inverter; n != nil && o != nil {
		if n.Mode != o.Mode && (n.Mode == "battery" || n.Mode == "mains") && (o.Mode == "battery" || o.Mode == "mains" || o.Mode == "bypass") {
			m.event(Event{Type: "inverter", ID: d.ID, Name: d.Name, State: n.Mode,
				Detail: d.Name + map[bool]string{true: " is on battery (power cut)", false: " is back on mains"}[n.Mode == "battery"]})
		}
		if n.Battery != nil && o.Battery != nil && *n.Battery != *o.Battery {
			m.event(Event{Type: "inverter_level", ID: d.ID, Name: d.Name, State: "battery", Level: *n.Battery, Prev: *o.Battery,
				Detail: fmt.Sprintf("%s battery at %d%%", d.Name, *n.Battery)})
		}
	}
}

// Refresh reads one device now.
func (m *Manager) Refresh(ctx context.Context, id string) (DeviceState, error) {
	d, ok := m.store.Get().Device(id)
	if !ok {
		return DeviceState{}, errors.New("no such device")
	}
	st, err := m.read(ctx, d)
	m.setState(d, st)
	return st, err
}

func (m *Manager) read(ctx context.Context, d Device) (DeviceState, error) {
	switch d.Source {
	case SourceHue:
		return m.hueRead(ctx, d)
	case SourceHA:
		return m.haRead(ctx, d)
	}
	l := m.devLock(d.ID)
	l.Lock()
	defer l.Unlock()
	var localErr error
	if m.canLocal(d) {
		cctx, cancel := context.WithTimeout(ctx, exchangeWait)
		vals, err := tuya.Status(cctx, m.local(d))
		cancel()
		if err == nil {
			d = withModel(d, vals)
			st := stateOf(d, byCode(d, vals))
			st.Via = "local"
			return st, nil
		}
		localErr = err
	}
	if c := m.cloudClient(); c != nil {
		vals, err := c.CloudStatus(ctx, d.ID)
		if err == nil {
			st := stateOf(d, modelCodes(d, vals))
			st.Via = "cloud"
			return st, nil
		}
		if localErr == nil {
			localErr = err
		}
	}
	if localErr == nil {
		localErr = errors.New("not on the home network, and no Tuya cloud project is set up")
	}
	return DeviceState{ID: d.ID, Error: localErr.Error()}, localErr
}

// Control changes a device: on the home network first, through the cloud when that fails or the device is cloud
// only. It returns the state after.
func (m *Manager) Control(ctx context.Context, id string, c Command) (DeviceState, error) {
	if !m.Running() {
		return DeviceState{}, ErrOff
	}
	d, ok := m.store.Get().Device(id)
	if !ok {
		return DeviceState{}, errors.New("no such device")
	}
	if d.ReadOnly {
		return DeviceState{}, errors.New(d.Name + " can only be watched, not switched")
	}
	cur, _ := m.State(id)
	switch d.Source {
	case SourceHue:
		return m.hueControl(ctx, d, cur, c)
	case SourceHA:
		return m.haControl(ctx, d, cur, c)
	}
	if c.Position != nil || c.Locked != nil || c.Target != nil {
		return DeviceState{}, errors.New(d.Name + " can't do that")
	}
	d = withModel(d, cur.Values)
	vals, err := values(d, cur, c)
	if err != nil {
		return DeviceState{}, err
	}
	l := m.devLock(d.ID)
	l.Lock()
	var via string
	var sent map[string]any // what went to the bulb, by number, when that was on the home network
	var setErr error
	if m.canLocal(d) {
		if num, err := byNumber(d, vals); err == nil {
			num = localColours(d, cur, num)
			cctx, cancel := context.WithTimeout(ctx, exchangeWait)
			_, setErr = tuya.Set(cctx, m.local(d), num)
			cancel()
			if setErr == nil {
				via, sent = "local", num
			}
		} else {
			setErr = err
		}
	}
	if via == "" {
		if cl := m.cloudClient(); cl != nil {
			codes := map[string]any{}
			for k, v := range vals {
				if n, err := strconv.Atoi(k); err == nil {
					for _, dp := range d.DPs {
						if dp.ID == n {
							k = dp.Code
						}
					}
				}
				codes[k] = v
			}
			// the thing model's own codes first: they are the ones this device's model gave, and the older commands
			// API takes some of them, then drops them without an error (a light's warmth and colour).
			// It hands a value to the bulb as it is, so a colour goes as the bulb's hex; the commands API takes JSON.
			err := cl.ThingSet(ctx, d.ID, thingColours(d, codes))
			if err != nil {
				err = cl.CloudSet(ctx, d.ID, codes)
			}
			if err == nil {
				via, setErr = "cloud", nil
			} else if setErr == nil {
				setErr = err
			}
		} else if setErr == nil {
			setErr = errors.New(d.Name + " isn't on the home network, and no Tuya cloud project is set up")
		}
	}
	l.Unlock()
	if via == "" {
		return cur, setErr
	}
	// what we set is the new state until the next reading says otherwise
	next := cur
	merged := maps.Clone(cur.Values)
	if merged == nil {
		merged = map[string]any{}
	}
	if sent != nil {
		vals = sent // the hex colours the bulb now reports, so the next command speaks its way too
	}
	maps.Copy(merged, byCode(d, vals))
	next = stateOf(d, merged)
	next.Via = via
	m.setState(d, next)
	return next, nil
}

// pollDevices keeps device states fresh.
func (m *Manager) pollDevices(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	last := map[string]time.Time{}
	lastSensors := time.Time{}
	for {
		cfg := m.store.Get()
		now := m.now()
		for _, d := range cfg.Devices {
			if d.Source != "" || d.Kind == "sensor" && d.Cloud {
				continue // Hue and Home Assistant have their own loops; cloud sensors are batched below
			}
			every := localEvery
			if !m.canLocal(d) {
				every = cloudEvery
				if IsInverter(d) {
					every = InverterEvery
					if m.invertersWanted() {
						every = InverterFast
					}
				}
			}
			if now.Sub(last[d.ID]) < every {
				continue
			}
			last[d.ID] = now
			cctx, cancel := context.WithTimeout(ctx, 2*exchangeWait)
			st, _ := m.read(cctx, d)
			cancel()
			m.setState(d, st)
			if ctx.Err() != nil {
				return
			}
		}
		if m.sensorsWanted(cfg) && now.Sub(lastSensors) >= SensorEvery {
			lastSensors = now
			m.pollSensors(ctx, cfg)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) invertersWanted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.inverters) > 0
}

// WantInverters says whether routines wait for an inverter's power cut or battery level (it is then read every
// InverterFast when it is cloud only).
func (m *Manager) WantInverters(who string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		m.inverters[who] = true
	} else {
		delete(m.inverters, who)
	}
}

func (m *Manager) sensorsWanted(cfg Config) bool {
	m.mu.Lock()
	want := len(m.sensors) > 0
	m.mu.Unlock()
	if want {
		return true
	}
	for _, d := range cfg.Devices {
		if d.Kind == "sensor" && d.Armed {
			return true
		}
	}
	return false
}

// pollSensors reads every cloud sensor in one request.
func (m *Manager) pollSensors(ctx context.Context, cfg Config) {
	c := m.cloudClient()
	if c == nil {
		return
	}
	var ids []string
	byID := map[string]Device{}
	for _, d := range cfg.Devices {
		if d.Kind == "sensor" && d.Cloud {
			ids = append(ids, d.ID)
			byID[d.ID] = d
		}
	}
	for len(ids) > 0 {
		n := min(len(ids), 20)
		got, err := c.CloudStatuses(ctx, ids[:n])
		for _, id := range ids[:n] {
			d := byID[id]
			if err != nil {
				m.setState(d, DeviceState{ID: id, Error: err.Error()})
				continue
			}
			st := stateOf(d, got[id])
			st.Via = "cloud"
			m.setState(d, st)
		}
		ids = ids[n:]
	}
}

// ---- protected devices (PROTOCOL 54.13) ----

// ProtectedError: a command would turn off a protected device and wasn't confirmed. Callers answer 409 with
// "protected": true, and the client asks the user, then sends the command again with "confirm": true.
type ProtectedError struct{ ID, Name string }

func (e *ProtectedError) Error() string {
	return e.Name + " is protected. Turning it off needs the user's confirmation: ask them, then send the command again with \"confirm\": true."
}

// TurnsOff reports whether c switches a device off, given its last known state: on false, a toggle while it is
// on, or an on/off data point set to false.
func TurnsOff(st DeviceState, c Command) bool {
	if c.On != nil && !*c.On {
		return true
	}
	if c.Toggle && st.On != nil && *st.On {
		return true
	}
	for k, v := range c.Values {
		if b, ok := v.(bool); ok && !b && (slices.Contains(switchCodes, k) || k == "1") {
			return true
		}
	}
	return false
}

// CheckProtected returns a *ProtectedError when c would turn off the protected device id and confirm is false.
// Unknown devices pass (Control says "no such device").
func (m *Manager) CheckProtected(id string, c Command, confirm bool) error {
	if confirm {
		return nil
	}
	d, ok := m.store.Get().Device(id)
	if !ok || !d.Protected || d.ReadOnly {
		return nil
	}
	st, _ := m.State(id)
	if !TurnsOff(st, c) {
		return nil
	}
	return &ProtectedError{ID: d.ID, Name: d.Name}
}
