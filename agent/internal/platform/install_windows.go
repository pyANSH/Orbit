// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

// The self-installer of the direct download (Orbit.exe): Run-key autostart, the copy to %LOCALAPPDATA%\Programs,
// Start menu shortcut, Apps entry, tel: registration, firewall rule through UAC, and Uninstall. The Microsoft
// Store build compiles install_store_windows.go instead: the MSIX package declares all of it.

package platform

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/model"
)

const (
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey  = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run` // Task Manager "Startup apps"
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Orbit`
)

// ---- autostart -----------------------------------------------------------------------------------------

func autostartCommand() string { return `"` + InstalledExe() + `" --background` }

// Autostart reports whether Windows will start Orbit at sign-in: the Run value exists and the user has
// not switched it off in Task Manager / Settings → Startup apps.
func Autostart() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	if v, _, err := k.GetStringValue(appName); err != nil || strings.TrimSpace(v) == "" {
		return false
	}
	return !startupDisabled()
}

func startupDisabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	b, _, err := k.GetBinaryValue(appName)
	return err == nil && len(b) > 0 && b[0]&1 != 0 // 02/06 = enabled, 03/07 = disabled
}

// SetAutostart is the user's switch in Orbit (Settings, tray menu). That explicit choice also clears an old Task
// Manager "disabled" flag for Orbit (it would silently win otherwise). Install never does that (setRunValue).
func SetAutostart(enabled bool) error {
	if a, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.SET_VALUE); err == nil {
		a.DeleteValue(appName)
		a.Close()
	}
	return setRunValue(enabled)
}

