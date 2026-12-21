// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SendToDir is the user's SendTo folder (%APPDATA%\Microsoft\Windows\SendTo, wherever it was moved).
func SendToDir() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_SendTo, 0)
	if err != nil || dir == "" {
		dir = filepath.Join(knownFolder("APPDATA", windows.FOLDERID_RoamingAppData), "Microsoft", "Windows", "SendTo")
	}
	return dir, nil
}

// ReadLinkArgs reads a shortcut's target and arguments.
func ReadLinkArgs(lnk string) (target, args string, err error) {
	err = withCOM(func() error {
		return withLink(lnk, stgmRead, func(sl, _ unsafe.Pointer) error {
			target, args = linkText(sl, slotShellLinkGetPath), linkText(sl, slotShellLinkGetArguments)
			return nil
		})
	})
	return target, args, err
}

// WriteSendToLink writes lnk: exe with args, its icon, desc as the tooltip.
func WriteSendToLink(lnk, exe, args, desc string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	return withCOM(func() error {
		sl, err := coCreate(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer release(sl)
		for _, set := range []struct {
			slot      int
			what, val string
		}{
			{slotShellLinkSetPath, "SetPath", exe},
			{slotShellLinkSetArguments, "SetArguments", args},
			{slotShellLinkSetWorkingDir, "SetWorkingDirectory", filepath.Dir(exe)},
			{slotShellLinkSetDescription, "SetDescription", CleanDisplay(desc, 200)},
		} {
			if err := hrErr("IShellLink."+set.what, comCall(sl, set.slot, uintptr(unsafe.Pointer(wstr(set.val))))); err != nil {
				return err
			}
		}
		if err := hrErr("IShellLink.SetIconLocation", comCall(sl, slotShellLinkSetIcon, uintptr(unsafe.Pointer(wstr(exe))), 0)); err != nil {
			return err
		}
		pf, err := queryInterface(sl, &iidIPersistFile)
		if err != nil {
			return err
		}
		defer release(pf)
		return hrErr("IPersistFile.Save", comCall(pf, slotPersistFileSave, uintptr(unsafe.Pointer(wstr(lnk))), 1))
	})
}

// RemoveSendToLinks deletes every "Send to" entry Orbit wrote and what it remembers about them (uninstall), and
// returns how many entries went.
func RemoveSendToLinks() int {
	os.Remove(filepath.Join(dataDir(), SendToState)) // a reinstall starts afresh
	dir, err := SendToDir()
	if err != nil {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.Type().IsRegular() || !IsSendToName(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, args, err := ReadLinkArgs(p); err == nil && strings.HasPrefix(args, SendToArgsPrefix) && os.Remove(p) == nil {
			n++
		}
	}
	return n
}
