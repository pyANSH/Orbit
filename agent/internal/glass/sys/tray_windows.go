// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Other programs' icons, from Explorer itself, also while its taskbar is hidden:
//
//   - the registry has every icon it ever showed, with its picture and program (NotifyIconSettings, Windows 11);
//   - Shell_NotifyIconGetRect says of each whether it is there now, and where;
//   - its UI Automation tree has those that stand on the taskbar, which can be clicked through it. The ones behind the arrow are in no
//     tree while that is closed: for them Windows' own taskbar has to do.
//
// No other process's memory is read.

var (
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	procFindWindowExW     = user32.NewProc("FindWindowExW")
	procAllowForeground   = user32.NewProc("AllowSetForegroundWindow")
	procSysAllocString    = oleaut32.NewProc("SysAllocString")
	procSysFreeString     = oleaut32.NewProc("SysFreeString")

	clsidCUIAutomation8      = guid("E22AD333-B25F-460C-83D0-0581107395C9")
	iidIUIAutomation2        = guid("34723AFF-0C9D-49D0-9896-7AB52DF8CD8A")
	iidIUIAutomationElement3 = guid("8471DF34-AEE0-4A01-A7DE-7DB9AF12C296")
	iidIUIAutomationInvoke   = guid("FB377FBE-8EA6-46D5-9C73-6499642D3059")

	errTray = errors.New("the icon can't be reached from here")
)

const (
	iconSettings = `Control Panel\NotifyIconSettings`
	trayClass    = "Shell_TrayWnd"
	bridgeClass  = "Windows.UI.Composition.DesktopWindowContentBridge" // where Windows 11's taskbar is drawn
	liveIconID   = "NotifyItemIcon"                                    // its programs' icons; Windows' own are SystemTrayIcon

	slotElementOf       = 6 // IUIAutomation
	slotPropertyIs      = 23
	slotConnectTimeout  = 61 // IUIAutomation2
	slotAnswerTimeout   = 63
	slotFindAll         = 6 // IUIAutomationElement
	slotPatternAs       = 14
	slotElementName     = 23
	slotElementRect     = 43
	slotShowContextMenu = 91 // IUIAutomationElement3
	slotInvoke          = 3

	uiaAutomationID = 30011
	uiaInvoke       = 10000
	uiaDescendants  = 4
	uiaMostMillis   = 700 // Explorer has this long for each answer

	trayMostEntries = 1000
	trayMostPNG     = 1 << 20
)

// iconIdentifier is NOTIFYICONIDENTIFIER: a GUID, or a window and the number it gave its icon.
type iconIdentifier struct {
	size uint32
	hwnd uintptr
	id   uint32
	guid windows.GUID
}

// trayRect asks Explorer where an icon is; false when it has none like that now.
func trayRect(hwnd uintptr, id uint32, g windows.GUID) (r windows.Rect, ok bool) {
	i := iconIdentifier{hwnd: hwnd, id: id, guid: g}
	i.size = uint32(unsafe.Sizeof(i))
	hr, _, _ := procNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&r)))
	return r, hr == 0
}

// windowsOf are all windows by the program they belong to, message-only ones too: icons mostly belong to such.
func windowsOf() map[string][]uintptr {
	all := make([]uintptr, 0, 512)
	windows.EnumWindows(enumProc(), unsafe.Pointer(&all))
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	for h, i := uintptr(0), 0; i < 5000; i++ {
		if h, _, _ = procFindWindowExW.Call(messageOnly, h, 0, 0); h == 0 {
			break
		}
		all = append(all, h)
	}
	exes := map[uint32]string{}
	out := map[string][]uintptr{}
	for _, h := range all {
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		exe, ok := exes[pid]
		if !ok {
			exe = strings.ToLower(exeOf(pid))
			exes[pid] = exe
		}
		if exe != "" {
			out[exe] = append(out[exe], h)
		}
	}
	return out
}

func folderOf(g string) string {
	id, err := windows.GUIDFromString(g)
	if err != nil {
		return ""
	}
	f := windows.KNOWNFOLDERID(id)
	dir, err := windows.KnownFolderPath(&f, 0)
	if err != nil {
		return ""
	}
	return dir
}

