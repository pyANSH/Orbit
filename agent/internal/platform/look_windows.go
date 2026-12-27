// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// DetectMachine reads the firmware's names Windows keeps in the registry. The raw SMBIOS table has them too, but also
// the serial number, so it isn't read.
func DetectMachine() Machine {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\BIOS`, registry.QUERY_VALUE)
	if err != nil {
		return boardNames{}.machine()
	}
	defer k.Close()
	read := func(name string) string { s, _, _ := k.GetStringValue(name); return s }
	b := boardNames{maker: read("SystemManufacturer"), product: read("SystemProductName"), version: read("SystemVersion"), family: read("SystemFamily")}
	if n, _, err := k.GetIntegerValue("EnclosureType"); err == nil {
		b.chassis = int(n & 0x7F) // the top bit says that the case has a lock
	}
	return b.machine()
}

var (
	clsidDesktopWallpaper = windows.GUID{Data1: 0xC2CF3110, Data2: 0x460E, Data3: 0x4FC1, Data4: [8]byte{0xB9, 0xD0, 0x8A, 0x1C, 0x0C, 0x9C, 0xC4, 0xBD}}
	iidIDesktopWallpaper  = windows.GUID{Data1: 0xB92B56A9, Data2: 0x8B55, Data3: 0x4E14, Data4: [8]byte{0x9A, 0x89, 0x01, 0x99, 0xBB, 0xB6, 0xF9, 0x3B}}
)

const (
	slotDWGetWallpaper  = 4
	slotDWMonitorPathAt = 5
	slotDWMonitorCount  = 6
	slotDWMonitorRect   = 7

	clsctxInprocOrLocal = 0x1 | 0x4
	spiGetDeskWallpaper = 0x0073
)

// WallpaperFiles is the main screen's wallpaper, then the copy Windows keeps of it, which is always on this disk and
// always a JPEG or PNG.
func WallpaperFiles() ([]string, bool) {
	all, ok := oneWallpaper()
	path, err := mainWallpaper()
	if err != nil { // no shell to ask
		if !ok {
			return nil, false
		}
		path = all
	}
	if path == "" { // a colour
		return nil, true
	}
	var files []string
	if !strings.HasPrefix(path, `\\`) { // on a share: never waited for
		files = append(files, path)
	}
	if ok && strings.EqualFold(path, all) { // with one per screen the copy may be another screen's
		files = append(files, filepath.Join(knownFolder("APPDATA", windows.FOLDERID_RoamingAppData), `Microsoft\Windows\Themes\TranscodedWallpaper`))
	}
	return files, true
}

func ReadWallpaper(path string) ([]byte, error) { return readWallpaperFile(path) }

// oneWallpaper is the wallpaper set for the whole desktop ("" for a colour).
func oneWallpaper() (string, bool) {
	var buf [1024]uint16
	r, _, _ := islSystemParametersInfo.Call(spiGetDeskWallpaper, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), 0)
	return windows.UTF16ToString(buf[:]), r != 0
}

// mainWallpaper asks the shell for the wallpaper of the main screen, the one at 0,0 ("" for a colour).
func mainWallpaper() (path string, err error) {
	err = withCOM(func() error {
		var dw unsafe.Pointer
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidDesktopWallpaper)), 0, clsctxInprocOrLocal,
			uintptr(unsafe.Pointer(&iidIDesktopWallpaper)), uintptr(unsafe.Pointer(&dw)))
		if err := hrErr("CoCreateInstance(DesktopWallpaper)", hr); err != nil {
			return err
		}
		defer release(dw)
		var n uint32
		if err := hrErr("IDesktopWallpaper.GetMonitorDevicePathCount", comCall(dw, slotDWMonitorCount, uintptr(unsafe.Pointer(&n)))); err != nil {
			return err
		}
		for i := range n {
			var id, file *uint16
			if comCall(dw, slotDWMonitorPathAt, uintptr(i), uintptr(unsafe.Pointer(&id))) != 0 || id == nil {
				continue
			}
			defer windows.CoTaskMemFree(unsafe.Pointer(id))
			var rc windows.Rect
			if comCall(dw, slotDWMonitorRect, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&rc))) != 0 || // S_FALSE: not connected now
				rc.Left != 0 || rc.Top != 0 || rc.Right <= 0 {
				continue
			}
			if err := hrErr("IDesktopWallpaper.GetWallpaper", comCall(dw, slotDWGetWallpaper, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&file)))); err != nil {
				return err
			}
			if file != nil {
				path = windows.UTF16PtrToString(file)
				windows.CoTaskMemFree(unsafe.Pointer(file))
			}
			return nil
		}
		return ErrUnsupported // no main screen (asleep, a remote session): keep to the one for all
	})
	return path, err
}
