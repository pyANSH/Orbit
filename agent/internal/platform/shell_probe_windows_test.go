// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

// TestShellProbe exercises the shell integration against the real shell, touching only temporary things: links in
// a temp folder, a Jump List under a throwaway AppUserModelID (deleted again), icons in memory, and the hotkey for
// a moment. The user's Start menu shortcut, pins and Orbit's own Jump List are never touched. Run on the PC with
//
//	ORBIT_PROBE=1 platform.test.exe -test.run TestShellProbe -test.v
func TestShellProbe(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "1" {
		t.Skip("set ORBIT_PROBE=1 to probe this machine")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	// The Start menu shortcut as Install writes it, read back.
	lnk := filepath.Join(dir, "Orbit.lnk")
	if err := writeShortcut(lnk, exe); err != nil {
		t.Fatalf("writeShortcut: %v", err)
	}
	info, err := readShortcut(lnk)
	if err != nil || info.appID != AppID || info.desc != ShortcutDescription || !sameFile(info.target, exe) {
		t.Fatalf("written shortcut: %+v %v", info, err)
	}
	t.Logf("shortcut round trip: %+v", info)

	// An old shortcut (no AppUserModelID, description "Orbit") is fixed once; a second pass changes nothing; a link
	// to another program is left alone.
	old := filepath.Join(dir, "old.lnk")
	other := filepath.Join(dir, "other.lnk")
	if err := writePlainLink(old, exe, appName); err != nil {
		t.Fatal(err)
	}
	if err := writePlainLink(other, filepath.Join(os.Getenv("SystemRoot"), "notepad.exe"), "x"); err != nil {
		t.Fatal(err)
	}
	if info, _ := readShortcut(old); info.appID != "" {
		t.Fatalf("plain link has an app id: %+v", info)
	}
	for i, want := range []bool{true, false} {
		var wrote, wroteOther bool
		err := withCOM(func() error {
			var err error
			if wrote, err = fixShortcut(old, exe, true); err != nil {
				return err
			}
			wroteOther, err = fixShortcut(other, exe, true)
			return err
		})
		if err != nil || wrote != want || wroteOther {
			t.Fatalf("fix pass %d: wrote=%v other=%v err=%v", i, wrote, wroteOther, err)
		}
	}
	if info, _ := readShortcut(old); info.appID != AppID || info.desc != ShortcutDescription {
		t.Fatalf("fixed link: %+v", info)
	}
	if info, _ := readShortcut(other); info.appID != "" {
		t.Fatalf("other link touched: %+v", info)
	}

	// A Jump List under a throwaway AppUserModelID, then deleted.
	appID := fmt.Sprintf("Orbithread.Probe.%d", os.Getpid())
	tasks := []JumpItem{{Title: "Open Orbithread", Desc: "probe", Args: "--task open"}, {Title: "Find my phone", Args: "--task find-phone"}}
	devices := []JumpItem{{Title: "Pixel 8", Desc: "Open Pixel 8 in Orbithread", Args: "--task device:android-1"}}
	removed, err := setJumpList(appID, exe, tasks, devices)
	t.Logf("jump list %s: removed=%v err=%v", appID, removed, err)
	if err != nil {
		t.Fatalf("setJumpList: %v", err)
	}
	if err := deleteJumpList(appID); err != nil {
		t.Fatalf("deleteJumpList: %v", err)
	}

	// Icons (no window needed).
	cov := textCoverage(16, "3")
	lit := 0
	for _, c := range cov {
		if c > 128 {
			lit++
		}
	}
	if lit < 6 {
		t.Fatalf("badge text: %d lit pixels", lit)
	}
	for _, n := range []int32{1, 9, 10} {
		h := badgeIcon(n, 20)
		if h == 0 {
			t.Fatalf("badgeIcon(%d) failed", n)
		}
		procDestroyIcon.Call(h)
	}
	var tb taskbarButton
	tb.makeIcons(96)
	for i, h := range tb.icons {
		if h == 0 {
			t.Fatalf("media icon %d failed", i)
		}
	}
	tb.free()

	// The hotkey, for a moment.
	name, err := SetHotkey(true, func() {})
	t.Logf("hotkey: %q %v", name, err)
	if _, err := SetHotkey(false, nil); err != nil {
		t.Fatalf("unregister: %v", err)
	}
}

// writePlainLink writes a link the way versions before the AppUserModelID did.
func writePlainLink(lnk, target, desc string) error {
	return withCOM(func() error {
		sl, err := coCreate(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer release(sl)
		if err := hrErr("SetPath", comCall(sl, slotShellLinkSetPath, uintptr(unsafe.Pointer(wstr(target))))); err != nil {
			return err
		}
		if err := hrErr("SetDescription", comCall(sl, slotShellLinkSetDescription, uintptr(unsafe.Pointer(wstr(desc))))); err != nil {
			return err
		}
		pf, err := queryInterface(sl, &iidIPersistFile)
		if err != nil {
			return err
		}
		defer release(pf)
		return hrErr("Save", comCall(pf, slotPersistFileSave, uintptr(unsafe.Pointer(wstr(lnk))), 1))
	})
}

func TestShellStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit layouts")
	}
	for name, got := range map[string]uintptr{"THUMBBUTTON": unsafe.Sizeof(thumbButton{}), "PROPVARIANT": unsafe.Sizeof(propVariant{}),
		"PROPERTYKEY": unsafe.Sizeof(propertyKey{})} {
		want := map[string]uintptr{"THUMBBUTTON": 552, "PROPVARIANT": 24, "PROPERTYKEY": 20}[name]
		if got != want {
			t.Errorf("%s: %d bytes, want %d", name, got, want)
		}
	}
	if !glyphPlay(0.4, 0.5) || glyphPlay(0.9, 0.1) || !glyphPause(0.3, 0.5) || glyphPause(0.5, 0.5) || !glyphPrev(0.25, 0.5) {
		t.Error("glyph shapes")
	}
}
