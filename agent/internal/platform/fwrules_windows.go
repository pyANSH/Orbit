// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows Firewall plumbing shared by both builds: reading Orbit's rules from the local store (no elevation) and
// running netsh.exe through one UAC prompt (the direct build's rule, the home network rule).

const (
	appName      = "Orbit" // the internal name (registry values, rules, folders); shown to people: DisplayName
	fwRulesKey   = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\FirewallRules`
	tailnetCIDRs = "100.64.0.0/10,fd7a:115c:a1e0::/48"
)

// quotablePath rejects paths that can't be embedded safely in a quoted command line (netsh, Run key,
// uninstall entry, cmd): a '"' would end the quoting, '%' would expand in cmd, and the path must be absolute.
func quotablePath(p string) error {
	if !filepath.IsAbs(p) || strings.ContainsAny(p, "\"%\x00\r\n") {
		return fmt.Errorf("unsupported install path %q", p)
	}
	return nil
}

// ---- firewall ------------------------------------------------------------------------------------------

type ruleState int

const (
	ruleUnknown ruleState = iota // rules not readable: assume it has to be (re)written
	ruleMissing
	ruleDiffers
	ruleOK
)

// firewallRule inspects the local firewall store (readable without elevation) for rules named "Orbit",
// so a reinstall/update with an identical rule does not raise a UAC prompt.
func firewallRule(exe string, port int) ruleState { return firewallRuleNamed(appName, exe, port) }

// firewallRuleNamed is firewallRule for any rule name (exe "" only tells missing from present).
func firewallRuleNamed(name, exe string, port int) ruleState {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, fwRulesKey, registry.QUERY_VALUE)
	if err != nil {
		return ruleUnknown
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		return ruleUnknown
	}
	state := ruleMissing
	for _, n := range names {
		v, _, err := k.GetStringValue(n)
		if err != nil || !strings.Contains(v, "|Name="+name+"|") {
			continue
		}
		if ruleMatches(v, exe, port) {
			return ruleOK
		}
		state = ruleDiffers
	}
	return state
}

// ruleMatches checks a stored rule ("v2.30|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=47800|App=…|RA4=…|LA4=…|Name=Orbit|").
func ruleMatches(rule, exe string, port int) bool {
	f := map[string]string{}
	for _, part := range strings.Split(rule, "|") {
		if k, v, ok := strings.Cut(part, "="); ok {
			f[k] = v
		}
	}
	_, profile := f["Profile"] // absent = all profiles
	return exe != "" && f["Action"] == "Allow" && f["Active"] == "TRUE" && f["Dir"] == "In" &&
		f["Protocol"] == "6" && f["LPort"] == strconv.Itoa(port) && strings.EqualFold(f["App"], exe) &&
		strings.HasPrefix(f["RA4"], "100.64.0.0") && strings.HasPrefix(f["LA4"], "100.64.0.0") && !profile
}

func netshExe() string { return system32("netsh.exe") }

var errUACDeclined = errors.New("UAC prompt declined")

type shellExecuteInfo struct {
	cbSize     uint32
	fMask      uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	iconOrMon  uintptr
	process    windows.Handle
}

var procShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runElevated runs file with params through UAC ("runas") and waits up to wait for it to exit. It is only ever used
// for netsh.exe (Orbit's own firewall rules), always after Orbit said why: Windows' UAC dialog then shows
// "Network Command Shell" by Microsoft, and "Show more details" shows the exact command line. netsh's console
// window itself is not shown (it would only flash).
func runElevated(file, params string, wait time.Duration) error {
	return withCOM(func() error {
		const seeMaskNoCloseProcess, seeMaskNoAsync, swHide = 0x40, 0x100, 0
		info := shellExecuteInfo{
			fMask:      seeMaskNoCloseProcess | seeMaskNoAsync,
			verb:       wstr("runas"),
			file:       wstr(file),
			parameters: wstr(params),
			show:       swHide,
		}
		info.cbSize = uint32(unsafe.Sizeof(info))
		r, _, e := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
		runtime.KeepAlive(&info)
		if r == 0 {
			if e == windows.ERROR_CANCELLED {
				return errUACDeclined
			}
			return fmt.Errorf("ShellExecuteEx %s: %w", filepath.Base(file), e)
		}
		if info.process == 0 {
			return nil
		}
		defer windows.CloseHandle(info.process)
		if ev, _ := windows.WaitForSingleObject(info.process, uint32(wait/time.Millisecond)); ev != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("%s did not finish within %s", filepath.Base(file), wait)
		}
		var code uint32
		if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("%s exited with code %d", filepath.Base(file), code)
		}
		return nil
	})
}
