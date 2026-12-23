// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// systemd-logind (org.freedesktop.login1, system bus): power, the user's graphical session (lock, sign out, idle,
// locked state) and inhibitors. polkit allows these for the active local session without a password on Ubuntu.

import (
	"errors"
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"
)

const (
	login1     = "org.freedesktop.login1"
	login1Path = dbus.ObjectPath("/org/freedesktop/login1")
	login1Mgr  = login1 + ".Manager"
)

// logindCan asks a Can* method (CanPowerOff, CanSuspend, CanHibernate, …): true only for "yes".
func logindCan(method string) bool {
	conn, err := systemBus()
	if err != nil {
		return false
	}
	var s string
	return dbusCall(conn, login1, login1Path, login1Mgr+"."+method, []any{&s}) == nil && s == "yes"
}

// logindPower calls PowerOff, Reboot, Suspend or Hibernate (non-interactive: no polkit password prompt on this
// machine's screen for an action started remotely).
func logindPower(method string) error {
	conn, err := systemBus()
	if err != nil {
		return fmt.Errorf("logind: %w", err)
	}
	if err := dbusCall(conn, login1, login1Path, login1Mgr+"."+method, nil, false); err != nil {
		return fmt.Errorf("logind %s: %w", method, err)
	}
	return nil
}

// displaySession is the object path of this user's graphical session (logind User.Display), else the first
// wayland/x11 session of this user.
func displaySession() (dbus.ObjectPath, error) {
	conn, err := systemBus()
	if err != nil {
		return "", err
	}
	if id := os.Getenv("XDG_SESSION_ID"); id != "" { // started inside the session (not by the user manager)
		var p dbus.ObjectPath
		if dbusCall(conn, login1, login1Path, login1Mgr+".GetSession", []any{&p}, id) == nil {
			return p, nil
		}
	}
	var user dbus.ObjectPath
	if err := dbusCall(conn, login1, login1Path, login1Mgr+".GetUser", []any{&user}, uint32(os.Getuid())); err != nil {
		return "", fmt.Errorf("logind: %w", err)
	}
	if v, err := dbusProp(conn, login1, user, login1+".User", "Display"); err == nil {
		if s, ok := v.Value().([]any); ok && len(s) == 2 {
			if p, ok := s[1].(dbus.ObjectPath); ok && p != "/" && p != "" {
				return p, nil
			}
		}
	}
	v, err := dbusProp(conn, login1, user, login1+".User", "Sessions")
	if err != nil {
		return "", fmt.Errorf("logind: %w", err)
	}
	list, _ := v.Value().([][]any)
	for _, s := range list {
		if len(s) != 2 {
			continue
		}
		p, ok := s[1].(dbus.ObjectPath)
		if !ok {
			continue
		}
		if t, err := dbusProp(conn, login1, p, login1+".Session", "Type"); err == nil {
			if typ := vString(t); typ == "wayland" || typ == "x11" {
				return p, nil
			}
		}
	}
	return "", errors.New("logind: no graphical session of this user")
}

// sessionCall calls a method on this user's graphical session (Lock, Terminate, …).
func sessionCall(method string) error {
	p, err := displaySession()
	if err != nil {
		return err
	}
	conn, err := systemBus()
	if err != nil {
		return err
	}
	return dbusCall(conn, login1, p, login1+".Session."+method, nil)
}

// sessionProp reads a property of this user's graphical session (LockedHint, IdleHint, IdleSinceHint).
func sessionProp(name string) (dbus.Variant, error) {
	p, err := displaySession()
	if err != nil {
		return dbus.Variant{}, err
	}
	conn, err := systemBus()
	if err != nil {
		return dbus.Variant{}, err
	}
	return dbusProp(conn, login1, p, login1+".Session", name)
}

// logindInhibit takes an inhibitor lock ("sleep", "idle", "sleep:idle", …; mode "block"); closing the returned file
// releases it.
func logindInhibit(what, why string) (*os.File, error) {
	conn, err := systemBus()
	if err != nil {
		return nil, err
	}
	var fd dbus.UnixFD
	if err := dbusCall(conn, login1, login1Path, login1Mgr+".Inhibit", []any{&fd}, what, "Orbithread", why, "block"); err != nil {
		return nil, fmt.Errorf("logind inhibit: %w", err)
	}
	return os.NewFile(uintptr(fd), "logind-inhibit"), nil
}
