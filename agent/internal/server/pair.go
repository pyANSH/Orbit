// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// Pairing and paired devices (PROTOCOL 19.2, 19.7).

const (
	codeTTL      = 5 * time.Minute
	codeTries    = 5  // wrong codes from one source address before the code stops working for it
	codeTriesAll = 20 // wrong codes from everyone before the code is burned (8 base32 chars: no brute force)
	pairPerMin   = 5  // POST /api/pair per IP and minute
	pairTimeout  = 8 * time.Second
	maxTokenLen  = 128
	minTokenLen  = 32
	maxDeviceLen = 64
)

// pairCode is the one active pairing code (a new one replaces it).
type pairCode struct {
	code  string
	exp   time.Time
	tries int            // wrong codes, all sources
	by    map[string]int // wrong codes per source address
}

// pairKinds are the kinds a device may pair as.
var pairKinds = []string{"phone", "tablet", "watch", "pc", "laptop", "server"}

var (
	errTooMany    = errors.New("too many paired devices")
	errNotPaired  = errors.New("not paired with this agent")
	errBadPairing = errors.New("bad pairing answer")
)

// PairURI builds orbit://pair?v=3&id=…&name=…&host=…&port=…&code=… (PROTOCOL 19.2) plus, when those transports
// are on, &lan=<ip>[,<ip>]&lport=…&pin=… and &bt=<address> (PROTOCOL 20.3).
func PairURI(id, name, host string, port int, code string, conn *model.Connect) string {
	esc := func(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }
	u := fmt.Sprintf("orbit://pair?v=3&id=%s&name=%s&host=%s&port=%d&code=%s", esc(id), esc(name), esc(host), port,
		esc(code))
	if conn != nil && conn.LAN != nil && len(conn.LAN.IPs) > 0 {
		u += fmt.Sprintf("&lan=%s&lport=%d&pin=%s", esc(strings.Join(conn.LAN.IPs, ",")), conn.LAN.Port, esc(conn.LAN.Pin))
	}
	if conn != nil && conn.BT != nil && conn.BT.Addr != "" {
		u += "&bt=" + esc(conn.BT.Addr)
	}
	return u
}

// ---- codes ---------------------------------------------------------------------------------------------

// postPairCode: POST /api/pair/code (local) → a fresh one-time code and its QR.
func (s *Server) postPairCode(w http.ResponseWriter, r *http.Request) {
	ip, dns := s.reg.TailscaleSelf()
	conn := s.connectInfo()
	// Orbit listens only on the addresses Tailscale itself reports (tailscaleIPs). When it can't read Tailscale,
	// TailscaleSelf still finds the address on the network card: a code for that address would never connect.
	a, _ := netip.ParseAddr(ip)
	unread := ip != "" && !s.opt.Demo && !slices.Contains(s.tailscaleIPs(), a)
	if unread {
		ip, dns = "", ""
	}
	if ip == "" && (conn == nil || conn.LAN == nil) {
		// home-network words first (5.1): the dashboard shows the button that marks this network as home
		msg := "Connect this PC to your home Wi-Fi first, and say yes when Orbithread asks if it's your home network. Or use Tailscale to pair from anywhere."
		if unread {
			msg = "Connect this PC to your home Wi-Fi first, and say yes when Orbithread asks if it's your home network. (Orbithread can't read Tailscale on this PC right now.)"
		}
		writeErr(w, http.StatusServiceUnavailable, msg)
		return
	}
	code, exp := s.newPairCode()
	cfg := s.cfg.Get()
	uri := PairURI(cfg.ID, cfg.Name, ip, s.opt.Port, code, conn)
	png, err := qrcode.Encode(uri, qrcode.Medium, 320)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"code": code, "display": code[:4] + "-" + code[4:], "uri": uri,
		"qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), "expiresAt": exp.UTC(),
		"host": ip, "dns": dns, "port": s.opt.Port}
	if conn != nil && conn.LAN != nil && len(conn.LAN.Pin) == pinLen {
		out["lanCode"] = lanCode(code, conn.LAN.Pin) // typed on another PC on the home network (PROTOCOL 20.1b)
	}
	writeJSON(w, http.StatusOK, out)
}

