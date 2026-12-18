// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

package platform

import (
	"image"
	"time"

	"orbit/internal/sharemouse"
)

// Sharing this PC's own mouse and keyboard: Windows (sharemouse_windows.go), macOS (sharemouse_darwin.go) and Linux
// (sharemouse_linux.go). Anything else can't share; receiving another PC's mouse works where SendInputEvents does.

// Smooth scrolling between PCs (PROTOCOL 51.5, "wheel" with "p"). ShareFineNotch is how many wheel notches one unit
// of this system's own smooth scrolling is (what its capture puts in a fine EvWheel); FineWheelPerNotch is how many
// of SendInputEvents' "wheel" units make a notch here (0: it only takes whole notches).
const (
	ShareFineNotch    = 1.0
	FineWheelPerNotch = 0
)

func ShareTuckPointer()                                      {}
func ShareMouseSupported() bool                              { return false }
func SharePointer() (image.Point, bool, bool)                { return image.Point{}, false, false }
func NewShareRaw() (ShareRaw, error)                         { return nil, ErrUnsupported }
func ShareBlocked() string                                   { return "" }
func SetPointer(image.Point)                                 {}
func ShareHealth() (locked, admin bool, lastInput time.Time) { return false, false, time.Time{} }
func ShareModifiers() (ctrl, alt bool)                       { return false, false }
func ShareCapsLock() bool                                    { return false }
func ShareHow() string                                       { return ShareHowEdge }
func ShareNeeds() []ShareNeed                                { return nil }
func ShareFix(string) error                                  { return ErrUnsupported }
func ShareJumps(func(side string)) (stop func(), err error)  { return nil, ErrUnsupported }

func ShareCapture(*sharemouse.HookFilter, image.Point) (func(), error) { return nil, ErrUnsupported }

// CanArrangeMonitors, ArrangeMonitors: moving this PC's own displays from Orbit is a Mac's for now.
func CanArrangeMonitors() bool { return false }

// ArrangeMonitors: see CanArrangeMonitors.
func ArrangeMonitors(map[int]image.Point) error { return ErrUnsupported }
