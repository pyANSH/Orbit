// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package audio

import (
	"errors"
	"math"
	"runtime"
	"unsafe"
)

// IAudioEndpointVolume on the default render endpoint (eConsole), PROTOCOL 16.

var iidIAudioEndpointVolume = mustGUID("{5CDF2C82-841E-4546-9722-0CF74078229A}")

// IAudioEndpointVolume vtable (endpointvolume.h).
const (
	slotEVSetMasterVolumeLevelScalar = 7
	slotEVGetMasterVolumeLevelScalar = 9
	slotEVSetMute                    = 14
	slotEVGetMute                    = 15
	slotEVGetVolumeStepInfo          = 16
	slotEVVolumeStepUp               = 17
	slotEVVolumeStepDown             = 18
)

// withEndpointVolume runs f with the default render endpoint's IAudioEndpointVolume.
func withEndpointVolume(f func(ev unsafe.Pointer) error) error {
	return ListenOutput("").withVolume(f)
}

// ListenOutput keeps speaker mute tied to one render device across default
// changes. Only the ID survives between calls, never a COM pointer.
type ListenOutput string

func DefaultListenOutput() (string, error) {
	var id string
	err := withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		id = defaultID(en, eRender, eConsole)
		if id == "" {
			return errors.New("no playback device")
		}
		return nil
	})
	return id, err
}

// ListenOutputIDs is used only to match a crash marker at startup.
func ListenOutputIDs() ([]string, error) {
	var ids []string
	err := withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		eps, err := scan(en, eRender, stateActive, false)
		if err != nil {
			return err
		}
		for _, ep := range eps {
			ids = append(ids, ep.id)
		}
		return nil
	})
	return ids, err
}

func (id ListenOutput) withVolume(f func(ev unsafe.Pointer) error) error {
	return withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		var dev unsafe.Pointer
		if id != "" {
			dev, err = getDevice(en, string(id))
		} else {
			err = hrErr("GetDefaultAudioEndpoint", comCall(en, slotGetDefaultAudioEndpoint, eRender, eConsole,
				uintptr(unsafe.Pointer(&dev))))
		}
		if err != nil {
			return err
		}
		defer release(dev)
		var ev unsafe.Pointer
		if err := hrErr("Activate IAudioEndpointVolume", comCall(dev, slotDevActivate,
			uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)), clsctxAll, 0, uintptr(unsafe.Pointer(&ev)))); err != nil {
			return err
		}
		defer release(ev)
		return f(ev)
	})
}

// Volume reads the default playback device's master level (0..100) and mute state.
func Volume() (level int, muted bool, err error) {
	return ListenOutput("").Volume()
}

func (id ListenOutput) Volume() (level int, muted bool, err error) {
	err = id.withVolume(func(ev unsafe.Pointer) error {
		var f float32
		if err := hrErr("GetMasterVolumeLevelScalar", comCall(ev, slotEVGetMasterVolumeLevelScalar, uintptr(unsafe.Pointer(&f)))); err != nil {
			return err
		}
		var m int32
		if err := hrErr("GetMute", comCall(ev, slotEVGetMute, uintptr(unsafe.Pointer(&m)))); err != nil {
			return err
		}
		level, muted = int(math.Round(float64(f)*100)), m != 0
		return nil
	})
	return level, muted, err
}

// SetVolume sets the master level (0..100) of the default playback device.
func SetVolume(level int) error {
	level = min(max(level, 0), 100)
	return withEndpointVolume(func(ev unsafe.Pointer) error {
		if runtime.GOARCH == "arm64" {
			return stepTo(ev, level)
		}
		// The float goes in XMM1 on amd64 (Go's stdcall mirrors the integer argument registers there) and on
		// the stack on 386.
		bits := uintptr(math.Float32bits(float32(level) / 100))
		return hrErr("SetMasterVolumeLevelScalar", comCall(ev, slotEVSetMasterVolumeLevelScalar, bits, 0))
	})
}

// stepTo reaches level with VolumeStepUp/Down: Go's windows/arm64 syscalls don't load the float registers.
func stepTo(ev unsafe.Pointer, level int) error {
	var step, count uint32
	if err := hrErr("GetVolumeStepInfo", comCall(ev, slotEVGetVolumeStepInfo, uintptr(unsafe.Pointer(&step)),
		uintptr(unsafe.Pointer(&count)))); err != nil {
		return err
	}
	if count < 2 {
		return nil
	}
	want := int(math.Round(float64(level) * float64(count-1) / 100))
	for d := want - int(step); d != 0; {
		slot := slotEVVolumeStepUp
		if d < 0 {
			slot, d = slotEVVolumeStepDown, d+1
		} else {
			d--
		}
		if err := hrErr("VolumeStep", comCall(ev, slot, 0)); err != nil {
			return err
		}
	}
	return nil
}

// SetMute mutes or unmutes the default playback device.
func SetMute(on bool) error { return ListenOutput("").SetMute(on) }

func (id ListenOutput) SetMute(on bool) error {
	b := uintptr(0)
	if on {
		b = 1
	}
	return id.withVolume(func(ev unsafe.Pointer) error {
		return hrErr("SetMute", comCall(ev, slotEVSetMute, b, 0))
	})
}
