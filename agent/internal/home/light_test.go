// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"reflect"
	"testing"

	"orbit/internal/home/hue"
	"orbit/internal/home/tuya"
)

// Lights with two sets of LEDs (white and colour) and the ones with one: what each driver says they can do, which mode
// they are in, and what each command sends.

var (
	// a white-only bulb: brightness and warmth, no colour data point
	tuyaWhite = Device{ID: "w1", Name: "Hall", Kind: "light", DPs: []tuya.DP{
		{ID: 20, Code: "switch_led", Type: "bool"},
		{ID: 21, Code: "work_mode", Type: "enum", Range: []string{"white", "scene"}},
		{ID: 22, Code: "bright_value_v2", Type: "value", Min: f64(10), Max: f64(1000)},
		{ID: 23, Code: "temp_value_v2", Type: "value", Min: f64(0), Max: f64(1000)},
	}}
	// an RGB strip: colour only
	tuyaRGB = Device{ID: "c1", Name: "Strip", Kind: "light", DPs: []tuya.DP{
		{ID: 20, Code: "switch_led", Type: "bool"},
		{ID: 21, Code: "work_mode", Type: "enum", Range: []string{"colour", "scene", "music"}},
		{ID: 24, Code: "colour_data_v2", Type: "string"},
	}}
	// a dimmable bulb with no modes at all
	tuyaDim = Device{ID: "b1", Name: "Porch", Kind: "light", DPs: []tuya.DP{
		{ID: 1, Code: "switch_led", Type: "bool"},
		{ID: 3, Code: "bright_value", Type: "value", Min: f64(25), Max: f64(255)},
	}}
)

func TestTuyaLightCaps(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Device
		vals map[string]any
		caps *LightCaps
		mode string
	}{
		{"both, white mode", lamp, map[string]any{"switch_led": true, "work_mode": "white", "bright_value_v2": 505.0, "temp_value_v2": 300.0},
			&LightCaps{Dim: true, White: true, Temp: true, Colour: true}, "white"},
		{"both, colour mode", lamp, map[string]any{"switch_led": true, "work_mode": "colour", "colour_data_v2": `{"h":200,"s":800,"v":450}`},
			&LightCaps{Dim: true, White: true, Temp: true, Colour: true}, "colour"},
		{"both, scene mode", lamp, map[string]any{"work_mode": "scene"}, &LightCaps{Dim: true, White: true, Temp: true, Colour: true}, "scene"},
		{"white only", tuyaWhite, map[string]any{"work_mode": "white"}, &LightCaps{Dim: true, White: true, Temp: true}, "white"},
		{"colour only", tuyaRGB, map[string]any{"work_mode": "colour"}, &LightCaps{Dim: true, Colour: true}, "colour"},
		{"dimmable, no modes", tuyaDim, map[string]any{"switch_led": true}, &LightCaps{Dim: true, White: true}, "white"},
		{"a plug", Device{ID: "p", Kind: "plug", DPs: []tuya.DP{{ID: 1, Code: "switch_1", Type: "bool"}}}, map[string]any{"switch_1": true}, nil, ""},
	} {
		st := stateOf(tc.d, tc.vals)
		if !reflect.DeepEqual(st.Light, tc.caps) || st.Mode != tc.mode {
			t.Errorf("%s: caps %+v mode %q, want %+v %q", tc.name, st.Light, st.Mode, tc.caps, tc.mode)
		}
	}
	// in colour mode the brightness is the colour's V, not the white LEDs' bright_value
	st := stateOf(lamp, map[string]any{"work_mode": "colour", "bright_value_v2": 1000.0, "colour_data_v2": `{"h":200,"s":800,"v":450}`})
	if st.Brightness == nil || *st.Brightness != 45 {
		t.Errorf("colour-mode brightness %v", st.Brightness)
	}
	st = stateOf(lamp, map[string]any{"work_mode": "white", "bright_value_v2": 1000.0, "colour_data_v2": `{"h":200,"s":800,"v":450}`})
	if st.Brightness == nil || *st.Brightness != 100 {
		t.Errorf("white-mode brightness %v", st.Brightness)
	}
}

