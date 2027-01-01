// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

// Windows implementation (the product). By topic:
//
//	platform_windows.go   dirs, power/battery, actions, processes, single instance, console, dialogs
//	net_windows.go        Network, WakeInfos (iphlpapi + wlanapi)
//	bluetooth_windows.go  Accessories (SetupAPI device properties)
//	install_windows.go    Autostart, Install, Uninstall, firewall rule
//	window_windows.go     dashboard window (WebView2 → Edge --app → browser)
//	toast_windows.go      toasts (WinRT, see winrt_windows.go)
//	desktop_windows.go    ring, clipboard, Downloads\Orbit, laptop location (WinRT Geolocator)
package platform

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")
	powrprof = windows.NewLazySystemDLL("powrprof.dll")

	procGetSystemPowerStatus     = kernel32.NewProc("GetSystemPowerStatus")
	procGetTickCount64           = kernel32.NewProc("GetTickCount64")
	procAttachConsole            = kernel32.NewProc("AttachConsole")
	procAdjustTokenPrivileges    = advapi32.NewProc("AdjustTokenPrivileges")
	procLockWorkStation          = user32.NewProc("LockWorkStation")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSendInput                = user32.NewProc("SendInput")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procSetSuspendState          = powrprof.NewProc("SetSuspendState")
	procGetPwrCapabilities       = powrprof.NewProc("GetPwrCapabilities")
)

// ---- folders -------------------------------------------------------------------------------------------

func Hostname() string { h, _ := os.Hostname(); return h }

func ConfigDir() string {
	if d, ok := inSandbox("config"); ok {
		return d
	}
	return ensure(configDir())
}
func DataDir() string {
	if d, ok := inSandbox("data"); ok {
		return d
	}
	return ensure(dataDir())
}
func InstallDir() string   { return filepath.Join(localAppData(), "Programs", "Orbit") }
func InstalledExe() string { return filepath.Join(InstallDir(), "Orbit.exe") }
func IsInstalled() bool    { return isFile(InstalledExe()) }

func configDir() string {
	return filepath.Join(knownFolder("APPDATA", windows.FOLDERID_RoamingAppData), "Orbit")
}
func dataDir() string      { return filepath.Join(localAppData(), "Orbit") }
func localAppData() string { return knownFolder("LOCALAPPDATA", windows.FOLDERID_LocalAppData) }

// knownFolder asks the shell (SHGetKnownFolderPath) first: environment variables are inherited from whoever
// started Orbit and must not decide where it installs or keeps its data. env is only a fallback.
func knownFolder(env string, id *windows.KNOWNFOLDERID) string {
	if p, err := windows.KnownFolderPath(id, 0); err == nil && p != "" {
		return p
	}
	return os.Getenv(env)
}

func ensure(p string) string { _ = os.MkdirAll(p, 0o700); return p }

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

// wstr converts for Win32 calls; unlike windows.StringToUTF16Ptr it never panics (NULs are dropped).
func wstr(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	}
	return p
}

func system32(name string) string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = filepath.Join(os.Getenv("SystemRoot"), "System32")
	}
	return filepath.Join(dir, name)
}

func TailscaleCLI(override string) string {
	if override != "" && isFile(override) {
		return override
	}
	// The known folder, not %ProgramFiles% or PATH: the CLI answers WhoIs, so it must be the installed one.
	pf := knownFolder("ProgramW6432", windows.FOLDERID_ProgramFiles)
	if pf == "" {
		pf = `C:\Program Files`
	}
	if p := filepath.Join(pf, "Tailscale", "tailscale.exe"); isFile(p) {
		return p
	}
	return ""
}

// ---- power state ---------------------------------------------------------------------------------------

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func Battery() *model.Battery {
	var s systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return nil
	}
	return batteryFrom(s)
}

