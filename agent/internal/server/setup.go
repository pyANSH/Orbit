// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/compat"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/tailscale"
)

// First-run setup (docs/ONBOARDING.md 2, PROTOCOL 37): GET /api/setup lists the checks, POST /api/setup/fix/{fix}
// runs one fix, POST /api/setup/test pings every paired device and tailnet phone. Local dashboard session only.

const (
	setupCacheAge = 5 * time.Second         // slow parts (tailscale status, firewall, /health) are reused this long
	setupBudget   = 3500 * time.Millisecond // GET /api/setup answers within 4 s
	healthTimeout = 2 * time.Second
	testBudget    = 7500 * time.Millisecond // POST /api/setup/test answers within 8 s
	downloadURL   = "https://tailscale.com/download"
)

// SetupHooks are the system calls behind the setup checks and fixes; New fills the nil ones with the platform's.
type SetupHooks struct {
	TailscaleCLI    func() string                                        // "" = not installed
	TailscaleStatus func(ctx context.Context) (*tailscale.Status, error) // `tailscale status --json`
	TailscalePing   func(ctx context.Context, ip netip.Addr) (tailscale.Pong, error)
	TailscaleLogin  func(open func(url string) error) error // `tailscale login`, the sign-in link to open
	OpenTailscale   func() error                            // starts the Tailscale app
	Firewall        func(port int) (state, detail string)
	FirewallFix     string // the firewall row's fix id ("firewall.allow", "firewall.open", "" = none)
	FixFirewall     func(port int) error
	Health          func(ctx context.Context, hostport string) error // GET http://hostport/health answers "ok"
}

func (h SetupHooks) withDefaults(cfg *config.Store) SetupHooks {
	if h.TailscaleCLI == nil {
		h.TailscaleCLI = func() string { return platform.TailscaleCLI(cfg.Get().Tailscale) }
	}
	cli := h.TailscaleCLI
	if h.TailscaleStatus == nil {
		h.TailscaleStatus = func(ctx context.Context) (*tailscale.Status, error) { return tailscale.Query(ctx, cli()) }
	}
	if h.TailscalePing == nil {
		h.TailscalePing = func(ctx context.Context, ip netip.Addr) (tailscale.Pong, error) {
			return tailscale.Ping(ctx, cli(), ip)
		}
	}
	if h.TailscaleLogin == nil {
		h.TailscaleLogin = func(open func(string) error) error { return tailscale.Login(cli(), open) }
	}
	if h.OpenTailscale == nil {
		h.OpenTailscale = func() error { return platform.OpenTailscaleApp(cli()) }
	}
	if h.Firewall == nil {
		h.Firewall, h.FirewallFix = platform.FirewallState, platform.FirewallFix
	}
	if h.FixFirewall == nil {
		h.FixFirewall = platform.FixFirewall
	}
	if h.Health == nil {
		c := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, CheckRedirect: noRedirects}
		h.Health = func(ctx context.Context, hostport string) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+hostport+"/health", nil)
			if err != nil {
				return err
			}
			resp, err := c.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
			if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
				return fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			return nil
		}
	}
	return h
}

// setupCache keeps the slow parts of the checks for setupCacheAge. mu is held while they are refreshed, so
// concurrent requests share one round.
type setupCache struct {
	mu     sync.Mutex
	stAt   time.Time
	st     *tailscale.Status
	stErr  error
	fullAt time.Time
	fw     [2]string // state, detail
	health error     // nil = Orbit answered on hip
	hip    string    // the Tailscale address /health was tried on ("" = none)
}

func (c *setupCache) invalidate() {
	c.mu.Lock()
	c.stAt, c.fullAt = time.Time{}, time.Time{}
	c.mu.Unlock()
}

// tsStatus is `tailscale status` at most setupCacheAge old.
func (s *Server) tsStatus(ctx context.Context) (*tailscale.Status, error) {
	c := &s.setup
	c.mu.Lock()
	defer c.mu.Unlock()
	return s.tsStatusLocked(ctx)
}

