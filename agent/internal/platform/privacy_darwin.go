// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// The macOS privacy permissions beyond Accessibility and Screen Recording (osperms_darwin.go lists them all). Each
// is read without showing a prompt; OpenOSPerm shows macOS's own prompt while it was never asked, else opens its
// System Settings pane. Not yet run on a real Mac: the state mapping (macperms.go) is tested on every OS, this
// file only asks macOS.

import (
	"context"
	"log"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"

	"orbit/internal/cocoa"
)

const (
	paneNotifications = "x-apple.systempreferences:com.apple.preference.notifications"
	paneAutomation    = "x-apple.systempreferences:com.apple.preference.security?Privacy_Automation"
	paneBluetooth     = "x-apple.systempreferences:com.apple.preference.security?Privacy_Bluetooth"
	paneLocalNetwork  = "x-apple.systempreferences:com.apple.preference.security?Privacy_LocalNetwork"
)

// notificationPerm reads Notification Center's answer for Orbit (getNotificationSettingsWithCompletionHandler:,
// waited for up to a second). ok is false for an unbundled binary, which can't use Notification Center (its
// notifications go through osascript: notify_darwin.go).
func notificationPerm() (st permState, ok bool) {
	notes.Lock()
	c := notes.center
	notes.Unlock()
	if c == 0 {
		return permUnknown, false
	}
	got := make(chan int64, 1)
	cocoa.Pool(func() {
		blk := cocoa.Block(func(_ objc.Block, settings ID) {
			v := int64(-1)
			if settings != 0 {
				v = cocoa.Get[int64](settings, "authorizationStatus")
			}
			select {
			case got <- v:
			default:
			}
		})
		cocoa.Send(c, "getNotificationSettingsWithCompletionHandler:", blk)
		blk.Release() // the center copied it
	})
	select {
	case v := <-got:
		return notificationState(v), true
	case <-time.After(time.Second):
		return permUnknown, true
	}
}

// askNotifications shows macOS's notification prompt again (it only shows while Orbit was never answered).
func askNotifications() {
	notes.Lock()
	c := notes.center
	notes.Unlock()
	if c == 0 {
		return
	}
	cocoa.Main(func() {
		blk := cocoa.Block(func(_ objc.Block, granted bool, err ID) {
			if !granted {
				log.Printf("notifications: not allowed (System Settings → Notifications → Orbithread)")
			}
		})
		cocoa.Send(c, "requestAuthorizationWithOptions:completionHandler:", uint64(1|2|4), blk) // badge, sound, alert
		blk.Release()
	})
}

// bluetoothPerm is +[CBManager authorization] (macOS 10.15+). Listing paired devices (bluetooth_darwin.go) is what
// asks; Orbit does that at start.
func bluetoothPerm() permState {
	if cocoa.Load("CoreBluetooth") == 0 {
		return permUnknown
	}
	cls := cocoa.Class("CBManager")
	if cls == 0 {
		return permUnknown
	}
	return bluetoothState(cocoa.Get[int64](cls, "authorization"))
}

// askBluetooth lists the paired devices once, which shows macOS's Bluetooth prompt while it was never answered.
func askBluetooth() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := btScan(ctx); err != nil {
			log.Printf("bluetooth: %v", err)
		}
	}()
}

// Automation of System Events (shut down, restart, log out from another device): AEDeterminePermissionToAutomateTarget
// without a prompt. macOS only answers while System Events runs; otherwise the state is unknown until the button
// asks.
var aeFns struct {
	once      sync.Once
	ok        bool
	create    func(typ uint32, data unsafe.Pointer, size int64, out unsafe.Pointer) int16
	dispose   func(desc unsafe.Pointer) int16
	determine func(target unsafe.Pointer, class, id uint32, ask bool) int32
}

const (
	typeApplicationBundleID = 0x62756e64 // 'bund'
	typeWildCard            = 0x2a2a2a2a // '****': any event
	systemEventsBundle      = "com.apple.systemevents"
	scriptAskAutomation     = `tell application "System Events" to return name` // reads nothing, changes nothing
)

func automationPerm() permState {
	aeFns.once.Do(func() {
		aeFns.ok = cocoa.Func(&aeFns.create, "CoreServices", "AECreateDesc") &&
			cocoa.Func(&aeFns.dispose, "CoreServices", "AEDisposeDesc") &&
			cocoa.Func(&aeFns.determine, "CoreServices", "AEDeterminePermissionToAutomateTarget")
	})
	if !aeFns.ok {
		return permUnknown
	}
	// AEDesc is 12 or 16 bytes depending on the headers' packing: only the AE functions read it, so a larger zeroed
	// buffer on the heap (it never moves) is enough.
	desc := make([]byte, 32)
	id := []byte(systemEventsBundle)
	if aeFns.create(typeApplicationBundleID, unsafe.Pointer(&id[0]), int64(len(id)), unsafe.Pointer(&desc[0])) != 0 {
		return permUnknown
	}
	st := aeFns.determine(unsafe.Pointer(&desc[0]), typeWildCard, typeWildCard, false)
	aeFns.dispose(unsafe.Pointer(&desc[0]))
	runtime.KeepAlive(id)
	runtime.KeepAlive(desc)
	return automationState(st)
}

// askAutomation sends System Events one harmless Apple event (osascript with a constant script, as shutdown does),
// which shows macOS's "Orbit wants access to control System Events" prompt while it was never answered. It runs
// in the background: the prompt waits for the user.
func askAutomation() {
	go func() {
		if _, err := osascript(2*time.Minute, scriptAskAutomation); err != nil {
			log.Printf("automation: %v", err)
		}
	}()
}

// localNetworkRow: Local Network privacy covers apps outside the App Store from macOS 15 on (home network
// connection, Wake-on-LAN, a phone's screen over Wi-Fi). macOS offers no way to read it.
func localNetworkRow() bool {
	v, err := unix.Sysctl("kern.osproductversion")
	return err == nil && macMajor(v) >= 15
}