func batteryFrom(s systemPowerStatus) *model.Battery {
	known := s.BatteryFlag != 255 // 255 = status unknown (all bits set, so don't read it as flags)
	if (known && s.BatteryFlag&128 != 0) || s.BatteryLifePercent > 100 {
		return nil // 128 = no system battery; percent 255 = unknown
	}
	return &model.Battery{
		Level:    int(s.BatteryLifePercent),
		Charging: known && s.BatteryFlag&8 != 0,
		Plugged:  s.ACLineStatus == 1,
	}
}

func Uptime() time.Duration {
	lo, hi, _ := procGetTickCount64.Call()
	ms := uint64(lo)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		ms |= uint64(hi) << 32 // ULONGLONG comes back in EDX:EAX on 386
	}
	return time.Duration(ms) * time.Millisecond
}

func HibernateAvailable() bool {
	var caps [128]byte // SYSTEM_POWER_CAPABILITIES (76 bytes)
	if r, _, _ := procGetPwrCapabilities.Call(uintptr(unsafe.Pointer(&caps[0]))); r == 0 {
		return false
	}
	return caps[6] != 0 && caps[8] != 0 // SystemS4 && HiberFilePresent
}

// ---- actions -------------------------------------------------------------------------------------------

var mediaKeys = map[string]uint16{
	model.ActMute:       0xAD, // VK_VOLUME_MUTE
	model.ActVolumeDown: 0xAE,
	model.ActVolumeUp:   0xAF,
	model.ActPlayPause:  0xB3, // VK_MEDIA_PLAY_PAUSE
	model.ActNext:       0xB0,
	model.ActPrevious:   0xB1,
	model.ActPauseMedia: 0xB2, // VK_MEDIA_STOP
}

var errNoShutdownPending = errors.New("no shutdown or restart is pending")

// Do runs a built-in action. sleep/hibernate return only after the machine wakes up again.
// delaySec (0..3600) applies to shutdown/restart (shutdown.exe /t) and logoff/hibernate (timer; "cancel" stops it).
func Do(action string, delaySec int) error {
	delay := min(max(delaySec, 0), 3600)
	switch action {
	case model.ActShutdown:
		return shutdownExe("/s", "/f", "/t", strconv.Itoa(delay))
	case model.ActRestart:
		return shutdownExe("/r", "/f", "/t", strconv.Itoa(delay))
	case model.ActCancel:
		stopped := cancelDelayed()
		err := shutdownExe("/a")
		if stopped && errors.Is(err, errNoShutdownPending) {
			return nil
		}
		return err
	case model.ActSleep:
		return suspend(false)
	case model.ActHibernate:
		if !HibernateAvailable() {
			return ErrUnsupported
		}
		return delayed(delay, func() error { return suspend(true) })
	case model.ActLock:
		if r, _, e := procLockWorkStation.Call(); r == 0 {
			return fmt.Errorf("LockWorkStation: %w", e)
		}
		return nil
	case model.ActLogoff:
		return delayed(delay, func() error { return windows.ExitWindowsEx(windows.EWX_LOGOFF, 0) })
	case model.ActScreenOff:
		const hwndBroadcast, wmSyscommand, scMonitorpower = 0xFFFF, 0x0112, 0xF170
		if r, _, e := procPostMessageW.Call(hwndBroadcast, wmSyscommand, scMonitorpower, 2); r == 0 {
			return fmt.Errorf("PostMessage: %w", e)
		}
		return nil
	case model.ActRing:
		return startRing()
	case model.ActRingStop:
		stopRing()
		return nil
	}
	if vk, ok := mediaKeys[action]; ok {
		return pressKey(vk)
	}
	return ErrUnsupported
}

func shutdownExe(args ...string) error {
	out, err := HiddenCommand(system32("shutdown.exe"), args...).CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return err
	}
	if ee.ExitCode() == 1116 { // ERROR_NO_SHUTDOWN_IN_PROGRESS
		return errNoShutdownPending
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return fmt.Errorf("shutdown.exe: %s", msg)
	}
	return fmt.Errorf("shutdown.exe: exit code %d", ee.ExitCode())
}

var pending struct {
	sync.Mutex
	t *time.Timer
}

