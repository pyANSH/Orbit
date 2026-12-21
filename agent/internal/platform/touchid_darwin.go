// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"strings"
	"time"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// The app lock's "Hello" mode on macOS: Touch ID (or an Apple Watch), with the Mac's login password as the
// fallback — LocalAuthentication's device owner policy.

const laPolicyDeviceOwner = 2 // LAPolicyDeviceOwnerAuthentication

func HelloAvailable() bool {
	if cocoa.Load("LocalAuthentication") == 0 {
		return false
	}
	ok := false
	cocoa.Pool(func() {
		ctx := cocoa.New("LAContext")
		defer cocoa.Release(ctx)
		ok = cocoa.Get[bool](ctx, "canEvaluatePolicy:error:", int64(laPolicyDeviceOwner), ID(0))
	})
	return ok
}

// VerifyUser shows the Touch ID / password sheet with message ("Orbit is trying to <message>") and waits.
func VerifyUser(message string) (bool, error) {
	if !HelloAvailable() {
		return false, ErrUnsupported
	}
	reason := strings.TrimSuffix(CleanDisplay(message, 120), ".")
	if reason == "" {
		reason = "unlock Orbithread"
	}
	done := make(chan bool, 1)
	var ctx ID
	cocoa.Main(func() {
		ctx = cocoa.New("LAContext")
		reply := cocoa.Block(func(_ objc.Block, success bool, err ID) { done <- success })
		cocoa.Activate()
		cocoa.Send(ctx, "evaluatePolicy:localizedReason:reply:", int64(laPolicyDeviceOwner), cocoa.String(reason), reply)
	})
	defer cocoa.Async(func() { cocoa.Release(ctx) })
	select {
	case ok := <-done:
		return ok, nil
	case <-time.After(2 * time.Minute):
		cocoa.Async(func() { cocoa.Send(ctx, "invalidate") })
		return false, errors.New("no answer")
	}
}