func (s *Server) tsStatusLocked(ctx context.Context) (*tailscale.Status, error) {
	c := &s.setup
	if time.Since(c.stAt) < setupCacheAge {
		return c.st, c.stErr
	}
	type res struct {
		st  *tailscale.Status
		err error
	}
	ch := make(chan res, 1)
	go func() {
		st, err := s.opt.Setup.TailscaleStatus(ctx)
		ch <- res{st, err}
	}()
	select {
	case r := <-ch:
		c.st, c.stErr, c.stAt = r.st, r.err, time.Now()
	case <-ctx.Done():
		return nil, ctx.Err() // not cached: the next request tries again
	}
	return c.st, c.stErr
}

// setupSnap is one round of the slow checks.
type setupSnap struct {
	st     *tailscale.Status
	stErr  error
	fw     [2]string
	health error
	hip    string
}

func (s *Server) setupSnapshot(ctx context.Context) setupSnap {
	c := &s.setup
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.fullAt) >= setupCacheAge {
		port := s.opt.Port
		fwc := make(chan [2]string, 1)
		go func() {
			st, d := s.opt.Setup.Firewall(port)
			fwc <- [2]string{st, d}
		}()
		hip := firstV4(s.tailscaleIPs())
		var hc chan error
		probe := func(ip string) chan error {
			ch := make(chan error, 1)
			go func() {
				hctx, cancel := context.WithTimeout(ctx, healthTimeout)
				defer cancel()
				ch <- s.opt.Setup.Health(hctx, net.JoinHostPort(ip, strconv.Itoa(port)))
			}()
			return ch
		}
		if hip != "" {
			hc = probe(hip)
		}
		st, err := s.tsStatusLocked(ctx)
		if err == nil && st != nil && hip == "" && st.Self.IPv4 != "" {
			hip = st.Self.IPv4
			hc = probe(hip)
		}
		c.hip, c.health = hip, nil
		if hc != nil {
			select {
			case c.health = <-hc:
			case <-ctx.Done():
				c.health = errors.New("no answer in time")
			}
		}
		select {
		case c.fw = <-fwc:
		case <-ctx.Done():
			c.fw = [2]string{"unknown", "The firewall check took too long"}
		}
		c.fullAt = time.Now()
		if ctx.Err() != nil {
			c.fullAt = time.Time{} // partial: never reused
		}
	}
	return setupSnap{st: c.st, stErr: c.stErr, fw: c.fw, health: c.health, hip: c.hip}
}

func firstV4(ips []netip.Addr) string {
	for _, ip := range ips {
		if ip.Unmap().Is4() && IsTailscale(ip) {
			return ip.Unmap().String()
		}
	}
	return ""
}

// ---- checks --------------------------------------------------------------------------------------------

type setupFix struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type setupCheck struct {
	ID       string    `json:"id"`
	Group    string    `json:"group"` // tailscale | network | permissions | phone
	Title    string    `json:"title"`
	Detail   string    `json:"detail"`
	State    string    `json:"state"` // ok | warn | bad | unknown
	Optional bool      `json:"optional,omitempty"`
	Fix      *setupFix `json:"fix,omitempty"`
	// The home network question (id "lan", 5.1): No is the "Not here" answer next to Fix ("Yes"), Network the
	// network's name as it reads, Wired true for a cable ("this network").
	No      *setupFix `json:"no,omitempty"`
	Network string    `json:"network,omitempty"`
	Wired   bool      `json:"wired,omitempty"`
}

const (
	stOK      = "ok"
	stWarn    = "warn"
	stBad     = "bad"
	stUnknown = "unknown"
)

func fix(id, label string) *setupFix { return &setupFix{ID: id, Label: label} }

func setupPlatform() string {
	switch runtime.GOOS {
	case "windows", "darwin":
		return runtime.GOOS
	}
	return "linux"
}

