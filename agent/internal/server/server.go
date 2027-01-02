// SPDX-License-Identifier: GPL-3.0-or-later

// Package server is the agent's HTTP API and dashboard (PROTOCOL sections 4 and 19).
package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
	"orbit/internal/powersave"
	"orbit/internal/registry"
	"orbit/internal/runcmd"
	"orbit/internal/sharemouse"
	"orbit/internal/tailscale"
	"orbit/internal/wol"
	"orbit/web"
)

const maxBody = 64 << 10

// Executor runs things on this machine; tests replace it.
type Executor interface {
	Do(action string, delaySec int) error
	Run(path string, args []string) error
}

type platformExec struct{}

func (platformExec) Do(action string, delaySec int) error { return platform.Do(action, delaySec) }
func (platformExec) Run(path string, args []string) error { return platform.RunDetached(path, args) }

type Options struct {
	Config   *config.Store
	Registry *registry.Registry
	Version  string
	Port     int // the port actually served (boot JSON, Host check, pairing)
	DryRun   bool
	Demo     bool
	// AgentHooks finds the AI agents on this PC and connects their hooks for first-run setup (setup_agents.go);
	// nil = none offered.
	AgentHooks *AgentHooks
	// RunCommand starts a saved command (PROTOCOL 57); nil = runcmd.Start, the real thing (tests give a pretend one).
	RunCommand func(c config.SavedCommand, out io.Writer) (runcmd.Proc, error)

	OnShow       func()            // toast "open Orbit" (and the named pipe's "show", wired in main)
	OnQuit       func()            // unused by the HTTP API since PROTOCOL 19 (quit comes over the named pipe)
	SetAutostart func(bool) error  // PUT /api/config {autostart}; nil → only persisted
	OnScreen     func(viewers int) // screen streams opened/closed (tray tooltip); may be nil
	OnScenes     func()            // this agent's scenes changed (tray menu); may be nil
	OnUnread     func(n int)       // unread phone notifications changed (tray "Notifications (n)"); may be nil
	OnOff        func(off bool)    // Orbit turned off until turned on, or back on (tray "Turn Orbit on"); may be nil
	Shell        Shell             // Windows shell glue: hotkey, Settings pages (shell.go); nil = unsupported

	// Injectable for tests.
	Exec           Executor
	Desktop        Desktop                                                // toasts, clipboard, browser (default: platform)
	FilesDir       string                                                 // uploads (default DataDir\files)
	VaultDir       string                                                 // Orbit Notes when the config names no folder (default Documents/Orbit Vault)
	DownloadsDir   string                                                 // received files (default platform.DownloadsDir())
	Now            func() time.Time                                       // default time.Now
	After          func(d time.Duration, f func()) (stop func() bool)     // default time.AfterFunc
	Sleep          func(time.Duration)                                    // auth failure delay; default time.Sleep
	WOL            func(mac, broadcast string) ([]string, error)          // default wol.Send
	Client         *http.Client                                           // forwarding to other agents
	Screen         Screen                                                 // capture + input (default: platform)
	Admin          AdminHelper                                            // elevated screen helper, admin mode (default: platform)
	HelloAvailable func() bool                                            // default platform.HelloAvailable
	VerifyUser     func(message string) (bool, error)                     // Windows Hello; default platform.VerifyUser
	Volume         VolumeControl                                          // default playback device (default: audio package)
	KeepAwake      func(on bool) error                                    // default platform.SetKeepAwake
	AwayAwake      func(on bool) error                                    // the away rule's hold (awaypower.go); default platform.SetAwayAwake, none in tests
	PowerSaver     PowerSaver                                             // the system's power saver, Coding mode's (default: powersave, ConfigDir)
	Saver          *orbitsaver.Store                                      // Orbit power saver (default: ConfigDir\orbit-saver.json; in memory in tests and demo)
	SaverQueue     *orbitsaver.Queue                                      // its deferral queue (default: DataDir\orbit-saver-queue.json; in memory in tests and demo)
	Coding         *codingmode.Engine                                     // Coding mode (default: this PC's, coding-state.json)
	Battery        func() *model.Battery                                  // charge limit; default platform.Battery
	Bluetooth      func(ctx context.Context) ([]platform.BTDevice, error) // walk-away lock; default platform.PairedBluetooth
	Ringer         AccessoryRinger                                        // rings this PC's audio accessories (default: audio package)
	OSPerms        func() []platform.OSPerm                               // macOS / Windows privacy permissions; default platform.OSPerms
	OpenOSPerm     func(id string) error                                  // their System Settings pane; default platform.OpenOSPerm
	// BLE advertisement RSSI (presence, walk-away distance); default platform.BLERSSI
	BLERSSI func(ctx context.Context, d time.Duration) (map[string][]int, error)

	// Security v2 (PROTOCOL 19), injectable for tests.
	WhoIs        func(ctx context.Context, ip netip.Addr) (*auth.Identity, error) // default: tailscale whois
	Owner        func(ctx context.Context) (auth.Owner, error)                    // this PC's Tailscale user
	SameUser     func(client, server netip.AddrPort) (bool, error)                // loopback peer runs as us
	TailscaleIPs func() []netip.Addr                                              // addresses to listen on
	Listen       func(network, addr string) (net.Listener, error)                 // default: SO_EXCLUSIVEADDRUSE

	// Home network and Bluetooth transports (PROTOCOL 20), injectable for tests.
	LANNets      func() []platform.LANNet                               // connected LAN adapters: network name, addresses
	LANFirewall  func(port int) error                                   // inbound rules for the LAN port
	ListenRFCOMM func(uuid, name string) (net.Listener, error)          // Bluetooth server socket
	BTAddr       func() string                                          // this PC's Bluetooth address
	BTRadio      func() platform.BTRadio                                // radio present / on / address (default platform)
	BondedPhones func(ctx context.Context) ([]platform.BTDevice, error) // diagnostics; default platform

	Setup SetupHooks // first-run setup checks and pairing over Tailscale (setup.go); zero fields = platform defaults

	UserIdle    func() time.Duration // since the last keyboard/mouse input here (call link readiness); default platform
	IdleKnown   func() bool          // UserIdle can be told here (a server without a desktop: no); default platform; nil = it can
	GameRunning func() bool          // a full-screen game has the screen (gaming mode's auto switch); default platform
	OnCalls     func()               // calls changed (call popup); may be nil, runs on its own goroutine
	// CallPopup shows the native call popup for the current calls (or refreshes it) and reports whether it is up;
	// an incoming call then gets no toast. May be nil (toast only).
	CallPopup func() bool
}

