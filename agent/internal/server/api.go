// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/wol"
)

func ok(w http.ResponseWriter) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) }

func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	if onThisPC(r) && (!s.dashboardHost(r) || !s.sameOrigin(r)) { // DNS rebinding: a website must not learn this PC's name
		forbid(w)
		return
	}
	if ip, ok := remoteIP(r); ok && !ip.IsLoopback() && viaOf(r) == "" && !s.tailnetHost(r.Host) { // the same over Tailscale
		forbid(w)
		return
	}
	// A ping with a token over the home network / Bluetooth authenticates (a phone's warm link, PROTOCOL 20.2), so
	// the connection isn't closed as unauthenticated; without one it's answered but stays unauthenticated, and
	// tells only that Orbit runs here: anyone on the home network can ask, so not this PC's name, OS or version
	// (PROTOCOL 20.1). Tailscale callers already passed the WhoIs gate (the owner's own devices) and get it all.
	cfg := s.cfg.Get()
	if viaOf(r) != "" {
		if bearer(r) == "" {
			writeJSON(w, http.StatusOK, model.Ping{App: model.App, Proto: model.ProtoVersion, ID: cfg.ID})
			return
		}
		if _, ok := s.authenticate(w, r, true); !ok {
			return
		}
	}
	osName := runtime.GOOS
	if s.opt.Demo {
		osName = "windows"
	}
	writeJSON(w, http.StatusOK, model.Ping{App: model.App, Proto: model.ProtoVersion, ID: cfg.ID, Name: cfg.Name,
		Kind: cfg.Kind, OS: osName, Version: s.opt.Version})
}

// tailnetHost reports whether a request's Host names this PC the way Orbit's own devices do over Tailscale: an IP
// address, or this PC's MagicDNS name (whole or its first label). A page that rebinds its own domain to this PC's
// Tailscale address sends that domain, and is refused.
func (s *Server) tailnetHost(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	h = strings.ToLower(strings.TrimSuffix(strings.Trim(h, "[]"), "."))
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	_, dns := s.reg.TailscaleSelf()
	dns = strings.ToLower(strings.TrimSuffix(dns, "."))
	short, _, _ := strings.Cut(dns, ".")
	return h != "" && (h == dns || h == short)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	st := s.reg.SelfStatus()
	st.Connect = s.connectInfo()
	if !seesLocation(peerOf(r)) { // "location" covers this PC's position and where its accessories were last seen
		st.Location = nil
		st.Accessories = slices.Clone(st.Accessories)
		for i := range st.Accessories {
			st.Accessories[i].Location = nil
		}
	}
	writeJSON(w, http.StatusOK, st)
}

func truthy(v string) bool { return v == "1" || v == "true" }

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if truthy(q.Get("refresh")) {
		s.reg.RefreshNow(r.Context())
	}
	devs := uniqueIDs(s.reg.Snapshot(truthy(q.Get("all"))), func(d model.Device) string { return d.ID })
	if p := peerOf(r); p == nil || !p.Local {
		devs = withoutTrust(devs) // trust levels are for this PC's dashboard (docs/V3-API.md 3)
	}
	if !seesLocation(peerOf(r)) {
		devs = withoutLocation(devs)
	}
	writeJSON(w, http.StatusOK, model.DevicesResponse{Self: s.cfg.ID(), Devices: devs, Time: time.Now().UTC()})
}

type wakeResult struct {
	model.ActionResult
	SentTo []string `json:"sentTo,omitempty"`
}

func (s *Server) wol(w http.ResponseWriter, r *http.Request) {
	var req model.WolRequest
	if !decode(w, r, &req) {
		return
	}
	mac, err := wol.ParseMAC(req.MAC)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid MAC address")
		return
	}
	if !validBroadcast(req.Broadcast) {
		writeErr(w, http.StatusBadRequest, "invalid broadcast address")
		return
	}
	s.wake(w, mac, req.Broadcast, "", "")
}

// wake sends the wake packet. id: the device it is for ("" unknown): a PC this one shares its mouse with is told it
// was woken on purpose once it is up (sharewoke.go).
func (s *Server) wake(w http.ResponseWriter, mac, broadcast, name, id string) {
	res := wakeResult{ActionResult: model.ActionResult{OK: true, Action: model.ActWake, Message: "Wake signal sent"}}
	switch {
	case s.opt.Demo:
		if name != "" {
			res.Message = "Wake signal sent to " + name
		}
	case s.opt.DryRun:
		logf("dry-run: wake %s", mac)
		res.Message = "dry-run: wake"
	default:
		sent, err := s.opt.WOL(mac, broadcast)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		logf("wake %s sent to %s", mac, strings.Join(sent, ", "))
		res.SentTo = sent
		s.shareWoke(id)
	}
	writeJSON(w, http.StatusOK, res)
}

