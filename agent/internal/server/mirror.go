// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/adb"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// A phone's screen on this PC, over ADB (PROTOCOL 24). Local dashboard only: the user's own adb pairs and connects
// to the phone's Wireless debugging, screenrecord streams H.264 (cut into 20.6 video records here) and the
// injector inside the Orbit APK (started by adb as the shell user) turns clicks and keys into touches.

// Swapped by tests.
var (
	adbFinder                 = adb.DefaultFinder
	adbExec          adb.Exec = platform.HiddenCommandContext
	mirrorFlushAfter          = 40 * time.Millisecond  // a stream this quiet: the last picture is whole (a still screen sends nothing more)
	mirrorSizeWait            = 2 * time.Second        // how long the stream waits for the injector's first size
	mirrorQuickExit           = 5 * time.Second        // screenrecord gone this soon without a picture = it refused its options
	mirrorRetryWait           = time.Second            // between failed screenrecord starts
	mirrorTakeover            = 5 * time.Second        // a new viewer waits this long for the old mirror of the phone to end
	mirrorInputWrite          = 3 * time.Second        // a write into the injector blocked this long: it's stuck
	mirrorReconnect           = 6 * time.Second        // a remembered endpoint not in `adb devices`: one adb connect, this long
	mirrorTick                = 250 * time.Millisecond // keep-alives and info records are looked at this often
	mirrorLostTries           = 3                      // reconnects in a row after the phone's connection dropped mid-stream
	adbPort                   = adb.ServerPort         // Orbit's own adb server (tests: 0, adb's default)
	mirrorFixedRate           = false                  // measuring the link: the bitrate stays as asked on both sides
)

const (
	mirrorDefaultKbps = 6000
	mirrorDefaultFPS  = 60
	mirrorDefaultMax  = 1600
	mirrorCaptureMax  = 1600 // the long side Orbit's own capture records at most
	maxMirrorEvents   = 256
	maxMirrorText     = 4096
	maxNotches        = 20.0
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/devices/{id}/adb", s.localOnly(s.getAdb))
		s.mux.Handle("POST /api/devices/{id}/adb/pair", s.localOnly(s.postAdbPair))
		s.mux.Handle("POST /api/devices/{id}/adb/connect", s.localOnly(s.postAdbConnect))
		s.mux.Handle("GET /api/devices/{id}/mirror/stream", s.localOnly(s.mirrorStream))
		s.mux.Handle("POST /api/devices/{id}/mirror/input", s.localOnly(s.mirrorInput))
		s.mux.Handle("POST /api/devices/{id}/mirror/key", s.localOnly(s.mirrorKeyFrame))
	})
}

// ---- state ---------------------------------------------------------------------------------------------------

type mirrorState struct {
	mu      sync.Mutex
	byID    map[string]*mirror            // phone device id → its running mirror (one per phone)
	ver     map[string]string             // adb path → its version
	wins    map[string]map[string]*mirror // phone device id → window id → its app window's stream (mirror_window.go)
	helpers map[string]*mirror            // phone device id → an injector kept a short while for apps and icons
	apps    map[string]appsCache          // phone device id → its app list, a few minutes
	icons   map[string]*iconCache         // phone device id → its apps' icons, a few minutes
}

// mirror is one phone's running mirror: the stream's lifetime and the injector's stdin.
type mirror struct {
	dev    string
	serial string
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	wg     sync.WaitGroup
	events chan injEvent

	inMu  sync.Mutex
	in    io.WriteCloser // the injector's stdin; nil = no input (inWhy says why)
	inWhy string

	qMu     sync.Mutex  // one question to the injector at a time (mirror_apps.go)
	replies chan string // the injector's answer lines (app, launched, exists, …); dropped when nobody asks
	pushMu  sync.Mutex  // one file onto the phone at a time (a free name, then the copy)

	framed atomic.Bool // the running capture takes `capture …` lines through the injector

	// An app window (mirror_window.go): win is its id ("" = the phone's screen or a helper).
	win        string
	apk        string       // the Orbit app on the phone, when known (the injector needn't look it up)
	winMu      sync.Mutex   //
	ws         winState     // its app, display and size
	injActive  atomic.Int32 // injectors running for it (0 or 1)
	injDisplay atomic.Int32 // the display the running injector works on
	cleanup    func()       // run when it ends, before the next viewer of the same window starts
	used       atomic.Int64 // a helper: when it last answered (UnixNano)
}

func (s *Server) adbClient() adb.Client {
	c := adb.Client{Path: adbFinder().Find(s.cfg.Get().AdbPath), Exec: adbExec, Port: adbPort}
	if c.Port > 0 && c.Port != adb.SharedPort { // Orbit's own server: stopped when nothing uses it (adb_idle.go)
		c.Exec = s.adbCounted(c.Port)
	}
	return c
}

// adbVersion caches `adb version` per binary.
func (s *Server) adbVersion(ctx context.Context, c adb.Client) string {
	ms := &s.ext().mirror
	ms.mu.Lock()
	v, ok := ms.ver[c.Path]
	ms.mu.Unlock()
	if ok {
		return v
	}
	v, err := c.Version(ctx)
	if err != nil {
		return ""
	}
	ms.mu.Lock()
	if ms.ver == nil {
		ms.ver = map[string]string{}
	}
	ms.ver[c.Path] = v
	ms.mu.Unlock()
	return v
}

func (s *Server) mirrorOf(dev string) *mirror {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.byID[dev]
}

// startMirror makes m the phone's mirror; a running one ends first (the newest viewer wins).
func (s *Server) startMirror(parent context.Context, dev, serial string) *mirror {
	ctx, cancel := context.WithCancel(parent)
	m := &mirror{dev: dev, serial: serial, ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan injEvent, 32), inWhy: "starting",
		replies: make(chan string, 256)}
	ms := &s.ext().mirror
	ms.mu.Lock()
	if ms.byID == nil {
		ms.byID = map[string]*mirror{}
	}
	old := ms.byID[dev]
	ms.byID[dev] = m
	ms.mu.Unlock()
	if old != nil {
		old.cancel()
		select {
		case <-old.done:
		case <-time.After(mirrorTakeover):
		}
	}
	return m
}

// endMirror stops the mirror's processes and waits for them (no orphans left behind).
func (s *Server) endMirror(m *mirror) {
	m.cancel()
	m.setInput(nil, "the mirror ended")
	m.wg.Wait()
	if m.cleanup != nil {
		m.cleanup()
	}
	ms := &s.ext().mirror
	ms.mu.Lock()
	if ms.byID[m.dev] == m {
		delete(ms.byID, m.dev)
	}
	if m.win != "" && ms.wins[m.dev][m.win] == m {
		delete(ms.wins[m.dev], m.win)
	}
	ms.mu.Unlock()
	close(m.done)
}

