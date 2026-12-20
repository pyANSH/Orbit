// SPDX-License-Identifier: GPL-3.0-or-later

// Package compat knows what works between this PC and each kind of paired device, one pair of systems at a time:
// Windows ↔ Android, Mac ↔ iPhone, Windows ↔ Mac and so on. Changing what one pair does is an edit to that pair's
// file, and the other pairs don't move.
//
// # The model
//
// A Pair is this PC's system (Host: Windows, Mac or Linux, from runtime.GOOS) and a paired device's (Peer: those
// three, Android or IOS). PeerOS reads a device's system from its kind and the OS string it reported; one that
// isn't known, or doesn't fit its kind, is Unknown. Each Pair has one Profile, a struct of named fields that says
// what works with that peer and how: the shared mouse's phone tile and the keys a Mac sends, phone control, how
// files are named for the peer, push through a relay, what of the clipboard goes across. Screen sharing has no field:
// it goes by role (an Orbit PC, a phone), the same for every pair (docs/COMPAT.md, "Features and the pair"). Lookup(host, peer) returns it; For(peer) and ForDevice(kind, os) use this PC as host.
// A peer with no profile (Unknown) gets the fallback profile (profile.go).
//
// One file per pair registers its profile, with a comment on that pair's quirks: pair_<host>_<phone>_profile.go for a PC
// with a phone, pair_<a>_<b>_profile.go for two PCs (the "_profile" keeps Go from reading "_linux.go" or "_android.go" as a build constraint) (both directions in one file, registerBoth). docs/COMPAT.md is the
// table of all of them.
//
// What stays outside: role checks (is the device a PC, paired, an accessory: auth.IsPC, config.Device.Agent),
// which say who a device is rather than which systems meet; and code about this PC alone (internal/platform's
// per-system files, the server's goos switches for this PC's own words, keys and paths).
//
// # Adding or changing a feature for one pair
//
//  1. Add a field to Profile (or a sub-struct of it) with a comment naming the code that reads it. Its zero value
//     must be "off / nothing special", so the pairs that don't set it keep today's behaviour.
//  2. Set it in the pair files where it holds (pair_mac_android_profile.go for Mac ↔ Android only, and so on), and in
//     fallback if an unknown peer should have it.
//  3. Gate the code with the profile: compat.ForDevice(d.Kind, d.OS).YourField (the server uses its peerProfile,
//     which follows the server's goos in tests).
//  4. Add the pair's value to compat_test.go's table and the row to docs/COMPAT.md.
//
// To change a pair only, edit only that pair's file: compat_test.go pins every other pair's values, so a change
// that leaks into another pair fails there.
package compat
