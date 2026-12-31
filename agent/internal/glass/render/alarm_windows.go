// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The UI thread's loop and its timers. Windows' own (SetTimer) come up to 16 ms late and only when nothing else waits: a panel
// whose letters are drawn in three steps would get them 50 ms late, and a wait of 60 ms at the edge would take 78.

var (
	procCreateWaitableTimer = kernel32.NewProc("CreateWaitableTimerExW")
	procSetWaitableTimer    = kernel32.NewProc("SetWaitableTimer")
	procMsgWait             = user32.NewProc("MsgWaitForMultipleObjectsEx")
)

type alarms struct {
	at    [timers]time.Duration // when each goes off; 0: it doesn't
	h     windows.Handle
	armed time.Duration // what h is set to
}

func (s *Shell) timer(id int, d time.Duration) { s.alarms.at[id] = clock() + max(d, 0) }

// timerBy sets a timer that goes off after d at the latest: one that is due sooner stays.
func (s *Shell) timerBy(id int, d time.Duration) {
	if at := s.alarms.at[id]; at == 0 || at > clock()+d {
		s.timer(id, d)
	}
}

func (s *Shell) stopTimer(id int) { s.alarms.at[id] = 0 }

// next is the timer that goes off first.
func (a *alarms) next() (id int, at time.Duration) {
	for i, t := range a.at {
		if t != 0 && (at == 0 || t < at) {
			id, at = i, t
		}
	}
	return id, at
}

// ring runs the timer that is due, if there is one.
func (s *Shell) ring() bool {
	id, at := s.alarms.next()
	if at == 0 || at > clock() || s.closing || s.k == nil || s.rebuilding {
		return false
	}
	s.alarms.at[id] = 0
	was := s.beginTurn(s.ctl, wmTimer, uintptr(id))
	defer s.endTurn(was)
	s.guard(func() { s.onTimer(id) })
	return true
}

// loop runs the messages and the timers until the end.
func (s *Shell) loop() {
	const (
		highResolution = 2
		allAccess      = 0x1F0003
		allInput       = 0x4FF
		inputAvailable = 4
		remove, quit   = 1, 0x12
	)
	h, _, _ := procCreateWaitableTimer.Call(0, 0, highResolution, allAccess)
	if h == 0 {
		h, _, _ = procCreateWaitableTimer.Call(0, 0, 0, allAccess)
	}
	s.alarms.h = windows.Handle(h)
	defer windows.CloseHandle(s.alarms.h)
	var m winMsg
	for {
		// In turns, so that neither can hold up the other.
		had, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, remove)
		if had != 0 {
			if m.message == quit {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		if s.ring() || had != 0 {
			continue
		}
		if _, at := s.alarms.next(); at != 0 && at != s.alarms.armed {
			in := min(-int64((at-clock())/100), -1) // relative, in steps of 100 ns
			procSetWaitableTimer.Call(h, uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0)
			s.alarms.armed = at
		}
		if r, _, _ := procMsgWait.Call(1, uintptr(unsafe.Pointer(&s.alarms.h)), windows.INFINITE, allInput, inputAvailable); r == 0 {
			s.alarms.armed = 0 // it went off, perhaps a moment early: then it is set again
		}
	}
}
