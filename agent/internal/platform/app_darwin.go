// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"

	"orbit/internal/cocoa"
)

// The Mac app's place in the system (docs/TRANSPARENCY.md, macOS): Orbit.app in /Applications (or
// ~/Applications when /Applications isn't writable for this user), "Open at Login" as a per-user LaunchAgent,
// one running copy per user (a lock file), and a per-user Unix socket for "show" / "quit" from a second launch.

const (
	bundleName = "Orbit.app"
	bundleID   = "dev.orbit.mac"
)

// InstallDir is the folder Orbit.app is (or will be) installed in.
func InstallDir() string {
	user := filepath.Join(home(), "Applications")
	switch {
	case exists(filepath.Join("/Applications", bundleName)):
		return "/Applications"
	case exists(filepath.Join(user, bundleName)):
		return user
	case unix.Access("/Applications", unix.W_OK) == nil:
		return "/Applications"
	}
	return user
}

// InstalledApp is the installed bundle; InstalledExe its executable.
func InstalledApp() string { return filepath.Join(InstallDir(), bundleName) }
func InstalledExe() string { return filepath.Join(InstalledApp(), "Contents", "MacOS", "Orbit") }
func IsInstalled() bool    { return exists(InstalledExe()) }

// InstalledVersion is unknown on a Mac (no self-update there).
func InstalledVersion() string { return "" }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// RunningApp is the .app bundle this process runs from ("" for a bare binary).
func RunningApp() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	i := strings.LastIndex(exe, ".app/Contents/MacOS/")
	if i < 0 {
		return ""
	}
	return exe[:i+len(".app")]
}

// Sandboxed reports whether this copy runs in the App Sandbox: the Mac App Store / TestFlight build
// (packaging/mac/store), which macOS installs and updates itself. A sandboxed process gets its container as its
// home folder (~/Library/Containers/<bundle id>/Data). APP_SANDBOX_CONTAINER_ID is checked too, but macOS sets
// it after the process has started, where Go's copy of the environment doesn't see it.
func Sandboxed() bool {
	return os.Getenv("APP_SANDBOX_CONTAINER_ID") != "" || strings.Contains(home(), "/Library/Containers/")
}

// Install copies the running Orbit.app into InstallDir (the old copy is kept as Orbit.previous.app in the data
// folder for a rollback) and sets Open at Login. The firewall and tel: options need nothing on macOS: the app
// firewall asks by itself when it is on, and Orbit.app declares tel: in its Info.plist.
func Install(opt InstallOptions) error {
	src := RunningApp()
	if src == "" {
		return errors.New("run Orbithread from its app to install it")
	}
	dir := InstallDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, bundleName)
	if filepath.Clean(src) != filepath.Clean(dst) {
		if exists(dst) && opt.QuitRunning != nil {
			opt.QuitRunning()
		}
		if err := replaceBundle(src, dst); err != nil {
			return err
		}
	}
	if !opt.KeepAutostart {
		if err := SetAutostart(opt.Autostart); err != nil {
			log.Printf("install: open at login: %v", err)
		}
	}
	return nil
}

// replaceBundle copies src next to dst with ditto (keeps the code signature and extended attributes), then swaps
// it in; the previous bundle moves to the data folder.
func replaceBundle(src, dst string) error {
	tmp := dst + ".installing"
	os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", src, tmp).CombinedOutput(); err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("copy: %v %s", err, strings.TrimSpace(string(out)))
	}
	if exists(dst) {
		prev := filepath.Join(DataDir(), "Orbit.previous.app")
		os.RemoveAll(prev)
		if err := os.Rename(dst, prev); err != nil {
			if err := os.RemoveAll(dst); err != nil {
				os.RemoveAll(tmp)
				return err
			}
		}
	}
	return os.Rename(tmp, dst)
}

// Uninstall removes Orbit.app, Open at Login and (purge) settings, logs and the web view's data.
// RemoveReplacedExes: nothing to do on a Mac (a running app bundle can be replaced; see the Windows version).
func RemoveReplacedExes() {}

