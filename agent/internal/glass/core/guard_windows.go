// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// guardCommand starts the guard without a window and in Windows' own folder: in ours it would keep an uninstall from
// deleting it. It gets nothing of our environment but what Windows' DLLs need.
func guardCommand(path string) *exec.Cmd {
	cmd := exec.Command(path)
	if dir, err := windows.GetSystemDirectory(); err == nil {
		cmd.Dir = dir
	}
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot")}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

// realPath is where a file really is. In the package Windows shows the data folder at a place where only the package's own
// programs find it, and the guard isn't one of them.
func realPath(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}
