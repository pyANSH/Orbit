// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// Windows' shell: the taskbar's pins, the Start menu, recent files, and the names and pictures of apps.

var (
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")

	procSHCreateItem = shell32.NewProc("SHCreateItemFromParsingName")
	procGetDIBits    = gdi32.NewProc("GetDIBits")
	procGetObjectW   = gdi32.NewProc("GetObjectW")
	procDeleteObject = gdi32.NewProc("DeleteObject")
	procGetDC        = user32.NewProc("GetDC")
	procReleaseDC    = user32.NewProc("ReleaseDC")

	iidIShellItem             = guid("43826D1E-E718-42EE-BC55-A1E261C37BFE")
	iidIShellItemImageFactory = guid("BCC18B79-BA16-442F-80C4-8A59C30C463B")
	iidIEnumShellItems        = guid("70629033-E363-4A28-A567-0DB78006E6D7")
	bhidEnumItems             = guid("94F60519-2850-4924-AA5A-D15E84868039")
)

const (
	appsFolder = `shell:AppsFolder\`

	slotItemBind = 3 // IShellItem
	slotItemName = 5

	nameShown  = 0          // SIGDN_NORMALDISPLAY
	nameInApps = 0x80018001 // SIGDN_PARENTRELATIVEPARSING: in AppsFolder the AppUserModelID

	iconSize = 96 // 48 logical px on a 200 % screen
	iconOnly = 0x4
)

func shellItem(path string) (unsafe.Pointer, error) {
	var it unsafe.Pointer
	hr, _, _ := procSHCreateItem.Call(uintptr(unsafe.Pointer(wide(path))), 0, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&it)))
	return it, check("SHCreateItemFromParsingName", hr)
}

func itemName(it unsafe.Pointer, kind uint32) string {
	var p *uint16
	if int32(call(it, slotItemName, uintptr(kind), uintptr(unsafe.Pointer(&p)))) < 0 {
		return ""
	}
	return taken(p)
}

func isPath(id string) bool { return len(id) > 2 && id[1] == ':' && id[2] == '\\' }

// appOf is an app's name and picture: from the Start menu when it is there, else from its exe.
func appOf(id, exe string) (name string, icon *core.Image) {
	if !isPath(id) {
		if it, err := shellItem(appsFolder + id); err == nil {
			name, icon = itemName(it, nameShown), itemIcon(it)
			release(it)
		}
	} else if exe == "" {
		exe = id
	}
	if exe != "" && (name == "" || icon == nil) {
		if name == "" {
			name = exeName(exe)
		}
		if icon == nil {
			if it, err := shellItem(exe); err == nil {
				icon = itemIcon(it)
				release(it)
			}
		}
	}
	if name == "" {
		name = id
	}
	return name, icon
}

// exeName is what a program calls itself, else its file name.
func exeName(exe string) string {
	name := strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
	n, err := windows.GetFileVersionInfoSize(exe, nil)
	if err != nil || n == 0 || n > 1<<20 {
		return name
	}
	buf := make([]byte, n)
	if windows.GetFileVersionInfo(exe, 0, n, unsafe.Pointer(&buf[0])) != nil {
		return name
	}
	var p unsafe.Pointer
	var size uint32
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&p), &size) != nil || size < 4 {
		return name
	}
	lang := unsafe.Slice((*uint16)(p), 2)
	sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, lang[0], lang[1])
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), sub, unsafe.Pointer(&p), &size) != nil || size < 2 {
		return name
	}
	if s := strings.TrimSpace(windows.UTF16ToString(unsafe.Slice((*uint16)(p), size))); s != "" {
		return s
	}
	return name
}

func itemIcon(it unsafe.Pointer) *core.Image {
	fac, err := query(it, &iidIShellItemImageFactory)
	if err != nil {
		return nil
	}
	defer release(fac)
	img := factoryImage(fac, iconSize)
	// A program with only small icons gets one of them in the middle of an empty picture.
	if img != nil && filled(img) <= iconSize/2 {
		if small := factoryImage(fac, iconSize/2); small != nil {
			img = small
		}
	}
	return img
}

func factoryImage(fac unsafe.Pointer, size int32) *core.Image {
	var bmp uintptr
	if int32(call(fac, 3, uintptr(uint32(size))|uintptr(uint32(size))<<32, iconOnly, uintptr(unsafe.Pointer(&bmp)))) < 0 || bmp == 0 {
		return nil
	}
	defer procDeleteObject.Call(bmp)
	return bitmapImage(bmp)
}

type bitmapInfoHeader struct {
	size                   uint32
	w, h                   int32
	planes, bits           uint16
	compression, sizeImage uint32
	xppm, yppm             int32
	used, important        uint32
}

// bitmapImage copies a 32 bit bitmap. The shell's are premultiplied already.
func bitmapImage(bmp uintptr) *core.Image {
	var o struct {
		typ, w, h, stride int32
		planes, bits      uint16
		ptr               uintptr
	}
	if n, _, _ := procGetObjectW.Call(bmp, unsafe.Sizeof(o), uintptr(unsafe.Pointer(&o))); n == 0 || o.w <= 0 || o.h <= 0 || o.w > 512 || o.h > 512 {
		return nil
	}
	bi := bitmapInfoHeader{w: o.w, h: -o.h, planes: 1, bits: 32} // minus: the top row first
	bi.size = uint32(unsafe.Sizeof(bi))
	pix := make([]byte, int(o.w)*int(o.h)*4)
	dc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, dc)
	if n, _, _ := procGetDIBits.Call(dc, bmp, 0, uintptr(o.h), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bi)), 0); n == 0 {
		return nil
	}
	return newImage(int(o.w), int(o.h), pix)
}

func newImage(w, h int, pix []byte) *core.Image {
	seen := false
	for i := 3; i < len(pix) && !seen; i += 4 {
		seen = pix[i] != 0
	}
	if !seen { // an old icon without transparency
		for i := 3; i < len(pix); i += 4 {
			pix[i] = 255
		}
	}
	sum := fnv.New64a()
	sum.Write(pix)
	return &core.Image{Key: fmt.Sprintf("app:%dx%d:%x", w, h, sum.Sum64()), W: w, H: h, Pix: pix}
}

// filled is the longer side of what isn't empty in the picture.
func filled(m *core.Image) int {
	x0, y0, x1, y1 := m.W, m.H, -1, -1
	for y := range m.H {
		for x := range m.W {
			if m.Pix[(y*m.W+x)*4+3] > 8 {
				x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
			}
		}
	}
	return max(x1-x0, y1-y0) + 1
}

// readPins lists the taskbar's pins in its order.
func readPins(ids *resolver) []pin {
	links, _ := filepath.Glob(filepath.Join(pinsDir(), "*.lnk"))
	var out []pin
	for _, l := range links {
		target, id, err := platform.ShortcutInfo(l)
		if err != nil {
			continue
		}
		if it, err := shellItem(l); err == nil {
			if s := ids.shortcut(it); s != "" {
				id = s
			}
			release(it)
		}
		if id == "" {
			id = target
		}
		if id == "" {
			continue
		}
		out = append(out, pin{id: id, name: strings.TrimSuffix(filepath.Base(l), filepath.Ext(l)), exe: target, link: l})
	}
	var blob []byte
	if k, err := registry.OpenKey(registry.CURRENT_USER, taskband, registry.QUERY_VALUE); err == nil {
		blob, _, _ = k.GetBinaryValue("Favorites")
		k.Close()
	}
	sortPins(out, blob)
	return out
}

// readIndex lists the Start menu's apps, Store ones too.
func readIndex() []entry {
	root, err := shellItem("shell:AppsFolder")
	if err != nil {
		return nil
	}
	defer release(root)
	var en unsafe.Pointer
	if int32(call(root, slotItemBind, 0, uintptr(unsafe.Pointer(&bhidEnumItems)), uintptr(unsafe.Pointer(&iidIEnumShellItems)), uintptr(unsafe.Pointer(&en)))) < 0 || en == nil {
		return nil
	}
	defer release(en)
	var out []entry
	for len(out) < 5000 {
		var it unsafe.Pointer
		var n uint32
		if call(en, 3, 1, uintptr(unsafe.Pointer(&it)), uintptr(unsafe.Pointer(&n))) != 0 || n == 0 || it == nil {
			break
		}
		name, id := itemName(it, nameShown), itemName(it, nameInApps)
		release(it)
		if name != "" && id != "" && startApp(name, id) {
			out = append(out, newEntry(id, name))
		}
	}
	return out
}

const recentAsk = 30 // links read at most to find maxRecent files that are still there

func readRecent() []recentFile {
	dir := recentDir()
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type link struct {
		path string
		at   time.Time
	}
	var links []link
	for _, f := range files {
		if f.IsDir() || !strings.EqualFold(filepath.Ext(f.Name()), ".lnk") {
			continue
		}
		if i, err := f.Info(); err == nil {
			links = append(links, link{filepath.Join(dir, f.Name()), i.ModTime()})
		}
	}
	sort.Slice(links, func(i, j int) bool { return links[i].at.After(links[j].at) })
	var out []recentFile
	seen := map[string]bool{}
	for _, l := range links[:min(len(links), recentAsk)] {
		target, _, err := platform.ShortcutInfo(l.path)
		k := strings.ToLower(target)
		if err != nil || !isPath(target) || seen[k] || !onThisPC(target) { // a share that is away would hold us up
			continue
		}
		seen[k] = true
		st, err := os.Stat(target)
		if err != nil {
			continue
		}
		if out = append(out, recentFile{link: l.path, target: target, folder: st.IsDir(), at: l.at}); len(out) == maxRecent {
			break
		}
	}
	return out
}

func onThisPC(path string) bool {
	t := windows.GetDriveType(wide(path[:3]))
	return t == windows.DRIVE_FIXED || t == windows.DRIVE_REMOVABLE || t == windows.DRIVE_RAMDISK
}
