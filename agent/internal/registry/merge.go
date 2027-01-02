// SPDX-License-Identifier: GPL-3.0-or-later

package registry

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/tailscale"
)

// input is a consistent copy of the registry state; build is a pure function of it.
type input struct {
	cfg     config.Config
	self    model.Status
	port    int
	now     time.Time
	ts      *tailscale.Status
	tsAt    time.Time
	agents  []agent
	reports []storedReport
	probes  map[string]probeResult
	all     bool
}

// host is a device that brings accessories along. ring: it can ring them (a phone, or an agent listing ring);
// agent: it is an Orbit agent (a PC), which rings only accessories that say so (Accessory.Ring).
type host struct {
	id     string
	online bool
	at     time.Time
	acc    []model.Accessory
	ring   bool
	agent  bool
}

// ringKinds are the accessories a phone rings by kind (PROTOCOL 9); anything else only with Accessory.Ring.
var ringKinds = map[string]bool{"earbuds": true, "headphones": true}

var accessoryKinds = map[string]bool{"earbuds": true, "headphones": true, "mouse": true, "keyboard": true,
	"controller": true, "speaker": true, "tag": true}

// Kinds are all valid Device kinds.
var Kinds = []string{"pc", "laptop", "server", "phone", "tablet", "watch", "earbuds", "headphones", "mouse",
	"keyboard", "controller", "speaker", "tag", "other"}