func (s *Server) setupChecks(ctx context.Context) []setupCheck {
	snap := s.setupSnapshot(ctx)
	cfg := s.cfg.Get()
	var out []setupCheck
	add := func(c setupCheck) { out = append(out, c) }

	// Tailscale
	// The tailscale.* checks and listen.tailscale are "Away from home" (5.1): optional, so no client counts them
	// as problems; the ids stay. A PC with no Tailscale and a confirmed home network is all set.
	tsAt := len(out)
	cli := s.opt.Setup.TailscaleCLI()
	open := fix("tailscale.open", "Open Tailscale")
	if cli == "" {
		add(setupCheck{ID: "tailscale.installed", Group: "tailscale", Title: "Tailscale installed", State: stUnknown,
			Detail: "Optional: lets Orbithread reach your devices away from home", Fix: fix("tailscale.install", "Get Tailscale")})
	} else {
		add(setupCheck{ID: "tailscale.installed", Group: "tailscale", Title: "Tailscale installed", State: stOK, Detail: cli})
	}
	st, stErr := snap.st, snap.stErr
	if stErr == nil && st == nil {
		stErr = errors.New("no answer")
	}
	backend := ""
	if st != nil {
		backend = st.BackendState
	}
	running := setupCheck{ID: "tailscale.running", Group: "tailscale", Title: "Tailscale running"}
	switch {
	case cli == "":
		running.State, running.Detail = stUnknown, "Install Tailscale first"
	case stErr != nil:
		running.State, running.Detail, running.Fix = stBad, "Tailscale isn't running", open
	case backend == "Running":
		running.State, running.Detail = stOK, "Connected"
	case backend == "NeedsLogin":
		running.State, running.Detail, running.Fix = stWarn, "Running, but signed out", fix("tailscale.login", "Sign in")
	case backend == "NeedsMachineAuth":
		running.State, running.Detail = stWarn, "Waiting for this PC to be approved in the Tailscale admin console"
	case backend == "Starting":
		running.State, running.Detail = stWarn, "Starting…"
	default: // Stopped, NoState
		running.State, running.Detail, running.Fix = stBad, "Tailscale is turned off", open
	}
	add(running)

	login := setupCheck{ID: "tailscale.login", Group: "tailscale", Title: "Signed in to Tailscale"}
	switch {
	case cli == "" || stErr != nil:
		login.State, login.Detail, login.Fix = stUnknown, "Start Tailscale first", open
		if cli == "" {
			login.Fix = nil
		}
	case backend == "NeedsLogin":
		login.State, login.Detail, login.Fix = stBad, "Sign in with the account your phone uses", fix("tailscale.login", "Sign in")
	case backend == "Running" || backend == "NeedsMachineAuth" || backend == "Starting":
		who := cmp.Or(st.SelfLogin, "tagged device")
		if st.Tailnet != "" && st.Tailnet != who {
			who += " · " + st.Tailnet
		}
		login.State, login.Detail = stOK, who
	default:
		login.State, login.Detail, login.Fix = stUnknown, "Turn Tailscale on", open
	}
	add(login)

	addr := setupCheck{ID: "tailscale.address", Group: "tailscale", Title: "Tailscale address"}
	selfIP := netip.Addr{}
	if st != nil {
		selfIP, _ = netip.ParseAddr(st.Self.IPv4)
	}
	switch {
	case selfIP.IsValid() && IsTailscale(selfIP) && backend == "Running":
		addr.State, addr.Detail = stOK, selfIP.String()
		if st.Self.DNSName != "" {
			addr.Detail += " · " + st.Self.DNSName
		}
	case cli == "" || stErr != nil || backend != "Running":
		addr.State, addr.Detail = stUnknown, "Appears once Tailscale is connected"
	default:
		addr.State, addr.Detail = stBad, "This PC has no Tailscale address yet"
	}
	add(addr)
	for i := tsAt; i < len(out); i++ {
		out[i].Optional = true
	}
	away := s.hasTailscale()

	// Network
	fw := setupCheck{ID: "firewall", Group: "network", Title: "Firewall lets your devices in", State: snap.fw[0], Detail: snap.fw[1],
		// Windows' rule is the Tailscale one (scoped to tailnet addresses); the home network's own rule is the lan
		// row's "Allow". macOS' check is the app's own block, which stops the home network too.
		Optional: !away && setupPlatform() == "windows"}
	if fw.State != stOK && s.opt.Setup.FirewallFix != "" {
		label := "Allow Orbithread"
		if s.opt.Setup.FirewallFix == "firewall.open" {
			label = "Open Firewall settings"
		}
		fw.Fix = fix(s.opt.Setup.FirewallFix, label)
	}
	add(fw)

	lt := setupCheck{ID: "listen.tailscale", Group: "network", Title: "Orbithread reachable over Tailscale", Optional: true}
	switch hp := net.JoinHostPort(snap.hip, strconv.Itoa(s.opt.Port)); {
	case snap.hip == "":
		lt.State, lt.Detail = stUnknown, "Appears once Tailscale is connected"
	case snap.health == nil:
		lt.State, lt.Detail = stOK, "Orbithread answers on "+hp
	default:
		lt.State, lt.Detail, lt.Fix = stBad, "Orbithread doesn't answer on "+hp, fix("listen.restart", "Restart listening")
	}
	add(lt)
	add(s.lanCheck(cfg))

	// Permissions
	if !s.opt.Demo {
		for _, p := range s.opt.OSPerms() {
			c := setupCheck{ID: "os." + p.ID, Group: "permissions", Title: p.Label, Detail: p.Why, State: stOK, Optional: p.Optional}
			switch {
			case p.Unknown: // the OS doesn't say: the button shows where to look
				c.State, c.Fix = stUnknown, fix("os."+p.ID, "Open Settings")
			case !p.Granted:
				c.State, c.Fix = stBad, fix("os."+p.ID, "Open Settings")
			}
			add(c)
		}
	}
	as := setupCheck{ID: "autostart", Group: "permissions", Title: "Start with this computer"}
	switch {
	case s.opt.SetAutostart == nil:
		as.State, as.Detail, as.Optional = stUnknown, "Not available here", true
	case cfg.Autostart:
		as.State, as.Detail = stOK, "Orbithread starts when you sign in"
	default:
		as.State, as.Detail, as.Fix = stWarn, "Your devices can't reach this PC until you open Orbithread", fix("autostart.on", "Turn on")
	}
	add(as)

	// Phone
	var phones []string
	for _, d := range cfg.Devices {
		if !d.Agent() {
			phones = append(phones, d.Name)
		}
	}
	ph := setupCheck{ID: "phone.paired", Group: "phone", Title: "Phone paired", State: stBad, Detail: "No phone paired yet"}
	if len(phones) > 0 {
		ph.State, ph.Detail = stOK, strings.Join(phones, ", ")
	}
	add(ph)
	return out
}

