// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/home/tuya"
)

// Lights (PROTOCOL 54.11): many bulbs carry two sets of LEDs and two modes. In white mode the white LEDs are lit and
// brightness and warmth (colour temperature) apply; in colour mode the colour LEDs are lit and hue, saturation and
// brightness apply. Others have only one of the two. Each driver says which, from the device, in DeviceState.Light,
// and which mode the light is in, in DeviceState.Mode ("white" or "colour" when it is one of those).

// Light modes.
const (
	ModeWhite  = "white"
	ModeColour = "colour"
)

// LightCaps is what a light can do.
type LightCaps struct {
	Dim       bool `json:"dim,omitempty"`       // brightness can be set
	White     bool `json:"white,omitempty"`     // it has a white mode (white LEDs, or a white it makes by itself)
	Temp      bool `json:"temp,omitempty"`      // the white's warmth can be set
	Colour    bool `json:"colour,omitempty"`    // it has a colour mode
	KelvinMin int  `json:"kelvinMin,omitempty"` // the warmest white in kelvin, when the light says
	KelvinMax int  `json:"kelvinMax,omitempty"` // the coolest
}

// onlyMode is the mode of a light that has only one, or "".
func (c *LightCaps) onlyMode() string {
	switch {
	case c == nil || c.White && c.Colour:
		return ""
	case c.White:
		return ModeWhite
	case c.Colour:
		return ModeColour
	}
	return ""
}

// ---- Tuya ----

// tuyaLight is what a Tuya light can do, from its data points: a colour mode with colour_data, a white mode with
// bright_value or temp_value, warmth with temp_value; work_mode's range, when the model gives one, has the last word.
func tuyaLight(d Device) *LightCaps {
	if d.Kind != "light" {
		return nil
	}
	_, hasB := dpByCode(d, brightCodes...)
	_, hasT := dpByCode(d, tempCodes...)
	_, hasC := dpByCode(d, colourCodes...)
	wm, hasWM := dpByCode(d, "work_mode")
	can := func(m string) bool { return !hasWM || len(wm.Range) == 0 || slices.Contains(wm.Range, m) }
	c := LightCaps{White: (hasB || hasT) && can(ModeWhite), Colour: hasC && can(ModeColour)}
	c.Temp = hasT && c.White
	c.Dim = hasB && c.White || c.Colour
	if !c.White && !c.Colour {
		return nil
	}
	return &c
}

// The standard light data points (Tuya's "type A" bulbs number them 1–5, "type B" 20–24), for a light added by hand,
// which has no model from the cloud.
var (
	lightModelV1 = []tuya.DP{
		{ID: 1, Code: "switch_led", Type: "bool"},
		{ID: 2, Code: "work_mode", Type: "enum"},
		{ID: 3, Code: "bright_value", Type: "value", Min: fp(25), Max: fp(255)},
		{ID: 4, Code: "temp_value", Type: "value", Min: fp(0), Max: fp(255)},
		{ID: 5, Code: "colour_data", Type: "string"},
	}
	lightModelV2 = []tuya.DP{
		{ID: 20, Code: "switch_led", Type: "bool"},
		{ID: 21, Code: "work_mode", Type: "enum"},
		{ID: 22, Code: "bright_value_v2", Type: "value", Min: fp(10), Max: fp(1000)},
		{ID: 23, Code: "temp_value_v2", Type: "value", Min: fp(0), Max: fp(1000)},
		{ID: 24, Code: "colour_data_v2", Type: "string"},
	}
)

func fp(v float64) *float64 { return &v }

