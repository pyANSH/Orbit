// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"

	"orbit/internal/cocoa"
)

func DetectMachine() Machine {
	id, _ := unix.Sysctl("hw.model")
	return macMachine(id, macProductName())
}

// macProductName is the name the Mac's device tree has for it ("MacBook Air (15-inch, M4, 2025)"); "" on an Intel Mac.
// The one property is read: system_profiler and ioreg would hand over the serial numbers with it.
func macProductName() (name string) {
	var fromPath func(port uint32, path string) uint32
	var prop func(entry uint32, key, alloc uintptr, opts uint32) uintptr
	var free func(o uint32) int32
	if !cocoa.Func(&fromPath, "IOKit", "IORegistryEntryFromPath") || !cocoa.Func(&prop, "IOKit", "IORegistryEntryCreateCFProperty") ||
		!cocoa.Func(&free, "IOKit", "IOObjectRelease") {
		return ""
	}
	entry := fromPath(0, "IODeviceTree:/product")
	if entry == 0 {
		return ""
	}
	defer free(entry)
	cocoa.Pool(func() {
		d := cocoa.ID(prop(entry, uintptr(cocoa.String("product-description")), 0, 0)) // CFData, NUL-ended
		if d == 0 {
			return
		}
		defer cocoa.Release(d)
		if cocoa.Get[bool](d, "respondsToSelector:", cocoa.Sel("bytes")) {
			name = strings.TrimRight(string(cocoa.Bytes(d)), "\x00")
		}
	})
	return name
}

// ---- wallpaper ---------------------------------------------------------------------------------------------------

