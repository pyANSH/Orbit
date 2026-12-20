// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "orbit/internal/compat"

// lookupPair finds a pair's profile; tests change one pair with it.
var lookupPair = compat.Lookup

// peerProfile is what works between this PC and a device of that kind and OS (internal/compat, docs/COMPAT.md).
// This PC's system is goos's, so a test that sets goos gets that host's profiles.
func peerProfile(kind, os string) compat.Profile {
	return lookupPair(compat.FromGOOS(goos), compat.PeerOS(kind, os))
}