// lanCheck: the home network transport (optional).
func (s *Server) lanCheck(c config.Config) setupCheck {
	away := s.hasTailscale()
	// Required only while it is the one way in: no Tailscale and the Home network switch on.
	ch := setupCheck{ID: "lan", Group: "network", Title: "Home network", Optional: away || !s.lanOn(c)}
	s.alt.mu.Lock()
	on, ips, port, lerr := s.alt.lan != nil, slices.Clone(s.alt.lanIPs), s.alt.lanPort, s.alt.lanErr
	s.alt.mu.Unlock()
	cur := ""
	for _, n := range s.opt.LANNets() { // the preferred adapter's network, as GET /api/connections names it
		if n.Name != "" {
			cur = homeNetName(n)
			break
		}
	}
	q, ask := s.homeQuestion(c)
	switch {
	case !s.lanOn(c):
		ch.State, ch.Detail, ch.Fix = stWarn, "Turned off in Settings → Connections", fix("lan.on", "Turn on")
	case ask:
		// asked once per network: "Yes" trusts it, "Not here" stops the question for it (setup page 1, 5.1)
		ch.State, ch.Network, ch.Wired = stWarn, homeNetName(q), q.Type == "ethernet"
		ch.Detail = "Is “" + ch.Network + "” your home network? Orbithread will work here without Tailscale. Say yes only for your own network."
		ch.Fix, ch.No = fix("lan.trust."+netTag(q.Name), "Yes"), fix("lan.nothome."+netTag(q.Name), "Not here")
	case on:
		var a []string
		for _, ip := range ips {
			a = append(a, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		}
		ch.State, ch.Network, ch.Detail = stOK, cur, "Listening on "+strings.Join(a, ", ")
	case lerr == lanAskFirst:
		ch.State, ch.Detail, ch.Fix = stWarn, "Let Orbithread through the firewall on your home network", fix("lan.on", "Allow")
	case lerr != "" && lerr != "not on a trusted network" && lerr != "no home network connection":
		ch.State, ch.Detail, ch.Fix = stWarn, lerr, fix("lan.on", "Try again")
	case cur == "":
		ch.State, ch.Detail = stUnknown, "Connect this PC to your home Wi-Fi"
	case lerr == "" && c.LAN.AnyNetwork:
		ch.State, ch.Detail = stUnknown, "Starting…"
	default: // on a network the user said isn't home
		ch.State, ch.Detail = stUnknown, "Not on your home network now. Orbithread works when this PC is on it"
	}
	return ch
}

// getSetup: GET /api/setup (local) → {"platform", "checks":[…]}.
func (s *Server) getSetup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), setupBudget)
	defer cancel()
	checks := s.setupChecks(ctx)
	// away: Tailscale ("Away from home") is on here; ready: every required check but the phone is ok (5.1)
	writeJSON(w, http.StatusOK, map[string]any{"platform": setupPlatform(), "checks": checks, "away": s.hasTailscale(),
		"ready": setupAllSet(checks)})
}

