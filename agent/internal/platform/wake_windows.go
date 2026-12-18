// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"unsafe"
)

// WakeDisplay turns the monitors back on after ActScreenOff: a one-pixel mouse move there and back, which Windows
// treats as the user being back (SC_MONITORPOWER -1 no longer wakes them on Windows 10 and later).
func WakeDisplay() error {
	// The display and the system are asked for once as well: that lights the screen where the move is refused
	// (the sign-in screen), and starts the idle clocks over after a wake nobody was there for.
	procSetThreadExecutionState.Call(esSystemRequired | esDisplayRequired)
	in := [2]mouseIn{
		{Type: inputMouse, Mi: mouseInput{Dx: 1, Flags: mouseMove}},
		{Type: inputMouse, Mi: mouseInput{Dx: -1, Flags: mouseMove}},
	}
	n, _, e := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	if n != uintptr(len(in)) {
		return fmt.Errorf("SendInput blocked (locked screen or elevated window in front): %w", e)
	}
	return nil
}