// stopMirror ends the phone's mirror and app windows, if any (DELETE …/adb).
func (s *Server) stopMirror(dev string) {
	for _, m := range append(s.windowsOf(dev), s.mirrorOf(dev)) {
		if m == nil {
			continue
		}
		m.cancel()
		select {
		case <-m.done:
		case <-time.After(mirrorTakeover):
		}
	}
}

func (m *mirror) setInput(in io.WriteCloser, why string) {
	m.inMu.Lock()
	old := m.in
	m.in, m.inWhy = in, why
	m.inMu.Unlock()
	if old != nil && old != in {
		old.Close()
	}
}

var errNoInput = errors.New("no input")

// inputIdle: no injector is attached (it ended or never started), so a new one may start.
func (m *mirror) inputIdle() bool {
	m.inMu.Lock()
	defer m.inMu.Unlock()
	return m.in == nil && m.inWhy != "starting"
}

// send writes injector lines; a write that blocks too long closes the pipe (the injector is stuck).
func (m *mirror) send(lines []string) error {
	m.inMu.Lock()
	defer m.inMu.Unlock()
	if m.in == nil {
		return fmt.Errorf("%w: %s", errNoInput, m.inWhy)
	}
	if len(lines) == 0 {
		return nil
	}
	in := m.in
	t := time.AfterFunc(mirrorInputWrite, func() { in.Close() })
	_, err := io.WriteString(in, strings.Join(lines, "\n")+"\n")
	if !t.Stop() && err == nil {
		err = errors.New("the phone stopped taking input")
	}
	if err != nil {
		m.in, m.inWhy = nil, "the phone stopped taking input"
		in.Close()
	}
	return err
}

// ---- phones and their address ----------------------------------------------------------------------------

// ---- setup: GET / DELETE …/adb, POST …/adb/pair, …/adb/connect ---------------------------------------------

type adbStatus struct {
	Adb       string `json:"adb"`
	Version   string `json:"version"`
	Serial    string `json:"serial"`
	Connected bool   `json:"connected"`
	State     string `json:"state"` // adb's word for it: device | offline | unauthorized | "" (not listed)
	Host      string `json:"host"`
	Mirroring bool   `json:"mirroring"`
	Error     string `json:"error,omitempty"`

	Windows []adbWindow `json:"windows"` // open app windows (mirror_window.go)
}

// getAdb: is adb here, which endpoint is remembered and is it connected (a remembered one not listed is
// connected again once: adb forgets them when its server restarts).
func (s *Server) getAdb(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	c := s.adbClient()
	st := adbStatus{Adb: c.Path, Serial: s.cfg.Get().Adb[d.ID], Host: phoneHost(d), Mirroring: s.mirrorOf(d.ID) != nil, Windows: s.windowList(d.ID)}
	if c.Path != "" {
		st.Version = s.adbVersion(r.Context(), c)
		if st.Serial != "" {
			state, err := c.State(r.Context(), st.Serial)
			if err == nil && state == "" {
				st.Serial, state, err = s.adbReconnect(r.Context(), d, c, st.Serial)
			}
			if err != nil {
				st.Error = err.Error()
			}
			st.State, st.Connected = state, state == "device"
		}
	}
	writeJSON(w, http.StatusOK, st)
}

// adbReady: adb and the phone's address, else the reply is written (409).
func (s *Server) adbReady(w http.ResponseWriter, d model.Device) (adb.Client, string, bool) {
	c := s.adbClient()
	host := phoneHost(d)
	switch {
	case c.Path == "":
		writeErr(w, http.StatusConflict, "adb isn't on this PC — install Android platform-tools")
	case host == "":
		writeErr(w, http.StatusConflict, nameOrID(d)+" has no IP address Orbithread knows of yet")
	default:
		return c, host, true
	}
	return c, "", false
}

// adbFindPort: how long looking for the phone's Wireless debugging port may take (adb.FindPort).
var (
	adbFindPort = 25 * time.Second
	adbFind     = adb.FindPort // tests replace it
)

// adbReconnect connects to the phone again after its remembered endpoint stopped answering: the same port first, then
// the port Wireless debugging uses now (it changes every time debugging is turned on), which is remembered. It returns
// the serial in use and its state in `adb devices` ("device" = connected).
func (s *Server) adbReconnect(ctx context.Context, d model.Device, c adb.Client, serial string) (string, string, error) {
	if !adb.ValidEndpoint(serial) {
		return serial, "", errors.New("the phone isn't on its USB cable — plug it in again (or connect over Wi-Fi)")
	}
	cctx, cancel := context.WithTimeout(ctx, mirrorReconnect)
	err := c.Connect(cctx, serial)
	cancel()
	if err == nil {
		state, err := c.State(ctx, serial)
		return serial, state, err
	}
	host := phoneHost(d)
	if host == "" {
		return serial, "", err
	}
	ep, err := s.adbFindAndConnect(ctx, d, c, host)
	if err != nil {
		return serial, "", err
	}
	state, err := c.State(ctx, ep)
	return ep, state, err
}

// adbLocalNets: this PC's own networks (not Tailscale, not loopback), for adbHome. A variable for tests.
var adbLocalNets = func() []netip.Prefix {
	addrs, _ := net.InterfaceAddrs()
	var out []netip.Prefix
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || IsTailscale(ip) {
			continue
		}
		ones, _ := n.Mask.Size()
		out = append(out, netip.PrefixFrom(ip, ones).Masked())
	}
	return out
}

// adbHomeWait: how long connecting over the home network may take before Tailscale is used instead.
var adbHomeWait = 3 * time.Second

// adbHome: when the phone is on this PC's own network, its Wi-Fi address with the port of serial, connected — adb
// straight over the home network is about twice as quick as through Tailscale (measured: 62 vs 123 ms a command,
// 43 vs 25 Mbit/s), which a phone's screen needs. "" when the phone isn't on it or doesn't answer there; serial
// stays the remembered endpoint either way.
func (s *Server) adbHome(ctx context.Context, d model.Device, c adb.Client, serial string) string {
	host, port, err := net.SplitHostPort(serial)
	if err != nil {
		return ""
	}
	if a, err := netip.ParseAddr(host); err != nil || !IsTailscale(a) || d.Network == nil {
		return "" // already on the home network (or an mDNS name)
	}
	lan, err := netip.ParseAddr(strings.TrimSpace(d.Network.LanIP))
	if err != nil || lan.Zone() != "" || IsTailscale(lan) || lan.IsLoopback() || lan.IsUnspecified() {
		return ""
	}
	lan = lan.Unmap()
	if !slices.ContainsFunc(adbLocalNets(), func(p netip.Prefix) bool { return p.Contains(lan) }) {
		return ""
	}
	n, _ := strconv.Atoi(port)
	ep, err := adb.Endpoint(lan.String(), n)
	if err != nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, adbHomeWait)
	defer cancel()
	if c.Connect(cctx, ep) != nil {
		return ""
	}
	if st, _ := c.State(cctx, ep); st != "device" {
		return ""
	}
	// Whatever answers adb at that address is listed as "device" (adb proves this PC to the phone, not the phone to
	// this PC), and the address is only what the phone last reported: an unpaired device on this network could hold
	// it now and would get the typed text, the dropped files and show its own screen. Only the phone reached through
	// Tailscale can hand back the value written there.
	if !c.SameDevice(cctx, serial, ep) {
		logf("mirror: %s: couldn't confirm the device at its Wi-Fi address is this phone; streaming over Tailscale", nameOrID(d))
		c.Disconnect(ctx, ep)
		return ""
	}
	return ep
}

