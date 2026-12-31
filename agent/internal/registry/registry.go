// SPDX-License-Identifier: GPL-3.0-or-later

// Package registry aggregates every device this agent knows about (PROTOCOL sections 3 and 6):
// itself, other agents (polled), phone reports (persisted), Tailscale peers, manual devices and accessories.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
	"orbit/internal/tailscale"
)

const (
	discoverEvery = 30 * time.Second
	pollEvery     = 20 * time.Second
	probeEvery    = 60 * time.Second
	accEvery      = 90 * time.Second
	locEvery      = 30 * time.Minute
	nearbyFixAge  = 15 * time.Minute // a phone fix this young stands in for a laptop next to it
	reportFresh   = 20 * time.Minute
	reportMaxAge  = 30 * 24 * time.Hour
	notPaired     = "not paired"
)

// ProbePorts are tried for manual devices; any answer (even "connection refused") means the host is up.
var ProbePorts = []int{model.DefaultPort, 445, 3389, 22, 80}

type Options struct {
	Config      *config.Store
	Version     string
	Port        int // port this agent serves on (default: config port)
	DryRun      bool
	Demo        bool
	ReportsPath string // "" = keep phone reports in memory only
	// AccessoriesPath keeps when this PC's accessories were last connected and where it was then ("" = memory).
	AccessoriesPath string
	Actions         func() []string // actions this machine supports (built-ins + custom:<id>)

	// Injectable for tests; defaults talk to the real system.
	Tailscale   func(ctx context.Context) (*tailscale.Status, error)
	Accessories func(ctx context.Context) []model.Accessory
	Renders     func() []audio.Render                              // active playback endpoints (which accessories can ring)
	Location    func(ctx context.Context) (*model.Location, error) // nil, nil = unavailable (off/denied)
	Network     func() model.Network                               // this machine's network
	Probe       func(ctx context.Context, host string) bool
	Client      *http.Client
	AgentPort   int // port pinged/polled on peers (default model.DefaultPort)
	Now         func() time.Time
}

type agent struct {
	host     string
	port     int
	ping     model.Ping
	status   *model.Status // last good status (kept while offline)
	online   bool
	unpaired bool // no token for it, or it refused ours: not polled (PROTOCOL 19.3)
	lan      bool // found on the home network (PROTOCOL 20.1b): reached through the LAN client, never Tailscale
	latency  int
	lastOK   time.Time
	seen     time.Time // lan: last discovery answer
	off      bool      // it answered that Orbit was turned off there (PROTOCOL 11.1, 48.2): offline, not an error
}

func (a *agent) state() string {
	switch {
	case a.unpaired:
		return notPaired
	case a.online:
		return "online"
	case a.off:
		return "off"
	}
	return "offline"
}

// statusReply is GET /api/status's answer, or the 503 of an agent where Orbit was turned off until turned on
// (PROTOCOL 48.2: {"error","paused":true,"off":true}); a timed pause's 503 has no "off".
type statusReply struct {
	model.Status
	Off bool `json:"off"`
}

type storedReport struct {
	inboxAt      time.Time // local, never restored after restarting the PC
	inboxReaders int
	Report       model.Report `json:"report"`
	Received     time.Time    `json:"received"`
}

type probeResult struct {
	online     bool
	at, lastOK time.Time
}

type Registry struct {
	opt Options

	mu       sync.Mutex
	ts       *tailscale.Status
	tsAt     time.Time
	tsErr    string
	agents   map[string]*agent // by Tailscale IPv4
	reports  map[string]storedReport
	probes   map[string]probeResult
	acc      []model.Accessory
	accMem   map[string]accMemo // this PC's accessories: last connected, where (persisted, AccessoriesPath)
	accDirty bool
	locating atomic.Bool     // a location fix for dropped accessories is being taken
	loc      *model.Location // last Windows location fix (laptops)
	locErr   string
	demoSelf *model.Status
	live     func(*model.Status) // adds pending / keepAwake / volume (the server's state)
	admit    func(ctx context.Context, host string) bool
	token    func(ctx context.Context, host string) (string, bool)
	lanFind  func(ctx context.Context) []LANAgent                    // paired PCs found on the home network (SetLAN)
	lanHTTP  *http.Client                                            // reaches them: pinned TLS, adds the token (SetLAN)
	onStatus func(ctx context.Context, host string, st model.Status) // a status polled over Tailscale
	onLooks  func(ctx context.Context, host string, port int, id string, look *model.Look, looks model.Looks)
	dirty    bool
	saveT    *time.Timer
	inflight chan struct{}
	saveMu   sync.Mutex
	onChange atomic.Pointer[func()] // SetOnChange

	stop context.CancelFunc
}

// SetOnChange registers f to run whenever device state may have changed (a poll, probe, report, discovery or
// accessory round). f must return quickly and may run with the registry's lock held: it only schedules work
// (the server coalesces and diffs the device list for the live event stream, docs/V3-API.md 1).
func (r *Registry) SetOnChange(f func()) { r.onChange.Store(&f) }

func (r *Registry) changed() {
	if f := r.onChange.Load(); f != nil && *f != nil {
		(*f)()
	}
}