// newPairCode makes the one active pairing code (5 minutes), replacing any other.
func (s *Server) newPairCode() (string, time.Time) {
	code, exp := auth.NewCode(), s.opt.Now().Add(codeTTL)
	s.authMu.Lock()
	s.code = &pairCode{code: code, exp: exp, by: map[string]int{}}
	s.authMu.Unlock()
	return code, exp
}

// deletePairCode: DELETE /api/pair/code (local) — the dialog was closed.
func (s *Server) deletePairCode(w http.ResponseWriter, r *http.Request) {
	s.authMu.Lock()
	s.code = nil
	s.authMu.Unlock()
	ok(w)
}

// useCode consumes the active code if typed matches it. Wrong guesses count per source address (src): after
// codeTries that source can't use the code any more, so one device on the network can't burn the code the user
// is about to type on the phone; codeTriesAll wrong guesses in total burn it.
func (s *Server) useCode(typed, src string) bool {
	typed = auth.NormalizeCode(typed)
	now := s.opt.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	c := s.code
	if c == nil || now.After(c.exp) {
		s.code = nil
		return false
	}
	if c.by[src] >= codeTries {
		return false
	}
	if len(typed) == auth.CodeLen && subtle.ConstantTimeCompare([]byte(typed), []byte(c.code)) == 1 {
		s.code = nil // single use
		return true
	}
	if c.by == nil {
		c.by = map[string]int{}
	}
	c.by[src]++
	if c.tries++; c.tries >= codeTriesAll {
		s.code = nil
	}
	return false
}

// ---- POST /api/pair (the other device) -----------------------------------------------------------------

type pairRequest struct {
	Code  string `json:"code"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	OS    string `json:"os"`
	Token string `json:"token,omitempty"` // PCs: the token we use towards them (mutual pairing)
	Port  int    `json:"port,omitempty"`  // PCs: their API port
}

type pairResponse struct {
	Token     string `json:"token"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	AgentKind string `json:"agentKind,omitempty"` // pc | laptop | server (older agents: none, taken for a PC)
}

