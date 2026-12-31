// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"math"
	"time"
	"unsafe"

	"orbit/internal/model"
)

// What the glass shell (internal/glass/sys) needs of this package beyond its other callers.

// ShortcutInfo is where a .lnk leads and the AppUserModelID it names ("" none). The target is not looked for.
func ShortcutInfo(lnk string) (target, appID string, err error) {
	i, err := readShortcut(lnk)
	return i.target, i.appID, err
}

// NetworkNow is Network without its cache, for a caller Windows just told of a change.
func NetworkNow() model.Network {
	netCache.Lock()
	netCache.at = time.Time{}
	netCache.Unlock()
	return Network()
}

// ScreenBright is the main monitor's backlight, 0 to 1. It is asked over its cable, some 50 ms, and only when ask is
// set: else it is what the monitor last said to anyone, with ok false when it never did. A laptop's own panel isn't
// reached this way.
func ScreenBright(ask bool) (level float64, ok bool) {
	mon := mainMonitor()
	if !ask {
		winBright.mu.Lock()
		defer winBright.mu.Unlock()
		if sc := winBright.screens[mon]; sc != nil {
			return float64(sc.cur) / float64(sc.max), true
		}
		return 0, false
	}
	err := withMonitor(mon, func(h uintptr) error {
		sc, err := askMonitor(mon, h)
		if err == nil {
			level = float64(sc.cur) / float64(sc.max)
		}
		return err
	})
	return level, err == nil
}

// SetScreenBright sets the main monitor's backlight.
func SetScreenBright(level float64) error {
	level = min(max(level, 0), 1)
	mon := mainMonitor()
	return withMonitor(mon, func(h uintptr) error {
		sc := winBright.screens[mon]
		if sc == nil {
			var err error
			if sc, err = askMonitor(mon, h); err != nil {
				return err
			}
		}
		v := int(math.Round(level * float64(sc.max)))
		if v == sc.cur && time.Since(sc.at) < winBrightFresh {
			return nil
		}
		var set uintptr
		var e error
		for i := 0; i < 4 && set == 0; i++ { // a busy monitor drops a command now and then, as in ScreenBrightStep
			if i > 0 {
				time.Sleep(60 * time.Millisecond)
			}
			set, _, e = procSetVCPFeature.Call(h, vcpBrightness, uintptr(v))
		}
		if set == 0 {
			delete(winBright.screens, mon)
			return e
		}
		sc.cur, sc.at = v, time.Now()
		return nil
	})
}

func mainMonitor() uintptr {
	mon, _, _ := procMonitorFromPoint.Call(0, 1) // MONITOR_DEFAULTTOPRIMARY
	return mon
}

// withMonitor runs f with the monitor's DDC/CI handle, one caller at a time (winBright.mu is held).
func withMonitor(mon uintptr, f func(h uintptr) error) error {
	if dxva2.Load() != nil || procGetVCPFeature.Find() != nil || procSetVCPFeature.Find() != nil {
		return ErrUnsupported
	}
	var n uint32
	if r, _, _ := procGetNumberOfPhysicalMonitor.Call(mon, uintptr(unsafe.Pointer(&n))); r == 0 || n == 0 {
		return errors.New("Windows names no monitor behind this screen")
	}
	phys := make([]physicalMonitor, n)
	if r, _, e := procGetPhysicalMonitors.Call(mon, uintptr(n), uintptr(unsafe.Pointer(&phys[0]))); r == 0 {
		return e
	}
	defer procDestroyPhysicalMonitors.Call(uintptr(n), uintptr(unsafe.Pointer(&phys[0])))
	winBright.mu.Lock()
	defer winBright.mu.Unlock()
	return f(uintptr(phys[0].h))
}

// askMonitor reads the backlight and remembers it. winBright.mu is held.
func askMonitor(mon, h uintptr) (*winBrightScreen, error) {
	var typ, cur, top uint32
	for i := 0; i < 3; i++ {
		r, _, _ := procGetVCPFeature.Call(h, vcpBrightness, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&cur)), uintptr(unsafe.Pointer(&top)))
		if r != 0 && top > 0 {
			if winBright.screens == nil {
				winBright.screens = map[uintptr]*winBrightScreen{}
			}
			sc := &winBrightScreen{cur: int(min(cur, top)), max: int(top), at: time.Now()}
			winBright.screens[mon] = sc
			return sc, nil
		}
	}
	delete(winBright.screens, mon)
	return nil, errors.New("this monitor doesn't answer brightness commands")
}
