// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Do Not Disturb on Windows (docs/SYNC.md 4, docs/TRANSPARENCY.md "Do Not Disturb").
//
// Windows documents no API that reads or switches the Do not disturb toggle (Focus assist on Windows 10). Orbit
// reads it from several sources and switches it through the first route that works, in this order:
//
//  1. Switch: the shell's out-of-process QuietHoursSettings COM server (CLSID f53321fa-…, interface
//     IQuietHoursSettings 6bff4732-…, undocumented). It is what Settings and the notification centre's bell use on
//     Windows 10 and 11 (24H2's Do not disturb toggle included). Its UserSelectedProfile is
//     "Microsoft.QuietHoursProfile.Unrestricted" (off), ".PriorityOnly" (Do not disturb) or ".AlarmsOnly". Orbit
//     sets PriorityOnly / Unrestricted — the same call the bell makes — and reads it back to check it applied.
//  2. Switch (Windows 11 22H2+, documented): Windows.UI.Shell.FocusSessionManager. Starting a focus session turns
//     Do not disturb on (Settings > System > Focus, "Turn on do not disturb", on by default) for the user's focus
//     length; ending it turns it off. Used only when route 1 is missing; Orbit checks that DND really came on and
//     ends the session again if it didn't (the user switched that option off).
//  3. Neither: DNDSettable is false. When another device turns DND on, Orbit then only silences its own toasts on
//     this PC (server/sync.go) and says so in the settings row.
//
// Reading (DNDState): FocusSessionManager.IsFocusActive; the COM profile above plus the documented
// SHQueryUserNotificationState QUNS_QUIET_TIME (scheduled hours). Without the COM server: the shell's WNF state
// WNF_SHEL_QUIETHOURS_ACTIVE_PROFILE_CHANGED, read with NtQueryWnfStateData (read-only; a DWORD, the active
// profile, which also counts automatic rules such as gaming or a full-screen app, so it isn't used while the COM
// profile can be read), else QUNS_QUIET_TIME alone. Nothing is written to the
// registry. Publishing the WNF state is ignored by Windows 11's shell, and the CloudStore blob doesn't apply live,
// so neither is used to switch.

const qunsQuietTime = 6 // QUNS_QUIET_TIME

const (
	quietProfileOff = "Microsoft.QuietHoursProfile.Unrestricted"
	quietProfileOn  = "Microsoft.QuietHoursProfile.PriorityOnly"

	slotQHGetUserSelectedProfile = 3 // IQuietHoursSettings
	slotQHSetUserSelectedProfile = 4
	clsctxLocalServerDND         = 4

	// WNF_SHEL_QUIETHOURS_ACTIVE_PROFILE_CHANGED; its data is a DWORD: 0 off, 1 priority only, 2 alarms only.
	wnfShelQuietHoursActiveProfile = 0x0d83063ea3bf1c75

	slotFocusStaticsGetDefault   = 6 // IFocusSessionManagerStatics
	slotFocusStaticsIsSupported  = 7
	slotFocusIsFocusActive       = 6 // IFocusSessionManager
	slotFocusTryStartSession     = 8
	slotFocusDeactivateFocus     = 10
	focusSessionManagerClassName = "Windows.UI.Shell.FocusSessionManager"

	dndRouteQuietHours = "quiethours"
	dndRouteFocus      = "focus"
)

var (
	procQueryNotificationStateDND = windows.NewLazySystemDLL("shell32.dll").NewProc("SHQueryUserNotificationState")
	procCoTaskMemFreeDND          = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree")
	procNtQueryWnfStateData       = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryWnfStateData")

	clsidQuietHoursSettings        = mustGUID("{F53321FA-34F8-4B7F-B9A3-361877CB94CF}")
	iidIQuietHoursSettings         = mustGUID("{6BFF4732-81EC-4FFB-AE67-B6C1BC29631F}")
	iidIFocusSessionManagerStatics = mustGUID("{834DF764-CB9A-5D0A-AA9F-73DF4F249395}")
	errDNDNotApplied               = errors.New("Windows didn't apply the Do Not Disturb change")
	errDNDNotFromFocus             = errors.New("Do Not Disturb wasn't turned on by a focus session, so Orbithread can't turn it off here")

	dndRouteMu  sync.Mutex
	dndRouteSel string
	dndRouteTry time.Time
)

