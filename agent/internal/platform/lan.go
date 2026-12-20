// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"net/netip"
	"regexp"
	"strings"
)

// LANNet is one connected LAN adapter the home network transport may serve on (PROTOCOL 20.1).
type LANNet struct {
	// Name is what the trusted list stores for this network: the Wi-Fi SSID, or for Ethernet the Windows network
	// profile name ("Network 2", a domain name; "Ethernet {<network GUID>}" when the profile can't be read or
	// is the generic one every gateway-less network shares). "" = not identified (yet): never trusted.
	//
	// On macOS and Linux it is named after the default gateway instead (langw.go): "<SSID> · gw <MAC> · <subnet>",
	// or without the SSID when the OS doesn't give it.
	Name string
	// Key is the gateway identity ("gw <MAC> · <subnet>") on macOS and Linux, "" on Windows and while not
	// identified: a trusted entry with the same key matches whatever label it carries.
	Key   string
	Type  string         // "wifi" | "ethernet"
	Addrs []netip.Prefix // its private IPv4 addresses with their on-link prefix
	// Adapter is the adapter's own name on Windows ("Ethernet 2"), for NetworkLabel; "" elsewhere.
	Adapter string
	// Open: the OS says this Wi-Fi is unencrypted, so anybody near it is on it too. False when it is encrypted,
	// wired, or the OS doesn't say.
	Open bool
}

// GenericNetworkName reports a profile name Windows gives every network it couldn't identify: it names no network
// in particular, so it is never trusted (wired networks so named are keyed on their GUID instead).
func GenericNetworkName(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "Unidentified network")
}

// GUIDNetworkName reports a wired network keyed on its network GUID rather than a profile name.
func GUIDNetworkName(name string) bool { return strings.HasPrefix(name, "Ethernet {") }

// guidRe finds a GUID ("45DFB452-CDC7-11EC-AE03-806E6F6E6963"), with or without braces.
var guidRe = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)

// NetworkLabel is how a network reads on screen. Its name stays the key the trusted list stores; a wired network
// keyed on its GUID reads as its adapter's name ("Ethernet 2") instead, or plain "Ethernet": never the GUID.
func NetworkLabel(name, adapter string) string {
	if !GUIDNetworkName(name) {
		return name
	}
	if a := CleanDisplay(adapter, 64); a != "" && !guidRe.MatchString(a) {
		return a
	}
	return "Ethernet"
}
