// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
)

// The settings file (PROTOCOL 59): this PC's settings as one JSON document, to keep, to edit or to have an AI agent
// write. Only the keys in settingKeys (settingskeys.go) are in it, and only those are taken from it; what opens this
// PC to others, holds a secret or runs a program never is (settingForbidden says why).
//
//   - GET /api/settings/file → {"orbit":"settings","version":1,"settings":{"island.media":true, …}}
//   - PUT /api/settings/file with that document (any part of it) → {ok, changes:[{key,from,to}], skipped:[{key,why}]};
//     ?dryRun=1 only says what would change. One invalid value and nothing is applied (400).
//   - GET /api/settings/prompt → {prompt}: what to paste to an AI agent so it writes one.
//
// A change goes through the very handlers the dashboard's own pages call, so it is checked the same and does the same.
// They run twice: first as a trial (cfgFor, trial), on a copy of the settings, which is how nothing is applied when one
// value is refused and how the changes are known; then for real.

const (
	settingsFileMax     = 256 << 10
	settingsFileVersion = 1
)

type trialKey struct{}

// cfgFor is the store a settings handler works on: this PC's, or a trial's copy.
func (s *Server) cfgFor(r *http.Request) *config.Store {
	if st, ok := r.Context().Value(trialKey{}).(*config.Store); ok {
		return st
	}
	return s.cfg
}

// trial: the request only tries a change out. A settings handler answers it once everything is checked and written to
// cfgFor, before it does anything else.
func trial(r *http.Request) bool {
	_, ok := r.Context().Value(trialKey{}).(*config.Store)
	return ok
}

// settingKey is one setting of the file.
type settingKey struct {
	key   string // its name in the file
	group string // the handler that changes it (settingGroups)
	path  string // where it is in that handler's body, with dots; a feature's switch: the feature's id
	kind  string // bool | int | number | text | list (of texts) | json
	vals  []string
	doc   string // what it does, for the agent
	get   func(s *Server, c config.Config) any
	// here says why this PC can't take v ("" = it can); with v nil: why it doesn't have the setting at all
	here func(s *Server, c config.Config, v any) string
	// apart: kept outside config.json (the shortcuts, the power saver), so a trial's copy doesn't show the change
	apart bool
}

// settingGroups are the handlers behind the keys, in the order they run (a later one may need what an earlier one set).
var settingGroups = []struct {
	id, method, path string
	handle           func(s *Server) http.HandlerFunc
	// fill completes the body from the settings as they are, for a handler that replaces a whole object
	fill func(c config.Config, body map[string]any, now time.Time)
}{
	{"config", "PUT", "/api/config", func(s *Server) http.HandlerFunc { return s.putConfig }, func(c config.Config, body map[string]any, _ time.Time) {
		if p, ok := body["popups"].(map[string]any); ok && p["quiet"] != nil {
			p["quiet"] = mergeJSON(quietWhole(c.Popups.Quiet), p["quiet"])
		}
	}},
	{"feature", "PUT", "/api/features", func(s *Server) http.HandlerFunc { return s.putFeature }, nil},
	{"clips", "PUT", "/api/clips/settings", func(s *Server) http.HandlerFunc { return s.putClipSettings }, nil},
	{"pcshots", "PUT", "/api/pc/screenshots", func(s *Server) http.HandlerFunc { return s.putPCShots }, nil},
	{"screenshots", "PUT", "/api/phone/screenshots", func(s *Server) http.HandlerFunc { return s.putScreenshots }, nil},
	{"sharemouse", "PUT", "/api/sharemouse", func(s *Server) http.HandlerFunc { return s.putShareMouse }, nil},
	{"devflow", "PUT", "/api/devflow", func(s *Server) http.HandlerFunc { return s.putDevFlow }, nil},
	{"vault", "PUT", "/api/vault/settings", func(s *Server) http.HandlerFunc { return s.vaultPutSettings }, nil},
	{"agents", "PUT", "/api/agent/settings", func(s *Server) http.HandlerFunc { return s.agentPutSettings }, func(c config.Config, body map[string]any, now time.Time) {
		if body["quiet"] != nil {
			body["quiet"] = mergeJSON(quietWhole(c.Agents.Quiet.Normal(now)), body["quiet"])
		}
	}},
	{"voice", "PUT", "/api/voice", func(s *Server) http.HandlerFunc { return s.putVoice }, nil},
	{"dictation", "PUT", "/api/voice/dictation", func(s *Server) http.HandlerFunc { return s.putDictation }, nil},
	{"voicekey", "PUT", "/api/voice/key", func(s *Server) http.HandlerFunc { return s.putVoiceKey }, nil},
	{"control", "PUT", "/api/app/control", func(s *Server) http.HandlerFunc { return s.putControl }, func(c config.Config, body map[string]any, _ time.Time) {
		if body["layout"] == nil {
			return
		}
		l := mergeJSON(jsonValue(controlLayoutOf(c)), body["layout"]).(map[string]any)
		if col, ok := l["colors"].(map[string]any); ok && col["accent"] == "" { // the theme's own
			delete(col, "accent")
		}
		body["layout"] = l
	}},
	{"deskclock", "PUT", "/api/app/deskclock", func(s *Server) http.HandlerFunc { return s.putDeskClock }, nil},
	{"music", "PUT", "/api/app/music", func(s *Server) http.HandlerFunc { return s.putMusic }, nil},
	{"coding", "PUT", "/api/coding", func(s *Server) http.HandlerFunc { return s.codingPut }, nil},
	{"wake", "PUT", "/api/meeting-wake", func(s *Server) http.HandlerFunc { return s.wakePut }, nil},
	{"privacy", "PUT", "/api/privacy", func(s *Server) http.HandlerFunc { return s.putPrivacy }, nil},
	{"saver", "PUT", "/api/saver", func(s *Server) http.HandlerFunc { return s.putSaver }, nil},
	{"shell", "PUT", "/api/app/shell", func(s *Server) http.HandlerFunc { return s.putShell }, nil},
}