// delayed runs f now, or after sec seconds (replacing any earlier delayed action).
func delayed(sec int, f func() error) error {
	if sec <= 0 {
		return f()
	}
	pending.Lock()
	defer pending.Unlock()
	if pending.t != nil {
		pending.t.Stop()
	}
	pending.t = time.AfterFunc(time.Duration(sec)*time.Second, func() {
		if err := f(); err != nil {
			log.Printf("delayed action: %v", err)
		}
	})
	return nil
}

func cancelDelayed() bool {
	pending.Lock()
	defer pending.Unlock()
	stopped := pending.t != nil && pending.t.Stop()
	pending.t = nil
	return stopped
}

func suspend(hibernate bool) error {
	if err := enableShutdownPrivilege(); err != nil {
		return err
	}
	h := uintptr(0)
	if hibernate {
		h = 1
	}
	if r, _, e := procSetSuspendState.Call(h, 0, 0); r == 0 {
		return fmt.Errorf("SetSuspendState: %w", e)
	}
	return nil
}

func enableShutdownPrivilege() error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer tok.Close()
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.LookupPrivilegeValue(nil, wstr("SeShutdownPrivilege"), &tp.Privileges[0].Luid); err != nil {
		return fmt.Errorf("LookupPrivilegeValue: %w", err)
	}
	// Called directly: success with ERROR_NOT_ALL_ASSIGNED is only visible through the last error.
	r, _, e := procAdjustTokenPrivileges.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0)
	if r == 0 {
		return fmt.Errorf("AdjustTokenPrivileges: %w", e)
	}
	if e == windows.ERROR_NOT_ALL_ASSIGNED {
		return errors.New("this user may not shut down or suspend the machine (SeShutdownPrivilege)")
	}
	return nil
}

// INPUT for SendInput: the union is sized by MOUSEINPUT, so pad KEYBDINPUT up to it.
// Go's natural alignment then gives 40 bytes on amd64/arm64 and 28 on 386, matching sizeof(INPUT).
type keybdInput struct {
	Vk, Scan    uint16
	Flags, Time uint32
	ExtraInfo   uintptr
}

type mouseInput struct {
	Dx, Dy                 int32
	MouseData, Flags, Time uint32
	ExtraInfo              uintptr
}

type input struct {
	Type uint32
	Ki   keybdInput
	_    [unsafe.Sizeof(mouseInput{}) - unsafe.Sizeof(keybdInput{})]byte
}

func pressKey(vk uint16) error {
	const inputKeyboard, extended, keyUp = 1, 0x1, 0x2
	in := [2]input{
		{Type: inputKeyboard, Ki: keybdInput{Vk: vk, Flags: extended}},
		{Type: inputKeyboard, Ki: keybdInput{Vk: vk, Flags: extended | keyUp}},
	}
	n, _, e := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	if n != uintptr(len(in)) {
		return fmt.Errorf("SendInput blocked (locked screen or elevated window in front): %w", e)
	}
	return nil
}

// ---- processes -----------------------------------------------------------------------------------------

