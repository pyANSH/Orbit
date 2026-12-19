// SPDX-License-Identifier: GPL-3.0-or-later
package server

import (
	"encoding/json"
	"testing"
)

// Settings → About → "Advanced settings": off by default, PUT /api/config turns it on and off, and GET and the config
// event carry it, so every dashboard on this PC shows the same rows.
func TestAdvancedSettings(t *testing.T) {
	e := newEnv(t, nil)
	if e.cfg.Get().AdvancedSettings {
		t.Fatal("on by default")
	}
	if ev := e.srv.configEvent(e.cfg.Get()); ev.Advanced {
		t.Fatal("event on by default")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"advancedSettings":true}`); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if !e.cfg.Get().AdvancedSettings {
		t.Fatal("not saved")
	}
	var c struct {
		Advanced bool `json:"advancedSettings"`
	}
	if w := e.req("GET", "/api/config", local, "session", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || !c.Advanced {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	if ev := e.srv.configEvent(e.cfg.Get()); !ev.Advanced {
		t.Fatal("event")
	}
	// another setting leaves it as it is
	e.req("PUT", "/api/config", local, "session", `{"lanAuto":false}`)
	if !e.cfg.Get().AdvancedSettings {
		t.Fatal("dropped by another PUT")
	}
	e.req("PUT", "/api/config", local, "session", `{"advancedSettings":false}`)
	if e.cfg.Get().AdvancedSettings {
		t.Fatal("not off")
	}
}
