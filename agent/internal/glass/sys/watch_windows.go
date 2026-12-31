// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// What Windows tells of itself: a hidden window for the taskbar's own messages (shell hook), window events, power,
// devices and displays, and one thread that waits for changed folders. Nothing here reads anything; it only says what
// is to be read.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	ntdll    = windows.NewLazySystemDLL("ntdll.dll")

	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procRegisterWindowMessageW     = user32.NewProc("RegisterWindowMessageW")
	procRegisterShellHookWindow    = user32.NewProc("RegisterShellHookWindow")
	procDeregisterShellHookWindow  = user32.NewProc("DeregisterShellHookWindow")
	procSetWinEventHook            = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent             = user32.NewProc("UnhookWinEvent")
	procRegisterPowerSettingNotify = user32.NewProc("RegisterPowerSettingNotification")
	procUnregisterPowerSetting     = user32.NewProc("UnregisterPowerSettingNotification")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	procSubscribeWnf               = ntdll.NewProc("RtlSubscribeWnfStateChangeNotification")
	procUnsubscribeWnf             = ntdll.NewProc("RtlUnsubscribeWnfStateChangeNotification")
)

const (
	watchClass = "OrbitGlassWatch"

	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSettingChange  = 0x001A
	wmDisplayChange  = 0x007E
	wmPowerBroadcast = 0x0218
	wmDeviceChange   = 0x0219

	hshellActivated  = 4
	hshellRude       = 0x8004
	hshellFlash      = 0x8006
	pbtPowerStatus   = 0x000A
	pbtResume        = 0x0012
	pbtSettingChange = 0x8013

	eventForeground = 0x0003
	eventMinStart   = 0x0016
	eventMinEnd     = 0x0017
	eventCloaked    = 0x8017
	eventUncloaked  = 0x8018
)

var powerSettings = []windows.GUID{
	guid("A7AD8041-B45A-4CAE-87A3-EECBB468A9E1"), // battery percentage
	guid("5D3E9A59-E9D5-4B00-A6BD-FF34FF516548"), // mains or battery
	brightSetting,
	guid("E00958C0-C213-4ACE-AC77-FECCED2EEEA5"), // battery saver
	guid("550E8400-E29B-41D4-A716-446655440000"), // energy saver, Windows 11 24H2 and later
}

var brightSetting = guid("8FFEE2C6-2D01-46BE-ADB9-398ADDC5B4FF") // the panel's brightness

// watchers are the running ones, for the callbacks, of which the process has one each.
var watchers struct {
	sync.RWMutex
	m map[*watch]bool
}

func report(p part) {
	watchers.RLock()
	defer watchers.RUnlock()
	for w := range watchers.m {
		w.to.changed(p)
	}
}

type watch struct {
	to     told
	hwnd   uintptr
	done   chan struct{} // the window's thread ended
	quit   windows.Handle
	dirs   sync.WaitGroup
	net    [2]windows.Handle
	focus  uintptr // subscriptions to the shell's state; 0: this Windows has none
	notes  uintptr
	echo   echo
	hasDND bool
}

type wndClassEx struct {
	size, style        uint32
	proc               uintptr
	clsExtra, wndExtra int32
	instance           uintptr
	icon, cursor, back uintptr
	menu, class        *uint16
	iconSm             uintptr
}

type message struct {
	hwnd    uintptr
	message uint32
	wp, lp  uintptr
	time    uint32
	x, y    int32
}

func wide(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return new(uint16)
	}
	return p
}

var shellHookMessage uint32

var watchClassMade = sync.OnceValue(func() error {
	m, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(wide("SHELLHOOK"))))
	shellHookMessage = uint32(m)
	inst, _, _ := procGetModuleHandleW.Call(0)
	c := wndClassEx{proc: windows.NewCallback(watchProc), instance: inst, class: wide(watchClass)}
	c.size = uint32(unsafe.Sizeof(c))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func watcherOf(hwnd uintptr) *watch {
	watchers.RLock()
	defer watchers.RUnlock()
	for w := range watchers.m {
		if w.hwnd == hwnd {
			return w
		}
	}
	return nil
}

func watchProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case shellHookMessage:
		if w := watcherOf(hwnd); w != nil && shellHookMessage != 0 {
			if wp == hshellFlash {
				w.to.flash(lp)
			} else {
				w.to.changed(partWindows)
			}
		}
		return 0
	case wmDisplayChange:
		report(partBright)
	case wmDeviceChange: // a radio plugged in, a Bluetooth device that came or went
		report(partRadios)
		report(partDevices)
	case wmSettingChange:
		report(partFocus)
	case wmPowerBroadcast:
		switch wp {
		case pbtPowerStatus:
			report(partBattery)
		case pbtResume:
			for _, p := range []part{partBattery, partBright, partNet, partRadios, partNotices, partFocus, partHotspot} {
				report(p)
			}
		case pbtSettingChange:
			if lp != 0 && **(**windows.GUID)(unsafe.Pointer(&lp)) == brightSetting {
				report(partBright)
			} else {
				report(partBattery)
			}
		}
		return 1
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

var (
	winEventProc = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(hook, event, hwnd, object, child, thread, at uintptr) uintptr {
			if hwnd != 0 && int32(object) == 0 { // OBJID_WINDOW: the window itself, not a part of it
				report(partWindows)
			}
			return 0
		})
	})
	netProc = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(ctx, row, kind uintptr) uintptr {
			report(partNet)
			report(partHotspot) // its adapter comes and goes with it
			return 0
		})
	})
	wnfProc = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(name, stamp, typ, ctx, data, size uintptr) uintptr {
			if name == notificationState {
				report(partNotices)
			} else {
				report(partFocus)
			}
			return 0
		})
	})
)

const (
	quietState        = 0x0d83063ea3bf1c75 // WNF_SHEL_QUIETHOURS_ACTIVE_PROFILE_CHANGED
	notificationState = 0x0d83063ea3bc1035 // WNF_SHEL_NOTIFICATIONS: one came or went
)

func subscribe(state uint64) (sub uintptr) {
	if procSubscribeWnf.Find() != nil || procUnsubscribeWnf.Find() != nil {
		return 0
	}
	to := new(uintptr)
	if st, _, _ := procSubscribeWnf.Call(uintptr(unsafe.Pointer(to)), uintptr(state), 0, wnfProc(), 0, 0, 0, 0); int32(st) < 0 {
		return 0
	}
	return *to
}

func (w *watch) start(to told) error {
	w.to = to
	watchers.Lock()
	if watchers.m == nil {
		watchers.m = map[*watch]bool{}
	}
	watchers.m[w] = true
	watchers.Unlock()

	// Neither of these has a documented event. They are the shell's own (see also platform/dnd_windows.go).
	w.focus, w.notes = subscribe(quietState), subscribe(notificationState)
	up := make(chan error, 1)
	w.done = make(chan struct{})
	go w.window(up)
	errs := []error{<-up, w.folders()}

	const afUnspec = 0
	if err := windows.NotifyIpInterfaceChange(afUnspec, netProc(), nil, false, &w.net[0]); err != nil {
		errs = append(errs, fmt.Errorf("NotifyIpInterfaceChange: %w", err))
	}
	if err := windows.NotifyUnicastIpAddressChange(afUnspec, netProc(), nil, false, &w.net[1]); err != nil {
		errs = append(errs, fmt.Errorf("NotifyUnicastIpAddressChange: %w", err))
	}
	return errors.Join(errs...)
}

func (w *watch) stop() {
	watchers.Lock()
	delete(watchers.m, w)
	watchers.Unlock()
	for _, x := range []uintptr{w.focus, w.notes} {
		if x != 0 {
			procUnsubscribeWnf.Call(x)
		}
	}
	w.focus, w.notes = 0, 0
	for i, h := range w.net {
		if h != 0 {
			windows.CancelMibChangeNotify2(h) // waits for a callback that runs
			w.net[i] = 0
		}
	}
	if w.quit != 0 {
		windows.SetEvent(w.quit)
		w.dirs.Wait()
		windows.CloseHandle(w.quit)
		w.quit = 0
	}
	if w.hwnd != 0 {
		procPostMessageW.Call(w.hwnd, wmClose, 0, 0)
	}
	<-w.done
	w.hwnd = 0
}