// A "type B" bulb whose thing model calls its data points bright_value, temp_value and colour_data (numbers 20–24)
// still takes colour in the 0–1000 form: a 0–255 colour is ignored by the bulb.
func TestTypeBColourWithPlainCodes(t *testing.T) {
	lamp := Device{ID: "b1", Name: "Smart Bulb", Kind: "light", Cloud: true, DPs: []tuya.DP{
		{ID: 20, Code: "switch_led", Type: "bool"},
		{ID: 21, Code: "work_mode", Type: "enum", Range: []string{"white", "colour", "scene", "music"}},
		{ID: 22, Code: "bright_value", Type: "value", Min: fp(10), Max: fp(1000)},
		{ID: 23, Code: "temp_value", Type: "value", Min: fp(0), Max: fp(1000)},
		{ID: 24, Code: "colour_data", Type: "string"},
	}}
	st := DeviceState{Mode: ModeWhite}
	vals, err := values(lamp, st, Command{Color: &HSV{H: 120, S: 100, V: 50}})
	if err != nil || vals["colour_data"] != `{"h":120,"s":1000,"v":500}` || vals["work_mode"] != ModeColour {
		t.Errorf("colour: %v %v", vals, err)
	}
	// the thing model's API hands the value to the bulb unchanged: hex there, JSON for the commands API (vals)
	if th := thingColours(lamp, vals); th["colour_data"] != "007803e801f4" || th["work_mode"] != ModeColour || vals["colour_data"] == th["colour_data"] {
		t.Errorf("through the thing model: %v (from %v)", th, vals)
	}
	temp := 70
	vals, err = values(lamp, st, Command{Temp: &temp})
	if err != nil || vals["temp_value"] != 700 || vals["work_mode"] != ModeWhite {
		t.Errorf("warmth: %v %v", vals, err)
	}
	got := stateOf(lamp, map[string]any{"work_mode": "colour", "colour_data": `{"h":120,"s":1000,"v":500}`})
	if got.Color == nil || *got.Color != (HSV{120, 100, 50}) {
		t.Errorf("read back %+v", got.Color)
	}
	// the status API can name the same data points with _v2: they are read under the model's names
	got = stateOf(lamp, modelCodes(lamp, map[string]any{"work_mode": "white", "bright_value_v2": 1000.0, "temp_value_v2": 200.0,
		"colour_data_v2": `{"h":120,"s":1000,"v":500}`}))
	if got.Brightness == nil || *got.Brightness != 100 || got.Temp == nil || *got.Temp != 20 || got.Color == nil || got.Values["temp_value"] != 200.0 {
		t.Errorf("read with _v2 names %+v", got)
	}
	v1 := Device{ID: "a1", Kind: "light", DPs: lightModelV1}
	if f := colourFormat(v1, "colour_data"); f != "colour_data" {
		t.Errorf("type A format %s", f)
	}
}