func validToken(t string) bool {
	if len(t) < minTokenLen || len(t) > maxTokenLen {
		return false
	}
	for _, r := range t {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// postPair: POST /api/pair {"code","id","name","kind","os","token"?,"port"?} — no token, but the WhoIs gate
// has run; 5 attempts per minute and IP.
func (s *Server) postPair(w http.ResponseWriter, r *http.Request) {
	ip, _ := remoteIP(r)
	// fail answers a refused pairing and logs why: the phone only shows its own wording of the error, so without
	// this line nothing on the PC says what went wrong.
	fail := func(code int, msg string) {
		logf("pairing from %s refused (%d): %s", ip, code, msg)
		writeErr(w, code, msg)
	}
	idn, lan := identityOf(r), viaOf(r) == viaLAN
	switch {
	case viaOf(r) == viaBT:
		fail(http.StatusForbidden, "pair over Tailscale or the home network, then Bluetooth works too")
		return
	case (ip.IsLoopback() && !lan) || (idn == nil && !lan) || s.opt.Demo:
		fail(http.StatusForbidden, "pair from the other device")
		return
	}
	now := s.opt.Now()
	if !s.pairHits.Allow(ip.String(), pairPerMin, now) {
		fail(http.StatusTooManyRequests, "too many pairing attempts — try again in a minute")
		return
	}
	var in pairRequest
	if !decode(w, r, &in) {
		return
	}
	in.ID, in.Name, in.OS = strings.TrimSpace(in.ID), platform.CleanDisplay(in.Name, maxDeviceLen), strings.TrimSpace(in.OS)
	in.Kind = cmp.Or(strings.TrimSpace(in.Kind), "phone")
	cfg := s.cfg.Get()
	switch {
	case !validDeviceID(in.ID) || in.ID == cfg.ID:
		fail(http.StatusBadRequest, "pairing needs a valid device id")
		return
	case s.idTaken(cfg, in.ID, in.Kind, idn):
		fail(http.StatusConflict, "another device already uses this id — remove it in Orbithread on the PC first")
		return
	case !validName(in.Name):
		fail(http.StatusBadRequest, "name must be 1–64 characters")
		return
	case !slices.Contains(pairKinds, in.Kind):
		fail(http.StatusBadRequest, "unknown kind")
		return
	case len(in.OS) > 64:
		fail(http.StatusBadRequest, "os is too long")
		return
	case in.Token != "" && (!auth.IsPC(in.Kind) || !validToken(in.Token)):
		fail(http.StatusBadRequest, "only PCs send a token, 32–128 base64url characters")
		return
	case in.Port < 0 || in.Port > 65535:
		fail(http.StatusBadRequest, "invalid port")
		return
	case lan && auth.IsPC(in.Kind) && (tlsPeerPin(r) == "" || in.Token == "" || !s.inTrustedSubnet(ip)):
		// Over the home network a PC pairs with its own certificate, which this PC pins (PROTOCOL 20.1b); older
		// versions send none.
		fail(http.StatusForbidden, "update Orbithread on that PC: PCs pair over the home network with their own key")
		return
	}
	// The code of the pairing dialog is also the one typed on another PC, so it takes every kind.
	if !s.useCode(in.Code, ip.String()) {
		s.opt.Sleep(failDelay)
		fail(http.StatusUnauthorized, "wrong or expired code — make a new one on the PC")
		return
	}
	tok := auth.NewToken()
	dev := config.Device{ID: in.ID, Name: in.Name, Kind: in.Kind, OS: in.OS,
		TokenHash: auth.HashToken(tok), Perms: auth.DefaultPerms(in.Kind), PairedAt: now.UTC()}
	if idn != nil { // over Tailscale; a home network pairing gets its node on its first Tailscale request
		dev.NodeID, dev.Host = idn.NodeID, ip.String()
	}
	if auth.IsPC(in.Kind) {
		dev.Port = cmp.Or(in.Port, model.DefaultPort)
		if lan {
			dev.Pin = tlsPeerPin(r)
		}
		if in.Token != "" {
			enc, err := s.protect(in.Token)
			if err != nil {
				fail(http.StatusInternalServerError, "couldn't store the pairing: "+err.Error())
				return
			}
			dev.OutToken = enc
		}
	}
	if err := s.storeDevice(dev); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errTooMany) {
			code = http.StatusConflict
		}
		fail(code, err.Error()+" — remove one in Orbithread on the PC first")
		return
	}
	logf("paired %s (%s)", dev.Name, dev.Kind)
	note := platform.Note{Security: true, Device: dev.Name, Title: "Paired", Text: "It can now use this PC. Change what it may do in Orbithread.",
		Silent: true}
	if auth.IsPC(dev.Kind) {
		// A PC gets more than a phone (it may pass on other devices' messages), and the same code pairs both: say
		// so, with sound, so a device that came in as a PC with a code meant for a phone doesn't go unnoticed.
		note.Title, note.Silent = "Paired as a PC", false
		note.Text = "It can now use this PC and pass on messages from your other devices. Not you? Remove it in Orbithread."
	}
	s.notify(note)
	if dev.Agent() && s.reg != nil {
		go s.reg.RefreshNow(context.Background())
	}
	writeJSON(w, http.StatusOK, pairResponse{Token: tok, AgentID: cfg.ID, AgentName: cfg.Name, AgentKind: cfg.Kind})
}

