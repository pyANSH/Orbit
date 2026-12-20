// SPDX-License-Identifier: GPL-3.0-or-later

package compat

import (
	"fmt"
	"runtime"
	"strings"

	"orbit/internal/auth"
)

// OS is one system Orbit runs on or pairs with.
type OS string

// The systems. Unknown is a device whose system isn't one of these, or doesn't fit its kind (see PeerOS).
const (
	Windows OS = "windows"
	Mac     OS = "mac"
	Linux   OS = "linux"
	Android OS = "android"
	IOS     OS = "ios"
	Unknown OS = ""
)

// Hosts are the systems this agent runs on; Peers every system a paired device can have (Unknown not included).
var (
	Hosts = []OS{Windows, Mac, Linux}
	Peers = []OS{Windows, Mac, Linux, Android, IOS}
)

// PC: the system is a computer's (one Orbit agent runs on).
func (o OS) PC() bool { return o == Windows || o == Mac || o == Linux }

// Mobile: the system is a phone's or a tablet's (one of the Orbit apps runs on).
func (o OS) Mobile() bool { return o == Android || o == IOS }

func (o OS) String() string {
	if o == Unknown {
		return "unknown"
	}
	return string(o)
}

// FromGOOS is the system a runtime.GOOS value names. Any other Unix runs the Linux build's code paths (setup.go's
// setupPlatform words it as Linux too), so it is Linux; tests set the server's goos to "freebsd".
func FromGOOS(goos string) OS {
	switch goos {
	case "windows":
		return Windows
	case "darwin":
		return Mac
	}
	return Linux
}

// HostOS is the system this agent runs on.
func HostOS() OS { return FromGOOS(runtime.GOOS) }

// PeerOS is a paired device's system from its kind ("pc", "laptop", "server", "phone", "tablet", ...) and the OS it
// reported. The OS is matched without regard to case, as the server always did (strings.EqualFold, crossOS):
//
//   - "windows" → Windows; "darwin", "mac", "macos" → Mac; "linux" → Linux (an Orbit PC sends runtime.GOOS);
//   - "android" → Android (the Android app); "ios" → IOS (the iPhone app, and Tailscale's name for it).
//
// A kind, when given, decides which half counts: a PC kind (auth.IsPC) has a PC's system and any other kind a
// phone's, so a phone claiming "windows" or a PC claiming "android" is Unknown. An empty kind (a device known only
// by its OS) takes the OS as it is. An empty or other OS is Unknown: nothing is ever guessed from the kind alone (a
// phone that didn't say is not taken for an Android phone).
func PeerOS(kind, os string) OS {
	var o OS
	switch strings.ToLower(os) {
	case "windows":
		o = Windows
	case "darwin", "mac", "macos":
		o = Mac
	case "linux":
		o = Linux
	case "android":
		o = Android
	case "ios":
		o = IOS
	default:
		return Unknown
	}
	if kind != "" && o.PC() != auth.IsPC(kind) {
		return Unknown
	}
	return o
}

// Pair is this PC (Host) and one paired device (Peer).
type Pair struct {
	Host, Peer OS
}

func (p Pair) String() string { return p.Host.String() + "↔" + p.Peer.String() }

// profiles holds every registered pair (the pair_*.go files fill it in init).
var profiles = map[Pair]Profile{}

// register adds the profile of p.Pair; a pair registered twice is a programming error.
func register(p Profile) {
	if _, dup := profiles[p.Pair]; dup {
		panic(fmt.Sprintf("compat: pair %s registered twice", p.Pair))
	}
	profiles[p.Pair] = p
}

// registerBoth registers the two directions of one PC ↔ PC pair of different systems (a's Host is b's Peer and
// back), so one file holds both: what each side gets from the other.
func registerBoth(a, b Profile) {
	if a.Pair.Host != b.Pair.Peer || a.Pair.Peer != b.Pair.Host || a.Pair.Host == a.Pair.Peer {
		panic(fmt.Sprintf("compat: %s and %s are not one pair's two directions", a.Pair, b.Pair))
	}
	register(a)
	register(b)
}

// Lookup is the profile of host with peer. A host other than Windows or Mac is Linux (FromGOOS); a peer that isn't
// registered (Unknown) gets the fallback profile for that host.
func Lookup(host, peer OS) Profile {
	if !host.PC() {
		host = Linux
	}
	if p, ok := profiles[Pair{host, peer}]; ok {
		return p
	}
	return fallback(host)
}

// For is the profile of this PC with peer.
func For(peer OS) Profile { return Lookup(HostOS(), peer) }

// ForDevice is the profile of this PC with a device of that kind and OS (PeerOS).
func ForDevice(kind, os string) Profile { return For(PeerOS(kind, os)) }