// Colour as the bulbs send it on the home network (hex) and through the cloud (JSON).
func TestTuyaColourFormats(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    any
		want HSV
	}{
		{"colour_data_v2", `{"h":120,"s":1000,"v":500}`, HSV{120, 100, 50}},
		{"colour_data_v2", "007803e801f4", HSV{120, 100, 50}},
		{"colour_data", `{"h":240,"s":255,"v":128}`, HSV{240, 100, 50}},
		{"colour_data", "0000ff00f0ff80", HSV{240, 100, 50}},
	} {
		got, ok := parseColour(tc.code, tc.v)
		if !ok || got != tc.want {
			t.Errorf("%s %v: %+v %v", tc.code, tc.v, got, ok)
		}
	}
	if _, ok := parseColour("colour_data_v2", "nonsense"); ok {
		t.Error("nonsense parsed")
	}
	if s := encodeColour("colour_data_v2", HSV{120, 100, 50}, true); s != "007803e801f4" {
		t.Errorf("v2 hex %s", s)
	}
	if s := encodeColour("colour_data", HSV{240, 100, 50}, true); s != "00008000f0ff80" {
		t.Errorf("v1 hex %s", s)
	}
	if s := encodeColour("colour_data_v2", HSV{120, 100, 50}, false); s != `{"h":120,"s":1000,"v":500}` {
		t.Errorf("v2 json %s", s)
	}
	// on the home network the colour goes as hex unless the bulb itself spoke JSON there
	vals := map[string]any{"24": `{"h":120,"s":1000,"v":500}`, "21": "colour"}
	if got := localColours(lamp, DeviceState{}, vals); got["24"] != "007803e801f4" || got["21"] != "colour" {
		t.Errorf("local hex %v", got)
	}
	jsonBulb := DeviceState{Values: map[string]any{"colour_data_v2": `{"h":1,"s":2,"v":3}`}}
	if got := localColours(lamp, jsonBulb, vals); got["24"] != `{"h":120,"s":1000,"v":500}` {
		t.Errorf("local json %v", got)
	}
}

func TestTuyaLightCommands(t *testing.T) {
	ip := func(v int) *int { return &v }
	white := DeviceState{Mode: "white", Light: &LightCaps{Dim: true, White: true, Temp: true, Colour: true}}
	colour := DeviceState{Mode: "colour", Color: &HSV{H: 200, S: 80, V: 45}, Light: white.Light}
	for _, tc := range []struct {
		name string
		d    Device
		cur  DeviceState
		c    Command
		want map[string]any
	}{
		{"brightness in white mode", lamp, white, Command{Brightness: ip(50)}, map[string]any{"bright_value_v2": 505}},
		{"brightness in colour mode keeps the colour", lamp, colour, Command{Brightness: ip(70)},
			map[string]any{"colour_data_v2": `{"h":200,"s":800,"v":700}`}},
		{"brightness, mode unknown", lamp, DeviceState{}, Command{Brightness: ip(50)}, map[string]any{"bright_value_v2": 505, "work_mode": "white"}},
		{"warmth puts it in white mode", lamp, colour, Command{Temp: ip(30)}, map[string]any{"temp_value_v2": 300, "work_mode": "white"}},
		{"warmth and brightness", lamp, colour, Command{Temp: ip(100), Brightness: ip(100)},
			map[string]any{"temp_value_v2": 1000, "bright_value_v2": 1000, "work_mode": "white"}},
		{"colour puts it in colour mode", lamp, white, Command{Color: &HSV{H: 10, S: 50, V: 100}},
			map[string]any{"colour_data_v2": `{"h":10,"s":500,"v":1000}`, "work_mode": "colour"}},
		{"colour at a brightness", lamp, white, Command{Color: &HSV{H: 10, S: 50, V: 100}, Brightness: ip(20)},
			map[string]any{"colour_data_v2": `{"h":10,"s":500,"v":200}`, "work_mode": "colour"}},
		{"mode white", lamp, colour, Command{Mode: "white"}, map[string]any{"work_mode": "white"}},
		{"mode colour", lamp, white, Command{Mode: "colour"}, map[string]any{"work_mode": "colour"}},
		{"mode colour with brightness", lamp, white, Command{Mode: "colour", Brightness: ip(60)},
			map[string]any{"work_mode": "colour", "colour_data_v2": `{"h":0,"s":1000,"v":600}`}},
		{"colour-only strip: brightness is V", tuyaRGB, DeviceState{Mode: "colour", Color: &HSV{H: 280, S: 80, V: 60}}, Command{Brightness: ip(30)},
			map[string]any{"colour_data_v2": `{"h":280,"s":800,"v":300}`}},
		{"white-only bulb: warmth", tuyaWhite, DeviceState{Mode: "white"}, Command{Temp: ip(0)}, map[string]any{"temp_value_v2": 0, "work_mode": "white"}},
		{"dimmable, no modes", tuyaDim, DeviceState{}, Command{Brightness: ip(100)}, map[string]any{"bright_value": 255}},
	} {
		got, err := values(tc.d, tc.cur, tc.c)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v %v, want %v", tc.name, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		d    Device
		c    Command
	}{
		{"colour on a white-only bulb", tuyaWhite, Command{Color: &HSV{H: 1, S: 1, V: 1}}},
		{"warmth on a colour-only strip", tuyaRGB, Command{Temp: ip(10)}},
		{"white mode on a colour-only strip", tuyaRGB, Command{Mode: "white"}},
		{"colour mode on a white-only bulb", tuyaWhite, Command{Mode: "colour"}},
	} {
		if v, err := values(tc.d, DeviceState{}, tc.c); err == nil {
			t.Errorf("%s accepted: %v", tc.name, v)
		}
	}
}

