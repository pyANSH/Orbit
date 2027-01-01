// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The Linux system layer (Ubuntu 22.04 / 24.04 LTS and similar desktops). By topic:
//
//	platform_linux.go   paths (XDG), names, processes, opening URLs and files, single instance, misc
//	dbus_linux.go       D-Bus helpers (session and system bus)
//	session_linux.go    the graphical session's environment (Wayland / X11, imported from systemd when missing)
//	system_linux.go     battery (UPower, /sys), network (NetworkManager, /proc + /sys), Wake-on-LAN info, uptime
//	bluetooth_linux.go  BlueZ: paired devices and their battery
//	actions_linux.go    Do (logind power and lock, screen off, volume, media, ring), keep awake
//	install_linux.go    systemd user service (autostart, install / uninstall)
//	window_linux.go     the dashboard in the browser, dialogs (zenity / kdialog), consent, the share banner
//	notify_linux.go     desktop notifications (org.freedesktop.Notifications) with actions
//	clipboard_linux.go  wl-clipboard (Wayland) / xclip / xsel (X11)
//	media_linux.go      MPRIS now playing + control
//	ipcauth_linux.go    the control socket, the dashboard's loopback peer check (/proc/net/tcp), stored secrets
//	screen_linux.go     screen view and control (xdg-desktop-portal + PipeWire, X11), input (portal, uinput, xdotool)
//	linuxsys.go         the pure parsers behind them (tested on every OS)
//
// System tools are run by name from PATH with a timeout and never through a shell.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// toolWait bounds every system tool Orbit runs and waits for.
const toolWait = 10 * time.Second

// tool runs a system tool (looked up on PATH) and returns its stdout; stderr becomes the error text.
func tool(timeout time.Duration, name string, args ...string) (string, error) {
	return toolIn(timeout, nil, name, args...)
}

// toolIn is tool with stdin.
func toolIn(timeout time.Duration, stdin []byte, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		base := filepath.Base(name)
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return string(out), fmt.Errorf("%s: %s", base, firstLine(msg))
		}
		return string(out), fmt.Errorf("%s: %w", base, err)
	}
	return string(out), nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// have reports whether a tool is on PATH.
func have(name string) bool { _, err := exec.LookPath(name); return err == nil }

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

var started = time.Now()

// ---- names and paths ---------------------------------------------------------------------------------------

var hostName struct {
	sync.Mutex
	name string
	at   time.Time
}

// Hostname is the computer's pretty name (Settings → About → Device Name, systemd-hostnamed) when one is set, else
// the host name. Cached 5 minutes.
func Hostname() string {
	hostName.Lock()
	defer hostName.Unlock()
	if !hostName.at.IsZero() && time.Since(hostName.at) < 5*time.Minute {
		return hostName.name
	}
	name := ""
	if conn, err := systemBus(); err == nil {
		if v, err := dbusProp(conn, "org.freedesktop.hostname1", "/org/freedesktop/hostname1",
			"org.freedesktop.hostname1", "PrettyHostname"); err == nil {
			name = strings.TrimSpace(vString(v))
		}
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	hostName.name, hostName.at = name, time.Now()
	return name
}

func home() string           { h, _ := os.UserHomeDir(); return h }
func ensure(p string) string { _ = os.MkdirAll(p, 0o700); return p }

// xdgDir is $env when it is an absolute path, else ~/<fallback>.
func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(home(), fallback)
}

// ConfigDir is $XDG_CONFIG_HOME/orbit (~/.config/orbit), created if missing.
func ConfigDir() string {
	if d, ok := inSandbox("config"); ok {
		return d
	}
	return ensure(filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "orbit"))
}

// DataDir is $XDG_DATA_HOME/orbit (~/.local/share/orbit: settings, pairings, logs), created if missing.
func DataDir() string {
	if d, ok := inSandbox("data"); ok {
		return d
	}
	return ensure(filepath.Join(xdgDir("XDG_DATA_HOME", ".local/share"), "orbit"))
}

// userDir is an XDG user directory (~/.config/user-dirs.dirs: XDG_DOWNLOAD_DIR, …), else ~/<fallback>.
func userDir(key, fallback string) string {
	if data, err := os.ReadFile(filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "user-dirs.dirs")); err == nil {
		if d := parseUserDirs(string(data), home())[key]; d != "" {
			return d
		}
	}
	return filepath.Join(home(), fallback)
}

// DownloadsDir is <Downloads>/Orbit (created if missing): received files land here.
func DownloadsDir() string {
	if d, ok := inSandbox("downloads"); ok {
		return d
	}
	return ensure(filepath.Join(userDir("XDG_DOWNLOAD_DIR", "Downloads"), "Orbit"))
}