func build(in input) []model.Device {
	var (
		devs  []model.Device
		hosts []host
		used  = map[string]bool{} // tailscale peer ids merged into another device
		ids   = map[string]bool{}
		peers []tailscale.Node
	)
	if in.ts != nil {
		peers = in.ts.Peers
	}
	peerFor := func(ip string) *tailscale.Node {
		for i := range peers {
			if ip != "" && peers[i].Has(ip) {
				used[peers[i].ID] = true
				return &peers[i]
			}
		}
		return nil
	}
	add := func(d model.Device) {
		ids[d.ID] = true
		devs = append(devs, d)
	}

	// self, merged with Tailscale Self
	d := fromStatus(in.self)
	d.Source, d.Agent, d.Online, d.Port, d.LastSeen, d.UpdatedAt = "self", true, true, in.port, &in.now, in.now
	d.Host = in.self.Network.TailscaleIP
	if in.ts != nil && in.ts.Self.IPv4 != "" {
		d.Host, d.DNS = in.ts.Self.IPv4, in.ts.Self.DNSName
	}
	peerFor(d.Host)
	add(d)
	hosts = append(hosts, host{d.ID, true, in.now, in.self.Accessories, slices.Contains(d.Actions, model.ActRing), true})

	// agents; if one id shows up under two addresses a reachable copy wins, over the home network before Tailscale
	// (home first, PROTOCOL 20.9: the home copy is pinned and on a confirmed network), else the most recently
	// reachable one
	agents := slices.Clone(in.agents)
	reach := func(a agent) bool { return a.online && !a.unpaired }
	sort.SliceStable(agents, func(i, j int) bool {
		if ri, rj := reach(agents[i]), reach(agents[j]); ri != rj {
			return ri
		}
		if agents[i].lan != agents[j].lan {
			return agents[i].lan
		}
		return agents[i].lastOK.After(agents[j].lastOK)
	})
	for _, a := range agents {
		p := peerFor(a.host)
		var d model.Device
		if a.status != nil {
			d = fromStatus(*a.status)
		} else {
			d = model.Device{ID: a.ping.ID, Name: a.ping.Name, Kind: orDefault(a.ping.Kind, "pc"), OS: a.ping.OS, Actions: []string{}}
		}
		if d.ID == "" || ids[d.ID] {
			continue
		}
		d.Source, d.Agent, d.Online, d.Host, d.Port = "agent", true, a.online, a.host, a.port
		if a.off && !a.online && !a.unpaired { // it answered that Orbit is off there (PROTOCOL 11.1)
			d.Off, d.Battery, d.Actions = true, nil, offActions(d.Actions)
		}
		d.LastSeen, d.UpdatedAt = latest(a.lastOK, seen(p)), a.lastOK
		if a.lastOK.IsZero() {
			d.UpdatedAt = in.tsAt
		}
		if p != nil {
			d.DNS = p.DNSName
		}
		if a.lan {
			d.Via = "lan"
		}
		if d.Network != nil {
			if !a.lan {
				d.Network.TailscaleIP = orDefault(d.Network.TailscaleIP, a.host)
			}
			d.Network.LatencyMs = 0
			if a.online && !a.unpaired {
				d.Network.LatencyMs = a.latency
			}
		}
		if a.unpaired {
			d.Note, d.Actions, d.CustomActions = notPaired, []string{}, nil
		}
		if a.unpaired || !a.online {
			d.Media, d.DNDState = nil, model.DNDState{} // last known media of an agent we can't reach is not "now playing"
		}
		add(d)
		if a.status != nil && !a.unpaired {
			hosts = append(hosts, host{d.ID, d.Online, a.lastOK, a.status.Accessories, slices.Contains(d.Actions, model.ActRing), true})
		}
	}

	// paired PCs that have not answered since Orbit started: asleep or switched off when it came up. Discovery
	// only learns a PC that answers, so without this one would be listed as a bare Tailscale device until it is
	// back, with no tile to wake it from and no place for the shared mouse.
	for _, pd := range in.cfg.Devices {
		if pd.OutToken == "" || pd.ID == "" || ids[pd.ID] {
			continue
		}
		d := model.Device{ID: pd.ID, Name: orDefault(pd.Name, pd.ID), Kind: orDefault(pd.Kind, "pc"), OS: pd.OS,
			Source: "agent", Agent: true, Host: pd.Host, Port: pd.Port, UpdatedAt: in.tsAt, Actions: []string{}}
		p := peerFor(pd.Host)
		for i := range peers {
			if p == nil && pd.NodeID != "" && peers[i].ID == pd.NodeID {
				used[peers[i].ID] = true
				p = &peers[i]
			}
		}
		if p != nil {
			d.DNS, d.Host = p.DNSName, orDefault(d.Host, p.IPv4)
		}
		d.LastSeen = latest(seen(p))
		add(d)
	}

	// phone reports, merged with their Tailscale peer by IP
	reports := slices.Clone(in.reports)
	sort.SliceStable(reports, func(i, j int) bool { return reports[i].Received.After(reports[j].Received) })
	for _, sr := range reports {
		rep := sr.Report
		if rep.ID == "" || ids[rep.ID] {
			continue
		}
		n := rep.Network
		n.LatencyMs = 0
		d := model.Device{ID: rep.ID, Name: orDefault(rep.Name, rep.ID), Kind: orDefault(rep.Kind, "phone"), OS: rep.OS,
			Source: "report", Battery: rep.Battery, Network: &n, Host: n.TailscaleIP, Location: rep.Location, UpdatedAt: sr.Received.UTC(),
			Actions: []string{model.ActRing, model.ActRingStop}}
		ios := strings.EqualFold(rep.OS, "ios")
		if ios && rep.IOS != nil {
			status := *rep.IOS
			status.Foreground = sr.foreground(in.now)
			d.IOS = &status
			if !status.Find {
				d.Actions = []string{}
			}
		}
		if !ios && rep.Telephony {
			d.Actions = append(d.Actions, model.ActCall, model.ActSMS)
		}
		p := peerFor(n.TailscaleIP)
		if p != nil {
			d.Online, d.DNS, d.Host = p.Online, p.DNSName, orDefault(d.Host, p.IPv4)
		} else {
			d.Online = in.now.Sub(sr.Received) < reportFresh
		}
		d.LastSeen = latest(sr.Received.UTC(), seen(p))
		if rep.Off { // Orbit turned off on the phone (PROTOCOL 11.1): offline until a report without "off", nothing to ring
			d.Online, d.Off, d.Battery, d.Actions = false, true, nil, []string{}
		}
		d.LiveCalls = rep.LiveCalls
		if !ios {
			d.Control = cleanControl(rep.Control, rep.Off)
		}
		if d.Online && in.now.Sub(sr.Received) < reportFresh {
			if !ios {
				d.Media = rep.Media // phones report media on change (PROTOCOL 22.1)
				d.DNDState = cleanDND(rep.DNDState)
			}
			d.Via = rep.Via
		}
		add(d)
		hosts = append(hosts, host{d.ID, d.Online, sr.Received, rep.Accessories, true, false})
	}

	// Tailscale peers nobody claimed
	for _, p := range peers {
		if used[p.ID] || ids["ts:"+p.ID] || funnelRelay(p) {
			continue
		}
		d := model.Device{ID: "ts:" + p.ID, Name: orDefault(p.HostName, p.IPv4), Kind: guessKind(p.OS), OS: strings.ToLower(p.OS),
			Source: "tailscale", Online: p.Online, Host: p.IPv4, DNS: p.DNSName, UpdatedAt: in.tsAt, Actions: []string{}}
		if p.Online {
			d.LastSeen = &in.tsAt
		} else {
			d.LastSeen = latest(p.LastSeen)
		}
		add(d)
	}

	// manual devices
	for _, m := range in.cfg.Manual {
		if ids[m.ID] {
			continue
		}
		pr := in.probes[m.ID]
		d := model.Device{ID: m.ID, Name: m.Name, Kind: orDefault(m.Kind, "other"), Source: "manual", Host: m.Host,
			Online: pr.online, LastSeen: latest(pr.lastOK), UpdatedAt: pr.at.UTC(), Actions: []string{}}
		if pr.at.IsZero() {
			d.UpdatedAt = in.now
		}
		if m.MAC != "" {
			d.Wake = &model.WakeInfo{MAC: m.MAC, Broadcast: m.Broadcast}
		}
		add(d)
	}

	// accessories, one row per accessory id across all hosts; the user's own phones (already devices) are left out
	ringers := map[string]bool{} // accessories whose parent rings them by kind (checked after overrides)
	ringNow := map[string]bool{} // accessories whose parent says it can ring them now
	findHub := map[string]bool{} // Find Hub tags a phone lists (docs/PHONE-LINK.md 5): no ring, primary "find"
	mine := ownPhones(in)
	type cand struct {
		acc model.Accessory
		h   host
	}
	rank := func(c cand) int {
		switch {
		case c.acc.Connected && c.h.online:
			return 2
		case c.acc.Connected:
			return 1
		}
		return 0
	}
	lastConn := func(c cand) time.Time {
		if c.acc.LastConnected != nil {
			return *c.acc.LastConnected
		}
		return time.Time{}
	}
	best := map[string]cand{}
	lastSeen := map[string]model.Accessory{} // per id: newest location and lastConnected of any copy
	var order []string
	for _, h := range hosts {
		for _, a := range h.acc {
			if a.ID == "" || mine.has(a) {
				continue
			}
			ls := lastSeen[a.ID]
			if a.Location != nil && (ls.Location == nil || a.Location.Time.After(ls.Location.Time)) {
				ls.Location = a.Location
			}
			if a.LastConnected != nil && (ls.LastConnected == nil || a.LastConnected.After(*ls.LastConnected)) {
				ls.LastConnected = a.LastConnected
			}
			lastSeen[a.ID] = ls
			c := cand{a, h}
			old, seen := best[a.ID]
			switch {
			case !seen:
				order = append(order, a.ID)
				best[a.ID] = c
			case rank(c) > rank(old):
				best[a.ID] = c
			case rank(c) == rank(old) && rank(c) == 0 && !lastConn(c).Equal(lastConn(old)):
				if lastConn(c).After(lastConn(old)) { // nowhere connected: the host that had it last
					best[a.ID] = c
				}
			case rank(c) == rank(old) && c.h.at.After(old.h.at):
				best[a.ID] = c
			}
		}
	}
	for _, id := range order {
		c := best[id]
		conn := c.acc.Connected
		d := model.Device{ID: "acc:" + id, Name: orDefault(c.acc.Name, id), Kind: orDefault(c.acc.Kind, "other"), Source: "accessory",
			Battery: c.acc.Battery, ParentID: c.h.id, Connected: &conn, Online: c.h.online && conn, UpdatedAt: c.h.at.UTC(), Actions: []string{}}
		d.Location, d.LastConnected = cmp.Or(c.acc.Location, lastSeen[id].Location), cmp.Or(c.acc.LastConnected, lastSeen[id].LastConnected)
		switch {
		case c.acc.Source == model.AccFindHub:
			findHub[d.ID] = true
		case !c.h.ring:
		case c.acc.Ring && c.acc.Connected:
			ringNow[d.ID] = true
		case !c.h.agent:
			ringers[d.ID] = true
		}
		if d.Online {
			d.LastSeen = latest(c.h.at.UTC())
		}
		if !ids[d.ID] {
			add(d)
		}
	}

	// user overrides last, then the actions that depend on them
	var out []model.Device
	for _, d := range devs {
		if o, ok := in.cfg.Overrides[d.ID]; ok {
			d.Name = orDefault(o.Name, d.Name)
			d.Kind = orDefault(o.Kind, d.Kind)
			d.Hidden = o.Hidden
			if o.Wake != nil {
				w := *o.Wake
				d.Wake = &w
			}
		}
		if d.Source == "agent" {
			if p, ok := in.cfg.Device(d.ID); !ok || !p.Agent() || p.OutToken == "" || d.Note == notPaired {
				d.Look = nil
			} else if !d.Online && d.Look == nil && p.LastLook != (model.Look{}) {
				d.Look = p.LastLook.Clean()
			}
		}
		if l, ok := in.cfg.Looks[d.ID]; ok && !d.HasOwnLook() { // PROTOCOL 69.1
			look := l.Look()
			d.Look = &look
		}
		if d.Actions == nil {
			d.Actions = []string{}
		}
		if ringNow[d.ID] || ringers[d.ID] && ringKinds[d.Kind] {
			d.Actions = append(d.Actions, model.ActRing, model.ActRingStop)
		}
		if d.Wake != nil && d.Note != notPaired && !slices.Contains(d.Actions, model.ActWake) {
			d.Actions = append(d.Actions, model.ActWake)
		}
		d.Caps = caps(d, in.cfg)
		if findHub[d.ID] {
			d.Caps = append(d.Caps, model.CapFindHub)
		}
		d.Primary = primary(d)
		if p, ok := in.cfg.Device(d.ID); ok {
			d.Trust = auth.TrustOf(p.Perms, p.Kind) // the server shows it to the local session only
		}
		if !d.Hidden || in.all {
			out = append(out, d)
		}
	}
	return arrange(out)
}