// window is the thread of the hidden window. It is an ordinary top-level one: a message-only window gets no shell
// messages and no broadcasts.
func (w *watch) window(up chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)
	if err := watchClassMade(); err != nil {
		up <- err
		return
	}
	inst, _, _ := procGetModuleHandleW.Call(0)
	const toolWindow, noActivate, popup = 0x80, 0x08000000, 0x80000000
	h, _, e := procCreateWindowExW.Call(toolWindow|noActivate, uintptr(unsafe.Pointer(wide(watchClass))), 0, popup, 0, 0, 0, 0, 0, 0, inst, 0)
	if h == 0 {
		up <- fmt.Errorf("CreateWindowEx: %w", e)
		return
	}
	watchers.Lock()
	w.hwnd = h
	watchers.Unlock()
	var errs []error
	if r, _, e := procRegisterShellHookWindow.Call(h); r == 0 {
		errs = append(errs, fmt.Errorf("RegisterShellHookWindow: %w", e))
	}
	var hooks []uintptr
	for _, r := range [][2]uintptr{{eventForeground, eventForeground}, {eventMinStart, eventMinEnd}, {eventCloaked, eventUncloaked}} {
		k, _, _ := procSetWinEventHook.Call(r[0], r[1], 0, winEventProc(), 0, 0, 0) // out of context, all processes
		if k == 0 {
			errs = append(errs, errors.New("SetWinEventHook failed"))
			continue
		}
		hooks = append(hooks, k)
	}
	var power []uintptr
	for i := range powerSettings {
		if p, _, _ := procRegisterPowerSettingNotify.Call(h, uintptr(unsafe.Pointer(&powerSettings[i])), 0); p != 0 {
			power = append(power, p)
		}
	}
	up <- errors.Join(errs...)
	m := new(message)
	for {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(m)), 0, 0, 0); int32(r) <= 0 {
			break
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(m)))
	}
	for _, k := range hooks {
		procUnhookWinEvent.Call(k)
	}
	for _, p := range power {
		procUnregisterPowerSetting.Call(p)
	}
	procDeregisterShellHookWindow.Call(h)
}

func roaming() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	if err != nil {
		return os.Getenv("APPDATA")
	}
	return dir
}

func local() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return os.Getenv("LOCALAPPDATA")
	}
	return dir
}

func pinsDir() string {
	return filepath.Join(roaming(), "Microsoft", "Internet Explorer", "Quick Launch", "User Pinned", "TaskBar")
}

func recentDir() string { return filepath.Join(roaming(), "Microsoft", "Windows", "Recent") }

// noticesDir holds Windows' notification database. It is never opened, only seen to change.
func noticesDir() string { return filepath.Join(local(), "Microsoft", "Windows", "Notifications") }

