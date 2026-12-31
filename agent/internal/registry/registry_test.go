// SPDX-License-Identifier: GPL-3.0-or-later

package registry

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/tailscale"
)

var t0 = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func ids(devs []model.Device) []string {
	var out []string
	for _, d := range devs {
		out = append(out, d.ID)
	}
	return out
}

func find(t *testing.T, devs []model.Device, id string) model.Device {
	t.Helper()
	for _, d := range devs {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("device %s missing from %v", id, ids(devs))
	return model.Device{}
}

func peer(id, host, os, ip string, online bool) tailscale.Node {
	return tailscale.Node{ID: id, HostName: host, DNSName: host + ".ts.net", OS: os, IPs: []string{ip, "fd7a:115c:a1e0::" + id}, IPv4: ip, Online: online}
}

func mergeInput() input {
	buds := model.Accessory{ID: "bt:AA", Name: "Buds", Kind: "earbuds", Battery: &model.Battery{Level: 70}}
	connectedBuds := buds
	connectedBuds.Connected = true
	return input{
		now:  t0,
		tsAt: t0,
		port: 47800,
		cfg: config.Config{
			Manual: []config.Manual{
				{ID: "m:1", Name: "Printer", Host: "192.168.1.9"},
				{ID: "m:2", Name: "Old PC", Host: "192.168.1.50", Kind: "pc", MAC: "AA:BB:CC:DD:EE:01"},
			},
			Overrides: map[string]config.Override{
				"ts:nas":    {Name: "NAS box"},
				"android-2": {Hidden: true},
				"ts:ipad":   {Wake: &model.WakeInfo{MAC: "AA:BB:CC:DD:EE:02"}},
			},
		},
		self: model.Status{ID: "self1", Name: "Desk", Kind: "pc", OS: "windows", Actions: []string{"sleep", "lock"},
			Network:     model.Network{Type: "ethernet"},
			Wake:        []model.WakeInfo{{MAC: "AA:BB:CC:DD:EE:00", Iface: "Ethernet"}},
			Accessories: []model.Accessory{buds, {ID: "bt:BB", Name: "XM5", Kind: "headphones", Connected: true, Ring: true}}},
		ts: &tailscale.Status{
			Self: tailscale.Node{ID: "self", IPv4: "100.64.0.1", IPs: []string{"100.64.0.1"}, DNSName: "desk.ts.net", Online: true},
			Peers: []tailscale.Node{
				peer("pixel", "pixel", "android", "100.64.0.2", true),
				peer("laptop", "laptop", "windows", "100.64.0.3", true),
				peer("nas", "nas", "linux", "100.64.0.4", false),
				peer("ipad", "ipad", "iOS", "100.64.0.5", true),
				peer("pc2", "pc2", "windows", "100.64.0.6", true),
			},
		},
		agents: []agent{
			{host: "100.64.0.3", port: 47800, online: true, latency: 18, lastOK: t0,
				status: &model.Status{ID: "lap1", Name: "Laptop", Kind: "laptop", Actions: []string{"sleep"},
					Network: model.Network{Type: "wifi"}, Wake: []model.WakeInfo{{MAC: "AA:BB:CC:DD:EE:03"}},
					Accessories: []model.Accessory{buds}}},
			{host: "100.64.0.6", port: 47800, online: true, unpaired: true, lastOK: t0,
				ping: model.Ping{App: "orbit", ID: "pc2", Name: "PC2", Kind: "pc"}},
		},
		reports: []storedReport{
			{Received: t0.Add(-time.Minute), Report: model.Report{ID: "android-1", Name: "Pixel", Kind: "phone",
				Network: model.Network{Type: "wifi", TailscaleIP: "100.64.0.2"}, Accessories: []model.Accessory{connectedBuds,
					{ID: "bt:W1", Name: "Watch", Kind: "watch", Connected: true}}}},
			{Received: t0.Add(-30 * time.Minute), Report: model.Report{ID: "android-2", Name: "Stale"}},
			{Received: t0.Add(-5 * time.Minute), Report: model.Report{ID: "android-3", Name: "Fresh"}},
		},
		probes: map[string]probeResult{"m:1": {online: true, at: t0, lastOK: t0}, "m:2": {online: false, at: t0}},
	}
}

func TestMergeRules(t *testing.T) {
	devs := build(mergeInput())

	want := []string{
		"self1", "acc:bt:BB", // self first, its accessory right after
		"lap1", "pc2", // agents, by name
		"android-3", "ts:ipad", // phones by name: Fresh, ipad, Pixel
		"android-1", "acc:bt:W1", "acc:bt:AA", // watch before other accessories under the parent
		"ts:nas",     // servers
		"m:1", "m:2", // others, online first
	}
	if got := ids(devs); !slices.Equal(got, want) {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}

	self := find(t, devs, "self1")
	if self.Source != "self" || !self.Online || !self.Agent || self.Host != "100.64.0.1" || self.DNS != "desk.ts.net" ||
		!slices.Equal(self.Actions, []string{"sleep", "lock", "wake"}) || self.Wake.MAC != "AA:BB:CC:DD:EE:00" {
		t.Errorf("self = %+v", self)
	}

	lap := find(t, devs, "lap1")
	if lap.Source != "agent" || !lap.Online || lap.DNS != "laptop.ts.net" || lap.Network.LatencyMs != 18 ||
		lap.Network.TailscaleIP != "100.64.0.3" || !slices.Equal(lap.Actions, []string{"sleep", "wake"}) {
		t.Errorf("laptop = %+v %+v", lap, lap.Network)
	}

	pc2 := find(t, devs, "pc2")
	if !pc2.Online || pc2.Note != "not paired" || len(pc2.Actions) != 0 || !pc2.Agent {
		t.Errorf("unauthorized agent = %+v", pc2)
	}

	// tailscale ↔ report merge by IP
	px := find(t, devs, "android-1")
	if !px.Online || px.DNS != "pixel.ts.net" || px.Host != "100.64.0.2" || px.Source != "report" ||
		!slices.Equal(px.Actions, []string{"ring", "ring_stop"}) {
		t.Errorf("report = %+v", px)
	}

	// accessory dedupe: connected copy (on the phone) wins over self's and laptop's disconnected copies
	buds := find(t, devs, "acc:bt:AA")
	if buds.ParentID != "android-1" || !*buds.Connected || !buds.Online {
		t.Errorf("buds = %+v", buds)
	}

	// online rules: report without peer → fresh (<20 min) online, stale offline (and hidden by override)
	if !find(t, devs, "android-3").Online {
		t.Error("fresh report should be online")
	}
	if find(t, devs, "m:2").Online || !find(t, devs, "m:1").Online {
		t.Error("manual probe state not applied")
	}

	// overrides + kind guess
	nas := find(t, devs, "ts:nas")
	if nas.Name != "NAS box" || nas.Kind != "server" || nas.Online {
		t.Errorf("nas = %+v", nas)
	}
	ipad := find(t, devs, "ts:ipad")
	if ipad.Kind != "phone" || !slices.Equal(ipad.Actions, []string{"wake"}) || ipad.Wake.MAC != "AA:BB:CC:DD:EE:02" {
		t.Errorf("ipad = %+v", ipad)
	}
	if m2 := find(t, devs, "m:2"); !slices.Equal(m2.Actions, []string{"wake"}) {
		t.Errorf("manual with MAC actions = %v", m2.Actions)
	}

	// hidden + all
	in := mergeInput()
	in.all = true
	stale := find(t, build(in), "android-2")
	if !stale.Hidden || stale.Online {
		t.Errorf("stale = %+v", stale)
	}
}

func TestAgentSelfMergeAndDuplicates(t *testing.T) {
	in := mergeInput()
	// an agent answering with our own id must never show up twice; nor a report claiming an agent id
	in.agents = append(in.agents, agent{host: "100.64.0.9", online: true, lastOK: t0, status: &model.Status{ID: "self1", Name: "Ghost"}})
	in.reports = append(in.reports, storedReport{Received: t0, Report: model.Report{ID: "lap1", Name: "Fake"}})
	devs := build(in)
	n := 0
	for _, d := range devs {
		if d.ID == "self1" || d.ID == "lap1" {
			n++
		}
	}
	if n != 2 || find(t, devs, "self1").Name != "Desk" || find(t, devs, "lap1").Name != "Laptop" {
		t.Fatalf("duplicates: %v", ids(devs))
	}
}

func TestAccessoryFollowsParentOnline(t *testing.T) {
	in := mergeInput()
	in.ts.Peers[0].Online = false // the Pixel goes offline
	devs := build(in)
	if find(t, devs, "android-1").Online {
		t.Fatal("report must follow its matched peer")
	}
	// earbuds: every copy is now either disconnected or on an offline parent → connected copy, offline
	buds := find(t, devs, "acc:bt:AA")
	if buds.Online || buds.ParentID != "android-1" {
		t.Errorf("buds = %+v", buds)
	}
	if find(t, devs, "acc:bt:W1").Online {
		t.Error("watch of an offline phone must be offline")
	}
}

type fakeAgent struct {
	srv  *httptest.Server
	mode atomic.Int32 // 0 ok, 1 unauthorized, 2 Orbit turned off there (503 off), 3 paused for a while (503)
}

func newFakeAgent(t *testing.T, key string) *fakeAgent {
	f := &fakeAgent{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: "orbit", Proto: 1, ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows"})
		case "/api/status":
			if f.mode.Load() == 1 || r.Header.Get("Authorization") != "Bearer "+key {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if m := f.mode.Load(); m == 2 || m == 3 { // PROTOCOL 48.2's 503
				w.WriteHeader(http.StatusServiceUnavailable)
				if m == 2 {
					w.Write([]byte(`{"error":"Orbithread is off on Laptop.","paused":true,"off":true}`))
				} else {
					w.Write([]byte(`{"error":"Orbithread is paused on Laptop until 6:40 PM.","paused":true,"until":"2026-01-01T18:40:00Z"}`))
				}
				return
			}
			json.NewEncoder(w).Encode(model.Status{ID: "lap1", Name: "Laptop", Kind: "laptop", Actions: []string{"sleep"},
				Accessories: []model.Accessory{{ID: "bt:CC", Name: "Mouse", Kind: "mouse", Connected: true}}})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestDiscoveryAndPolling(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Desk"})
	const tok = "tok-for-lap"
	fa := newFakeAgent(t, tok)
	_, portStr, _ := net.SplitHostPort(fa.srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	r := New(Options{Config: cfg, AgentPort: port, Port: 47800,
		Tailscale: func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{Self: tailscale.Node{IPv4: "100.64.0.1"},
				Peers: []tailscale.Node{peer("lap", "laptop", "windows", "127.0.0.1", true)}}, nil
		},
		Accessories: func(context.Context) []model.Accessory { return nil },
		Probe:       func(context.Context, string) bool { return false },
	})
	ctx := context.Background()
	paired := false
	r.SetAgentAuth(func(context.Context, string) bool { return true },
		func(_ context.Context, host string) (string, bool) { return tok, paired && host == "127.0.0.1" })
	r.discover(ctx)
	lap := find(t, r.Snapshot(false), "lap1")
	if lap.Note != "not paired" || len(lap.Actions) != 0 {
		t.Fatalf("unpaired agent: %+v", lap)
	}
	if u := r.Unpaired(); len(u) != 1 || u[0].ID != "lap1" || u[0].Host != "127.0.0.1" || u[0].Port != port {
		t.Fatalf("unpaired list %+v", u)
	}
	paired = true
	r.pollAgents(ctx)
	if len(r.Unpaired()) != 0 {
		t.Fatal("paired agent still listed as unpaired")
	}
	lap = find(t, r.Snapshot(false), "lap1")
	if !lap.Online || lap.Source != "agent" || lap.Network.LatencyMs < 1 || lap.Port != port || lap.DNS != "laptop.ts.net" {
		t.Fatalf("after discovery: %+v", lap)
	}
	if acc := find(t, r.Snapshot(false), "acc:bt:CC"); acc.ParentID != "lap1" || !acc.Online {
		t.Fatalf("agent accessory: %+v", acc)
	}
	if online, total := r.Counts(); online != 2 || total != 2 {
		t.Fatalf("counts %d/%d", online, total)
	}

	fa.mode.Store(1)
	r.pollAgents(ctx)
	lap = find(t, r.Snapshot(false), "lap1")
	if !lap.Online || lap.Note != "not paired" || len(lap.Actions) != 0 {
		t.Fatalf("after 401: %+v", lap)
	}

	fa.srv.Close()
	r.pollAgents(ctx)
	if lap = find(t, r.Snapshot(false), "lap1"); lap.Online || lap.Note != "" {
		t.Fatalf("after server gone: %+v", lap)
	}
}

// A PC where Orbit was turned off answers its 503 with "off" (PROTOCOL 11.1, 48.2): Off, offline, not an error,
// until it answers again; a timed pause is plain offline as before.
func TestAgentTurnedOff(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Desk"})
	const tok = "tok-for-lap"
	fa := newFakeAgent(t, tok)
	_, portStr, _ := net.SplitHostPort(fa.srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	r := New(Options{Config: cfg, AgentPort: port, Port: 47800,
		Tailscale: func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{Self: tailscale.Node{IPv4: "100.64.0.1"},
				Peers: []tailscale.Node{peer("lap", "laptop", "windows", "127.0.0.1", true)}}, nil
		},
		Accessories: func(context.Context) []model.Accessory { return nil },
		Probe:       func(context.Context, string) bool { return false },
	})
	ctx := context.Background()
	r.SetAgentAuth(func(context.Context, string) bool { return true },
		func(_ context.Context, host string) (string, bool) { return tok, host == "127.0.0.1" })
	r.discover(ctx)
	r.pollAgents(ctx)
	if lap := find(t, r.Snapshot(false), "lap1"); !lap.Online || lap.Off {
		t.Fatalf("on: %+v", lap)
	}
	fa.mode.Store(2)
	r.pollAgents(ctx)
	lap := find(t, r.Snapshot(false), "lap1")
	if lap.Online || !lap.Off || lap.Note != "" || len(lap.Actions) != 0 || lap.LastSeen == nil {
		t.Fatalf("turned off: %+v", lap)
	}
	if b, _ := json.Marshal(lap); !strings.Contains(string(b), `"off":true`) || !strings.Contains(string(b), `"online":false`) {
		t.Fatalf("device list: %s", b) // an older phone ignores "off" and sees it offline
	}
	fa.mode.Store(3)
	r.pollAgents(ctx)
	if lap = find(t, r.Snapshot(false), "lap1"); lap.Online || lap.Off {
		t.Fatalf("paused for a while: %+v", lap)
	}
	fa.mode.Store(2)
	r.pollAgents(ctx)
	fa.mode.Store(0)
	r.pollAgents(ctx)
	if lap = find(t, r.Snapshot(false), "lap1"); !lap.Online || lap.Off {
		t.Fatalf("on again: %+v", lap)
	}
	if b, _ := json.Marshal(lap); strings.Contains(string(b), `"off"`) {
		t.Fatalf("device list of a device that is on: %s", b)
	}
}

// A phone's goodbye report (PROTOCOL 11.1): Off at once, offline, no battery, nothing to ring, where it was kept;
// a report without "off" brings it back, and Off survives a restart without going stale.
func TestReportTurnedOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reports.json")
	cfg := config.Memory(config.Config{ID: "self1"})
	now := t0
	opts := Options{Config: cfg, ReportsPath: path, Now: func() time.Time { return now },
		Tailscale: func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{Peers: []tailscale.Node{peer("px", "pixel", "android", "100.64.0.7", true)}}, nil
		}}
	r := New(opts)
	ts, _ := opts.Tailscale(context.Background())
	r.mu.Lock()
	r.ts = ts // Tailscale says the phone is online
	r.mu.Unlock()
	loc := &model.Location{Lat: 12.9, Lon: 77.6}
	r.AddReport(model.Report{ID: "android-1", Name: "Pixel", Battery: &model.Battery{Level: 50}, Location: loc,
		Network: model.Network{TailscaleIP: "100.64.0.7"}, Accessories: []model.Accessory{{ID: "bt:AA", Name: "Buds", Kind: "headphones", Connected: true}}})
	if d := find(t, r.Snapshot(false), "android-1"); !d.Online || d.Off {
		t.Fatalf("on: %+v", d)
	}
	now = t0.Add(time.Minute)
	r.AddReport(model.Report{ID: "android-1", Name: "Pixel", Kind: "phone", Network: model.Network{Type: "unknown", TailscaleIP: "100.64.0.7"}, Off: true})
	d := find(t, r.Snapshot(false), "android-1")
	if d.Online || !d.Off || d.Battery != nil || len(d.Actions) != 0 || d.Location == nil || d.Location.Lat != 12.9 {
		t.Fatalf("off (Tailscale still says online): %+v", d)
	}
	r.Close()
	now = t0.Add(3 * time.Hour) // long after reportFresh: still Off, not "seen 3 h ago"
	r2 := New(opts)
	if d = find(t, r2.Snapshot(false), "android-1"); !d.Off || d.Online {
		t.Fatalf("after a restart: %+v", d)
	}
	r2.AddReport(model.Report{ID: "android-1", Name: "Pixel", Battery: &model.Battery{Level: 40}})
	if d = find(t, r2.Snapshot(false), "android-1"); d.Off || !d.Online || d.Battery.Level != 40 {
		t.Fatalf("on again: %+v", d)
	}
}

func TestDiscoveryAdmit(t *testing.T) {
	var pinged atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pinged.Add(1)
		json.NewEncoder(w).Encode(model.Ping{App: "orbit", ID: "x1", Name: "X"})
	}))
	defer srv.Close()
	_, ps, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(ps)
	st := &tailscale.Status{Self: tailscale.Node{IPv4: "100.64.0.1", UserID: 5}, SelfLogin: "me",
		Peers: []tailscale.Node{peer("x", "x", "windows", "127.0.0.1", true)}}
	r := New(Options{Config: config.Memory(config.Config{ID: "self1"}), AgentPort: port,
		Tailscale:   func(context.Context) (*tailscale.Status, error) { return st, nil },
		Accessories: func(context.Context) []model.Accessory { return nil }})
	r.discover(context.Background()) // status-based rule: the peer has another owner
	if pinged.Load() != 0 {
		t.Fatal("pinged a node of another user")
	}
	st.Peers[0].UserID = 5
	st.Peers[0].Shared = true
	r.discover(context.Background())
	if pinged.Load() != 0 {
		t.Fatal("pinged a shared-in node")
	}
	r.SetAgentAuth(func(context.Context, string) bool { return false }, nil)
	st.Peers[0].Shared = false
	r.discover(context.Background())
	if pinged.Load() != 0 {
		t.Fatal("pinged a node the gate refused")
	}
	r.SetAgentAuth(func(context.Context, string) bool { return true }, nil)
	r.discover(context.Background())
	if pinged.Load() != 1 || len(r.Unpaired()) != 1 {
		t.Fatalf("admitted node: %d pings", pinged.Load())
	}
}

func TestReportsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reports.json")
	cfg := config.Memory(config.Config{ID: "self1"})
	now := t0
	opts := Options{Config: cfg, ReportsPath: path, Now: func() time.Time { return now },
		Tailscale: func(context.Context) (*tailscale.Status, error) { return nil, tailscale.ErrNotFound }}
	r := New(opts)
	r.AddReport(model.Report{ID: "android-1", Name: "Pixel", Battery: &model.Battery{Level: 50}, Via: "bt"})
	r.Close()

	r2 := New(opts)
	d := find(t, r2.Snapshot(false), "android-1")
	if d.Battery.Level != 50 || !d.Online || d.Kind != "phone" || d.Via != "bt" {
		t.Fatalf("reloaded: %+v", d)
	}
	now = t0.Add(21 * time.Minute)
	if find(t, r2.Snapshot(false), "android-1").Online {
		t.Fatal("report older than 20 min without a peer must be offline")
	}
}

func TestTCPProbe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := ProbePorts
	defer func() { ProbePorts = old }()
	port := ln.Addr().(*net.TCPAddr).Port
	ProbePorts = []int{port}
	if !TCPProbe(context.Background(), "127.0.0.1") {
		t.Fatal("listening port not detected")
	}
	ln.Close()
	if !TCPProbe(context.Background(), "127.0.0.1") {
		t.Fatal("connection refused must count as online")
	}
}

