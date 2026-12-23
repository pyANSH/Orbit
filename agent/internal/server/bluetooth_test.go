// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// fakeRadio is a switchable Bluetooth radio with a counting RFCOMM listener factory.
type fakeRadio struct {
	mu      sync.Mutex
	radio   platform.BTRadio
	listens int
}

// closeListener blocks in Accept until closed, like an RFCOMM socket.
type closeListener struct {
	once sync.Once
	done chan struct{}
}

func (l *closeListener) Accept() (net.Conn, error) { <-l.done; return nil, net.ErrClosed }
func (l *closeListener) Close() error              { l.once.Do(func() { close(l.done) }); return nil }
func (l *closeListener) Addr() net.Addr            { return platform.BTAddr("") }

func (f *fakeRadio) set(r platform.BTRadio) { f.mu.Lock(); f.radio = r; f.mu.Unlock() }

func (f *fakeRadio) install(o *Options) {
	o.BTRadio = func() platform.BTRadio { f.mu.Lock(); defer f.mu.Unlock(); return f.radio }
	o.ListenRFCOMM = func(string, string) (net.Listener, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.listens++
		return &closeListener{done: make(chan struct{})}, nil
	}
	o.LANNets = func() []platform.LANNet { return nil }
}

func (f *fakeRadio) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.listens }

const pcRadio, pcRadio2 = "0C:00:00:00:CB:8B", "0C:00:00:00:CB:8C"

// TestBTOnByDefault: with the default config the PC serves RFCOMM as soon as it has a radio, tells paired phones
// its address, follows the radio being switched off and on (and a new adapter), and says why it is off.
func TestBTOnByDefault(t *testing.T) {
	f := &fakeRadio{radio: platform.BTRadio{Present: true, On: true, Addr: pcRadio}}
	e := newEnv(t, func(o *Options, _ *registry.Options) { f.install(o) })
	defer e.srv.stopAlt(context.Background())
	// what a config of an older version (no "bluetooth" key) loads as
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk"}`), 0o600)
	def, _, err := config.Load(path)
	if err != nil || !def.Get().Bluetooth.Enabled {
		t.Fatalf("default: %+v %v", def.Get().Bluetooth, err)
	}
	e.cfg.Update(func(c *config.Config) error { c.Bluetooth = def.Get().Bluetooth; return nil })

	want := func(step string, on bool, state, addr string, listens int) {
		t.Helper()
		e.srv.syncAlt()
		ci := e.srv.connectInfo()
		if ci == nil || ci.BT == nil || ci.BT.On != on || ci.BT.State != state || ci.BT.Addr != addr || f.count() != listens {
			t.Fatalf("%s: %+v listens=%d", step, ci, f.count())
		}
		e.srv.alt.mu.Lock()
		running := e.srv.alt.bt != nil
		e.srv.alt.mu.Unlock()
		if running != on {
			t.Fatalf("%s: listener running %v", step, running)
		}
	}
	want("radio on", true, btOn, pcRadio, 1)
	want("unchanged", true, btOn, pcRadio, 1)
	// paired phones learn it from the status
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	var st model.Status
	if w := e.req("GET", "/api/status", "100.64.5.5:1", tok, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil ||
		st.Connect == nil || st.Connect.BT == nil || st.Connect.BT.Addr != pcRadio || !st.Connect.BT.On {
		t.Fatalf("status: %s", w.Body)
	}
	f.set(platform.BTRadio{Present: true, On: false})
	want("radio off", false, btRadioOff, pcRadio, 1) // last known address kept
	f.set(platform.BTRadio{Present: true, On: true, Addr: pcRadio})
	want("radio back on", true, btOn, pcRadio, 2)
	f.set(platform.BTRadio{Present: true, On: true, Addr: pcRadio2})
	want("other adapter", true, btOn, pcRadio2, 3)
	f.set(platform.BTRadio{})
	want("adapter gone", false, btNoRadio, pcRadio2, 3)
	if !strings.Contains(e.srv.alt.btErr, "no Bluetooth adapter") {
		t.Fatalf("error %q", e.srv.alt.btErr)
	}
	f.set(platform.BTRadio{Present: true, On: true, Addr: pcRadio})
	want("adapter back", true, btOn, pcRadio, 4)
	// turned off in the dashboard: off, no address handed out; and the choice is kept as the user's
	if w := e.req("PUT", "/api/config", local, "session", `{"bluetooth":{"enabled":false}}`); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if b := e.cfg.Get().Bluetooth; b.Enabled || !b.UserSet {
		t.Fatalf("config %+v", b)
	}
	want("switched off", false, btOff, "", 4)
	f.set(platform.BTRadio{})
	if e.srv.syncAlt(); e.srv.connectInfo() != nil {
		t.Fatalf("no radio and off: %+v", e.srv.connectInfo())
	}
}

// TestBTListenError: a listener that can't start is reported as "error" and retried on every sync.
func TestBTListenError(t *testing.T) {
	tries := 0
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = func() []platform.LANNet { return nil }
		o.ListenRFCOMM = func(string, string) (net.Listener, error) { tries++; return nil, os.ErrPermission }
	})
	e.cfg.Update(func(c *config.Config) error { c.Bluetooth.Enabled = true; return nil })
	e.srv.syncAlt()
	e.srv.syncAlt()
	ci := e.srv.connectInfo()
	if tries != 2 || ci == nil || ci.BT == nil || ci.BT.On || ci.BT.State != btError || ci.BT.Addr != "AA:BB:CC:DD:EE:00" {
		t.Fatalf("tries=%d %+v", tries, ci)
	}
}