// phoneIDs identifies the user's Orbit phones (and PCs) among Bluetooth accessories: by learnt Bluetooth address,
// else by Bluetooth name for accessories that look like a phone or computer (kind phone / other).
type phoneIDs struct{ addrs, names map[string]bool }

func ownPhones(in input) phoneIDs {
	p := phoneIDs{addrs: map[string]bool{}, names: map[string]bool{}}
	name := func(n string) {
		if n = model.BTName(n); n != "" {
			p.names[n] = true
		}
	}
	for _, d := range in.cfg.Devices {
		if d.Kind == "phone" || d.Kind == "tablet" {
			name(d.Name)
			name(in.cfg.Overrides[d.ID].Name)
		}
		if a := model.NormMAC(d.BtAddr); a != "" {
			p.addrs[a] = true
		}
	}
	for _, sr := range in.reports {
		name(sr.Report.BtName)
		name(sr.Report.Name)
		name(in.cfg.Overrides[sr.Report.ID].Name)
	}
	for _, a := range in.agents {
		if a.status != nil {
			name(a.status.Hostname)
		}
	}
	return p
}

func (p phoneIDs) has(a model.Accessory) bool {
	if mac, ok := strings.CutPrefix(a.ID, "bt:"); ok && p.addrs[model.NormMAC(mac)] {
		return true
	}
	return (a.Kind == "phone" || a.Kind == "other") && p.names[model.BTName(a.Name)]
}