// withModel gives a light without a model the standard data points it reports (by number or, once read, by code), so
// its brightness, warmth and colour are known. Only the ones it reports: a white-only bulb gets no colour.
func withModel(d Device, vals map[string]any) Device {
	if len(d.DPs) > 0 || d.Kind != "light" || len(vals) == 0 {
		return d
	}
	pick := func(model []tuya.DP) []tuya.DP {
		var out []tuya.DP
		for _, dp := range model {
			_, byNum := vals[strconv.Itoa(dp.ID)]
			_, byCode := vals[dp.Code]
			if byNum || byCode {
				out = append(out, dp)
			}
		}
		return out
	}
	v2 := pick(lightModelV2)
	if slices.ContainsFunc(v2, func(dp tuya.DP) bool { return dp.ID != 20 }) {
		d.DPs = v2
		return d
	}
	v1 := pick(lightModelV1)
	if slices.ContainsFunc(v1, func(dp tuya.DP) bool { return dp.ID != 1 }) {
		d.DPs = v1
	}
	return d
}

// colourFormat is how a light's colour data point is written: "colour_data_v2" (h 0–360, s and v 0–1000) or
// "colour_data" (s and v 0–255). The code alone doesn't say: many "type B" bulbs (data points 20–24, brightness
// 10–1000) call it colour_data in their thing model and still take the 0–1000 form.
func colourFormat(d Device, code string) string {
	if code != "colour_data" {
		return code
	}
	if dp, ok := dpByCode(d, code); ok && dp.ID >= 20 {
		return "colour_data_v2"
	}
	if dp, ok := dpByCode(d, brightCodes...); ok && dp.Max != nil && *dp.Max > 255 {
		return "colour_data_v2"
	}
	return code
}

// modelCodes gives a cloud reading the names of the device's own model: for some bulbs the status API says temp_value_v2
// where the model (and so every command) says temp_value.
func modelCodes(d Device, vals map[string]any) map[string]any {
	out := maps.Clone(vals)
	for _, codes := range [][]string{brightCodes, tempCodes, colourCodes} {
		dp, ok := dpByCode(d, codes...)
		if !ok {
			continue
		}
		if _, has := vals[dp.Code]; has {
			continue
		}
		for _, c := range codes {
			if v, has := vals[c]; has {
				if _, own := dpByCode(d, c); !own {
					out[dp.Code] = v
					delete(out, c)
					break
				}
			}
		}
	}
	return out
}

// parseColour reads colour_data / colour_data_v2 as the cloud sends it (JSON: h 0–360, s and v 0–1000, or 0–255 for
// colour_data) or the bulb on the home network (hex: hhhhssssvvvv for v2, rrggbb0hhhssvv for colour_data).
func parseColour(code string, v any) (HSV, bool) {
	s, ok := v.(string)
	if !ok {
		return HSV{}, false
	}
	s = strings.TrimSpace(s)
	full := 1000.0
	if code == "colour_data" {
		full = 255
	}
	pct := func(x float64) int { return max(0, min(100, int(math.Round(x*100/full)))) }
	if strings.HasPrefix(s, "{") {
		var x struct{ H, S, V float64 }
		if json.Unmarshal([]byte(s), &x) != nil {
			return HSV{}, false
		}
		return HSV{H: max(0, min(360, int(math.Round(x.H)))), S: pct(x.S), V: pct(x.V)}, true
	}
	hex := func(part string) (float64, bool) {
		n, err := strconv.ParseUint(part, 16, 16) // at most 4 hex digits
		return float64(n), err == nil
	}
	var h, sat, val float64
	var ok1, ok2, ok3 bool
	switch {
	case len(s) == 12:
		h, ok1 = hex(s[0:4])
		sat, ok2 = hex(s[4:8])
		val, ok3 = hex(s[8:12])
	case len(s) == 14:
		h, ok1 = hex(s[6:10])
		sat, ok2 = hex(s[10:12])
		val, ok3 = hex(s[12:14])
	default:
		return HSV{}, false
	}
	if !ok1 || !ok2 || !ok3 {
		return HSV{}, false
	}
	if len(s) == 12 {
		full = 1000
	} else {
		full = 255
	}
	return HSV{H: max(0, min(360, int(h))), S: pct(sat), V: pct(val)}, true
}

