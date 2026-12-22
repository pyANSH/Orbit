// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"encoding/binary"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/auth"
)

// Consent prompt (PROTOCOL 19.5): a topmost task dialog "Allow <device> to …?" with Allow / Deny and an
// "Always allow this device" checkbox. Deny is the default button and the answer after 30 s or on Esc.

func init() { auth.Consent = Consent }

const (
	consentTimeout = 30 * time.Second

	tdfAllowDialogCancellation = 0x0008
	tdfCallbackTimer           = 0x0800
	tdfSizeToContent           = 0x01000000
	tdnCreated                 = 0
	tdnTimer                   = 4
	tdmClickButton             = 0x0400 + 102 // WM_USER+102
	tdmUpdateElementText       = 0x0400 + 114
	tdeFooter                  = 2
	tdWarningIcon              = 0xFFFF // TD_WARNING_ICON = MAKEINTRESOURCEW(-1)

	idAllow = 100
	idDeny  = 101

	mbYesNoDefault2 = 0x4 | 0x100 | 0x30 // MB_YESNO | MB_DEFBUTTON2 | MB_ICONWARNING
	idTimeout       = 32000
)

var (
	comctl32               = windows.NewLazySystemDLL("comctl32.dll")
	procTaskDialogIndirect = comctl32.NewProc("TaskDialogIndirect")
	procMessageBoxTimeoutW = user32.NewProc("MessageBoxTimeoutW")
)

// permText says what a permission lets the other device do, for the prompt.
var permText = map[string]string{
	auth.PermScreenView:    "see this PC's screen",
	auth.PermScreenControl: "control this PC's mouse and keyboard",
	auth.PermFiles:         "send files to this PC",
	auth.PermClipboard:     "set this PC's clipboard",
	auth.PermPower:         "shut down, restart or sleep this PC",
	auth.PermMedia:         "control media and volume on this PC",
	auth.PermNotify:        "show notifications on this PC",
	auth.PermScenes:        "run shortcuts on this PC",
	auth.PermRelay:         "relay messages through this PC",
	auth.PermCommands:      "run a saved command on this PC and see its output", // PROTOCOL 28
	auth.PermApprove:       "approve a command an AI agent wants to run on this PC",
	auth.PermRunSaved:      "run a command you saved on this PC and see its output",             // PROTOCOL 57
	auth.PermWork:          "use this PC for its heavy work: speech reading and Claude prompts", // PROTOCOL 61
	auth.PermJobs:          "run a saved command on this PC for an AI agent",                    // PROTOCOL 64
	auth.PermPrompt:        "write to an AI agent on this PC, which then works here",            // PROTOCOL 62
	auth.PermMic:           "use its microphone or camera as one of this PC's",                  // PROTOCOL 29
	auth.PermListen:        "play this PC's sound on it",
	auth.PermRing:          "make this PC ring",
	auth.PermWake:          "wake other devices through this PC",
	auth.PermTelephony:     "share calls and texts with this PC",
	auth.PermLocation:      "see where this PC is",
	auth.PermHome:          "use this PC's smart devices and cameras", // PROTOCOL 54
}

// consentState is the dialog being shown (one at a time; the callback is created once).
var consent struct {
	sync.Mutex // held for the whole dialog
	start      time.Time
	shown      int // seconds left last shown in the footer
}

var consentCallback = sync.OnceValue(func() uintptr { return windows.NewCallback(consentProc) })

// Consent asks the user at this PC whether peerName may use perm. It blocks until answered (≤ 30 s).
func Consent(peerName, perm, detail string) (allow, always bool) {
	consent.Lock()
	defer consent.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name := CleanDisplay(peerName, 48)
	if name == "" {
		name = "A device"
	}
	what := permText[perm]
	if what == "" {
		what = fmt.Sprintf("use %q", perm)
	}
	main := fmt.Sprintf("Allow “%s” to %s?", name, what)
	content := CleanDisplay(detail, 200)
	if content != "" {
		content += "\n\n"
	}
	content += "Only allow this if you are expecting it. Orbithread denies automatically if you don't answer."
	if procTaskDialogIndirect.Find() == nil {
		allow, always, err := consentTaskDialog(main, content)
		if err == nil {
			log.Printf("consent: %s %s", perm, map[bool]string{true: "allowed", false: "denied"}[allow])
			return allow, always
		}
		log.Printf("consent: task dialog: %v", err)
	}
	r, _, _ := procMessageBoxTimeoutW.Call(0, uintptr(unsafe.Pointer(wstr(main+"\n\n"+content))), uintptr(unsafe.Pointer(wstr("Orbithread"))),
		mbYesNoDefault2|mbSetForeground|mbTopmost, 0, uintptr(consentTimeout/time.Millisecond))
	allow = r == idYes
	log.Printf("consent: %s %s", perm, map[bool]string{true: "allowed", false: "denied"}[allow])
	return allow, false
}