// A light added by hand has no model: the standard light data points are assumed for the numbers it reports.
func TestTuyaNoModel(t *testing.T) {
	bare := Device{ID: "h1", Name: "Hand", Kind: "light"}
	v2 := withModel(bare, map[string]any{"20": true, "21": "white", "22": 1000.0, "23": 0.0})
	st := stateOf(v2, byCode(v2, map[string]any{"20": true, "21": "white", "22": 1000.0, "23": 0.0}))
	if st.Light == nil || !st.Light.White || !st.Light.Temp || st.Light.Colour || st.Mode != "white" || st.Brightness == nil || *st.Brightness != 100 {
		t.Errorf("v2 white only: %+v %+v", st, st.Light)
	}
	v2c := withModel(bare, map[string]any{"20": true, "21": "colour", "22": 10.0, "23": 0.0, "24": "007803e801f4"})
	st = stateOf(v2c, byCode(v2c, map[string]any{"20": true, "21": "colour", "24": "007803e801f4"}))
	if st.Light == nil || !st.Light.Colour || !st.Light.White || st.Mode != "colour" || st.Color == nil || *st.Color != (HSV{120, 100, 50}) {
		t.Errorf("v2 both: %+v %+v", st, st.Light)
	}
	v1 := withModel(bare, map[string]any{"1": true, "2": "colour", "3": 255.0, "4": 0.0, "5": "0000ff00f0ff80"})
	st = stateOf(v1, byCode(v1, map[string]any{"1": true, "2": "colour", "3": 255.0, "4": 0.0, "5": "0000ff00f0ff80"}))
	if st.Light == nil || !st.Light.Colour || !st.Light.Temp || st.Mode != "colour" || st.Color == nil || st.Color.H != 240 {
		t.Errorf("v1: %+v %+v", st, st.Light)
	}
	n, err := byNumber(v1, map[string]any{"work_mode": "white"})
	if err != nil || n["2"] != "white" {
		t.Errorf("v1 by number %v %v", n, err)
	}
	// once read, the codes are known: the model is found from them too
	if again := withModel(bare, map[string]any{"switch_led": true, "bright_value_v2": 10.0}); len(again.DPs) != 2 {
		t.Errorf("from codes %+v", again.DPs)
	}
	if plug := withModel(Device{ID: "p", Kind: "plug"}, map[string]any{"1": true}); len(plug.DPs) != 0 {
		t.Error("a plug got a light model")
	}
}