func New(opt Options) *Registry {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Client == nil {
		opt.Client = &http.Client{Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 90 * time.Second}}
	}
	if opt.Tailscale == nil {
		cfg := opt.Config
		opt.Tailscale = func(ctx context.Context) (*tailscale.Status, error) {
			return tailscale.Query(ctx, platform.TailscaleCLI(cfg.Get().Tailscale))
		}
	}
	if opt.Accessories == nil {
		opt.Accessories = platform.Accessories
	}
	if opt.Renders == nil {
		opt.Renders = audio.Renders
	}
	if opt.Location == nil {
		opt.Location = platform.Location
	}
	if opt.Network == nil {
		opt.Network = platform.Network
	}
	if opt.Probe == nil {
		opt.Probe = TCPProbe
	}
	if opt.AgentPort == 0 {
		opt.AgentPort = model.DefaultPort
	}
	if opt.Port == 0 {
		opt.Port = opt.Config.Port()
	}
	if opt.Actions == nil {
		opt.Actions = func() []string { return nil }
	}
	r := &Registry{opt: opt, agents: map[string]*agent{}, reports: map[string]storedReport{}, probes: map[string]probeResult{},
		accMem: map[string]accMemo{}}
	r.loadReports()
	r.loadAccMem()
	if opt.Demo {
		r.loadDemo()
	}
	return r
}

// Start runs the background loops (first round of each immediately, asynchronously).
func (r *Registry) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.stop = cancel
	if r.opt.Demo {
		go every(ctx, "", pollEvery, func(context.Context) { r.loadDemo() })
		return
	}
	go every(ctx, orbitsaver.ScanBluetooth, accEvery, r.RefreshAccessories)
	go every(ctx, orbitsaver.ScanDiscovery, discoverEvery, r.discover)
	go every(ctx, orbitsaver.ScanDiscovery, pollEvery, r.pollAgents)
	go every(ctx, orbitsaver.ScanDiscovery, probeEvery, r.probeManual)
	go every(ctx, orbitsaver.ScanLocation, locEvery, r.RefreshLocation)
}

// Close stops the loops and writes pending reports.
func (r *Registry) Close() {
	if r.stop != nil {
		r.stop()
	}
	r.flushReports()
	r.mu.Lock()
	r.accDirty = r.accDirty || len(r.accMem) > 0
	r.mu.Unlock()
	r.flushAccMem()
}

// every runs f now and then every d (scan's longer interval while Orbit power saver is on: orbitsaver.Interval).
func every(ctx context.Context, scan string, d time.Duration, f func(context.Context)) {
	f(ctx)
	for {
		t := time.NewTimer(orbitsaver.Interval(scan, d, orbitsaver.Active()))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
			f(ctx)
		}
	}
}

// RefreshNow re-runs discovery, agent polls and manual probes, waiting at most 3 s. The round keeps going
// in the background if it takes longer, so a slow peer is never marked offline because we stopped waiting.
func (r *Registry) RefreshNow(ctx context.Context) {
	if r.opt.Demo {
		r.loadDemo()
		return
	}
	r.mu.Lock()
	ch := r.inflight
	if ch == nil {
		ch = make(chan struct{})
		r.inflight = ch
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			for _, f := range []func(context.Context){r.discover, r.pollAgents, r.probeManual} {
				wg.Add(1)
				go func() { defer wg.Done(); f(bg) }()
			}
			wg.Wait()
			r.mu.Lock()
			r.inflight = nil
			r.mu.Unlock()
			close(ch)
		}()
	}
	r.mu.Unlock()
	t := time.NewTimer(3 * time.Second)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
	}
}

// DiscoverNow asks Tailscale for this PC's addresses and peers now instead of at the next discoverEvery tick
// (this PC's tailnet addresses changed: Tailscale started, stopped or reconnected).
func (r *Registry) DiscoverNow(ctx context.Context) {
	if r.opt.Demo {
		return
	}
	r.discover(ctx)
}

// RunOnce is one synchronous discovery round bounded by ctx (CLI `devices`).
func (r *Registry) RunOnce(ctx context.Context) {
	if r.opt.Demo {
		return
	}
	var wg sync.WaitGroup
	for _, f := range []func(context.Context){r.discover, r.probeManual, r.RefreshAccessories} {
		wg.Add(1)
		go func() { defer wg.Done(); f(ctx) }()
	}
	wg.Wait()
}

