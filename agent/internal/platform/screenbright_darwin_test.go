// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"slices"
	"testing"

	"github.com/ebitengine/purego"

	"orbit/internal/cocoa"
)

const nxCapsLock = 4 // NX_KEYTYPE_CAPS_LOCK

// sysEvent builds a system-defined event as the keyboard's own arrive (see mediaKey), in memory only: these tests
// post nothing. The CGEvent belongs to the NSEvent, so it lasts as long as the pool around the call.
func sysEvent(t *testing.T, subtype int16, data1 int64) uintptr {
	t.Helper()
	cocoa.Load("AppKit")
	e := cocoa.Send(cocoa.Class("NSEvent"), "otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
		uint64(evSystemDefined), cocoa.Point{}, uint64(0), float64(0), int64(0), ID(0), subtype, data1, int64(-1))
	ev := cocoa.Get[uintptr](e, "CGEvent")
	if ev == 0 {
		t.Fatal("no CGEvent")
	}
	return ev
}

func auxData(key int, down bool) int64 {
	if down {
		return int64(key<<16 | nxKeyDown<<8)
	}
	return int64(key<<16 | 0x0B<<8) // NX_KEYUP
}

// watchKeysHere makes k the keys' watcher for the test, without a tap.
func watchKeysHere(t *testing.T, k *macBrightKeys) {
	t.Helper()
	if err := loadBright(); err != nil {
		t.Fatal(err)
	}
	if !macBrightKeysCur.CompareAndSwap(nil, k) {
		t.Fatal("the keys are watched already")
	}
	t.Cleanup(func() { macBrightKeysCur.Store(nil) })
}

func TestSysEventFields(t *testing.T) {
	if err := loadBright(); err != nil {
		t.Fatal(err)
	}
	cocoa.Pool(func() {
		for _, key := range []int{nxBrightnessUp, nxBrightnessDown, nxSoundUp, nxSoundDown, nxMute, nxCapsLock} {
			for _, down := range []bool{true, false} {
				want := auxData(key, down)
				ev := sysEvent(t, sysSubtypeAuxKeys, want)
				if s, d := ms.getInt(ev, fieldSysSubtype), ms.getInt(ev, fieldSysData1); s != sysSubtypeAuxKeys || d != want {
					t.Errorf("key %d down %v: subtype %d data1 %#x, want %d %#x", key, down, s, d, sysSubtypeAuxKeys, want)
				}
			}
		}
	})
}

// The brightness and volume keys go to whoever watches them, a taken press takes its release too, and events of
// other kinds pass (the process would abort if data1 were read from subtypes 6 and 9).
func TestBrightKeyEvents(t *testing.T) {
	var asked []string
	say := true
	watchKeysHere(t, &macBrightKeys{take: func(up bool) bool {
		asked = append(asked, map[bool]string{true: "bright+", false: "bright-"}[up])
		return say
	}})
	SetVolumeKeys(func(step int) bool {
		asked = append(asked, map[int]string{1: "vol+", -1: "vol-", 0: "mute"}[step])
		return say
	})
	defer SetVolumeKeys(nil)
	keys := []int{nxBrightnessUp, nxBrightnessDown, nxSoundUp, nxSoundDown, nxMute}
	want := []string{"bright+", "bright-", "vol+", "vol-", "mute"}
	cocoa.Pool(func() {
		for _, say = range []bool{true, false} {
			asked = nil
			for _, key := range keys {
				for _, down := range []bool{true, false} {
					ev := sysEvent(t, sysSubtypeAuxKeys, auxData(key, down))
					out := ev
					if say {
						out = 0
					}
					if got := macBrightKeyEvent(0, evSystemDefined, ev, 0); got != out {
						t.Errorf("key %d down %v, taken %v: got %#x, want %#x", key, down, say, got, out)
					}
				}
			}
			if !slices.Equal(asked, want) {
				t.Errorf("taken %v: asked %v, want %v", say, asked, want)
			}
		}
		asked = nil
		for subtype := range int16(16) {
			if subtype == sysSubtypeAuxKeys {
				continue
			}
			ev := sysEvent(t, subtype, auxData(nxBrightnessUp, true))
			if got := macBrightKeyEvent(0, evSystemDefined, ev, 0); got != ev {
				t.Errorf("subtype %d didn't pass", subtype)
			}
		}
		if asked != nil {
			t.Errorf("other subtypes: asked %v", asked)
		}
	})
}

// A Caps Lock press and its release pass, and AppKit isn't asked to read them: off the main thread that ended the
// process (SIGTRAP) at the release. It did so only while a text field of the app had the keyboard, which a test
// process never has, so the call itself is what this looks for.
func TestBrightKeysCapsLock(t *testing.T) {
	watchKeysHere(t, &macBrightKeys{take: func(bool) bool { t.Error("Caps Lock was asked about"); return true }})
	cocoa.Load("AppKit")
	var classMethod func(cls, sel uintptr) uintptr
	var setIMP func(method, imp uintptr) uintptr
	purego.RegisterLibFunc(&classMethod, purego.RTLD_DEFAULT, "class_getClassMethod")
	purego.RegisterLibFunc(&setIMP, purego.RTLD_DEFAULT, "method_setImplementation")
	method := classMethod(uintptr(cocoa.Class("NSEvent")), uintptr(cocoa.Sel("eventWithCGEvent:")))
	if method == 0 {
		t.Fatal("NSEvent has no eventWithCGEvent:")
	}
	made := false
	old := setIMP(method, purego.NewCallback(func(self, sel, ev uintptr) uintptr { made = true; return 0 }))
	defer setIMP(method, old)

	if cocoa.IsMain() {
		t.Fatal("this has to run off the main thread, like the tap")
	}
	cocoa.Pool(func() {
		for _, down := range []bool{true, false} {
			ev := sysEvent(t, sysSubtypeAuxKeys, auxData(nxCapsLock, down))
			if got := macBrightKeyEvent(0, evSystemDefined, ev, 0); got != ev {
				t.Errorf("down %v: got %#x, want the event unchanged (%#x)", down, got, ev)
			}
		}
	})
	if made {
		t.Error("an NSEvent was made of the event on the tap's thread")
	}
}
