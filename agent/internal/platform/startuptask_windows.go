// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

// The packaged app's autostart (Microsoft Store build): Windows.ApplicationModel.StartupTask for the
// desktop:StartupTask the manifest declares (packaging/windows/msix/AppxManifest.xml.in, TaskId StartupTaskID).
// The user switches it in Task Manager → Startup apps or Settings → Apps → Startup as well as in Orbit; when they
// turned it off there, only they can turn it back on (state DisabledByUser). Raw vtables like the toasts
// (winrt_windows.go); interface ids and slots from windows.applicationmodel.h / windows.foundation.h.

// StartupTaskID is the manifest's desktop:StartupTask TaskId.
const StartupTaskID = "OrbitStartup"

var iidIStartupTaskStatics = mustGUID("{EE5B60BD-A148-41A7-B26E-E8B88A1E62F8}")

const (
	slotStartupGetAsync      = 7 // IStartupTaskStatics: GetForCurrentPackageAsync 6, GetAsync 7
	slotStartupRequestEnable = 6 // IStartupTask: RequestEnableAsync 6, Disable 7, get_State 8
	slotStartupDisable       = 7
	slotStartupState         = 8
)

// StartupTaskState values (Windows.ApplicationModel.StartupTaskState).
const (
	stDisabled         = 0
	stDisabledByUser   = 1
	stEnabled          = 2
	stDisabledByPolicy = 3
	stEnabledByPolicy  = 4
)

// awaitDone waits for an IAsyncOperation to complete (withWinRT and awaitInt32 are in hello_windows.go).
func awaitDone(op unsafe.Pointer, timeout time.Duration) error {
	info, err := queryInterface(op, &iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer release(info)
	for deadline := time.Now().Add(timeout); ; time.Sleep(10 * time.Millisecond) {
		var st, code int32
		if err := hrErr("IAsyncInfo.Status", comCall(info, slotAsyncStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
			return err
		}
		switch {
		case st == asyncCompleted:
			return nil
		case st != asyncStarted:
			comCall(info, slotAsyncErrorCode, uintptr(unsafe.Pointer(&code)))
			return fmt.Errorf("async status %d (0x%08X)", st, uint32(code))
		case time.Now().After(deadline):
			comCall(info, slotAsyncCancel)
			return errors.New("timed out")
		}
	}
}

// withStartupTask gets the package's startup task and runs f with it (an IStartupTask). Fails when this process
// has no package identity or the manifest declares no task StartupTaskID.
func withStartupTask(f func(task unsafe.Pointer) error) error {
	return withWinRT(func() error {
		statics, err := activationFactory("Windows.ApplicationModel.StartupTask", &iidIStartupTaskStatics)
		if err != nil {
			return err
		}
		defer release(statics)
		id, err := newHString(StartupTaskID)
		if err != nil {
			return err
		}
		defer id.free()
		var op unsafe.Pointer
		if err := hrErr("StartupTask.GetAsync", comCall(statics, slotStartupGetAsync, uintptr(id), uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		defer release(op)
		if err := awaitDone(op, 10*time.Second); err != nil {
			return fmt.Errorf("StartupTask.GetAsync: %w", err)
		}
		var task unsafe.Pointer
		if err := hrErr("StartupTask.GetAsync results", comCall(op, slotGetResults, uintptr(unsafe.Pointer(&task)))); err != nil {
			return err
		}
		if task == nil {
			return fmt.Errorf("no startup task %q in the package", StartupTaskID)
		}
		defer release(task)
		return f(task)
	})
}

// startupTaskState is the task's StartupTaskState.
func startupTaskState() (state int32, err error) {
	err = withStartupTask(func(task unsafe.Pointer) error {
		return hrErr("StartupTask.State", comCall(task, slotStartupState, uintptr(unsafe.Pointer(&state))))
	})
	return state, err
}

// setStartupTask enables (RequestEnableAsync) or disables the task and returns its state afterwards.
func setStartupTask(enable bool) (state int32, err error) {
	err = withStartupTask(func(task unsafe.Pointer) error {
		if !enable {
			if err := hrErr("StartupTask.Disable", comCall(task, slotStartupDisable)); err != nil {
				return err
			}
			return hrErr("StartupTask.State", comCall(task, slotStartupState, uintptr(unsafe.Pointer(&state))))
		}
		var op unsafe.Pointer
		if err := hrErr("StartupTask.RequestEnableAsync", comCall(task, slotStartupRequestEnable, uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		defer release(op)
		state, err = awaitInt32(op, time.Minute)
		return err
	})
	return state, err
}

// startupTaskErr explains a state that didn't follow the user's switch in Orbit.
func startupTaskErr(enable bool, state int32) error {
	switch {
	case enable && state == stDisabledByUser:
		return errors.New("Orbithread's startup is turned off in Task Manager → Startup apps; turn it on there")
	case enable && state == stDisabledByPolicy:
		return errors.New("your organization doesn't allow Orbithread to start with Windows")
	case !enable && state == stEnabledByPolicy:
		return errors.New("your organization starts Orbithread with Windows")
	case enable && state != stEnabled && state != stEnabledByPolicy:
		return fmt.Errorf("Windows didn't turn on Orbithread's startup (state %d)", state)
	}
	return nil
}