func TestDemo(t *testing.T) {
	cfg := config.Memory(DemoConfig())
	r := New(Options{Config: cfg, Demo: true, Version: "1.0.0", Actions: func() []string { return demoActions }})
	devs := r.Snapshot(false)
	want := []string{"a1b2c3d4e5f60718", "acc:bt:D4F2A07B3C11", "acc:bt:F8DF15A1B2C3", "acc:bt:3C000000A1F2",
		"5e6f7a8b9c0d1e2f", "acc:bt:B8F6531A2B3C",
		"android-3f2a9c71d0e4b5a6", "acc:bt:E4C1F84A7C9E", "acc:bt:A0B1C2D3E4F5", "acc:bt:140000006A21", "acc:fh:6a21c47d", "acc:bt:5C6D7E8F9A0B",
		"android-9b1c4e7f20a35d68", "ts:nNAS1CNTRL", "m:0a1b2c3d"}
	if got := ids(devs); !slices.Equal(got, want) {
		t.Fatalf("demo order\n got %v\nwant %v", got, want)
	}
	q := find(t, devs, "android-9b1c4e7f20a35d68")
	if q.Online || q.Battery.Level != 40 || q.LastSeen == nil || time.Since(*q.LastSeen) < 2*time.Hour {
		t.Errorf("Q = %+v", q)
	}
	lap := find(t, devs, "5e6f7a8b9c0d1e2f")
	if !lap.Online || lap.Network.LatencyMs != 18 || !lap.Battery.Charging || lap.Wake == nil || !slices.Contains(lap.Actions, "wake") {
		t.Errorf("Laptop = %+v", lap)
	}
	if lost := find(t, devs, "acc:bt:5C6D7E8F9A0B"); lost.Location == nil || lost.Location.Source != "disconnect" ||
		lost.LastConnected == nil || !slices.Equal(lost.Actions, []string{"ring", "ring_stop"}) {
		t.Errorf("lost buds = %+v", lost)
	}
	if xm5 := find(t, devs, "acc:bt:F8DF15A1B2C3"); !slices.Equal(xm5.Caps, []string{"ring"}) || xm5.Primary != "ring" {
		t.Errorf("demo headphones = %v %q", xm5.Caps, xm5.Primary)
	}
	if pad := find(t, devs, "acc:bt:3C000000A1F2"); len(pad.Caps) != 0 || pad.Online || pad.LastConnected == nil {
		t.Errorf("demo controller = %+v", pad)
	}
	if flip := find(t, devs, "acc:bt:B8F6531A2B3C"); flip.ParentID != "5e6f7a8b9c0d1e2f" || flip.Location == nil {
		t.Errorf("demo speaker = %+v", flip)
	}
	if lap.Location == nil || !slices.Contains(lap.Actions, "pause_media") {
		t.Errorf("laptop location/actions = %+v %v", lap.Location, lap.Actions)
	}
	if ip, dns := r.TailscaleSelf(); ip != "100.64.100.16" || dns != "desk.tail0000aa.ts.net" {
		t.Errorf("demo tailscale self %s %s", ip, dns)
	}
}

