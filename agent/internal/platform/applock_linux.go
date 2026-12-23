// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The app lock's "Windows Hello" unlock on Linux (server/lock.go): the fingerprint through fprintd, else the user's
// own password through polkit.
//
//   - fprintd (net.reactivated.Fprint on the system bus): Manager.GetDefaultDevice → Device.ListEnrolledFingers
//     (this user) → Claim → VerifyStart "any" → VerifyStatus signals until verify-match (yes) or verify-no-match
//     (up to fprintMaxTries scans, like pam_fprintd) → VerifyStop → Release. A notification asks for the finger,
//     since fprintd shows nothing. polkit's net.reactivated.fprint.device.verify allows the active session.
//   - polkit (org.freedesktop.PolicyKit1): CheckAuthorization of dev.orbit.unlock (auth_self, shipped by the .deb
//     in /usr/share/polkit-1/actions/dev.orbit.policy) for Orbit's own bus name, with user interaction: the
//     desktop's authentication agent asks for the user's password. Used when there is no enrolled finger, the
//     reader fails, or the scan times out.
//
// HelloAvailable is true when either works: an enrolled finger, or the polkit action installed.

import (
	"context"
	"errors"
	"os"
	"os/user"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	fprintDest     = "net.reactivated.Fprint"
	fprintDevIface = "net.reactivated.Fprint.Device"
	fprintMaxTries = 3
	fprintWait     = 45 * time.Second // the whole fingerprint attempt; then the password
	polkitAction   = "dev.orbit.unlock"
	polkitWait     = 3 * time.Minute
)

// polkitPolicy is where the .deb installs the unlock action.
var polkitPolicy = "/usr/share/polkit-1/actions/dev.orbit.policy"

var errNoFinger = errors.New("no fingerprint enrolled")

var helloCache struct {
	sync.Mutex
	at time.Time
	ok bool
}

// HelloAvailable: a fingerprint is enrolled for this user, or the polkit unlock action is installed. Cached 30 s.
func HelloAvailable() bool {
	helloCache.Lock()
	defer helloCache.Unlock()
	if time.Since(helloCache.at) < 30*time.Second {
		return helloCache.ok
	}
	helloCache.ok = isFile(polkitPolicy) || fingerEnrolled()
	helloCache.at = time.Now()
	return helloCache.ok
}

func userName() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USER")
}

// fprintDevice is the default fingerprint reader ("" = none).
func fprintDevice(conn *dbus.Conn) dbus.ObjectPath {
	if !dbusAvailable(conn, fprintDest) {
		return ""
	}
	var dev dbus.ObjectPath
	if dbusCall(conn, fprintDest, "/net/reactivated/Fprint/Manager", "net.reactivated.Fprint.Manager.GetDefaultDevice",
		[]any{&dev}) != nil {
		return ""
	}
	return dev
}

func fingerEnrolled() bool {
	conn, err := systemBus()
	if err != nil {
		return false
	}
	dev := fprintDevice(conn)
	if dev == "" {
		return false
	}
	var fingers []string
	return dbusCall(conn, fprintDest, dev, fprintDevIface+".ListEnrolledFingers", []any{&fingers}, userName()) == nil &&
		len(fingers) > 0
}

// VerifyUser asks for the fingerprint, else the password. ErrUnsupported when neither is set up.
func VerifyUser(message string) (bool, error) {
	ok, err := verifyFinger(message)
	if err == nil {
		return ok, nil
	}
	if !isFile(polkitPolicy) {
		if errors.Is(err, errNoFinger) {
			return false, ErrUnsupported
		}
		return false, err
	}
	return verifyPolkit()
}

// verifyFinger runs one fprintd verification. An error means "ask for the password instead".
func verifyFinger(message string) (bool, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false, err
	}
	defer conn.Close() // also releases the device if anything below fails
	dev := fprintDevice(conn)
	if dev == "" {
		return false, errNoFinger
	}
	me := userName()
	var fingers []string
	if dbusCall(conn, fprintDest, dev, fprintDevIface+".ListEnrolledFingers", []any{&fingers}, me) != nil || len(fingers) == 0 {
		return false, errNoFinger
	}
	if err := dbusCall(conn, fprintDest, dev, fprintDevIface+".Claim", nil, me); err != nil {
		return false, err
	}
	defer dbusCall(conn, fprintDest, dev, fprintDevIface+".Release", nil)
	sig := make(chan *dbus.Signal, 8)
	conn.Signal(sig)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(dev), dbus.WithMatchInterface(fprintDevIface),
		dbus.WithMatchMember("VerifyStatus")); err != nil {
		return false, err
	}
	if message == "" {
		message = "Unlock Orbithread"
	}
	note := notify(Note{Title: message, Text: "Touch the fingerprint reader", Silent: true, Security: true}, 0, nil)
	defer func() {
		if note != 0 {
			closeNote(note)
		}
	}()
	deadline := time.After(fprintWait)
	for try := 0; try < fprintMaxTries; try++ {
		if err := dbusCall(conn, fprintDest, dev, fprintDevIface+".VerifyStart", nil, "any"); err != nil {
			return false, err
		}
		result, err := fprintResult(sig, deadline)
		dbusCall(conn, fprintDest, dev, fprintDevIface+".VerifyStop", nil)
		switch {
		case err != nil:
			return false, err
		case result == "verify-match":
			return true, nil
		case result == "verify-no-match":
			if note != 0 && try+1 < fprintMaxTries {
				note = notify(Note{Title: message, Text: "Not recognised — try again", Silent: true, Security: true}, note, nil)
			}
			continue
		default: // verify-disconnected, verify-unknown-error
			return false, errors.New("fingerprint: " + result)
		}
	}
	return false, nil
}

// fprintResult waits for the VerifyStatus that ends a scan (done = true).
func fprintResult(sig chan *dbus.Signal, deadline <-chan time.Time) (string, error) {
	for {
		select {
		case <-deadline:
			return "", errors.New("fingerprint: timed out")
		case s, open := <-sig:
			if !open {
				return "", errors.New("fingerprint: lost the system bus")
			}
			if !strings.HasSuffix(s.Name, ".VerifyStatus") || len(s.Body) < 2 {
				continue
			}
			result, _ := s.Body[0].(string)
			if done, _ := s.Body[1].(bool); done {
				return result, nil
			}
		}
	}
}

// verifyPolkit asks polkit to authorise dev.orbit.unlock for Orbit's bus name (the password dialog).
func verifyPolkit() (bool, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false, err
	}
	defer conn.Close()
	subject := struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"system-bus-name", map[string]dbus.Variant{"name": dbus.MakeVariant(conn.Names()[0])}}
	var res struct {
		Authorized, Challenge bool
		Details               map[string]string
	}
	const allowInteraction = uint32(1)
	ctx, cancel := context.WithTimeout(context.Background(), polkitWait)
	defer cancel()
	call := conn.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").CallWithContext(ctx,
		"org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0, subject, polkitAction, map[string]string{},
		allowInteraction, "")
	if call.Err != nil {
		return false, call.Err
	}
	if err := call.Store(&res.Authorized, &res.Challenge, &res.Details); err != nil {
		return false, err
	}
	return res.Authorized, nil
}
