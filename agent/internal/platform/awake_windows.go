// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"runtime"
	"sync"
)

var procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")

const (
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002
	esContinuous      = 0x80000000
)

// awake owns the thread that holds the execution state: SetThreadExecutionState is per thread, so it runs
// on one goroutine locked to its OS thread for the life of the process. It holds the requests together: Keep awake
// (system and display), Coding mode's system-only one (SetSystemAwake) and the away rule's (SetAwayAwake, also
// system only).
var awake struct {
	once sync.Once
	req  chan awakeReq
}

// Who asks (awakeReq.who).
const (
	awakeKeep   = iota // SetKeepAwake
	awakeSystem        // SetSystemAwake
	awakeAway          // SetAwayAwake
)

type awakeReq struct {
	who  int
	on   bool
	done chan error
}

func awakeSet(who int, on bool) error {
	awake.once.Do(func() {
		awake.req = make(chan awakeReq)
		go func() {
			runtime.LockOSThread() // never unlocked: the state belongs to this thread
			var keep, sys, away bool
			for r := range awake.req {
				k, y, a := keep, sys, away
				switch r.who {
				case awakeSystem:
					y = r.on
				case awakeAway:
					a = r.on
				default:
					k = r.on
				}
				flags := uintptr(esContinuous)
				if k || y || a {
					flags |= esSystemRequired
				}
				if k {
					flags |= esDisplayRequired
				}
				if prev, _, e := procSetThreadExecutionState.Call(flags); prev == 0 {
					r.done <- fmt.Errorf("SetThreadExecutionState: %w", e)
					continue
				}
				keep, sys, away = k, y, a
				r.done <- nil
			}
		}()
	})
	done := make(chan error, 1)
	awake.req <- awakeReq{who, on, done}
	return <-done
}

// SetKeepAwake keeps the system and display on (on) or lets them sleep again (PROTOCOL 16). Not persisted.
func SetKeepAwake(on bool) error { return awakeSet(awakeKeep, on) }

// SetSystemAwake keeps the system awake while the display may still turn off (Coding mode), or lets it sleep again.
// Independent of SetKeepAwake. Not persisted.
func SetSystemAwake(on bool) error { return awakeSet(awakeSystem, on) }

// SetAwayAwake keeps the system awake (the display may sleep) while the user is away and something may still need
// this PC, or lets it sleep again (the server's away rule, awaypower.go). Independent of the other two. Not persisted.
func SetAwayAwake(on bool) error { return awakeSet(awakeAway, on) }