// powerActions are the actions behind the "power" capability.
var powerActions = []string{model.ActLock, model.ActSleep, model.ActShutdown, model.ActRestart, model.ActLogoff,
	model.ActHibernate, model.ActScreenOff}

// caps lists what UIs offer for d (docs/V3-API.md 3): derived from its actions and state, then narrowed by this
// agent's labs and modules. Another agent's "screen" action already says its own labs.screen is on.
func caps(d model.Device, cfg config.Config) []string {
	out := []string{}
	has := func(a string) bool { return slices.Contains(d.Actions, a) }
	add := func(c string, ok bool) {
		if ok {
			out = append(out, c)
		}
	}
	phone := d.Source == "report"
	peerAgent := d.Agent && d.Source != "self" && d.Note != notPaired
	add(model.CapPower, slices.ContainsFunc(powerActions, has))
	add(model.CapWake, has(model.ActWake))
	add(model.CapMedia, has(model.ActPlayPause) || phone && d.Media != nil)
	add(model.CapVolume, has(model.ActVolumeSet) || phone && d.Media != nil) // phones: media_control volume (PROTOCOL 22.2)
	add(model.CapRing, has(model.ActRing))
	add(model.CapSend, peerAgent || phone)
	screen := peerAgent && has(model.ActScreen) && cfg.Labs.Screen
	add(model.CapRemote, screen && cfg.Modules.Remote) // trackpad + keyboard ride the screen session (PROTOCOL 19.6)
	add(model.CapScreen, screen)
	add(model.CapCalls, phone && has(model.ActCall) && cfg.Modules.Calls)
	add(model.CapNotify, phone && !strings.EqualFold(d.OS, "ios") && cfg.Modules.Notifications)
	add(model.CapDND, d.DND != nil && d.DNDSettable && (d.Online || d.Source == "self"))
	return out
}