func validBroadcast(b string) bool {
	if b == "" {
		return true
	}
	a, err := netip.ParseAddr(strings.TrimSpace(b))
	return err == nil && a.Is4()
}

// report: POST /api/report — only a paired phone, and only about itself (PROTOCOL 19.3).
func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p.Local || auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only paired phones report")
		return
	}
	var rep model.Report
	if !decode(w, r, &rep) {
		return
	}
	if id := strings.TrimSpace(rep.ID); id != "" && id != p.DeviceID {
		writeErr(w, http.StatusBadRequest, "a phone can only report about itself")
		return
	}
	rep.ID = p.DeviceID
	rep.Time = clampTime(rep.Time, s.now())
	rep.Via = viaOf(r) // never what the phone says
	// Only a Tailscale source address identifies the phone's tailnet node; loopback/LAN addresses don't.
	if ip, ok := remoteIP(r); ok && rep.Network.TailscaleIP == "" && IsTailscale(ip) {
		rep.Network.TailscaleIP = ip.String()
	}
	s.reg.AddReport(rep)
	ok(w)
}

// publicConfig is the config as the API shows it: the PIN hash and the pairing tokens never leave config.json.
func publicConfig(c config.Config) config.Config {
	c.Lock.PinHash = ""
	c.IslandSites = nil      // keep local installations and reminder history private
	c.AgentLink = nil        // the AI agents' token hash; the dashboard reads GET /api/agentlink (docs/PROTOCOL.md 40)
	c.RemoteAgents = nil     // token hashes; the dashboard reads GET /api/agents/remote (PROTOCOL 46)
	c.ShareMouse.Admin = nil // other PCs' admin password keys; GET /api/sharemouse says which PCs have one
	for i := range c.Devices {
		c.Devices[i].TokenHash, c.Devices[i].OutToken = "", ""
		if p := c.Devices[i].Push; p != nil { // the pair's signing key stays in config.json (PROTOCOL 44.6)
			c.Devices[i].Push = &config.PushTarget{Relay: p.Relay, To: p.To, Box: p.Box, Updated: p.Updated}
		}
	}
	return c
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, publicConfig(s.cfg.Get()))
}

