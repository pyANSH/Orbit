// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/home"
	"orbit/internal/model"
)

// newHomeTestSrv is a test server whose Home keeps its files in a temp folder and its secrets in memory.
func newHomeTestSrv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldVault := homeDir, homeVault
	homeDir, homeVault = func() string { return dir }, nil
	e := newEnv(t, nil)
	t.Cleanup(func() {
		e.srv.homeStop()
		homeDir, homeVault = oldDir, oldVault
	})
	return e
}

func homeFeatureOn(t *testing.T, e *env) {
	t.Helper()
	if w := e.req("PUT", "/api/features", local, testKey, `{"id":"home","on":true}`); w.Code != 200 {
		t.Fatalf("feature on: %d %s", w.Code, w.Body)
	}
}

func homeGetView(t *testing.T, e *env) homeView {
	t.Helper()
	w := e.req("GET", "/api/home", local, testKey, "")
	var v homeView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("GET /api/home: %d %s", w.Code, w.Body)
	}
	return v
}

func TestHomeOffByDefault(t *testing.T) {
	e := newHomeTestSrv(t)
	for _, p := range []string{"/api/home", "/api/home/state", "/api/home/clips"} {
		if w := e.req("GET", p, local, testKey, ""); w.Code != 403 || errorOf(t, w) != "module off" {
			t.Errorf("GET %s while off: %d %s", p, w.Code, w.Body)
		}
	}
	e.srv.homeSync()
	if h := e.srv.homeSt(); h.mgr != nil && h.mgr.Running() {
		t.Error("Home runs while its feature is off")
	}
}