func Uninstall(purge bool) error {
	SetAutostart(false)
	os.RemoveAll(filepath.Join(DataDir(), "Orbit.previous.app"))
	var errs []error
	if app := InstalledApp(); exists(app) {
		if err := os.RemoveAll(app); err != nil {
			errs = append(errs, err)
		}
	}
	if purge {
		lib := filepath.Join(home(), "Library")
		for _, p := range []string{ConfigDir(),
			filepath.Join(lib, "WebKit", bundleID), filepath.Join(lib, "Caches", bundleID),
			filepath.Join(lib, "HTTPStorages", bundleID), filepath.Join(lib, "Preferences", bundleID+".plist"),
			filepath.Join(lib, "Saved Application State", bundleID+".savedState")} {
			if err := os.RemoveAll(p); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// ---- Open at Login -------------------------------------------------------------------------------------------

func launchAgentPath() string {
	return filepath.Join(home(), "Library", "LaunchAgents", bundleID+".plist")
}

// Autostart: the LaunchAgent exists and points at an existing Orbit.
func Autostart() bool {
	b, err := os.ReadFile(launchAgentPath())
	if err != nil {
		return false
	}
	exe := between(string(b), "<array>\n\t\t<string>", "</string>")
	return exe != "" && exists(xmlUnescape(exe))
}

// SetAutostart writes or removes ~/Library/LaunchAgents/dev.orbit.mac.plist (runs Orbit --background at login;
// System Settings → General → Login Items lists it under Orbit). It is not loaded now: Orbit already runs.
func SetAutostart(on bool) error {
	if err := setKeepAlive(on); err != nil { // keepalive_darwin.go; the login agent still starts Orbit without it
		log.Printf("keep running: %v", err)
	}
	p := launchAgentPath()
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe := InstalledExe()
	if !exists(exe) {
		if self, err := os.Executable(); err == nil {
			exe = self
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(launchAgent(exe)), 0o644)
}

func launchAgent(exe string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + bundleID + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>--background</string>
	</array>
	<key>AssociatedBundleIdentifiers</key>
	<string>` + bundleID + `</string>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
}

var xmlRepl = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var xmlUnrepl = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

func xmlEscape(s string) string   { return xmlRepl.Replace(s) }
func xmlUnescape(s string) string { return xmlUnrepl.Replace(s) }

func between(s, a, b string) string {
	_, rest, ok := strings.Cut(s, a)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, b)
	return v
}

// ---- one copy per user ---------------------------------------------------------------------------------------

// SingleInstance holds an exclusive lock on <DataDir>/orbit.lock while Orbit runs (the OS drops it on exit).
func SingleInstance() (release func(), alreadyRunning bool) {
	f, err := os.OpenFile(filepath.Join(DataDir(), "orbit.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, false
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return func() {}, errors.Is(err, unix.EWOULDBLOCK)
	}
	return func() { unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, false
}

func AttachConsole()   {}
func HardenDLLSearch() {}

// ---- the control socket (show / quit / task from a second launch, the CLI and the installer) -------------------

var ErrNotRunning = errors.New("Orbithread is not running")

// PipeName is the per-user control socket: inside the 0700 data folder.
func PipeName() (string, error) {
	p := filepath.Join(DataDir(), "orbit.sock")
	if len(p) >= 100 { // sun_path is 104 bytes
		return "", errors.New("control socket path too long")
	}
	return p, nil
}

// PipeServe answers one-line commands on the control socket until stop is called. Only this user's processes
// get an answer (the folder is 0700 and the peer's uid is checked).
func PipeServe(handle func(cmd string) string) (stop func(), err error) {
	name, err := PipeName()
	if err != nil {
		return nil, err
	}
	if _, err := PipeCall("", 300*time.Millisecond); err == nil {
		return nil, errors.New("control socket: another Orbithread answers")
	}
	os.Remove(name) // stale, from a crash
	ln, err := net.Listen("unix", name)
	if err != nil {
		return nil, fmt.Errorf("control socket: %w", err)
	}
	os.Chmod(name, 0o600)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveControl(c, handle)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			ln.Close()
			os.Remove(name)
		})
	}, nil
}

func serveControl(c net.Conn, handle func(string) string) {
	defer c.Close()
	if !peerIsMe(c) {
		return
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(&io128{c}).ReadString('\n')
	cmd := strings.TrimSpace(line)
	if cmd == "" || err != nil && line == "" {
		return
	}
	c.SetDeadline(time.Now().Add(30 * time.Second))
	c.Write([]byte(handle(cmd) + "\n"))
}

// io128 caps a command at 128 bytes.
type io128 struct{ c net.Conn }

func (r *io128) Read(p []byte) (int, error) { return r.c.Read(p[:min(len(p), 128)]) }

func peerIsMe(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	me := false
	raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		me = err == nil && int(cred.Uid) == os.Getuid()
	})
	return me
}

// PipeCall sends cmd to the running Orbit of this user and returns its answer (ErrNotRunning if none).
func PipeCall(cmd string, timeout time.Duration) (string, error) {
	name, err := PipeName()
	if err != nil {
		return "", err
	}
	c, err := net.DialTimeout("unix", name, timeout)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ECONNREFUSED) {
			return "", ErrNotRunning
		}
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout + time.Second))
	if _, err := c.Write([]byte(cmd + "\n")); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// ---- Dock badge and the global shortcut ----------------------------------------------------------------------