// quietWhole is a quiet object with its times filled in, as JSON.
func quietWhole(q config.Quiet) any {
	q.From, q.To = cmp.Or(q.From, config.QuietFrom), cmp.Or(q.To, config.QuietTo)
	return jsonValue(q)
}

func controlLayoutOf(c config.Config) config.ControlLayout {
	if l := c.ControlScreen.Layout; l != nil {
		return *l
	}
	return config.DefaultControlLayout()
}

// jsonValue is v as JSON reads back: what a value in a file is compared with.
func jsonValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// mergeJSON lays over over base: objects member by member, anything else replaces.
func mergeJSON(base, over any) any {
	b, ok1 := base.(map[string]any)
	o, ok2 := over.(map[string]any)
	if !ok1 || !ok2 {
		return over
	}
	out := maps.Clone(b)
	for k, v := range o {
		out[k] = mergeJSON(out[k], v)
	}
	return out
}

type settingsDoc struct {
	Orbit    string         `json:"orbit"`
	Version  int            `json:"version"`
	Settings map[string]any `json:"settings"`
}

type settingChange struct {
	Key  string `json:"key"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

type settingSkip struct {
	Key string `json:"key"`
	Why string `json:"why"`
}

// settingsFileMu: one file is applied at a time.
var settingsFileMu sync.Mutex

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/settings/file", s.localOnly(s.getSettingsFile))
		s.mux.Handle("PUT /api/settings/file", s.localOnly(s.putSettingsFile))
		s.mux.Handle("GET /api/settings/prompt", s.localOnly(s.getSettingsPrompt))
	})
}

// settingsNow are the file's keys this PC has, with their values in c.
func (s *Server) settingsNow(c config.Config) map[string]any {
	out := map[string]any{}
	for _, k := range settingKeys {
		if k.here == nil || k.here(s, c, nil) == "" {
			out[k.key] = jsonValue(k.get(s, c))
		}
	}
	return out
}

func (s *Server) getSettingsFile(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, settingsDoc{Orbit: "settings", Version: settingsFileVersion, Settings: s.settingsNow(s.cfg.Get())})
}

// putSettingsFile: PUT /api/settings/file?dryRun=1.
func (s *Server) putSettingsFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, settingsFileMax)
	var doc settingsDoc
	if !decode(w, r, &doc) {
		return
	}
	switch {
	case doc.Orbit != "settings" || doc.Settings == nil:
		writeErr(w, http.StatusBadRequest, `that isn't an Orbithread settings file: it has "orbit": "settings" and an object "settings"`)
		return
	case doc.Version > settingsFileVersion:
		writeErr(w, http.StatusBadRequest, "that file is from a newer Orbithread: update Orbithread first")
		return
	}
	settingsFileMu.Lock()
	defer settingsFileMu.Unlock()
	c := s.cfg.Get()
	now := s.settingsNow(c)
	want, skipped := map[string]any{}, []settingSkip{}
	var bad string
	flattenSettings("", doc.Settings, func(k *settingKey, key string, v any) {
		switch {
		case k == nil:
			skipped = append(skipped, settingSkip{key, settingForbidden(key)})
			return
		case !settingKind(k, v):
			bad = cmp.Or(bad, key+": "+settingType(k))
			return
		}
		if why := settingHere(s, c, k, nil); why != "" {
			skipped = append(skipped, settingSkip{key, why})
		} else if reflect.DeepEqual(now[key], v) {
			want[key] = v // as it is: only put back should another key move it
		} else if why := settingHere(s, c, k, v); why != "" {
			skipped = append(skipped, settingSkip{key, why})
		} else {
			want[key] = v
		}
	})
	if bad != "" {
		writeErr(w, http.StatusBadRequest, bad)
		return
	}
	slices.SortFunc(skipped, func(a, b settingSkip) int { return cmp.Compare(a.Key, b.Key) })

	// Only what differs is sent. A setting that moves another one (the island's line and its edge) may undo what the
	// file says of that one: it is then sent as well, and tried again.
	send := map[string]bool{}
	for k, v := range want {
		if !reflect.DeepEqual(now[k], v) {
			send[k] = true
		}
	}
	after := now
	for range 4 {
		st := s.cfg.Trial()
		if msg := s.sendSettings(r, st, want, send); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
		after = s.settingsNow(st.Get())
		more := false
		for k, v := range want {
			if !send[k] && !settingByKey(k).apart && !reflect.DeepEqual(after[k], v) {
				send[k], more = true, true
			}
		}
		if !more {
			break
		}
	}
	changes := []settingChange{}
	for _, k := range settingKeys {
		to, ok := after[k.key]
		if k.apart && send[k.key] {
			to = want[k.key]
		}
		if from, had := now[k.key]; ok && had && !reflect.DeepEqual(from, to) {
			changes = append(changes, settingChange{k.key, from, to})
		}
	}
	if q := r.URL.Query().Get("dryRun"); (q == "" || q == "0" || q == "false") && len(send) > 0 {
		if msg := s.sendSettings(r, nil, want, send); msg != "" { // checked, so the disk or the system refused: back
			s.sendSettings(r, nil, now, send)
			writeErr(w, http.StatusInternalServerError, msg)
			return
		}
		logf("settings: %d changed from a settings file", len(changes))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changes": changes, "skipped": skipped})
}

