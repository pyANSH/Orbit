// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

// Desktop features of v1.1: ring, clipboard, downloads folder, laptop location.

var (
	winmm = windows.NewLazySystemDLL("winmm.dll")

	procPlaySoundW                 = winmm.NewProc("PlaySoundW")
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                 = kernel32.NewProc("GlobalFree")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                 = kernel32.NewProc("GlobalSize")
)

// ---- ring ----------------------------------------------------------------------------------------------

const ringFor = 30 * time.Second

var ringing struct {
	sync.Mutex
	t *time.Timer
}

// startRing loops a loud system sound for 30 s (or until stopRing) and shows a toast with a Stop button.
func startRing() error {
	const sndAsync, sndNoDefault, sndLoop, sndAlias, sndFilename = 0x1, 0x2, 0x8, 0x10000, 0x20000
	play := func(name string, kind uintptr) bool {
		r, _, _ := procPlaySoundW.Call(uintptr(unsafe.Pointer(wstr(name))), 0, kind|sndAsync|sndLoop|sndNoDefault)
		return r != 0
	}
	media := filepath.Join(os.Getenv("SystemRoot"), "Media")
	ok := play("Notification.Looping.Alarm", sndAlias) || play("SystemExclamation", sndAlias) ||
		play(filepath.Join(media, "Alarm01.wav"), sndFilename) || play(filepath.Join(media, "Windows Ding.wav"), sndFilename)
	ringing.Lock()
	if ringing.t != nil {
		ringing.t.Stop()
	}
	ringing.t = time.AfterFunc(ringFor, stopRing)
	ringing.Unlock()
	Notify(Note{Title: Hostname() + " is ringing", Text: "Someone is looking for this PC.", Ring: true})
	if !ok {
		return errors.New("no system sound could be played (sound scheme off?)")
	}
	return nil
}

func stopRing() {
	ringing.Lock()
	if ringing.t != nil {
		ringing.t.Stop()
		ringing.t = nil
	}
	ringing.Unlock()
	procPlaySoundW.Call(0, 0, 0) // stops any sound this process plays
}

// ---- clipboard -----------------------------------------------------------------------------------------

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x2
)

// openClipboard retries: another app may hold the clipboard for a moment. Caller locks the OS thread.
func openClipboard() error {
	for range 20 {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("the clipboard is busy")
}

// ClipboardText returns the clipboard's text ("" when it holds no text).
func ClipboardText() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText); r == 0 {
		return "", nil
	}
	if err := openClipboard(); err != nil {
		return "", err
	}
	defer procCloseClipboard.Call()
	return readClipboardText()
}

// readClipboardText reads CF_UNICODETEXT from the opened clipboard.
func readClipboardText() (string, error) {
	h, _, e := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", fmt.Errorf("GetClipboardData: %w", e)
	}
	p, _, e := procGlobalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("GlobalLock: %w", e)
	}
	defer procGlobalUnlock.Call(h)
	size, _, _ := procGlobalSize.Call(h)
	u := unsafe.Slice((*uint16)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), size/2)
	if i := slices.Index(u, 0); i >= 0 {
		u = u[:i]
	}
	return windows.UTF16ToString(u), nil
}

// SetClipboardText replaces the clipboard with text.
func SetClipboardText(text string) error {
	u, err := windows.UTF16FromString(strings.ReplaceAll(text, "\x00", ""))
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		return err
	}
	defer procCloseClipboard.Call()
	if r, _, e := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("EmptyClipboard: %w", e)
	}
	h, _, e := procGlobalAlloc.Call(gmemMoveable, uintptr(len(u)*2))
	if h == 0 {
		return fmt.Errorf("GlobalAlloc: %w", e)
	}
	p, _, e := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("GlobalLock: %w", e)
	}
	copy(unsafe.Slice((*uint16)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), len(u)), u)
	procGlobalUnlock.Call(h)
	if r, _, e := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h) // still ours: the system only takes ownership on success
		return fmt.Errorf("SetClipboardData: %w", e)
	}
	return nil
}

// ---- files ---------------------------------------------------------------------------------------------

// DownloadsDir is the user's Downloads folder (wherever they moved it) + \Orbit.
func DownloadsDir() string {
	if d, ok := inSandbox("downloads"); ok {
		return d
	}
	dl, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	if err != nil || dl == "" {
		dl = filepath.Join(os.Getenv("USERPROFILE"), "Downloads")
	}
	return ensure(filepath.Join(dl, "Orbit"))
}

// DocumentsDir is the user's Documents folder (wherever they moved it, OneDrive included).
func DocumentsDir() string {
	if d, ok := inSandbox("documents"); ok {
		return d
	}
	d, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil || d == "" {
		d = filepath.Join(os.Getenv("USERPROFILE"), "Documents")
	}
	return d
}

