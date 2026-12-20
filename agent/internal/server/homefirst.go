// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// Home first (PROTOCOL 20.1, 20.9, 5.1): the home network is the default way in, on the networks the user
// confirmed; Tailscale ("Away from home") is optional. "Is this your home network?" is asked once per network: a
// "Yes" adds it to lan.networks (setup.go trustCurrentNetwork), a "Not here" to lan.notHome, and either answer
// stops the question for that network. Nothing here serves anything: syncLAN still binds only the adapters whose
// network is in lan.networks.

// homeQuestion is the network to ask "Is this your home network?" about now: the preferred adapter's named network
// (what GET /api/connections shows), not confirmed, not answered "Not here", not Windows' generic "Unidentified
// network", while the Home network switch is on and the list isn't "any network". ok false: nothing to ask.
func (s *Server) homeQuestion(c config.Config) (platform.LANNet, bool) {
	if !s.lanOn(c) || c.LAN.AnyNetwork {
		return platform.LANNet{}, false
	}
	for _, n := range s.opt.LANNets() {
		if n.Name == "" {
			continue
		}
		carried := TrustedNetwork(c.LAN.Carried, n.Name)
		if confirmedHome(c, n) || TrustedLAN(c.LAN.NotHome, n) || platform.GenericNetworkName(n.Name) ||
			utf8.RuneCountInString(n.Name) > 96 || (len(c.LAN.Networks) >= config.MaxLANNetworks && !carried) {
			return platform.LANNet{}, false
		}
		return n, true
	}
	return platform.LANNet{}, false
}

// notHomeNetwork records "Not here" for the network this PC is on whose tag is tag (setup fix lan.nothome.<tag>):
// the question isn't asked again for it. It never changes what is served, except for an entry the user never
// confirmed (lan.carried), which goes.
func (s *Server) notHomeNetwork(tag string) error {
	name := ""
	for _, n := range s.opt.LANNets() {
		if n.Name != "" && netTag(n.Name) == tag {
			name = n.Name
		}
	}
	if name == "" {
		return errors.New("this PC is on another network now: check again")
	}
	if s.opt.Demo {
		return nil
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		if slices.Contains(c.LAN.Carried, name) {
			is := func(n string) bool { return n == name }
			c.LAN.Networks, c.LAN.Carried = slices.DeleteFunc(c.LAN.Networks, is), slices.DeleteFunc(c.LAN.Carried, is)
		}
		if !slices.Contains(c.LAN.NotHome, name) {
			c.LAN.NotHome = cleanNotHome(append(c.LAN.NotHome, name), c.LAN.Networks)
		}
		return nil
	})
	s.kickAlt()
	return err
}

// confirmedHome: n is a network the user said is their home ("Yes, it's my home network", or Settings →
// Connections). lan.anyNetwork doesn't count, nor an entry the PC carried over by itself (lan.carried).
func confirmedHome(c config.Config, n platform.LANNet) bool {
	return TrustedLAN(c.LAN.Networks, n) && !TrustedLAN(c.LAN.Carried, n)
}

// keepCarried: the entries of carried still in home (nil when none).
func keepCarried(carried, home []string) []string {
	var out []string
	for _, n := range carried {
		if slices.Contains(home, n) {
			out = append(out, n)
		}
	}
	return out
}

// homeFresh is how long one reading of this PC's networks answers for onConfirmedHome (a var for tests).
var homeFresh = 2 * time.Second

// netsNow are this PC's networks as read at most homeFresh ago.
func (s *Server) netsNow() []platform.LANNet {
	s.netsMu.Lock()
	defer s.netsMu.Unlock()
	if began := time.Now(); s.netsAt.IsZero() || began.Sub(s.netsAt) > homeFresh {
		s.nets, s.netsAt = s.opt.LANNets(), began
	}
	return s.nets
}

// onConfirmedHome: r came in over the home network transport on an adapter that is on a confirmed home network now,
// from that network's own subnet. Asked per request and not taken from the listener: lan.anyNetwork serves other
// networks too, and a listener outlives the network it was opened on until the next syncLAN. Never on a Wi-Fi the OS
// says is unencrypted, confirmed or not: anybody near it is on it, and a name is easily copied.
func (s *Server) onConfirmedHome(r *http.Request, c config.Config) bool {
	if viaOf(r) != viaLAN {
		return false
	}
	a, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if a == nil {
		return false
	}
	here, err := netip.ParseAddrPort(a.String())
	from, _ := remoteIP(r)
	if err != nil || !from.IsValid() {
		return false
	}
	here, from = netip.AddrPortFrom(here.Addr().Unmap(), 0), from.Unmap().WithZone("")
	for _, n := range s.netsNow() {
		if n.Open || !confirmedHome(c, n) {
			continue
		}
		for _, p := range n.Addrs {
			if p.Addr() == here.Addr() && p.Contains(from) {
				return true
			}
		}
	}
	return false
}

// cleanNotHome: trimmed, unique, at most 96 characters each, none that is also a home network, the newest
// config.MaxLANNetworks kept.
func cleanNotHome(list, home []string) []string {
	out := []string{}
	for _, n := range list {
		if n = strings.TrimSpace(n); n != "" && utf8.RuneCountInString(n) <= 96 && !slices.Contains(out, n) && !slices.Contains(home, n) {
			out = append(out, n)
		}
	}
	if len(out) > config.MaxLANNetworks {
		out = out[len(out)-config.MaxLANNetworks:]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// homeNetName is how a network reads in the home question: the Wi-Fi name without the gateway part macOS and
// Linux add ("Home · gw 3c:… · 192.168.1.0/24" → "Home"), "this network" when only the gateway is known.
func homeNetName(n platform.LANNet) string {
	l := platform.NetworkLabel(n.Name, n.Adapter)
	if i := strings.Index(l, " · gw "); i > 0 {
		return l[:i]
	}
	if strings.HasPrefix(l, "gw ") {
		return "this network"
	}
	return l
}