func TestRingActionsAndLocation(t *testing.T) {
	in := mergeInput()
	gone := t0.Add(-time.Hour)
	spot := &model.Location{Lat: 12.9, Lon: 77.6, Time: gone, Source: "disconnect"}
	in.self.Actions = append(in.self.Actions, "ring", "ring_stop", "pause_media")
	in.self.Location = &model.Location{Lat: 1, Lon: 2, Time: t0, Source: "windows"}
	rep := &in.reports[0].Report
	rep.Location = &model.Location{Lat: 3, Lon: 4, Time: t0, Source: "gps"}
	// the phone's copy of the buds is connected; the laptop's disconnected copy knows where they were last
	in.agents[0].status.Accessories = []model.Accessory{{ID: "bt:AA", Name: "Buds", Kind: "earbuds", Location: spot, LastConnected: &gone}}
	rep.Accessories = append(rep.Accessories, model.Accessory{ID: "bt:MM", Name: "Mouse", Kind: "mouse", Connected: true})
	devs := build(in)

	self := find(t, devs, "self1")
	if self.Location == nil || self.Location.Source != "windows" {
		t.Errorf("self location = %+v", self.Location)
	}
	if px := find(t, devs, "android-1"); px.Location == nil || px.Location.Lat != 3 {
		t.Errorf("report location = %+v", px.Location)
	}
	buds := find(t, devs, "acc:bt:AA")
	if buds.ParentID != "android-1" || buds.Location != spot || buds.LastConnected == nil || !buds.LastConnected.Equal(gone) ||
		!slices.Equal(buds.Actions, []string{"ring", "ring_stop"}) {
		t.Errorf("buds = %+v", buds)
	}
	// headphones on self (which lists ring) ring when the PC says it can (an audio output there); a mouse never;
	// nothing on an agent without ring
	if xm5 := find(t, devs, "acc:bt:BB"); !slices.Equal(xm5.Actions, []string{"ring", "ring_stop"}) || xm5.Primary != "ring" {
		t.Errorf("self headphones actions = %v %q", xm5.Actions, xm5.Primary)
	}
	in2 := mergeInput()
	in2.self.Actions = in.self.Actions
	in2.self.Accessories[1].Ring = false
	if xm5 := find(t, build(in2), "acc:bt:BB"); len(xm5.Actions) != 0 || xm5.Primary != "" {
		t.Errorf("headphones without an output here = %v %q", xm5.Actions, xm5.Primary)
	}
	if m := find(t, devs, "acc:bt:MM"); len(m.Actions) != 0 {
		t.Errorf("mouse actions = %v", m.Actions)
	}
	in = mergeInput()
	in.reports = nil
	in.self.Accessories = nil
	if b := find(t, build(in), "acc:bt:AA"); b.ParentID != "lap1" || len(b.Actions) != 0 {
		t.Errorf("buds on an agent without ring = %+v", b)
	}
}

