// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/model"
)

// The shared list (web/ui/src/lib/shared/features.json): every feature a PC has is in features.go's table and the
// other way round; the words follow the rules every device's test checks.
type sharedFeature struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Line string   `json:"line"`
	On   []string `json:"on"`
}

func readSharedFeatures(t *testing.T) ([]sharedFeature, []map[string]json.RawMessage) {
	t.Helper()
	b, err := os.ReadFile("../../web/ui/src/lib/shared/features.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Features []json.RawMessage `json:"features"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var out []sharedFeature
	var raw []map[string]json.RawMessage
	for _, r := range doc.Features {
		var f sharedFeature
		var m map[string]json.RawMessage
		if json.Unmarshal(r, &f) != nil || json.Unmarshal(r, &m) != nil {
			t.Fatalf("feature %s", r)
		}
		out, raw = append(out, f), append(raw, m)
	}
	return out, raw
}

var pcOS = []string{"win", "mac", "linux"}

func TestFeaturesMatchTheSharedList(t *testing.T) {
	list, _ := readSharedFeatures(t)
	if len(list) < 20 {
		t.Fatalf("only %d features read", len(list))
	}
	listed := map[string]bool{}
	for _, f := range list {
		if listed[f.ID] {
			t.Errorf("%s listed twice", f.ID)
		}
		listed[f.ID] = true
		pc := slices.ContainsFunc(f.On, func(o string) bool { return slices.Contains(pcOS, o) })
		if pc && featureByID(f.ID) == nil {
			t.Errorf("%s is listed for a PC but has no switch in features.go", f.ID)
		}
		if !pc && featureByID(f.ID) != nil {
			t.Errorf("%s has a switch here but isn't listed for a PC", f.ID)
		}
	}
	for _, f := range features {
		if !listed[f.id] {
			t.Errorf("%s has a switch in features.go but isn't in features.json", f.id)
		}
	}
}

func TestFeatureWords(t *testing.T) {
	_, raw := readSharedFeatures(t)
	id := regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	devices := []string{"win", "mac", "linux", "android", "ios"}
	check := func(where, field, s string, max int) {
		switch {
		case s == "":
			t.Errorf("%s: no %s", where, field)
		case utf8.RuneCountInString(s) > max:
			t.Errorf("%s: %s %q is longer than %d", where, field, s, max)
		case strings.ContainsAny(s, `"'`):
			t.Errorf("%s: %s %q has straight quotes", where, field, s)
		case regexp.MustCompile(`(?i)dynamic island|pomodoro|\bthe app\b`).MatchString(s):
			t.Errorf("%s: %s %q uses a word the rules don't allow", where, field, s)
		case !regexp.MustCompile(`^[A-Z“]`).MatchString(s):
			t.Errorf("%s: %s %q doesn't start with a capital", where, field, s)
		case field == "line" && !strings.HasSuffix(s, "."):
			t.Errorf("%s: line %q doesn't end with a full stop", where, s)
		case field == "name" && strings.HasSuffix(s, "."):
			t.Errorf("%s: name %q ends with a full stop", where, s)
		}
	}
	for _, m := range raw {
		var f sharedFeature
		b, _ := json.Marshal(m)
		json.Unmarshal(b, &f)
		if !id.MatchString(f.ID) {
			t.Errorf("id %q isn't kebab-case", f.ID)
		}
		check(f.ID, "name", f.Name, 28)
		check(f.ID, "line", f.Line, 90)
		if len(f.On) == 0 || slices.ContainsFunc(f.On, func(o string) bool { return !slices.Contains(devices, o) }) {
			t.Errorf("%s: on %v", f.ID, f.On)
		}
		for k, v := range m {
			switch k {
			case "id", "name", "line", "on":
				continue
			}
			if !slices.Contains(devices, k) {
				t.Errorf("%s: unknown field %q", f.ID, k)
				continue
			}
			var per map[string]string
			if json.Unmarshal(v, &per) != nil {
				t.Errorf("%s: %s isn't an object of words", f.ID, k)
			}
			for pk, pv := range per {
				switch pk {
				case "name":
					check(f.ID+"."+k, "name", pv, 28)
				case "line":
					check(f.ID+"."+k, "line", pv, 90)
				default:
					t.Errorf("%s.%s: unknown field %q", f.ID, k, pk)
				}
			}
		}
	}
}

// A config the current build wrote (no featuresOff, no privacy.off) behaves as before: every feature without a switch
// of its own is on, and the others are what their own settings say. The two whose default changed are on: screenshots
// to the other devices and the downloads watcher (their old off wasn't stored).
func TestFeaturesKeepTodaysBehaviour(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.json"
	old := `{"id":"pc1","name":"Desk","kind":"pc","port":47800,"notify":true,"clipboardSync":true,
		"labs":{"screen":false},"modules":{"calls":true,"notifications":false,"remote":true},
		"island":{"media":true},"voice":{"enabled":false,"claude":{"enabled":false},"meeting":{},"dictation":{}},
		"privacy":{"autoOff":true},"devices":[]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := st.Get()
	if c.FeaturesOff != nil || c.Privacy.Off || c.Privacy.Paused(time.Now()) {
		t.Fatalf("loaded %+v %+v", c.FeaturesOff, c.Privacy)
	}
	s := &Server{opt: Options{}}
	got := s.offFeatures(c)
	want := []string{"notifications", "screen", "voice", "dictation", "claude", "sharemouse", "coding", "home", "music", "commands"} // sharemouse, coding, home, music, commands: off until turned on (PROTOCOL 51, 53, 54, 58, 57)
	if !slices.Equal(got, want) {
		t.Errorf("off after loading an old config: %v, want %v", got, want)
	}
	if on := s.onFeatures(c); len(on)+len(got) != len(features) || slices.ContainsFunc(on, func(id string) bool { return slices.Contains(got, id) }) {
		t.Errorf("on %v and off %v don't split the features", on, got)
	}
	for _, f := range features {
		if f.get == nil && !f.shell && !s.featureOnIn(&f, c) {
			t.Errorf("%s is off in an old config", f.id)
		}
	}
}

func TestFeatureSwitches(t *testing.T) {
	e := newEnv(t, nil)
	list := func() map[string]bool {
		w := e.req("GET", "/api/features", local, testKey, "")
		var r struct{ Features []featureView }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
			t.Fatalf("features: %d %s", w.Code, w.Body)
		}
		out := map[string]bool{}
		for _, f := range r.Features {
			out[f.ID] = f.On
		}
		return out
	}
	if l := list(); !l["files"] || !l["find"] || !l["calls"] || len(l) != len(features) {
		t.Fatalf("defaults %v", l)
	}
	if w := e.req("GET", "/api/features", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("another device read the switches: %d", w.Code)
	}
	if w := e.req("PUT", "/api/features", local, testKey, `{"id":"nope","on":false}`); w.Code != 400 {
		t.Errorf("unknown feature: %d", w.Code)
	}
	// a new switch: config.featuresOff, the routes refuse, the setting comes back
	if w := e.req("PUT", "/api/features", local, testKey, `{"id":"files","on":false}`); w.Code != 200 || list()["files"] {
		t.Fatalf("files off: %d %s", w.Code, w.Body)
	}
	if got := e.cfg.Get().FeaturesOff; !slices.Equal(got, []string{"files"}) {
		t.Errorf("featuresOff %v", got)
	}
	for _, p := range []string{"/api/files/abc", "/api/uploads/x"} {
		if w := e.req("GET", p, tsPeer, testKey, ""); w.Code != 403 || errorOf(t, w) != "module off" {
			t.Errorf("%s while files is off: %d %s", p, w.Code, w.Body)
		}
	}
	if w := e.req("GET", "/api/transfers", local, testKey, ""); w.Code != 403 || errorOf(t, w) != "module off" { // the dashboard's own
		t.Errorf("/api/transfers while files is off: %d %s", w.Code, w.Body)
	}
	// only a caller that may call learns it's off: a wrong key still gets 401
	if w := e.req("GET", "/api/files/abc", tsPeer, "wrong-key", ""); w.Code != 401 {
		t.Errorf("an unpaired caller learned files is off: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("another feature's route: %d", w.Code)
	}
	e.req("PUT", "/api/features", local, testKey, `{"id":"files","on":true}`)
	if e.cfg.Get().FeaturesOff != nil || !list()["files"] {
		t.Errorf("files back on: %v", e.cfg.Get().FeaturesOff)
	}
	// a feature with its own switch: that setting changes, nothing beside it
	e.req("PUT", "/api/features", local, testKey, `{"id":"calls","on":false}`)
	if c := e.cfg.Get(); c.Modules.Calls || c.FeaturesOff != nil || list()["calls"] {
		t.Errorf("calls off: %+v %v", c.Modules, c.FeaturesOff)
	}
	if w := e.req("GET", "/api/calls", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("calls route while off: %d", w.Code)
	}
	e.req("PUT", "/api/features", local, testKey, `{"id":"island","on":false}`)
	if e.cfg.Get().Island.Media {
		t.Error("island stays on")
	}
	// the config event carries what is off
	if ev := e.srv.configEvent(e.cfg.Get()); !slices.Contains(ev.Off, "calls") || !slices.Contains(ev.Off, "island") || slices.Contains(ev.Off, "files") {
		t.Errorf("event off %v", ev.Off)
	}
}

func TestFeatureMessagesAndActions(t *testing.T) {
	e := newEnv(t, nil)
	e.phoneAuth(t, "android-1")
	rang := func() int {
		n := 0
		for _, c := range e.exec.got() {
			if strings.HasPrefix(c, model.MsgRing) {
				n++
			}
		}
		return n
	}
	e.req("PUT", "/api/features", local, testKey, `{"id":"find","on":false}`)
	e.msg(t, model.Msg{ID: "r1", Type: model.MsgRing, From: "peer1", To: "self1"}, nil) // accepted …
	if rang() != 0 {
		t.Errorf("rang while Find my devices is off: %v", e.exec.got()) // … and dropped
	}
	if w := e.req("POST", "/api/action", local, testKey, `{"action":"ring"}`); w.Code != 403 {
		t.Errorf("ring action while off: %d %s", w.Code, w.Body)
	}
	e.req("PUT", "/api/features", local, testKey, `{"id":"find","on":true}`)
	e.msg(t, model.Msg{ID: "r2", Type: model.MsgRing, From: "peer1", To: "self1"}, nil)
	if rang() != 1 {
		t.Errorf("didn't ring with it back on: %v", e.exec.got())
	}
	// a shared file is the files feature's, shared text the clipboard's
	e.req("PUT", "/api/features", local, testKey, `{"id":"files","on":false}`)
	if e.srv.msgFeatureOn(model.Msg{Type: model.MsgShare, Body: body(model.ShareBody{Kind: "file"})}) {
		t.Error("a file share while files is off")
	}
	if !e.srv.msgFeatureOn(model.Msg{Type: model.MsgShare, Body: body(model.ShareBody{Kind: "text", Text: "hi"})}) {
		t.Error("shared text dropped with files off")
	}
	// the island leaves off the shortcuts of features that are off; the island won't run them either
	hs := []config.HomeShortcut{{ID: "find", Label: "Find phone"}, {ID: "lockall", Label: "Lock all"}, {ID: "focus", Label: "Focus"}}
	e.req("PUT", "/api/features", local, testKey, `{"id":"find","on":false}`)
	if got := islandShortcuts(hs, e.srv.featureOn); len(got) != 2 || got[0].ID != "lockall" {
		t.Errorf("island shortcuts %+v", got)
	}
	if err := e.srv.RunHomeShortcut("find"); err == nil || !strings.Contains(err.Error(), "Features") {
		t.Errorf("find shortcut while off: %v", err)
	}
}

func TestFeaturePaths(t *testing.T) {
	for path, want := range map[string]string{
		"/api/devices/p1/mirror/stream": "phone-screen", "/api/devices/p1/adb/pair": "phone-screen", "/api/devices/p1/action": "",
		"/api/files": "files", "/api/filesx": "", "/api/x/v1/vault/notes": "notes", "/api/vault": "notes",
		"/api/x/v1/agent/messages": "agents", "/api/x/v1/notify": "", "/api/agentlink": "agents", "/api/agent/messages": "agents",
		"/api/voice/meeting/toggle": "meetings", "/api/voice": "", "/api/timers/t1": "", "/api/calendar": "calendar",
		"/api/devices/p1/dnd": "sync", "/api/rules/log": "automation", "/api/leave/prefs": "", "/api/extensions/add": "", "/api/focus": "",
		"/api/left-behind": "alerts", "/api/usage": "",
	} {
		if got := pathFeature(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// The shown features and their groups (features.json "shownFeatures" and "featureGroups"): how the dashboard and the
// phones present the switches above, several to a feature. They change nothing here (every id keeps its switch and its
// gating), but every device reads them, so the file must hold together: every id is a part of exactly one shown
// feature, every shown feature is in exactly one group, a feature's main parts are its parts, and the words follow the
// same rules as the switches'.
type shownFeature struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Line  string   `json:"line"`
	Parts []string `json:"parts"`
	Main  []string `json:"main"`
}

type featureGroup struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Line     string   `json:"line"`
	Features []string `json:"features"`
}

func TestShownFeatures(t *testing.T) {
	b, err := os.ReadFile("../../web/ui/src/lib/shared/features.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Shown  []json.RawMessage `json:"shownFeatures"`
		Always []string          `json:"alwaysOn"` // no switch on any page: on unless a settings file says otherwise
		Groups []featureGroup    `json:"featureGroups"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	list, _ := readSharedFeatures(t)
	if len(doc.Shown) < 10 || len(doc.Groups) < 5 {
		t.Fatalf("only %d shown features and %d groups read", len(doc.Shown), len(doc.Groups))
	}
	owner := map[string]string{}
	shown := map[string]bool{}
	devices := []string{"win", "mac", "linux", "android", "ios"}
	words := func(where, field, s string, max int) {
		switch {
		case utf8.RuneCountInString(s) > max:
			t.Errorf("%s: %s %q is longer than %d", where, field, s, max)
		case strings.ContainsAny(s, `"'`):
			t.Errorf("%s: %s %q has straight quotes", where, field, s)
		case !regexp.MustCompile(`^[A-Z“]`).MatchString(s):
			t.Errorf("%s: %s %q doesn't start with a capital", where, field, s)
		case field == "line" && !strings.HasSuffix(s, "."):
			t.Errorf("%s: line %q doesn't end with a full stop", where, s)
		case regexp.MustCompile(`(?i)\b(merged|part|pack|module)\b`).MatchString(s):
			t.Errorf("%s: %s %q uses a word the UI never shows", where, field, s)
		}
	}
	for _, raw := range doc.Shown {
		var s shownFeature
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &s) != nil || json.Unmarshal(raw, &m) != nil {
			t.Fatalf("shown feature %s", raw)
		}
		if shown[s.ID] {
			t.Errorf("shown feature %s listed twice", s.ID)
		}
		shown[s.ID] = true
		if !slices.Contains(s.Parts, s.ID) {
			t.Errorf("%s: its id isn't one of its parts %v (old links name a part)", s.ID, s.Parts)
		}
		for _, p := range s.Parts {
			if o, ok := owner[p]; ok {
				t.Errorf("%s is a part of %s and %s", p, o, s.ID)
			}
			owner[p] = s.ID
		}
		for _, p := range s.Main {
			if !slices.Contains(s.Parts, p) {
				t.Errorf("%s: main %s isn't one of its parts", s.ID, p)
			}
		}
		if len(s.Parts) > 1 && (s.Name == "" || s.Line == "") {
			t.Errorf("%s: a feature of several parts needs its own name and line", s.ID)
		}
		if s.Name != "" {
			words(s.ID, "name", s.Name, 28)
		}
		if s.Line != "" {
			words(s.ID, "line", s.Line, 90)
		}
		for k, v := range m {
			switch k {
			case "id", "name", "line", "parts", "main":
				continue
			}
			if !slices.Contains(devices, k) {
				t.Errorf("%s: unknown field %q", s.ID, k)
				continue
			}
			var per map[string]string
			if json.Unmarshal(v, &per) != nil {
				t.Errorf("%s: %s isn't an object of words", s.ID, k)
			}
			for pk, pv := range per {
				switch pk {
				case "name":
					words(s.ID+"."+k, "name", pv, 28)
				case "line":
					words(s.ID+"."+k, "line", pv, 90)
				default:
					t.Errorf("%s.%s: unknown field %q", s.ID, k, pk)
				}
			}
		}
	}
	for _, id := range doc.Always {
		if owner[id] != "" || featureByID(id) == nil {
			t.Errorf("always on %s: part of %q", id, owner[id])
		}
		owner[id] = id
	}
	for _, f := range list {
		if owner[f.ID] == "" {
			t.Errorf("%s isn't a part of any shown feature", f.ID)
		}
	}
	for p := range owner {
		if !slices.ContainsFunc(list, func(f sharedFeature) bool { return f.ID == p }) {
			t.Errorf("part %s (of %s) isn't in features", p, owner[p])
		}
	}
	// a part this PC has is one of features.go's switches, so a shown feature's switch only ever sends known ids
	for _, f := range features {
		if owner[f.id] == "" {
			t.Errorf("%s has a switch here but no shown feature", f.id)
		}
	}
	grouped := map[string]string{}
	for _, g := range doc.Groups {
		if g.ID == "" || g.Name == "" || g.Line == "" || len(g.Features) == 0 {
			t.Errorf("group %+v", g)
		}
		words("group "+g.ID, "line", g.Line, 120)
		for _, id := range g.Features {
			if o, ok := grouped[id]; ok {
				t.Errorf("%s is in groups %s and %s", id, o, g.ID)
			}
			grouped[id] = g.ID
			if !shown[id] {
				t.Errorf("group %s names %s, which isn't a shown feature", g.ID, id)
			}
		}
	}
	for id := range shown {
		if grouped[id] == "" {
			t.Errorf("shown feature %s is in no group", id)
		}
	}
}

