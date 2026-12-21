// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"fmt"
	"log"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Not yet run on a real Mac: the parsers (langw.go) are tested with recorded output, this glue only runs the tools.

var macGW struct {
	sync.Mutex
	at                   time.Time
	netstat, arp, scutil string
	said                 string // what was last logged about the adapters
}

// gatewayIfaces adds each adapter's default gateway (`netstat -rn -f inet`, scoped routes included) and the
// gateway's MAC, all cached 15 s. The MAC comes from `arp -an`, and where that has none, from the router macOS
// itself resolved when it joined the network (macRouters). No permission is needed for any of it.
func gatewayIfaces(ifs []gwIface) []gwIface {
	macGW.Lock()
	if macGW.at.IsZero() || time.Since(macGW.at) > macNetTTL {
		ns, err := tool(3*time.Second, "/usr/sbin/netstat", "-rn", "-f", "inet")
		if err != nil {
			log.Printf("home network: %v", err)
		}
		arp, err := tool(3*time.Second, "/usr/sbin/arp", "-an")
		if err != nil {
			log.Printf("home network: %v", err)
		}
		sc := ""
		for _, i := range darwinGateways(ifs, ns, arp) {
			if i.Gateway.IsValid() && len(i.MAC) == 0 {
				sc = macRouters()
				break
			}
		}
		macGW.netstat, macGW.arp, macGW.scutil, macGW.at = ns, arp, sc, time.Now()
	}
	ns, arp, sc := macGW.netstat, macGW.arp, macGW.scutil
	macGW.Unlock()
	out := darwinRouterMACs(darwinGateways(ifs, ns, arp), sc)
	said := ""
	for _, i := range out {
		if i.Gateway.IsValid() && len(i.MAC) == 0 {
			macKnock(i.Gateway)
		}
		said += fmt.Sprintf(" %s: router %v, its address known %v;", i.Name, i.Gateway, len(i.MAC) > 0)
	}
	said += fmt.Sprintf(" route table %d bytes, neighbours %d bytes, macOS's own record %d bytes", len(ns), len(arp), len(sc))
	macGW.Lock()
	changed := said != macGW.said
	macGW.said = said
	macGW.Unlock()
	if changed {
		log.Printf("home network: this Mac's adapters:%s", said)
	}
	macNet.Lock()
	for i := range out {
		out[i].Wifi = ifaceType(out[i].Name) == "wifi"
	}
	macNet.Unlock()
	return out
}

// macRouters asks macOS's network settings store (scutil) for each service's IPv4 state, which holds the router
// address macOS resolved itself when it joined the network. macOS gives an app without a developer signature an
// empty table from `arp -an` (seen on macOS 27 with the Local Network switch on, and with connections to the same
// addresses working), and this store is the one place such an app can still read the router's MAC.
func macRouters() string {
	list, err := toolIn(3*time.Second, "list State:/Network/Service/[^/]+/IPv4\n", "/usr/sbin/scutil")
	if err != nil {
		log.Printf("home network: %v", err)
		return ""
	}
	in := ""
	for _, k := range parseScutilKeys(list) {
		if strings.ContainsAny(k, " \n\"'") {
			continue
		}
		in += "show " + k + "\n"
	}
	if in == "" {
		return ""
	}
	out, err := toolIn(3*time.Second, in, "/usr/sbin/scutil")
	if err != nil {
		log.Printf("home network: %v", err)
	}
	return out
}

var macKnocked struct {
	sync.Mutex
	at     time.Time
	logged bool
}

// macKnock sends one byte to the router (UDP, the discard port) when nothing here knows its MAC: neither the table
// arp shows nor macOS's own record. With no entry yet, the packet makes macOS ask the router for one. Until the MAC
// is known no network here can be told from another, so none is trusted. At most every 30 s.
func macKnock(gw netip.Addr) {
	macKnocked.Lock()
	if time.Since(macKnocked.at) < 30*time.Second {
		macKnocked.Unlock()
		return
	}
	first := !macKnocked.logged
	macKnocked.at, macKnocked.logged = time.Now(), true
	macKnocked.Unlock()
	if first {
		log.Printf("home network: this Mac doesn't tell Orbithread its router's address yet, so it can't tell this network from another")
	}
	go func() {
		c, err := net.DialTimeout("udp4", netip.AddrPortFrom(gw, 9).String(), time.Second)
		if err != nil {
			return
		}
		c.SetDeadline(time.Now().Add(time.Second))
		c.Write([]byte{0})
		c.Close()
	}()
}
