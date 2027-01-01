// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

// Development stand-in so the core builds, tests and demos on Linux/WSL. Not a product target.
package platform

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"orbit/internal/model"
)

var started = time.Now()

func Hostname() string { h, _ := os.Hostname(); return h }

func ConfigDir() string {
	if d, ok := inSandbox("config"); ok {
		return d
	}
	return ensure(filepath.Join(home(), ".config", "orbit"))
}
func DataDir() string {
	if d, ok := inSandbox("data"); ok {
		return d
	}
	return ensure(filepath.Join(home(), ".local", "share", "orbit"))
}
func InstallDir() string {
	return filepath.Join(home(), ".local", "share", "orbit", "bin")
}
func InstalledExe() string     { return filepath.Join(InstallDir(), "orbit") }
func IsInstalled() bool        { _, err := os.Stat(InstalledExe()); return err == nil }
func InstalledVersion() string { return "" }

func TailscaleCLI(override string) string {
	if override != "" {
		if _, err := os.Stat(override); err == nil {
			return override
		}
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	return ""
}

func Battery() *model.Battery                           { return nil }
func Network() model.Network                            { return model.Network{Type: "ethernet"} }
func WakeInfos() []model.WakeInfo                       { return nil }
func Accessories(ctx context.Context) []model.Accessory { return nil }
func Uptime() time.Duration                             { return time.Since(started) }
func HibernateAvailable() bool                          { return false }

func Location(ctx context.Context) (*model.Location, error) { return nil, nil }

func Do(action string, delaySec int) error { return ErrUnsupported }
func RunDetached(path string, args []string) error {
	return exec.Command(path, args...).Start()
}
func HiddenCommand(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

// HiddenCommandContext is HiddenCommand killed when ctx ends.
func HiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func Autostart() bool                  { return false }
func SetAutostart(enabled bool) error  { return errors.New("autostart is Windows only") }
func Install(opt InstallOptions) error { return errors.New("install is Windows only") }
func Uninstall(purge bool) error       { return errors.New("uninstall is Windows only") }
func RemoveReplacedExes()              {}
func SingleInstance() (func(), bool)   { return func() {}, false }
func AttachConsole()                   {}
func Confirm(title, text string) bool  { return false }
func Alert(title, text string)         {}
func OpenWindow(url string)            {}
func CloseWindow()                     {}
func SetWindowMode(screen bool)        {}
func OpenFlyout(launch func() string)  {}
func OpenBrowser(url string) error     { return exec.Command("xdg-open", url).Start() }
func OpenPath(path string) error       { return exec.Command("xdg-open", path).Start() }

func SetupNotifications(iconPNG []byte)       {}
func Notify(n Note)                           { log.Printf("notify (%d chars)", len(n.Title)+len(n.Text)) }
func NotifyAndWait(n Note, max time.Duration) { Notify(n) }
func ClipboardText() (string, error)          { return "", ErrUnsupported }
func SetClipboardText(text string) error {
	return ErrUnsupported
}
func DownloadsDir() string {
	if d, ok := inSandbox("downloads"); ok {
		return d
	}
	return ensure(filepath.Join(home(), "Downloads", "Orbit"))
}
func DocumentsDir() string {
	if d, ok := inSandbox("documents"); ok {
		return d
	}
	return filepath.Join(home(), "Documents")
}

func Monitors() ([]Monitor, error)                                { return nil, ErrUnsupported }
func OpenScreen(m Monitor, scale float64) (Grabber, error)        { return nil, ErrUnsupported }
func SendInputEvents(m Monitor, evs []InputEvent) error           { return ErrUnsupported }
func WatchClipboard(onChange func()) (func(), error)              { return nil, ErrUnsupported }
func ClipboardSnapshot() (text string, sensitive bool, err error) { return "", false, ErrUnsupported }
func HelloAvailable() bool                                        { return false }
func SetKeepAwake(on bool) error                                  { return ErrUnsupported }
func SetSystemAwake(on bool) error                                { return ErrUnsupported }
func SetAwayAwake(on bool) error                                  { return ErrUnsupported }
func PairedBluetooth(ctx context.Context) ([]BTDevice, error)     { return nil, ErrUnsupported }
func VerifyUser(message string) (bool, error)                     { return false, ErrUnsupported }

func HardenDLLSearch()                                   {}
func MarkDownloaded(path string) error                   { return nil }
func ShowShareBanner(text string, onStop, onOpen func()) {}
func HideShareBanner()                                   {}
func ShowCalls(calls []PopupCall, act func(phoneID, action string) error) bool {
	return false
}
func Consent(peerName, perm, detail string) (bool, bool) { return false, false }

func FreeSpace(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

func home() string           { h, _ := os.UserHomeDir(); return h }
func ensure(p string) string { _ = os.MkdirAll(p, 0o700); return p }

func loadNow() Load { return Load{CPU: -1} }
