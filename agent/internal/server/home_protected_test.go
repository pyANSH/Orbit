// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// A protected device (PROTOCOL 54.13): turning it off without "confirm" is refused with 409 and "protected", from
// the dashboard and from a paired device alike; with "confirm" it goes through to the device; turning it on, or
// a device that isn't protected, is never asked about. The flag is saved in the Home config, so every client sees it.
func TestHomeProtectedDevice(t *testing.T) {
	e := newHomeTestSrv(t)
	homeFeatureOn(t, e)
	const id = "bf0123456789abcdef"
	if w := e.req("POST", "/api/home/devices", local, testKey, `{"id":"`+id+`","name":"Fridge","category":"cz"}`); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	ctl := func(peer, body string) (int, map[string]any) {
		t.Helper()
		p := local
		if peer == "peer" {
			p = tsPeer
		}
		w := e.req("POST", "/api/home/devices/"+id+"/control", p, testKey, body)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	// not protected yet: off goes to the device (which can't be reached here: 502, not 409)
	if code, _ := ctl("local", `{"on":false}`); code == 409 {
		t.Fatal("an unprotected device was asked about")
	}
	if w := e.req("PUT", "/api/home/devices/"+id, local, testKey, `{"protected":true}`); w.Code != 200 {
		t.Fatalf("protect: %d %s", w.Code, w.Body)
	}
	if v := homeGetView(t, e); len(v.Devices) != 1 || !v.Devices[0].Protected {
		t.Fatalf("view %+v", v.Devices)
	}
	w := e.req("GET", "/api/home/state", tsPeer, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"protected":true`) {
		t.Fatalf("a phone doesn't see the flag: %d %s", w.Code, w.Body)
	}
	for _, peer := range []string{"local", "peer"} {
		for _, body := range []string{`{"on":false}`, `{"values":{"switch_1":false}}`, `{"on":false,"confirm":false}`} {
			code, out := ctl(peer, body)
			if code != 409 || out["protected"] != true || out["device"] != id || out["name"] != "Fridge" ||
				!strings.Contains(out["error"].(string), "is protected") || !strings.Contains(out["error"].(string), "confirm") {
				t.Errorf("%s %s: %d %v", peer, body, code, out)
			}
		}
	}
	// on, or a toggle while the state is unknown (it turns on), isn't asked about; confirmed off goes through
	for _, body := range []string{`{"on":true}`, `{"toggle":true}`, `{"on":false,"confirm":true}`} {
		if code, out := ctl("peer", body); code == 409 {
			t.Errorf("%s: asked %v", body, out)
		}
	}
	// unprotected again
	if w := e.req("PUT", "/api/home/devices/"+id, local, testKey, `{"protected":false}`); w.Code != 200 {
		t.Fatalf("unprotect: %d", w.Code)
	}
	if code, _ := ctl("local", `{"on":false}`); code == 409 {
		t.Error("still protected")
	}
	// phones can't change the flag
	if w := e.req("PUT", "/api/home/devices/"+id, tsPeer, testKey, `{"protected":false}`); w.Code != 403 {
		t.Errorf("peer changes the flag: %d", w.Code)
	}
}
