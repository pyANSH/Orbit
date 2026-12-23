// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/home/hue"
)

// Philips Hue (PROTOCOL 54.8): bridges are linked with their button, then their lights, rooms and zones (groups) and
// scenes are Home devices like Tuya's (Source "hue"): switched from the dashboard, phones, scenes and routines. The
// bridge is read every hueEvery (one request for the lights and one for the groups) while Home runs.

// Device sources.
const (
	SourceHue = "hue"
	SourceHA  = "ha"
)

const hueEvery = 5 * time.Second

// hueDeviceType is what the bridge lists Orbit as (Settings → Apps in the Hue app).
const hueDeviceType = "orbit#pc"

// hueCache keeps what the last reading of each bridge said, for capabilities and colour temperature ranges.
type hueCache struct {
	mu     sync.Mutex
	lights map[string]map[string]hue.Light // bridge → light id → light
}

func (m *Manager) hueClient(b HueBridge) *hue.Client {
	return hue.NewClient(b.Host, m.store.Secret(SecretHue(b.ID)), GuardedDialer(m.lanAddr))
}

// HueFind lists the bridges on the home network (mDNS, about 3 s) and, when cloud is true, the ones Signify's discovery
// service knows for this network's public address. Only home-network addresses are kept.
func (m *Manager) HueFind(ctx context.Context, cloud bool) []hue.Found {
	var out []hue.Found
	seen := map[string]bool{}
	add := func(list []hue.Found) {
		for _, f := range list {
			h, err := m.lanHost(f.Host)
			if err != nil || seen[h] {
				continue
			}
			seen[h] = true
			f.Host = h
			out = append(out, f)
		}
	}
	var wg sync.WaitGroup
	var cl []hue.Found
	if cloud {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			cl, _ = hue.DiscoverCloud(cctx, nil)
		}()
	}
	mctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	found, _ := hue.DiscoverMDNS(mctx)
	cancel()
	add(found)
	wg.Wait()
	add(cl)
	return out
}

// HueLink links the bridge at host: the user has just pressed its button. The username goes to the secret store, the
// bridge to home.json, and its lights, groups and scenes become devices.
func (m *Manager) HueLink(ctx context.Context, host string) (HueBridge, error) {
	h, err := m.lanHost(host)
	if err != nil {
		return HueBridge{}, err
	}
	c := m.hueClient(HueBridge{Host: h})
	c.User = ""
	bc, err := c.Config(ctx)
	if err != nil {
		return HueBridge{}, err
	}
	cfg := m.store.Get()
	if !slices.ContainsFunc(cfg.Hue, func(b HueBridge) bool { return b.ID == bc.BridgeID }) && len(cfg.Hue) >= MaxBridges {
		return HueBridge{}, fmt.Errorf("at most %d Hue bridges", MaxBridges)
	}
	user, err := c.Link(ctx, hueDeviceType)
	if err != nil {
		return HueBridge{}, err
	}
	name, err := CleanName(bc.Name)
	if err != nil {
		name = "Hue bridge"
	}
	b := HueBridge{ID: bc.BridgeID, Name: name, Host: h, Model: bc.ModelID}
	if err := m.store.SetSecrets(map[string]string{SecretHue(b.ID): user}); err != nil {
		return HueBridge{}, err
	}
	if _, err := m.store.Update(func(c *Config) error {
		if i := slices.IndexFunc(c.Hue, func(x HueBridge) bool { return x.ID == b.ID }); i >= 0 {
			c.Hue[i] = b
		} else {
			c.Hue = append(c.Hue, b)
		}
		return nil
	}); err != nil {
		return HueBridge{}, err
	}
	m.hooks.Log("home: linked Hue bridge %s at %s", b.ID, b.Host)
	return b, m.HueSync(ctx, b.ID)
}