// adbFindAndConnect looks for the phone's Wireless debugging port, connects to it and remembers it.
func (s *Server) adbFindAndConnect(ctx context.Context, d model.Device, c adb.Client, host string) (string, error) {
	fctx, cancel := context.WithTimeout(ctx, adbFindPort)
	port, err := adbFind(fctx, host)
	cancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = adb.ErrNoPort
		}
		return "", err
	}
	ep, err := adb.Endpoint(host, port)
	if err != nil {
		return "", err
	}
	if err := c.Connect(ctx, ep); err != nil {
		return "", err
	}
	logf("adb: found %s's Wireless debugging port", nameOrID(d))
	return ep, s.rememberAdb(d.ID, ep, c)
}

// rememberAdb saves ep as the phone's endpoint and disconnects the one it replaces.
func (s *Server) rememberAdb(id, ep string, c adb.Client) error {
	old := ""
	if _, err := s.cfg.Update(func(cf *config.Config) error {
		old = cf.Adb[id]
		if cf.Adb == nil {
			cf.Adb = map[string]string{}
		}
		cf.Adb[id] = ep
		return nil
	}); err != nil {
		return err
	}
	if old != "" && old != ep {
		go c.Disconnect(context.Background(), old)
	}
	return nil
}

func nameOrID(d model.Device) string {
	if d.Name != "" {
		return d.Name
	}
	return "The phone"
}

// postAdbPair: {"port":37099,"code":"123456"} → adb pair <host>:<port> <code>.
func (s *Server) postAdbPair(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	var in struct {
		Port int             `json:"port"`
		Code json.RawMessage `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	code := strings.Trim(string(bytes.TrimSpace(in.Code)), `"`)
	if !adb.ValidCode(code) {
		writeErr(w, http.StatusBadRequest, "the pairing code is the six digits on the phone")
		return
	}
	c, host, ready := s.adbReady(w, d)
	if !ready {
		return
	}
	ep, err := adb.Endpoint(host, in.Port)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := c.Pair(r.Context(), ep, code); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	logf("adb: paired with %s", nameOrID(d))
	ok(w)
}

// postAdbConnect: {"port":41237} → adb connect <host>:<port>; remembered on success. No port, or a port that refuses
// (Wireless debugging was turned off and on, so it moved): Orbit looks for the port itself. {"usb":true}: the one
// phone on a USB cable is remembered instead.
func (s *Server) postAdbConnect(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	var in struct {
		Port int  `json:"port"`
		USB  bool `json:"usb"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.USB {
		s.adbUseUSB(w, r, d)
		return
	}
	c, host, ready := s.adbReady(w, d)
	if !ready {
		return
	}
	var ep string
	var err error
	if in.Port != 0 {
		if ep, err = adb.Endpoint(host, in.Port); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		err = c.Connect(r.Context(), ep)
	}
	if in.Port == 0 || err != nil {
		found, ferr := s.adbFindAndConnect(r.Context(), d, c, host)
		if ferr != nil {
			if err == nil || errors.Is(ferr, adb.ErrNoPort) {
				err = ferr
			}
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		ep = found
	}
	state, _ := c.State(r.Context(), ep)
	if state == "unauthorized" {
		writeErr(w, http.StatusBadGateway, "the phone hasn't allowed this PC — pair it first (Pair device with pairing code)")
		return
	}
	if err := s.rememberAdb(d.ID, ep, c); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	logf("adb: connected to %s", nameOrID(d))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "serial": ep, "state": state})
}

// adbUseUSB remembers the phone on a USB cable (USB debugging on, this PC allowed) as d's: the most dependable link,
// no Wi-Fi in the way. Exactly one phone may be plugged in, so it can't be taken for another one.
func (s *Server) adbUseUSB(w http.ResponseWriter, r *http.Request, d model.Device) {
	c := s.adbClient()
	if c.Path == "" {
		writeErr(w, http.StatusConflict, "adb isn't on this PC — install Android platform-tools")
		return
	}
	list, err := c.Devices(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, "adb: "+err.Error())
		return
	}
	list = slices.DeleteFunc(list, func(x adb.Device) bool { return !x.USB || !adb.ValidSerial(x.Serial) })
	switch {
	case len(list) == 0:
		writeErr(w, http.StatusBadGateway, "No phone on a USB cable. Plug it in and turn on USB debugging (Developer options).")
		return
	case len(list) > 1:
		writeErr(w, http.StatusConflict, "More than one phone is plugged in. Unplug the others.")
		return
	case list[0].State == "unauthorized":
		writeErr(w, http.StatusBadGateway, "Allow USB debugging on the phone (it asks on its screen), then try again.")
		return
	case list[0].State != "device":
		writeErr(w, http.StatusBadGateway, "The phone on the USB cable isn't ready ("+list[0].State+"). Unplug it and plug it in again.")
		return
	}
	if err := s.rememberAdb(d.ID, list[0].Serial, c); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	logf("adb: using %s on USB", nameOrID(d))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "serial": list[0].Serial, "state": "device"})
}

// deleteDeviceSub serves DELETE /api/devices/manual/{id} and DELETE /api/devices/{id}/adb: net/http can't register
// both (neither pattern is more specific), so one pattern takes both. A manual device keeps the old meaning.
func (s *Server) deleteDeviceSub(w http.ResponseWriter, r *http.Request) {
	a, b := r.PathValue("a"), r.PathValue("b")
	switch {
	case a == "manual":
		r.SetPathValue("id", b)
		s.deleteManual(w, r)
	case b == "adb":
		r.SetPathValue("id", a)
		s.deleteAdb(w, r)
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// deleteAdb: end the mirror, disconnect and forget the endpoint.
func (s *Server) deleteAdb(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	s.stopMirror(d.ID)
	serial := s.cfg.Get().Adb[d.ID]
	if c := s.adbClient(); serial != "" && c.Path != "" {
		c.Disconnect(r.Context(), serial)
	}
	if serial != "" {
		if _, err := s.cfg.Update(func(cf *config.Config) error { delete(cf.Adb, d.ID); return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
			return
		}
	}
	ok(w)
}

// ---- input: POST …/mirror/input ----------------------------------------------------------------------------

// mirrorEvent is one input event of the viewer (PROTOCOL 24).
type mirrorEvent struct {
	T  string  `json:"t"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	DX float64 `json:"dx"`
	DY float64 `json:"dy"`
	K  string  `json:"k"`
	S  string  `json:"s"`
}

var mirrorKeys = map[string]bool{
	"back": true, "home": true, "recents": true, "power": true, "volume_up": true, "volume_down": true, "enter": true, "del": true,
	"tab": true, "esc": true, "left": true, "right": true, "up": true, "down": true, "menu": true, "notifications": true,
}

func unit(v float64) string {
	if math.IsNaN(v) {
		v = 0
	}
	return strconv.FormatFloat(min(max(v, 0), 1), 'f', 4, 64)
}

func notches(v float64) string {
	if math.IsNaN(v) {
		v = 0
	}
	return strconv.FormatFloat(min(max(v, -maxNotches), maxNotches), 'f', 2, 64)
}

// injectorLines turns events into the injector's lines (PROTOCOL 24), all or nothing.
func injectorLines(evs []mirrorEvent) ([]string, error) {
	if len(evs) > maxMirrorEvents {
		return nil, fmt.Errorf("at most %d events at a time", maxMirrorEvents)
	}
	out := make([]string, 0, len(evs))
	for i, e := range evs {
		switch e.T {
		case "down", "move", "up":
			out = append(out, e.T+" "+unit(e.X)+" "+unit(e.Y))
		case "scroll":
			if e.DX == 0 && e.DY == 0 {
				continue
			}
			out = append(out, "scroll "+unit(e.X)+" "+unit(e.Y)+" "+notches(e.DX)+" "+notches(e.DY))
		case "key":
			if !mirrorKeys[e.K] {
				return nil, fmt.Errorf("event %d: unknown key %q", i, e.K)
			}
			out = append(out, "key "+e.K)
		case "text":
			if len(e.S) > maxMirrorText {
				return nil, fmt.Errorf("event %d: text is at most 4 KB", i)
			}
			if e.S == "" {
				continue
			}
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			enc.Encode(e.S) // one line: newlines are escaped
			out = append(out, "text "+strings.TrimRight(b.String(), "\n"))
		case "rotate":
			out = append(out, "rotate")
		default:
			return nil, fmt.Errorf("event %d: unknown type %q", i, e.T)
		}
	}
	return out, nil
}

func (s *Server) mirrorInput(w http.ResponseWriter, r *http.Request) {
	m, found := s.mirrorTarget(w, r)
	if !found {
		return
	}
	var in struct {
		Events []mirrorEvent `json:"events"`
	}
	if !decode(w, r, &in) {
		return
	}
	lines, err := injectorLines(in.Events)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := m.send(lines); err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errNoInput) {
			code = http.StatusConflict
		}
		writeErr(w, code, strings.TrimPrefix(err.Error(), errNoInput.Error()+": "))
		return
	}
	ok(w)
}