func TestHueLightCaps(t *testing.T) {
	ip := func(v int) *int { return &v }
	bp := func(v bool) *bool { return &v }
	ext := hue.Light{Type: "Extended color light", State: hue.State{On: bp(true), Bri: ip(254), CT: ip(366), Hue: ip(8000), Sat: ip(140), ColorMode: "ct"}}
	ext.Capabilities.Control.CT = &struct {
		Min int `json:"min"`
		Max int `json:"max"`
	}{153, 500}
	ct := hue.Light{Type: "Color temperature light", State: hue.State{On: bp(true), Bri: ip(100), CT: ip(250), ColorMode: "ct"}}
	dim := hue.Light{Type: "Dimmable light", State: hue.State{On: bp(true), Bri: ip(100)}}
	col := hue.Light{Type: "Color light", State: hue.State{On: bp(true), Bri: ip(100), Hue: ip(100), Sat: ip(100), ColorMode: "hs"}}
	for _, tc := range []struct {
		name string
		l    hue.Light
		caps LightCaps
		mode string
	}{
		{"extended colour, in white", ext, LightCaps{Dim: true, White: true, Temp: true, Colour: true, KelvinMin: 2000, KelvinMax: 6536}, "white"},
		{"white ambiance", ct, LightCaps{Dim: true, White: true, Temp: true, KelvinMin: 2000, KelvinMax: 6536}, "white"},
		{"dimmable white", dim, LightCaps{Dim: true, White: true}, "white"},
		{"colour only", col, LightCaps{Dim: true, Colour: true}, "colour"},
	} {
		st := hueLightState("x", tc.l)
		if st.Light == nil || *st.Light != tc.caps || st.Mode != tc.mode {
			t.Errorf("%s: %+v %q", tc.name, st.Light, st.Mode)
		}
	}
	both := DeviceState{Temp: ip(25), Color: &HSV{H: 200, S: 80, V: 50}, Light: &LightCaps{Dim: true, White: true, Temp: true, Colour: true}}
	s, err := hueState(Command{Mode: "white"}, both, 153, 500)
	if err != nil || s.CT == nil || *s.CT != hue.PctCT(25, 153, 500) || s.Hue != nil {
		t.Errorf("mode white %+v %v", s, err)
	}
	s, err = hueState(Command{Mode: "colour"}, both, 153, 500)
	if err != nil || s.Hue == nil || *s.Hue != hue.DegHue(200) || *s.Sat != hue.PctSat(80) || s.CT != nil {
		t.Errorf("mode colour %+v %v", s, err)
	}
	s, err = hueState(Command{Temp: ip(0)}, both, 153, 500)
	if err != nil || s.CT == nil || *s.CT != 500 || s.Hue != nil {
		t.Errorf("warmth %+v %v", s, err)
	}
	if _, err := hueState(Command{Mode: "colour"}, DeviceState{Light: &LightCaps{Dim: true, White: true, Temp: true}}, 153, 500); err == nil {
		t.Error("colour mode on a white ambiance light")
	}
	if _, err := hueState(Command{Mode: "white"}, DeviceState{Light: &LightCaps{Dim: true, Colour: true}}, 153, 500); err == nil {
		t.Error("white mode on a colour-only light")
	}
	if _, err := hueState(Command{Mode: "disco"}, both, 153, 500); err == nil {
		t.Error("unknown mode")
	}
	// a room: what its last action says
	g := hueGroupState("g", hue.Group{State: hue.State{AnyOn: bp(true)}, Action: hue.State{Bri: ip(127), CT: ip(300), Hue: ip(0), Sat: ip(0), ColorMode: "hs"}})
	if g.Light == nil || !g.Light.Colour || !g.Light.Temp || g.Mode != "colour" || g.Color == nil {
		t.Errorf("group %+v %+v", g, g.Light)
	}
}

