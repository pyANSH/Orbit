// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package core

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procSendInput           = user32.NewProc("SendInput")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procPostThreadMessageW  = user32.NewProc("PostThreadMessageW")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procPeekMessageW        = user32.NewProc("PeekMessageW")
	procSetTimer            = user32.NewProc("SetTimer")
	procGetLastInputInfo    = user32.NewProc("GetLastInputInfo")

	procSetThreadPriority = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadPriority")

	procQPC = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	procQPF = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
)

const (
	whKeyboardLL   = 13
	llkhfInjected  = 0x10
	llkhfUp        = 0x80
	wmTimer        = 0x0113
	threadCritical = 15

	// To the hook's thread.
	wmAgain = 0x8000 + 1 // install the hook again
	wmEnd   = 0x8000 + 2 // Stop was called, or after that the last swallowed key was let go

	lookEvery = 10 * time.Second // whether the hook is still called
	endWithin = time.Second      // a swallowed key that is held for longer than that is Windows' again when the takeover ends
)

type kbdHook struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}

type winMsg struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

// keyInput is INPUT with a KEYBDINPUT in it.
type keyInput struct {
	typ         uint32
	_           uint32
	vk, scan    uint16
	flags, time uint32
	extra       uintptr
	_           [8]byte
}

// hook is the one running takeover: the hook's callback can't carry a pointer. Everything the callback touches is
// here, resolved before the hook exists, so it takes no lock and allocates nothing.
var hook struct {
	owner sync.Mutex // held while a takeover runs

	decide KeyDecider // hook thread only
	paused atomic.Bool
	ending atomic.Bool    // no new key is taken
	calls  atomic.Uint64  // of the callback
	handle atomic.Uintptr // 0: Windows refused to install it again
	limit  time.Duration  // Windows waits so long for an answer
	tid    uint32
	hwnd   uintptr
	msg    uint32
	freq   int64
	times  *Timings
	press  [2]keyInput // vkNothing down and up

	next, async, send, post, tell, qpc, input uintptr // procedure addresses
}

var hookProc = sync.OnceValue(func() uintptr { return windows.NewCallback(keyHook) })

// Keys is the running key takeover.
type Keys struct {
	tid   uint32
	done  chan struct{}
	once  sync.Once
	times *Timings
}

// StartKeys hooks the keyboard and posts msg to hwnd, with the KeyMsg as wParam and KeyVerdict.Arg as lParam, for every
// key that is the shell's. altTab takes Alt+Tab too (style D). The hook has a thread of its own that does nothing else: Windows
// makes every key press on the PC wait for it. One takeover runs at a time.
func StartKeys(hwnd uintptr, msg uint32, altTab bool) (*Keys, error) {
	if !hook.owner.TryLock() {
		return nil, errors.New("glass: the keyboard is taken over already")
	}
	hook.decide = KeyDecider{AltTab: altTab}
	hook.paused.Store(false)
	hook.ending.Store(false)
	hook.calls.Store(0)
	hook.limit = hookLimit()
	hook.hwnd, hook.msg = hwnd, msg
	hook.times = &Timings{}
	hook.press = [2]keyInput{{typ: 1, vk: vkNothing, extra: ownMark}, {typ: 1, vk: vkNothing, flags: 2, extra: ownMark}}
	hook.next, hook.async, hook.send = procCallNextHookEx.Addr(), procGetAsyncKeyState.Addr(), procSendInput.Addr()
	hook.post, hook.tell, hook.qpc = procPostMessageW.Addr(), procPostThreadMessageW.Addr(), procQPC.Addr()
	hook.input = procGetLastInputInfo.Addr()
	procQPF.Call(uintptr(unsafe.Pointer(&hook.freq)))

	k := &Keys{done: make(chan struct{}), times: hook.times}
	ready := make(chan error)
	go func() {
		defer release(&hook.owner, k.done)
		runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
		procSetThreadPriority.Call(uintptr(windows.CurrentThread()), threadCritical)
		var m winMsg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0) // makes the message queue
		k.tid = windows.GetCurrentThreadId()
		hook.tid = k.tid
		if err := install(); err != nil {
			ready <- err
			return
		}
		ready <- nil
		serve()
		unhook()
	}()
	if err := <-ready; err != nil {
		<-k.done
		return nil, err
	}
	return k, nil
}