type Server struct {
	opt    Options
	cfg    *config.Store
	reg    *registry.Registry
	mux    *routeMux
	index  []byte
	static http.Handler
	http   *http.Server

	mu      sync.Mutex
	seq     int
	pending map[int]func() bool // stop funcs of scheduled actions (cancel stops them)

	seen         seenSet
	inbox        inboxes
	feedMu       sync.Mutex
	feed         []model.FeedItem // newest first
	nacts        notifActs        // dashboard presses waiting for the phone's answer (PROTOCOL 47)
	sms          smsCache
	cts          contactsCache
	calls        callBook
	clip         clipState
	guard        lockGuard
	pres         presenceState
	pw           powerState
	links        linkStore    // shared links waiting for the toast's Open button
	sites        islandSites  // Mac Island extensions
	media        mediaState   // now playing cache, demo player (media.go)
	covers       coverStore   // other PCs' album covers (mediacover.go)
	glass        glassState   // the Windows glass shell (glass.go)
	launcherText heldText     // what the quick launcher starts with (launcher.go)
	btLinks      btLinks      // open RFCOMM links (diagnostics)
	events       eventHub     // live event stream (events.go)
	vlt          vaultState   // Orbit Notes (vault.go, vault_sync.go)
	amsg         agentMsgs    // what AI agents ask and report (agentmsg.go)
	lcall        liveCalls    // the live call between an agent and the user (livecall.go)
	digestDay    atomic.Value // the local date (2006-01-02) today's digest was handled on (digest.go)
	digestTried  atomic.Value // time.Time: when Orbit last looked for reports to digest (digest.go)
	callsWaiting atomic.Bool  // an agent's call may be waiting behind another's (agentbatch.go)
	ipush        iosPush      // iPhone push through a relay, a preview (iospush.go)
	replay       actionReplay // retried actions run once (v3_dedupe.go)
	devFeed      devicesFeed  // "devices" events (v3_devices.go)
	sync         syncState    // media / Do Not Disturb sync (sync.go)
	ra           raState      // agents on other machines: pairing code, last use (remoteagents.go, PROTOCOL 46)

	feedSeen time.Time // the dashboard has shown the feed up to here (POST /api/notifications/seen); under feedMu
	intent   intent    // what the window opens next (tray "Notifications")

	gate     *auth.Gate
	fails    auth.Limiter // failed token checks per IP (1 min)
	pairHits auth.Limiter // POST /api/pair per IP (1 min)
	authMu   sync.Mutex   // guards the fields below
	code     *pairCode
	launches map[string]launch    // launch token hash → expiry, unlocked
	sessions map[string]*session  // session cookie hash → session
	seenAt   map[string]time.Time // paired device id → last authenticated request
	netsMu   sync.Mutex
	nets     []platform.LANNet // this PC's networks as last read (netsNow)
	netsAt   time.Time
	btSeenAt map[string]time.Time // paired device id → last authenticated request over Bluetooth
	refused  map[netip.Addr]time.Time
	consents map[string]*consentCall
	outTok   map[string]string // OutToken → plaintext (DPAPI is slow-ish)
	lns      *listenerSet
	alt      alt          // home network + Bluetooth (transport.go)
	lp       lanPeers     // paired PCs on the home network (lanpeers.go)
	base     *http.Client // without the agent token transport (pairing)

	screenMu sync.Mutex
	viewers  int // open screen streams

	bgMu     sync.Mutex     // guards bgClosed and adding to bg
	bgClosed bool           // Shutdown is draining bg: no new work
	bg       sync.WaitGroup // message handling and forwarding in flight
	stop     context.CancelFunc

	setup setupCache // GET /api/setup's slow parts (setup.go)
}