func TestHALightCaps(t *testing.T) {
	for _, tc := range []struct {
		name  string
		attrs map[string]any
		caps  *LightCaps
		mode  string
	}{
		{"colour and white, in white", map[string]any{"supported_color_modes": []any{"color_temp", "hs"}, "color_mode": "color_temp",
			"color_temp_kelvin": 2700.0, "min_color_temp_kelvin": 2000.0, "max_color_temp_kelvin": 6500.0, "brightness": 128.0},
			&LightCaps{Dim: true, White: true, Temp: true, Colour: true, KelvinMin: 2000, KelvinMax: 6500}, "white"},
		{"rgbww in colour", map[string]any{"supported_color_modes": []any{"color_temp", "rgbww"}, "color_mode": "rgbww", "hs_color": []any{30.0, 60.0}},
			&LightCaps{Dim: true, White: true, Temp: true, Colour: true, KelvinMin: 2000, KelvinMax: 6500}, "colour"},
		{"rgbw with a white channel", map[string]any{"supported_color_modes": []any{"rgbw", "white"}, "color_mode": "white"},
			&LightCaps{Dim: true, White: true, Colour: true}, "white"},
		{"colour only", map[string]any{"supported_color_modes": []any{"hs"}, "color_mode": "hs"}, &LightCaps{Dim: true, Colour: true}, "colour"},
		{"dimmable", map[string]any{"supported_color_modes": []any{"brightness"}, "color_mode": "brightness"}, &LightCaps{Dim: true, White: true}, "white"},
		{"on/off", map[string]any{"supported_color_modes": []any{"onoff"}, "color_mode": "onoff"}, nil, ""},
		{"off: no colour mode yet", map[string]any{"supported_color_modes": []any{"color_temp", "xy"}},
			&LightCaps{Dim: true, White: true, Temp: true, Colour: true, KelvinMin: 2000, KelvinMax: 6500}, ""},
	} {
		st := haLightCaps(tc.attrs)
		mode := haLightMode(tc.attrs)
		if !reflect.DeepEqual(st, tc.caps) || mode != tc.mode {
			t.Errorf("%s: %+v %q", tc.name, st, mode)
		}
	}
	d := Device{ID: "ha-light.x", Name: "X", Ref: "light.x", Source: SourceHA, Kind: "light"}
	attrs := map[string]any{"supported_color_modes": []any{"color_temp", "hs"}, "min_color_temp_kelvin": 2000.0, "max_color_temp_kelvin": 6500.0}
	cur := DeviceState{Temp: ptr(50), Color: &HSV{H: 120, S: 40, V: 80}, Brightness: ptr(80), Light: haLightCaps(attrs)}
	for _, tc := range []struct {
		name string
		c    Command
		want map[string]any
	}{
		{"mode white", Command{Mode: "white"}, map[string]any{"color_temp_kelvin": 4250}},
		{"mode colour", Command{Mode: "colour"}, map[string]any{"hs_color": []int{120, 40}}},
		{"warmth", Command{Temp: ptr(0)}, map[string]any{"color_temp_kelvin": 2000}},
		{"brightness", Command{Brightness: ptr(30)}, map[string]any{"brightness_pct": 30}},
	} {
		calls, err := haCalls(d, attrs, cur, tc.c)
		if err != nil || len(calls) != 1 || calls[0].service != "turn_on" {
			t.Errorf("%s: %+v %v", tc.name, calls, err)
			continue
		}
		data := calls[0].data
		delete(data, "entity_id")
		if !reflect.DeepEqual(data, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, data, tc.want)
		}
	}
	whiteCh := map[string]any{"supported_color_modes": []any{"rgbw", "white"}}
	calls, err := haCalls(d, whiteCh, DeviceState{Brightness: ptr(40), Light: haLightCaps(whiteCh)}, Command{Mode: "white"})
	if err != nil || len(calls) != 1 || calls[0].data["white"] != 102 {
		t.Errorf("white channel %+v %v", calls, err)
	}
	if _, err := haCalls(d, map[string]any{"supported_color_modes": []any{"hs"}}, DeviceState{Light: &LightCaps{Dim: true, Colour: true}}, Command{Mode: "white"}); err == nil {
		t.Error("white mode on a colour-only light")
	}
}