func OpenPath(path string) error { return shellOpen(path, "") }

// ---- location ------------------------------------------------------------------------------------------

// Location takes one fix from Windows location services through WinRT's Geolocator (in-process; the async
// operation is polled through IAsyncInfo). It returns nil, nil when location is off, denied, or there is no fix
// within ~15 s (or before ctx ends).
func Location(ctx context.Context) (*model.Location, error) {
	ctx, cancel := context.WithTimeout(ctx, locationWait)
	defer cancel()
	var lat, lon, acc float64
	found := false
	err := withWinRT(func() error {
		cls, err := newHString("Windows.Devices.Geolocation.Geolocator")
		if err != nil {
			return err
		}
		var obj unsafe.Pointer
		hr, _, _ := procRoActivateInstance.Call(uintptr(cls), uintptr(unsafe.Pointer(&obj)))
		cls.free()
		if err := hrErr("RoActivateInstance Geolocator", hr); err != nil {
			return err
		}
		defer release(obj)
		geo, err := queryInterface(obj, &iidIGeolocator)
		if err != nil {
			return err
		}
		defer release(geo)
		var op unsafe.Pointer
		if hr := comCall(geo, slotGetGeopositionAsync, uintptr(unsafe.Pointer(&op))); int32(hr) < 0 {
			if uint32(hr) == eAccessDenied {
				return nil // location denied for desktop apps: no fix
			}
			return hrErr("GetGeopositionAsync", hr)
		}
		defer release(op)
		done, err := awaitAsync(ctx, op)
		if err != nil || !done {
			return err // off, denied, no fix, timed out: no fix
		}
		var pos, coord unsafe.Pointer
		if err := hrErr("Geoposition", comCall(op, slotGetResults, uintptr(unsafe.Pointer(&pos)))); err != nil {
			return err
		}
		defer release(pos)
		if err := hrErr("Geoposition.Coordinate", comCall(pos, slotGeoCoordinate, uintptr(unsafe.Pointer(&coord)))); err != nil {
			return err
		}
		defer release(coord)
		for _, f := range []struct {
			slot int
			v    *float64
		}{{slotGeoLatitude, &lat}, {slotGeoLongitude, &lon}, {slotGeoAccuracy, &acc}} {
			if err := hrErr("Geocoordinate", comCall(coord, f.slot, uintptr(unsafe.Pointer(f.v)))); err != nil {
				return err
			}
		}
		found = true
		return nil
	})
	if err != nil || !found {
		return nil, err
	}
	if math.IsNaN(acc) || math.IsInf(acc, 0) || acc < 0 {
		acc = 0
	}
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
		log.Printf("location: ignoring an implausible fix")
		return nil, nil
	}
	return &model.Location{Lat: lat, Lon: lon, AccuracyM: math.Round(acc), Time: time.Now().UTC(), Source: "windows"}, nil
}

const (
	locationWait = 15 * time.Second

	slotGetGeopositionAsync = 13 // IGeolocator
	slotGeoCoordinate       = 6  // IGeoposition::get_Coordinate
	slotGeoLatitude         = 6  // IGeocoordinate
	slotGeoLongitude        = 7
	slotGeoAccuracy         = 9

	asyncCanceled = 2
	eAccessDenied = 0x80070005
)

var iidIGeolocator = mustGUID("{A9C3BF62-4524-4989-8AA9-DE019D2E551F}")

// awaitAsync polls a WinRT async operation until it completes (true), fails or is cancelled (false), or ctx
// ends (cancelled, false). A failure of the operation itself is not an error here: the caller treats it as
// "no result" (e.g. location off or denied).
func awaitAsync(ctx context.Context, op unsafe.Pointer) (bool, error) {
	info, err := queryInterface(op, &iidIAsyncInfo)
	if err != nil {
		return false, err
	}
	defer release(info)
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		var st int32
		if err := hrErr("IAsyncInfo.Status", comCall(info, slotAsyncStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
			return false, err
		}
		switch st {
		case asyncCompleted:
			return true, nil
		case asyncStarted:
		case asyncCanceled:
			return false, nil
		default: // error
			var code int32
			comCall(info, slotAsyncErrorCode, uintptr(unsafe.Pointer(&code)))
			if uint32(code) != eAccessDenied {
				log.Printf("location: no fix (0x%08X)", uint32(code))
			}
			return false, nil
		}
		select {
		case <-ctx.Done():
			comCall(info, slotAsyncCancel)
			return false, nil
		case <-t.C:
		}
	}
}