func TestLocationAndAccessorySeen(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Lap", Kind: "laptop", Location: true})
	calls := 0
	connected := true
	now := t0
	r := New(Options{Config: cfg, Now: func() time.Time { return now },
		Location: func(context.Context) (*model.Location, error) {
			calls++
			return &model.Location{Lat: 1, Lon: 2, Time: t0, Source: "windows"}, nil
		},
		Accessories: func(context.Context) []model.Accessory {
			return []model.Accessory{{ID: "bt:AA", Name: "Buds", Kind: "earbuds", Connected: connected}}
		}})
	r.RefreshLocation(context.Background())
	if st := r.SelfStatus(); st.Location == nil || st.Location.Lat != 1 || calls != 1 {
		t.Fatalf("laptop location = %+v (%d calls)", st.Location, calls)
	}
	cfg.Update(func(c *config.Config) error { c.Location = false; return nil })
	r.RefreshLocation(context.Background())
	if st := r.SelfStatus(); st.Location != nil || calls != 1 {
		t.Fatalf("location off: %+v (%d calls)", st.Location, calls)
	}
	cfg.Update(func(c *config.Config) error { c.Location, c.Kind = true, "pc"; return nil })
	r.RefreshLocation(context.Background())
	if st := r.SelfStatus(); st.Location != nil || calls != 1 {
		t.Fatalf("pc: %+v (%d calls)", st.Location, calls)
	}

	r.RefreshAccessories(context.Background())
	connected, now = false, t0.Add(time.Hour)
	r.RefreshAccessories(context.Background())
	acc := r.SelfStatus().Accessories
	if len(acc) != 1 || acc[0].LastConnected == nil || !acc[0].LastConnected.Equal(t0) {
		t.Fatalf("lastConnected = %+v", acc)
	}
}