// ---- fixes ---------------------------------------------------------------------------------------------

var errUnknownFix = errors.New("unknown fix")

func (s *Server) runSetupFix(ctx context.Context, id string) error {
	h := s.opt.Setup
	if p, ok := strings.CutPrefix(id, "os."); ok {
		if s.opt.Demo {
			return nil
		}
		if !slices.ContainsFunc(s.opt.OSPerms(), func(x platform.OSPerm) bool { return x.ID == p }) {
			return errUnknownFix
		}
		if err := s.opt.OpenOSPerm(p); err != nil {
			if errors.Is(err, platform.ErrUnsupported) {
				return errUnknownFix
			}
			return err
		}
		return nil
	}
	if tag, ok := strings.CutPrefix(id, "lan.trust."); ok {
		return s.trustCurrentNetwork(tag)
	}
	if tag, ok := strings.CutPrefix(id, "lan.nothome."); ok {
		return s.notHomeNetwork(tag)
	}
	switch id {
	case "tailscale.install", "tailscale.open", "tailscale.login", "firewall.allow", "firewall.open", "listen.restart",
		"lan.on", "autostart.on":
	default:
		return errUnknownFix
	}
	if (id == "firewall.allow" || id == "firewall.open") && id != h.FirewallFix {
		return errUnknownFix // the other OS's fix
	}
	if s.opt.Demo {
		return nil
	}
	switch id {
	case "tailscale.install":
		return s.opt.Desktop.OpenURL(downloadURL)
	case "tailscale.open":
		return h.OpenTailscale()
	case "tailscale.login":
		return h.TailscaleLogin(s.opt.Desktop.OpenURL)
	case "firewall.allow", "firewall.open":
		return h.FixFirewall(s.opt.Port)
	case "listen.restart":
		return s.rebindTailscale(ctx)
	case "lan.on":
		if _, err := s.cfg.Update(func(c *config.Config) error {
			c.LAN.Full = c.LAN.Full || !c.LANAuto
			c.LAN.Enabled, c.LAN.Allowed, c.LANAuto = true, true, true // the click is the consent the firewall prompt needs
			return nil
		}); err != nil {
			return err
		}
		s.kickAlt()
		return nil
	case "autostart.on":
		if s.opt.SetAutostart == nil {
			return errors.New("autostart isn't available here")
		}
		if err := s.opt.SetAutostart(true); err != nil {
			return err
		}
		_, err := s.cfg.Update(func(c *config.Config) error { c.Autostart = true; return nil })
		return err
	}
	return errUnknownFix
}

