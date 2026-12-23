// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/home/ha"
)

// Home Assistant (PROTOCOL 54.9): the user's own Home Assistant, at an address they type, with a long-lived access
// token. Its entities of the domains Orbit knows become Home devices (Source "ha", Ref the entity id): lights,
// switches, fans, thermostats, covers, locks, scenes and scripts are switched; motion and door sensors start routines
// like Tuya's; readings and other domains are shown, read-only. Live state comes over the WebSocket API while Home
// runs; GET /api/states fills it in on every (re)connection.

// haSkip are domains that aren't devices: they are left out.
var haSkip = map[string]bool{"automation": true, "zone": true, "sun": true, "persistent_notification": true, "update": true,
	"conversation": true, "tts": true, "stt": true, "event": true, "wake_word": true, "assist_satellite": true, "todo": true,
	"image": true, "camera": true, "calendar": true, "button": true, "input_button": true, "input_text": true,
	"input_number": true, "input_select": true, "input_datetime": true, "number": true, "select": true, "text": true,
	"date": true, "time": true, "datetime": true, "tag": true, "ai_task": true, "notify": true, "schedule": true}

// haRun is the live connection's state.
type haRun struct {
	mu        sync.Mutex
	key       string // hash of the URL and token it runs with
	connected bool
	err       string
	since     time.Time
	attrs     map[string]map[string]any // entity id → its last attributes (ranges, modes)
}

// HAStatus is the connection's state for the settings page.
type HAStatus struct {
	Connected bool      `json:"connected"`
	Error     string    `json:"error,omitempty"`
	Since     time.Time `json:"since,omitempty"`
}

// HAStatus says whether the live connection is up.
func (m *Manager) HAStatus() HAStatus {
	m.ha.mu.Lock()
	defer m.ha.mu.Unlock()
	return HAStatus{Connected: m.ha.connected, Error: m.ha.err, Since: m.ha.since}
}

func (m *Manager) haClient() (*ha.Client, string, error) {
	cfg := m.store.Get()
	tok := m.store.Secret(SecretHA())
	if cfg.HA.URL == "" || tok == "" {
		return nil, "", errors.New("Home Assistant isn't set up")
	}
	u, err := ha.ParseURL(cfg.HA.URL)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256([]byte(u.String() + "\x00" + tok))
	return ha.NewClient(u, tok, GuardedDialer(PublicOK)), hex.EncodeToString(sum[:8]), nil
}

// HASet checks the address and token with Home Assistant, saves them (the token in the secret store) and reads its
// entities. token "" keeps the saved one; an empty url forgets Home Assistant and its devices.
func (m *Manager) HASet(ctx context.Context, rawURL, token string) error {
	rawURL, token = strings.TrimSpace(rawURL), strings.TrimSpace(token)
	if rawURL == "" {
		_, err := m.store.Update(func(c *Config) error {
			c.HA = HAConfig{}
			gone := map[string]bool{}
			c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool {
				if d.Source == SourceHA {
					gone[d.ID] = true
					return true
				}
				return false
			})
			dropSteps(c, gone)
			return nil
		})
		if err != nil {
			return err
		}
		return m.store.SetSecrets(map[string]string{SecretHA(): ""})
	}
	u, err := ha.ParseURL(rawURL)
	if err != nil {
		return err
	}
	if token == "" {
		token = m.store.Secret(SecretHA())
	}
	if token == "" || len(token) > 1024 || strings.ContainsAny(token, " \t\r\n") {
		return errors.New("paste a long-lived access token from your Home Assistant profile")
	}
	c := ha.NewClient(u, token, GuardedDialer(PublicOK))
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.Check(cctx); err != nil {
		return err
	}
	if err := m.store.SetSecrets(map[string]string{SecretHA(): token}); err != nil {
		return err
	}
	if _, err := m.store.Update(func(c *Config) error { c.HA = HAConfig{URL: u.String()}; return nil }); err != nil {
		return err
	}
	m.hooks.Log("home: Home Assistant set up at %s", u.Host)
	return m.HASync(cctx)
}

// haDevID is an entity's Home device id.
func haDevID(entity string) string { return "ha-" + entity }