// goBG runs f as background message work Shutdown waits for; once Shutdown is draining, f is dropped instead
// (false) so nothing is added to bg while it is being waited on.
func (s *Server) goBG(f func()) bool {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgClosed {
		return false
	}
	s.bg.Go(f)
	return true
}

func New(opt Options) *Server {
	if opt.Exec == nil {
		opt.Exec = platformExec{}
	}
	if opt.Desktop == nil {
		opt.Desktop = platformDesktop{}
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.After == nil {
		opt.After = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	if opt.Sleep == nil {
		opt.Sleep = time.Sleep
	}
	if opt.WOL == nil {
		opt.WOL = wol.Send
	}
	if opt.Admin == nil {
		opt.Admin = platformAdmin{}
	}
	if opt.Screen == nil {
		opt.Screen = platformScreen{}
		if opt.Demo {
			opt.Screen = demoScreen{}
		}
	}
	if opt.HelloAvailable == nil {
		opt.HelloAvailable = platform.HelloAvailable
	}
	if opt.VerifyUser == nil {
		opt.VerifyUser = platform.VerifyUser
	}
	if opt.Volume == nil {
		opt.Volume = audioVolume{}
		if !opt.Demo && !testing.Testing() {
			recoverListenMute(opt.Volume) // listenmute.go: a crash while a phone listened left the speakers muted
		}
	}
	if opt.KeepAwake == nil {
		opt.KeepAwake = platform.SetKeepAwake
	}
	if opt.AwayAwake == nil && !opt.Demo && !testing.Testing() {
		opt.AwayAwake = platform.SetAwayAwake
	}
	if opt.PowerSaver == nil {
		opt.PowerSaver = &powersave.Saver{}
	}
	if opt.Saver == nil { // PROTOCOL 18
		if opt.Demo || testing.Testing() {
			opt.Saver = orbitsaver.Open("", false)
		} else {
			opt.Saver = orbitsaver.Open(orbitsaver.DefaultPath(platform.ConfigDir()), true)
		}
	}
	if opt.SaverQueue == nil {
		opt.SaverQueue = &orbitsaver.Queue{}
		if !opt.Demo && !testing.Testing() {
			opt.SaverQueue.Path = orbitsaver.DefaultQueuePath(platform.DataDir())
		}
	}
	if opt.Battery == nil {
		opt.Battery = platform.Battery
	}
	if opt.Bluetooth == nil {
		opt.Bluetooth = platform.PairedBluetooth
	}
	if opt.BLERSSI == nil {
		opt.BLERSSI = platform.BLERSSI
	}
	if opt.Ringer == nil {
		opt.Ringer = audioRinger{}
	}
	if opt.OSPerms == nil {
		opt.OSPerms = platform.OSPerms
	}
	if opt.OpenOSPerm == nil {
		opt.OpenOSPerm = platform.OpenOSPerm
	}
	if opt.Client == nil {
		opt.Client = &http.Client{Transport: &http.Transport{Proxy: nil, IdleConnTimeout: 90 * time.Second}}
	}
	if opt.Port == 0 {
		opt.Port = opt.Config.Port()
	}
	if opt.WhoIs == nil {
		cfg := opt.Config
		opt.WhoIs = func(ctx context.Context, ip netip.Addr) (*auth.Identity, error) {
			w, err := tailscale.QueryWhoIs(ctx, platform.TailscaleCLI(cfg.Get().Tailscale), ip)
			if err != nil {
				return nil, err
			}
			return &auth.Identity{NodeID: w.StableID, Name: w.Name, Login: w.Login, UserID: w.UserID, Tags: w.Tags,
				Shared: w.Sharer != 0}, nil
		}
	}
	if opt.Owner == nil {
		cfg := opt.Config
		opt.Owner = func(ctx context.Context) (auth.Owner, error) {
			st, err := tailscale.Query(ctx, platform.TailscaleCLI(cfg.Get().Tailscale))
			if err != nil {
				return auth.Owner{}, err
			}
			return auth.Owner{Login: st.SelfLogin, UserID: st.Self.UserID}, nil
		}
	}
	if opt.SameUser == nil {
		opt.SameUser = platform.LoopbackPeerIsCurrentUser
	}
	if opt.Listen == nil {
		opt.Listen = func(network, addr string) (net.Listener, error) {
			lc := net.ListenConfig{Control: platform.ExclusiveListenControl}
			return lc.Listen(context.Background(), network, addr)
		}
	}
	if opt.LANNets == nil {
		opt.LANNets = platform.LANNets
	}
	if opt.LANFirewall == nil {
		opt.LANFirewall = platform.EnsureLANFirewall
	}
	if opt.ListenRFCOMM == nil {
		opt.ListenRFCOMM = platform.ListenRFCOMM
	}
	if opt.UserIdle == nil {
		opt.UserIdle = platform.UserIdle
		if opt.IdleKnown == nil {
			opt.IdleKnown = platform.IdleKnown
		}
	}
	if opt.GameRunning == nil {
		opt.GameRunning = platform.GameRunning
	}
	if opt.BTAddr == nil {
		opt.BTAddr = platform.BluetoothRadioAddr
	}
	if opt.BTRadio == nil {
		opt.BTRadio = platform.BluetoothRadio
	}
	if opt.BondedPhones == nil {
		opt.BondedPhones = platform.BondedPhones
	}
	opt.Setup = opt.Setup.withDefaults(opt.Config)
	s := &Server{opt: opt, cfg: opt.Config, reg: opt.Registry, mux: &routeMux{ServeMux: http.NewServeMux()}, pending: map[int]func() bool{}}
	s.vlt.kick = make(chan string, 32) // Orbit Notes pulls asked for (vault_sync.go)
	s.gate = &auth.Gate{WhoIs: opt.WhoIs, Owner: opt.Owner, Now: opt.Now,
		TrustTags: func() []string { return s.cfg.Get().TrustTags }}
	s.fails.Window, s.pairHits.Window = time.Minute, time.Minute
	s.base = opt.Client
	s.opt.Client = &http.Client{Transport: &agentTransport{base: transportOf(opt.Client), token: s.agentToken, lan: s.lanRoundTrip},
		Timeout: opt.Client.Timeout, CheckRedirect: noRedirects}
	s.pw.demoVol = model.Volume{Level: 40}
	if unread := opt.OnUnread; true { // the feed changed: the glass shell shows it too (glass.go)
		s.opt.OnUnread = func(n int) {
			if unread != nil {
				unread(n)
			}
			s.glassPoke()
		}
	}
	if s.reg != nil {
		s.reg.SetLive(s.live)
		s.reg.SetAgentAuth(s.admit, s.agentToken)
		s.reg.SetLAN(s.lanAgents, s.opt.Client)
		s.reg.SetOnAgentStatus(s.learnPin)
		s.reg.SetOnLooks(s.peerLooks) // PROTOCOL 69.1 (lookdevices.go)
		s.reg.PruneReports(s.pairedPhone)
		s.reg.SetOnChange(s.devicesChanged) // live event stream (v3_devices.go)
	}
	s.cfg.Watch(s.configChanged)
	sub, err := fs.Sub(web.Static, "static")
	if err != nil {
		panic(err)
	}
	if s.index, err = fs.ReadFile(sub, "index.html"); err != nil {
		s.index = []byte(`<!doctype html><title>Orbithread</title><p>Dashboard missing from this build.`)
	}
	s.static = http.FileServerFS(sub)
	s.routes()
	s.opt.Saver.Watch(s.saverChanged) // Orbit power saver: what it stops or lets come back (orbitsaver.go)
	return s
}

// extraRoutes lets feature files register more routes from init() with the same helpers (s.dev, s.devSoft,
// s.localOnly): func(s *Server) { s.mux.Handle("POST /api/x", s.dev(auth.PermX, s.x)) }.
var extraRoutes []func(s *Server)

// routes maps every route to its permission (PROTOCOL 19.5). open = no token (the WhoIs gate still applies to
// non-loopback callers); dev(perm) = a paired device holding perm or the local session; devSoft(perm) = the same
// but "ask" is left to the handler (screen consent); localOnly = the dashboard session on this PC.
func (s *Server) routes() {
	m := s.mux
	open := func(h http.HandlerFunc) http.Handler { return h }
	dev, soft, local := s.dev, s.devSoft, s.localOnly

	m.Handle("GET /health", open(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok"))
	}))
	m.Handle("GET /api/ping", open(s.ping))
	m.Handle("POST /api/pair", open(s.postPair))
	m.Handle("POST /api/app/session", open(s.postSession))

	m.Handle("GET /api/status", dev("", s.status))
	m.Handle("GET /api/devices", dev("", s.devices))
	m.Handle("POST /api/action", dev("", s.dedupeAction(http.HandlerFunc(s.action))))                    // per action, checked inside
	m.Handle("POST /api/devices/{id}/action", dev("", s.dedupeAction(http.HandlerFunc(s.deviceAction)))) // per action (+ relay), checked inside
	m.Handle("POST /api/wol", dev(auth.PermWake, s.wol))
	m.Handle("GET /api/scenes", dev(auth.PermScenes, s.getScenes))
	m.Handle("PUT /api/scenes", local(s.putScenes))
	m.Handle("POST /api/scenes/{id}/run", dev(auth.PermScenes, s.runScene))
	m.Handle("GET /api/bluetooth", local(s.getBluetooth))
	m.Handle("POST /api/report", dev("", s.report))
	m.Handle("POST /api/msg", dev("", s.postMsg)) // per message type (+ relay), checked inside
	m.Handle("GET /api/inbox", dev("", s.getInbox))
	m.Handle("POST /api/files", dev(auth.PermFiles, s.uploadFile))
	m.Handle("GET /api/files/{fileId}", dev(auth.PermFiles, s.downloadFile))
	// PROTOCOL 43: resumable uploads, a file's SHA-256, transfers in progress and the offline queue
	m.Handle("GET /api/files/{fileId}/sha256", dev(auth.PermFiles, s.fileSHA))
	m.Handle("POST /api/uploads", dev(auth.PermFiles, s.createUpload))
	m.Handle("GET /api/uploads/{id}", dev(auth.PermFiles, s.uploadStatus))
	m.Handle("PUT /api/uploads/{id}", dev(auth.PermFiles, s.putUpload))
	m.Handle("POST /api/uploads/{id}/done", dev(auth.PermFiles, s.finishUpload))
	m.Handle("DELETE /api/uploads/{id}", dev(auth.PermFiles, s.cancelUpload))
	m.Handle("GET /api/transfers", local(s.getTransfers))
	m.Handle("POST /api/transfers/send", local(s.postTransferSend))
	m.Handle("DELETE /api/transfers/{id}", local(s.deleteTransfer))
	// optional modules (docs/V3-API.md 5): 403 "module off" while off
	notifs := func(h http.Handler) http.Handler { return s.requireModule("notifications", h) }
	calls := func(h http.Handler) http.Handler { return s.requireModule("calls", h) }
	m.Handle("GET /api/notifications", notifs(dev(auth.PermNotify, s.getNotifications)))
	m.Handle("DELETE /api/notifications", notifs(local(s.clearNotifications)))
	m.Handle("DELETE /api/notifications/{id}", notifs(local(s.deleteNotification)))
	m.Handle("POST /api/notifications/seen", notifs(local(s.postNotificationsSeen)))
	m.Handle("POST /api/notifications/{id}/copy-code", notifs(local(s.postNotificationCode)))
	m.Handle("POST /api/notifications/{id}/action", notifs(local(s.postNotificationAction))) // PROTOCOL 47
	m.Handle("GET /api/sms/{phoneId}", s.requireAnyModule(dev(auth.PermTelephony, s.getSMS), "calls", "notifications"))
	m.Handle("POST /api/sms/{phoneId}", s.requireAnyModule(dev(auth.PermTelephony, s.postSMS), "calls", "notifications"))
	m.Handle("GET /api/contacts/{phoneId}", calls(dev(auth.PermTelephony, s.getContacts)))
	m.Handle("GET /api/calls", calls(dev(auth.PermTelephony, s.getCalls)))
	m.Handle("POST /api/calls/{phoneId}/{action}", calls(dev(auth.PermTelephony, s.postCall)))
	m.Handle("GET /api/audio", dev(auth.PermMedia, s.getAudio))
	m.Handle("PUT /api/audio/default", local(s.putAudioDefault))
	m.Handle("POST /api/clipboard", local(s.postClipboard))
	m.Handle("GET /api/screen/info", soft(auth.PermScreenView, s.screenInfo))
	m.Handle("GET /api/screen/stream", soft(auth.PermScreenView, s.screenStream))
	m.Handle("POST /api/screen/input", soft(auth.PermScreenControl, s.screenInput))
	m.Handle("GET /api/devices/{id}/screen/info", local(s.screenProxy("info", s.screenInfo)))
	m.Handle("GET /api/devices/{id}/screen/stream", local(s.screenProxy("stream", s.screenStream)))
	m.Handle("POST /api/devices/{id}/screen/input", local(s.screenProxy("input", s.screenInput)))
	m.Handle("POST /api/app/unlock", s.sessionAny(s.unlock)) // a locked session may only unlock (PROTOCOL 15)
	m.Handle("POST /api/app/relock", s.sessionAny(s.relock))
	m.Handle("PUT /api/app/lock", local(s.putLock))
	m.Handle("POST /api/app/open", local(s.openURL))
	m.Handle("GET /api/config", local(s.getConfig))
	m.Handle("PUT /api/config", local(s.putConfig))
	m.Handle("PATCH /api/devices/{id}", local(s.patchDevice))
	m.Handle("POST /api/devices/manual", local(s.addManual))
	m.Handle("DELETE /api/devices/{a}/{b}", local(s.deleteDeviceSub)) // manual/{id}, {id}/adb (mirror.go)

	// pairing and paired devices (PROTOCOL 19.2, 19.7)
	m.Handle("POST /api/pair/code", local(s.postPairCode))
	m.Handle("DELETE /api/pair/code", local(s.deletePairCode))
	m.Handle("GET /api/pair/agents", local(s.getPairAgents))
	m.Handle("POST /api/pair/agent", local(s.postPairAgent))
	m.Handle("GET /api/paired", local(s.getPaired))
	m.Handle("PATCH /api/paired/{id}", local(s.patchPaired))
	m.Handle("GET /api/os/perms", local(s.getOSPerms))
	m.Handle("POST /api/os/perms/{id}/open", local(s.openOSPerm))
	m.Handle("DELETE /api/paired/{id}", local(s.deletePaired))

	for _, f := range extraRoutes {
		f(s)
	}
	m.HandleFunc("GET /{$}", s.indexPage)
	m.HandleFunc("GET /", s.files)
}

// routeMux is the mux that also keeps the patterns registered (the route-list tests walk every route).
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func (m *routeMux) Handle(pattern string, h http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, h)
}