// folders waits for changes in the folders on one thread.
func (w *watch) folders() error {
	var err error
	if w.quit, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		return err
	}
	const names, sizes, writes = windows.FILE_NOTIFY_CHANGE_FILE_NAME, windows.FILE_NOTIFY_CHANGE_SIZE, windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	handles := []windows.Handle{w.quit}
	of := []part{parts}
	for _, d := range []struct {
		dir string
		p   part
	}{{pinsDir(), partPins}, {recentDir(), partRecent}} {
		h, err := windows.FindFirstChangeNotification(d.dir, false, names|sizes|writes)
		if err != nil {
			continue // the folder is made when it is first used; the shell looks again when it starts
		}
		handles, of = append(handles, h), append(of, d.p)
	}
	// The pins' order is a registry value.
	var key registry.Key
	order := windows.Handle(0)
	if key, err = registry.OpenKey(registry.CURRENT_USER, taskband, registry.NOTIFY); err == nil {
		if order, err = windows.CreateEvent(nil, 0, 0, nil); err == nil {
			handles, of = append(handles, order), append(of, partPins)
		} else {
			key.Close()
			key = 0
		}
	}
	// The notifications' database is only for a Windows that doesn't say when one came or went. Listing them makes Windows write to it
	// thousands of times: taken as news, the shell would list them for ever.
	var db *nameWatch
	if w.notes == 0 {
		// Which file changed counts here, so this one is asked for names.
		if db, err = newNameWatch(noticesDir(), noticesFile); err == nil {
			handles, of = append(handles, db.event), append(of, partNotices)
		}
	}
	w.dirs.Go(func() {
		runtime.LockOSThread() // a registry watch lives as long as the thread that asked for it
		defer runtime.UnlockOSThread()
		defer func() {
			for _, h := range handles[1:] {
				if h != order && (db == nil || h != db.event) {
					windows.FindCloseChangeNotification(h)
				}
			}
			if key != 0 {
				key.Close()
				windows.CloseHandle(order)
			}
			if db != nil {
				db.close()
			}
		}()
		watchKey := func() {
			if key != 0 {
				windows.RegNotifyChangeKeyValue(windows.Handle(key), false, windows.REG_NOTIFY_CHANGE_LAST_SET, order, true)
			}
		}
		watchKey()
		for {
			i, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil || i == 0 || int(i) >= len(handles) {
				return
			}
			if db != nil && handles[i] == db.event {
				main, log, err := db.next()
				if main+log > 0 && w.echo.wrote(main) { // removing a notification only reaches the log
					w.to.changed(partNotices)
				}
				if err != nil {
					return
				}
				continue
			}
			w.to.changed(of[i])
			if key != 0 && handles[i] == order {
				watchKey()
			} else if windows.FindNextChangeNotification(handles[i]) != nil {
				return
			}
		}
	})
	return nil
}

// noticesFile is Windows' notification database; beside it is its log ("-wal"), where a change goes first.
const noticesFile = "wpndatabase.db"

// nameWatch counts the changes of one database in a folder.
type nameWatch struct {
	dir   windows.Handle
	event windows.Handle
	name  string
	over  *windows.Overlapped
	buf   *[16 << 10]byte
}

func newNameWatch(dir, name string) (*nameWatch, error) {
	d, err := windows.CreateFile(wide(dir), windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	e, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(d)
		return nil, err
	}
	n := &nameWatch{dir: d, event: e, name: name, over: new(windows.Overlapped), buf: new([16 << 10]byte)}
	if err := n.ask(); err != nil {
		windows.CloseHandle(d)
		windows.CloseHandle(e)
		return nil, err
	}
	return n, nil
}

func (n *nameWatch) ask() error {
	*n.over = windows.Overlapped{HEvent: n.event}
	return windows.ReadDirectoryChanges(n.dir, &n.buf[0], uint32(len(n.buf)), false, windows.FILE_NOTIFY_CHANGE_SIZE|windows.FILE_NOTIFY_CHANGE_LAST_WRITE, nil, n.over, 0)
}

// next counts the writes the event brought, to the database and to its log, and waits for more.
func (n *nameWatch) next() (main, log int, err error) {
	var size uint32
	if err := windows.GetOverlappedResult(n.dir, n.over, &size, false); err != nil {
		return 0, 0, err
	}
	if size == 0 { // more than fits
		main = 1
	}
	for at := uint32(0); at < size; {
		i := (*windows.FileNotifyInformation)(unsafe.Pointer(&n.buf[at]))
		switch file := strings.ToLower(windows.UTF16ToString(unsafe.Slice(&i.FileName, i.FileNameLength/2))); file {
		case n.name:
			main++
		case n.name + "-wal":
			log++
		}
		if i.NextEntryOffset == 0 {
			break
		}
		at += i.NextEntryOffset
	}
	return main, log, n.ask()
}

func (n *nameWatch) close() {
	if windows.CancelIoEx(n.dir, n.over) == nil {
		var size uint32
		_ = windows.GetOverlappedResult(n.dir, n.over, &size, true) // the buffer is Windows' until then
	}
	windows.CloseHandle(n.dir)
	windows.CloseHandle(n.event)
}

const taskband = `Software\Microsoft\Windows\CurrentVersion\Explorer\Taskband`
