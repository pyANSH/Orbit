// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// shareModifierKeys are the modifier keys by side, with the scan code each is let go with.
var shareModifierKeys = []struct {
	k    Key
	scan uint16
}{
	{Key{VK: 0x5B, Ext: true}, 0x5B}, {Key{VK: 0x5C, Ext: true}, 0x5C}, // the Windows keys
	{Key{VK: 0xA2}, 0x1D}, {Key{VK: 0xA3, Ext: true}, 0x1D}, // Ctrl
	{Key{VK: 0xA4}, 0x38}, {Key{VK: 0xA5, Ext: true}, 0x38}, // Alt
	{Key{VK: 0xA0}, 0x2A}, {Key{VK: 0xA1}, 0x36}, // Shift
}

// ShareStrayModifiers lists the modifier keys Windows takes for held although the sharing PC, whose keyboard is the
// one in use, holds none of them (held: the keys it does hold). A program that swallowed or lost a key's release
// leaves such a key down, and every letter typed after it is a shortcut (Windows+D, Windows+S). The events let go
// of them.
func ShareStrayModifiers(held []Key) (stray []Key, release []InputEvent) {
	for _, m := range shareModifierKeys {
		if !keyDown(m.k.VK) {
			continue
		}
		mine := false
		for _, h := range held {
			// Right Alt is AltGr on many layouts, and Windows then holds the left Ctrl with it by itself.
			mine = mine || h.VK == m.k.VK || m.k.VK == 0xA2 && h.VK == 0xA5
		}
		if !mine {
			stray = append(stray, m.k)
			release = append(release, InputEvent{Kind: "vk", Keys: []Key{m.k}, Scan: m.scan, Up: true})
		}
	}
	return stray, release
}
