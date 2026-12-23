// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package powersave

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// powrprof.dll, per-user calls (no admin). PowerGetEffectiveOverlayScheme and PowerSetActiveOverlayScheme are
// undocumented but exported since Windows 10 1709 and used by the Settings power mode slider:
//
//	DWORD PowerGetEffectiveOverlayScheme(GUID *overlay)
//	DWORD PowerSetActiveOverlayScheme(GUID overlay)      // by value: see overlayArgs
var (
	powrprof                = windows.NewLazySystemDLL("powrprof.dll")
	procGetActiveScheme     = powrprof.NewProc("PowerGetActiveScheme")
	procSetActiveScheme     = powrprof.NewProc("PowerSetActiveScheme")
	procReadFriendlyName    = powrprof.NewProc("PowerReadFriendlyName")
	procGetEffectiveOverlay = powrprof.NewProc("PowerGetEffectiveOverlayScheme")
	procSetActiveOverlay    = powrprof.NewProc("PowerSetActiveOverlayScheme")
	procReadACValueIndex    = powrprof.NewProc("PowerReadACValueIndex")
	procReadDCValueIndex    = powrprof.NewProc("PowerReadDCValueIndex")
	procWriteACValueIndex   = powrprof.NewProc("PowerWriteACValueIndex")
	procWriteDCValueIndex   = powrprof.NewProc("PowerWriteDCValueIndex")
)

func init() {
	sys = api{
		activeScheme:    activeScheme,
		setActiveScheme: setActiveScheme,
		schemeExists:    schemeExists,
		overlay:         effectiveOverlay,
		setOverlay:      setOverlay,
		readES:          readES,
		writeES:         writeES,
		systemOn:        batterySaverOn,
	}
}

var procGetSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

// batterySaverOn: SYSTEM_POWER_STATUS.SystemStatusFlag 1 = battery saver (Windows 11: energy saver) is on.
func batterySaverOn() (bool, error) {
	var st struct {
		ACLineStatus, BatteryFlag, BatteryLifePercent, SystemStatusFlag byte
		BatteryLifeTime, BatteryFullLifeTime                            uint32
	}
	if r, _, e := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&st))); r == 0 {
		return false, fmt.Errorf("GetSystemPowerStatus: %w", e)
	}
	return st.SystemStatusFlag&1 != 0, nil
}

func parseGUID(s string) (windows.GUID, error) {
	return windows.GUIDFromString("{" + s + "}")
}

func guidString(g windows.GUID) string {
	return strings.ToLower(strings.Trim(g.String(), "{}"))
}

// call runs a powrprof function that returns a Win32 error code. uintptrescapes keeps out parameters passed as
// uintptr on the heap during the call (a stack copy would otherwise leave them unwritten, e.g. a nil GUID).
//
//go:uintptrescapes
func call(p *windows.LazyProc, args ...uintptr) error {
	if err := p.Find(); err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	if r, _, _ := p.Call(args...); r != 0 {
		return fmt.Errorf("%s: %w", p.Name, syscall.Errno(r))
	}
	return nil
}

func activeScheme() (string, error) {
	var g *windows.GUID
	if err := call(procGetActiveScheme, 0, uintptr(unsafe.Pointer(&g))); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(g)))
	return guidString(*g), nil
}

func setActiveScheme(scheme string) error {
	g, err := parseGUID(scheme)
	if err != nil {
		return err
	}
	return call(procSetActiveScheme, 0, uintptr(unsafe.Pointer(&g)))
}

// schemeExists asks for the plan's name size: ERROR_FILE_NOT_FOUND when there is no such plan.
func schemeExists(scheme string) bool {
	g, err := parseGUID(scheme)
	if err != nil {
		return false
	}
	var size uint32
	err = call(procReadFriendlyName, 0, uintptr(unsafe.Pointer(&g)), 0, 0, 0, uintptr(unsafe.Pointer(&size)))
	return err == nil || errors.Is(err, windows.ERROR_MORE_DATA)
}

func effectiveOverlay() (string, error) {
	var g windows.GUID
	if err := call(procGetEffectiveOverlay, uintptr(unsafe.Pointer(&g))); err != nil {
		return "", err
	}
	return guidString(g), nil
}

func setOverlay(overlay string) error {
	g, err := parseGUID(overlay)
	if err != nil {
		return err
	}
	err = call(procSetActiveOverlay, overlayArgs(&g)...)
	runtime.KeepAlive(&g)
	return err
}

func esGUIDs(scheme string) (s, sub, set windows.GUID, err error) {
	if s, err = parseGUID(scheme); err != nil {
		return
	}
	if sub, err = parseGUID(SubEnergySaver); err != nil {
		return
	}
	set, err = parseGUID(ESBattThreshold)
	return
}

func readES(scheme string, ac bool) (uint32, error) {
	s, sub, set, err := esGUIDs(scheme)
	if err != nil {
		return 0, err
	}
	p := procReadDCValueIndex
	if ac {
		p = procReadACValueIndex
	}
	var v uint32
	err = call(p, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&sub)), uintptr(unsafe.Pointer(&set)), uintptr(unsafe.Pointer(&v)))
	return v, err
}

func writeES(scheme string, ac bool, value uint32) error {
	s, sub, set, err := esGUIDs(scheme)
	if err != nil {
		return err
	}
	p := procWriteDCValueIndex
	if ac {
		p = procWriteACValueIndex
	}
	return call(p, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&sub)), uintptr(unsafe.Pointer(&set)), uintptr(value))
}

// ---- for Coding mode (internal/codingmode): any setting of a plan, per user like the ones above ----------------

// ActiveScheme is the active power plan's GUID.
func ActiveScheme() (string, error) { return activeScheme() }

// ApplyScheme makes scheme active (again: values written to the active plan take effect).
func ApplyScheme(scheme string) error { return setActiveScheme(scheme) }

func valueGUIDs(scheme, sub, setting string) (s, b, v windows.GUID, err error) {
	if s, err = parseGUID(scheme); err != nil {
		return
	}
	if b, err = parseGUID(sub); err != nil {
		return
	}
	v, err = parseGUID(setting)
	return
}

// ReadValue reads a setting's AC (plugged in) or DC (battery) value index on scheme.
func ReadValue(scheme, sub, setting string, ac bool) (uint32, error) {
	s, b, set, err := valueGUIDs(scheme, sub, setting)
	if err != nil {
		return 0, err
	}
	p := procReadDCValueIndex
	if ac {
		p = procReadACValueIndex
	}
	var v uint32
	err = call(p, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&set)), uintptr(unsafe.Pointer(&v)))
	return v, err
}

// WriteValue writes a setting's AC or DC value index on scheme (it takes effect once the plan is applied again). A
// refusal wraps windows.ERROR_ACCESS_DENIED.
func WriteValue(scheme, sub, setting string, ac bool, value uint32) error {
	s, b, set, err := valueGUIDs(scheme, sub, setting)
	if err != nil {
		return err
	}
	p := procWriteDCValueIndex
	if ac {
		p = procWriteACValueIndex
	}
	return call(p, 0, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&set)), uintptr(value))
}