// validDeviceID: a device id is [A-Za-z0-9_-]{1,64} (PROTOCOL 19.2): Android "android-<hex>", agents 16 hex
// digits. Names JavaScript objects treat specially are refused (the dashboard keys maps by id).
func validDeviceID(id string) bool {
	if id == "" || len(id) > maxDeviceLen || id == "__proto__" || id == "constructor" || id == "prototype" {
		return false
	}
	for _, r := range id {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// idTaken: a new pairing may only replace the record with its id when it is the same kind of device (phone vs
// PC) and, once that record is pinned to a Tailscale node, comes from that node; a phone can't take over a PC's
// id (its messages would be attributed to that PC) or another device's. An unpaired device this PC knows of
// (an agent on the tailnet) with that id but the other kind is refused too.
func (s *Server) idTaken(cfg config.Config, id, kind string, idn *auth.Identity) bool {
	if d, ok := cfg.Device(id); ok {
		if d.Agent() != auth.IsPC(kind) {
			return true
		}
		if d.NodeID != "" && (idn == nil || idn.NodeID != d.NodeID) {
			return true
		}
	}
	if s.reg != nil {
		if d, ok := s.reg.Device(id); ok && d.Kind != "" && auth.IsPC(d.Kind) != auth.IsPC(kind) {
			return true
		}
	}
	return false
}

// storeDevice adds or replaces a record: the same id, or another id on the same Tailscale node (a reinstalled
// app), is replaced; at most config.MaxDevices.
func (s *Server) storeDevice(dev config.Device) error {
	var gone []config.Device
	_, err := s.cfg.Update(func(c *config.Config) error {
		gone = nil
		keep := c.Devices[:0:0]
		for _, d := range c.Devices {
			if d.ID == dev.ID || (dev.NodeID != "" && d.NodeID == dev.NodeID) {
				gone = append(gone, d)
				continue
			}
			keep = append(keep, d)
		}
		if len(keep) >= config.MaxDevices {
			return errTooMany
		}
		c.Devices = append(keep, dev)
		return nil
	})
	if err != nil {
		return err
	}
	for _, d := range gone {
		if d.ID != dev.ID {
			s.forgetDevice(d)
		}
	}
	s.dropOutToken(dev.ID)
	return nil
}

// forgetDevice drops what this agent kept for a device that is no longer paired.
func (s *Server) forgetDevice(d config.Device) {
	s.dropOutToken(d.ID)
	if d.Agent() {
		return
	}
	if s.reg != nil {
		s.reg.RemoveReport(d.ID)
	}
	s.inbox.drop(d.ID)
	s.sms.drop(d.ID)
	s.cts.drop(d.ID)
}

// ---- outgoing tokens (DPAPI) ---------------------------------------------------------------------------

func (s *Server) protect(tok string) (string, error) {
	enc, err := platform.ProtectSecret([]byte(tok))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(enc), nil
}

func (s *Server) unprotect(stored string) (string, bool) {
	s.authMu.Lock()
	tok, ok := s.outTok[stored]
	s.authMu.Unlock()
	if ok {
		return tok, true
	}
	raw, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", false
	}
	plain, err := platform.UnprotectSecret(raw)
	if err != nil || !validToken(string(plain)) {
		logf("pairing: a stored token can't be decrypted (another Windows user?)")
		return "", false
	}
	s.authMu.Lock()
	if s.outTok == nil || len(s.outTok) > 2*config.MaxDevices {
		s.outTok = map[string]string{}
	}
	s.outTok[stored] = string(plain)
	s.authMu.Unlock()
	return string(plain), true
}

func (s *Server) dropOutToken(id string) {
	d, ok := s.cfg.Get().Device(id)
	s.authMu.Lock()
	if ok {
		delete(s.outTok, d.OutToken)
	} else {
		s.outTok = nil
	}
	s.authMu.Unlock()
}

// agentToken is the token this PC sends to the paired agent at host, only if WhoIs still says host is the
// node the agent was paired on (PROTOCOL 19.3): an address that changed hands never gets it.
func (s *Server) agentToken(ctx context.Context, host string) (string, bool) {
	d, ok := s.agentNode(ctx, host)
	if !ok {
		return "", false
	}
	return s.unprotect(d.OutToken)
}

// agentNode is the paired agent whose Tailscale node host is, by WhoIs.
func (s *Server) agentNode(ctx context.Context, host string) (config.Device, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return config.Device{}, false
	}
	idn, err := s.gate.Lookup(ctx, ip)
	if err != nil || idn == nil {
		return config.Device{}, false
	}
	for _, d := range s.cfg.Get().Devices {
		if d.Agent() && d.OutToken != "" && d.NodeID == idn.NodeID {
			return d, true
		}
	}
	return config.Device{}, false
}