// primary is the action the tile shows as its one button: wake while asleep, play/pause while playing, lock
// for PCs, ring for phones and accessories ("" = none).
func primary(d model.Device) string {
	has := func(c string) bool { return slices.Contains(d.Caps, c) }
	switch {
	case !d.Online && has(model.CapWake):
		return model.ActWake
	case d.Online && d.Media != nil && d.Media.State == model.MediaPlaying && has(model.CapMedia):
		return model.ActPlayPause
	case d.Agent && slices.Contains(d.Actions, model.ActLock):
		return model.ActLock
	case has(model.CapRing):
		return model.ActRing
	case has(model.CapFindHub):
		return model.ActFind
	}
	return ""
}

func fromStatus(s model.Status) model.Device {
	n := s.Network
	d := model.Device{ID: s.ID, Name: orDefault(s.Name, s.Hostname), Kind: orDefault(s.Kind, "pc"), OS: s.OS, Network: &n,
		Location: s.Location, Actions: slices.Clone(s.Actions), CustomActions: slices.Clone(s.CustomActions),
		Pending: s.Pending, Upcoming: slices.Clone(s.Upcoming), KeepAwake: s.KeepAwake, PowerSaver: s.PowerSaver, OrbitSaver: s.OrbitSaver, OrbitSaverWhy: s.OrbitSaverWhy, Gaming: s.Gaming, GamingUntil: s.GamingUntil, CodingMode: s.CodingMode, Features: s.Features, Look: s.Look.Clean(), Volume: s.Volume, Media: s.Media.Clean(),
		DNDState: cleanDND(s.DNDState)}
	if s.Battery != nil {
		b := *s.Battery
		d.Battery = &b
	}
	if len(s.Wake) > 0 {
		w := s.Wake[0]
		d.Wake = &w
	}
	return d
}

