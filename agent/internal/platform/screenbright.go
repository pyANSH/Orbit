// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// The keyboard's brightness keys act on the screen the pointer is on (PROTOCOL 51.10).
//
// A Mac's own keys only ever dim its built-in screen. WatchBrightKeys sees them first and asks what to do: left
// alone they do what they always did; taken, the caller changes another screen with ScreenBrightStep, here or on
// the PC the mouse is on.
//
// ScreenBrightStep changes the screen under this PC's pointer by sixteenths, the way it can be changed:
//
//   - "ddc": the monitor's own backlight, over the display cable (DDC/CI, VCP 0x10). Not every cable carries it: a
//     USB-C to HDMI one often shows the picture and the monitor's name and drops the commands.
//   - "panel": a built-in screen's backlight.
//   - "soft": no backlight to reach, so the picture is made darker (the display's transfer table). The panel keeps
//     glowing as before; it is what the eye asked for all the same.
//
// A monitor keeps its own backlight setting. A picture made darker is this process's doing and ends with it, so
// the caller keeps those levels (BrightResult.Key) and hands them back at the next start: ScreenDimRestore.

// BrightResult is what ScreenBrightStep did.
type BrightResult struct {
	Screen string  // the screen's name ("BenQ GW2490"; "" unknown)
	Level  float64 // where it is now, 0..1
	How    string  // BrightDDC | BrightPanel | BrightSoft
	// Key names an external screen the same way after a restart and on another port ("" built-in, or unknown).
	// A screen dimmed in software is remembered under it: see ScreenDimRestore.
	Key string
	// at: the screen as this system knows it (a Mac's display id, Windows' monitor handle), for ShowBright.
	at uintptr
}

const (
	BrightDDC   = "ddc"
	BrightPanel = "panel"
	BrightSoft  = "soft"
	// brightSteps: a key press moves a screen by one of this many steps, as a Mac's own keys do.
	brightSteps = 16
	// brightSoftMin: software dimming stops here: a black screen can't be found again.
	brightSoftMin = 0.15
)

// brightDDCStep is a monitor's value after steps presses: cur of max, moved by sixteenths of max (at least 1).
func brightDDCStep(cur, max, steps int) int {
	if max <= 0 {
		return cur
	}
	per := (max + brightSteps/2) / brightSteps
	if per < 1 {
		per = 1
	}
	v := cur + steps*per
	if v < 0 {
		v = 0
	}
	if v > max {
		v = max
	}
	return v
}

// brightLevelStep is level (0..1) after steps presses, kept within lo..1.
func brightLevelStep(level float64, steps int, lo float64) float64 {
	v := level + float64(steps)/brightSteps
	if v < lo {
		v = lo
	}
	if v > 1 {
		v = 1
	}
	return v
}

// ddcGet is the DDC/CI request for VCP feature code (sent to chip 0x37 with 0x51 as the first byte).
func ddcGet(code byte) []byte {
	p := []byte{0x82, 0x01, code, 0}
	p[3] = 0x6E ^ p[0] ^ p[1] ^ p[2]
	return p
}

// ddcSet is the DDC/CI command that sets VCP feature code to v.
func ddcSet(code byte, v int) []byte {
	p := []byte{0x84, 0x03, code, byte(v >> 8), byte(v), 0}
	p[5] = 0x6E ^ 0x51 ^ p[0] ^ p[1] ^ p[2] ^ p[3] ^ p[4]
	return p
}

// ddcReply reads a monitor's 11-byte answer to ddcGet(code): its value now and its highest; ok false when the
// bytes are not such an answer (a cable's converter answers with whatever it last read).
func ddcReply(r []byte, code byte) (cur, max int, ok bool) {
	if len(r) < 11 || r[2] != 0x02 || r[3] != 0 || r[4] != code {
		return 0, 0, false
	}
	sum := byte(0x50)
	for _, b := range r[:10] {
		sum ^= b
	}
	if sum != r[10] {
		return 0, 0, false
	}
	max, cur = int(r[6])<<8|int(r[7]), int(r[8])<<8|int(r[9])
	return cur, max, max > 0
}

// edidIdent is the maker, model and serial numbers in an EDID's first 16 bytes, as CGDisplayVendorNumber and its
// siblings give them.
func edidIdent(e []byte) (vendor, model, serial uint32, ok bool) {
	if len(e) < 16 || e[0] != 0 || e[1] != 0xFF || e[7] != 0 {
		return 0, 0, 0, false
	}
	return uint32(e[8])<<8 | uint32(e[9]), uint32(e[10]) | uint32(e[11])<<8,
		uint32(e[12]) | uint32(e[13])<<8 | uint32(e[14])<<16 | uint32(e[15])<<24, true
}
