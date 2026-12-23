// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"slices"
	"testing"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

func TestHomeFull(t *testing.T) {
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = func() []platform.LANNet { return []platform.LANNet{lanNet("Home", "wifi", "192.168.1.20/24")} }
	})
	e.cfg.Update(func(c *config.Config) error { c.LAN.Networks = []string{"Home"}; return nil })
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	setPerm := func(perm string, d auth.Decision) {
		e.cfg.Update(func(c *config.Config) error {
			for i := range c.Devices {
				if c.Devices[i].ID == "android-1" {
					c.Devices[i].Perms[perm] = d
				}
			}
			return nil
		})
	}
	full := func(on bool) {
		e.cfg.Update(func(c *config.Config) error { c.LAN.Full = on; return nil })
	}
	setPerm(auth.PermPower, auth.Ask) // asks; the test's consent says no
	lock := func(via, remote string) int {
		return e.viaReq(via, "POST", "/api/action", remote, tok, `{"action":"lock"}`).Code
	}
	if c := lock(viaLAN, lanPhone); c != 403 {
		t.Fatalf("ask over the home network without full: %d", c)
	}
	full(true)
	if c := lock(viaLAN, lanPhone); c == 403 || c == 401 {
		t.Fatalf("ask over the home network with full: %d", c)
	}
	if c := lock(viaBT, btPhone); c != 403 {
		t.Fatalf("full is the home network only, not Bluetooth: %d", c)
	}
	setPerm(auth.PermPower, auth.Deny) // an explicit deny stays
	if c := lock(viaLAN, lanPhone); c != 403 {
		t.Fatalf("deny with full: %d", c)
	}
	// PCs still never get in over the home network
	if w := e.viaReq(viaLAN, "GET", "/api/status", lanPhone, testKey, ""); w.Code != 401 {
		t.Fatalf("PC token over the home network: %d", w.Code)
	}

	p := &auth.Peer{Kind: "phone", Perms: auth.DefaultPerms("phone")}
	homeFull(p)
	for _, perm := range auth.AllPerms {
		want := auth.Allow
		if perm == auth.PermRelay || perm == auth.PermRunSaved || perm == auth.PermWork || perm == auth.PermJobs || perm == auth.PermPrompt { // denied until the person allows it: never raised
			want = auth.Deny
		}
		if p.Perms[perm] != want {
			t.Errorf("%s: %s", perm, p.Perms[perm])
		}
	}
	// the listener runs on trusted networks even with Tailscale here
	if !e.srv.lanOn(config.Config{LAN: config.LAN{Full: true}}) {
		t.Fatal("lanOn with full")
	}
}

// Full access needs a network the user confirmed, whatever lets the connection in: not "any network", not a listener
// left over from the network before, not Tailscale or Bluetooth, not an unpaired phone.
func TestHomeFullConfirmedOnly(t *testing.T) {
	old := homeFresh
	homeFresh = 0
	t.Cleanup(func() { homeFresh = old })
	home, cafe := lanNet("Home", "wifi", "192.168.1.20/24"), lanNet("Cafe", "wifi", "192.168.1.20/24") // the same address
	h := newHomeEnv(t, tsAddr, home)
	tok := h.pair(t, "android-1", "phone", "100.64.5.5")
	set := func(f func(*config.Config)) {
		h.cfg.Update(func(c *config.Config) error { f(c); return nil })
	}
	ask := func(d auth.Decision) func(*config.Config) {
		return func(c *config.Config) {
			for i := range c.Devices {
				if c.Devices[i].ID == "android-1" {
					c.Devices[i].Perms[auth.PermPower] = d
				}
			}
		}
	}
	set(ask(auth.Ask))
	set(func(c *config.Config) { c.LAN.Full = true })
	on := func(nets ...platform.LANNet) { h.mu.Lock(); h.nets = nets; h.mu.Unlock() }
	lock := func(via, remote, tok string) int {
		return h.viaReq(via, "POST", "/api/action", remote, tok, `{"action":"lock"}`).Code
	}
	check := func(what string, full bool) {
		t.Helper()
		c := lock(viaLAN, lanPhone, tok)
		if full == (c == http.StatusForbidden) || c == http.StatusUnauthorized { // 501: let in, no screen to lock here
			t.Errorf("%s: %d, full %v", what, c, full)
		}
	}

	check("a network nobody confirmed", false)
	h.srv.syncAlt()
	if len(h.cfg.Get().LAN.Networks) != 0 {
		t.Fatal("confirmed without the user")
	}
	set(func(c *config.Config) { c.LAN.AnyNetwork, c.LAN.Enabled, c.LAN.Allowed = true, true, true })
	h.srv.syncAlt()
	if lanInfo(h.env) == nil {
		t.Fatal("any network: the transport still connects")
	}
	check("any network, not confirmed", false)
	set(func(c *config.Config) { c.LAN.AnyNetwork = false })

	h.answer(t, "lan.trust."+netTag("Home")) // the user's "Yes"
	check("confirmed", true)
	open := home // the same name without encryption: still connected, permissions ask again
	open.Open = true
	on(open)
	check("confirmed, but an open Wi-Fi", false)
	if w := h.viaReq(viaLAN, "GET", "/api/status", lanPhone, tok, ""); w.Code != 200 {
		t.Errorf("open Wi-Fi: the connection still works: %d", w.Code)
	}
	on(home)
	check("encrypted again", true)
	if c := lock(viaLAN, "192.168.7.5:4000", tok); c != 403 {
		t.Errorf("from another subnet: %d", c)
	}
	if c := lock(viaLAN, lanPhone, "wrong-token-0123456789abcdefghijklmnop"); c != 401 {
		t.Errorf("unpaired: %d", c)
	}
	if c := lock(viaBT, btPhone, tok); c != 403 {
		t.Errorf("Bluetooth: %d", c)
	}
	if w := h.req("POST", "/api/action", "100.64.5.5:4000", tok, `{"action":"lock"}`); w.Code != 403 {
		t.Errorf("Tailscale: %d %s", w.Code, w.Body)
	}
	set(ask(auth.Deny))
	check("denied", false)
	set(ask(auth.Ask))

	// the PC moves; the listener isn't synced yet and the address is even the same
	on(cafe)
	check("switched to another network", false)
	set(func(c *config.Config) { c.LAN.AnyNetwork = true })
	h.srv.syncAlt()
	check("switched, any network on", false)
	on(lanNet("Cafe", "wifi", "192.168.1.20/24"), lanNet("Home", "ethernet", "10.0.0.5/24"))
	check("in on the unconfirmed adapter while another is home", false)
	on(home)
	check("any network on, confirmed", true)
	on()
	check("no network", false)
	on(lanNet("", "wifi", "192.168.1.20/24"))
	check("a network without a name", false)
}