func (m *routeMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(h))
}

// Handler is the full stack: local-address check → source filter → WhoIs gate (non-loopback) → mux
// (authentication and permission per route).
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") { // API bodies are data: never sniffed or rendered as a page (not the dashboard files)
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Content-Security-Policy", apiCSP)
		}
		ip, ok := remoteIP(r)
		switch via := viaOf(r); {
		case via == viaLAN: // TLS on the home network: private sources only, token checked per route
			if !ok || !lanSource(ip) {
				forbid(w)
				return
			}
		case via == viaBT: // RFCOMM: Windows lets only bonded devices on an encrypted link in
			// Remote control of this PC (screen view, mouse / keyboard / touchpad input, the screen clipboard and mic,
			// window lists, screen captures) runs over Tailscale or the home network only, never over Bluetooth.
			if screenPath(r.URL.Path) {
				writeErr(w, http.StatusForbidden, noControlOverBT)
				return
			}
		case !ok || !s.localAddrOK(r):
			forbid(w)
			return
		case !ip.IsLoopback():
			if s.opt.Demo || !IsTailscale(ip) {
				forbid(w)
				return
			}
			id, err := s.gate.Check(r.Context(), ip)
			if err != nil {
				s.logRefused(ip, err)
				forbid(w)
				return
			}
			r = r.WithContext(withIdentity(r.Context(), id))
		}
		limit := int64(maxBody)
		switch {
		case r.URL.Path == "/api/msg":
			limit = maxMsg
		case r.URL.Path == "/api/voice/meeting/import" && r.Method == http.MethodPost:
			limit = importMax // a recording to import (meet_import.go)
		case r.URL.Path == "/api/files" && r.Method == http.MethodPost,
			strings.HasPrefix(r.URL.Path, "/api/uploads/") && r.Method == http.MethodPut: // PROTOCOL 43.1
			limit = maxFile
		case r.URL.Path == workPath+"/read": // a stretch of sound another PC sends to be read (work.go)
			limit = workMaxSound + 1
		case strings.HasSuffix(r.URL.Path, "/screen/input"):
			limit = maxMsg // paste events carry up to 1 MB of text
		case strings.HasPrefix(r.URL.Path, "/api/devices/") && strings.HasSuffix(r.URL.Path, "/mirror/push") && r.Method == http.MethodPost:
			limit = maxPush // a file dropped on a phone's mirror (mirror_apps.go)
		case r.URL.Path == "/api/screen/clip/file", r.URL.Path == "/api/screen/clip/image": // PROTOCOL 20.7
			limit = maxClipFile
		case r.URL.Path == "/api/sharemouse/files/file": // a file copied or dragged with the mouse from another PC (sharefiles.go)
			limit = shareDragMax
		case r.URL.Path == "/api/phone/screenshot", r.URL.Path == "/api/shots/in":
			limit = maxShot + 1 // the handler answers 413 itself (screenshots.go)
		case lookPicturePath(r.URL.Path):
			limit = lookPictureMax + 1 // the handler answers 413 itself (look.go)
		case strings.HasPrefix(r.URL.Path, "/api/phone/photos/"):
			limit = maxPhotoPage // a page of thumbnails (photos.go); a photo's bytes are bounded there
		case r.URL.Path == "/api/sharemouse" && r.Method == http.MethodPut, r.URL.Path == "/api/control/reply":
			limit = maxSharePut // an arrangement of many devices; a phone's clipboard of 16384 characters (PROTOCOL 51, 52)
		case agentSpeechPath(r):
			limit = agentSpeechMax + 1 // a spoken answer, 60 s of sound; the handler answers 413 itself (agent_speech.go)
		}
		if n := vaultBodyLimit(r); n > 0 { // docs/NOTES.md 3
			limit = n
		}
		pipe := r.URL.Path == "/api/screen/input" && r.URL.Query().Get("pipe") == "1"                                                                      // lines are limited one by one
		screenUp := r.URL.Path == "/api/control/screen" && r.Method == http.MethodPost                                                                     // a phone's screen through the Orbit app (control.go)
		mouseIn := r.URL.Path == "/api/sharemouse/in" && r.Method == http.MethodPost                                                                       // another PC's mouse, for as long as it is shared: lines are limited one by one (sharemouse_pc.go)
		if r.URL.Path != "/api/screen/mic" && r.URL.Path != "/api/pc/camera" && !pipe && !phoneLinkStream(r) && !photoUpload(r) && !screenUp && !mouseIn { // open-ended audio / video streams (mic.go, phonelink.go, webcam.go)
			r.Body = http.MaxBytesReader(baseWriter(w), r.Body, limit)
		}
		s.mux.ServeHTTP(w, r)
	})
}

