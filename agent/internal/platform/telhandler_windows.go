// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// tel: links (docs/REDESIGN.md 6.5): Orbit registers as a *capable* handler of the tel: scheme for this user —
// a ProgID under HKCU\Software\Classes and Capabilities listed in RegisteredApplications — so it shows up in
// Windows Settings → Apps → Default apps (and in the "How do you want to open this?" picker). It never writes the
// tel: association itself (HKCU\Software\Classes\tel, UserChoice): the user picks Orbit, or doesn't. A click on a
// tel: link then runs `Orbit.exe dial "<tel-uri>"`, which opens the call island with a Call button.

const (
	telProgID      = "Orbit.tel"
	telProgKey     = `Software\Classes\` + telProgID
	telCapsKey     = `Software\Orbit\Capabilities`
	telRegAppsKey  = `Software\RegisteredApplications`
	telRegAppsName = "Orbit"
)

// RegisterTelHandler offers Orbit (exePath) as a tel: link handler in Windows Default apps (install, idempotent).
func RegisterTelHandler(exePath string) error {
	if exePath == "" {
		return errors.New("tel handler: no exe path")
	}
	set := func(path string, values map[string]string) error {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("tel handler: %s: %w", path, err)
		}
		defer k.Close()
		for name, v := range values {
			if err := k.SetStringValue(name, v); err != nil {
				return fmt.Errorf("tel handler: %s %q: %w", path, name, err)
			}
		}
		return nil
	}
	steps := []struct {
		path   string
		values map[string]string
	}{
		{telProgKey, map[string]string{"": "Orbithread calls", "FriendlyTypeName": "Orbithread calls", "URL Protocol": ""}},
		{telProgKey + `\DefaultIcon`, map[string]string{"": `"` + exePath + `",0`}},
		{telProgKey + `\Application`, map[string]string{"ApplicationName": "Orbithread", "ApplicationCompany": "Orbithread",
			"ApplicationDescription": "Call phone numbers with your phone"}},
		{telProgKey + `\shell\open\command`, map[string]string{"": `"` + exePath + `" dial "%1"`}},
		{telCapsKey, map[string]string{"ApplicationName": "Orbithread", "ApplicationDescription": "Call phone numbers with your phone, from this PC"}},
		{telCapsKey + `\URLAssociations`, map[string]string{"tel": telProgID, "callto": telProgID}},
		{telRegAppsKey, map[string]string{telRegAppsName: telCapsKey}},
	}
	for _, st := range steps {
		if err := set(st.path, st.values); err != nil {
			return err
		}
	}
	assocChanged()
	return nil
}

// UnregisterTelHandler removes what RegisterTelHandler wrote (uninstall). Windows drops a default that pointed
// at the ProgID by itself.
func UnregisterTelHandler() error {
	var errs []error
	if k, err := registry.OpenKey(registry.CURRENT_USER, telRegAppsKey, registry.SET_VALUE); err == nil {
		if err := k.DeleteValue(telRegAppsName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			errs = append(errs, err)
		}
		k.Close()
	}
	for _, path := range []string{telProgKey, telCapsKey} {
		if err := deleteKeyTree(registry.CURRENT_USER, path); err != nil {
			errs = append(errs, fmt.Errorf("tel handler: delete %s: %w", path, err))
		}
	}
	registry.DeleteKey(registry.CURRENT_USER, `Software\Orbit`) // only when nothing else is in it
	assocChanged()
	return errors.Join(errs...)
}

// deleteKeyTree deletes path and its subkeys (a missing key is fine).
func deleteKeyTree(root registry.Key, path string) error {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	subs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if err := deleteKeyTree(root, path+`\`+sub); err != nil {
			return err
		}
	}
	if err := registry.DeleteKey(root, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// assocChanged tells the shell that file / link associations changed (SHCNE_ASSOCCHANGED).
func assocChanged() {
	if procSHChangeNotifyTel.Find() == nil {
		procSHChangeNotifyTel.Call(0x08000000, 0, 0, 0)
	}
}

var procSHChangeNotifyTel = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")