// encodeColour writes a colour for colour_data / colour_data_v2: hex for the home network, JSON for the cloud.
func encodeColour(code string, c HSV, hex bool) string {
	h := max(0, min(360, c.H))
	s, v := max(0, min(100, c.S)), max(1, min(100, c.V))
	if code == "colour_data_v2" {
		if hex {
			return fmt.Sprintf("%04x%04x%04x", h, s*10, v*10)
		}
		b, _ := json.Marshal(map[string]int{"h": h, "s": s * 10, "v": v * 10})
		return string(b)
	}
	s255, v255 := (s*255+50)/100, (v*255+50)/100
	if hex {
		r, g, b := hsvRGB(h, s, v)
		return fmt.Sprintf("%02x%02x%02x%04x%02x%02x", r, g, b, h, s255, v255)
	}
	b, _ := json.Marshal(map[string]int{"h": h, "s": s255, "v": v255})
	return string(b)
}

// hsvRGB: h 0–360, s and v 0–100 → 8-bit red, green, blue.
func hsvRGB(h, s, v int) (r, g, b int) {
	S, V, H := float64(s)/100, float64(v)/100, float64(h%360)/60
	c := V * S
	x := c * (1 - math.Abs(math.Mod(H, 2)-1))
	m := V - c
	var R, G, B float64
	switch {
	case H < 1:
		R, G = c, x
	case H < 2:
		R, G = x, c
	case H < 3:
		G, B = c, x
	case H < 4:
		G, B = x, c
	case H < 5:
		R, B = x, c
	default:
		R, B = c, x
	}
	to := func(f float64) int { return int(math.Round((f + m) * 255)) }
	return to(R), to(G), to(B)
}

// localColours turns the colours in a command's data points (by number) into the hex the bulbs take on the home
// network, unless the bulb itself reported JSON there.
func localColours(d Device, cur DeviceState, num map[string]any) map[string]any {
	out := make(map[string]any, len(num))
	for k, v := range num {
		out[k] = v
		s, ok := v.(string)
		if !ok || !strings.HasPrefix(s, "{") {
			continue
		}
		code := ""
		if n, err := strconv.Atoi(k); err == nil {
			for _, dp := range d.DPs {
				if dp.ID == n {
					code = dp.Code
				}
			}
		}
		if !slices.Contains(colourCodes, code) {
			continue
		}
		if was, ok := cur.Values[code].(string); ok && strings.HasPrefix(strings.TrimSpace(was), "{") {
			continue
		}
		if c, ok := parseColour(colourFormat(d, code), s); ok {
			out[k] = encodeColour(colourFormat(d, code), c, true)
		}
	}
	return out
}

// thingColours turns the colours in a command's data points (by code) into the hex the bulb takes: the thing model's
// API passes a "string" data point on unchanged, and a bulb ignores JSON there. A "json" one keeps its JSON.
func thingColours(d Device, codes map[string]any) map[string]any {
	out := maps.Clone(codes)
	for _, code := range colourCodes {
		s, ok := codes[code].(string)
		if !ok || !strings.HasPrefix(s, "{") {
			continue
		}
		if dp, ok := dpByCode(d, code); ok && dp.Type == "json" {
			continue
		}
		if c, ok := parseColour(colourFormat(d, code), s); ok {
			out[code] = encodeColour(colourFormat(d, code), c, true)
		}
	}
	return out
}

// ---- Home Assistant ----

var haColourModes = []string{"hs", "xy", "rgb", "rgbw", "rgbww"}

