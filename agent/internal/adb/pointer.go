// SPDX-License-Identifier: GPL-3.0-or-later

package adb

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// "Shared mouse and keyboard" onto a phone (PROTOCOL 51.4): the Orbit app draws the mouse pointer itself (injected
// mouse events don't make Android draw one). Four fixed commands, each with its arguments checked here:
//
//	-s <serial> shell am broadcast --include-stopped-packages -n <package>/dev.orbit.app.pointer.PointerWake
//	-s <serial> shell appops set <package> SYSTEM_ALERT_WINDOW allow
//	-s <serial> forward tcp:0 localabstract:dev.orbit.pointer      (adb prints the PC port it chose)
//	-s <serial> forward --remove tcp:<port>

// PointerWakeClass is the app's broadcast receiver that starts its process (and so the pointer socket).
const PointerWakeClass = "dev.orbit.app.pointer.PointerWake"

// PointerSocket is the abstract local socket the app's pointer listens on.
const PointerSocket = "dev.orbit.pointer"

// PointerWakeArgs: `-s <serial> shell am broadcast --include-stopped-packages -n <pkg>/dev.orbit.app.pointer.PointerWake`.
func PointerWakeArgs(serial, pkg string) ([]string, error) {
	if !ValidSerial(serial) || !ValidPackage(pkg) {
		return nil, errors.New("invalid serial or package")
	}
	return []string{"-s", serial, "shell", "am", "broadcast", "--include-stopped-packages", "-n", pkg + "/" + PointerWakeClass}, nil
}

// OverlayArgs: `-s <serial> shell appops set <pkg> SYSTEM_ALERT_WINDOW allow`.
func OverlayArgs(serial, pkg string) ([]string, error) {
	if !ValidSerial(serial) || !ValidPackage(pkg) {
		return nil, errors.New("invalid serial or package")
	}
	return []string{"-s", serial, "shell", "appops", "set", pkg, "SYSTEM_ALERT_WINDOW", "allow"}, nil
}

// ForwardPointerArgs: `-s <serial> forward tcp:0 localabstract:dev.orbit.pointer`.
func ForwardPointerArgs(serial string) ([]string, error) {
	if !ValidSerial(serial) {
		return nil, errors.New("invalid serial")
	}
	return []string{"-s", serial, "forward", "tcp:0", "localabstract:" + PointerSocket}, nil
}

// ForwardRemoveArgs: `-s <serial> forward --remove tcp:<port>`.
func ForwardRemoveArgs(serial string, port int) ([]string, error) {
	if !ValidSerial(serial) || port < 1 || port > 65535 {
		return nil, errors.New("invalid serial or port")
	}
	return []string{"-s", serial, "forward", "--remove", "tcp:" + strconv.Itoa(port)}, nil
}

// timeoutPointer bounds each of the four commands.
var timeoutPointer = 10 * time.Second

// WakePointer starts the Orbit app's process on the phone (its pointer socket listens while it is alive).
func (c Client) WakePointer(ctx context.Context, serial, pkg string) error {
	args, err := PointerWakeArgs(serial, pkg)
	if err != nil {
		return err
	}
	out, err := c.run(ctx, timeoutPointer, args...)
	if err != nil {
		return errWith(err, out)
	}
	if strings.Contains(out, "Error") || strings.Contains(out, "Exception") {
		return errors.New("the phone didn't start Orbithread: " + firstLine(out))
	}
	return nil
}

// AllowOverlay lets the Orbit app draw the pointer over other apps (no tap needed on the phone).
func (c Client) AllowOverlay(ctx context.Context, serial, pkg string) error {
	args, err := OverlayArgs(serial, pkg)
	if err != nil {
		return err
	}
	out, err := c.run(ctx, timeoutPointer, args...)
	if err != nil {
		return errWith(err, out)
	}
	return nil
}

// ParseForwardPort reads the port `adb forward tcp:0` printed (0 when it printed something else).
func ParseForwardPort(out string) int {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= 65535 {
			return n
		}
	}
	return 0
}

// ForwardPointer forwards a free loopback port of this PC to the app's pointer socket and returns the port.
func (c Client) ForwardPointer(ctx context.Context, serial string) (int, error) {
	args, err := ForwardPointerArgs(serial)
	if err != nil {
		return 0, err
	}
	out, err := c.run(ctx, timeoutPointer, args...)
	if err != nil {
		return 0, errWith(err, out)
	}
	port := ParseForwardPort(out)
	if port == 0 {
		return 0, errors.New("adb forward: " + firstLine(out))
	}
	return port, nil
}

// RemoveForward removes a forward made by ForwardPointer.
func (c Client) RemoveForward(ctx context.Context, serial string, port int) error {
	args, err := ForwardRemoveArgs(serial, port)
	if err != nil {
		return err
	}
	out, err := c.run(ctx, timeoutPointer, args...)
	if err != nil {
		return errWith(err, out)
	}
	return nil
}