// noControlOverBT is the refusal of a remote-control route over Bluetooth.
const noControlOverBT = "screen view and control need Tailscale or the home network, not Bluetooth"

// dashboardCSP is index.html's meta policy plus frame-ancestors, which only works as a header. media-src: a phone's
// videos (PROTOCOL 45) and the vault's sound and video play from this PC's own origin; frame-src: a PDF of the vault
// shows in Notes in the browser's own viewer (the file's answer keeps apiCSP's sandbox).
const dashboardCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self'; frame-src 'self'; font-src 'self'; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// apiCSP goes on every /api/ response: opened directly as a page, it loads nothing and runs nothing.
const apiCSP = "default-src 'none'; sandbox"

func forbid(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	writeErr(w, http.StatusForbidden, "forbidden")
}

// Start serves on 127.0.0.1 and this PC's Tailscale addresses (addr's port; PROTOCOL 19.1), re-binding when
// those change. A busy loopback port is reported synchronously.
func (s *Server) Start(addr string) error {
	_, ps, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(ps)
	if err != nil {
		return err
	}
	ln, err := newListenerSet(port, s.opt.Listen)
	if err != nil {
		return err
	}
	s.lns = ln
	s.http = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	go func() {
		if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server: %v", err)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	if !s.opt.Demo {
		if s.opt.TailscaleIPs == nil && s.reg != nil { // the real thing (tests inject their addresses and listeners)
			ln.probe, ln.local = dialProbe, localTailnetAddrs
			ln.changed = func(ctx context.Context) {
				dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				s.reg.DiscoverNow(dctx)
				s.setup.invalidate()
			}
		}
		go ln.follow(ctx, s.tailscaleIPs)
		s.alt.kick = make(chan struct{}, 1)
		go s.followAlt(ctx)
		s.startClipWatch() // only while clipboard sync is on (clipsync.go)
	}
	go func() {
		s.cleanFiles()
		s.janitor(ctx)
	}()
	go s.watchDevices(ctx) // v3_devices.go
	s.linkStart()          // endpoint.json for Orbit's MCP server (agentlink.go)
	if !s.opt.Demo {
		go s.watch(ctx)
		go s.watchSync(ctx)           // docs/SYNC.md 3 (sync.go)
		go s.watchRules(ctx)          // smart triggers, PROTOCOL 26 (rules.go)
		go s.watchAwayPower(ctx)      // the PC stays awake unless you're away and nothing runs (awaypower.go)
		go s.watchSaverLink(ctx)      // Orbit power saver and the system's battery saver together (saverlink.go)
		go s.watchPrivacy(ctx)        // privacy mode and the pause, PROTOCOL 48 (privacy.go)
		go s.watchShareMouse(ctx)     // shared mouse and keyboard, PROTOCOL 51 (sharemouse.go)
		go s.watchPCSound(ctx)        // another PC's sound played here (pcsound.go)
		go s.watchWork(ctx)           // what the other PCs can do for this one, PROTOCOL 61 (work_ask.go)
		go s.watchBrightKeys(ctx)     // brightness keys for the screen the pointer is on (sharebright.go)
		s.startPriority()             // above normal while the shared mouse or sound is used (sharepriority.go)
		s.usageStart(ctx)             // what Orbit spends, counted: PROTOCOL 49.21 (usage.go)
		s.startVoice(ctx)             // voice commands, PROTOCOL 49 (voice.go)
		s.startLook(ctx)              // how this PC looks on other devices, PROTOCOL 69 (look.go)
		go s.watchPhoneWallpaper(ctx) // an iPhone's own wallpaper, PROTOCOL 69.1 (lookphone.go)
		go s.watchGaming(ctx)         // what gaming mode turns off (gaming.go)
		go s.saverDrainLater(ctx)     // what Orbit power saver left for later, once it's off (orbitsaver.go)
		go s.watchCoding(ctx)         // Coding mode and its watchdog, PROTOCOL 53 (coding.go)
		go s.watchMeter(ctx)          // Coding mode's power meter (coding_meter.go)
		go s.watchHome(ctx)           // Home: smart devices and cameras, PROTOCOL 54 (home.go)
		go s.watchAdminOpen(ctx)      // admin mode's helper left without a password by 5.1.0 (screen_admin.go)
		go s.watchVault(ctx)          // Orbit Notes sync, docs/NOTES.md 4 (vault_sync.go)
		go s.watchChecklists(ctx)     // expired checklists to the trash, docs/NOTES.md 8 (checklists.go)
		go s.watchMorning(ctx)        // the Morning card after the quiet hours, PROTOCOL 63 (agentmorning.go)
		go s.watchDigest(ctx)         // the daily digest of agent reports, docs/NOTES.md 6.1 (digest.go)
		// resumed receives and the offline queue, PROTOCOL 43 (transfers.go)
		go s.transfersLoop(ctx)
	} else {
		s.seedDemo()
	}
	return nil
}