// mirrorKeyFrame: POST …/mirror/key — the viewer dropped pictures (its decoder fell behind) and needs a key frame.
// Orbit's framed capture makes one at once; with screenrecord the next one comes with its own key frame interval.
func (s *Server) mirrorKeyFrame(w http.ResponseWriter, r *http.Request) {
	m, found := s.mirrorTarget(w, r)
	if !found {
		return
	}
	sent := m.framed.Load() && m.send([]string{"capture key"}) == nil
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": sent})
}

// ---- the injector --------------------------------------------------------------------------------------------

type injEvent struct {
	kind string // ready | size | screen | error | gone (no input: msg says why)
	w, h int
	rot  int
	on   bool // screen: the phone's screen shows something
	msg  string
}

// parseInjectorLine reads one line of the injector's stdout; ok=false for anything else (pong, noise).
func parseInjectorLine(l string) (injEvent, bool) {
	l = strings.TrimSpace(l)
	verb, rest, _ := strings.Cut(l, " ")
	switch verb {
	case "ready":
		return injEvent{kind: "ready"}, rest == ""
	case "size":
		f := strings.Fields(rest)
		if len(f) != 3 {
			return injEvent{}, false
		}
		w, e1 := strconv.Atoi(f[0])
		h, e2 := strconv.Atoi(f[1])
		rot, e3 := strconv.Atoi(f[2])
		if e1 != nil || e2 != nil || e3 != nil || w < 16 || h < 16 || w > 16384 || h > 16384 || rot < 0 || rot > 3 {
			return injEvent{}, false
		}
		return injEvent{kind: "size", w: w, h: h, rot: rot}, true
	case "screen":
		return injEvent{kind: "screen", on: rest == "on"}, rest == "on" || rest == "off"
	case "error":
		msg := strings.TrimSpace(rest)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return injEvent{kind: "error", msg: cleanTitle(msg)}, msg != ""
	}
	return injEvent{}, false
}

// injectorGone: why input stopped, from what the injector last said.
func injectorGone(lastErr, stderr string, readyOK bool) string {
	low := strings.ToLower(stderr + " " + lastErr)
	switch {
	case strings.Contains(low, "classnotfound") || strings.Contains(low, "could not find class") || strings.Contains(low, "could not find or load"):
		return "Orbithread on the phone is too old for input — update it (the screen still shows)"
	case lastErr != "" && !readyOK:
		return "input didn't start on the phone: " + lastErr
	case !readyOK:
		if l := firstText(stderr); l != "" {
			return "input didn't start on the phone: " + l
		}
		return "input didn't start on the phone"
	}
	return "the phone stopped taking input"
}

func firstText(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 200 {
				l = l[:200]
			}
			return cleanTitle(l)
		}
	}
	return ""
}

func (m *mirror) emit(e injEvent) {
	select {
	case m.events <- e:
	case <-m.ctx.Done():
	}
}

// runInjector starts the injector, hands its stdin to input and its events to the stream, until it exits or the
// mirror ends.
func (m *mirror) runInjector(c adb.Client) {
	defer m.wg.Done()
	gone := func(why string) {
		m.setInput(nil, why)
		m.emit(injEvent{kind: "gone", msg: why})
	}
	apk, err := m.apk, error(nil)
	if apk == "" {
		apk, err = c.PackagePath(m.ctx, m.serial)
	}
	if err != nil {
		if m.ctx.Err() != nil {
			return
		}
		if errors.Is(err, adb.ErrNotInstalled) {
			gone("Orbithread isn't on the phone, so this is view only — install it for touch and keys")
		} else {
			gone("input isn't available: " + err.Error())
		}
		return
	}
	cmd, err := c.Injector(m.ctx, m.serial, apk, int(m.injDisplay.Load()))
	if err != nil {
		gone("input isn't available: " + err.Error())
		return
	}
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	var stderr capBuf
	cmd.Stderr = &stderr
	if err := errors.Join(err1, err2); err != nil {
		gone("input isn't available: " + err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		gone("input isn't available: " + err.Error())
		return
	}
	m.setInput(stdin, "")
	lastErr, ready := "", false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 4096), 64<<10)
	for sc.Scan() {
		if isInjectorReply(sc.Text()) {
			m.reply(sc.Text())
			continue
		}
		e, ok := parseInjectorLine(sc.Text())
		if !ok {
			continue
		}
		switch e.kind {
		case "ready":
			ready = true
		case "error":
			lastErr = e.msg
			logf("mirror: phone input: %s", e.msg)
		}
		m.emit(e)
	}
	stdin.Close()
	io.Copy(io.Discard, stdout)
	cmd.Wait()
	if m.ctx.Err() == nil {
		gone(injectorGone(lastErr, stderr.String(), ready))
	}
}

