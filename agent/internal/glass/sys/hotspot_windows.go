// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"time"
	"unsafe"

	"orbit/internal/platform"
)

// Sharing this PC's connection: NetworkOperatorTetheringManager, the switch behind Windows' "Mobile hotspot".

var (
	iidINetworkInformationStatics = guid("5074F851-950D-4165-9C15-365619481EEA")
	iidITetheringStatics2         = guid("5B235412-35F0-49E7-9B08-16D278FBAA42")

	errNoHotspot = errors.New("Windows can't share a connection now. Its own settings say why")
)

const (
	slotInternetProfile = 7 // INetworkInformationStatics
	slotTetherAble      = 6 // INetworkOperatorTetheringManagerStatics2
	slotTetherOf        = 7
	slotTetherState     = 8 // INetworkOperatorTetheringManager
	slotTetherStart     = 11
	slotTetherStop      = 12
	slotTetherStatus    = 6 // INetworkOperatorTetheringOperationResult

	tetherAble      = 0
	tetherOn        = 1
	tetherOff       = 2
	tetherSuccess   = 0
	tetherAlreadyOn = 9
)

// tethering runs f with the manager of the connection to the internet. Without one there is nothing to share. The Store package lacks the
// capability that Microsoft's documentation asks of packages for this (wiFiControl), so it leaves it to Windows' page.
func tethering(f func(m unsafe.Pointer) error) error {
	if platform.Packaged() {
		return errNoHotspot
	}
	info, err := factory("Windows.Networking.Connectivity.NetworkInformation", &iidINetworkInformationStatics)
	if err != nil {
		return err
	}
	defer release(info)
	profile := object(info, slotInternetProfile)
	if profile == nil {
		return errNoHotspot
	}
	defer release(profile)
	st, err := factory("Windows.Networking.NetworkOperators.NetworkOperatorTetheringManager", &iidITetheringStatics2)
	if err != nil {
		return err
	}
	defer release(st)
	able := int32(-1)
	if err := check("GetTetheringCapability", call(st, slotTetherAble, uintptr(profile), uintptr(unsafe.Pointer(&able)))); err != nil {
		return err
	}
	if able != tetherAble {
		return errNoHotspot
	}
	var m unsafe.Pointer
	if err := check("CreateFromConnectionProfile", call(st, slotTetherOf, uintptr(profile), uintptr(unsafe.Pointer(&m)))); err != nil {
		return err
	}
	if m == nil {
		return errNoAnswer
	}
	defer release(m)
	return f(m)
}

func readHotspot() (h hotspot) {
	_ = tethering(func(m unsafe.Pointer) error {
		switch number(m, slotTetherState) {
		case tetherOn:
			h = hotspot{ok: true, on: true}
		case tetherOff:
			h = hotspot{ok: true}
		}
		return nil
	})
	return h
}

func setHotspot(on bool, halt <-chan struct{}) error {
	err := tethering(func(m unsafe.Pointer) error {
		slot := slotTetherStop
		if on {
			slot = slotTetherStart
		}
		op := object(m, slot)
		if op == nil {
			return errNoAnswer
		}
		if err := await("Tethering", op, 20*time.Second, halt); err != nil {
			if err != ErrStopped { // else it still runs, and one object stays with it
				release(op)
			}
			return err
		}
		defer release(op)
		res := object(op, slotResults)
		if res == nil {
			return errNoAnswer
		}
		defer release(res)
		if st := number(res, slotTetherStatus); st != tetherSuccess && !(on && st == tetherAlreadyOn) {
			return errNoHotspot
		}
		return nil
	})
	if err != nil && err != ErrStopped {
		return errNoHotspot
	}
	return err
}