// haLightCaps is what a Home Assistant light can do, from supported_color_modes.
func haLightCaps(a map[string]any) *LightCaps {
	modes, _ := a["supported_color_modes"].([]any)
	has := func(list ...string) bool {
		for _, m := range modes {
			if s, ok := m.(string); ok && slices.Contains(list, s) {
				return true
			}
		}
		return false
	}
	c := LightCaps{Colour: has(haColourModes...), Temp: has("color_temp"), Dim: has(append([]string{"brightness", "color_temp", "white"}, haColourModes...)...)}
	c.White = c.Temp || has("white", "brightness")
	if c.Temp {
		lo, hi := kelvinRange(a)
		c.KelvinMin, c.KelvinMax = int(lo), int(hi)
	}
	if !c.White && !c.Colour {
		return nil
	}
	return &c
}

// haLightMode is the mode a Home Assistant light is in, from color_mode ("" while it is off).
func haLightMode(a map[string]any) string {
	cm, _ := a["color_mode"].(string)
	switch {
	case cm == "color_temp" || cm == "white" || cm == "brightness" || cm == "onoff" && haLightCaps(a) != nil:
		return ModeWhite
	case slices.Contains(haColourModes, cm):
		return ModeColour
	}
	return ""
}

// lightValues adds a command's brightness, warmth, colour and white or colour mode to out (data points by code). The
// light ends in the mode asked for, white for a warmth, colour for a colour, otherwise the one it is in; brightness goes
// to that mode's LEDs: bright_value in white, the colour's V in colour. modeDone: c.Mode was a light mode, handled here.
func lightValues(d Device, st DeviceState, c Command, out map[string]any) (modeDone bool, err error) {
	lightMode := c.Mode == ModeWhite || c.Mode == ModeColour
	caps := tuyaLight(d)
	if c.Brightness == nil && c.Temp == nil && c.Color == nil && (!lightMode || caps == nil) {
		return false, nil
	}
	if c.Temp != nil && c.Color != nil || c.Temp != nil && c.Mode == ModeColour || c.Color != nil && c.Mode == ModeWhite {
		return false, errors.New("a warmth is for white and a colour for colour mode: set one of them")
	}
	mode := ModeWhite
	switch {
	case lightMode:
		mode = c.Mode
	case c.Color != nil:
		mode = ModeColour
	case c.Temp != nil:
	case st.Mode == ModeWhite || st.Mode == ModeColour:
		mode = st.Mode
	case caps.onlyMode() != "":
		mode = caps.onlyMode()
	}
	wm, hasWM := dpByCode(d, "work_mode")
	setMode := func(m string) error {
		if !hasWM {
			return nil
		}
		if len(wm.Range) > 0 && !slices.Contains(wm.Range, m) {
			return fmt.Errorf("%s has no %s mode", d.Name, m)
		}
		if c.Mode == m || c.Temp != nil || c.Color != nil || st.Mode != m {
			out[wm.Code] = m
		}
		return nil
	}
	if mode == ModeWhite {
		if caps != nil && !caps.White {
			return false, errors.New(d.Name + " has no white mode, only colour")
		}
		if c.Temp != nil {
			dp, ok := dpByCode(d, tempCodes...)
			if !ok {
				return false, errors.New(d.Name + " has no colour temperature")
			}
			out[dp.Code] = toRange(dp, *c.Temp)
		}
		if c.Brightness != nil {
			dp, ok := dpByCode(d, brightCodes...)
			if !ok {
				return false, errors.New(d.Name + " can't be dimmed")
			}
			out[dp.Code] = toRange(dp, *c.Brightness)
		}
		return lightMode, setMode(ModeWhite)
	}
	dp, ok := dpByCode(d, colourCodes...)
	if !ok || caps != nil && !caps.Colour {
		return false, errors.New(d.Name + " has no colour")
	}
	if c.Color != nil || c.Brightness != nil {
		hsv := HSV{H: 0, S: 100, V: 100}
		if c.Color != nil {
			hsv = *c.Color
		} else if st.Color != nil {
			hsv = *st.Color
		}
		if c.Brightness != nil {
			hsv.V = *c.Brightness
		}
		out[dp.Code] = encodeColour(colourFormat(d, dp.Code), hsv, false)
	}
	return lightMode, setMode(ModeColour)
}