// TestBTLearnsPhoneAddress: an authenticated RFCOMM request records the phone's Bluetooth address; Tailscale
// requests and failed tokens don't.
func TestBTLearnsPhoneAddress(t *testing.T) {
	e := newEnv(t, nil)
	ip, tok := e.phoneAuth(t, "android-1")
	e.telPhone(t, "android-1", "") // no Bluetooth name reported (Nearby devices not granted)
	e.req("GET", "/api/status", ip+":1", tok, "")
	e.viaReq(viaBT, "GET", "/api/status", btPhone, "bad-token-0123456789abcdefghijklmnopq", "")
	if d, _ := e.cfg.Get().Device("android-1"); d.BtAddr != "" {
		t.Fatalf("learnt %q without an authenticated RFCOMM request", d.BtAddr)
	}
	if w := e.viaReq(viaBT, "GET", "/api/status", btPhone, tok, ""); w.Code != 200 {
		t.Fatalf("bt status: %d", w.Code)
	}
	if d, _ := e.cfg.Get().Device("android-1"); d.BtAddr != btPhone {
		t.Fatalf("btAddr %q", d.BtAddr)
	}
}

// TestBTDiag: the dashboard's diagnostics name the radio, listener and bonded phones, and carry no tokens.
func TestBTDiag(t *testing.T) {
	f := &fakeRadio{radio: platform.BTRadio{Present: true, On: true, Addr: pcRadio}}
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		f.install(o)
		o.BondedPhones = func(context.Context) ([]platform.BTDevice, error) {
			return []platform.BTDevice{{ID: "bt:AABBCCDDEE01", Name: "Pixel BT", Connected: true}}, nil
		}
	})
	defer e.srv.stopAlt(context.Background())
	_, tok := e.phoneAuth(t, "android-1")
	e.telPhone(t, "android-1", "Pixel BT")
	e.cfg.Update(func(c *config.Config) error { c.Bluetooth.Enabled = true; return nil })
	e.srv.syncAlt()
	e.viaReq(viaBT, "GET", "/api/status", btPhone, tok, "")
	if w := e.viaReq(viaBT, "GET", "/api/bluetooth/diag", btPhone, tok, ""); w.Code != 403 {
		t.Fatalf("diag over Bluetooth: %d", w.Code)
	}
	w := e.req("GET", "/api/bluetooth/diag", local, "session", "")
	var d BTDiag
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil {
		t.Fatalf("diag: %d %s", w.Code, w.Body)
	}
	if !d.Listening || d.Addr != pcRadio || len(d.Bonded) != 1 || d.Bonded[0].Orbit != "Dev android-1" {
		t.Fatalf("diag %+v", d)
	}
	for _, want := range []string{"Radio: present, on, address " + pcRadio, "RFCOMM: listening", "Pixel BT  AA:BB:CC:DD:EE:01  connected: yes  = Orbithread Dev android-1",
		"bluetooth: serving RFCOMM"} {
		if !strings.Contains(d.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, d.Text)
		}
	}
	if strings.Contains(w.Body.String(), tok) || strings.Contains(w.Body.String(), testKey) {
		t.Fatal("token in diagnostics")
	}
}