// capBuf keeps the first 16 KB written.
type capBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (c *capBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := 16<<10 - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capBuf) String() string { c.mu.Lock(); defer c.mu.Unlock(); return c.b.String() }

// ---- the stream: GET …/mirror/stream ----------------------------------------------------------------------

// fitWithin scales w×h down to fit max on its long side, both even (screenrecord's --size).
func fitWithin(w, h, maxSide int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if long := max(w, h); long > maxSide {
		w, h = int(float64(w)*float64(maxSide)/float64(long)), int(float64(h)*float64(maxSide)/float64(long))
	}
	return max(2, w&^1), max(2, h&^1)
}

func intParam(v string, def, lo, hi int) int {
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return min(max(n, lo), hi)
}

// adbConnected: adb and the phone's connected serial (connected again when adb forgot it), else why not (409).
func (s *Server) adbConnected(ctx context.Context, d model.Device) (adb.Client, string, string) {
	serial := s.cfg.Get().Adb[d.ID]
	c := s.adbClient()
	switch {
	case c.Path == "":
		return c, "", "adb isn't on this PC — install Android platform-tools"
	case serial == "":
		return c, "", "not connected — set up Wireless debugging first"
	}
	state, err := c.State(ctx, serial)
	if err == nil && state == "" {
		serial, state, err = s.adbReconnect(ctx, d, c, serial)
	}
	if err != nil || state != "device" {
		msg := "not connected — check Wireless debugging on the phone"
		if state == "unauthorized" {
			msg = "the phone hasn't allowed this PC — pair it again"
		} else if errors.Is(err, adb.ErrNoPort) {
			msg = err.Error()
		} else if err != nil {
			msg = "adb: " + err.Error()
		}
		return c, "", msg
	}
	return c, serial, ""
}

func (s *Server) mirrorStream(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	if s.viaApp(d.ID) { // this PC controls the phone through the Orbit app, not adb (PROTOCOL 52.5, mirror_app.go)
		s.appMirrorStream(w, r, d)
		return
	}
	q := r.URL.Query()
	if q.Has("win") || q.Has("app") { // a phone app in a window of its own (mirror_window.go)
		s.windowStream(w, r, d)
		return
	}
	c, serial, why := s.adbConnected(r.Context(), d)
	if why != "" {
		writeErr(w, http.StatusConflict, why)
		return
	}
	if home := s.adbHome(r.Context(), d, c, serial); home != "" {
		logf("mirror: %s is on this network: streaming over Wi-Fi, not Tailscale", nameOrID(d))
		serial = home
	}
	m := s.startMirror(r.Context(), d.ID, serial)
	defer s.endMirror(m)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", videoType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	run := &mirrorRun{m: m, c: c, w: w, rc: rc, kbps: intParam(q.Get("kbps"), mirrorDefaultKbps, 500, 40000),
		maxSide: intParam(q.Get("max"), mirrorDefaultMax, 320, 4096), fps: intParam(q.Get("fps"), mirrorDefaultFPS, 10, 120),
		input: false, why: "starting", link: linkKind(serial)}
	logf("mirror: %s started", nameOrID(d))
	defer logf("mirror: %s ended", nameOrID(d))
	m.wg.Add(1)
	go m.runInjector(c)
	run.run(m.ctx)
}

// linkKind: how the PC reaches the phone, for the viewer's readout: wifi | tailscale | usb | local.
func linkKind(serial string) string {
	host, _, err := net.SplitHostPort(serial)
	if err != nil {
		if strings.Contains(serial, "._adb-tls-connect.") || strings.Contains(serial, "._adb._tcp") {
			return "wifi" // adb's own mDNS name: Wireless debugging on this network
		}
		if strings.HasPrefix(serial, "emulator-") {
			return "local"
		}
		return "usb"
	}
	a, err := netip.ParseAddr(host)
	switch {
	case err != nil:
		return "wifi"
	case a.IsLoopback():
		return "local"
	case IsTailscale(a.Unmap()):
		return "tailscale"
	}
	return "wifi"
}

// mirrorCapture: phones (by serial) whose screenrecord is broken, so streams record with Orbit's own capture from
// the APK path stored here. mirrorNoCapture: phones whose Orbit capture failed (an app too old, or it wouldn't
// start), so streams use screenrecord. Both last until the agent restarts.
var mirrorCapture, mirrorNoCapture sync.Map

// mirrorRun is one viewer's stream.
type mirrorRun struct {
	m       *mirror
	c       adb.Client
	w       io.Writer
	rc      *http.ResponseController
	kbps    int // what the viewer asked for: the most the bitrate goes to
	maxSide int
	fps     int
	link    string // linkKind of the serial in use

	sizeW, sizeH, rot int // the phone's screen from the injector (0 = not known)
	input             bool
	why               string // why there's no input
	screenOff         bool

	opts   adb.RecordOpts // what the running recorder was started with
	sps    []byte         // the SPS of the last config sent in this recorder run (nil = none yet)
	t0     time.Time
	wrote  time.Time
	secAt  time.Time
	frames int
	bytes  int

	// Orbit's framed capture (adb/framed.go)
	framed   bool // the running capture is framed
	framer   adb.Framer
	rate     mirrorRate
	lastPkt  time.Time      // the last packet from the phone
	stalled  bool           // the viewer was told the phone went quiet
	phone    map[string]any // the capture's last info packet
	wallOff  int64          // the phone's wall clock minus its monotonic clock, ms (from that packet; 0 = unknown)
	secQueue time.Duration  // the longest queueing delay this second
	secAbs   int64          // capture → arrival this second by the two wall clocks, ms (-1 = not known)
	rateSent int            // the capture's bitrate as far as this side knows

	pending *mirrorRec // started before the stream's first byte (an app window): record takes it
}

// mirrorRec is one run of the recorder on the phone, read into pieces.
type mirrorRec struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	pieces chan mirrorPiece
	stderr *capBuf
	early  []mirrorPiece // packets read before record took it over
}