// Other devices learn what is on here from GET /api/status "features" (Home's "9 of 14 features on" on their tile).
func TestStatusCarriesFeatures(t *testing.T) {
	e := newEnv(t, nil)
	e.req("PUT", "/api/features", local, testKey, `{"id":"files","on":false}`)
	var st model.Status
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Features == nil {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	if !slices.Contains(st.Features.Off, "files") || slices.Contains(st.Features.On, "files") || len(st.Features.On)+len(st.Features.Off) != len(features) {
		t.Errorf("features %+v", st.Features)
	}
}

// Home's "Set up Orbit" bar is remembered by the PC (config "setupBar"), only from this PC's dashboard, its decided
// features cleaned.
func TestSetupBarRemembered(t *testing.T) {
	e := newEnv(t, nil)
	if w := e.req("PUT", "/api/config", local, testKey, `{"setupBar":{"later":true,"seen":["files","files","Bad id","calls",""]}}`); w.Code != 200 {
		t.Fatalf("PUT setupBar: %d %s", w.Code, w.Body)
	}
	if b := e.cfg.Get().SetupBar; !b.Later || b.Done || !slices.Equal(b.Seen, []string{"files", "calls"}) {
		t.Errorf("setupBar %+v", b)
	}
	if w := e.req("PUT", "/api/config", local, testKey, `{"name":"Desk"}`); w.Code != 200 || !e.cfg.Get().SetupBar.Later {
		t.Error("another setting cleared setupBar")
	}
	var c struct {
		SetupBar config.SetupBar `json:"setupBar"`
	}
	if w := e.req("GET", "/api/config", local, testKey, ""); json.Unmarshal(w.Body.Bytes(), &c) != nil || !c.SetupBar.Later {
		t.Errorf("GET /api/config: %s", w.Body)
	}
	e.req("PUT", "/api/config", local, testKey, `{"setupBar":{"done":true}}`)
	if b := e.cfg.Get().SetupBar; !b.Done || b.Later || b.Seen != nil {
		t.Errorf("done %+v", b)
	}
	if w := e.req("PUT", "/api/config", tsPeer, testKey, `{"setupBar":{}}`); w.Code == 200 || !e.cfg.Get().SetupBar.Done {
		t.Errorf("a paired device changed setupBar: %d", w.Code)
	}
}