// netTag names a network in a fix id (names hold "/" and spaces): 12 hex characters of its SHA-256.
// setupAllSet: every required check is ok, the phone aside (setup's second page pairs it).
func setupAllSet(checks []setupCheck) bool {
	for _, c := range checks {
		if !c.Optional && c.State != stOK && c.ID != "phone.paired" {
			return false
		}
	}
	return true
}

func netTag(name string) string {
	h := sha256.Sum256([]byte(name))
	return hex.EncodeToString(h[:6])
}

// trustCurrentNetwork: setup's "Yes, it’s my home network" (PROTOCOL 20.1). It trusts the network the question
// named only while this PC is still on it, so a network that changed after the question was shown is never trusted.
func (s *Server) trustCurrentNetwork(tag string) error {
	name := ""
	for _, n := range s.opt.LANNets() {
		if n.Name != "" && netTag(n.Name) == tag {
			name = n.Name
		}
	}
	if name == "" || platform.GenericNetworkName(name) || len([]rune(name)) > 96 {
		return errors.New("this PC is on another network now: check again")
	}
	if s.opt.Demo {
		return nil
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		if !slices.Contains(c.LAN.Networks, name) {
			if len(c.LAN.Networks) >= config.MaxLANNetworks {
				return errors.New("too many home networks: remove one in Settings → Connections")
			}
			c.LAN.Networks = append(c.LAN.Networks, name)
		}
		c.LAN.Carried = slices.DeleteFunc(c.LAN.Carried, func(n string) bool { return n == name })
		c.LAN.NotHome = cleanNotHome(c.LAN.NotHome, c.LAN.Networks)
		c.LAN.Enabled, c.LAN.Allowed = true, true // the click is the consent the firewall prompt needs
		return nil
	}); err != nil {
		return err
	}
	s.kickAlt()
	return nil
}

// rebindTailscale re-reads this PC's Tailscale addresses and re-binds the listeners on them (closing and
// re-opening the ones that are bound but didn't answer), then refreshes discovery.
func (s *Server) rebindTailscale(ctx context.Context) error {
	s.setup.invalidate()
	st, err := s.tsStatus(ctx)
	if err != nil {
		return errors.New("Tailscale isn't running")
	}
	var ips []netip.Addr
	for _, ip := range st.Self.IPs {
		if a, err := netip.ParseAddr(ip); err == nil {
			ips = append(ips, a)
		}
	}
	if len(ips) == 0 {
		return errors.New("this PC has no Tailscale address yet")
	}
	if s.lns == nil {
		return errors.New("Orbithread isn't listening yet")
	}
	s.lns.sync(nil) // closes the Tailscale listeners (loopback stays)
	s.lns.sync(ips)
	if s.reg != nil {
		go s.reg.RefreshNow(context.Background())
	}
	return nil
}

// postSetupFix: POST /api/setup/fix/{fix} (local) → {"ok":true,"checks":[…]} | {"ok":false,"error"} (404 unknown fix,
// 500 the fix failed).
func (s *Server) postSetupFix(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("fix")
	if err := s.runSetupFix(r.Context(), id); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errUnknownFix) {
			code = http.StatusNotFound
		}
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.setup.invalidate()
	ctx, cancel := context.WithTimeout(r.Context(), setupBudget)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "checks": s.setupChecks(ctx)})
}

// ---- connection test -----------------------------------------------------------------------------------

type setupResult struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Kind   string `json:"kind"` // pc | phone
	Paired bool   `json:"paired"`
	OK     bool   `json:"ok"`
	MS     *int64 `json:"ms,omitempty"`
	Via    string `json:"via,omitempty"` // direct | relay
	Error  string `json:"error,omitempty"`

	port int // PCs: API port
}