// setRunValue writes or removes only Orbit's own HKCU Run value, and the task that keeps it running with it
// (keepalive_windows.go: a task that can't be made is logged; the Run value still starts Orbit at sign-in).
func setRunValue(enabled bool) error {
	if err := setKeepAlive(enabled); err != nil {
		log.Printf("keep running: %v", err)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if enabled {
		return k.SetStringValue(appName, autostartCommand())
	}
	if err := k.DeleteValue(appName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// ---- install -------------------------------------------------------------------------------------------

func Install(opt InstallOptions) error {
	if opt.Port == 0 {
		opt.Port = model.DefaultPort
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exe := InstalledExe()
	if err := quotablePath(exe); err != nil {
		return err
	}
	if !sameFile(self, exe) {
		if err := os.MkdirAll(InstallDir(), 0o755); err != nil {
			return err
		}
		keepPrevious(exe)
		if err := copyReplacing(self, exe, opt.QuitRunning); err != nil {
			return err
		}
	}
	if err := createShortcut(exe); err != nil {
		return fmt.Errorf("start menu shortcut: %w", err)
	}
	removeOldShortcut(oldShortcutPath(), exe)
	if err := registerUninstall(exe, opt.Version); err != nil {
		return fmt.Errorf("uninstall entry: %w", err)
	}
	if !opt.KeepAutostart {
		if err := setRunValue(opt.Autostart); err != nil {
			return fmt.Errorf("autostart: %w", err)
		}
	}
	if opt.TelHandler {
		// Only offers Orbit in Settings → Default apps; a failure must not undo the install.
		if err := registerTel(exe); err != nil {
			log.Printf("install: tel: links: %v", err)
		}
	}
	if opt.Firewall {
		if err := ensureFirewallRule(exe, opt.Port); err != nil {
			return fmt.Errorf("firewall rule: %w", err)
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// copyReplacing copies src next to dst, then swaps it in. A running dst cannot be replaced, so on the first
// failure the running copy is asked to quit and the swap is retried for 5 s. Other processes can keep the
// installed image mapped without listening on the pipe (an AI agent's "Orbit.exe mcp" lives as long as its
// session), and Windows never replaces or deletes a running image but does let it be renamed: a few seconds
// after the quit request, the old exe is renamed aside (replacedExePrefix…) and the new one moved into place.
// RemoveReplacedExes deletes the leftovers once nothing runs them any more.
func copyReplacing(src, dst string, quitRunning func()) error {
	RemoveReplacedExes()
	tmp := dst + ".new"
	if err := copyFile(src, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	var asked time.Time
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := os.Rename(tmp, dst)
		if err == nil {
			return nil
		}
		if asked.IsZero() {
			if quitRunning != nil {
				quitRunning()
			}
			asked = time.Now()
			deadline = asked.Add(5 * time.Second)
		} else if time.Since(asked) >= swapAsideAfter {
			if err = swapAside(tmp, dst); err == nil {
				return nil
			}
		}
		if time.Now().After(deadline) {
			os.Remove(tmp)
			return fmt.Errorf("replace %s (is Orbithread still running?): %w", dst, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// swapAsideAfter: how long after the quit request the running exe may be renamed aside. Long enough that the
// tray copy (which frees its port within quitRunning's 3 s and then exits) is gone, so the new copy started
// next never meets the old one's single-instance lock; only an image held longer (an "Orbit.exe mcp") gets here.
const swapAsideAfter = 4 * time.Second

// replacedExePrefix names an exe renamed aside by copyReplacing or Uninstall while some process still ran it.
const replacedExePrefix = "Orbit.old-"

// swapAside renames the (running) dst to a unique replacedExePrefix name in its folder, then moves tmp into
// place; if that second step fails the old exe is put back.
func swapAside(tmp, dst string) error {
	aside := filepath.Join(filepath.Dir(dst), fmt.Sprintf("%s%d.exe", replacedExePrefix, time.Now().UnixNano()))
	if err := os.Rename(dst, aside); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Rename(aside, dst)
		return err
	}
	return nil
}

// RemoveReplacedExes deletes the exes copyReplacing renamed aside (best effort: one still running stays until
// a later start, update or uninstall).
func RemoveReplacedExes() {
	entries, _ := os.ReadDir(InstallDir())
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, replacedExePrefix) && strings.EqualFold(filepath.Ext(n), ".exe") {
			os.Remove(filepath.Join(InstallDir(), n))
		}
	}
}

// previousExe is the copy of the replaced version, kept for rollback (docs/TRANSPARENCY.md).
func previousExe() string { return filepath.Join(InstallDir(), "Orbit.previous.exe") }

// keepPrevious copies the installed exe (if any) to previousExe before it is replaced. Reading works while it
// runs. Best effort: a failed copy only costs the rollback, never the install.
func keepPrevious(exe string) {
	if !isFile(exe) {
		return
	}
	if err := copyFile(exe, previousExe()+".new"); err != nil {
		os.Remove(previousExe() + ".new")
		log.Printf("install: keeping the previous version: %v", err)
		return
	}
	if err := os.Rename(previousExe()+".new", previousExe()); err != nil {
		os.Remove(previousExe() + ".new")
		log.Printf("install: keeping the previous version: %v", err)
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// createShortcut writes the Start menu shortcut.
func createShortcut(exe string) error { return writeShortcut(shortcutPath(), exe) }

// removeOldShortcut deletes the Start menu shortcut an older version left under the app's old name, so an update
// doesn't show the app twice. Only a link to exe goes: another program may own that name.
func removeOldShortcut(lnk, exe string) {
	if !isFile(lnk) {
		return
	}
	if info, err := readShortcut(lnk); err != nil || !sameFile(info.target, exe) {
		return
	}
	if err := os.Remove(lnk); err != nil {
		log.Printf("install: the old shortcut: %v", err)
	}
}

// writeShortcut writes lnk through the shell's ShellLink object (IShellLinkW + IPersistFile).
func writeShortcut(lnk, exe string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	return withCOM(func() error {
		const clsctxInprocServer = 1
		var sl unsafe.Pointer
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&sl)))
		if err := hrErr("CoCreateInstance ShellLink", hr); err != nil {
			return err
		}
		defer release(sl)
		for _, set := range []struct {
			slot      int
			what, val string
		}{
			{slotShellLinkSetPath, "SetPath", exe},
			{slotShellLinkSetWorkingDir, "SetWorkingDirectory", filepath.Dir(exe)},
			{slotShellLinkSetDescription, "SetDescription", ShortcutDescription}, // the subtitle in Start search
		} {
			if err := hrErr("IShellLink."+set.what, comCall(sl, set.slot, uintptr(unsafe.Pointer(wstr(set.val))))); err != nil {
				return err
			}
		}
		if err := hrErr("IShellLink.SetIconLocation", comCall(sl, slotShellLinkSetIcon, uintptr(unsafe.Pointer(wstr(exe))), 0)); err != nil {
			return err
		}
		if err := setAppIDOnLink(sl); err != nil { // groups the window, pins, Jump List and toasts (shell.go)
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

// InstalledVersion is the version the installed copy registered (its uninstall entry's DisplayVersion), "" when
// unknown.
func InstalledVersion() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("DisplayVersion")
	return v
}

func registerUninstall(exe, version string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	sizeKB := uint32(1)
	if st, err := os.Stat(exe); err == nil {
		sizeKB = uint32((st.Size() + 1023) / 1024)
	}
	quoted := `"` + exe + `"`
	for _, v := range [][2]string{
		{"DisplayName", DisplayName},
		{"DisplayVersion", version},
		{"Publisher", DisplayName},
		{"DisplayIcon", exe + ",0"},
		{"InstallLocation", InstallDir()},
		{"InstallDate", time.Now().Format("20060102")},
		{"UninstallString", quoted + " uninstall"},
		{"QuietUninstallString", quoted + " uninstall --quiet"},
	} {
		if err := k.SetStringValue(v[0], v[1]); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"EstimatedSize": sizeKB, "NoModify": 1, "NoRepair": 1} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// ---- firewall ------------------------------------------------------------------------------------------

// ensureFirewallRule allows inbound TCP to Orbit only on the Tailscale side: both the remote and the local
// address must be tailnet addresses (netsh has no per-interface scope, but only the Tailscale adapter carries
// a 100.64.0.0/10 or fd7a:115c:a1e0::/48 local address). Loopback isn't filtered by the firewall.
func ensureFirewallRule(exe string, port int) error {
	err := writeFirewallRule(exe, port)
	if errors.Is(err, errUACDeclined) {
		log.Printf("firewall: UAC prompt declined, inbound rule not added (other devices may not reach port %d)", port)
		return nil
	}
	return err
}

// writeFirewallRule adds (or rewrites) the "Orbit" rule through one UAC prompt; errUACDeclined when the user said no.
func writeFirewallRule(exe string, port int) error {
	if err := quotablePath(exe); err != nil {
		return err
	}
	props := fmt.Sprintf(`dir=in action=allow program="%s" protocol=TCP localport=%d remoteip=%s localip=%s profile=any enable=yes`,
		exe, port, tailnetCIDRs, tailnetCIDRs)
	var args string
	switch firewallRule(exe, port) {
	case ruleOK:
		return nil
	case ruleDiffers:
		args = "advfirewall firewall set rule name=" + appName + " new " + props // rewrites every rule named Orbit
	default:
		args = "advfirewall firewall add rule name=" + appName + " " + props
	}
	return runElevated(netshExe(), args, time.Minute)
}

// ---- uninstall -----------------------------------------------------------------------------------------

// lanFirewallRule is the home network rule (see EnsureLANFirewall); Uninstall deletes it too.
const lanFirewallRule = appName + " LAN"

// Uninstall removes everything Install and the running app added (docs/TRANSPARENCY.md has the list): autostart
// and Orbit's Task Manager startup entry, shortcut, uninstall entry, toast registration, Jump List, "Send to"
// entries, tel: link registration and firewall rules, then deletes the install folder (with the previous version) and with purge
// the config and data folders.
func Uninstall(purge bool) error {
	var errs []error
	if err := SetAutostart(false); err != nil {
		errs = append(errs, fmt.Errorf("autostart: %w", err))
	}
	removeOldShortcut(oldShortcutPath(), InstalledExe())
	if err := os.Remove(shortcutPath()); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Errorf("shortcut: %w", err))
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		errs = append(errs, fmt.Errorf("uninstall entry: %w", err))
	}
	if err := unregisterTel(); err != nil { // SetAutostart above also removed Orbit's Task Manager startup entry
		errs = append(errs, fmt.Errorf("tel: links: %w", err))
	}
	if err := removeToastRegistration(); err != nil {
		errs = append(errs, fmt.Errorf("notifications: %w", err))
	}
	if err := ClearJumpList(); err != nil {
		log.Printf("jump list: %v", err) // nothing left behind that matters
	}
	RemoveSendToLinks() // Explorer "Send to" entries (PROTOCOL 27.3)
	// The admin screen helper's task and protected copy (PROTOCOL 48.4): one more UAC prompt when it was set up.
	if err := UninstallScreenAdmin(); errors.Is(err, ErrScreenAdminDeclined) {
		log.Printf("screen helper: UAC prompt declined, the task %q is left in place", screenAdminTask)
	} else if err != nil {
		errs = append(errs, fmt.Errorf("admin screen helper: %w", err))
	}
	for _, name := range []string{appName, lanFirewallRule} {
		if firewallRuleNamed(name, "", 0) == ruleMissing {
			continue
		}
		err := runElevated(netshExe(), `advfirewall firewall delete rule name="`+name+`"`, time.Minute)
		if errors.Is(err, errUACDeclined) {
			log.Printf("firewall: UAC prompt declined, rule %q left in place", name)
		} else if err != nil {
			errs = append(errs, fmt.Errorf("firewall rule %q: %w", name, err))
		}
	}
	dirs := []string{InstallDir()}
	if purge {
		dirs = append(dirs, configDir(), dataDir())
	}
	removeDirs(dirs)
	return errors.Join(errs...)
}

// safeToDelete guards rmdir against a broken environment (e.g. empty %LOCALAPPDATA% → relative path):
// only absolute "…\Orbit" folders that are not directly under a drive root.
func safeToDelete(dir string) bool {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	return filepath.IsAbs(dir) && strings.EqualFold(filepath.Base(dir), appName) && filepath.Dir(parent) != parent
}

// removeDirs deletes the folders in-process. A running exe can't be deleted, but Windows lets it be renamed:
// the uninstaller's own Orbit.exe, and any exe another process still runs (an AI agent's long-lived
// "Orbit.exe mcp", a renamed-aside old version), is moved to %TEMP% (and, where allowed, scheduled for deletion
// at the next restart) so the folder itself can go. Files another process still holds are retried for a few
// seconds; whatever is left is logged.
func removeDirs(dirs []string) {
	self, _ := os.Executable()
	for _, d := range dirs {
		d = filepath.Clean(d)
		if _, err := os.Stat(d); err != nil || !safeToDelete(d) {
			continue
		}
		if self != "" && within(self, d) {
			moveAside(self)
		}
		var err error
		for deadline, moved := time.Now().Add(5*time.Second), false; ; time.Sleep(200 * time.Millisecond) {
			if err = os.RemoveAll(d); err == nil || time.Now().After(deadline) {
				break
			}
			if !moved {
				moved = true
				moveExesAside(d)
			}
		}
		if err != nil {
			log.Printf("uninstall: %v", err)
		}
	}
}

// moveExesAside moves every .exe still in dir (top level: the install folder is flat) out of it.
func moveExesAside(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
			moveAside(filepath.Join(dir, e.Name()))
		}
	}
}

// moveAside renames a running exe out of the install folder.
func moveAside(exe string) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("Orbit-uninstalled-%d-%d.exe", os.Getpid(), time.Now().UnixNano()))
	if err := os.Rename(exe, tmp); err != nil {
		log.Printf("uninstall: %v", err)
		return
	}
	// Needs administrator rights; otherwise the file stays in %TEMP% until Windows cleans it up.
	windows.MoveFileEx(wstr(tmp), nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}