// Shutdown also ends the calls and listeners. StopCalls and stopAlt mark their parts closed first,
// so a request or message still in flight can't send a call action or open a listener again. All three listeners (main,
// home network, Bluetooth) wait for their in-flight handlers, then message work started by requests is waited for
// (bounded by ctx and shutdownWait); work a late handler tries to start after that is dropped (goBG).
func (s *Server) Shutdown(ctx context.Context) error {
	if !s.opt.Demo {
		s.sharePointerEnd() // this PC's own pointer size, before the process is gone (sharepointer.go)
	}
	s.linkStop() // endpoint.json goes (agentlink.go)
	if s.http != nil && !s.opt.Demo {
		s.codingEnd() // the PC's settings come back (coding.go)
		s.homeStop()  // cameras and devices let go, a clip being recorded finished (home.go)
	}
	s.talkStop() // the sessions Orbit continues in the background (agenttalk.go)
	s.liveStop() // an open live call ends, and the long polls that wait on it (livecall.go)
	s.StopCalls()
	s.StopMics()
	s.StopPhoneLinks() // phone ↔ PC media streams (phonelink.go)
	s.StopWebcam()     // another device's camera as this PC's webcam (webcam.go)
	s.StopCameras()    // this PC's camera as another PC's webcam (webcam_send.go)
	s.StopAdb()        // Orbit's own adb server (adb_idle.go)
	s.stopClipWatch()
	s.stopPush()                   // iPhone pushes in flight (iospush.go)
	s.shareStop(sharemouse.ByQuit) // the mouse comes back before Orbit goes (sharemouse.go)
	s.shareInEndAll()
	if s.http == nil {
		return nil
	}
	s.stop()
	altDone := make(chan struct{})
	go func() { s.stopAlt(ctx); close(altDone) }()
	err := s.http.Shutdown(ctx)
	<-altDone
	s.bgMu.Lock()
	s.bgClosed = true
	s.bgMu.Unlock()
	done := make(chan struct{})
	go func() { s.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(shutdownWait):
	}
	usageSave() // usage.go
	return err
}

