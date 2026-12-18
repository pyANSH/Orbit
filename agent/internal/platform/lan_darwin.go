// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"log"
	"sync"
	"time"
)

// Not yet run on a real Mac: the parsers (langw.go) are tested with recorded output, this glue only runs the tools.

var macGW struct {
	sync.Mutex
	at           time.Time
	netstat, arp string
}

// gatewayIfaces adds each adapter's default gateway (`netstat -rn -f inet`, scoped routes included) and the
// gateway's MAC (`arp -an`), both cached 15 s. No permission is needed for either.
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
		macGW.netstat, macGW.arp, macGW.at = ns, arp, time.Now()
	}
	ns, arp := macGW.netstat, macGW.arp
	macGW.Unlock()
	out := darwinGateways(ifs, ns, arp)
	macNet.Lock()
	for i := range out {
		out[i].Wifi = ifaceType(out[i].Name) == "wifi"
	}
	macNet.Unlock()
	return out
}