// startRecorder starts the recorder with r.opts and reads its stdout.
func (r *mirrorRun) startRecorder(ctx context.Context) (*mirrorRec, error) {
	rctx, cancel := context.WithCancel(ctx)
	cmd, err := r.c.ScreenRecord(rctx, r.m.serial, r.opts)
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	rec := &mirrorRec{cmd: cmd, cancel: cancel, pieces: make(chan mirrorPiece, 16), stderr: &capBuf{}}
	cmd.Stderr = rec.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go readRecorder(rctx, stdout, r.opts.Framed, rec.pieces)
	return rec, nil
}

// stop ends the recorder and waits for it.
func (rec *mirrorRec) stop() {
	rec.cancel()
	for range rec.pieces {
	}
	if rec.cmd != nil { // nil: the phone's own upload through the Orbit app (control.go)
		rec.cmd.Wait()
	}
}

type recEnd int

const (
	recGone    recEnd = iota // the viewer left
	recRestart               // start the recorder again now (size change, broken stream)
	recExited                // the recorder exited by itself
	recStalled               // a framed capture went quiet: the connection is gone
)

func (r *mirrorRun) write(typ, flags byte, parts ...[]byte) bool {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	r.rc.SetWriteDeadline(time.Now().Add(frameWrite))
	if _, err := r.w.Write(recHeader(typ, flags, n)); err != nil {
		return false
	}
	for _, p := range parts {
		if _, err := r.w.Write(p); err != nil {
			return false
		}
	}
	if r.rc.Flush() != nil {
		return false
	}
	r.wrote, r.bytes = time.Now(), r.bytes+n+8
	return true
}

func (r *mirrorRun) info(v map[string]any) bool {
	b, _ := json.Marshal(v)
	return r.write(recInfo, 0, b)
}

// event handles one injector event; false when the viewer is gone, restart when the recorder must follow a new size
// (a framed capture given a largest side follows rotation by itself).
func (r *mirrorRun) event(e injEvent) (alive, restart bool) {
	switch e.kind {
	case "ready":
		r.input, r.why = true, ""
		return r.info(map[string]any{"input": true}), false
	case "size":
		changed := e.w != r.sizeW || e.h != r.sizeH
		r.sizeW, r.sizeH, r.rot = e.w, e.h, e.rot
		if !changed || r.opts.MaxSide > 0 {
			return true, false
		}
		w, h := fitWithin(e.w, e.h, r.maxSide)
		return true, w != r.opts.W || h != r.opts.H
	case "screen":
		if r.screenOff == !e.on {
			return true, false
		}
		r.screenOff = !e.on
		return r.info(map[string]any{"screen": map[bool]string{true: "on", false: "off"}[e.on]}), false
	case "error":
		return r.info(map[string]any{"error": e.msg}), false
	case "gone":
		r.input, r.why = false, e.msg
		return r.info(map[string]any{"input": false, "why": e.msg}), false
	}
	return true, false
}

// tick: keep-alive, the once-a-second info record and, with a framed capture, the bitrate and a quiet phone; false
// when the viewer is gone, stalled when the phone has been quiet so long the connection must be gone.
func (r *mirrorRun) tick(now time.Time) (alive, stalled bool) {
	if r.framed {
		r.rate.tick(now)
		if r.input && !mirrorFixedRate && r.rate.kbps != r.rateSent { // through the injector, which passes it on to the capture
			r.rateSent = r.rate.kbps
			go r.m.send([]string{"capture kbps " + strconv.Itoa(r.rateSent)})
		}
		switch quiet := now.Sub(r.lastPkt); {
		case quiet >= mirrorStallDead:
			return true, true
		case quiet >= mirrorStallInfo && !r.stalled:
			r.stalled = true
			if !r.info(map[string]any{"stall": true}) {
				return false, false
			}
		}
	}
	if el := now.Sub(r.secAt); el >= time.Second {
		v := map[string]any{"fps": int(math.Round(float64(r.frames) / el.Seconds())), "kbps": int(float64(r.bytes) * 8 / 1000 / el.Seconds()),
			"input": r.input, "link": r.link, "mode": "screenrecord"}
		if r.opts.APK != "" {
			v["mode"] = "capture"
		}
		if !r.input && r.why != "" {
			v["why"] = r.why
		}
		if r.m.win != "" {
			v["win"], v["display"] = r.m.win, r.m.window().display
		}
		if r.framed {
			v["mode"], v["rate"], v["queue"] = "framed", r.rate.kbps, r.secQueue.Milliseconds()
			if r.secAbs >= 0 {
				v["e2e"] = r.secAbs
			}
			if r.phone != nil {
				v["phone"] = r.phone
			}
		}
		r.frames, r.bytes, r.secAt, r.secQueue, r.secAbs = 0, 0, now, 0, -1
		if !r.info(v) {
			return false, false
		}
	}
	if now.Sub(r.wrote) >= videoKeep {
		return r.write(recKeep, 0), false
	}
	return true, false
}

// wait passes d while handling injector events and keep-alives; false when the viewer is gone.
func (r *mirrorRun) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	tk := time.NewTicker(mirrorTick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		case e := <-r.m.events:
			if alive, _ := r.event(e); !alive {
				return false
			}
		case now := <-tk.C:
			if alive, _ := r.tick(now); !alive {
				return false
			}
		}
	}
}

// waitSize waits a little for the injector's first size (or its failure), so the recorder starts fitted.
func (r *mirrorRun) waitSize(ctx context.Context) bool {
	t := time.NewTimer(mirrorSizeWait)
	defer t.Stop()
	for r.sizeW == 0 {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		case e := <-r.m.events:
			if alive, _ := r.event(e); !alive {
				return false
			}
			if e.kind == "gone" {
				return true
			}
		}
	}
	return true
}

// captureAPK: the Orbit app on the phone to record with, or "" for screenrecord. Orbit's own capture is preferred
// when the app is there (framed: the bitrate follows the link, it follows rotation without a restart); screenrecord
// when the app is missing or its capture failed on this phone before.
func (r *mirrorRun) captureAPK(ctx context.Context) string {
	if v, ok := mirrorCapture.Load(r.m.serial); ok {
		return v.(string)
	}
	if _, ok := mirrorNoCapture.Load(r.m.serial); ok {
		return ""
	}
	p, err := r.c.PackagePath(ctx, r.m.serial)
	if err != nil {
		return ""
	}
	return p
}

