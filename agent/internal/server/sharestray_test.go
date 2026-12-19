// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"

	"orbit/internal/auth"
	"orbit/internal/platform"
)

// A modifier left down on the PC by something else is let go before a key of the sharing keyboard types.
func TestShareKeyLetsGoOfStrayModifiers(t *testing.T) {
	down := map[uint16]bool{0x5C: true, 0xA2: true} // the right Windows key is stuck; Ctrl is held by that keyboard
	old := shareStrayModifiers
	t.Cleanup(func() { shareStrayModifiers = old })
	shareStrayModifiers = func(held []platform.Key) (stray []platform.Key, release []platform.InputEvent) {
		for _, vk := range []uint16{0x5C, 0xA2} {
			mine := false
			for _, h := range held {
				mine = mine || h.VK == vk
			}
			if down[vk] && !mine {
				stray = append(stray, platform.Key{VK: vk})
				release = append(release, platform.InputEvent{Kind: "vk", Keys: []platform.Key{{VK: vk}}, Up: true})
			}
		}
		return stray, release
	}
	in := &shareInSession{p: &auth.Peer{Name: "Mac"}, scans: map[uint16]uint16{}}
	if evs := in.key(platform.Key{VK: 0xA2}, 0x1D, false); len(evs) != 1 {
		t.Fatalf("Ctrl going down: %+v (a modifier never checks)", evs)
	}
	evs := in.key(platform.Key{VK: 'D'}, 0x20, false)
	if len(evs) != 2 || evs[0].Keys[0].VK != 0x5C || !evs[0].Up || evs[1].Keys[0].VK != 'D' || evs[1].Up {
		t.Fatalf("D with the Windows key stuck: %+v, want the Windows key up, then D", evs)
	}
	delete(down, 0x5C)
	if evs := in.key(platform.Key{VK: 'S'}, 0x1F, false); len(evs) != 1 {
		t.Fatalf("S with nothing stuck: %+v", evs)
	}
	if evs := in.key(platform.Key{VK: 'D'}, 0x20, true); len(evs) != 1 || !evs[0].Up {
		t.Fatalf("D coming up: %+v", evs)
	}
}