// HueForget removes a bridge, its username and its devices (and their scene steps).
func (m *Manager) HueForget(id string) error {
	_, err := m.store.Update(func(c *Config) error {
		n := len(c.Hue)
		c.Hue = slices.DeleteFunc(c.Hue, func(b HueBridge) bool { return b.ID == id })
		if len(c.Hue) == n {
			return errors.New("no such Hue bridge")
		}
		gone := map[string]bool{}
		c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool {
			if d.Source == SourceHue && d.Bridge == id {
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
	m.hueCache.mu.Lock()
	delete(m.hueCache.lights, id)
	m.hueCache.mu.Unlock()
	return m.store.SetSecrets(map[string]string{SecretHue(id): ""})
}

// dropSteps removes scene steps for devices that are gone.
func dropSteps(c *Config, gone map[string]bool) {
	if len(gone) == 0 {
		return
	}
	for i := range c.Scenes {
		c.Scenes[i].Steps = slices.DeleteFunc(c.Scenes[i].Steps, func(st SceneStep) bool { return gone[st.Device] })
	}
}

// hueDevID is a Hue device's Home id: hue-<last 6 of the bridge id>-<ref>.
func hueDevID(bridge, ref string) string {
	short := strings.ToLower(bridge)
	if len(short) > 6 {
		short = short[len(short)-6:]
	}
	return "hue-" + short + "-" + strings.ReplaceAll(ref, "/", "-")
}

// HueSync reads the bridge's lights, groups and scenes and merges them into the devices: new ones are added, gone
// ones removed, names the user changed in Orbit kept.
func (m *Manager) HueSync(ctx context.Context, id string) error {
	cfg := m.store.Get()
	i := slices.IndexFunc(cfg.Hue, func(b HueBridge) bool { return b.ID == id })
	if i < 0 {
		return errors.New("no such Hue bridge")
	}
	b := cfg.Hue[i]
	c := m.hueClient(b)
	lights, err := c.Lights(ctx)
	if err != nil {
		return err
	}
	groups, err := c.Groups(ctx)
	if err != nil {
		return err
	}
	scenes, err := c.Scenes(ctx)
	if err != nil {
		return err
	}
	var found []Device
	for _, lid := range hue.SortedIDs(lights) {
		l := lights[lid]
		kind := "light"
		if strings.Contains(strings.ToLower(l.Type), "plug") {
			kind = "plug"
		}
		found = append(found, Device{Name: l.Name, Category: "hue_light", Product: l.Type, Kind: kind, Ref: "l" + lid})
	}
	for _, gid := range hue.SortedIDs(groups) {
		g := groups[gid]
		if g.Type != "Room" && g.Type != "Zone" && g.Type != "LightGroup" {
			continue // Entertainment areas and the bridge's own groups
		}
		found = append(found, Device{Name: g.Name, Category: "hue_group", Product: g.Type, Kind: "light", Ref: "g" + gid})
	}
	for _, sid := range hue.SortedIDs(scenes) {
		sc := scenes[sid]
		if sc.Recycle || !hue.ValidRef(sid) {
			continue
		}
		group := sc.Group
		if sc.Type != "GroupScene" || !hue.ValidRef(group) {
			group = "0" // a light scene: recalled on group 0 (every light)
		}
		name := sc.Name
		if g, ok := groups[group]; ok {
			name = g.Name + ": " + sc.Name
		}
		found = append(found, Device{Name: name, Category: "hue_scene", Kind: "scene", Ref: "s" + group + "/" + sid})
	}
	if len(found) > MaxLinked {
		found = found[:MaxLinked]
	}
	_, err = m.store.Update(func(c *Config) error {
		old := map[string]Device{}
		for _, d := range c.Devices {
			if d.Source == SourceHue && d.Bridge == b.ID {
				old[d.ID] = d
			}
		}
		next := slices.DeleteFunc(slices.Clone(c.Devices), func(d Device) bool { return d.Source == SourceHue && d.Bridge == b.ID })
		gone := map[string]bool{}
		for k := range old {
			gone[k] = true
		}
		for _, f := range found {
			f.ID, f.Source, f.Bridge = hueDevID(b.ID, f.Ref), SourceHue, b.ID
			if n, err := CleanName(f.Name); err == nil {
				f.Name = n
			} else {
				f.Name = "Hue " + f.Ref
			}
			if o, ok := old[f.ID]; ok {
				f.Name, f.Hidden, f.Protected = o.Name, o.Hidden, o.Protected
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
	m.hueApply(b, lights, groups)
	return nil
}

// hueLoop reads every linked bridge while Home runs.
func (m *Manager) hueLoop(ctx context.Context) {
	t := time.NewTicker(hueEvery)
	defer t.Stop()
	for {
		for _, b := range m.store.Get().Hue {
			if m.store.Secret(SecretHue(b.ID)) == "" {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			c := m.hueClient(b)
			lights, err := c.Lights(cctx)
			var groups map[string]hue.Group
			if err == nil {
				groups, err = c.Groups(cctx)
			}
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				m.hueFail(b, err)
				continue
			}
			m.hueApply(b, lights, groups)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// hueFail marks a bridge's devices unreachable.
func (m *Manager) hueFail(b HueBridge, err error) {
	for _, d := range m.store.Get().Devices {
		if d.Source == SourceHue && d.Bridge == b.ID && d.Kind != "scene" {
			m.setState(d, DeviceState{ID: d.ID, Error: err.Error()})
		}
	}
}

// hueApply turns a reading of a bridge into device states.
func (m *Manager) hueApply(b HueBridge, lights map[string]hue.Light, groups map[string]hue.Group) {
	m.hueCache.mu.Lock()
	if m.hueCache.lights == nil {
		m.hueCache.lights = map[string]map[string]hue.Light{}
	}
	m.hueCache.lights[b.ID] = lights
	m.hueCache.mu.Unlock()
	for _, d := range m.store.Get().Devices {
		if d.Source != SourceHue || d.Bridge != b.ID {
			continue
		}
		st := DeviceState{ID: d.ID, Online: true, Via: "local"}
		switch d.Ref[0] {
		case 'l':
			l, ok := lights[d.Ref[1:]]
			if !ok {
				st = DeviceState{ID: d.ID, Error: "the bridge no longer has this light"}
				break
			}
			st = hueLightState(d.ID, l)
		case 'g':
			g, ok := groups[d.Ref[1:]]
			if !ok {
				st = DeviceState{ID: d.ID, Error: "the bridge no longer has this room"}
				break
			}
			st = hueGroupState(d.ID, g)
		case 's':
			if _, had := m.State(d.ID); had {
				continue // a scene has no state to read; it stays as it was
			}
		}
		m.setState(d, st)
	}
}

func hueLightState(id string, l hue.Light) DeviceState {
	st := DeviceState{ID: id, Online: l.State.Reachable == nil || *l.State.Reachable, Via: "local"}
	if !st.Online {
		st.Error = "the light is unreachable (switched off at the wall?)"
	}
	st.On = l.State.On
	if l.State.Bri != nil {
		p := hue.BriPct(*l.State.Bri)
		st.Brightness = &p
	}
	if l.State.CT != nil && l.HasCT() {
		lo, hi := l.CTRange()
		p := hue.CTPct(*l.State.CT, lo, hi)
		st.Temp = &p
	}
	if l.State.Hue != nil && l.State.Sat != nil {
		v := 100
		if st.Brightness != nil {
			v = *st.Brightness
		}
		st.Color = &HSV{H: hue.HueDeg(*l.State.Hue), S: hue.SatPct(*l.State.Sat), V: v}
	}
	st.Mode = hueMode(l.State.ColorMode)
	caps := LightCaps{Dim: l.Dimmable(), Temp: l.HasCT(), Colour: l.HasColor()}
	caps.White = caps.Temp || !caps.Colour && caps.Dim
	if caps.Temp {
		lo, hi := l.CTRange()
		caps.KelvinMin, caps.KelvinMax = miredK(hi), miredK(lo)
	}
	if caps.White || caps.Colour {
		st.Light = &caps
		if st.Mode == "" {
			st.Mode = caps.onlyMode()
		}
	}
	return st
}

// hueGroupState is a room or zone's state, from its last action (the bridge keeps no other).
func hueGroupState(id string, g hue.Group) DeviceState {
	st := DeviceState{ID: id, Online: true, Via: "local"}
	on := g.State.AnyOn != nil && *g.State.AnyOn
	st.On = &on
	a := g.Action
	if a.Bri != nil {
		p := hue.BriPct(*a.Bri)
		st.Brightness = &p
	}
	if a.CT != nil {
		p := hue.CTPct(*a.CT, 153, 500)
		st.Temp = &p
	}
	if a.Hue != nil && a.Sat != nil {
		v := 100
		if st.Brightness != nil {
			v = *st.Brightness
		}
		st.Color = &HSV{H: hue.HueDeg(*a.Hue), S: hue.SatPct(*a.Sat), V: v}
	}
	caps := LightCaps{Dim: a.Bri != nil, Temp: a.CT != nil, Colour: a.Hue != nil || len(a.XY) == 2}
	caps.White = caps.Temp || !caps.Colour && caps.Dim
	if caps.White || caps.Colour {
		st.Light = &caps
		st.Mode = hueMode(a.ColorMode)
		if st.Mode == "" {
			st.Mode = caps.onlyMode()
		}
	}
	return st
}

func hueMode(colormode string) string {
	switch colormode {
	case "ct":
		return ModeWhite
	case "hs", "xy":
		return ModeColour
	}
	return ""
}

// miredK: mired → kelvin.
func miredK(m int) int {
	if m <= 0 {
		return 0
	}
	return int(math.Round(1e6 / float64(m)))
}

func (m *Manager) hueBridge(d Device) (HueBridge, error) {
	for _, b := range m.store.Get().Hue {
		if b.ID == d.Bridge {
			return b, nil
		}
	}
	return HueBridge{}, errors.New("its Hue bridge was removed")
}

// hueRead reads one Hue device now.
func (m *Manager) hueRead(ctx context.Context, d Device) (DeviceState, error) {
	b, err := m.hueBridge(d)
	if err != nil {
		return DeviceState{ID: d.ID, Error: err.Error()}, err
	}
	c := m.hueClient(b)
	lights, err := c.Lights(ctx)
	var groups map[string]hue.Group
	if err == nil {
		groups, err = c.Groups(ctx)
	}
	if err != nil {
		return DeviceState{ID: d.ID, Error: err.Error()}, err
	}
	m.hueApply(b, lights, groups)
	st, _ := m.State(d.ID)
	return st, nil
}

// hueState builds what a command sets on a light or group.
func hueState(c Command, cur DeviceState, ctLo, ctHi int) (hue.State, error) {
	var s hue.State
	on := c.On
	if c.Toggle {
		v := cur.On == nil || !*cur.On
		on = &v
	}
	s.On = on
	if c.Brightness != nil {
		b := hue.PctBri(*c.Brightness)
		s.Bri = &b
		if *c.Brightness > 0 && on == nil {
			t := true
			s.On = &t
		}
	}
	if c.Temp != nil {
		ct := hue.PctCT(*c.Temp, ctLo, ctHi)
		s.CT = &ct
	}
	if c.Color != nil {
		h, sat := hue.DegHue(c.Color.H), hue.PctSat(c.Color.S)
		s.Hue, s.Sat = &h, &sat
		if s.Bri == nil && c.Color.V > 0 {
			b := hue.PctBri(c.Color.V)
			s.Bri = &b
		}
	}
	// A Hue light has no mode of its own: white is a colour temperature, colour a hue and saturation.
	switch c.Mode {
	case "":
	case ModeWhite:
		if cur.Light != nil && !cur.Light.White || c.Color != nil {
			return s, errors.New("this light has no white mode, only colour")
		}
		if s.CT == nil && (cur.Light == nil || cur.Light.Temp) {
			t := 50
			if cur.Temp != nil {
				t = *cur.Temp
			}
			ct := hue.PctCT(t, ctLo, ctHi)
			s.CT = &ct
		}
	case ModeColour:
		if cur.Light != nil && !cur.Light.Colour || c.Temp != nil {
			return s, errors.New("this light has no colour mode, only white")
		}
		if s.Hue == nil {
			col := HSV{H: 0, S: 100}
			if cur.Color != nil {
				col = *cur.Color
			}
			h, sat := hue.DegHue(col.H), hue.PctSat(col.S)
			s.Hue, s.Sat = &h, &sat
		}
	default:
		return s, errors.New("Hue lights take on, brightness, colour temperature, colour and the white or colour mode")
	}
	if len(c.Values) > 0 || c.Position != nil || c.Locked != nil || c.Target != nil {
		return s, errors.New("Hue lights take on, brightness, colour temperature and colour")
	}
	if s.On == nil && s.Bri == nil && s.CT == nil && s.Hue == nil {
		return s, errors.New("nothing to change")
	}
	return s, nil
}

// hueControl changes a Hue light, room or zone, or recalls a scene (any command with on true).
func (m *Manager) hueControl(ctx context.Context, d Device, cur DeviceState, c Command) (DeviceState, error) {
	b, err := m.hueBridge(d)
	if err != nil {
		return cur, err
	}
	cl := m.hueClient(b)
	if d.Ref == "" {
		return cur, errors.New("no such Hue device")
	}
	ref := d.Ref[1:]
	switch d.Ref[0] {
	case 's':
		if c.On == nil || !*c.On {
			return cur, errors.New("a Hue scene can only be turned on")
		}
		group, scene, ok := strings.Cut(ref, "/")
		if !ok {
			return cur, errors.New("no such Hue scene")
		}
		if err := cl.SetGroup(ctx, group, hue.State{Scene: scene}); err != nil {
			return cur, err
		}
		st := DeviceState{ID: d.ID, Online: true, Via: "local", Text: "Last used " + m.now().Format("15:04")}
		m.setState(d, st)
		return st, nil
	case 'l':
		lo, hi := 153, 500
		m.hueCache.mu.Lock()
		if l, ok := m.hueCache.lights[b.ID][ref]; ok {
			lo, hi = l.CTRange()
		}
		m.hueCache.mu.Unlock()
		s, err := hueState(c, cur, lo, hi)
		if err != nil {
			return cur, err
		}
		if err := cl.SetLight(ctx, ref, s); err != nil {
			return cur, err
		}
	case 'g':
		s, err := hueState(c, cur, 153, 500)
		if err != nil {
			return cur, err
		}
		if err := cl.SetGroup(ctx, ref, s); err != nil {
			return cur, err
		}
	default:
		return cur, errors.New("no such Hue device")
	}
	// The bridge applies changes at once; read back what it says.
	st, err := m.hueRead(ctx, d)
	if err != nil {
		return cur, nil
	}
	return st, nil
}