func (r *mirrorRun) run(ctx context.Context) {
	now := time.Now()
	r.t0, r.wrote, r.secAt, r.secAbs = now, now, now, -1
	r.rate = newMirrorRate(r.kbps, now)
	r.c.StopRecorder(ctx, r.m.serial) // one left over from a cut stream holds the phone's encoder
	if !r.waitSize(ctx) {
		return
	}
	timeLimit, noSize, fails, lost := true, false, 0, 0
	apk := r.captureAPK(ctx)
	_, recorderBroken := mirrorCapture.Load(r.m.serial)
	for ctx.Err() == nil {
		r.opts = adb.RecordOpts{Kbps: r.rate.kbps, TimeLimit: timeLimit, APK: apk}
		if !noSize {
			side := r.maxSide
			if apk != "" { // phone encoders fall behind on bigger pictures: delay piles up (150 ms+ at 1920 on a Realme)
				side = min(side, mirrorCaptureMax)
				r.opts.Framed, r.opts.MaxSide, r.opts.FPS, r.opts.Fixed = true, side, r.fps, mirrorFixedRate
			}
			r.opts.W, r.opts.H = fitWithin(r.sizeW, r.sizeH, side)
		}
		start := time.Now()
		end, frames, out := r.record(ctx)
		switch {
		case end == recGone:
			return
		case end == recStalled: // nothing from the phone for seconds: the Wi-Fi or adb's connection dropped
			if lost++; lost > mirrorLostTries {
				r.fatal("Lost the connection to the phone. Check that it’s on Wi-Fi and Wireless debugging is still on, then reconnect.", "no data")
				return
			}
			logf("mirror: the phone stopped sending, reconnecting")
			r.info(map[string]any{"error": "Reconnecting to the phone…"})
			if !r.reconnect(ctx, true) {
				return
			}
			continue
		case end == recRestart || frames > 0:
			fails, lost = 0, 0
			continue
		case adb.Lost(out): // the connection dropped (adb's server restarted, Wi-Fi blinked): connect again
			if lost++; lost > mirrorLostTries {
				r.fatal("Lost the connection to the phone. Check that Wireless debugging is still on, then reconnect.", out)
				return
			}
			logf("mirror: the connection to the phone dropped (%s), reconnecting", firstText(out))
			r.info(map[string]any{"error": "Reconnecting to the phone…"})
			if !r.reconnect(ctx, false) {
				return
			}
			continue
		case apk == "" && adb.NoRecorder(out): // the phone's screenrecord is broken or missing: use Orbit's own capture
			r.c.StopRecorder(ctx, r.m.serial)
			p, err := r.c.PackagePath(ctx, r.m.serial)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				r.fatal("The phone’s screen recorder doesn’t work. Install Orbithread on the phone so it can record the screen itself, then reconnect.", out+" / "+err.Error())
				return
			}
			logf("mirror: the phone's screenrecord doesn't work (%s), using Orbithread's own capture", firstText(out))
			apk, recorderBroken = p, true
			mirrorCapture.Store(r.m.serial, p)
			mirrorNoCapture.Delete(r.m.serial)
			fails = 0
			continue
		case apk != "" && adb.CaptureMissing(out): // the phone's Orbit app predates the capture
			if recorderBroken {
				mirrorCapture.Delete(r.m.serial)
				r.fatal("Update Orbithread on the phone. This phone’s screen recorder doesn’t work, and the newer Orbithread records the screen itself.", out)
				return
			}
			logf("mirror: the Orbithread app on the phone has no capture, using screenrecord")
			apk = ""
			mirrorNoCapture.Store(r.m.serial, true)
			continue
		case adb.Crashed(out): // the recorder crashed on the phone: clear any left over and try again (counts)
			r.c.StopRecorder(ctx, r.m.serial)
		case apk == "" && time.Since(start) < mirrorQuickExit && timeLimit: // older Androids: --time-limit must be 1–180
			timeLimit = false
			continue
		case time.Since(start) < mirrorQuickExit && !noSize && r.opts.W > 0:
			noSize = true
			continue
		}
		if fails++; fails >= 3 {
			if apk != "" && !recorderBroken { // Orbit's capture won't run here: screenrecord instead
				logf("mirror: Orbithread's capture didn't start (%s), using screenrecord", firstText(out))
				apk, fails, noSize = "", 0, false
				mirrorNoCapture.Store(r.m.serial, true)
				continue
			}
			msg := "The phone’s screen recorder didn’t start."
			if apk != "" {
				msg = "Orbithread couldn’t record the phone’s screen. Unlock the phone, then reconnect."
			} else if adb.Crashed(out) {
				msg = "The phone’s screen recorder keeps crashing. Unlock the phone, close other screen recorders, then reconnect."
			}
			r.fatal(msg, out)
			return
		}
		if !r.wait(ctx, mirrorRetryWait) {
			return
		}
	}
}

// fatal ends the stream with msg (the viewer shows it with Reconnect); adb's own words go to the log.
func (r *mirrorRun) fatal(msg, out string) {
	if l := firstText(out); l != "" {
		logf("mirror: %s (%s)", msg, l)
	} else {
		logf("mirror: %s", msg)
	}
	r.info(map[string]any{"error": msg, "fatal": true})
}

// reconnect waits a moment, connects to the phone again and restarts input if it went with the connection; false
// when the viewer left. stale: adb still lists a connection that carries nothing — drop it first (an endpoint only;
// a USB cable or an mDNS name can't be connected again by address).
func (r *mirrorRun) reconnect(ctx context.Context, stale bool) bool {
	if stale && linkKind(r.m.serial) != "usb" && strings.Contains(r.m.serial, ":") {
		r.c.Disconnect(ctx, r.m.serial)
	}
	if !r.wait(ctx, mirrorRetryWait) {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, mirrorReconnect)
	err := r.c.Connect(cctx, r.m.serial)
	cancel()
	if err != nil {
		logf("mirror: reconnecting: %v", err)
		return ctx.Err() == nil
	}
	r.rate.base = offsetMin{} // a new connection may take another path: its empty-link delay is measured again
	// an app window: its capture starts again on a new display, and input follows it there
	if r.m.win != "" {
		r.c.StopWindow(ctx, r.m.serial, r.m.win)
		return ctx.Err() == nil
	}
	r.c.StopRecorder(ctx, r.m.serial)
	for t := time.Now(); !r.m.inputIdle() && time.Since(t) < 3*time.Second; { // the old injector goes with the old connection
		if !r.wait(ctx, 100*time.Millisecond) {
			return false
		}
	}
	if r.m.inputIdle() {
		r.m.wg.Add(1)
		go r.m.runInjector(r.c)
	}
	return ctx.Err() == nil
}

// mirrorPiece is what the recorder's reader passes on: raw bytes (screenrecord, an older capture, error text) or a
// framed capture's packet.
type mirrorPiece struct {
	raw []byte
	pkt *adb.Packet
}