// RefreshAccessories re-reads this PC's Bluetooth accessories (slow; never called on a request path): every paired
// device, with ring set where a connected one has an active audio output here, lastConnected, and — on a laptop
// with location on — where this PC was when it disconnected.
func (r *Registry) RefreshAccessories(ctx context.Context) {
	if r.opt.Demo {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	acc := r.opt.Accessories(ctx)
	if ctx.Err() != nil && acc == nil {
		return
	}
	var outs []audio.Render
	if slices.ContainsFunc(acc, func(a model.Accessory) bool { return a.Connected }) {
		outs = r.opt.Renders()
	}
	now := r.opt.Now().UTC()
	cfg := r.opt.Config.Get()
	where := r.dropSpot(cfg, now) // before r.mu: it takes it itself
	r.mu.Lock()
	was := map[string]bool{}
	for _, a := range r.acc {
		was[a.ID] = a.Connected
	}
	var dropped []string
	for i := range acc {
		a := &acc[i]
		m := r.accMem[a.ID]
		if a.Connected {
			_, a.Ring = audio.FindRender(outs, strings.TrimPrefix(a.ID, "bt:"), a.Container)
			m.LastConnected = now
		} else if was[a.ID] { // dropped since the last scan (m.LastConnected: that scan)
			m.Location = nil
			if where != nil {
				l := *where
				l.Source = "disconnect"
				m.Location = &l
			} else if cfg.Kind == "laptop" && cfg.Location {
				dropped = append(dropped, a.ID)
			}
			r.accDirty = true
		}
		if a.LastConnected != nil && a.LastConnected.After(m.LastConnected) { // Windows knows a newer one
			m.LastConnected = a.LastConnected.UTC()
		}
		if !m.LastConnected.IsZero() {
			t := m.LastConnected
			a.LastConnected = &t
		}
		if !a.Connected && m.Location != nil {
			l := *m.Location
			a.Location = &l
		}
		r.accMem[a.ID] = m
	}
	for id, m := range r.accMem { // forget devices unpaired long ago
		if now.Sub(m.LastConnected) > accMemMaxAge && !slices.ContainsFunc(acc, func(a model.Accessory) bool { return a.ID == id }) {
			delete(r.accMem, id)
			r.accDirty = true
		}
	}
	r.acc = acc
	r.mu.Unlock()
	if len(dropped) > 0 && r.locating.CompareAndSwap(false, true) {
		go r.locateDropped(dropped)
	}
	r.flushAccMem()
	r.changed()
}

// accMemo is what this PC remembers about one of its accessories.
type accMemo struct {
	LastConnected time.Time       `json:"lastConnected"`
	Location      *model.Location `json:"location,omitempty"` // where this PC was when it last disconnected
}

const (
	accMemMaxAge = 180 * 24 * time.Hour
	dropFixAge   = 10 * time.Minute // a fix this young is "where it was" at a disconnect
)

// dropSpot is a fresh enough position of this PC for an accessory that just disconnected (laptops with location
// on: the newest of its own fix and a nearby phone's), or nil.
func (r *Registry) dropSpot(cfg config.Config, now time.Time) *model.Location {
	if cfg.Kind != "laptop" || !cfg.Location {
		return nil
	}
	r.mu.Lock()
	loc := r.loc
	r.mu.Unlock()
	if near := r.nearbyPhoneLocation(r.opt.Network()); near != nil && (loc == nil || near.Time.After(loc.Time)) {
		loc = near
	}
	if loc == nil || now.Sub(loc.Time) > dropFixAge {
		return nil
	}
	return loc
}

// locateDropped takes one Windows location fix for accessories that dropped while no fresh fix was at hand and
// stores it for the ones still disconnected.
func (r *Registry) locateDropped(ids []string) {
	defer r.locating.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	loc, err := r.opt.Location(ctx)
	if err != nil || loc == nil {
		return
	}
	r.mu.Lock()
	r.loc = loc
	for _, id := range ids {
		for i := range r.acc {
			if r.acc[i].ID != id || r.acc[i].Connected {
				continue
			}
			l := *loc
			l.Source = "disconnect"
			r.acc[i].Location = &l
			m := r.accMem[id]
			m.Location = &l
			r.accMem[id] = m
			r.accDirty = true
		}
	}
	r.mu.Unlock()
	r.flushAccMem()
	r.changed()
}

// OwnAccessory is one of this PC's accessories by id ("bt:…" or "acc:bt:…") from the last scan.
func (r *Registry) OwnAccessory(id string) (model.Accessory, bool) {
	id = strings.TrimPrefix(id, "acc:")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.demoSelf != nil {
		for _, a := range r.demoSelf.Accessories {
			if a.ID == id {
				return a, true
			}
		}
	}
	for _, a := range r.acc {
		if a.ID == id {
			return a, true
		}
	}
	return model.Accessory{}, false
}

func (r *Registry) loadAccMem() {
	if r.opt.AccessoriesPath == "" || r.opt.Demo {
		return
	}
	data, err := os.ReadFile(r.opt.AccessoriesPath)
	if err != nil {
		return
	}
	var m map[string]accMemo
	if err := json.Unmarshal(data, &m); err != nil {
		log.Printf("accessories: %v", err)
		return
	}
	for id, v := range m {
		if strings.HasPrefix(id, "bt:") {
			r.accMem[id] = v
		}
	}
}

// flushAccMem writes the accessory memory when a disconnect changed it (connected ones' times are only in memory
// between disconnects; Windows' own last connected time covers a restart).
func (r *Registry) flushAccMem() {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	r.mu.Lock()
	if !r.accDirty || r.opt.AccessoriesPath == "" || r.opt.Demo {
		r.mu.Unlock()
		return
	}
	data, err := json.MarshalIndent(r.accMem, "", "  ")
	r.accDirty = false
	r.mu.Unlock()
	if err == nil {
		err = config.WriteAtomic(r.opt.AccessoriesPath, data)
	}
	if err != nil {
		log.Printf("accessories: %v", err)
	}
}

const iosInboxFresh = 5 * time.Second

func (sr storedReport) foreground(now time.Time) bool {
	return !sr.Report.Off && (sr.inboxReaders > 0 || !sr.inboxAt.IsZero() && now.Sub(sr.inboxAt) < iosInboxFresh)
}

// BeginInbox tracks even a long poll and reports the first read after a gap.
// A Tailscale peer or Shortcuts battery report alone doesn't show that the app is running.
func (r *Registry) BeginInbox(id string) (resumed bool, finish func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sr, ok := r.reports[id]
	if !ok || sr.Report.IOS == nil || sr.Report.Off {
		return false, nil
	}
	resumed = !sr.foreground(r.opt.Now())
	sr.inboxReaders++
	r.reports[id] = sr
	return resumed, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if current, ok := r.reports[id]; ok && current.inboxReaders > 0 {
			current.inboxReaders--
			current.inboxAt = r.opt.Now()
			r.reports[id] = current
		}
	}
}