// arrange sorts by group, online first, then name; accessories follow their parent.
func arrange(devs []model.Device) []model.Device {
	parents := map[string]bool{}
	for _, d := range devs {
		if d.Source != "accessory" {
			parents[d.ID] = true
		}
	}
	var top []model.Device
	kids := map[string][]model.Device{}
	for _, d := range devs {
		if d.Source == "accessory" && parents[d.ParentID] {
			kids[d.ParentID] = append(kids[d.ParentID], d)
		} else {
			top = append(top, d)
		}
	}
	less := func(a, b model.Device) int {
		return cmp.Or(cmp.Compare(group(a), group(b)), cmp.Compare(online(b), online(a)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	}
	slices.SortStableFunc(top, less)
	out := make([]model.Device, 0, len(devs))
	for _, d := range top {
		k := kids[d.ID]
		slices.SortStableFunc(k, less)
		out = append(append(out, d), k...)
	}
	return out
}

func group(d model.Device) int {
	switch {
	case d.Source == "self":
		return 0
	case d.Agent:
		return 1
	case d.Kind == "phone" || d.Kind == "tablet":
		return 2
	case d.Kind == "watch":
		return 3
	case d.Source == "accessory" || accessoryKinds[d.Kind]:
		return 4
	case d.Kind == "server":
		return 5
	}
	return 6
}

func online(d model.Device) int {
	if d.Online {
		return 1
	}
	return 0
}

func guessKind(os string) string {
	switch strings.ToLower(os) {
	case "android", "ios":
		return "phone"
	case "windows":
		return "pc"
	case "macos":
		return "laptop"
	case "linux":
		return "server"
	}
	return "other"
}

func seen(p *tailscale.Node) time.Time {
	if p == nil {
		return time.Time{}
	}
	return p.LastSeen
}

// latest returns the newest non-zero time, or nil.
func latest(ts ...time.Time) *time.Time {
	var best time.Time
	for _, t := range ts {
		if t.After(best) {
			best = t
		}
	}
	if best.IsZero() {
		return nil
	}
	best = best.UTC()
	return &best
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// cleanDND copies a reported Do Not Disturb state, keeping the device name it follows short and printable.
func cleanDND(d model.DNDState) model.DNDState {
	if d.DND != nil {
		on := *d.DND
		d.DND = &on
	}
	r := []rune(strings.Join(strings.Fields(d.DNDFollowing), " "))
	d.DNDFollowing = string(r[:min(len(r), 64)])
	return d
}

// funnelRelay: Tailscale's own Funnel relays (hostname funnel-ingress-node, tag:ingress). They show up as peers once
// Funnel is on for any device of the tailnet, can't be removed, and aren't the owner's devices.
func funnelRelay(p tailscale.Node) bool {
	return p.HostName == "funnel-ingress-node" || slices.Contains(p.Tags, "tag:ingress")
}

// offActions: what a PC where Orbit is off can still be asked: only waking it (a magic packet needs no Orbit).
func offActions(acts []string) []string {
	if slices.Contains(acts, model.ActWake) {
		return []string{model.ActWake}
	}
	return []string{}
}

// cleanControl is what a phone's report says about "Control from your PC" (PROTOCOL 52.1): nil for an older app;
// never on while Orbit is turned off there; keys "full" or else "text".
func cleanControl(c *model.Control, off bool) *model.Control {
	if c == nil || c.V < 1 {
		return nil
	}
	out := model.Control{V: 1, On: c.On && !off, Keys: model.ControlKeysText}
	if c.Keys == model.ControlKeysFull {
		out.Keys = model.ControlKeysFull
	}
	return &out
}