// SetTaskbarBadge shows the unread phone notifications on the Dock icon (visible while the window is open).
func SetTaskbarBadge(unread int) {
	label := ""
	switch {
	case unread > 99:
		label = "99+"
	case unread > 0:
		label = itoa(unread)
	}
	cocoa.Async(func() {
		cocoa.Send(cocoa.Send(cocoa.App(), "dockTile"), "setBadgeLabel:", cocoa.String(label))
	})
}

// Carbon's hot keys are still the only public global shortcut API that needs no Accessibility permission. One
// handler serves every Orbit hot key: it reads which one fired (its EventHotKeyID) and calls that one's onPress —
// id 1 the flyout's ⌃⌥O (SetHotkey), id 2 the quick launcher's preset (SetLauncherHotkey, launcher.go), ids 3 and 4
// the meeting shortcuts (SetActionHotkey, hotkeyaction_darwin.go), 5 to 9 Ask Claude's (hotkeyclaude_darwin.go).
var hotkey struct {
	sync.Mutex
	ref      uintptr // EventHotKeyRef of the flyout's hot key, 0 = not registered
	launcher uintptr // EventHotKeyRef of the launcher's, 0 = not registered
	handler  bool    // the Carbon event handler is installed
	onPress  func()  // id 1
	onLaunch func()  // id 2
}

// EventHotKeyIDs (signature "orbt").
const (
	hotkeyFlyout   = 1
	hotkeyLauncher = 2
)

var (
	carbonAppTarget  func() uintptr
	carbonInstall    func(target, handler uintptr, n uint32, types *eventTypeSpec, user uintptr, out *uintptr) int32
	carbonRegister   func(code, mods uint32, id hotKeyID, target uintptr, opts uint32, out *uintptr) int32
	carbonUnregister func(ref uintptr) int32
	carbonParam      func(event uintptr, name, typ uint32, outType *uint32, size uint64, outSize *uint64, out *hotKeyID) int32
	hotkeyCallback   uintptr
	carbonOnce       sync.Once
	carbonOK         bool
)

type eventTypeSpec struct{ Class, Kind uint32 }
type hotKeyID struct{ Signature, ID uint32 }