// Report is the last report of a phone.
func (r *Registry) Report(id string) (model.Report, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sr, ok := r.reports[id]
	return sr.Report, ok
}

// RefreshLocation takes one Windows location fix when this is a laptop with config "location" on, unless a
// paired phone is next to it with a fresh fix (nearbyPhoneLocation): then the laptop borrows that one and its own
// location radio stays off. Location off or denied is silent; other failures are logged once each.
func (r *Registry) RefreshLocation(ctx context.Context) {
	cfg := r.opt.Config.Get()
	if r.opt.Demo || cfg.Kind != "laptop" || !cfg.Location {
		return
	}
	if r.nearbyPhoneLocation(r.opt.Network()) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	loc, err := r.opt.Location(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg := errString(err); msg != r.locErr && ctx.Err() == nil {
		if msg != "" {
			log.Printf("location: %s", msg)
		}
		r.locErr = msg
	}
	if loc != nil {
		r.loc = loc
	}
}

// nearbyPhoneLocation is the newest fresh fix (≤ 15 min) of a phone that is next to this machine: connected to it
// over Bluetooth (one of its connected accessories carries the phone's Bluetooth name) or on the same Wi-Fi (same
// SSID and /24). Source "nearby". nil when no phone is near.
func (r *Registry) nearbyPhoneLocation(self model.Network) *model.Location {
	now := r.opt.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *model.Location
	for _, sr := range r.reports {
		rep := sr.Report
		if rep.Location == nil || now.Sub(rep.Location.Time) > nearbyFixAge {
			continue
		}
		if !btConnected(r.acc, rep) && !sameWifi(self, rep.Network) {
			continue
		}
		if best == nil || rep.Location.Time.After(best.Time) {
			l := *rep.Location
			best = &l
		}
	}
	if best != nil {
		best.Source = "nearby"
	}
	return best
}

// btConnected: the phone of rep is a connected Bluetooth device of this machine.
func btConnected(acc []model.Accessory, rep model.Report) bool {
	for _, a := range acc {
		if a.Connected && (model.SameBTName(a.Name, rep.BtName) || model.SameBTName(a.Name, rep.Name)) {
			return true
		}
	}
	return false
}

// sameWifi: both on Wi-Fi with the same SSID and LAN addresses in the same /24.
func sameWifi(a, b model.Network) bool {
	if a.Type != "wifi" || b.Type != "wifi" || a.SSID == "" || !strings.EqualFold(a.SSID, b.SSID) {
		return false
	}
	ia, ib := net.ParseIP(a.LanIP).To4(), net.ParseIP(b.LanIP).To4()
	return ia != nil && ib != nil && ia[0] == ib[0] && ia[1] == ib[1] && ia[2] == ib[2]
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ProbeManualNow probes manual devices in the background (after one was added).
func (r *Registry) ProbeManualNow() { go r.probeManual(context.Background()) }

// LANAgent is a paired PC the server found on the home network: its id was answered from Host with the pin stored
// for it (PROTOCOL 20.1b).
type LANAgent struct {
	ID, Name, Kind, Host string
	Port                 int
}

// SetLAN installs home network discovery of paired PCs (find, run with every discovery round) and the client that
// reaches them (pinned TLS with this PC's certificate; it adds the token itself).
func (r *Registry) SetLAN(find func(ctx context.Context) []LANAgent, client *http.Client) {
	r.mu.Lock()
	r.lanFind, r.lanHTTP = find, client
	r.mu.Unlock()
}

// SetOnAgentStatus registers f, called with every status a paired agent answered over Tailscale (the server learns
// that PC's home network pin from it, PROTOCOL 20.1b).
func (r *Registry) SetOnAgentStatus(f func(ctx context.Context, host string, st model.Status)) {
	r.mu.Lock()
	r.onStatus = f
	r.mu.Unlock()
}

// SetOnLooks registers f, called with what a paired agent keeps about devices without an agent (Status.Looks,
// PROTOCOL 69.1) whenever it answers with any. f must return quickly.
func (r *Registry) SetOnLooks(f func(ctx context.Context, host string, port int, id string, look *model.Look, looks model.Looks)) {
	r.mu.Lock()
	r.onLooks = f
	r.mu.Unlock()
}

func (r *Registry) discover(ctx context.Context) {
	r.discoverTailscale(ctx)
	r.discoverLAN(ctx)
}

// discoverLAN adds the paired PCs found on the home network and drops those that stopped answering. A PC reachable
// over Tailscale is left to Tailscale (the preferred path, PROTOCOL 20).
func (r *Registry) discoverLAN(ctx context.Context) {
	r.mu.Lock()
	find := r.lanFind
	r.mu.Unlock()
	if find == nil {
		return
	}
	found := find(ctx)
	if ctx.Err() != nil {
		return
	}
	now := r.opt.Now()
	var fresh []string
	r.mu.Lock()
	viaTS := map[string]bool{}
	for _, a := range r.agents {
		if !a.lan && a.online && !a.unpaired && a.status != nil {
			viaTS[a.status.ID] = true
		}
	}
	here := map[string]bool{}
	for _, f := range found {
		if viaTS[f.ID] {
			continue
		}
		here[f.Host] = true
		if a := r.agents[f.Host]; a != nil && (!a.lan || a.ping.ID != f.ID) {
			continue // a Tailscale address, or another PC answered from there: the poll sorts it out
		} else if a != nil {
			a.port, a.seen = f.Port, now
			continue
		}
		r.agents[f.Host] = &agent{host: f.Host, port: f.Port, lan: true, seen: now,
			ping: model.Ping{App: model.App, ID: f.ID, Name: f.Name, Kind: f.Kind}}
		fresh = append(fresh, f.Host)
		log.Printf("found agent %q on the home network at %s", f.Name, f.Host)
	}
	for host, a := range r.agents {
		if a.lan && !here[host] && (viaTS[a.ping.ID] || now.Sub(a.seen) > lanForget) {
			log.Printf("agent %s (%s) left the home network", a.name(), host)
			delete(r.agents, host)
		}
	}
	r.mu.Unlock()
	if len(fresh) > 0 {
		r.changed()
	}
	var wg sync.WaitGroup
	for _, h := range fresh {
		wg.Go(func() { r.poll(ctx, h) })
	}
	wg.Wait()
}

// lanForget: a PC on the home network that stopped answering discovery is dropped after this (answers are UDP).
const lanForget = 2 * time.Minute

func (r *Registry) discoverTailscale(ctx context.Context) {
	st, err := r.opt.Tailscale(ctx)
	r.mu.Lock()
	if err != nil {
		if ctx.Err() == nil && err.Error() != r.tsErr {
			log.Printf("discovery: %v", err)
			r.tsErr = err.Error()
		}
		r.mu.Unlock()
		return
	}
	if r.tsErr != "" {
		log.Printf("discovery: tailscale ok, %d peers", len(st.Peers))
	}
	r.ts, r.tsAt, r.tsErr = st, r.opt.Now(), ""
	defer r.changed() // peers came, went, or changed state
	inTailnet := map[string]bool{}
	var unknown []string
	admit := r.admit
	for _, p := range st.Peers {
		inTailnet[p.IPv4] = true
		if p.Online && p.IPv4 != "" && r.agents[p.IPv4] == nil && (admit != nil || sameOwner(st, p, r.opt.Config.Get().TrustTags)) {
			unknown = append(unknown, p.IPv4)
		}
	}
	for host, a := range r.agents {
		if !a.lan && !inTailnet[host] {
			log.Printf("agent %s (%s) left the tailnet", a.name(), host)
			delete(r.agents, host)
		}
	}
	r.mu.Unlock()

	self := r.opt.Config.ID()
	var wg sync.WaitGroup
	for _, host := range unknown {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if admit != nil && !admit(ctx, host) {
				return // never talk to nodes the WhoIs gate would refuse (PROTOCOL 19.1)
			}
			p, ok := r.ping(ctx, host)
			if !ok || p.ID == self {
				return
			}
			r.mu.Lock()
			isNew := r.agents[host] == nil
			if isNew {
				r.agents[host] = &agent{host: host, port: r.opt.AgentPort, ping: p}
				log.Printf("found agent %q at %s", p.Name, host)
			}
			r.mu.Unlock()
			if isNew {
				r.poll(ctx, host)
			}
		}()
	}
	wg.Wait()
}

// sameOwner is the status-based form of the identity rule, used until the server installs the WhoIs gate.
func sameOwner(st *tailscale.Status, p tailscale.Node, trust []string) bool {
	if p.Shared {
		return false
	}
	if len(p.Tags) > 0 {
		for _, t := range p.Tags {
			if !slices.Contains(trust, t) {
				return false
			}
		}
		return true
	}
	return st.SelfLogin != "" && p.UserID != 0 && p.UserID == st.Self.UserID
}

// SetAgentAuth installs the WhoIs gate for discovery (admit) and the outgoing token of a paired agent
// (token; false = not paired: the agent is listed but never polled).
func (r *Registry) SetAgentAuth(admit func(ctx context.Context, host string) bool, token func(ctx context.Context, host string) (string, bool)) {
	r.mu.Lock()
	r.admit, r.token = admit, token
	r.mu.Unlock()
}

func (a *agent) name() string {
	if a.status != nil {
		return strconv.Quote(a.status.Name)
	}
	return strconv.Quote(a.ping.Name)
}

func (r *Registry) ping(ctx context.Context, host string) (model.Ping, bool) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var p model.Ping
	code, err := r.get(ctx, agentURL(host, r.opt.AgentPort, "/api/ping"), "", &p)
	return p, err == nil && code == http.StatusOK && p.App == model.App && p.ID != ""
}

