// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// Bluetooth diagnostics (dashboard Settings → Connections, "Copy diagnostics"): radio, RFCOMM listener, bonded
// phones and the recent Bluetooth / call log lines. Never tokens, keys or numbers.

// diagRing keeps the last Bluetooth and call log lines.
var diagRing = &lineRing{max: 60}

type lineRing struct {
	mu    sync.Mutex
	max   int
	lines []string
}

// diagPrefixes are the log lines worth keeping ("call:" lines never carry numbers or contacts, PROTOCOL 19.6).
var diagPrefixes = []string{"bluetooth:", "call:", "audio:"}

func (l *lineRing) add(msg string) {
	if !slices.ContainsFunc(diagPrefixes, func(p string) bool { return strings.HasPrefix(msg, p) }) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, time.Now().Format("01-02 15:04:05 ")+strings.TrimSpace(msg))
	if len(l.lines) > l.max {
		l.lines = slices.Delete(l.lines, 0, len(l.lines)-l.max)
	}
}

func (l *lineRing) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func init() {
	logf = func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Print(msg)
		diagRing.add(msg)
	}
}

// btLinks counts open RFCOMM links per Bluetooth address (diagnostics).
type btLinks struct {
	mu sync.Mutex
	by map[string]int
}

func (b *btLinks) connState(c net.Conn, st http.ConnState) {
	addr := c.RemoteAddr().String()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.by == nil {
		b.by = map[string]int{}
	}
	switch st {
	case http.StateNew:
		b.by[addr]++
		logf("bluetooth: link from %s opened (%d open)", addr, b.by[addr])
	case http.StateClosed, http.StateHijacked:
		if b.by[addr]--; b.by[addr] <= 0 {
			delete(b.by, addr)
		}
		logf("bluetooth: link from %s closed", addr)
	}
}

func (b *btLinks) open() map[string]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]int, len(b.by))
	for k, v := range b.by {
		out[k] = v
	}
	return out
}

// BTDiag is GET /api/bluetooth/diag.
type BTDiag struct {
	Enabled   bool             `json:"enabled"` // Orbit's switch
	Radio     platform.BTRadio `json:"radio"`
	State     string           `json:"state"` // btOn, btOff, …
	Listening bool             `json:"listening"`
	Addr      string           `json:"addr,omitempty"`
	Error     string           `json:"error,omitempty"`
	Links     map[string]int   `json:"links"` // open RFCOMM links per phone address
	Bonded    []BTDiagBonded   `json:"bonded"`
	BondedErr string           `json:"bondedError,omitempty"`
	Phones    []BTDiagPhone    `json:"phones"`
	Recent    []string         `json:"recent"`
	Text      string           `json:"text"` // all of the above as plain text, for "Copy diagnostics"
}

// BTDiagBonded is a phone bonded with this PC in Windows.
type BTDiagBonded struct {
	Name      string `json:"name"`
	Addr      string `json:"addr"`
	Connected bool   `json:"connected"`
	Orbit     string `json:"orbit,omitempty"` // the paired Orbit phone at that address
}

// BTDiagPhone is a phone paired with Orbit.
type BTDiagPhone struct {
	Name   string `json:"name"`
	BtName string `json:"btName,omitempty"` // as the phone reports it
	BtAddr string `json:"btAddr,omitempty"` // learnt from its RFCOMM requests
	LastBT string `json:"lastBt,omitempty"`
}

