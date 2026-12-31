// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"math"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/audio"
	"orbit/internal/glass/core"
)

// The speakers' volume and the microphone's mute. internal/audio writes them; here they are followed, which takes
// objects that stay.

var (
	clsidMMDeviceEnumerator       = guid("BCDE0395-E52F-467C-8E3D-C4579291692E")
	iidIMMDeviceEnumerator        = guid("A95664D2-9614-4F35-A746-DE8DB63617E6")
	iidIMMNotificationClient      = guid("7991EEC9-7E89-4D85-8390-6C703CEC60C0")
	iidIAudioEndpointVolume       = guid("5CDF2C82-841E-4546-9722-0CF74078229A")
	iidIAudioEndpointVolumeChange = guid("657804FA-D6AD-4496-8A60-352752AF4F89")

	levelChanged = sync.OnceValue(func() *listener {
		return newListener(iidIAudioEndpointVolumeChange, windows.NewCallback(func(this, data uintptr) uintptr {
			report(partAudio)
			return 0
		}))
	})
	devicesChanged = sync.OnceValue(func() *listener {
		two := windows.NewCallback(func(this, id uintptr) uintptr { return 0 })
		three := windows.NewCallback(func(this, id, state uintptr) uintptr {
			report(partAudio)
			report(partOutputs)
			return 0
		})
		other := windows.NewCallback(func(this, flow, role, id uintptr) uintptr {
			report(partAudio)
			report(partOutputs)
			return 0
		})
		property := windows.NewCallback(func(this, id, key uintptr) uintptr { return 0 })
		// OnDeviceStateChanged, OnDeviceAdded, OnDeviceRemoved, OnDefaultDeviceChanged, OnPropertyValueChanged
		return newListener(iidIMMNotificationClient, three, two, two, other, property)
	})
)

const (
	slotDefaultEndpoint = 4 // IMMDeviceEnumerator
	slotWatchDevices    = 6
	slotUnwatchDevices  = 7
	slotDeviceActivate  = 3 // IMMDevice
	slotDeviceID        = 5
	slotWatchLevel      = 3 // IAudioEndpointVolume
	slotUnwatchLevel    = 4
	slotLevel           = 9
	slotMute            = 15

	speakers = 0
	mics     = 1
)

// endpoint is the default device of one direction, followed.
type endpoint struct {
	id  string
	vol unsafe.Pointer
}

func (e *endpoint) free() {
	if e.vol != nil {
		call(e.vol, slotUnwatchLevel, levelChanged().ptr())
		release(e.vol)
	}
	*e = endpoint{}
}

type sound struct {
	mu    sync.Mutex
	enum  unsafe.Pointer
	of    [2]endpoint
	ended bool
}

func (s *sound) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	for i := range s.of {
		s.of[i].free()
	}
	if s.enum != nil {
		call(s.enum, slotUnwatchDevices, devicesChanged().ptr())
		release(s.enum)
		s.enum = nil
	}
}

// bind follows the direction's default device; it does nothing while that is still the same one.
func (s *sound) bind(flow int) *endpoint {
	e := &s.of[flow]
	if s.enum == nil && !s.ended {
		en, err := create(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
		if err != nil {
			return e
		}
		s.enum = en
		call(en, slotWatchDevices, devicesChanged().ptr())
	}
	if s.enum == nil {
		return e
	}
	role := uintptr(0) // eConsole
	if flow == mics {
		role = 2 // eCommunications: the microphone calls use
	}
	var dev unsafe.Pointer
	if int32(call(s.enum, slotDefaultEndpoint, uintptr(flow), role, uintptr(unsafe.Pointer(&dev)))) < 0 || dev == nil {
		e.free()
		return e
	}
	defer release(dev)
	var p *uint16
	call(dev, slotDeviceID, uintptr(unsafe.Pointer(&p)))
	id := taken(p)
	if id == e.id && e.vol != nil {
		return e
	}
	e.free()
	var vol unsafe.Pointer
	if int32(call(dev, slotDeviceActivate, uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)), 0x17, 0, uintptr(unsafe.Pointer(&vol)))) < 0 {
		return e
	}
	e.id, e.vol = id, vol
	call(vol, slotWatchLevel, levelChanged().ptr())
	return e
}

func (s *sound) read() (volume core.Level, micMuted, micOK bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.bind(speakers); e.vol != nil {
		var f float32
		if int32(call(e.vol, slotLevel, uintptr(unsafe.Pointer(&f)))) >= 0 {
			volume = core.Level{Value: math.Round(float64(f)*100) / 100, OK: true, Muted: number(e.vol, slotMute) != 0}
		}
	}
	if e := s.bind(mics); e.vol != nil {
		micMuted, micOK = number(e.vol, slotMute) != 0, true
	}
	return volume, micMuted, micOK
}

func (s *sound) muteMic(on bool) error {
	s.mu.Lock()
	id := s.bind(mics).id
	s.mu.Unlock()
	if id == "" {
		return errors.New("no microphone")
	}
	return audio.ListenOutput(id).SetMute(on) // the same interface on a microphone
}

// setVolume also ends a mute: whoever moves the slider wants to hear it.
func setVolume(v float64) error {
	out := audio.ListenOutput("")
	if v > 0 {
		if _, muted, err := out.Volume(); err == nil && muted {
			if err := out.SetMute(false); err != nil {
				return err
			}
		}
	}
	return audio.SetVolume(int(math.Round(v * 100)))
}