func loadCarbon() bool {
	carbonOnce.Do(func() {
		carbonOK = cocoa.Func(&carbonAppTarget, "Carbon", "GetApplicationEventTarget") &&
			cocoa.Func(&carbonInstall, "Carbon", "InstallEventHandler") &&
			cocoa.Func(&carbonRegister, "Carbon", "RegisterEventHotKey") &&
			cocoa.Func(&carbonUnregister, "Carbon", "UnregisterEventHotKey") &&
			cocoa.Func(&carbonParam, "Carbon", "GetEventParameter")
		if carbonOK {
			// Runs on the main thread (Carbon dispatches from the main run loop), never while SetHotkey /
			// SetLauncherHotkey hold the lock there.
			hotkeyCallback = purego.NewCallback(func(callRef, event, user uintptr) uintptr {
				// GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL,
				// sizeof(EventHotKeyID), NULL, &id)
				var id hotKeyID
				if carbonParam(event, fourCC("----"), fourCC("hkid"), nil, 8, nil, &id) != 0 || id.Signature != fourCC("orbt") {
					st := int32(eventNotHandledErr) // someone else's: let it go on
					return uintptr(uint32(st))
				}
				hotkey.Lock()
				var f func()
				switch id.ID {
				case hotkeyFlyout:
					f = hotkey.onPress
				case hotkeyLauncher:
					f = hotkey.onLaunch
				default:
					f = actionHotkeys.onPress[id.ID]
				}
				hotkey.Unlock()
				if f != nil {
					go f()
				}
				return 0
			})
		}
	})
	return carbonOK
}

const (
	eventHotKeyExistsErr = -9878
	eventNotHandledErr   = -9874
)

// carbonHotKey installs the handler (once) and registers one hot key with RegisterEventHotKey's options (0 or
// kEventHotKeyExclusive). Main thread, hotkey locked.
func carbonHotKey(code, mods, id, opts uint32) (uintptr, error) {
	if !hotkey.handler {
		spec := eventTypeSpec{Class: fourCC("keyb"), Kind: 5} // kEventClassKeyboard, kEventHotKeyPressed
		var ref uintptr
		if st := carbonInstall(carbonAppTarget(), hotkeyCallback, 1, &spec, 0, &ref); st != 0 {
			return 0, fmt.Errorf("InstallEventHandler: %d", st)
		}
		hotkey.handler = true
	}
	var ref uintptr
	switch st := carbonRegister(code, mods, hotKeyID{fourCC("orbt"), id}, carbonAppTarget(), opts, &ref); st {
	case 0:
		return ref, nil
	case eventHotKeyExistsErr:
		return 0, ErrHotkeyTaken
	default:
		return 0, fmt.Errorf("RegisterEventHotKey: %d", st)
	}
}

// kEventHotKeyExclusive (CarbonEvents.h, 1 << 0): the registration fails with eventHotKeyExistsErr when another app
// already holds the combination (and, while held, blocks others from registering it).
const kEventHotKeyExclusive = 1

// launcherHotKey registers the launcher's combination (or a meeting shortcut's: id), ErrHotkeyTaken when it is in use elsewhere. A plain Carbon
// registration succeeds even when another app (Alfred, Raycast: MASShortcut / HotKey style, no options) registered
// the same keys — both then get every press — so automatic mode's fallback would never run. So:
//   - a combination macOS itself has (System Settings ▸ Keyboard Shortcuts: Spotlight, input sources, Mission
//     Control…, CopySymbolicHotKeys, enabled ones) is taken: the window server eats the press before any app;
//   - an exclusive registration probes for another app's registration, then is swapped for a plain one, so Orbit
//     never blocks an app the user starts later (at login Orbit often starts before Alfred: an exclusive hold would
//     break the shortcut the user set up there deliberately).
//
// Not detectable: apps that read keys with a CGEventTap or other non-Carbon hooks, and (should exclusivity only see
// other exclusive holders on some macOS version) an app registered without options — PROTOCOL 23.4 tells the user to
// pick another preset when the launcher doesn't open. Main thread, hotkey locked.
func launcherHotKey(code, mods, id uint32) (uintptr, error) {
	if symbolicHotKeyTaken(code, mods) {
		return 0, ErrHotkeyTaken
	}
	ref, err := carbonHotKey(code, mods, id, kEventHotKeyExclusive)
	if err != nil {
		return 0, err
	}
	carbonUnregister(ref)
	return carbonHotKey(code, mods, id, 0)
}

var (
	copySymbolicHotKeys func(out *ID) int32 // HIToolbox (Carbon): OSStatus CopySymbolicHotKeys(CFArrayRef *)
	symbolicOnce        sync.Once
	symbolicOK          bool
)