// DocumentsDir is the XDG Documents folder (not created).
func DocumentsDir() string {
	if d, ok := inSandbox("documents"); ok {
		return d
	}
	return userDir("XDG_DOCUMENTS_DIR", "Documents")
}

// TailscaleCLI: override when it exists, else tailscale on PATH (/usr/bin/tailscale from the package).
func TailscaleCLI(override string) string {
	if override != "" && isFile(override) {
		return override
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/bin/tailscale", "/usr/local/bin/tailscale", "/snap/bin/tailscale"} {
		if isFile(p) {
			return p
		}
	}
	return ""
}

// Uptime is the time since boot (/proc/uptime), else since Orbit started.
func Uptime() time.Duration {
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		if d, ok := parseProcUptime(string(data)); ok {
			return d
		}
	}
	return time.Since(started)
}

// ---- processes ------------------------------------------------------------------------------------------------

// RunDetached starts a program in its own process group (custom commands, the installed Orbit). Only real programs
// (ELF executables) are started directly; documents, folders, URLs and scripts go to xdg-open, so they open exactly
// as a double-click in the file manager would — a script interpreter is never started invisibly.
func RunDetached(path string, args []string) error {
	target := path
	if !strings.Contains(path, "/") && !strings.Contains(path, "://") {
		if p, err := exec.LookPath(path); err == nil {
			target = p
		}
	}
	if !strings.Contains(path, "://") && isELF(target) {
		cmd := exec.Command(target, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if filepath.IsAbs(target) {
			cmd.Dir = filepath.Dir(target)
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait() // reap it when it exits
		return nil
	}
	if len(args) > 0 {
		return fmt.Errorf("%s isn't a program: it can't take arguments", filepath.Base(path))
	}
	return xdgOpen(path)
}

// isELF: path is an executable regular file starting with the ELF magic.
func isELF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return false
	}
	var magic [4]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == "\x7fELF"
}

// xdgOpen hands target (a file, folder or URL) to the desktop's default handler. A target starting with "-" would
// read as an option: refused.
func xdgOpen(target string) error {
	if target == "" || strings.HasPrefix(target, "-") {
		return fmt.Errorf("refusing to open %q", target)
	}
	name := "xdg-open"
	args := []string{target}
	if !have(name) && have("gio") {
		name, args = "gio", []string{"open", target}
	}
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// HiddenCommand returns a command for system tools whose output Orbit reads (tailscale, adb). Script interpreters
// (sh, bash, python, …) are refused: Orbit never runs hidden scripts.
func HiddenCommand(name string, args ...string) *exec.Cmd {
	return HiddenCommandContext(context.Background(), name, args...)
}

// HiddenCommandContext is HiddenCommand killed when ctx ends.
func HiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if scriptInterpreter(name) {
		cmd.Err = fmt.Errorf("refusing to run %s without a window", filepath.Base(name))
		return cmd
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// OpenBrowser opens a URL in the default browser (or the scheme's handler).
func OpenBrowser(url string) error {
	if !strings.Contains(url, ":") {
		return fmt.Errorf("not a URL: %q", url)
	}
	return xdgOpen(url)
}

// OpenPath opens a file or folder like a double-click in the file manager.
func OpenPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return xdgOpen(abs)
}

// ---- one copy per user ---------------------------------------------------------------------------------------

// SingleInstance holds an exclusive lock on <DataDir>/orbit.lock while Orbit runs (the kernel drops it on exit).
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
func HardenDLLSearch() { importSessionEnv() }

// ---- files ----------------------------------------------------------------------------------------------------

// FreeSpace is the bytes available to this user on dir's file system.
func FreeSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// MarkDownloaded: Linux has no Mark of the Web. Received files are written without the executable bit, so nothing
// runs by a double-click; the file manager asks before running anything. The origin is recorded as the
// freedesktop extended attribute some file managers show (best effort: not every file system has user xattrs).
func MarkDownloaded(path string) error {
	if err := unix.Setxattr(path, "user.xdg.origin.url", []byte("orbit:received"), 0); err != nil &&
		!errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EOPNOTSUPP) {
		log.Printf("received file: xattr: %v", err)
	}
	return nil
}

// ---- Windows-only features (no Linux counterpart) ---------------------------------------------------------------

func InstalledVersion() string                                                 { return "" }
func RemoveReplacedExes()                                                      {}
func SetWindowMode(screen bool)                                                {}
func ShowCalls(calls []PopupCall, act func(phoneID, action string) error) bool { return false }