const shutdownWait = 5 * time.Second

// onThisPC: the request came from loopback over the plain listener (not the home network or Bluetooth transport).
func onThisPC(r *http.Request) bool {
	ip, ok := remoteIP(r)
	return ok && ip.IsLoopback() && viaOf(r) == ""
}

var (
	tailnetV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// IsTailscale reports whether ip is a Tailscale address.
func IsTailscale(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return tailnetV4.Contains(ip) || tailnetV6.Contains(ip)
}

// remoteIP is the TCP peer address; headers such as X-Forwarded-For are never trusted.
func remoteIP(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap().WithZone(""), true
}

// localAddrOK: the connection arrived on loopback or one of the Tailscale addresses currently bound (a listener
// that was just closed may still have connections). Requests built without a connection (tests) pass.
func (s *Server) localAddrOK(r *http.Request) bool {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return true
	}
	ap, err := netip.ParseAddrPort(la.String())
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap().WithZone("")
	return ip.IsLoopback() || (s.lns != nil && s.lns.bound(ip))
}

// dashboardHost: a loopback request addressed to 127.0.0.1/localhost:<port> (anti DNS rebinding).
func (s *Server) dashboardHost(r *http.Request) bool {
	port := ":" + strconv.Itoa(s.opt.Port)
	return onThisPC(r) && (r.Host == "127.0.0.1"+port || strings.EqualFold(r.Host, "localhost"+port))
}