// haKind maps an entity to a device kind, whether Orbit can switch it, and whether it is shown by default.
func haKind(e ha.Entity) (kind string, readOnly, hidden bool) {
	switch e.Domain() {
	case "light":
		return "light", false, false
	case "switch", "input_boolean":
		if e.Str("device_class") == "outlet" {
			return "plug", false, false
		}
		return "switch", false, false
	case "fan":
		return "fan", false, false
	case "climate":
		return "ac", false, false
	case "cover":
		return "cover", false, false
	case "lock":
		return "lock", false, false
	case "scene", "script":
		return "scene", false, false
	case "binary_sensor":
		return "sensor", true, false
	case "sensor":
		return "reading", true, false
	}
	return "other", true, true
}

// HASync reads every entity and merges them into the devices: new ones added (unknown domains hidden), gone ones
// removed, names and hiding the user changed in Orbit kept.
func (m *Manager) HASync(ctx context.Context) error {
	c, _, err := m.haClient()
	if err != nil {
		return err
	}
	ents, err := c.States(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(ents, func(a, b ha.Entity) int { return strings.Compare(a.EntityID, b.EntityID) })
	var found []Device
	for _, e := range ents {
		if !ha.ValidEntityID(e.EntityID) || haSkip[e.Domain()] {
			continue
		}
		kind, ro, hidden := haKind(e)
		found = append(found, Device{ID: haDevID(e.EntityID), Name: e.Name(), Category: e.Domain(), Product: e.Str("device_class"),
			Kind: kind, ReadOnly: ro, Hidden: hidden, Ref: e.EntityID, Source: SourceHA})
	}
	if len(found) > MaxLinked { // the switchable ones first
		slices.SortStableFunc(found, func(a, b Device) int {
			return map[bool]int{false: 0, true: 1}[a.ReadOnly] - map[bool]int{false: 0, true: 1}[b.ReadOnly]
		})
		found = found[:MaxLinked]
	}
	_, err = m.store.Update(func(c *Config) error {
		old := map[string]Device{}
		for _, d := range c.Devices {
			if d.Source == SourceHA {
				old[d.ID] = d
			}
		}
		next := slices.DeleteFunc(slices.Clone(c.Devices), func(d Device) bool { return d.Source == SourceHA })
		gone := map[string]bool{}
		for k := range old {
			gone[k] = true
		}
		for _, f := range found {
			if n, err := CleanName(f.Name); err == nil {
				f.Name = n
			} else {
				f.Name = f.Ref
				if len(f.Name) > maxName {
					f.Name = f.Name[:maxName]
				}
			}
			if o, ok := old[f.ID]; ok {
				f.Name, f.Hidden, f.Armed, f.Protected = o.Name, o.Hidden, o.Armed, o.Protected
			}
			delete(gone, f.ID)
			next = append(next, f)
		}
		c.Devices = next
		dropSteps(c, gone)
		return nil
	})
	if err != nil {
		return err
	}
	for _, e := range ents {
		m.haApply(e.EntityID, &e)
	}
	return nil
}

// haLoop keeps the WebSocket connection while Home runs and Home Assistant is set up, reconnecting with back-off
// (2 s to 1 min) and when the address or token change.
func (m *Manager) haLoop(ctx context.Context) {
	wait := 2 * time.Second
	for ctx.Err() == nil {
		c, key, err := m.haClient()
		if err != nil {
			m.haSet(false, "")
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		cctx, cancel := context.WithCancel(ctx)
		m.ha.mu.Lock()
		m.ha.key = key
		m.ha.mu.Unlock()
		go func() { // a changed address or token ends this connection
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-cctx.Done():
					return
				case <-t.C:
					if _, k, err := m.haClient(); err != nil || k != key {
						cancel()
						return
					}
				}
			}
		}()
		start := m.now()
		err = c.Watch(cctx, func() {
			m.haSet(true, "")
			sctx, scancel := context.WithTimeout(cctx, 30*time.Second)
			if err := m.HASync(sctx); err != nil {
				m.hooks.Log("home: Home Assistant: %v", err)
			}
			scancel()
		}, func(id string, e *ha.Entity) { m.haApply(id, e) })
		changed := cctx.Err() != nil && ctx.Err() == nil
		cancel()
		if ctx.Err() != nil {
			break
		}
		msg := ""
		if err != nil && !changed {
			msg = err.Error()
			m.hooks.Log("home: Home Assistant connection: %v", err)
		}
		m.haSet(false, msg)
		m.haOffline(msg)
		if changed {
			wait = 2 * time.Second
			continue
		}
		if m.now().Sub(start) > time.Minute {
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
	m.haSet(false, "")
}

func (m *Manager) haSet(connected bool, msg string) {
	m.ha.mu.Lock()
	if connected != m.ha.connected {
		m.ha.since = m.now()
	}
	m.ha.connected, m.ha.err = connected, msg
	m.ha.mu.Unlock()
	m.hooks.Changed()
}

// haOffline marks Home Assistant's devices unreachable while the connection is down.
func (m *Manager) haOffline(msg string) {
	if msg == "" {
		msg = "Home Assistant isn't connected"
	}
	for _, d := range m.store.Get().Devices {
		if d.Source == SourceHA {
			if _, had := m.State(d.ID); had {
				m.setState(d, DeviceState{ID: d.ID, Error: msg})
			}
		}
	}
}

// haApply records an entity's new state (nil: it was removed).
func (m *Manager) haApply(id string, e *ha.Entity) {
	d, ok := m.store.Get().Device(haDevID(id))
	if !ok || d.Source != SourceHA {
		return
	}
	if e == nil {
		m.setState(d, DeviceState{ID: d.ID, Error: "Home Assistant no longer has this entity"})
		return
	}
	m.ha.mu.Lock()
	if m.ha.attrs == nil {
		m.ha.attrs = map[string]map[string]any{}
	}
	m.ha.attrs[id] = e.Attributes
	m.ha.mu.Unlock()
	m.setState(d, haState(d, *e))
}

func ptr[T any](v T) *T { return &v }

// haState maps an entity's state to a device state.
func haState(d Device, e ha.Entity) DeviceState {
	st := DeviceState{ID: d.ID, Online: e.State != "unavailable", Via: "ha"}
	if !st.Online {
		st.Error = "unavailable in Home Assistant"
		return st
	}
	if e.State == "unknown" {
		st.Text = "Unknown"
		return st
	}
	switch e.Domain() {
	case "light", "switch", "input_boolean", "fan":
		st.On = ptr(e.State == "on")
		if b, ok := e.Num("brightness"); ok {
			st.Brightness = ptr(int(math.Round(b * 100 / 255)))
		}
		if p, ok := e.Num("percentage"); ok && e.Domain() == "fan" {
			st.Brightness = ptr(int(math.Round(p)))
		}
		if k, ok := e.Num("color_temp_kelvin"); ok {
			lo, hi := kelvinRange(e.Attributes)
			st.Temp = ptr(max(0, min(100, int(math.Round((k-lo)*100/(hi-lo))))))
		}
		if hs, ok := e.Attributes["hs_color"].([]any); ok && len(hs) == 2 {
			h, _ := hs[0].(float64)
			s, _ := hs[1].(float64)
			v := 100
			if st.Brightness != nil {
				v = *st.Brightness
			}
			st.Color = &HSV{H: int(math.Round(h)), S: int(math.Round(s)), V: v}
		}
		if e.Domain() == "light" {
			st.Light, st.Mode = haLightCaps(e.Attributes), haLightMode(e.Attributes)
			if st.Mode == "" && st.Light != nil {
				st.Mode = st.Light.onlyMode()
			}
		}
		if w, ok := e.Num("current_power_w"); ok {
			st.Power = &w
		}
	case "climate":
		st.On = ptr(e.State != "off")
		st.Mode = e.State
		if t, ok := e.Num("temperature"); ok {
			st.Target = &t
		}
		if t, ok := e.Num("current_temperature"); ok {
			st.Current = &t
		}
		st.Text = haWords(e.Str("hvac_action"))
	case "cover":
		if p, ok := e.Num("current_position"); ok {
			st.Position = ptr(int(math.Round(p)))
		} else if e.State == "open" || e.State == "closed" {
			st.Position = ptr(map[bool]int{true: 100, false: 0}[e.State == "open"])
		}
		st.On = ptr(e.State == "open" || e.State == "opening")
		st.Text = haWords(e.State)
	case "lock":
		st.Locked = ptr(e.State == "locked")
		st.Text = haWords(e.State)
	case "scene", "script":
		if e.Domain() == "script" {
			st.On = ptr(e.State == "on")
		}
		st.Text = ""
	case "binary_sensor":
		on := e.State == "on"
		switch e.Str("device_class") {
		case "motion", "occupancy", "presence", "moving", "vibration":
			st.Sensor = map[bool]string{true: "motion", false: "still"}[on]
		case "door", "window", "opening", "garage_door", "lock":
			st.Sensor = map[bool]string{true: "open", false: "closed"}[on]
		case "smoke", "moisture", "gas", "carbon_monoxide", "safety", "problem", "tamper", "heat", "sound":
			st.Sensor = map[bool]string{true: "alarm", false: "normal"}[on]
		default:
			st.Text = map[bool]string{true: "On", false: "Off"}[on]
		}
		if b, ok := e.Num("battery_level"); ok {
			st.Battery = ptr(int(b))
		}
	case "sensor":
		st.Text = strings.TrimSpace(e.State + " " + e.Str("unit_of_measurement"))
		if e.Str("device_class") == "battery" {
			var f float64
			if _, err := fmt.Sscanf(e.State, "%g", &f); err == nil {
				st.Battery = ptr(int(math.Round(f)))
			}
		}
		if e.Str("device_class") == "power" && e.Str("unit_of_measurement") == "W" {
			var f float64
			if _, err := fmt.Sscanf(e.State, "%g", &f); err == nil {
				st.Power = &f
			}
		}
	default:
		st.Text = haWords(e.State)
	}
	return st
}

// haWords: "heat_cool" → "Heat cool".
func haWords(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func kelvinRange(a map[string]any) (lo, hi float64) {
	lo, hi = 2000, 6500
	if v, ok := a["min_color_temp_kelvin"].(float64); ok && v > 0 {
		lo = v
	}
	if v, ok := a["max_color_temp_kelvin"].(float64); ok && v > lo {
		hi = v
	}
	if hi <= lo {
		hi = lo + 1
	}
	return lo, hi
}

// haRead reads one entity now.
func (m *Manager) haRead(ctx context.Context, d Device) (DeviceState, error) {
	c, _, err := m.haClient()
	if err != nil {
		return DeviceState{ID: d.ID, Error: err.Error()}, err
	}
	e, err := c.State(ctx, d.Ref)
	if err != nil {
		return DeviceState{ID: d.ID, Error: err.Error()}, err
	}
	m.haApply(d.Ref, &e)
	st, _ := m.State(d.ID)
	return st, nil
}

// haCall is one service call a command becomes.
type haCall struct {
	domain, service string
	data            map[string]any
}

// haCalls turns a command into service calls for the entity, with what Orbit knows of it (attrs, the current state).
func haCalls(d Device, attrs map[string]any, cur DeviceState, c Command) ([]haCall, error) {
	ent := d.Ref
	dom, _, _ := strings.Cut(ent, ".")
	call := func(service string, data map[string]any) haCall {
		if data == nil {
			data = map[string]any{}
		}
		data["entity_id"] = ent
		return haCall{dom, service, data}
	}
	unsupported := func() ([]haCall, error) { return nil, errors.New(d.Name + " can't do that") }
	on := c.On
	if c.Toggle {
		v := cur.On == nil || !*cur.On
		on = &v
	}
	var out []haCall
	switch dom {
	case "light":
		if c.Position != nil || c.Locked != nil || c.Target != nil || len(c.Values) > 0 || c.Mode != "" && c.Mode != ModeWhite && c.Mode != ModeColour {
			return unsupported()
		}
		data := map[string]any{}
		caps := cur.Light
		if caps == nil {
			caps = haLightCaps(attrs)
		}
		// Home Assistant has no mode to set: white is a colour temperature (or the white channel), colour a colour.
		switch c.Mode {
		case ModeWhite:
			if caps != nil && !caps.White || c.Color != nil {
				return nil, errors.New(d.Name + " has no white mode, only colour")
			}
			if c.Temp == nil && (caps == nil || caps.Temp) {
				t := 50
				if cur.Temp != nil {
					t = *cur.Temp
				}
				c.Temp = &t
			} else if c.Temp == nil && inList(attrs["supported_color_modes"], "white") {
				b := 100
				if c.Brightness != nil {
					b = *c.Brightness
				} else if cur.Brightness != nil {
					b = *cur.Brightness
				}
				data["white"] = int(math.Round(float64(max(1, min(100, b))) * 255 / 100))
			}
		case ModeColour:
			if caps != nil && !caps.Colour || c.Temp != nil {
				return nil, errors.New(d.Name + " has no colour mode, only white")
			}
			if c.Color == nil {
				col := HSV{H: 0, S: 100}
				if cur.Color != nil {
					col = *cur.Color
				}
				data["hs_color"] = []int{max(0, min(360, col.H)), max(0, min(100, col.S))}
			}
		}
		if c.Brightness != nil {
			data["brightness_pct"] = max(0, min(100, *c.Brightness))
		}
		if c.Temp != nil {
			lo, hi := kelvinRange(attrs)
			data["color_temp_kelvin"] = int(math.Round(lo + (hi-lo)*float64(max(0, min(100, *c.Temp)))/100))
		}
		if c.Color != nil {
			data["hs_color"] = []int{max(0, min(360, c.Color.H)), max(0, min(100, c.Color.S))}
			if c.Brightness == nil && c.Color.V > 0 {
				data["brightness_pct"] = max(1, min(100, c.Color.V))
			}
		}
		if _, ok := data["white"]; ok {
			delete(data, "brightness_pct") // "white" is the white channel's brightness
		}
		switch {
		case on != nil && !*on:
			out = append(out, call("turn_off", nil))
		case len(data) > 0 || on != nil:
			out = append(out, call("turn_on", data))
		}
	case "switch", "input_boolean", "fan":
		if c.Position != nil || c.Locked != nil || c.Target != nil || c.Temp != nil || c.Color != nil || len(c.Values) > 0 ||
			c.Brightness != nil && dom != "fan" {
			return unsupported()
		}
		if on != nil {
			out = append(out, call(map[bool]string{true: "turn_on", false: "turn_off"}[*on], nil))
		}
		if c.Brightness != nil && (on == nil || *on) {
			out = append(out, call("set_percentage", map[string]any{"percentage": max(0, min(100, *c.Brightness))}))
		}
		if c.Mode != "" {
			if dom != "fan" || !inList(attrs["preset_modes"], c.Mode) {
				return nil, errors.New(d.Name + " has no mode " + c.Mode)
			}
			out = append(out, call("set_preset_mode", map[string]any{"preset_mode": c.Mode}))
		}
	case "climate":
		if c.Brightness != nil || c.Temp != nil || c.Color != nil || c.Position != nil || c.Locked != nil || len(c.Values) > 0 {
			return unsupported()
		}
		if on != nil && !*on {
			out = append(out, call("turn_off", nil))
			break
		}
		if c.Mode != "" {
			if !inList(attrs["hvac_modes"], c.Mode) {
				return nil, errors.New(d.Name + " has no mode " + c.Mode)
			}
			out = append(out, call("set_hvac_mode", map[string]any{"hvac_mode": c.Mode}))
		} else if on != nil {
			out = append(out, call("turn_on", nil))
		}
		if c.Target != nil {
			out = append(out, call("set_temperature", map[string]any{"temperature": *c.Target}))
		}
	case "cover":
		if c.Brightness != nil || c.Temp != nil || c.Color != nil || c.Locked != nil || c.Target != nil || c.Mode != "" || len(c.Values) > 0 {
			return unsupported()
		}
		switch {
		case c.Position != nil:
			out = append(out, call("set_cover_position", map[string]any{"position": max(0, min(100, *c.Position))}))
		case on != nil:
			out = append(out, call(map[bool]string{true: "open_cover", false: "close_cover"}[*on], nil))
		}
	case "lock":
		if c.Locked == nil || on != nil || c.Brightness != nil || c.Position != nil || c.Target != nil || c.Mode != "" {
			return unsupported()
		}
		out = append(out, call(map[bool]string{true: "lock", false: "unlock"}[*c.Locked], nil))
	case "scene", "script":
		if on == nil || !*on || c.Brightness != nil || c.Position != nil || c.Locked != nil || c.Target != nil {
			return nil, errors.New(d.Name + " can only be turned on")
		}
		out = append(out, call("turn_on", nil))
	default:
		return unsupported()
	}
	if len(out) == 0 {
		return nil, errors.New("nothing to change")
	}
	return out, nil
}

func inList(v any, s string) bool {
	list, _ := v.([]any)
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// haControl calls the services a command needs, then reads the entity back (the WebSocket brings the final state
// too).
func (m *Manager) haControl(ctx context.Context, d Device, cur DeviceState, c Command) (DeviceState, error) {
	cl, _, err := m.haClient()
	if err != nil {
		return cur, err
	}
	m.ha.mu.Lock()
	attrs := m.ha.attrs[d.Ref]
	m.ha.mu.Unlock()
	calls, err := haCalls(d, attrs, cur, c)
	if err != nil {
		return cur, err
	}
	for _, x := range calls {
		if err := cl.Call(ctx, x.domain, x.service, x.data); err != nil {
			return cur, err
		}
	}
	st, err := m.haRead(ctx, d)
	if err != nil {
		return cur, nil
	}
	return st, nil
}