func ownExe() string {
	exe, _ := os.Executable()
	return exe
}

// trayWindow is Explorer's taskbar; 0 when there is none or it hangs.
func trayWindow() uintptr {
	h, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(wide(trayClass))), 0)
	if h == 0 || hung(h) {
		return 0
	}
	return h
}

// trayEntries reads what Explorer remembers and marks what is there now. live are the icons on the taskbar.
func trayEntries(live []liveIcon) (out []trayEntry, order []byte, err error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, iconSettings, registry.READ)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	order, _, _ = root.GetBinaryValue("UIOrderList")
	ids, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, nil, err
	}
	open := windowsOf()
	for _, id := range ids[:min(len(ids), trayMostEntries)] {
		k, err := registry.OpenKey(root, id, registry.READ)
		if err != nil {
			continue
		}
		path, _, _ := k.GetStringValue("ExecutablePath")
		e := trayEntry{id: id, exe: knownPath(path, folderOf)}
		wins := open[strings.ToLower(e.exe)]
		if e.running = len(wins) > 0; e.running {
			e.tip, _, _ = k.GetStringValue("InitialTooltip")
			if n, _, err := k.GetValue("IconSnapshot", nil); err == nil && n <= trayMostPNG {
				e.png, _, _ = k.GetBinaryValue("IconSnapshot")
			}
			at, there := whereIs(k, wins)
			e.there = there
			for _, l := range live {
				if there && l.at == at {
					e.live, e.liveTip = true, l.name
				}
			}
			out = append(out, e)
		}
		k.Close()
	}
	return out, order, nil
}

// whereIs finds the icon of a registry entry on the taskbar.
func whereIs(k registry.Key, wins []uintptr) (windows.Rect, bool) {
	if s, _, err := k.GetStringValue("IconGuid"); err == nil {
		if g, err := windows.GUIDFromString(s); err == nil {
			return trayRect(0, 0, g)
		}
	}
	id, _, err := k.GetIntegerValue("UID")
	if err != nil {
		return windows.Rect{}, false
	}
	for _, h := range wins {
		if r, ok := trayRect(h, uint32(id), windows.GUID{}); ok {
			return r, true
		}
	}
	return windows.Rect{}, false
}

func (w *windowsPC) tray() ([]trayIcon, string) {
	if trayWindow() == 0 {
		return nil, trayUnknown
	}
	var entries []trayEntry
	var order []byte
	err := withLiveIcons(func(live []liveIcon) (err error) {
		entries, order, err = trayEntries(live)
		return err
	})
	if err != nil {
		return nil, trayUnknown
	}
	return trayItems(entries, trayRanks(order), ownExe(), exeName)
}

