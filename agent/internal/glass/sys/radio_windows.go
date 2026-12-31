// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"log"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/platform"
)

// Wi-Fi and Bluetooth on and off: Windows.Devices.Radios, the switches of Windows' own quick settings.

var (
	iidIRadioStatics       = guid("5FB6A12E-67CB-46AE-AAE9-65919F86EFF4")
	iidIRadio              = guid("252118DF-B33E-416A-875F-1CF38AE2D83E")
	iidRadioChangedHandler = guid("FC6AA329-B586-5EBB-9E85-3F6B84EBDF18") // TypedEventHandler<Radio, Object>

	radioChanged = sync.OnceValue(func() *listener {
		return newListener(iidRadioChangedHandler, windows.NewCallback(func(this, sender, args uintptr) uintptr {
			report(partRadios)
			return 0
		}))
	})
)

const (
	slotGetRadios      = 6 // IRadioStatics
	slotRadioAsk       = 9
	slotRadioSet       = 6 // IRadio
	slotRadioWatch     = 7
	slotRadioUnwatch   = 8
	slotRadioState     = 9
	slotRadioKind      = 11
	radioWifi          = 1
	radioBluetooth     = 3
	radioOn            = 1
	radioOff           = 2
	radioDisabled      = 3
	radioAccessAllowed = 1
)

// watchedRadio is a radio whose changes are reported.
type watchedRadio struct {
	obj   unsafe.Pointer
	token int64
	kind  int32
}

type radios struct {
	mu   sync.Mutex
	list []watchedRadio
	told bool // that Windows doesn't answer is in the log
}

// refresh lists the radios anew and follows them.
func (r *radios) refresh() error {
	st, err := factory("Windows.Devices.Radios.Radio", &iidIRadioStatics)
	if err != nil {
		return err
	}
	defer release(st)
	op := object(st, slotGetRadios)
	if op == nil {
		return errNoAnswer
	}
	defer release(op)
	if err := await("GetRadiosAsync", op, 4*time.Second, nil); err != nil {
		return err
	}
	vec := object(op, slotResults)
	if vec == nil {
		return errNoAnswer
	}
	defer release(vec)
	r.free()
	each(vec, 32, func(item unsafe.Pointer) {
		o, err := query(item, &iidIRadio)
		if err != nil {
			return
		}
		w := watchedRadio{obj: o, kind: number(o, slotRadioKind)}
		if w.kind != radioWifi && w.kind != radioBluetooth {
			release(o)
			return
		}
		call(o, slotRadioWatch, radioChanged().ptr(), uintptr(unsafe.Pointer(&w.token)))
		r.list = append(r.list, w)
	})
	return nil
}

func (r *radios) free() {
	for _, w := range r.list {
		if w.token != 0 {
			call(w.obj, slotRadioUnwatch, uintptr(w.token))
		}
		release(w.obj)
	}
	r.list = nil
}

func (r *radios) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.free()
}

// read says what there is. When Windows doesn't answer, the radios known before are asked, then what else knows of them; a radio
// that nothing speaks of is unread then.
func (r *radios) read() (wifi, bt radio) {
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.refresh()
	if err != nil && !r.told {
		r.told = true
		log.Printf("glass: Windows doesn't list its radios: %v", err)
	}
	for _, w := range r.list {
		to := &wifi
		if w.kind == radioBluetooth {
			to = &bt
		}
		s := number(w.obj, slotRadioState)
		to.blocked = s == radioDisabled && (!to.present || to.blocked)
		to.present = true
		to.on = to.on || s == radioOn
	}
	if !wifi.present {
		wifi = unlisted(wlanRadio())
	}
	if !bt.present && err != nil {
		if platform.BluetoothRadioAddr() != "" { // it is only found while it is on
			bt = radio{present: true, on: true}
		} else {
			bt.unread = true
		}
	}
	return wifi, bt
}

// set switches a radio. Wi-Fi also has its own way, for when this one doesn't answer; not when Windows says no: that is the user's choice.
func (r *radios) set(kind int32, on bool) error {
	err := r.setListed(kind, on)
	if err == nil || err == errRadioDenied {
		return err
	}
	if kind == radioWifi && setWlanRadio(on) == nil {
		return nil
	}
	return errRadioStays
}

var (
	errRadioDenied = errors.New("Windows doesn't let apps switch radios (Settings, Privacy & security, Radios)")
	errRadioStays  = errors.New("Windows didn't switch it. Its own settings can")
)

func (r *radios) setListed(kind int32, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.list) == 0 {
		if err := r.refresh(); err != nil {
			return err
		}
	}
	st, err := factory("Windows.Devices.Radios.Radio", &iidIRadioStatics)
	if err != nil {
		return err
	}
	defer release(st)
	if err := radioAccess("RequestAccessAsync", object(st, slotRadioAsk)); err != nil {
		return err
	}
	to := uintptr(radioOff)
	if on {
		to = radioOn
	}
	found := false
	for _, w := range r.list {
		if w.kind != kind {
			continue
		}
		found = true
		var op unsafe.Pointer
		if err := check("SetStateAsync", call(w.obj, slotRadioSet, to, uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		if err := radioAccess("SetStateAsync", op); err != nil {
			return err
		}
	}
	if !found {
		return errors.New("this PC has no such radio")
	}
	return nil
}

func radioAccess(what string, op unsafe.Pointer) error {
	if op == nil {
		return errNoAnswer
	}
	defer release(op)
	if err := await(what, op, 10*time.Second, nil); err != nil {
		return err
	}
	if number(op, slotResults) != radioAccessAllowed {
		return errRadioDenied
	}
	return nil
}

// airplane reads Windows' airplane mode, which has no API.
func airplane() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\RadioManagement\SystemRadioState`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("")
	return err == nil && v == 1
}