// flattenSettings calls f for each setting in m: {"island.media": true} and {"island": {"media": true}} alike.
// k is nil for a key the file doesn't have.
func flattenSettings(prefix string, m map[string]any, f func(k *settingKey, key string, v any)) {
	for _, name := range slices.Sorted(maps.Keys(m)) {
		key, v := prefix+name, m[name]
		k := settingByKey(key)
		if sub, ok := v.(map[string]any); ok && k == nil && slices.ContainsFunc(settingKeys, func(x settingKey) bool { return strings.HasPrefix(x.key, key+".") }) {
			flattenSettings(key+".", sub, f)
			continue
		}
		f(k, key, v)
	}
}

func settingByKey(key string) *settingKey {
	if i := slices.IndexFunc(settingKeys, func(k settingKey) bool { return k.key == key }); i >= 0 {
		return &settingKeys[i]
	}
	return nil
}

func settingHere(s *Server, c config.Config, k *settingKey, v any) string {
	if k.here == nil {
		return ""
	}
	return k.here(s, c, v)
}

// settingKind reports whether v is the kind of value k takes, and one of its choices.
func settingKind(k *settingKey, v any) bool {
	switch k.kind {
	case "bool":
		_, ok := v.(bool)
		return ok
	case "int":
		n, ok := v.(float64)
		return ok && n == float64(int(n))
	case "number":
		_, ok := v.(float64)
		return ok
	case "text":
		t, ok := v.(string)
		return ok && (k.vals == nil || slices.Contains(k.vals, t))
	case "list":
		l, ok := v.([]any)
		return ok && !slices.ContainsFunc(l, func(x any) bool {
			t, ok := x.(string)
			return !ok || (k.vals != nil && !slices.Contains(k.vals, t))
		})
	}
	return v != nil
}