func (r *Registry) pollAgents(ctx context.Context) {
	r.mu.Lock()
	var hosts []string
	for host, a := range r.agents {
		if p := r.peerLocked(host); p != nil && !p.Online {
			if a.online {
				log.Printf("agent %s (%s): offline (tailscale)", a.name(), host)
			}
			a.online = false
			continue
		}
		hosts = append(hosts, host)
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, h := range hosts {
		wg.Add(1)
		go func() { defer wg.Done(); r.poll(ctx, h) }()
	}
	wg.Wait()
}

func (r *Registry) poll(ctx context.Context, host string) {
	r.mu.Lock()
	a := r.agents[host]
	r.mu.Unlock()
	if a == nil {
		return
	}
	r.mu.Lock()
	tokenFn := r.token
	r.mu.Unlock()
	tok, paired := "", false
	client := r.opt.Client
	if a.lan { // only paired PCs whose pin answered are listed; the LAN client adds the token after the pin check
		r.mu.Lock()
		client, paired = r.lanHTTP, r.lanHTTP != nil
		r.mu.Unlock()
	} else if tokenFn != nil {
		tok, paired = tokenFn(ctx, host)
	}
	if !paired {
		r.mu.Lock()
		if a = r.agents[host]; a != nil {
			was := a.state()
			a.unpaired = true
			p := r.peerLocked(host)
			a.online = p == nil || p.Online
			if s := a.state(); s != was {
				log.Printf("agent %s (%s): %s", a.name(), host, s)
			}
		}
		r.mu.Unlock()
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var reply statusReply
	start := time.Now()
	code, err := r.getWith(cctx, client, agentURL(host, a.port, "/api/status"), tok, &reply)
	st := reply.Status
	rtt := time.Since(start)
	if ctx.Err() != nil {
		return // shutting down or the caller gave up: keep the previous state
	}
	if err == nil && code == http.StatusOK && !a.lan {
		r.mu.Lock()
		f := r.onStatus
		r.mu.Unlock()
		if f != nil {
			f(ctx, host, st)
		}
	}
	now := r.opt.Now()
	self := r.opt.Config.ID()
	if err == nil && code == http.StatusOK && st.ID != "" && st.ID != self {
		r.mu.Lock()
		f := r.onLooks
		r.mu.Unlock()
		if f != nil {
			f(ctx, host, a.port, st.ID, st.Look.Clean(), st.Looks)
		}
	}
	st.Looks = nil    // the server keeps what it took of them
	defer r.changed() // after the unlock below
	r.mu.Lock()
	defer r.mu.Unlock()
	if a = r.agents[host]; a == nil {
		return
	}
	was := a.state()
	switch {
	case err == nil && code == http.StatusOK && st.ID != "":
		if st.ID == self {
			delete(r.agents, host)
			return
		}
		a.status, a.online, a.unpaired, a.lastOK, a.off = &st, true, false, now, false
		a.latency = max(1, int(rtt.Milliseconds()))
	case err == nil && (code == http.StatusUnauthorized || code == http.StatusForbidden):
		a.online, a.unpaired, a.lastOK, a.off = true, true, now, false // it revoked us, or we lost our record
	case err == nil && code == http.StatusServiceUnavailable && reply.Off:
		a.online, a.unpaired, a.off, a.lastOK = false, false, true, now // turned off there: it answered, so it was seen
	default:
		a.online, a.unpaired, a.off = false, false, false // gone, paused for a while, or another error: not known to be off
	}
	if s := a.state(); s != was {
		log.Printf("agent %s (%s): %s", a.name(), host, s)
	}
}

func (r *Registry) get(ctx context.Context, url, key string, v any) (int, error) {
	return r.getWith(ctx, r.opt.Client, url, key, v)
}

func (r *Registry) getWith(ctx context.Context, client *http.Client, url, key string, v any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if sr, ok := v.(*statusReply); ok && resp.StatusCode == http.StatusServiceUnavailable {
			_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(sr) // a paused or turned-off agent says which
			sr.Status = model.Status{}
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func agentURL(host string, port int, path string) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + path
}

// peerLocked finds the Tailscale peer owning ip. Caller holds r.mu.
func (r *Registry) peerLocked(ip string) *tailscale.Node {
	if r.ts == nil || ip == "" {
		return nil
	}
	for i := range r.ts.Peers {
		if r.ts.Peers[i].Has(ip) {
			return &r.ts.Peers[i]
		}
	}
	return nil
}

func (r *Registry) probeManual(ctx context.Context) {
	manual := r.opt.Config.Get().Manual
	var wg sync.WaitGroup
	for _, m := range manual {
		wg.Add(1)
		go func() {
			defer wg.Done()
			up := r.opt.Probe(ctx, m.Host)
			if ctx.Err() != nil {
				return
			}
			now := r.opt.Now()
			r.mu.Lock()
			p := r.probes[m.ID]
			p.online, p.at = up, now
			if up {
				p.lastOK = now
			}
			r.probes[m.ID] = p
			r.mu.Unlock()
		}()
	}
	wg.Wait()
	r.changed()
}

// TCPProbe reports whether host answers on any of ProbePorts within 1 s; "connection refused" counts as up.
func TCPProbe(ctx context.Context, host string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	res := make(chan bool, len(ProbePorts))
	var d net.Dialer
	for _, port := range ProbePorts {
		go func() {
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err == nil {
				c.Close()
			}
			res <- err == nil || refused(err)
		}()
	}
	for range ProbePorts {
		if <-res {
			return true
		}
	}
	return false
}

func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(10061)) // 10061 = WSAECONNREFUSED
}

// AddReport stores a phone's report (persisted with a debounced write).
func (r *Registry) AddReport(rep model.Report) {
	now := r.opt.Now()
	defer r.changed()
	r.mu.Lock()
	defer r.mu.Unlock()
	rep.Media = rep.Media.Clean()
	if rep.Media != nil {
		rep.Media.Cover = "" // a phone can't be asked for it
	}
	if old := r.reports[rep.ID].Report.Media; rep.Media != nil && rep.Media.Art == "" && rep.Media.SameTrack(old) {
		rep.Media.Art = old.Art // "art" omitted = unchanged (PROTOCOL 22.1)
	}
	if old, ok := r.reports[rep.ID]; ok && rep.Off && rep.Location == nil {
		rep.Location = old.Report.Location // the goodbye says nothing about the phone: keep where it was last seen (Find)
	}
	sr := storedReport{Report: rep, Received: now}
	if strings.EqualFold(rep.OS, "ios") && !rep.Off {
		old := r.reports[rep.ID]
		sr.inboxAt, sr.inboxReaders = old.inboxAt, old.inboxReaders
		if rep.IOS == nil { // a Shortcuts battery update has no permission readings
			sr.Report.IOS = old.Report.IOS
		}
	}
	r.reports[rep.ID] = sr
	r.dirty = true
	if r.opt.ReportsPath != "" && r.saveT == nil {
		r.saveT = time.AfterFunc(5*time.Second, r.flushReports)
	}
}

func (r *Registry) flushReports() {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	r.mu.Lock()
	if r.saveT != nil {
		r.saveT.Stop()
		r.saveT = nil
	}
	if !r.dirty || r.opt.ReportsPath == "" || r.opt.Demo {
		r.mu.Unlock()
		return
	}
	data, err := json.MarshalIndent(r.reports, "", "  ")
	r.dirty = false
	r.mu.Unlock()
	if err == nil {
		err = config.WriteAtomic(r.opt.ReportsPath, data)
	}
	if err != nil {
		log.Printf("reports: %v", err)
	}
}

func (r *Registry) loadReports() {
	if r.opt.ReportsPath == "" || r.opt.Demo {
		return
	}
	data, err := os.ReadFile(r.opt.ReportsPath)
	if err != nil {
		return
	}
	var m map[string]storedReport
	if err := json.Unmarshal(data, &m); err != nil {
		log.Printf("reports: %v", err)
		return
	}
	cutoff := r.opt.Now().Add(-reportMaxAge)
	for id, sr := range m {
		if id != "" && sr.Received.After(cutoff) {
			r.reports[id] = sr
		}
	}
}

// SelfStatus is this machine's live Status (accessories from the background cache).
func (r *Registry) SelfStatus() model.Status {
	cfg := r.opt.Config.Get()
	r.mu.Lock()
	acc := slices.Clone(r.acc)
	loc := r.loc
	demo := r.demoSelf
	live := r.live
	tsIP := ""
	if r.ts != nil {
		tsIP = r.ts.Self.IPv4
	}
	r.mu.Unlock()

	st := model.Status{ID: cfg.ID, Name: cfg.Name, Kind: cfg.Kind, Version: r.opt.Version, DryRun: r.opt.DryRun,
		Time: r.opt.Now().UTC(), Actions: slices.Clone(r.opt.Actions())}
	if st.Actions == nil {
		st.Actions = []string{}
	}
	for _, c := range cfg.Commands {
		label := c.Label
		if label == "" {
			label = c.ID
		}
		st.CustomActions = append(st.CustomActions, model.CustomAction{ID: c.ID, Label: label, Output: c.Output})
	}
	if live != nil {
		live(&st)
	}
	if demo != nil {
		st.Hostname, st.OS, st.Battery, st.Network = demo.Hostname, demo.OS, demo.Battery, demo.Network
		st.Wake, st.Accessories, st.UptimeSec = demo.Wake, demo.Accessories, demo.UptimeSec
		return st
	}
	st.Hostname, st.OS = platform.Hostname(), runtime.GOOS
	st.Battery, st.Network, st.Wake = platform.Battery(), r.opt.Network(), platform.WakeInfos()
	st.Accessories, st.UptimeSec = acc, int64(platform.Uptime().Seconds())
	if cfg.Kind == "laptop" && cfg.Location {
		if near := r.nearbyPhoneLocation(st.Network); near != nil && (loc == nil || near.Time.After(loc.Time)) {
			loc = near
		}
		if loc != nil {
			l := *loc
			st.Location = &l
		}
	}
	st.Network.LatencyMs = 0 // only ever set by an observer
	if st.Network.TailscaleIP == "" {
		st.Network.TailscaleIP = tsIP
	}
	return st
}

// SetLive registers f to complete SelfStatus with state the registry doesn't own (PROTOCOL 16).
func (r *Registry) SetLive(f func(*model.Status)) {
	r.mu.Lock()
	r.live = f
	r.mu.Unlock()
}

// TailscaleIPs are this machine's Tailscale addresses from the last discovery (the listener binds them).
func (r *Registry) TailscaleIPs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ts == nil {
		return nil
	}
	return slices.Clone(r.ts.Self.IPs)
}