// clickTray looks for the icon anew: it may have moved, or gone behind the arrow.
func (w *windowsPC) clickTray(id string, menu bool) error {
	if trayWindow() == 0 {
		return errTray
	}
	return withLiveIcons(func(live []liveIcon) error {
		k, err := registry.OpenKey(registry.CURRENT_USER, iconSettings+`\`+id, registry.READ)
		if err != nil {
			return errTray
		}
		defer k.Close()
		path, _, _ := k.GetStringValue("ExecutablePath")
		at, there := whereIs(k, windowsOf()[strings.ToLower(knownPath(path, folderOf))])
		for _, l := range live {
			if there && l.at == at {
				allowExplorer()
				if menu {
					return l.menu()
				}
				return l.click()
			}
		}
		return errTray
	})
}

// allowExplorer lends Explorer our right to bring something to the front, which it hands on to the program whose icon is clicked.
func allowExplorer() {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(trayWindow()), &pid)
	if pid != 0 {
		procAllowForeground.Call(uintptr(pid))
	}
}

// ---- UI Automation -----------------------------------------------------------------------------------------

// liveIcon is an icon on the taskbar, hidden or not. It is good only inside withLiveIcons.
type liveIcon struct {
	el   unsafe.Pointer
	at   windows.Rect
	name string
}

func (l liveIcon) invoke() (unsafe.Pointer, error) {
	var p unsafe.Pointer
	hr := call(l.el, slotPatternAs, uiaInvoke, uintptr(unsafe.Pointer(&iidIUIAutomationInvoke)), uintptr(unsafe.Pointer(&p)))
	if err := check("Invoke", hr); err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errTray
	}
	return p, nil
}

func (l liveIcon) click() error {
	p, err := l.invoke()
	if err != nil {
		return err
	}
	defer release(p)
	return check("Invoke", call(p, slotInvoke))
}

// menu asks for the icon's menu. Explorer doesn't say whether one came, so it has to be seen: a new window.
func (l liveIcon) menu() error {
	el, err := query(l.el, &iidIUIAutomationElement3)
	if err != nil {
		return err
	}
	defer release(el)
	before := shownWindows()
	if err := check("ShowContextMenu", call(el, slotShowContextMenu)); err != nil {
		return err
	}
	if !wait(60, func() bool {
		for h := range shownWindows() {
			if !before[h] {
				return true
			}
		}
		return false
	}) {
		return errTray
	}
	return nil
}

// shownWindows are the visible windows of other programs.
func shownWindows() map[uintptr]bool {
	all := make([]uintptr, 0, 512)
	windows.EnumWindows(enumProc(), unsafe.Pointer(&all))
	me := windows.GetCurrentProcessId()
	out := map[uintptr]bool{}
	for _, h := range all {
		var pid uint32
		if windows.GetWindowThreadProcessId(windows.HWND(h), &pid); pid != me && windows.IsWindowVisible(windows.HWND(h)) {
			out[h] = true
		}
	}
	return out
}

// variant is a VARIANT with a pointer in it.
type variant struct {
	kind uint16
	_    [3]uint16
	ptr  uintptr
	_    uintptr
}

// withLiveIcons runs f with the icons that stand on the taskbar. They are found through the window the taskbar is drawn in: from the taskbar
// itself nothing can be found while it is hidden. A Windows that gives none has none: the rest works without.
func withLiveIcons(f func([]liveIcon) error) error {
	var out []liveIcon
	defer func() {
		for _, l := range out {
			release(l.el)
		}
	}()
	bridge, _, _ := procFindWindowExW.Call(trayWindow(), 0, uintptr(unsafe.Pointer(wide(bridgeClass))), 0)
	if bridge == 0 {
		return f(nil)
	}
	ua, err := create(&clsidCUIAutomation8, &iidIUIAutomation2)
	if err != nil {
		return f(nil)
	}
	defer release(ua)
	call(ua, slotConnectTimeout, uiaMostMillis)
	call(ua, slotAnswerTimeout, uiaMostMillis)
	var bar, cond, list unsafe.Pointer
	if int32(call(ua, slotElementOf, bridge, uintptr(unsafe.Pointer(&bar)))) < 0 || bar == nil {
		return f(nil)
	}
	defer release(bar)
	s, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(wide(liveIconID))))
	defer procSysFreeString.Call(s)
	const vtBSTR = 8
	v := variant{kind: vtBSTR, ptr: s}
	if int32(call(ua, slotPropertyIs, uiaAutomationID, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&cond)))) < 0 || cond == nil {
		return f(nil)
	}
	defer release(cond)
	if int32(call(bar, slotFindAll, uiaDescendants, uintptr(cond), uintptr(unsafe.Pointer(&list)))) < 0 || list == nil {
		return f(nil)
	}
	defer release(list)
	end := time.Now().Add(2 * time.Second)
	for i := range min(number(list, 3), 100) {
		var el unsafe.Pointer
		if int32(call(list, 4, uintptr(i), uintptr(unsafe.Pointer(&el)))) < 0 || el == nil {
			continue
		}
		l := liveIcon{el: el}
		out = append(out, l)
		if int32(call(el, slotElementRect, uintptr(unsafe.Pointer(&out[len(out)-1].at)))) < 0 || time.Now().After(end) {
			break
		}
		out[len(out)-1].name = bstrOf(el, slotElementName)
	}
	return f(out)
}

func bstrOf(obj unsafe.Pointer, slot int) string {
	var p *uint16
	if int32(call(obj, slot, uintptr(unsafe.Pointer(&p)))) < 0 || p == nil {
		return ""
	}
	defer procSysFreeString.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p)
}