// settingType says what k takes, in words.
func settingType(k *settingKey) string {
	var vals []string
	for _, v := range k.vals {
		vals = append(vals, fmt.Sprintf("%q", v))
	}
	switch {
	case k.kind == "bool":
		return "true or false"
	case k.kind == "int":
		return "a whole number"
	case k.kind == "number":
		return "a number"
	case k.kind == "list" && vals != nil:
		return "a list of any of " + strings.Join(vals, ", ")
	case k.kind == "list":
		return "a list of texts"
	case k.kind == "json":
		return "as described"
	case vals != nil:
		return "one of " + strings.Join(vals, ", ")
	}
	return "a text"
}

// settingsReply keeps a handler's answer.
type settingsReply struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (r *settingsReply) Header() http.Header { return r.h }
func (r *settingsReply) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}
func (r *settingsReply) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// sendSettings gives vals' keys in send to their handlers, on st (a trial) or for real (nil); "" or what one of them
// refused with, where it stops.
func (s *Server) sendSettings(r *http.Request, st *config.Store, vals map[string]any, send map[string]bool) string {
	ctx := r.Context()
	if st != nil {
		ctx = context.WithValue(ctx, trialKey{}, st)
	}
	for _, g := range settingGroups {
		var bodies []map[string]any
		for _, k := range settingKeys {
			v, has := vals[k.key]
			switch {
			case k.group != g.id || !send[k.key] || !has:
			case g.id == "feature":
				bodies = append(bodies, map[string]any{"id": k.path, "on": v})
			default:
				if bodies == nil {
					bodies = []map[string]any{{}}
				}
				at, path := bodies[0], strings.Split(k.path, ".")
				for _, p := range path[:len(path)-1] {
					next, ok := at[p].(map[string]any)
					if !ok {
						next = map[string]any{}
						at[p] = next
					}
					at = next
				}
				at[path[len(path)-1]] = v
			}
		}
		for _, body := range bodies {
			if g.fill != nil {
				c := s.cfg.Get()
				if st != nil {
					c = st.Get()
				}
				g.fill(c, body, s.opt.Now())
			}
			b, _ := json.Marshal(body)
			req, err := http.NewRequestWithContext(ctx, g.method, g.path, bytes.NewReader(b))
			if err != nil {
				return err.Error()
			}
			req.RemoteAddr, req.Host = r.RemoteAddr, r.Host
			rep := &settingsReply{h: http.Header{}}
			g.handle(s)(rep, req)
			if rep.code >= 400 {
				var e struct{ Error string }
				_ = json.Unmarshal(rep.body.Bytes(), &e)
				return cmp.Or(e.Error, "refused")
			}
		}
	}
	return ""
}

// getSettingsPrompt: GET /api/settings/prompt.
func (s *Server) getSettingsPrompt(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"prompt": s.settingsPrompt()})
}

// settingsPrompt is the text for an AI agent: what to ask, what to give back, every key. The value a key has now is in
// it unless that is something the user wrote.
func (s *Server) settingsPrompt() string {
	c := s.cfg.Get()
	now := s.settingsNow(c)
	var b strings.Builder
	b.WriteString(`Help me set up Orbithread, the app that joins my computers and phones. Orbithread reads its settings from one JSON file, and I want you to write that file for me.

How to do it:
1. Ask me first. Find out what I use Orbithread for and what I want different: a few short questions at a time, in plain words, with choices where you can. Don't read the list below out to me and don't ask about every key.
2. When you know enough, say in a few lines what you will change, and ask me if that is right.
3. Then give me back exactly one JSON file in one code block, with nothing else in it:

{"orbit": "settings", "version": 1, "settings": {"island.media": true, "theme.mode": "dark"}}

Rules for the file:
- Use only keys from the list below, written exactly as they are there, and only values of the kind that is stated. One wrong value and Orbithread refuses the whole file.
- Put in only what should change. A key that isn't in the file stays as it is.
- Don't invent keys. Devices, permissions, networks, passwords, folders, commands and whatever lets another device see or control this PC are not in this file: tell me to change those in Orbithread itself.

I will paste the file into Orbithread (Settings, Settings file). Orbithread shows me what would change before anything does.

The settings (key: what it takes, what it does, what it is now):
`)
	for _, k := range settingKeys {
		v, ok := now[k.key]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s. %s", k.key, settingType(&k), k.doc)
		if k.kind != "json" && k.kind != "list" && (k.kind != "text" || k.vals != nil) {
			j, _ := json.Marshal(v)
			fmt.Fprintf(&b, " Now: %s.", j)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