func TestHomeDevicesScenesAndAccess(t *testing.T) {
	e := newHomeTestSrv(t)
	homeFeatureOn(t, e)
	v := homeGetView(t, e)
	if !v.On || !v.Running || v.Tuya == nil || len(v.Regions) == 0 || v.Recording.PostSec != 30 || v.ScreenOff.Minutes != 5 {
		t.Fatalf("view %+v", v)
	}
	// a device by hand: checked, its key kept out of every answer
	bad := []string{
		`{"id":"x","name":"Lamp"}`,
		`{"id":"bf0123456789abcdef","name":"Lamp","ip":"8.8.8.8"}`,
		`{"id":"bf0123456789abcdef","name":"Lamp","version":"9.9"}`,
		`{"id":"bf0123456789abcdef","name":"Lamp","localKey":"short"}`,
	}
	for _, b := range bad {
		if w := e.req("POST", "/api/home/devices", local, testKey, b); w.Code != 400 {
			t.Errorf("POST %s: %d %s", b, w.Code, w.Body)
		}
	}
	const key = "k3yk3yk3yk3yk3yk" // forge:allow-secret (a made-up local key)
	w := e.req("POST", "/api/home/devices", local, testKey,
		`{"id":"bf0123456789abcdef","name":"Lamp","ip":"192.168.1.20","version":"3.3","category":"dj","localKey":"`+key+`"}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), key) {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	v = homeGetView(t, e)
	if len(v.Devices) != 1 || !v.Devices[0].HasKey || v.Devices[0].Kind != "light" || v.Devices[0].IP != "192.168.1.20" {
		t.Fatalf("devices %+v", v.Devices)
	}
	if w := e.req("POST", "/api/home/devices", local, testKey, `{"id":"bf0123456789abcdef","name":"Again"}`); w.Code != 400 {
		t.Errorf("duplicate: %d", w.Code)
	}
	// controls: checked before the device is tried
	if w := e.req("POST", "/api/home/devices/bf0123456789abcdef/control", local, testKey, `{}`); w.Code != 400 {
		t.Errorf("empty control: %d", w.Code)
	}
	if w := e.req("POST", "/api/home/devices/bf0123456789abcdef/control", local, testKey, `{"brightness":140}`); w.Code != 400 {
		t.Errorf("brightness 140: %d", w.Code)
	}
	if w := e.req("POST", "/api/home/devices/nope/control", local, testKey, `{"on":true}`); w.Code != 404 {
		t.Errorf("unknown device: %d %s", w.Code, w.Body)
	}
	// scenes
	if w := e.req("PUT", "/api/home/scenes", local, testKey, `{"scenes":[{"name":"Movie","steps":[{"device":"nope","set":{"on":false}}]}]}`); w.Code != 400 {
		t.Errorf("scene with an unknown device: %d", w.Code)
	}
	if w := e.req("PUT", "/api/home/scenes", local, testKey, `{"scenes":[{"name":"Movie","steps":[{"device":"bf0123456789abcdef","set":{}}]}]}`); w.Code != 400 {
		t.Errorf("scene setting nothing: %d", w.Code)
	}
	w = e.req("PUT", "/api/home/scenes", local, testKey, `{"scenes":[{"name":"Movie","steps":[{"device":"bf0123456789abcdef","set":{"brightness":20}}]}]}`)
	if w.Code != 200 {
		t.Fatalf("scenes: %d %s", w.Code, w.Body)
	}
	if v = homeGetView(t, e); len(v.Scenes) != 1 || !strings.HasPrefix(v.Scenes[0].ID, "s") {
		t.Fatalf("scenes %+v", v.Scenes)
	}
	// a paired device uses Home but can't set it up, and never sees addresses or keys
	if w := e.req("GET", "/api/home", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("peer GET /api/home: %d", w.Code)
	}
	if w := e.req("POST", "/api/home/devices", tsPeer, testKey, `{"id":"bf0000000000","name":"X"}`); w.Code != 403 {
		t.Errorf("peer adds a device: %d", w.Code)
	}
	w = e.req("GET", "/api/home/state", tsPeer, testKey, "")
	var pv homeView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &pv) != nil || len(pv.Devices) != 1 || pv.Tuya != nil || pv.Drive != nil ||
		pv.Devices[0].DPs != nil || strings.Contains(w.Body.String(), key) {
		t.Errorf("peer state: %d %s", w.Code, w.Body)
	}
	e.setPerm("peer1", auth.PermHome, auth.Deny)
	if w := e.req("GET", "/api/home/state", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("peer without the home permission: %d", w.Code)
	}
	// deleting the device drops it from the scene and forgets its key
	if w := e.req("DELETE", "/api/home/devices/bf0123456789abcdef", local, testKey, ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	st := e.srv.homeSt().store
	if st.HasSecret(home.SecretDeviceKey("bf0123456789abcdef")) || len(st.Get().Scenes[0].Steps) != 0 {
		t.Error("the deleted device's key or scene step stayed")
	}
}

func TestHomeCamerasAndClips(t *testing.T) {
	e := newHomeTestSrv(t)
	homeFeatureOn(t, e)
	// only cameras on the home network
	for _, host := range []string{"8.8.8.8", "example.com", "127.0.0.1", "169.254.169.254:80/latest"} {
		w := e.req("POST", "/api/home/cameras", local, testKey, `{"host":"`+host+`","user":"admin","password":"x"}`)
		if w.Code == 200 || strings.Contains(w.Body.String(), `"password"`) {
			t.Errorf("camera at %s: %d %s", host, w.Code, w.Body)
		}
	}
	st := e.srv.homeSt().store
	st.Update(func(c *home.Config) error {
		c.Cameras = append(c.Cameras, home.Camera{ID: "c0a1b2c3d", Name: "Door", Host: "10.254.254.254", User: "admin", Record: "main",
			Sub: home.Stream{URI: "rtsp://10.254.254.254:5543/live/channel1", Codec: "H264", Width: 640, Height: 360}})
		return nil
	})
	st.SetSecrets(map[string]string{home.SecretCamera("c0a1b2c3d"): "hunter2-not-real"})
	v := homeGetView(t, e)
	if len(v.Cameras) != 1 || !v.Cameras[0].HasPass || v.Cameras[0].Live.Width != 640 || strings.Contains(fmtJSON(v), "rtsp://") ||
		strings.Contains(fmtJSON(v), "hunter2") {
		t.Fatalf("cameras %+v", v.Cameras)
	}
	if w := e.req("PUT", "/api/home/cameras/c0a1b2c3d", local, testKey, `{"record":"both"}`); w.Code != 400 {
		t.Errorf("record both: %d", w.Code)
	}
	if w := e.req("POST", "/api/home/cameras/c0a1b2c3d/arm", tsPeer, testKey, `{"on":true}`); w.Code != 200 {
		t.Fatalf("arm: %d %s", w.Code, w.Body)
	}
	if c, _ := st.Get().Camera("c0a1b2c3d"); !c.Armed {
		t.Error("not armed")
	}
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"screenOff":{"on":true,"camera":"nope","minutes":5}}`); w.Code != 400 {
		t.Errorf("screen-off with an unknown camera: %d", w.Code)
	}
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"preSec":10,"postSec":2,"maxSec":300}}`); w.Code != 400 {
		t.Errorf("post-roll 2 s: %d", w.Code)
	}
	w := e.req("PUT", "/api/home/settings", local, testKey, `{"screenOff":{"on":true,"camera":"c0a1b2c3d","minutes":7}}`)
	if w.Code != 200 || st.Get().ScreenOff.Minutes != 7 {
		t.Errorf("screen-off: %d %s", w.Code, w.Body)
	}
	// one field is a patch: the others stay as saved
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"keepDays":3}}`); w.Code != 200 ||
		st.Get().Recording.KeepDays != 3 || st.Get().Recording.PostSec != 30 {
		t.Errorf("recording patch: %d %s %+v", w.Code, w.Body, st.Get().Recording)
	}
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"screenOff":{"minutes":9}}`); w.Code != 200 ||
		st.Get().ScreenOff.Minutes != 9 || st.Get().ScreenOff.Camera != "c0a1b2c3d" {
		t.Errorf("screen-off patch: %d %s", w.Code, w.Body)
	}
	// a clips folder: a full path, never inside the notes vault
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"folder":"relative/clips"}}`); w.Code != 400 {
		t.Errorf("relative folder: %d", w.Code)
	}
	inVault, _ := json.Marshal(filepath.Join(e.srv.vaultDir(), "Cameras"))
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"folder":`+string(inVault)+`}}`); w.Code != 400 {
		t.Errorf("folder inside the vault: %d", w.Code)
	}
	elsewhere := filepath.Join(t.TempDir(), "Orbit Cameras")
	ej, _ := json.Marshal(elsewhere)
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"folder":`+string(ej)+`}}`); w.Code != 200 ||
		st.Get().Recording.Folder != elsewhere || !strings.HasPrefix(st.ClipPath("c0a1b2c3d/20261213-101500"), elsewhere) {
		t.Fatalf("clips folder: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/home/settings", local, testKey, `{"recording":{"folder":""}}`); w.Code != 200 || st.Get().Recording.Folder != "" {
		t.Errorf("back to Orbithread's folder: %d", w.Code)
	}
	// clips: listed, served with ranges, deleted; nothing outside the clips folder
	id := "c0a1b2c3d/20261213-101500"
	p := st.ClipPath(id)
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("0123456789"), 0o600)
	w = e.req("GET", "/api/home/clips", tsPeer, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), id) {
		t.Fatalf("clips: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:47800/api/home/clips/"+id+".mp4", nil)
	r.RemoteAddr = tsPeer
	r.Header.Set("Authorization", "Bearer "+testKey)
	r.Header.Set("Range", "bytes=2-5")
	rw := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(rw, r)
	if rw.Code != 206 || rw.Body.String() != "2345" {
		t.Errorf("range: %d %q", rw.Code, rw.Body)
	}
	for _, bad := range []string{"/api/home/clips/c0a1b2c3d/..%2F..%2Fhome.json", "/api/home/clips/x/20261213-101500"} {
		if w := e.req("GET", bad, local, testKey, ""); w.Code != 404 {
			t.Errorf("GET %s: %d", bad, w.Code)
		}
	}
	if w := e.req("DELETE", "/api/home/clips/"+id, local, testKey, ""); w.Code != 200 {
		t.Errorf("delete clip: %d", w.Code)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("clip still there")
	}
	// a camera removed: its password goes, the screen-off option with it
	if w := e.req("DELETE", "/api/home/cameras/c0a1b2c3d", local, testKey, ""); w.Code != 200 {
		t.Fatalf("delete camera: %d", w.Code)
	}
	if st.HasSecret(home.SecretCamera("c0a1b2c3d")) || st.Get().ScreenOff.On {
		t.Error("camera's password or screen-off stayed")
	}
}

func fmtJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestHomeRules(t *testing.T) {
	on, off := true, false
	pct, tooBright := 30, 101
	in := []config.Rule{
		{Name: "Away", Enabled: true, Trigger: config.RuleTrigger{Type: "leave_home"},
			Conditions: []config.RuleCondition{{Type: "nobody_home"}, {Type: "after_dark"}},
			Actions: []config.RuleAction{{Type: "camera_arm", On: &on}, {Type: "home_device", DeviceID: "lamp1", Set: &config.HomeSet{On: &on, Brightness: &pct}},
				{Type: "wait", DelaySec: 30}, {Type: "notify_phone", Text: "Armed", DeviceID: "c1"}}},
		{Name: "Door", Enabled: true, Trigger: config.RuleTrigger{Type: "sensor", Device: "s1", Kind: "open"},
			Conditions: []config.RuleCondition{{Type: "coding_on"}}, Actions: []config.RuleAction{{Type: "home_scene", SceneID: "s:x"}}},
		{Name: "Motion", Trigger: config.RuleTrigger{Type: "camera_motion", Kind: "x"}, Actions: []config.RuleAction{{Type: "sensor_arm", On: &off}}},
	}
	out, err := normalizeRules(in)
	if err != nil {
		t.Fatal(err)
	}
	if c := out[0].Conditions[1]; c.From != darkFrom || c.To != darkTo {
		t.Errorf("after_dark defaults %+v", c)
	}
	if out[2].Trigger.Kind != "" || out[1].Trigger.Kind != "open" || ruleWaits(out[0]) != 30*time.Second {
		t.Errorf("kinds %+v %+v", out[1].Trigger, out[2].Trigger)
	}
	*in[0].Actions[1].Set.Brightness = 99
	if *out[0].Actions[1].Set.Brightness != 30 {
		t.Error("normalize shares the set with its input")
	}
	act := []config.RuleAction{{Type: "camera_arm", On: &on}}
	bad := map[string]config.Rule{
		"state":  {Name: "A", Trigger: config.RuleTrigger{Type: "sensor", Kind: "melted"}, Actions: act},
		"arm":    {Name: "A", Trigger: config.RuleTrigger{Type: "camera_motion"}, Actions: []config.RuleAction{{Type: "camera_arm"}}},
		"set":    {Name: "A", Trigger: config.RuleTrigger{Type: "camera_motion"}, Actions: []config.RuleAction{{Type: "home_device", DeviceID: "d", Set: &config.HomeSet{}}}},
		"bright": {Name: "A", Trigger: config.RuleTrigger{Type: "camera_motion"}, Actions: []config.RuleAction{{Type: "home_device", DeviceID: "d", Set: &config.HomeSet{Brightness: &tooBright}}}},
		"wait":   {Name: "A", Trigger: config.RuleTrigger{Type: "camera_motion"}, Actions: []config.RuleAction{{Type: "wait", DelaySec: 3601}}},
		"text":   {Name: "A", Trigger: config.RuleTrigger{Type: "camera_motion"}, Actions: []config.RuleAction{{Type: "notify_phone"}}},
	}
	for name, r := range bad {
		if _, err := normalizeRule(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// a lamp switched on arms the cameras (Home's event → the rule → the action)
	e := newHomeTestSrv(t)
	homeFeatureOn(t, e)
	st := e.srv.homeSt().store
	st.Update(func(c *home.Config) error {
		c.Cameras = append(c.Cameras, home.Camera{ID: "c0a1b2c3d", Name: "Door", Host: "10.254.254.254", Record: "main"})
		return nil
	})
	e.cfg.Update(func(c *config.Config) error {
		c.Rules = []config.Rule{{ID: "r:1", Name: "Lamp on arms", Enabled: true, Trigger: config.RuleTrigger{Type: "device_state", Kind: "on"},
			Actions: []config.RuleAction{{Type: "camera_arm", On: &on}}},
			{ID: "r:2", Name: "Motion", Enabled: true, Trigger: config.RuleTrigger{Type: "camera_motion", Device: "c0a1b2c3d"},
				Actions: []config.RuleAction{{Type: "notify_phone", Text: "Motion"}}}}
		return nil
	})
	e.srv.homeRuleWatch()
	e.srv.homeEvent(home.Event{Type: "device_state", ID: "lamp1", Name: "Lamp", State: "off", At: time.Now()})
	time.Sleep(100 * time.Millisecond)
	if c, _ := st.Get().Camera("c0a1b2c3d"); c.Armed {
		t.Fatal("armed by the lamp going off")
	}
	e.srv.homeEvent(home.Event{Type: "device_state", ID: "lamp1", Name: "Lamp", State: "on", At: time.Now()})
	deadline := time.Now().Add(3 * time.Second)
	for {
		if c, _ := st.Get().Camera("c0a1b2c3d"); c.Armed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the rule didn't arm the camera")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// who is home: nobody counts until a phone reports
	if e.srv.homeCondition("nobody_home") || e.srv.homeCondition("someone_home") || e.srv.homeCondition("coding_on") {
		t.Error("conditions hold with nothing known")
	}
	rs := e.srv.rulesSt()
	rs.mu.Lock()
	rs.home["p1"] = model.HomeStateBody{Home: false, Since: time.Now()}
	rs.mu.Unlock()
	if !e.srv.homeCondition("nobody_home") || e.srv.homeCondition("someone_home") {
		t.Error("one phone away")
	}
}