func TestLaptopBorrowsNearbyPhoneLocation(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Lap", Kind: "laptop", Location: true})
	calls := 0
	now := t0
	btOn := true
	self := model.Network{Type: "wifi", SSID: "Home", LanIP: "192.168.1.20"}
	r := New(Options{Config: cfg, Now: func() time.Time { return now },
		Network: func() model.Network { return self },
		Location: func(context.Context) (*model.Location, error) {
			calls++
			return &model.Location{Lat: 1, Lon: 2, Time: now, Source: "windows"}, nil
		},
		Accessories: func(context.Context) []model.Accessory {
			return []model.Accessory{{ID: "bt:PH", Name: "Pixel 8", Kind: "phone", Connected: btOn}}
		}})
	r.RefreshAccessories(context.Background())
	r.AddReport(model.Report{ID: "android-1", Name: "My phone", BtName: "Pixel 8", Time: t0,
		Network:  model.Network{Type: "cellular"},
		Location: &model.Location{Lat: 5, Lon: 6, Time: t0.Add(-time.Minute), Source: "gps"}})

	// Bluetooth-connected phone with a fresh fix: no Windows fix, its location is used.
	r.RefreshLocation(context.Background())
	if st := r.SelfStatus(); calls != 0 || st.Location == nil || st.Location.Lat != 5 || st.Location.Source != "nearby" {
		t.Fatalf("bt nearby: %+v (%d calls)", st.Location, calls)
	}

	// Same Wi-Fi works too.
	btOn = false
	r.RefreshAccessories(context.Background())
	r.AddReport(model.Report{ID: "android-1", Name: "My phone", BtName: "Pixel 8", Time: t0,
		Network:  model.Network{Type: "wifi", SSID: "home", LanIP: "192.168.1.31"},
		Location: &model.Location{Lat: 5, Lon: 6, Time: t0.Add(-time.Minute), Source: "gps"}})
	r.RefreshLocation(context.Background())
	if calls != 0 {
		t.Fatalf("same wifi still took a Windows fix")
	}

	// Different network: isolated, takes its own fix.
	self = model.Network{Type: "wifi", SSID: "Office", LanIP: "10.0.0.5"}
	r.RefreshLocation(context.Background())
	if st := r.SelfStatus(); calls != 1 || st.Location == nil || st.Location.Source != "windows" {
		t.Fatalf("isolated: %+v (%d calls)", st.Location, calls)
	}

	// A stale phone fix doesn't count.
	self = model.Network{Type: "wifi", SSID: "Home", LanIP: "192.168.1.20"}
	now = t0.Add(time.Hour)
	r.RefreshLocation(context.Background())
	if calls != 2 {
		t.Fatalf("stale phone fix: %d calls", calls)
	}
}

// Caps, primary and trust (docs/V3-API.md 3): derived per device, narrowed by labs and modules.
func TestCapsPrimaryTrust(t *testing.T) {
	in := mergeInput()
	in.agents[0].status.Actions = []string{"sleep", "lock", "play_pause", "volume_set", "ring", "screen"}
	in.agents[0].status.Media = &model.Media{State: model.MediaPlaying, Title: "Song"}
	in.reports[0].Report.Telephony = true
	in.cfg.Devices = []config.Device{
		{ID: "lap1", Kind: "laptop", Perms: auth.TrustPerms(auth.TrustControl, "laptop")},
		{ID: "android-1", Kind: "phone", Perms: map[string]auth.Decision{auth.PermPower: auth.Deny}},
	}
	caps := func(in input, id string) []string { return find(t, build(in), id).Caps }

	if got := caps(in, "lap1"); !slices.Equal(got, []string{"power", "wake", "media", "volume", "ring", "send"}) {
		t.Errorf("laptop, labs and modules off: %v", got)
	}
	in.cfg.Labs.Screen, in.cfg.Modules = true, config.Modules{Calls: true, Notifications: true, Remote: true}
	devs := build(in)
	lap, px := find(t, devs, "lap1"), find(t, devs, "android-1")
	if !slices.Equal(lap.Caps, []string{"power", "wake", "media", "volume", "ring", "send", "remote", "screen"}) {
		t.Errorf("laptop, all on: %v", lap.Caps)
	}
	if !slices.Equal(px.Caps, []string{"ring", "send", "calls", "notify"}) {
		t.Errorf("phone: %v", px.Caps)
	}
	if self := find(t, devs, "self1"); !slices.Equal(self.Caps, []string{"power", "wake"}) || self.Primary != "lock" ||
		self.Trust != "" {
		t.Errorf("self: %v %q %q", self.Caps, self.Primary, self.Trust)
	}
	if lap.Primary != "play_pause" || px.Primary != "ring" {
		t.Errorf("primary: laptop %q phone %q", lap.Primary, px.Primary)
	}
	if lap.Trust != auth.TrustControl || px.Trust != auth.TrustCustom {
		t.Errorf("trust: laptop %q phone %q", lap.Trust, px.Trust)
	}
	if pc2 := find(t, devs, "pc2"); len(pc2.Caps) != 0 || pc2.Primary != "" {
		t.Errorf("unpaired agent: %v %q", pc2.Caps, pc2.Primary)
	}
	if m2 := find(t, devs, "m:2"); !slices.Equal(m2.Caps, []string{"wake"}) || m2.Primary != "wake" {
		t.Errorf("offline manual with MAC: %v %q", m2.Caps, m2.Primary)
	}
	// a watch is a plain Bluetooth accessory now (no Wear OS app): nothing to ring; earbuds ring by kind
	if w := find(t, devs, "acc:bt:W1"); len(w.Caps) != 0 || w.Primary != "" {
		t.Errorf("watch: %v %q", w.Caps, w.Primary)
	}
	if b := find(t, devs, "acc:bt:AA"); !slices.Equal(b.Caps, []string{"ring"}) || b.Primary != "ring" {
		t.Errorf("buds: %v %q", b.Caps, b.Primary)
	}
	// an offline laptop with a MAC shows Wake, not its last-known player
	in.agents[0].online = false
	if lap := find(t, build(in), "lap1"); lap.Primary != "wake" {
		t.Errorf("offline laptop primary %q", lap.Primary)
	}
}

func TestOnChange(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Desk"})
	r := New(Options{Config: cfg, Now: func() time.Time { return t0 }})
	var n atomic.Int32
	r.SetOnChange(func() { n.Add(1) })
	r.AddReport(model.Report{ID: "android-1", Name: "Pixel"})
	r.RemoveReport("android-1")
	if n.Load() != 2 {
		t.Fatalf("onChange ran %d times", n.Load())
	}
}

