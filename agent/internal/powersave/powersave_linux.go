// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package powersave

// Power saver on Linux: power-profiles-daemon's "power-saver" profile (GNOME's and KDE's power mode switch), over the
// system bus. The plan functions carry the profile name; PlanPowerSaver means "power-saver". polkit lets the active
// session switch profiles without a password. There is no separate power mode or energy saver: those parts are
// skipped (sys.overlay and sys.readES stay nil).

import (
	"context"
	"errors"
	"time"

	"github.com/godbus/dbus/v5"
)

// ppdNames are the daemon's bus names: the original (Ubuntu 22.04) and the UPower one (0.20+, Ubuntu 24.04 keeps
// both).
var ppdNames = []struct {
	dest  string
	path  dbus.ObjectPath
	iface string
}{
	{"net.hadess.PowerProfiles", "/net/hadess/PowerProfiles", "net.hadess.PowerProfiles"},
	{"org.freedesktop.UPower.PowerProfiles", "/org/freedesktop/UPower/PowerProfiles", "org.freedesktop.UPower.PowerProfiles"},
}

const ppdSaver = "power-saver"

func init() {
	sys = api{
		activeScheme:    ppdActive,
		setActiveScheme: ppdSet,
		schemeExists:    ppdHas,
		systemOn:        func() (bool, error) { p, err := ppdActive(); return p == ppdSaver, err },
	}
	available = func() bool { _, err := ppdActive(); return err == nil }
}

func ppdProp(name string) (dbus.Variant, int, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return dbus.Variant{}, -1, err
	}
	var last error
	for i, n := range ppdNames {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var v dbus.Variant
		err := conn.Object(n.dest, n.path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, n.iface, name).Store(&v)
		cancel()
		if err == nil {
			return v, i, nil
		}
		last = err
	}
	return dbus.Variant{}, -1, last
}

func ppdActive() (string, error) {
	v, _, err := ppdProp("ActiveProfile")
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	if s == "" {
		return "", errors.New("power-profiles-daemon: no active profile")
	}
	return s, nil
}

func ppdSet(profile string) error {
	if profile == PlanPowerSaver {
		profile = ppdSaver
	}
	_, i, err := ppdProp("ActiveProfile")
	if err != nil {
		return err
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	n := ppdNames[i]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Object(n.dest, n.path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0, n.iface,
		"ActiveProfile", dbus.MakeVariant(profile)).Err
}

func ppdHas(profile string) bool {
	if profile == PlanPowerSaver {
		profile = ppdSaver
	}
	v, _, err := ppdProp("Profiles")
	if err != nil {
		return false
	}
	list, _ := v.Value().([]map[string]dbus.Variant)
	for _, p := range list {
		if s, _ := p["Profile"].Value().(string); s == profile {
			return true
		}
	}
	return false
}