// Only the user confirms a network: the old "Ethernet" entry is carried over to the wired network the PC is on, which
// keeps serving but gets no full access until the question is answered.
func TestHomeFullCarriedNetwork(t *testing.T) {
	old := homeFresh
	homeFresh = 0
	t.Cleanup(func() { homeFresh = old })
	for _, yes := range []bool{true, false} {
		h := newHomeEnv(t, nil, lanNet("Network 3", "ethernet", "192.168.1.20/24"))
		tok := h.pair(t, "android-1", "phone", "100.64.5.5")
		h.cfg.Update(func(c *config.Config) error {
			c.LAN.Networks, c.LAN.Full, c.LAN.Enabled = []string{legacyEthernet}, true, true
			c.Devices[len(c.Devices)-1].Perms[auth.PermPower] = auth.Ask
			return nil
		})
		h.srv.syncAlt()
		lock := func() int {
			return h.viaReq(viaLAN, "POST", "/api/action", lanPhone, tok, `{"action":"lock"}`).Code
		}
		if lanInfo(h.env) == nil || lock() != 403 {
			t.Fatalf("carried over: lan %+v, lock %d", lanInfo(h.env), lock())
		}
		if st := h.connections(t); !st.LAN.Ask {
			t.Fatalf("not asked: %+v", st.LAN)
		}
		// saving the list as it is confirms nothing
		if w := h.req("PUT", "/api/config", local, "session", `{"lan":{"enabled":true,"full":true,"networks":["Network 3"]}}`); w.Code != 200 || lock() != 403 {
			t.Fatalf("save: %d, lock %d", w.Code, lock())
		}
		if yes {
			h.answer(t, "lan.trust."+netTag("Network 3"))
			if l := h.cfg.Get().LAN; lock() == 403 || len(l.Carried) != 0 || h.connections(t).LAN.Ask {
				t.Fatalf("after yes: %d %+v", lock(), l)
			}
			continue
		}
		h.answer(t, "lan.nothome."+netTag("Network 3"))
		if l := h.cfg.Get().LAN; len(l.Networks) != 0 || !slices.Equal(l.NotHome, []string{"Network 3"}) || lanInfo(h.env) != nil {
			t.Fatalf("after not here: %+v", l)
		}
	}
}

// No device can confirm a network: both ways in are this PC's dashboard only.
func TestConfirmHomeLocalOnly(t *testing.T) {
	h := newHomeEnv(t, tsAddr, lanNet("Home", "wifi", "192.168.1.20/24"))
	tok := h.pair(t, "android-1", "phone", "100.64.5.5")
	for _, c := range [][3]string{{"POST", "/api/setup/fix/lan.trust." + netTag("Home"), "{}"},
		{"PUT", "/api/config", `{"lan":{"enabled":true,"networks":["Home"]}}`}} {
		a := h.viaReq(viaLAN, c[0], c[1], lanPhone, tok, c[2]).Code
		b := h.req(c[0], c[1], "100.64.5.5:4000", tok, c[2]).Code
		if a != 403 || b != 403 || len(h.cfg.Get().LAN.Networks) != 0 {
			t.Errorf("%s: %d %d %v", c[1], a, b, h.cfg.Get().LAN.Networks)
		}
	}
}