func (s *Server) btDiag(ctx context.Context) BTDiag {
	c := s.cfg.Get()
	var d BTDiag
	d.Enabled = c.Bluetooth.Enabled
	s.alt.mu.Lock()
	d.Radio, d.State, d.Listening, d.Addr, d.Error = s.alt.radio, s.alt.btState, s.alt.bt != nil, s.alt.btAddr, s.alt.btErr
	s.alt.mu.Unlock()
	if d.State == "" { // not checked yet (or demo)
		d.Radio = s.opt.BTRadio()
	}
	d.Links = s.btLinks.open()
	byAddr := map[string]string{}
	for _, dev := range c.Devices {
		if !dev.Agent() && dev.BtAddr != "" {
			byAddr[dev.BtAddr] = dev.Name
		}
	}
	if !s.opt.Demo {
		bonded, err := s.opt.BondedPhones(ctx)
		if err != nil {
			d.BondedErr = err.Error()
		}
		for _, b := range bonded {
			addr := macOf(b.ID)
			d.Bonded = append(d.Bonded, BTDiagBonded{Name: b.Name, Addr: addr, Connected: b.Connected, Orbit: byAddr[addr]})
		}
	}
	for _, dev := range c.Devices {
		if dev.Agent() {
			continue
		}
		rep, _ := s.reg.Report(dev.ID)
		p := BTDiagPhone{Name: dev.Name, BtName: rep.BtName, BtAddr: dev.BtAddr}
		if t, ok := s.btSeen(dev.ID); ok {
			p.LastBT = t.Format(time.RFC3339)
		}
		d.Phones = append(d.Phones, p)
	}
	d.Recent = diagRing.get()
	d.Text = d.text(s.opt.Version, c.Name)
	return d
}

// macOf turns "bt:0200000000A1" into "02:00:00:00:00:A1".
func macOf(id string) string {
	h := strings.TrimPrefix(id, "bt:")
	if len(h) != 12 {
		return h
	}
	return strings.ToUpper(h[0:2] + ":" + h[2:4] + ":" + h[4:6] + ":" + h[6:8] + ":" + h[8:10] + ":" + h[10:12])
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (d BTDiag) text(version, pc string) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("Orbithread %s on %s — Bluetooth diagnostics (%s)", version, pc, time.Now().Format(time.RFC3339))
	w("Orbithread Bluetooth switch: %s", map[bool]string{true: "on", false: "off"}[d.Enabled])
	radio := "none"
	if d.Radio.Present {
		radio = "present, " + map[bool]string{true: "on", false: "OFF"}[d.Radio.On]
	}
	w("Radio: %s, address %s%s", radio, cmp.Or(d.Radio.Addr, d.Addr, "unknown"), map[bool]string{true: " (state unknown: " + d.Radio.Err + ")", false: ""}[d.Radio.Err != ""])
	w("RFCOMM: %s (state %s)%s", map[bool]string{true: "listening", false: "not listening"}[d.Listening], cmp.Or(d.State, "not checked"),
		map[bool]string{true: " — " + d.Error, false: ""}[d.Error != ""])
	links := make([]string, 0, len(d.Links))
	for a, n := range d.Links {
		links = append(links, fmt.Sprintf("%s ×%d", a, n))
	}
	slices.Sort(links)
	w("Open Bluetooth links: %s", cmp.Or(strings.Join(links, ", "), "none"))
	w("Phones bonded with this PC in Windows:%s", map[bool]string{true: " none", false: ""}[len(d.Bonded) == 0])
	for _, p := range d.Bonded {
		w("  %s  %s  connected: %s%s", p.Name, p.Addr, yesNo(p.Connected), map[bool]string{true: "  = Orbithread " + p.Orbit, false: ""}[p.Orbit != ""])
	}
	if d.BondedErr != "" {
		w("  (couldn't list: %s)", d.BondedErr)
	}
	w("Orbithread phones:%s", map[bool]string{true: " none", false: ""}[len(d.Phones) == 0])
	for _, p := range d.Phones {
		w("  %s  Bluetooth name %q  address %s  last over Bluetooth: %s", p.Name, p.BtName,
			cmp.Or(p.BtAddr, "not learnt yet"), cmp.Or(p.LastBT, "never (since start)"))
	}
	if len(d.Recent) > 0 {
		w("Recent:")
		for _, l := range d.Recent {
			w("  %s", l)
		}
	}
	return b.String()
}

func (s *Server) getBTDiag(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.btDiag(ctx))
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/bluetooth/diag", s.localOnly(s.getBTDiag))
	})
}