// RunDetached starts a program in its own process group (custom commands, the installed Orbit after install or
// update). Nothing is hidden: GUI programs show normally and a console program gets its own visible console
// window. Scripts (.bat, .cmd, .ps1, …), documents, folders and URIs are handed to the shell ("open"), so they
// run exactly as a double-click would — a script interpreter is never started invisibly.
func RunDetached(path string, args []string) error {
	if ext := strings.ToLower(filepath.Ext(path)); strings.Contains(path, "://") || (ext != ".exe" && ext != ".com") {
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = syscall.EscapeArg(a)
		}
		return shellOpen(path, strings.Join(quoted, " "))
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE | windows.CREATE_NEW_PROCESS_GROUP}
	if filepath.IsAbs(path) {
		cmd.Dir = filepath.Dir(path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// HiddenCommand returns a command whose console (if any) is never shown, for system tools whose output Orbit
// reads (shutdown.exe, tailscale.exe). Script interpreters are refused: Orbit never runs hidden scripts.
func HiddenCommand(name string, args ...string) *exec.Cmd {
	return hiddenCommandContext(context.Background(), name, args...)
}

// HiddenCommandContext is HiddenCommand killed when ctx ends (adb, PROTOCOL 24).
func HiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	return hiddenCommandContext(ctx, name, args...)
}

func hiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if interpreter(name) {
		cmd.Err = fmt.Errorf("refusing to run %s without a window", filepath.Base(name))
		return cmd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// interpreter reports script hosts and other programs that run arbitrary code given on their command line.
func interpreter(name string) bool {
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") {
	case "cmd", "powershell", "pwsh", "powershell_ise", "wscript", "cscript", "mshta", "rundll32", "regsvr32",
		"msiexec", "bash", "wsl", "python", "pythonw", "py", "node", "conhost", "schtasks", "reg", "bitsadmin", "certutil":
		return true
	}
	return false
}

// withCOM runs f on a locked thread with COM initialised (ShellExecute may activate shell extensions).
func withCOM(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || err == syscall.Errno(1) { // S_FALSE
		defer windows.CoUninitialize()
	}
	return f()
}

func shellOpen(file, args string) error {
	return withCOM(func() error {
		var a *uint16
		if args != "" {
			a = wstr(args)
		}
		return windows.ShellExecute(0, wstr("open"), wstr(file), a, nil, windows.SW_SHOWNORMAL)
	})
}

func OpenBrowser(url string) error { return shellOpen(url, "") }

// ---- app plumbing --------------------------------------------------------------------------------------

func SingleInstance() (release func(), alreadyRunning bool) {
	h, err := windows.CreateMutex(nil, false, wstr(`Local\OrbitAgent`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		// We were just launched by the user, so we may hand our foreground right to the running
		// instance: its dashboard window can then come to the front when we ask it to show.
		const asfwAny = ^uintptr(0)
		procAllowSetForegroundWindow.Call(asfwAny)
		return func() {}, true
	}
	if h == 0 {
		log.Printf("single instance mutex: %v", err)
		return func() {}, false
	}
	var once sync.Once
	return func() { once.Do(func() { windows.CloseHandle(h) }) }, false
}

// AttachConsole lets the GUI-subsystem exe print to the console it was started from. Std handles that are
// already valid (pipes/files, e.g. when started from WSL or with redirection) are kept.
func AttachConsole() {
	bad := func(std uint32) bool {
		h, err := windows.GetStdHandle(std)
		if err != nil || h == 0 || h == windows.InvalidHandle {
			return true
		}
		t, _ := windows.GetFileType(h)
		return t == windows.FILE_TYPE_UNKNOWN
	}
	in, out, errOut := bad(windows.STD_INPUT_HANDLE), bad(windows.STD_OUTPUT_HANDLE), bad(windows.STD_ERROR_HANDLE)
	if !in && !out && !errOut {
		return
	}
	const attachParentProcess = ^uintptr(0)
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		return // no parent console (started from Explorer): nothing to print to
	}
	if out || errOut {
		if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			if out {
				os.Stdout = f
				windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(f.Fd()))
			}
			if errOut {
				os.Stderr = f
				windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
			}
		}
	}
	if in {
		if f, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
			os.Stdin = f
			windows.SetStdHandle(windows.STD_INPUT_HANDLE, windows.Handle(f.Fd()))
		}
	}
}

const (
	mbOK              = 0x0
	mbYesNo           = 0x4
	mbIconQuestion    = 0x20
	mbIconInformation = 0x40
	mbSetForeground   = 0x10000
	mbTopmost         = 0x40000
	idYes             = 6
)

func Confirm(title, text string) bool {
	return messageBox(title, text, mbYesNo|mbIconQuestion) == idYes
}
func Alert(title, text string) { messageBox(title, text, mbOK|mbIconInformation) }

func messageBox(title, text string, style uint32) int32 {
	r, _ := windows.MessageBox(0, wstr(text), wstr(title), style|mbSetForeground|mbTopmost)
	return r
}