// symbolicHotKeyTaken: an enabled system shortcut (CopySymbolicHotKeys: an array of dictionaries with the CFSTR keys
// below, modifiers in Carbon's masks) is code + mods. Not thread-safe per the header: main thread only.
func symbolicHotKeyTaken(code, mods uint32) bool {
	symbolicOnce.Do(func() { symbolicOK = cocoa.Func(&copySymbolicHotKeys, "Carbon", "CopySymbolicHotKeys") })
	if !symbolicOK {
		return false
	}
	var arr ID
	if copySymbolicHotKeys(&arr) != 0 || arr == 0 {
		return false
	}
	defer cocoa.Release(arr) // Copy rule; CFArray / CFDictionary / CFNumber are toll-free NSArray / NSDictionary / NSNumber
	const mask = carbonCmd | carbonShift | carbonOption | carbonControl
	kCode, kMods, kOn := cocoa.String("kHISymbolicHotKeyCode"), cocoa.String("kHISymbolicHotKeyModifiers"),
		cocoa.String("kHISymbolicHotKeyEnabled")
	for _, d := range cocoa.Items(arr) {
		c, m, on := cocoa.Send(d, "objectForKey:", kCode), cocoa.Send(d, "objectForKey:", kMods), cocoa.Send(d, "objectForKey:", kOn)
		if c == 0 || m == 0 || on == 0 || !cocoa.Get[bool](on, "boolValue") {
			continue
		}
		if uint32(cocoa.Get[int64](c, "longLongValue")) == code && uint32(cocoa.Get[int64](m, "longLongValue"))&mask == mods {
			return true
		}
	}
	return false
}

// SetHotkey registers (on) or removes Control-Option-O; onPress runs on a new goroutine per press.
func SetHotkey(on bool, onPress func()) (string, error) {
	if !loadCarbon() {
		return "", ErrUnsupported
	}
	hotkey.Lock()
	hotkey.onPress = onPress
	hotkey.Unlock()
	var err error
	cocoa.Main(func() {
		hotkey.Lock()
		defer hotkey.Unlock()
		if hotkey.ref != 0 {
			carbonUnregister(hotkey.ref)
			hotkey.ref = 0
		}
		if !on {
			return
		}
		const kVKANSIO = 0x1F
		hotkey.ref, err = carbonHotKey(kVKANSIO, carbonControl|carbonOption, hotkeyFlyout, 0)
	})
	if err != nil || !on {
		return "", err
	}
	return HotkeyName, nil
}

// SetLauncherHotkey registers the quick launcher's preset id (LauncherKeys), replacing the one registered before,
// or only removes it ("" ); onPress runs on a new goroutine per press. Returns the preset's name; ErrHotkeyTaken
// when macOS or another app has it (launcherHotKey: what can and can't be detected).
func SetLauncherHotkey(id string, onPress func()) (string, error) {
	if f := onPress; f != nil { // OpenLauncher tells a hotkey press from a menu bar click (lnchHotkey)
		onPress = func() {
			lnchHotkey.Add(1)
			defer lnchHotkey.Add(-1)
			f()
		}
	}
	var k LauncherKey
	if id != "" {
		var ok bool
		if k, ok = LauncherKeyByID(id); !ok {
			return "", fmt.Errorf("unknown launcher hotkey %q", id)
		}
	}
	if !loadCarbon() {
		if id == "" {
			return "", nil
		}
		return "", ErrUnsupported
	}
	hotkey.Lock()
	hotkey.onLaunch = onPress
	hotkey.Unlock()
	var err error
	cocoa.Main(func() {
		hotkey.Lock()
		defer hotkey.Unlock()
		if hotkey.launcher != 0 {
			carbonUnregister(hotkey.launcher)
			hotkey.launcher = 0
		}
		if id == "" {
			return
		}
		hotkey.launcher, err = launcherHotKey(k.code, k.mods, hotkeyLauncher)
	})
	if err != nil || id == "" {
		return "", err
	}
	return k.Name, nil
}

func fourCC(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}