// testTargets: every paired device, then the tailnet's phones that aren't paired (one row per address).
func (s *Server) testTargets(ctx context.Context) []setupResult {
	var out []setupResult
	seen := map[string]bool{}
	for _, d := range s.cfg.Get().Devices {
		r := setupResult{ID: d.ID, Name: d.Name, IP: d.Host, Kind: "phone", Paired: true}
		if d.Agent() {
			r.Kind, r.port = "pc", cmp.Or(d.Port, model.DefaultPort)
		}
		if r.IP != "" {
			seen[r.IP] = true
		}
		out = append(out, r)
	}
	if st, err := s.tsStatus(ctx); err == nil && st != nil {
		for _, p := range st.Peers {
			if isPhoneOS(p.OS) && p.IPv4 != "" && !seen[p.IPv4] && !st.Self.Has(p.IPv4) {
				seen[p.IPv4] = true
				out = append(out, setupResult{Name: p.HostName, IP: p.IPv4, Kind: "phone"})
			}
		}
	}
	return out
}

// isPhoneOS: a Tailscale node's OS is a phone's (Android or iOS).
func isPhoneOS(os string) bool { return compat.PeerOS("", os).Mobile() }

func (s *Server) testOne(ctx context.Context, r *setupResult) {
	ip, err := netip.ParseAddr(r.IP)
	if err != nil || !IsTailscale(ip) {
		r.Error = "no Tailscale address known"
		return
	}
	pong, perr := s.opt.Setup.TailscalePing(ctx, ip)
	if perr == nil {
		ms := pong.Time.Milliseconds()
		r.OK, r.MS, r.Via = true, &ms, "relay"
		if pong.Direct {
			r.Via = "direct"
		}
	}
	if r.Kind != "pc" {
		if perr != nil {
			r.Error = "not reachable"
		}
		return
	}
	// a PC: Orbit itself must answer too
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+net.JoinHostPort(ip.String(), strconv.Itoa(r.port))+"/api/ping", nil)
	if err == nil {
		var resp *http.Response
		if resp, err = s.plainClient().Do(req); err == nil {
			var p model.Ping
			json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&p)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || p.App != model.App {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
		}
	}
	switch {
	case err == nil && perr != nil: // reachable, though `tailscale ping` failed (no CLI)
		ms := time.Since(start).Milliseconds()
		r.OK, r.MS = true, &ms
	case err != nil && perr == nil:
		r.OK, r.Error = false, "Tailscale reaches it, but Orbithread doesn't answer"
	case err != nil:
		r.Error = "not reachable"
	}
}

// plainClient is the client without the agent token (s.base) that never follows a redirect.
func (s *Server) plainClient() *http.Client {
	c := *s.base
	c.CheckRedirect = noRedirects
	return &c
}

// postSetupTest: POST /api/setup/test (local) → {"results":[…]}, every target in parallel, within 8 s.
func (s *Server) postSetupTest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), testBudget)
	defer cancel()
	targets := s.testTargets(ctx)
	done := make([]chan struct{}, len(targets))
	results := make([]setupResult, len(targets))
	for i := range targets {
		done[i] = make(chan struct{})
		go func() {
			defer close(done[i])
			t := targets[i]
			s.testOne(ctx, &t)
			results[i] = t
		}()
	}
	out := make([]setupResult, len(targets))
	for i := range targets {
		select {
		case <-done[i]:
			out[i] = results[i]
		case <-ctx.Done():
			select {
			case <-done[i]:
				out[i] = results[i]
			default:
				out[i] = targets[i]
				out[i].Error = "no answer in time"
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/setup", s.localOnly(s.getSetup))
		s.mux.Handle("POST /api/setup/fix/{fix}", s.localOnly(s.postSetupFix))
		s.mux.Handle("POST /api/setup/test", s.localOnly(s.postSetupTest))
	})
}