// consentTaskDialog shows TaskDialogIndirect. TASKDIALOGCONFIG is declared under #pragma pack(1) in
// commctrl.h, so it is laid out by hand (every field sits on a 4-byte boundary, so pack 1 = pack 4).
func consentTaskDialog(main, content string) (allow, always bool, err error) {
	ps := unsafe.Sizeof(uintptr(0))
	strs := []*uint16{wstr("Orbithread"), wstr(main), wstr(content), wstr("Always allow this device"), wstr(footer(consentTimeout)),
		wstr("Allow"), wstr("Deny")}
	// TASKDIALOG_BUTTON {int id; PCWSTR text} — packed too.
	btnSize := 4 + ps
	buttons := make([]byte, 2*btnSize)
	putPtr := func(b []byte, off uintptr, v uintptr) {
		if ps == 8 {
			binary.LittleEndian.PutUint64(b[off:], uint64(v))
		} else {
			binary.LittleEndian.PutUint32(b[off:], uint32(v))
		}
	}
	binary.LittleEndian.PutUint32(buttons[0:], idAllow)
	putPtr(buttons, 4, uintptr(unsafe.Pointer(strs[5])))
	binary.LittleEndian.PutUint32(buttons[btnSize:], idDeny)
	putPtr(buttons, btnSize+4, uintptr(unsafe.Pointer(strs[6])))

	cfg := make([]byte, 4*ps+4*4+ps*5+4*5+ps*9+4) // generous; cbSize below is exact
	off := uintptr(0)
	u32 := func(v uint32) { binary.LittleEndian.PutUint32(cfg[off:], v); off += 4 }
	ptr := func(v uintptr) { putPtr(cfg, off, v); off += ps }
	u32(0)                                                                // cbSize (patched below)
	ptr(0)                                                                // hwndParent
	ptr(0)                                                                // hInstance
	u32(tdfAllowDialogCancellation | tdfCallbackTimer | tdfSizeToContent) // dwFlags
	u32(0)                                                                // dwCommonButtons
	ptr(uintptr(unsafe.Pointer(strs[0])))                                 // pszWindowTitle
	ptr(tdWarningIcon)                                                    // pszMainIcon
	ptr(uintptr(unsafe.Pointer(strs[1])))                                 // pszMainInstruction
	ptr(uintptr(unsafe.Pointer(strs[2])))                                 // pszContent
	u32(2)                                                                // cButtons
	ptr(uintptr(unsafe.Pointer(&buttons[0])))                             // pButtons
	u32(idDeny)                                                           // nDefaultButton
	u32(0)                                                                // cRadioButtons
	ptr(0)                                                                // pRadioButtons
	u32(0)                                                                // nDefaultRadioButton
	ptr(uintptr(unsafe.Pointer(strs[3])))                                 // pszVerificationText
	ptr(0)                                                                // pszExpandedInformation
	ptr(0)                                                                // pszExpandedControlText
	ptr(0)                                                                // pszCollapsedControlText
	ptr(0)                                                                // pszFooterIcon
	ptr(uintptr(unsafe.Pointer(strs[4])))                                 // pszFooter
	ptr(consentCallback())                                                // pfCallback
	ptr(0)                                                                // lpCallbackData
	u32(0)                                                                // cxWidth
	binary.LittleEndian.PutUint32(cfg[0:], uint32(off))

	consent.start, consent.shown = time.Now(), int(consentTimeout/time.Second)
	var button, radio int32
	var verified int32
	hr, _, _ := procTaskDialogIndirect.Call(uintptr(unsafe.Pointer(&cfg[0])), uintptr(unsafe.Pointer(&button)),
		uintptr(unsafe.Pointer(&radio)), uintptr(unsafe.Pointer(&verified)))
	runtime.KeepAlive(strs)
	runtime.KeepAlive(buttons)
	runtime.KeepAlive(cfg)
	if int32(hr) < 0 {
		return false, false, fmt.Errorf("TaskDialogIndirect: HRESULT %#x", uint32(hr))
	}
	allow = button == idAllow
	return allow, allow && verified != 0, nil
}

func footer(left time.Duration) string {
	return fmt.Sprintf("Denies automatically in %d s", int((left+time.Second-1)/time.Second))
}

// consentProc is the PFTASKDIALOGCALLBACK: keeps the dialog on top, counts down, and clicks Deny at 30 s.
func consentProc(hwnd, msg, wp, lp, data uintptr) uintptr {
	switch msg {
	case tdnCreated:
		procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
		procSetForegroundWindow.Call(hwnd)
	case tdnTimer:
		left := consentTimeout - time.Since(consent.start)
		if left <= 0 {
			procPostMessageW.Call(hwnd, tdmClickButton, idDeny, 0)
			return 0
		}
		if s := int((left + time.Second - 1) / time.Second); s != consent.shown {
			consent.shown = s
			procSendMessageW.Call(hwnd, tdmUpdateElementText, tdeFooter, uintptr(unsafe.Pointer(wstr(footer(left)))))
		}
	}
	return 0 // S_OK
}
