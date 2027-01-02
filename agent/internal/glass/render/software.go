// SPDX-License-Identifier: GPL-3.0-or-later

package render

// Whether a graphics card draws this desktop, for the checks alone: how fast frames come is judged by another measure where none does. The
// shell itself goes by what it sees, never by this.

// card is a graphics adapter as Direct3D has it (DXGI_ADAPTER_DESC1).
type card struct {
	vendor, device, flags uint32
}

// inSoftware says whether it is Windows' own renderer, which draws with the processor: flagged so, or the Microsoft Basic Render Driver.
func (c card) inSoftware() bool {
	const software = 2 // DXGI_ADAPTER_FLAG_SOFTWARE
	return c.flags&software != 0 || c.vendor == 0x1414 && c.device == 0x8c
}

// softwareNames are display adapters that have no graphics card behind them. A virtual machine with "Microsoft Hyper-V Video" can have one
// besides, so they count only when Direct3D doesn't answer.
var softwareNames = map[string]bool{"Microsoft Basic Render Driver": true, "Microsoft Basic Display Adapter": true, "Microsoft Hyper-V Video": true}

// softwareDraws says whether the desktop is drawn by the processor. cards are all that Direct3D has, draws is the main screen's adapter by name.
// One real card is enough for false: it is judged as a PC with a card then, which is the stricter way.
func softwareDraws(cards []card, draws string) bool {
	if len(cards) == 0 {
		return softwareNames[draws]
	}
	for _, c := range cards {
		if !c.inSoftware() {
			return false
		}
	}
	return true
}