// Found is an Orbit agent on the tailnet that answered a ping (PROTOCOL 19.2 "Pair" list).
type Found struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	OS      string `json:"os,omitempty"`
	Version string `json:"version,omitempty"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Online  bool   `json:"online"`
}

// Unpaired lists discovered agents this one holds no token for.
func (r *Registry) Unpaired() []Found {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Found{}
	for _, a := range r.agents {
		if !a.lan && (a.unpaired || a.status == nil) {
			out = append(out, Found{ID: a.ping.ID, Name: a.ping.Name, Kind: orDefault(a.ping.Kind, "pc"), OS: a.ping.OS,
				Version: a.ping.Version, Host: a.host, Port: a.port, Online: a.online})
		}
	}
	slices.SortFunc(out, func(x, y Found) int { return strings.Compare(x.Name+x.Host, y.Name+y.Host) })
	return out
}

// Agent returns the Tailscale address of a discovered agent by id (PCs found on the home network are paired already).
func (r *Registry) Agent(id string) (Found, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.agents {
		if !a.lan && (a.ping.ID == id || (a.status != nil && a.status.ID == id)) {
			return Found{ID: id, Name: a.ping.Name, Kind: orDefault(a.ping.Kind, "pc"), OS: a.ping.OS, Version: a.ping.Version,
				Host: a.host, Port: a.port, Online: a.online}, true
		}
	}
	return Found{}, false
}

// RemoveReport forgets a phone (unpaired).
func (r *Registry) RemoveReport(id string) {
	defer r.changed()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.reports[id]; ok {
		delete(r.reports, id)
		r.dirty = true
		if r.opt.ReportsPath != "" && r.saveT == nil {
			r.saveT = time.AfterFunc(5*time.Second, r.flushReports)
		}
	}
}

// PruneReports drops every stored report keep rejects (phones that aren't paired).
func (r *Registry) PruneReports(keep func(id string) bool) {
	r.mu.Lock()
	var gone []string
	for id := range r.reports {
		if !keep(id) {
			gone = append(gone, id)
		}
	}
	r.mu.Unlock()
	for _, id := range gone {
		r.RemoveReport(id)
	}
}

// TailscaleSelf is this machine's Tailscale IPv4 and MagicDNS name from the last discovery.
func (r *Registry) TailscaleSelf() (ip, dns string) {
	r.mu.Lock()
	if r.ts != nil {
		ip, dns = r.ts.Self.IPv4, r.ts.Self.DNSName
	}
	r.mu.Unlock()
	if ip == "" && !r.opt.Demo {
		ip = r.opt.Network().TailscaleIP
	}
	return ip, dns
}

// Snapshot is the merged device list (GET /api/devices); hidden devices only when all.
func (r *Registry) Snapshot(all bool) []model.Device {
	in := input{cfg: r.opt.Config.Get(), self: r.SelfStatus(), port: r.opt.Port, now: r.opt.Now().UTC(), all: all}
	r.mu.Lock()
	in.ts, in.tsAt = r.ts, r.tsAt.UTC()
	for _, a := range r.agents {
		in.agents = append(in.agents, *a)
	}
	for _, sr := range r.reports {
		in.reports = append(in.reports, sr)
	}
	in.probes = make(map[string]probeResult, len(r.probes))
	for k, v := range r.probes {
		in.probes[k] = v
	}
	r.mu.Unlock()
	return build(in)
}

// Device looks a device up by id (hidden ones included).
func (r *Registry) Device(id string) (model.Device, bool) {
	for _, d := range r.Snapshot(true) {
		if d.ID == id {
			return d, true
		}
	}
	return model.Device{}, false
}

// Counts returns online and total visible devices, accessories excluded (tray tooltip).
func (r *Registry) Counts() (online, total int) {
	for _, d := range r.Snapshot(false) {
		if d.Source == "accessory" {
			continue
		}
		total++
		if d.Online {
			online++
		}
	}
	return online, total
}