func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Name      *string           `json:"name"`
		Kind      *string           `json:"kind"`
		Autostart *bool             `json:"autostart"`
		TrustTags *[]string         `json:"trustTags"`
		Notify    *bool             `json:"notify"`
		Location  *bool             `json:"location"`
		Clipboard *bool             `json:"clipboardSync"`
		Screen    *bool             `json:"screen"`
		Charge    *int              `json:"chargeLimit"`
		WalkAway  *config.WalkAway  `json:"walkAwayLock"`
		LAN       *config.LAN       `json:"lan"`
		Bluetooth *config.Bluetooth `json:"bluetooth"`
		// docs/V3-API.md 5; absent members stay as they are
		Labs *struct {
			Screen  *bool `json:"screen"`
			IOSPush *bool `json:"iosPush"`
		} `json:"labs"`
		Modules *struct {
			Calls         *bool `json:"calls"`
			Notifications *bool `json:"notifications"`
			Remote        *bool `json:"remote"`
		} `json:"modules"`
		LANAuto        *bool `json:"lanAuto"`
		LeftHomeNotice *bool `json:"leftHomeNotice"` // PROTOCOL 26.5
		// docs/SYNC.md 1; absent members stay as they are, "snoozeUntil": null / "pos": null clear
		Island *islandPut `json:"island"`
		Sync   *struct {
			Media *bool `json:"media"`
			DND   *bool `json:"dnd"`
		} `json:"sync"`
		AdbPath *string    `json:"adbPath"` // PROTOCOL 24: "" = look for adb by itself
		DND     *dndPut    `json:"dnd"`     // PROTOCOL 25.3: Do Not Disturb's exceptions (sync_config.go)
		Popups  *popupsPut `json:"popups"`  // PROTOCOL 33 (popups.go)
		Theme   *themePut  `json:"theme"`   // PROTOCOL 34 (theme.go)
		Look    *lookPut   `json:"look"`    // PROTOCOL 69 (look.go): {"wallpaper": bool}
		// setup finished (the dashboard's first-run pages): remembered by this PC for every window and browser
		Onboarded *bool `json:"onboarded"`
		// Settings → About → "Advanced settings": every setting shows (off: the tuning and developer rows hide)
		AdvancedSettings *bool `json:"advancedSettings"`
		// Home's "Set up Orbit" bar (docs/ONBOARDING.md 5): the whole object, replaced; seen is cleaned (cleanSeen)
		SetupBar *config.SetupBar `json:"setupBar"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.AdbPath != nil && strings.TrimSpace(*in.AdbPath) != "" {
		p, err := adbFinder().CheckPath(*in.AdbPath)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		*in.AdbPath = p
	}
	if msg := in.DND.check(); msg != "" { // PROTOCOL 25.3
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := in.Theme.check(); msg != "" { // PROTOCOL 34
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := in.Popups.check(s.opt.Now()); msg != "" { // PROTOCOL 33
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := in.Island.check(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if l := in.LAN; l != nil {
		if l.Port == 0 {
			l.Port = st.Get().LAN.Port
		}
		nets := []string{}
		for _, n := range l.Networks {
			if n = strings.TrimSpace(n); n != "" && !slices.Contains(nets, n) {
				nets = append(nets, n)
			}
		}
		l.Networks = nets
		if l.NotHome == nil { // a client that doesn't know "notHome" keeps the answers
			l.NotHome = st.Get().LAN.NotHome
		}
		l.NotHome = cleanNotHome(l.NotHome, nets)
		labels := map[string]string{}
		for n, lb := range l.Labels {
			if lb = platform.CleanDisplay(lb, 40); lb != "" && slices.Contains(nets, n) {
				labels[n] = lb
			}
		}
		l.Labels = labels
		if len(labels) == 0 {
			l.Labels = nil
		}
		switch {
		case l.Port <= 1024 || l.Port > 65535 || l.Port == s.opt.Port:
			writeErr(w, http.StatusBadRequest, "home network port must be 1025–65535 and not the Tailscale port")
			return
		case len(nets) > config.MaxLANNetworks:
			writeErr(w, http.StatusBadRequest, "at most 16 trusted networks")
			return
		case slices.ContainsFunc(nets, func(n string) bool { return utf8.RuneCountInString(n) > 96 }):
			writeErr(w, http.StatusBadRequest, "network names are at most 96 characters")
			return
		case slices.ContainsFunc(nets, platform.GenericNetworkName):
			writeErr(w, http.StatusBadRequest, "\"Unidentified network\" can't be trusted: it stands for every network Windows couldn't identify")
			return
		}
	}
	if in.Charge != nil && *in.Charge != 0 && (*in.Charge < config.MinChargeLimit || *in.Charge > 100) {
		writeErr(w, http.StatusBadRequest, "chargeLimit must be 0 (off) or 50–100")
		return
	}
	if wa := in.WalkAway; wa != nil {
		if wa.BtName = strings.TrimSpace(wa.BtName); wa.GraceSec == 0 {
			wa.GraceSec = config.DefaultGraceSec
		}
		switch {
		case wa.Enabled && wa.BtName == "":
			writeErr(w, http.StatusBadRequest, "pick the Bluetooth device to watch")
			return
		case len(wa.BtName) > 248:
			writeErr(w, http.StatusBadRequest, "Bluetooth name is too long")
			return
		case wa.GraceSec < config.MinGraceSec || wa.GraceSec > config.MaxGraceSec:
			writeErr(w, http.StatusBadRequest, "graceSec must be between 10 and 3600")
			return
		case wa.MinRSSI != 0 && (wa.MinRSSI < -110 || wa.MinRSSI > -30):
			writeErr(w, http.StatusBadRequest, "minRssi must be 0 (off) or between -110 and -30 dBm")
			return
		}
	}
	if in.Name != nil {
		if *in.Name = strings.TrimSpace(*in.Name); !validName(*in.Name) {
			writeErr(w, http.StatusBadRequest, "name must be 1–64 characters")
			return
		}
	}
	if in.Kind != nil && *in.Kind != "pc" && *in.Kind != "laptop" {
		writeErr(w, http.StatusBadRequest, `kind must be "pc" or "laptop"`)
		return
	}
	if in.TrustTags != nil {
		tags := *in.TrustTags
		for i, t := range tags {
			tags[i] = strings.TrimSpace(t)
			if !strings.HasPrefix(tags[i], "tag:") || len(tags[i]) > 64 || strings.ContainsAny(tags[i], " ,") {
				writeErr(w, http.StatusBadRequest, `trusted tags look like "tag:server"`)
				return
			}
		}
		if len(tags) > 16 {
			writeErr(w, http.StatusBadRequest, "at most 16 trusted tags")
			return
		}
	}
	if in.Autostart != nil && s.opt.SetAutostart != nil && !s.opt.Demo && !trial(r) {
		if err := s.opt.SetAutostart(*in.Autostart); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't change autostart: "+err.Error())
			return
		}
	}
	var before config.Config
	cfg, err := st.Update(func(c *config.Config) error {
		before = *c
		if in.Name != nil {
			c.Name = *in.Name
		}
		if in.Kind != nil {
			c.Kind = *in.Kind
		}
		if in.Autostart != nil {
			c.Autostart = *in.Autostart
		}
		if in.TrustTags != nil {
			c.TrustTags = slices.Compact(slices.Sorted(slices.Values(*in.TrustTags)))
		}
		if in.Notify != nil {
			c.Notify = *in.Notify
		}
		if in.Location != nil {
			c.Location = *in.Location
		}
		if in.Clipboard != nil {
			c.ClipboardSync = *in.Clipboard
		}
		if in.Screen != nil {
			c.Screen = *in.Screen
		}
		if in.Charge != nil {
			c.ChargeLimit = *in.Charge
		}
		if in.WalkAway != nil {
			c.WalkAwayLock = *in.WalkAway
		}
		if in.LAN != nil {
			allowed := c.LAN.Allowed // set by POST /api/connections/lan/allow only
			carried := c.LAN.Carried // until the home question is answered
			c.LAN = *in.LAN
			c.LAN.Allowed = allowed
			c.LAN.Carried = keepCarried(carried, c.LAN.Networks)
		}
		if in.Bluetooth != nil {
			c.Bluetooth = config.Bluetooth{Enabled: in.Bluetooth.Enabled, UserSet: true}
		}
		if in.Labs != nil {
			setBool(&c.Labs.Screen, in.Labs.Screen)
			setBool(&c.Labs.IOSPush, in.Labs.IOSPush)
		}
		if m := in.Modules; m != nil {
			setBool(&c.Modules.Calls, m.Calls)
			setBool(&c.Modules.Notifications, m.Notifications)
			setBool(&c.Modules.Remote, m.Remote)
		}
		if in.LANAuto != nil && *in.LANAuto && !c.LANAuto { // the Home network switch, back on: with its full access
			c.LAN.Full = true
		}
		setBool(&c.LANAuto, in.LANAuto)
		setBool(&c.LeftHomeNotice, in.LeftHomeNotice)
		setBool(&c.Onboarded, in.Onboarded)
		setBool(&c.AdvancedSettings, in.AdvancedSettings)
		if b := in.SetupBar; b != nil {
			c.SetupBar = config.SetupBar{Done: b.Done, Later: b.Later, Seen: cleanSeen(b.Seen)}
		}
		in.Island.apply(&c.Island)
		in.DND.apply(&c.DND)                    // PROTOCOL 25.3
		in.Popups.apply(&c.Popups, s.opt.Now()) // PROTOCOL 33
		in.Theme.apply(&c.Theme)                // PROTOCOL 34
		in.Look.apply(&c.Look)                  // PROTOCOL 69
		if in.AdbPath != nil {
			c.AdbPath = strings.TrimSpace(*in.AdbPath)
		}
		if sy := in.Sync; sy != nil {
			before := c.Sync
			setBool(&c.Sync.Media, sy.Media)
			setBool(&c.Sync.DND, sy.DND)
			if c.Sync.Media != before.Media || c.Sync.DND != before.DND {
				c.Sync.At = s.now().UTC() // a user change: broadcast as sync_settings (configChanged)
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if in.LAN != nil || in.Bluetooth != nil {
		s.kickAlt()
	}
	if in.Sync != nil && cfg.Sync != before.Sync {
		s.sendSyncSettings(cfg.Sync)                       // docs/SYNC.md 3: every device shows the same switches
		if cfg.Sync.DND && !before.Sync.DND && s.dndOn() { // … and the same Do Not Disturb from the start
			s.sendDND(cfg, true, s.now())
		}
	}
	writeJSON(w, http.StatusOK, publicConfig(cfg))
}

// setBool sets *dst to *v when v is given.
func setBool(dst, v *bool) {
	if v != nil {
		*dst = *v
	}
}

// cleanSeen keeps the setup bar's decided features that look like feature ids (lowercase letters, digits and "-", at
// most 40), each once, at most config.MaxSetupSeen; nil when none.
func cleanSeen(ids []string) []string {
	var out []string
	for _, id := range ids {
		if len(out) == config.MaxSetupSeen {
			break
		}
		if id == "" || len(id) > 40 || slices.Contains(out, id) || strings.ContainsFunc(id, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
		}) {
			continue
		}
		out = append(out, id)
	}
	return out
}

func validName(n string) bool { return n != "" && utf8.RuneCountInString(n) <= 64 }

// patchDevice edits an override: absent field = unchanged, null = clear.
func (s *Server) patchDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var raw map[string]json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	var edits []func(*config.Override)
	for k, v := range raw {
		null := bytes.Equal(bytes.TrimSpace(v), []byte("null"))
		bad := func(msg string) { writeErr(w, http.StatusBadRequest, msg) }
		switch k {
		case "name":
			var n string
			if !null {
				if json.Unmarshal(v, &n) != nil || !validName(strings.TrimSpace(n)) {
					bad("name must be 1–64 characters")
					return
				}
			}
			edits = append(edits, func(o *config.Override) { o.Name = strings.TrimSpace(n) })
		case "kind":
			var kind string
			if !null && (json.Unmarshal(v, &kind) != nil || !slices.Contains(registry.Kinds, kind)) {
				bad("unknown kind")
				return
			}
			edits = append(edits, func(o *config.Override) { o.Kind = kind })
		case "hidden":
			var hidden bool
			if !null && json.Unmarshal(v, &hidden) != nil {
				bad("hidden must be true or false")
				return
			}
			edits = append(edits, func(o *config.Override) { o.Hidden = hidden })
		case "wake":
			var wk *model.WakeInfo
			if !null {
				var in model.WakeInfo
				var mac string
				err := json.Unmarshal(v, &in)
				if err == nil {
					mac, err = wol.ParseMAC(in.MAC)
				}
				if err != nil || !validBroadcast(in.Broadcast) {
					bad("wake needs a valid MAC (and optional IPv4 broadcast)")
					return
				}
				wk = &model.WakeInfo{MAC: mac, Broadcast: strings.TrimSpace(in.Broadcast)}
			}
			edits = append(edits, func(o *config.Override) { o.Wake = wk })
		}
	}
	if _, found := s.reg.Device(id); !found {
		if _, has := s.cfg.Get().Overrides[id]; !has {
			writeErr(w, http.StatusNotFound, "unknown device")
			return
		}
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		o := c.Overrides[id]
		for _, e := range edits {
			e(&o)
		}
		if o.IsZero() {
			delete(c.Overrides, id)
		} else {
			c.Overrides[id] = o
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if d, found := s.reg.Device(id); found {
		writeJSON(w, http.StatusOK, d)
		return
	}
	ok(w)
}

func (s *Server) addManual(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Host, Kind, MAC, Broadcast string }
	if !decode(w, r, &in) {
		return
	}
	m := config.Manual{ID: "m:" + config.RandomHex(4), Name: strings.TrimSpace(in.Name), Host: strings.TrimSpace(in.Host),
		Kind: in.Kind, Broadcast: strings.TrimSpace(in.Broadcast)}
	switch {
	case !validName(m.Name):
		writeErr(w, http.StatusBadRequest, "name must be 1–64 characters")
		return
	case m.Host == "" || len(m.Host) > 253 || strings.ContainsAny(m.Host, " /\\?#@"):
		writeErr(w, http.StatusBadRequest, "host must be an IP address or host name")
		return
	case m.Kind != "" && !slices.Contains(registry.Kinds, m.Kind):
		writeErr(w, http.StatusBadRequest, "unknown kind")
		return
	case !validBroadcast(m.Broadcast):
		writeErr(w, http.StatusBadRequest, "invalid broadcast address")
		return
	}
	if strings.TrimSpace(in.MAC) != "" {
		mac, err := wol.ParseMAC(in.MAC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid MAC address")
			return
		}
		m.MAC = mac
	}
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Manual = append(c.Manual, m); return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.reg.ProbeManualNow()
	d, _ := s.reg.Device(m.ID)
	writeJSON(w, http.StatusOK, d)
}

var errNotFound = errors.New("not found")

func (s *Server) deleteManual(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.cfg.Update(func(c *config.Config) error {
		i := slices.IndexFunc(c.Manual, func(m config.Manual) bool { return m.ID == id })
		if i < 0 {
			return errNotFound
		}
		c.Manual = slices.Delete(c.Manual, i, i+1)
		delete(c.Overrides, id)
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "unknown device")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
	default:
		ok(w)
	}
}

// uniqueIDs keeps the first item per id: lists the API returns never repeat one (the dashboard keys by id).
func uniqueIDs[T any](items []T, id func(T) string) []T {
	seen := make(map[string]bool, len(items))
	return slices.DeleteFunc(items, func(it T) bool {
		k := id(it)
		if seen[k] {
			return true
		}
		seen[k] = true
		return false
	})
}