// DNDState: the user-selected profile where the QuietHoursSettings server answers, plus scheduled quiet time
// (QUNS_QUIET_TIME). Without that server, the shell's active profile from WNF (which also counts automatic rules such
// as gaming or a full-screen app), else QUNS_QUIET_TIME alone. A running focus session counts in every case.
func DNDState() (on, ok bool) {
	if fa, sup := focusSessionActive(); sup && fa {
		return true, true
	}
	if p, err := quietProfile(); err == nil {
		if p != quietProfileOff {
			return true, true
		}
		st, err := quietNotificationState()
		return err == nil && st == qunsQuietTime, true
	}
	if w, err := wnfQuietProfile(); err == nil {
		return w != 0, true
	}
	if st, err := quietNotificationState(); err == nil {
		return st == qunsQuietTime, true
	}
	return false, false
}

// DNDSettable: a switching route answered. A failure is retried after a minute (Orbit may start with Windows
// before the shell is up).
func DNDSettable() bool { return dndRoute() != "" }

// dndRoute picks the switching route ("" = none), see the top of this file.
func dndRoute() string {
	dndRouteMu.Lock()
	defer dndRouteMu.Unlock()
	if dndRouteSel == "" && time.Since(dndRouteTry) >= time.Minute {
		dndRouteTry = time.Now()
		if _, err := quietProfile(); err == nil {
			dndRouteSel = dndRouteQuietHours
		} else if _, sup := focusSessionActive(); sup {
			dndRouteSel = dndRouteFocus
		}
	}
	return dndRouteSel
}

func SetDND(on bool) error {
	switch dndRoute() {
	case dndRouteQuietHours:
		return setQuietProfile(on)
	case dndRouteFocus:
		return setFocusSession(on)
	}
	return ErrUnsupported
}

func setQuietProfile(on bool) error {
	want := quietProfileOff
	if on {
		want = quietProfileOn
	}
	return withQuietHours(func(qh unsafe.Pointer) error {
		if err := hrErr("IQuietHoursSettings.SetUserSelectedProfile",
			comCall(qh, slotQHSetUserSelectedProfile, uintptr(unsafe.Pointer(wstr(want))))); err != nil {
			return err
		}
		if p, err := getQuietProfile(qh); err == nil && (p != quietProfileOff) != on {
			return errDNDNotApplied
		}
		return nil
	})
}

func quietProfile() (p string, err error) {
	err = withQuietHours(func(qh unsafe.Pointer) error {
		p, err = getQuietProfile(qh)
		return err
	})
	return p, err
}

func getQuietProfile(qh unsafe.Pointer) (string, error) {
	var s *uint16
	if err := hrErr("IQuietHoursSettings.GetUserSelectedProfile",
		comCall(qh, slotQHGetUserSelectedProfile, uintptr(unsafe.Pointer(&s)))); err != nil {
		return "", err
	}
	defer procCoTaskMemFreeDND.Call(uintptr(unsafe.Pointer(s)))
	return windows.UTF16PtrToString(s), nil
}

func withQuietHours(f func(qh unsafe.Pointer) error) error {
	return withCOM(func() error {
		var qh unsafe.Pointer
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidQuietHoursSettings)), 0, clsctxLocalServerDND,
			uintptr(unsafe.Pointer(&iidIQuietHoursSettings)), uintptr(unsafe.Pointer(&qh)))
		if err := hrErr("CoCreateInstance(QuietHoursSettings)", hr); err != nil {
			return err
		}
		defer release(qh)
		return f(qh)
	})
}