// readRecorder reads the recorder's stdout into pieces until it ends.
func readRecorder(ctx context.Context, stdout io.Reader, framed bool, out chan<- mirrorPiece) {
	defer close(out)
	put := func(p mirrorPiece) bool {
		select {
		case out <- p:
			return true
		case <-ctx.Done():
			return false
		}
	}
	br := bufio.NewReaderSize(stdout, 256<<10)
	if framed && adb.IsFramed(br) {
		for {
			p, err := adb.ReadPacket(br)
			if err != nil {
				if rest, _ := io.ReadAll(io.LimitReader(br, 2048)); len(rest) > 0 { // what the capture said when it stopped
					put(mirrorPiece{raw: rest})
				}
				return
			}
			if !put(mirrorPiece{pkt: &p}) {
				return
			}
		}
	}
	for {
		b := make([]byte, 64<<10)
		n, err := br.Read(b)
		if n > 0 && !put(mirrorPiece{raw: b[:n]}) {
			return
		}
		if err != nil {
			return
		}
	}
}

// record runs the recorder once and streams what it sends: a config (from the SPS) before the first key frame,
// then frames. It returns how it ended, the pictures sent and (when none) the start of its output.
func (r *mirrorRun) record(ctx context.Context) (end recEnd, frames int, head string) {
	rec := r.pending
	r.pending = nil
	if rec == nil {
		var err error
		if rec, err = r.startRecorder(ctx); err != nil {
			return recExited, 0, err.Error()
		}
	}
	pieces := rec.pieces
	defer func() {
		rec.stop()
		r.m.framed.Store(false)
		if frames == 0 {
			head += rec.stderr.String()
		}
	}()
	var sp adb.Splitter
	var raw []byte // the first bytes, for the message when nothing decodable came
	r.sps, r.framed, r.framer, r.phone, r.stalled = nil, false, adb.Framer{}, nil, false
	r.lastPkt = time.Now()
	for _, p := range rec.early {
		if !r.packet(*p.pkt, &frames) {
			return recGone, frames, ""
		}
	}
	idle := time.NewTimer(time.Hour)
	defer idle.Stop()
	tk := time.NewTicker(mirrorTick)
	defer tk.Stop()
	send := func(aus []adb.AU) bool {
		for _, au := range aus {
			sent, ok := r.frame(au)
			if !ok {
				return false
			}
			if sent {
				frames++
			}
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return recGone, frames, ""
		case p, ok := <-pieces:
			if !ok {
				if !send(sp.Flush()) {
					return recGone, frames, ""
				}
				return recExited, frames, string(raw)
			}
			if p.pkt != nil {
				if !r.packet(*p.pkt, &frames) {
					return recGone, frames, ""
				}
				continue
			}
			if len(raw) < 2048 {
				raw = append(raw, p.raw[:min(len(p.raw), 2048-len(raw))]...)
			}
			if r.framed { // the capture's last words after its packets: kept for the message
				continue
			}
			aus, broken := sp.Write(p.raw)
			if !send(aus) {
				return recGone, frames, ""
			}
			if broken { // a picture went out cut short: start over with a key frame
				logf("mirror: H.264 stream out of step, restarting the recorder")
				return recRestart, frames, ""
			}
			idle.Reset(mirrorFlushAfter)
		case <-idle.C:
			if !send(sp.Flush()) {
				return recGone, frames, ""
			}
		case e := <-r.m.events:
			alive, restart := r.event(e)
			if !alive {
				return recGone, frames, ""
			}
			if restart {
				return recRestart, frames, ""
			}
		case now := <-tk.C:
			alive, stalled := r.tick(now)
			if !alive {
				return recGone, frames, ""
			}
			if stalled {
				return recStalled, frames, ""
			}
		}
	}
}

// packet handles one packet of a framed capture; false when the viewer is gone.
func (r *mirrorRun) packet(p adb.Packet, frames *int) bool {
	now := time.Now()
	if !r.framed {
		r.framed = true
		r.m.framed.Store(true)
		r.rateSent = r.opts.Kbps // a new capture starts at what it was given
	}
	r.lastPkt = now
	if r.stalled {
		r.stalled = false
		if !r.info(map[string]any{"stall": false}) {
			return false
		}
	}
	switch p.Type {
	case adb.PktConfig:
		r.framer.Config(p.Data)
	case adb.PktFrame, adb.PktKey:
		r.rate.frame(p.TimeUs, p.DelayMs, now, len(p.Data)+16)
		r.secQueue = max(r.secQueue, r.rate.queue)
		if r.wallOff != 0 {
			if abs := now.UnixMilli() - (p.TimeUs/1000 + r.wallOff); abs >= 0 && abs < 10000 && abs > r.secAbs {
				r.secAbs = abs
			}
		}
		sent, ok := r.frame(r.framer.AU(p))
		if !ok {
			return false
		}
		if sent {
			*frames++
		}
	case adb.PktInfo:
		var v map[string]any
		if json.Unmarshal(p.Data, &v) == nil {
			wall, ok1 := v["wall"].(float64)
			mono, ok2 := v["mono"].(float64)
			if ok1 && ok2 {
				r.wallOff = int64(wall) - int64(mono)/1000
			}
			delete(v, "wall")
			delete(v, "mono")
			if r.m.win != "" {
				return r.windowInfo(v)
			}
			r.phone = v
		}
	}
	return true
}

type mirrorConfig struct {
	Codec   string   `json:"codec"`
	W       int      `json:"w"`
	H       int      `json:"h"`
	FPS     int      `json:"fps"`
	Kbps    int      `json:"kbps"`
	Encoder string   `json:"encoder"`
	HW      bool     `json:"hw"`
	Target  struct{} `json:"target"`
	Rot     int      `json:"rot"`
}

// frame sends one access unit (a config first when its SPS is new); sent=false when it was held back (nothing to
// decode it with yet), ok=false when the viewer is gone.
func (r *mirrorRun) frame(au adb.AU) (sent, ok bool) {
	if au.SPS == nil {
		return false, true
	}
	if r.sps == nil || !bytes.Equal(au.SPS, r.sps) {
		if !au.Key {
			return false, true // wait for the key frame that goes with it
		}
		w, h, err := adb.SPSSize(au.SPS)
		if err != nil {
			return false, true
		}
		codec := platform.AVCCodec(au.Data)
		if codec == "" {
			codec = fmt.Sprintf("avc1.%02X%02X%02X", au.SPS[1], au.SPS[2], au.SPS[3])
		}
		enc, fps := "Android screenrecord", 60
		if r.opts.APK != "" {
			enc, fps = "Orbithread capture", r.fps
		}
		b, _ := json.Marshal(mirrorConfig{Codec: codec, W: w, H: h, FPS: fps, Kbps: r.opts.Kbps, Encoder: enc, HW: true, Rot: r.rot})
		if !r.write(recConfig, 0, b) {
			return false, false
		}
		r.sps = au.SPS
	}
	var ms [4]byte
	binary.BigEndian.PutUint32(ms[:], uint32(time.Since(r.t0).Milliseconds()))
	flags := byte(0)
	if au.Key {
		flags = 1
	}
	if !r.write(recFrame, flags, ms[:], au.Data) {
		return false, false
	}
	r.frames++
	return true, true
}