func TestPCAccessories(t *testing.T) {
	cfg := config.Memory(config.Config{ID: "self1", Name: "Lap", Kind: "laptop", Location: true,
		Devices: []config.Device{{ID: "android-1", Name: "Pixel", Kind: "phone", BtAddr: "04:00:00:00:00:50"}}})
	now := t0
	connected := true
	winLast := t0.Add(-48 * time.Hour)
	fix := &model.Location{Lat: 1, Lon: 2, Time: t0, Source: "windows"}
	path := filepath.Join(t.TempDir(), "accessories.json")
	opt := Options{Config: cfg, Now: func() time.Time { return now }, AccessoriesPath: path,
		Actions:  func() []string { return []string{"ring", "ring_stop"} },
		Network:  func() model.Network { return model.Network{} },
		Location: func(context.Context) (*model.Location, error) { return fix, nil },
		Renders: func() []audio.Render {
			return []audio.Render{{ID: "{0.0.0}.{xm5}", Addr: "F8DF15A1B2C3"}, {ID: "{0.0.0}.{spk}", Container: "{00000000-0000-0000-ffff-ffffffffffff}"}}
		},
		Accessories: func(context.Context) []model.Accessory {
			return []model.Accessory{
				{ID: "bt:F8DF15A1B2C3", Name: "WH-1000XM5", Kind: "headphones", Connected: connected},
				{ID: "bt:D4F2A07B3C11", Name: "MX Master 3S", Kind: "mouse", Connected: connected},
				{ID: "bt:3C000000A1F2", Name: "Xbox Wireless Controller", Kind: "controller", LastConnected: &winLast},
				{ID: "bt:040000000050", Name: "Pixel 8", Kind: "phone", Connected: true},    // our phone, by address
				{ID: "bt:AAAAAAAAAAAA", Name: "Alex’s S24", Kind: "phone", Connected: true}, // our phone, by name
				{ID: "bt:BBBBBBBBBBBB", Name: "Mom's phone", Kind: "phone"},                 // someone else's
			}
		}}
	r := New(opt)
	r.AddReport(model.Report{ID: "android-2", Name: "S24", BtName: "Alex's S24", Kind: "phone"})
	r.RefreshLocation(context.Background())
	r.RefreshAccessories(context.Background())
	devs := r.Snapshot(false)
	xm5, mouse := find(t, devs, "acc:bt:F8DF15A1B2C3"), find(t, devs, "acc:bt:D4F2A07B3C11")
	if xm5.ParentID != "self1" || !slices.Equal(xm5.Caps, []string{"ring"}) || xm5.Primary != "ring" || xm5.LastConnected == nil {
		t.Errorf("headphones = %+v", xm5)
	}
	if len(mouse.Caps) != 0 || mouse.Primary != "" || !mouse.Online {
		t.Errorf("mouse = %+v", mouse)
	}
	if pad := find(t, devs, "acc:bt:3C000000A1F2"); pad.LastConnected == nil || !pad.LastConnected.Equal(winLast) || pad.Online {
		t.Errorf("controller = %+v", pad)
	}
	for _, id := range []string{"acc:bt:040000000050", "acc:bt:AAAAAAAAAAAA"} {
		if slices.Contains(ids(devs), id) {
			t.Errorf("own phone %s listed as an accessory", id)
		}
	}
	if m := find(t, devs, "acc:bt:BBBBBBBBBBBB"); m.Kind != "phone" {
		t.Errorf("other phone = %+v", m)
	}
	if a, ok := r.OwnAccessory("acc:bt:F8DF15A1B2C3"); !ok || !a.Ring {
		t.Errorf("OwnAccessory = %+v %v", a, ok)
	}

	// they drop: last connected stays the last scan that saw them, the laptop's fix is where
	connected, now = false, t0.Add(90*time.Second)
	r.RefreshAccessories(context.Background())
	devs = r.Snapshot(false)
	xm5 = find(t, devs, "acc:bt:F8DF15A1B2C3")
	if len(xm5.Caps) != 0 || xm5.LastConnected == nil || !xm5.LastConnected.Equal(t0) || xm5.Location == nil ||
		xm5.Location.Source != "disconnect" || xm5.Location.Lat != 1 {
		t.Errorf("dropped headphones = %+v %+v", xm5, xm5.Location)
	}
	// remembered across a restart
	r.Close()
	r2 := New(opt)
	r2.RefreshAccessories(context.Background())
	if a, _ := r2.OwnAccessory("bt:D4F2A07B3C11"); a.Location == nil || a.LastConnected == nil || !a.LastConnected.Equal(t0) {
		t.Errorf("after restart = %+v", a)
	}
}

func TestAccessoryParentWhenNowhereConnected(t *testing.T) {
	in := mergeInput()
	early, late := t0.Add(-3*time.Hour), t0.Add(-time.Hour)
	in.self.Accessories = []model.Accessory{{ID: "bt:AA", Name: "Buds", Kind: "earbuds", LastConnected: &early}}
	in.agents[0].status.Accessories = nil
	in.reports[0].Report.Accessories = []model.Accessory{{ID: "bt:AA", Name: "Buds", Kind: "earbuds", LastConnected: &late}}
	if b := find(t, build(in), "acc:bt:AA"); b.ParentID != "android-1" || !b.LastConnected.Equal(late) {
		t.Errorf("buds = %+v", b)
	}
}