// indexPage injects the boot JSON (id, port, version, lock mode; never a secret) only for the dashboard on
// this PC. Browser access from other devices is gone (PROTOCOL 19.4).
func (s *Server) indexPage(w http.ResponseWriter, r *http.Request) {
	if !onThisPC(r) {
		writeErr(w, http.StatusForbidden, "the dashboard is only available on this PC")
		return
	}
	boot := ""
	if s.dashboardHost(r) {
		cfg := s.cfg.Get()
		b := struct {
			ID      string `json:"id"`
			Port    int    `json:"port"`
			Version string `json:"version"`
			OS      string `json:"os"` // host wording in the dashboard ("darwin" = Mac); demo mode is "windows" like /api/ping
			Lock    string `json:"lock,omitempty"`
			Change  bool   `json:"mustChangePin,omitempty"` // a PIN shorter than 6 digits must be replaced
			Setup   bool   `json:"onboarded,omitempty"`     // setup was finished on this PC (in any window or browser)
			// Home's "Set up Orbit" bar (docs/ONBOARDING.md 5), so it shows at Home's first paint, not after a request
			Bar *config.SetupBar `json:"setupBar,omitempty"`
		}{ID: cfg.ID, Port: s.opt.Port, Version: s.opt.Version, OS: goos, Setup: cfg.Onboarded}
		if sb := cfg.SetupBar; sb.Done || sb.Later || len(sb.Seen) > 0 {
			b.Bar = &sb
		}
		if s.opt.Demo {
			b.OS = "windows"
		}
		if cfg.Locked() {
			b.Lock, b.Change = cfg.Lock.Mode, s.LockState()
		}
		j, _ := json.Marshal(b)
		boot = base64.StdEncoding.EncodeToString(j)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", dashboardCSP)
	h.Set("Referrer-Policy", "no-referrer")
	w.Write(bytes.ReplaceAll(s.index, []byte("__ORBIT_BOOT__"), []byte(boot)))
}

func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.dev("", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusNotFound, "not found") }).ServeHTTP(w, r)
		return
	}
	if !onThisPC(r) {
		writeErr(w, http.StatusForbidden, "the dashboard is only available on this PC")
		return
	}
	w.Header().Set("Cache-Control", "no-cache") // embedded files have no mtime; never pair new HTML with stale JS
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.static.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil {
		return true
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
	} else {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
	}
	return false
}

func flush(w http.ResponseWriter) { http.NewResponseController(w).Flush() }

// baseWriter is net/http's own ResponseWriter under any wrappers (refusalWriter): MaxBytesReader can only tell the
// server to close the connection after an oversized body through that writer's unexported hook.
func baseWriter(w http.ResponseWriter) http.ResponseWriter {
	for {
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return w
		}
		w = u.Unwrap()
	}
}