// agentTransport adds the paired agent's token to every outgoing request and refuses hosts it isn't paired
// with (forwarding, scenes, files, screen proxy: PROTOCOL 19.3). A paired PC found on the home network is reached
// over pinned TLS instead (lan, PROTOCOL 20.1b).
type agentTransport struct {
	base  http.RoundTripper
	token func(ctx context.Context, host string) (string, bool)
	lan   func(req *http.Request) (*http.Response, bool, error)
}

func (t *agentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.lan != nil {
		if resp, handled, err := t.lan(req); handled {
			return resp, err
		}
	}
	tok, ok := t.token(req.Context(), req.URL.Hostname())
	if !ok {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errNotPaired
	}
	r2 := req.Clone(req.Context())
	r2.Header.Set("Authorization", "Bearer "+tok)
	return t.base.RoundTrip(r2)
}

func transportOf(c *http.Client) http.RoundTripper {
	if c != nil && c.Transport != nil {
		return c.Transport
	}
	return http.DefaultTransport
}

// noRedirects: a token is never replayed to wherever another agent redirects.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// pairedPhone reports whether id is a paired phone (or tablet/watch): only those have inboxes and caches.
func (s *Server) pairedPhone(id string) bool {
	d, ok := s.cfg.Get().Device(id)
	return ok && !d.Agent()
}

// pairedAgent reports whether id is a paired agent this PC holds a token for.
func (s *Server) pairedAgent(id string) bool {
	d, ok := s.cfg.Get().Device(id)
	return ok && d.Agent() && d.OutToken != ""
}

// ---- dashboard: paired devices -------------------------------------------------------------------------

type pairedView struct {
	ID       string                   `json:"id"`
	Name     string                   `json:"name"`
	Kind     string                   `json:"kind"`
	OS       string                   `json:"os,omitempty"`
	NodeID   string                   `json:"nodeId"`
	Host     string                   `json:"host,omitempty"`
	Agent    bool                     `json:"agent"`
	Mutual   bool                     `json:"mutual"` // agents: this PC can reach it too
	Perms    map[string]auth.Decision `json:"perms"`
	Trust    string                   `json:"trust"` // full | control | ask, or custom (docs/V3-API.md 6)
	PairedAt time.Time                `json:"pairedAt"`
	LastSeen *time.Time               `json:"lastSeen,omitempty"`
}

func (s *Server) view(d config.Device) pairedView {
	v := pairedView{ID: d.ID, Name: d.Name, Kind: d.Kind, OS: d.OS, NodeID: d.NodeID, Host: d.Host, Agent: d.Agent(),
		Mutual: d.OutToken != "", Perms: d.Perms, Trust: auth.TrustOf(d.Perms, d.Kind), PairedAt: d.PairedAt}
	s.authMu.Lock()
	if t, ok := s.seenAt[d.ID]; ok {
		v.LastSeen = &t
	}
	s.authMu.Unlock()
	return v
}

