// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Security v2 helpers (PROTOCOL 19.4, 19.6): DLL search order, Mark of the Web, free space, and opening
// saved files only after resolving where they really are.

// HardenDLLSearch restricts implicit DLL loads to System32, so a DLL planted next to Orbit.exe (e.g. in
// Downloads on first run) or in the working directory is never picked up. Call it before anything else.
func HardenDLLSearch() {
	_ = windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	_ = windows.SetDllDirectory("")
}

// zoneInternet is the Mark of the Web for files that came from another device: SmartScreen and Office
// Protected View treat them as downloaded from the internet.
const zoneInternet = "[ZoneTransfer]\r\nZoneId=3\r\n"

// MarkDownloaded writes the Zone.Identifier alternate data stream (ZoneId=3) on path.
func MarkDownloaded(path string) error {
	if strings.ContainsAny(filepath.Base(path), `:"`) {
		return errors.New("invalid file name")
	}
	return os.WriteFile(path+":Zone.Identifier", []byte(zoneInternet), 0o644)
}

// FreeSpace returns the bytes available to this user on dir's volume.
func FreeSpace(dir string) (uint64, error) {
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(wstr(dir), &avail, &total, &free); err != nil {
		return 0, err
	}
	return avail, nil
}

// fileAttributeTagInfo is FILE_ATTRIBUTE_TAG_INFO.
type fileAttributeTagInfo struct {
	Attributes uint32
	ReparseTag uint32
}

// cloudTag reports OneDrive / cloud-files placeholders (IO_REPARSE_TAG_CLOUD_*), which are ordinary files.
func cloudTag(tag uint32) bool { return tag&0xFFFF0FFF == 0x9000001A }

// finalPath opens p without following a final reparse point and returns the path Windows resolves it to
// (every intermediate junction/symlink followed). A symlink, junction or mount point at p itself is refused
// unless allowReparse.
func finalPath(p string, allowReparse bool) (string, error) {
	h, err := windows.CreateFile(wstr(p), windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var tag fileAttributeTagInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)),
		uint32(unsafe.Sizeof(tag))); err != nil {
		return "", err
	}
	if tag.Attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && !allowReparse && !cloudTag(tag.ReparseTag) {
		return "", errors.New("refusing to open a link")
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // FILE_NAME_NORMALIZED | VOLUME_NAME_DOS
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return stripVerbatim(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n+1)
	}
}

// stripVerbatim turns \\?\C:\x into C:\x and \\?\UNC\srv\share into \\srv\share.
func stripVerbatim(p string) string {
	if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(p, `\\?\`)
}

// within reports whether p is root or below it (case-insensitive, as NTFS names are).
func within(p, root string) bool {
	p, root = strings.ToLower(filepath.Clean(p)), strings.ToLower(filepath.Clean(root))
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, `\`)+`\`)
}

// openSaved opens a file or folder that Orbit saved under DownloadsDir or the folder the user chose
// (SavedDir; toast "open:" activation, which any local process can trigger): the path is resolved first, links are
// refused, and the resolved target must still be inside that (resolved) folder.
func openSaved(p string) error {
	p = filepath.Clean(p)
	dir := DownloadsDir()
	if !within(p, dir) && SavedDir != nil {
		dir = SavedDir()
	}
	if !within(p, dir) {
		return errors.New("not an Orbithread download")
	}
	root, err := finalPath(dir, true) // Downloads itself may legitimately be redirected
	if err != nil {
		return err
	}
	target, err := finalPath(p, within(dir, p)) // the folder itself may be a junction; files below must not be
	if err != nil {
		return err
	}
	if !within(target, root) {
		return fmt.Errorf("resolved outside Downloads")
	}
	return OpenPath(target)
}