// WallpaperFiles asks AppKit for the main screen's picture. That answer is macOS' default one while an aerial, a colour
// or an animated wallpaper is set, so what was chosen is read first, from the wallpaper agent's own list. An aerial is
// a video: its small still from System Settings is used. A file macOS would ask the user about is left alone.
func WallpaperFiles() ([]string, bool) {
	dir := filepath.Join(home(), "Library", "Application Support", "com.apple.wallpaper")
	kind, aerial := macWallpaperChoice(filepath.Join(dir, "Store", "Index.plist"), macMainDisplay())
	path := ""
	switch kind {
	case "aerials":
		if aerial == "" || strings.ContainsAny(aerial, `/\`) {
			return nil, true
		}
		path = filepath.Join(dir, "aerials", "thumbnails", aerial+".png")
	case "", "default", "image", "image-folder", "dynamic":
		var ok bool
		if path, ok = desktopImage(); !ok {
			return nil, false
		}
	default: // a colour, a screen saver, one macOS draws itself
		return nil, true
	}
	if path == "" || strings.Contains(path, "/Solid Colors/") {
		return nil, true
	}
	if !macMayReadReal(path) {
		return nil, true
	}
	if strings.HasSuffix(path, ".madesktop") { // one of macOS' own: the file says where its still is
		cocoa.Pool(func() {
			d := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithContentsOfFile:", cocoa.String(path))
			path = cocoa.GoString(isA(cocoa.Send(d, "objectForKey:", cocoa.String("thumbnailPath")), "NSString"))
		})
		if !macMayReadReal(path) {
			return nil, true
		}
	}
	return []string{path}, true
}

// macMayReadReal is macMayRead for path and for what it links to.
func macMayReadReal(path string) bool {
	if !macMayRead(path, home(), tccGranted) {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && macMayRead(real, home(), tccGranted)
}

// isA is v when it is of class, else nil. A list another program wrote may hold anything, and a message its value
// doesn't know would end Orbit.
func isA(v cocoa.ID, class string) cocoa.ID {
	if !cocoa.Get[bool](v, "isKindOfClass:", cocoa.Class(class)) {
		return 0
	}
	return v
}

// ReadWallpaper has sips, macOS' own converter, make a small JPEG in its own process: it knows every format a
// wallpaper can have (HEIC, TIFF), and a huge one takes no memory here.
func ReadWallpaper(path string) ([]byte, error) {
	if err := wallpaperFile(path); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "orbit-look")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "wallpaper.jpg")
	if _, err := tool(30*time.Second, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "90", "-Z", "1600", path, "--out", out); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

// askingDesktop: the main thread was asked for the wallpaper and hasn't answered (a headless Orbit has no app loop).
var askingDesktop atomic.Bool

// desktopImage is the file AppKit names for the first screen, the one with the menu bar.
func desktopImage() (string, bool) {
	if !askingDesktop.CompareAndSwap(false, true) {
		return "", false
	}
	got := make(chan string, 1)
	go cocoa.Main(func() {
		defer askingDesktop.Store(false)
		defer cocoa.Recover("wallpaper")
		cocoa.Load("AppKit")
		path := ""
		if s := cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens")); len(s) > 0 {
			ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace")
			path = cocoa.GoString(cocoa.Send(cocoa.Send(ws, "desktopImageURLForScreen:", s[0]), "path"))
		}
		got <- path
	})
	select {
	case p := <-got:
		return p, true
	case <-time.After(2 * time.Second):
		return "", false
	}
}

// macMainDisplay is the main display's UUID, as the wallpaper list names displays ("" when it can't be had).
func macMainDisplay() (uuid string) {
	var mainID func() uint32
	var create func(id uint32) uintptr
	var text func(alloc, uuid uintptr) uintptr
	if !cocoa.Func(&mainID, "CoreGraphics", "CGMainDisplayID") || !cocoa.Func(&create, "ColorSync", "CGDisplayCreateUUIDFromDisplayID") ||
		!cocoa.Func(&text, "CoreFoundation", "CFUUIDCreateString") {
		return ""
	}
	cocoa.Pool(func() {
		u := create(mainID())
		if u == 0 {
			return
		}
		defer cocoa.Release(cocoa.ID(u))
		s := cocoa.ID(text(0, u))
		defer cocoa.Release(s)
		uuid = cocoa.GoString(s)
	})
	return uuid
}

// macWallpaperChoice reads the wallpaper agent's list (macOS 14 and later): what kind of wallpaper was last chosen for
// display ("image", "aerials", "color", …) and an aerial's id. "" when the list isn't there or says nothing.
func macWallpaperChoice(list, display string) (kind, aerial string) {
	cocoa.Pool(func() {
		newest := 0.0
		get := func(d cocoa.ID, key string) cocoa.ID {
			return cocoa.Send(isA(d, "NSDictionary"), "objectForKey:", cocoa.String(key))
		}
		// place: {"Desktop": {…}, "Idle": {…}}, or {"Linked": {…}} when the screen saver is the same
		place := func(d cocoa.ID) {
			for _, key := range []string{"Desktop", "Linked"} {
				w := get(d, key)
				choices := cocoa.Items(isA(get(get(w, "Content"), "Choices"), "NSArray"))
				set := cocoa.Get[float64](isA(get(w, "LastSet"), "NSDate"), "timeIntervalSince1970")
				if len(choices) == 0 || set <= newest {
					continue
				}
				newest = set
				kind = strings.TrimPrefix(cocoa.GoString(isA(get(choices[0], "Provider"), "NSString")), "com.apple.wallpaper.choice.")
				aerial = ""
				if conf := isA(get(choices[0], "Configuration"), "NSData"); conf != 0 && kind == "aerials" {
					in := cocoa.Send(cocoa.Class("NSPropertyListSerialization"), "propertyListWithData:options:format:error:", conf, uint64(0), uintptr(0), uintptr(0))
					aerial = cocoa.GoString(isA(get(in, "assetID"), "NSString"))
				}
			}
		}
		root := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithContentsOfFile:", cocoa.String(list))
		place(get(root, "SystemDefault"))
		place(get(root, "AllSpacesAndDisplays"))
		place(get(get(root, "Displays"), display))
		for _, s := range cocoa.Items(cocoa.Send(isA(get(root, "Spaces"), "NSDictionary"), "allValues")) {
			place(get(s, "Default"))
			place(get(get(s, "Displays"), display))
		}
	})
	return kind, aerial
}

var tcc struct {
	sync.Once
	preflight func(service, options uintptr) int32
}

// tccGranted: macOS already lets Orbit use a privacy-protected place. The check never prompts; without it (another
// macOS), no.
func tccGranted(service string) (ok bool) {
	tcc.Do(func() {
		if h, err := purego.Dlopen("/System/Library/PrivateFrameworks/TCC.framework/TCC", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			if f, err := purego.Dlsym(h, "TCCAccessPreflight"); err == nil {
				purego.RegisterFunc(&tcc.preflight, f)
			}
		}
	})
	if tcc.preflight == nil {
		return false
	}
	cocoa.Pool(func() { ok = tcc.preflight(uintptr(cocoa.String("kTCCService"+service)), 0) == 0 }) // 0 granted, 1 denied, 2 not asked yet
	return ok
}