// wnfQuietProfile reads the shell's active quiet-hours profile (0 = off) from its WNF state. Read-only.
func wnfQuietProfile() (uint32, error) {
	if err := procNtQueryWnfStateData.Find(); err != nil {
		return 0, err
	}
	name := uint64(wnfShelQuietHoursActiveProfile)
	var stamp, v uint32
	size := uint32(unsafe.Sizeof(v))
	st, _, _ := procNtQueryWnfStateData.Call(uintptr(unsafe.Pointer(&name)), 0, 0,
		uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&size)))
	if int32(st) < 0 {
		return 0, windows.NTStatus(st)
	}
	if size < uint32(unsafe.Sizeof(v)) {
		return 0, nil // never published since boot: off
	}
	return v, nil
}

func quietNotificationState() (int32, error) {
	if err := procQueryNotificationStateDND.Find(); err != nil {
		return 0, err
	}
	var st int32
	hr, _, _ := procQueryNotificationStateDND.Call(uintptr(unsafe.Pointer(&st)))
	return st, hrErr("SHQueryUserNotificationState", hr)
}

// withFocusSessions runs f with the default FocusSessionManager; supported is false where Windows has none
// (Windows 10, 11 before 22H2, or IsSupported false).
func withFocusSessions(f func(m unsafe.Pointer) error) (supported bool, err error) {
	err = withCOM(func() error {
		st, err := activationFactory(focusSessionManagerClassName, &iidIFocusSessionManagerStatics)
		if err != nil {
			return err
		}
		defer release(st)
		var sup bool
		if err := hrErr("FocusSessionManager.IsSupported", comCall(st, slotFocusStaticsIsSupported, uintptr(unsafe.Pointer(&sup)))); err != nil || !sup {
			return errors.Join(err, ErrUnsupported)
		}
		var m unsafe.Pointer
		if err := hrErr("FocusSessionManager.GetDefault", comCall(st, slotFocusStaticsGetDefault, uintptr(unsafe.Pointer(&m)))); err != nil {
			return err
		}
		if m == nil {
			return ErrUnsupported
		}
		defer release(m)
		supported = true
		return f(m)
	})
	return supported, err
}

func focusActive(m unsafe.Pointer) (bool, error) {
	var a bool
	return a, hrErr("FocusSessionManager.IsFocusActive", comCall(m, slotFocusIsFocusActive, uintptr(unsafe.Pointer(&a))))
}

// focusSessionActive: a focus session is running; supported = FocusSessionManager answered.
func focusSessionActive() (active, supported bool) {
	sup, err := withFocusSessions(func(m unsafe.Pointer) error {
		var err error
		active, err = focusActive(m)
		return err
	})
	return active, sup && err == nil
}

func setFocusSession(on bool) error {
	_, err := withFocusSessions(func(m unsafe.Pointer) error {
		active, err := focusActive(m)
		if err != nil {
			return err
		}
		if !on {
			if !active {
				if dndOnNow() {
					return errDNDNotFromFocus
				}
				return nil
			}
			return hrErr("FocusSessionManager.DeactivateFocus", comCall(m, slotFocusDeactivateFocus))
		}
		if !active {
			var s unsafe.Pointer
			if err := hrErr("FocusSessionManager.TryStartFocusSession", comCall(m, slotFocusTryStartSession, uintptr(unsafe.Pointer(&s)))); err != nil {
				return err
			}
			if s == nil {
				return errDNDNotApplied
			}
			release(s)
		}
		// The shell applies the focus session's Do not disturb a moment later.
		for range 10 {
			if dndOnNow() {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !active {
			comCall(m, slotFocusDeactivateFocus) // DND stays off with focus: don't leave a session Orbit started for nothing
		}
		return errDNDNotApplied
	})
	return err
}

// dndOnNow: the shell's active profile or notification state says DND (no focus-session check: used inside
// withFocusSessions).
func dndOnNow() bool {
	if w, err := wnfQuietProfile(); err == nil && w != 0 {
		return true
	}
	st, err := quietNotificationState()
	return err == nil && st == qunsQuietTime
}