// hookLimit is how long Windows waits for a hook's answer. Then the key goes on as if there were none.
func hookLimit() time.Duration {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Desktop`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if ms, _, err := k.GetIntegerValue("LowLevelHooksTimeout"); err == nil && ms > 0 {
			return time.Duration(min(ms, 1000)) * time.Millisecond // it takes no longer one
		}
	}
	return 300 * time.Millisecond
}

// install puts the hook in, or in again. Hook thread only, as the next three.
func install() error {
	unhook()
	var mod windows.Handle
	windows.GetModuleHandleEx(0, nil, &mod)
	h, _, e := procSetWindowsHookExW.Call(whKeyboardLL, hookProc(), uintptr(mod), 0)
	hook.handle.Store(h)
	if h == 0 {
		return fmt.Errorf("glass: SetWindowsHookEx: %w", e)
	}
	return nil
}

func unhook() {
	if h := hook.handle.Swap(0); h != 0 {
		procUnhookWindowsHookEx.Call(h)
	}
}

// reinstall is for a hook that Windows may have dropped. The shell hears when it begins or ends to be refused.
func reinstall() {
	had := hook.handle.Load() != 0
	err := install()
	hook.decide.MissedAll() // Windows may have seen the rest of them
	if has := err == nil; has != had {
		arg := uintptr(0)
		if has {
			arg = 1
		}
		syscall.SyscallN(hook.post, hook.hwnd, uintptr(hook.msg), uintptr(KeyHook), arg)
	}
}

// serve runs the hook until the takeover ends: Windows calls it while this thread waits for messages.
func serve() {
	var m winMsg
	var w hookWatch
	var late uintptr // the timer that ends it at the latest
	procSetTimer.Call(0, 0, uintptr(lookEvery/time.Millisecond), 0)
	for {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		switch {
		case m.message == wmEnd:
			// A swallowed key that is still down would go on in Windows, as Win+A say.
			if hook.ending.Store(true); !hook.decide.Half() {
				return
			}
			if late == 0 {
				const tick = 16 // Windows' timers go by its clock's ticks, so one may come a little early
				late, _, _ = procSetTimer.Call(0, 0, uintptr(endWithin/time.Millisecond)+tick, 0)
			}
		case m.message == wmTimer && late != 0 && m.wparam == late:
			return
		case hook.ending.Load():
		case m.message == wmAgain:
			reinstall()
		case m.message == wmTimer:
			last := struct{ size, time uint32 }{size: 8}
			syscall.SyscallN(hook.input, uintptr(unsafe.Pointer(&last)))
			if w.gone(hook.calls.Load(), last.time) || hook.handle.Load() == 0 {
				reinstall()
			}
		}
	}
}

// Again installs the hook again, soon: Windows says nothing when it has dropped it, as it may while the PC wakes up.
func (k *Keys) Again() {
	if k != nil {
		procPostThreadMessageW.Call(uintptr(k.tid), wmAgain, 0, 0)
	}
}

// Pause lets every key through (while a full-screen app is in front) until it is called with false. What is left of a
// key the shell took just before still goes nowhere.
func (k *Keys) Pause(on bool) {
	if k != nil {
		hook.paused.Store(on)
	}
}

// Stop removes the hook and returns when it is gone: at once, or when the key that was swallowed last is let go, at most about endWithin later.
// No new key is taken meanwhile.
func (k *Keys) Stop() {
	if k == nil {
		return
	}
	k.once.Do(func() { procPostThreadMessageW.Call(uintptr(k.tid), wmEnd, 0, 0) })
	<-k.done
}

// Latency is how many keys were decided and how long that took at the 99th percentile, injecting and posting
// included.
func (k *Keys) Latency() (keys int, p99 time.Duration) {
	if k == nil {
		return 0, 0
	}
	return k.times.Percentile(99)
}

func held(vk uintptr) bool {
	r, _, _ := syscall.SyscallN(hook.async, vk)
	return r&0x8000 != 0
}

// keyHook is the WH_KEYBOARD_LL procedure. Returning 1 swallows the key.
func keyHook(code, wp, lp uintptr) uintptr {
	if int32(code) >= 0 {
		var t0, t1 int64
		hook.calls.Add(1)
		syscall.SyscallN(hook.qpc, uintptr(unsafe.Pointer(&t0)))
		k := *(**kbdHook)(unsafe.Pointer(&lp))
		swallow := takeKey(k)
		syscall.SyscallN(hook.qpc, uintptr(unsafe.Pointer(&t1)))
		if hook.freq > 0 {
			took := time.Duration((t1 - t0) * int64(time.Second) / hook.freq)
			hook.times.Add(took)
			if took > hook.limit && k.flags&llkhfInjected == 0 {
				hook.decide.Missed(uint16(k.vk)) // Windows hasn't waited: the key is down there
			}
		}
		if hook.ending.Load() && !hook.decide.Half() {
			syscall.SyscallN(hook.tell, uintptr(hook.tid), wmEnd, 0, 0)
		}
		if swallow {
			return 1
		}
	}
	r, _, _ := syscall.SyscallN(hook.next, 0, code, wp, lp)
	return r
}

func takeKey(k *kbdHook) bool {
	e := KeyEvent{VK: uint16(k.vk), Up: k.flags&llkhfUp != 0, Injected: k.flags&llkhfInjected != 0, Own: k.extra == ownMark, Time: k.time}
	var v KeyVerdict
	if hook.paused.Load() || hook.ending.Load() {
		v = hook.decide.Through(e)
	} else {
		if !e.Injected {
			e.Ctrl, e.Alt, e.Shift = held(vkCtrl), held(vkAlt), held(vkShift)
			e.Win = hook.decide.WinDown() && (held(vkLWin) || held(vkRWin))
		}
		v = hook.decide.Decide(e)
	}
	if v.Nothing {
		// Windows handles these two before the key this hook was called for.
		syscall.SyscallN(hook.send, 2, uintptr(unsafe.Pointer(&hook.press[0])), unsafe.Sizeof(hook.press[0]))
	}
	if v.Msg != KeyNone {
		syscall.SyscallN(hook.post, hook.hwnd, uintptr(hook.msg), uintptr(v.Msg), uintptr(v.Arg))
	}
	return v.Swallow
}