// getPaired: GET /api/paired (local) → {"devices":[…], "max":32, "perms":[…]}. Never any token.
func (s *Server) getPaired(w http.ResponseWriter, r *http.Request) {
	out := []pairedView{}
	for _, d := range s.cfg.Get().Devices {
		out = append(out, s.view(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "max": config.MaxDevices, "perms": auth.AllPerms,
		"trust": auth.TrustLevels})
}

// patchPaired: PATCH /api/paired/{id} {"name"?, "trust"?: everything|full|control|ask, "perms"?: {perm: allow|ask|deny}}
// (local). A trust level replaces the whole table (docs/V3-API.md 6); perms given too are applied after it.
func (s *Server) patchPaired(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  *string                  `json:"name"`
		Trust *string                  `json:"trust"`
		Perms map[string]auth.Decision `json:"perms"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name != nil {
		if *in.Name = platform.CleanDisplay(*in.Name, maxDeviceLen); !validName(*in.Name) {
			writeErr(w, http.StatusBadRequest, "name must be 1–64 characters")
			return
		}
	}
	for p, d := range in.Perms {
		if !auth.KnownPerm(p) || !d.Valid() {
			writeErr(w, http.StatusBadRequest, "unknown permission or value: "+strconv.Quote(p))
			return
		}
	}
	if in.Trust != nil && !slices.Contains(auth.TrustLevels, *in.Trust) {
		writeErr(w, http.StatusBadRequest, `trust must be "everything", "full", "control" or "ask"`)
		return
	}
	id := r.PathValue("id")
	var dev config.Device
	_, err := s.cfg.Update(func(c *config.Config) error {
		i := slices.IndexFunc(c.Devices, func(d config.Device) bool { return d.ID == id })
		if i < 0 {
			return errNotFound
		}
		if in.Name != nil {
			c.Devices[i].Name = *in.Name
		}
		if in.Trust != nil {
			c.Devices[i].Perms = auth.TrustPerms(*in.Trust, c.Devices[i].Kind)
		}
		if len(in.Perms) > 0 { // one permission at a time (Settings → Permissions): the rest stay as they are
			c.Devices[i].Perms = auth.FillPerms(c.Devices[i].Perms, c.Devices[i].Kind)
		}
		for p, d := range in.Perms {
			if p == auth.PermPrompt && in.Trust != nil {
				continue // only ever turned on by itself, never with a level (PROTOCOL 62)
			}
			c.Devices[i].Perms[p] = d
		}
		dev = c.Devices[i]
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "unknown device")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
	default:
		writeJSON(w, http.StatusOK, s.view(dev))
	}
}

// getOSPerms: GET /api/os/perms (local) → {"perms":[{id, label, why, granted}]}: this computer's OS privacy
// permissions (macOS Accessibility and Screen Recording; empty elsewhere). Checking never prompts.
func (s *Server) getOSPerms(w http.ResponseWriter, r *http.Request) {
	out := []platform.OSPerm{}
	if !s.opt.Demo {
		out = append(out, s.opt.OSPerms()...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"perms": out})
}

// openOSPerm: POST /api/os/perms/{id}/open (local): the System Settings pane where that permission is turned on.
func (s *Server) openOSPerm(w http.ResponseWriter, r *http.Request) {
	if s.opt.Demo {
		ok(w)
		return
	}
	if err := s.opt.OpenOSPerm(r.PathValue("id")); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, platform.ErrUnsupported) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	ok(w)
}

// deletePaired: DELETE /api/paired/{id} (local) — revoke: its token stops working at once.
func (s *Server) deletePaired(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var gone config.Device
	_, err := s.cfg.Update(func(c *config.Config) error {
		i := slices.IndexFunc(c.Devices, func(d config.Device) bool { return d.ID == id })
		if i < 0 {
			return errNotFound
		}
		gone = c.Devices[i]
		c.Devices = slices.Delete(c.Devices, i, i+1)
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.authMu.Lock()
	delete(s.outTok, gone.OutToken)
	delete(s.seenAt, gone.ID)
	s.authMu.Unlock()
	s.forgetDevice(gone)
	logf("unpaired %s", gone.Name)
	ok(w)
}

// ---- dashboard: pairing with another PC ----------------------------------------------------------------

// getPairAgents: GET /api/pair/agents (local) → {"agents":[…]}: Orbit agents on the tailnet (WhoIs-verified by
// discovery) this PC can't talk to yet.
func (s *Server) getPairAgents(w http.ResponseWriter, r *http.Request) {
	out := []registry.Found{}
	if s.reg != nil {
		for _, a := range s.reg.Unpaired() {
			if !s.pairedAgent(a.ID) {
				out = append(out, a)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string][]registry.Found{"agents": out})
}

// postPairAgent: POST /api/pair/agent {"id","code"} (local) — mutual pairing with the agent that shows code; without
// an id, with the PC on the home network whose 16-character code it is (pairAgentLAN).
func (s *Server) postPairAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.ID) == "" { // no PC picked from the Tailscale list: one on the home network, by its code
		s.pairAgentLAN(w, r, in.Code)
		return
	}
	code := auth.NormalizeCode(in.Code)
	if len(code) != auth.CodeLen || strings.Trim(code, auth.CodeAlphabet) != "" {
		writeErr(w, http.StatusBadRequest, "the code has 8 letters and digits")
		return
	}
	if s.reg == nil {
		writeErr(w, http.StatusNotFound, "that PC isn't on your Tailscale network")
		return
	}
	found, ok := s.reg.Agent(strings.TrimSpace(in.ID))
	if !ok {
		writeErr(w, http.StatusNotFound, "that PC isn't on your Tailscale network")
		return
	}
	host, err := netip.ParseAddr(found.Host)
	if err != nil || !IsTailscale(host) {
		writeErr(w, http.StatusBadRequest, "that PC has no Tailscale address")
		return
	}
	idn, err := s.gate.Check(r.Context(), host)
	if err != nil {
		writeErr(w, http.StatusForbidden, "that PC doesn't belong to your Tailscale account")
		return
	}
	cfg := s.cfg.Get()
	mine := auth.NewToken()
	osName := runtime.GOOS
	body, _ := json.Marshal(pairRequest{Code: code, ID: cfg.ID, Name: cfg.Name, Kind: cfg.Kind, OS: osName, Token: mine,
		Port: s.opt.Port})
	ctx, cancel := context.WithTimeout(r.Context(), pairTimeout)
	defer cancel()
	port := cmp.Or(found.Port, model.DefaultPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://"+net.JoinHostPort(host.String(), strconv.Itoa(port))+"/api/pair", bytes.NewReader(body))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.base.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+found.Name)
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		json.Unmarshal(data, &e)
		code := http.StatusBadGateway
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusConflict {
			code = resp.StatusCode
		}
		writeErr(w, code, found.Name+": "+cmp.Or(platform.CleanDisplay(e.Error, 200), fmt.Sprintf("HTTP %d", resp.StatusCode)))
		return
	}
	var pr pairResponse
	if json.Unmarshal(data, &pr) != nil || pr.AgentID != found.ID || !validToken(pr.Token) {
		writeErr(w, http.StatusBadGateway, found.Name+": "+errBadPairing.Error())
		return
	}
	enc, err := s.protect(pr.Token)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't store the pairing: "+err.Error())
		return
	}
	kind := found.Kind
	if !auth.IsPC(kind) {
		kind = "pc"
	}
	dev := config.Device{ID: found.ID, Name: cmp.Or(platform.CleanDisplay(pr.AgentName, maxDeviceLen), found.Name),
		Kind: kind, OS: found.OS, NodeID: idn.NodeID, TokenHash: auth.HashToken(mine), OutToken: enc,
		Perms: auth.DefaultPerms(kind), PairedAt: s.opt.Now().UTC(), Host: host.String(), Port: port}
	if err := s.storeDevice(dev); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	logf("paired with agent %s", dev.Name)
	go s.reg.RefreshNow(context.Background())
	writeJSON(w, http.StatusOK, s.view(dev))
}