// docs/PHONE-LINK.md 5: a phone's Find Hub tag is listed with caps ["findhub"] and primary "find" (never ring, even
// when it claims to); a plain Bluetooth tag the phone can ring now gets ring like a speaker.
func TestPhoneTags(t *testing.T) {
	in := mergeInput()
	rep := &in.reports[0].Report
	rep.Accessories = append(rep.Accessories,
		model.Accessory{ID: "fh:0a1b2c3d", Name: "JioTag Go", Kind: "tag", Source: model.AccFindHub, Ring: true},
		model.Accessory{ID: "bt:140000006A21", Name: "Keys", Kind: "tag", Connected: true, Ring: true, Battery: &model.Battery{Level: 80}},
		model.Accessory{ID: "bt:C47D4F106A22", Name: "Wallet", Kind: "tag"})
	devs := build(in)
	fh := find(t, devs, "acc:fh:0a1b2c3d")
	if !slices.Equal(fh.Caps, []string{"findhub"}) || fh.Primary != "find" || len(fh.Actions) != 0 || fh.Source != "accessory" ||
		fh.ParentID != "android-1" || fh.Kind != "tag" {
		t.Errorf("find hub tag = %+v", fh)
	}
	keys := find(t, devs, "acc:bt:140000006A21")
	if !slices.Equal(keys.Caps, []string{"ring"}) || keys.Primary != "ring" || !slices.Equal(keys.Actions, []string{"ring", "ring_stop"}) ||
		keys.Battery == nil || keys.Battery.Level != 80 {
		t.Errorf("plain tag = %+v", keys)
	}
	if w := find(t, devs, "acc:bt:C47D4F106A22"); len(w.Caps) != 0 || w.Primary != "" {
		t.Errorf("tag out of range = %+v", w)
	}
}

func TestMergeHidesFunnelRelays(t *testing.T) {
	in := mergeInput()
	relay := peer("relay1", "funnel-ingress-node", "linux", "100.64.0.9", true)
	relay.Tags = []string{"tag:ingress"}
	tagged := peer("relay2", "edge", "linux", "100.64.0.10", true)
	tagged.Tags = []string{"tag:ingress"}
	in.ts.Peers = append(in.ts.Peers, relay, tagged)
	for _, id := range ids(build(in)) {
		if id == "ts:relay1" || id == "ts:relay2" {
			t.Fatalf("Funnel relay %s listed as a device", id)
		}
	}
}

// A paired PC that was asleep when Orbit started has never answered, so discovery knows nothing of it. It is
// still a paired PC: it is listed offline under its own id, takes its Tailscale peer with it, and can be woken.
func TestPairedPCAsleepAtStartIsListed(t *testing.T) {
	in := mergeInput()
	asleep := peer("nodeDesk", "desk2", "windows", "100.64.0.7", false)
	asleep.LastSeen = t0.Add(-10 * time.Minute)
	in.ts.Peers = append(in.ts.Peers, asleep)
	in.cfg.Devices = []config.Device{
		{ID: "desk2", Name: "Desk two", Kind: "laptop", OS: "windows", NodeID: "nodeDesk", OutToken: "x", Port: 47800},
		{ID: "lap1", Name: "Laptop", Kind: "laptop", NodeID: "laptop", OutToken: "x", Host: "100.64.0.3", Port: 47800},
		{ID: "android-1", Name: "Pixel", Kind: "phone", NodeID: "pixel"},
	}
	in.cfg.Overrides["desk2"] = config.Override{Wake: &model.WakeInfo{MAC: "AA:BB:CC:DD:EE:07", Broadcast: "192.168.1.255"}}
	devs := build(in)
	d := find(t, devs, "desk2")
	if d.Source != "agent" || !d.Agent || d.Online || d.Name != "Desk two" || d.Host != "100.64.0.7" || d.DNS != "desk2.ts.net" {
		t.Fatalf("the sleeping PC is listed as %+v", d)
	}
	if !slices.Contains(d.Actions, model.ActWake) || d.Primary != model.ActWake {
		t.Fatalf("the sleeping PC can't be woken: actions %v, primary %q", d.Actions, d.Primary)
	}
	if d.LastSeen == nil || !d.LastSeen.Equal(t0.Add(-10*time.Minute)) {
		t.Fatalf("last seen %v, want what Tailscale last saw", d.LastSeen)
	}
	n := map[string]int{}
	for _, id := range ids(devs) {
		n[id]++
	}
	if n["ts:nodeDesk"] != 0 || n["desk2"] != 1 || n["lap1"] != 1 || n["android-1"] != 1 {
		t.Fatalf("devices listed twice or under the wrong id: %v", ids(devs))
	}
	if find(t, devs, "lap1").Online != true || find(t, devs, "android-1").Source != "report" {
		t.Fatal("a PC that answers and a phone are listed as before")
	}
}

func TestIPhoneInboxPresence(t *testing.T) {
	now := t0
	cfg := config.Memory(config.Config{ID: "self1"})
	r := New(Options{Config: cfg, Now: func() time.Time { return now }, Network: func() model.Network { return model.Network{} }})
	rep := model.Report{ID: "ip", Kind: "phone", OS: "ios", Telephony: true, Media: &model.Media{Title: "Test"},
		IOS: &model.IOSStatus{Foreground: true, Find: false, Camera: "denied"}}
	r.AddReport(rep)
	check := func(active bool) {
		t.Helper()
		d := find(t, r.Snapshot(false), "ip")
		if d.IOS == nil || d.IOS.Foreground != active || d.IOS.Camera != "denied" || !d.Online {
			t.Fatalf("expected foreground=%t while online, got %+v", active, d.IOS)
		}
		if len(d.Actions) != 0 || slices.Contains(d.Caps, model.CapNotify) || d.Media != nil {
			t.Fatalf("unexpected capabilities: %v %v", d.Actions, d.Caps)
		}
	}
	check(false)
	resumed, finish := r.BeginInbox("ip")
	if !resumed || finish == nil {
		t.Fatal("first read should wake the queue")
	}
	now = now.Add(20 * time.Second)
	rep.IOS = nil // battery-only report during a long poll
	r.AddReport(rep)
	check(true)
	finish()
	now = now.Add(4 * time.Second)
	check(true)
	now = now.Add(time.Second)
	check(false)
}