// TestBTRadioQueryError: a failed radio query (WinRT timed out, the address lookup missed) keeps the last
// answer: live links stay up, a switched-off radio stays radio_off and a missing one no_radio. Before any
// answer it is an error, not a missing adapter.
func TestBTRadioQueryError(t *testing.T) {
	f := &fakeRadio{radio: platform.BTRadio{Err: "Windows.Devices.Radios: no answer"}}
	e := newEnv(t, func(o *Options, _ *registry.Options) { f.install(o) })
	defer e.srv.stopAlt(context.Background())
	e.cfg.Update(func(c *config.Config) error { c.Bluetooth.Enabled = true; return nil })
	failed := platform.BTRadio{Err: "GetRadiosAsync: timed out"}
	for _, c := range []struct {
		step    string
		radio   platform.BTRadio
		state   string
		listens int
	}{
		{"error before any answer", failed, btError, 0},
		{"on", platform.BTRadio{Present: true, On: true, Addr: pcRadio}, btOn, 1},
		{"error while on: link kept", failed, btOn, 1},
		{"error with the address found", platform.BTRadio{Present: true, On: true, Addr: pcRadio, Err: "x"}, btOn, 1},
		{"switched off", platform.BTRadio{Present: true}, btRadioOff, 1},
		{"error while off", failed, btRadioOff, 1},
		{"back on", platform.BTRadio{Present: true, On: true, Addr: pcRadio}, btOn, 2},
		{"adapter gone", platform.BTRadio{}, btNoRadio, 2},
		{"error while gone", failed, btNoRadio, 2},
	} {
		f.set(c.radio)
		e.srv.syncAlt()
		ci := e.srv.connectInfo()
		if ci == nil || ci.BT == nil || ci.BT.State != c.state || ci.BT.On != (c.state == btOn) || f.count() != c.listens {
			t.Fatalf("%s: %+v listens=%d", c.step, ci, f.count())
		}
	}
}

// TestBTMigrationNotice: the dashboard sees the one-time "Bluetooth is now on" notice until a Bluetooth choice
// is saved (OK = on, Turn off = off); either answer is the user's and clears it for good.
func TestBTMigrationNotice(t *testing.T) {
	for _, on := range []bool{true, false} {
		e := newEnv(t, nil)
		e.cfg.Update(func(c *config.Config) error { c.Bluetooth = config.Bluetooth{Enabled: true, Notice: true}; return nil })
		var c config.Config
		if w := e.req("GET", "/api/config", local, "session", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || !c.Bluetooth.Notice {
			t.Fatalf("get: %d %s", w.Code, w.Body)
		}
		body := `{"bluetooth":{"enabled":false}}`
		if on {
			body = `{"bluetooth":{"enabled":true}}`
		}
		if w := e.req("PUT", "/api/config", local, "session", body); w.Code != 200 || strings.Contains(w.Body.String(), `"notice"`) {
			t.Fatalf("put: %d %s", w.Code, w.Body)
		}
		if b := e.cfg.Get().Bluetooth; b.Notice || !b.UserSet || b.Enabled != on {
			t.Fatalf("answered %v: %+v", on, b)
		}
	}
}
