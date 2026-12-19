// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// See screenbright.go. On Windows a monitor's backlight is reached with the monitor configuration functions
// (dxva2.dll: DDC/CI over the display cable). They work in the signed-in session only. A laptop's own panel isn't
// reached this way; it is left alone for now.

var (
	dxva2                          = windows.NewLazySystemDLL("dxva2.dll")
	procGetNumberOfPhysicalMonitor = dxva2.NewProc("GetNumberOfPhysicalMonitorsFromHMONITOR")
	procGetPhysicalMonitors        = dxva2.NewProc("GetPhysicalMonitorsFromHMONITOR")
	procDestroyPhysicalMonitors    = dxva2.NewProc("DestroyPhysicalMonitors")
	procGetVCPFeature              = dxva2.NewProc("GetVCPFeatureAndVCPFeatureReply")
	procSetVCPFeature              = dxva2.NewProc("SetVCPFeature")
)

type physicalMonitor struct {
	h    windows.Handle
	desc [128]uint16
}

// winBrightScreen is what a monitor last said, by its HMONITOR.
type winBrightScreen struct {
	cur, max int
	at       time.Time
}

var winBright struct {
	mu      sync.Mutex
	screens map[uintptr]*winBrightScreen
}

// winBrightFresh: a monitor's value is asked for again after this long (its own buttons may have changed it).
const winBrightFresh = time.Minute

const vcpBrightness = 0x10

// WatchBrightKeys: a PC's brightness keys are its firmware's; Windows shows them to nobody.
func WatchBrightKeys(take func(up bool) bool) (stop func(), err error) { return nil, ErrUnsupported }

// ScreenBrightOwn: see WatchBrightKeys.
func ScreenBrightOwn() bool { return true }

// ScreenDimRestore: a monitor keeps its own backlight setting, and no picture is dimmed in software here.
func ScreenDimRestore(levels map[string]float64) {}

// ScreenBrightStep moves the monitor under the pointer by steps sixteenths of its range.
func ScreenBrightStep(steps int) (BrightResult, error) {
	if dxva2.Load() != nil || procGetVCPFeature.Find() != nil || procSetVCPFeature.Find() != nil {
		return BrightResult{}, ErrUnsupported
	}
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2) // MONITOR_DEFAULTTONEAREST
	if mon == 0 {
		return BrightResult{}, errors.New("the pointer is on no screen")
	}
	var n uint32
	if r, _, _ := procGetNumberOfPhysicalMonitor.Call(mon, uintptr(unsafe.Pointer(&n))); r == 0 || n == 0 {
		return BrightResult{}, errors.New("Windows names no monitor behind this screen")
	}
	phys := make([]physicalMonitor, n)
	if r, _, e := procGetPhysicalMonitors.Call(mon, uintptr(n), uintptr(unsafe.Pointer(&phys[0]))); r == 0 {
		return BrightResult{}, e
	}
	defer procDestroyPhysicalMonitors.Call(uintptr(n), uintptr(unsafe.Pointer(&phys[0])))
	winBright.mu.Lock()
	defer winBright.mu.Unlock()
	if winBright.screens == nil {
		winBright.screens = map[uintptr]*winBrightScreen{}
	}
	h := uintptr(phys[0].h)
	sc := winBright.screens[mon]
	if sc == nil || time.Since(sc.at) > winBrightFresh {
		var typ, cur, max uint32
		ok := false
		for i := 0; i < 3 && !ok; i++ {
			r, _, _ := procGetVCPFeature.Call(h, vcpBrightness, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&cur)), uintptr(unsafe.Pointer(&max)))
			ok = r != 0 && max > 0
		}
		if !ok {
			delete(winBright.screens, mon)
			return BrightResult{}, errors.New("this monitor doesn't answer brightness commands (DDC/CI off in its menu, or a cable that drops them)")
		}
		sc = &winBrightScreen{cur: int(cur), max: int(max)}
		winBright.screens[mon] = sc
	}
	v := brightDDCStep(sc.cur, sc.max, steps)
	// A monitor busy with the last command drops one now and then ("an error occurred while transmitting data to
	// the device on the I2C bus"): it takes it a moment later.
	var set uintptr
	var e error
	for i := 0; i < 4 && set == 0; i++ {
		if i > 0 {
			time.Sleep(60 * time.Millisecond)
		}
		set, _, e = procSetVCPFeature.Call(h, vcpBrightness, uintptr(v))
	}
	if set == 0 {
		delete(winBright.screens, mon)
		return BrightResult{}, e
	}
	sc.cur, sc.at = v, time.Now()
	return BrightResult{Screen: winMonitorName(mon), Level: float64(v) / float64(sc.max), How: BrightDDC, at: mon}, nil
}

// winMonitorName is the monitor's own name behind display monitor mon ("LG ULTRAGEAR"), "" when Windows has none.
func winMonitorName(mon uintptr) string {
	var mi struct {
		size     uint32
		monitor  rect
		work     rect
		flags    uint32
		szDevice [32]uint16
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	if r, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return ""
	}
	var dd struct {
		cb           uint32
		DeviceName   [32]uint16
		DeviceString [128]uint16
		StateFlags   uint32
		DeviceID     [128]uint16
		DeviceKey    [128]uint16
	}
	dd.cb = uint32(unsafe.Sizeof(dd))
	if r, _, _ := procEnumDisplayDevicesBright.Call(uintptr(unsafe.Pointer(&mi.szDevice[0])), 0, uintptr(unsafe.Pointer(&dd)), 0); r == 0 {
		return ""
	}
	if name := windows.UTF16ToString(dd.DeviceString[:]); name != "Generic PnP Monitor" {
		return name
	}
	return ""
}

var procEnumDisplayDevicesBright = windows.NewLazySystemDLL("user32.dll").NewProc("EnumDisplayDevicesW")

// SetVolumeKeys: this system's volume keys aren't watched.
func SetVolumeKeys(take func(step int) bool) {}
