// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package audio

import (
	"path/filepath"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Who holds a microphone open (PROTOCOL 49.8: a call starts a meeting): the audio sessions of capture endpoints
// (IAudioSessionManager2's session enumerator), the active ones and the process each belongs to. Listing sessions opens
// no stream, so it neither uses the microphone nor keeps any device awake; the Windows privacy indicator doesn't
// count it either.

var (
	iidIAudioSessionManager2 = mustGUID("{77AA99A0-1BD6-484F-8BC7-2C654C9A9B6F}")
	iidIAudioSessionControl2 = mustGUID("{BFB7FF88-7239-4FC9-8FA2-07C950BE9C6D}")
)

const (
	// IAudioSessionManager2
	slotGetSessionEnumerator = 5
	// IAudioSessionEnumerator
	slotSessGetCount = 3
	slotSessGet      = 4
	// IAudioSessionControl / IAudioSessionControl2
	slotSessGetState = 3
	slotSessGetPID   = 14

	sessionActive = 1 // AudioSessionStateActive: a stream of the session runs
)

// MicUsers lists the processes capturing from the default microphones (console and communications) and from the
// endpoints in ids: each process once, with its program's file name ("Zoom.exe"; "" when it can't be read).
func MicUsers(ids ...string) ([]MicUser, error) {
	var out []MicUser
	err := withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		var seen []string
		for _, id := range append([]string{defaultID(en, eCapture, eConsole), defaultID(en, eCapture, eCommunications)}, ids...) {
			if id == "" || slices.Contains(seen, id) {
				continue
			}
			seen = append(seen, id)
			dev, err := getDevice(en, id)
			if err != nil {
				continue // unplugged meanwhile
			}
			for _, pid := range activeSessions(dev) {
				if !slices.ContainsFunc(out, func(u MicUser) bool { return u.PID == pid }) {
					out = append(out, MicUser{PID: pid, Exe: exeName(pid)})
				}
			}
			release(dev)
		}
		return nil
	})
	return out, err
}

// activeSessions are the process ids of dev's active audio sessions.
func activeSessions(dev unsafe.Pointer) []uint32 {
	var mgr unsafe.Pointer
	if int32(comCall(dev, slotDevActivate, uintptr(unsafe.Pointer(&iidIAudioSessionManager2)), clsctxAll, 0,
		uintptr(unsafe.Pointer(&mgr)))) < 0 || mgr == nil {
		return nil
	}
	defer release(mgr)
	var list unsafe.Pointer
	if int32(comCall(mgr, slotGetSessionEnumerator, uintptr(unsafe.Pointer(&list)))) < 0 || list == nil {
		return nil
	}
	defer release(list)
	var n int32
	if int32(comCall(list, slotSessGetCount, uintptr(unsafe.Pointer(&n)))) < 0 {
		return nil
	}
	var pids []uint32
	for i := range n {
		var ctl unsafe.Pointer
		if int32(comCall(list, slotSessGet, uintptr(i), uintptr(unsafe.Pointer(&ctl)))) < 0 || ctl == nil {
			continue
		}
		var state int32
		active := int32(comCall(ctl, slotSessGetState, uintptr(unsafe.Pointer(&state)))) >= 0 && state == sessionActive
		var ctl2 unsafe.Pointer
		if active && int32(comCall(ctl, slotQueryInterface, uintptr(unsafe.Pointer(&iidIAudioSessionControl2)),
			uintptr(unsafe.Pointer(&ctl2)))) >= 0 && ctl2 != nil {
			var pid uint32
			// a session of several processes answers AUDCLNT_S_NO_SINGLE_PROCESS (a success) with its first one
			if int32(comCall(ctl2, slotSessGetPID, uintptr(unsafe.Pointer(&pid)))) >= 0 && pid != 0 {
				pids = append(pids, pid)
			}
			release(ctl2)
		}
		release(ctl)
	}
	return pids
}

// exeName is the file name of process pid's program ("" when it can't be read). A service of another account
// (Windows Audio, which records the microphone for a Phone Link call) can't be opened by a program that isn't
// elevated: its name comes from the process list.
func exeName(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return listedName(pid)
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return listedName(pid)
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}

// listedName is process pid's file name in the system's process list ("" when it isn't there).
func listedName(pid uint32) string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == pid {
			return windows.UTF16ToString(e.ExeFile[:])
		}
	}
	return ""
}
