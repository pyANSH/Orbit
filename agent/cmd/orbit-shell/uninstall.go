// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// The uninstall of the Microsoft Store package while the shell is on, for real: a throwaway package of this program and
// the guard is registered for this user, started, and removed while it hides the taskbar. Windows ends its processes
// and deletes its data. First one is only killed, which must not leave the marker behind. Then twice: a shell that answers is asked to close and puts the taskbar back itself, one that hangs is
// killed after a minute or so, and only the guard is left to do it. Windows' Developer Mode has to be on.

const (
	checkPackage = "OrbitShellCheck"
	pidFile      = "pid"
)

var procSuspendThread = windows.NewLazySystemDLL("kernel32.dll").NewProc("SuspendThread")

const checkManifest = `<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10"
  xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10"
  xmlns:rescap="http://schemas.microsoft.com/appx/manifest/foundation/windows10/restrictedcapabilities" IgnorableNamespaces="uap rescap">
  <Identity Name="` + checkPackage + `" Publisher="CN=` + checkPackage + `" Version="1.0.0.0" ProcessorArchitecture="x64" />
  <Properties><DisplayName>orbit-shell check</DisplayName><PublisherDisplayName>orbit-shell</PublisherDisplayName><Logo>logo.png</Logo></Properties>
  <Dependencies><TargetDeviceFamily Name="Windows.Desktop" MinVersion="10.0.19041.0" MaxVersionTested="10.0.26100.0" /></Dependencies>
  <Resources><Resource Language="en-us" /></Resources>
  <Capabilities><rescap:Capability Name="runFullTrust" /></Capabilities>
  <Applications><Application Id="App" Executable="orbit-shell.exe" EntryPoint="Windows.FullTrustApplication">
    <uap:VisualElements DisplayName="orbit-shell check" Description="orbit-shell check" BackgroundColor="transparent"
      Square150x150Logo="logo.png" Square44x44Logo="logo.png" AppListEntry="none" />
  </Application></Applications>
</Package>
`

// packages runs one of Windows' package commands; the arguments come through the environment, never as code.
func packages(command, arg string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; "+command)
	cmd.Env = append(os.Environ(), "ORBIT_ARG="+arg)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

func removePackage() error {
	return packages("Get-AppxPackage $env:ORBIT_ARG | Remove-AppxPackage", checkPackage)
}

func layPackage(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	for name, from := range map[string]string{"orbit-shell.exe": self, core.GuardName: *guard} {
		b, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o700); err != nil {
			return err
		}
	}
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewGray(image.Rect(0, 0, 150, 150))); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), logo.Bytes(), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "AppxManifest.xml"), []byte(checkManifest), 0o600)
}

// hang stops the threads of the shell's windows for good: either would put the taskbar back when Windows tells them of
// the end. Suspending the whole process from outside isn't enough, Windows wakes it up again to ask it.
func hang() bool {
	seen := map[uint32]bool{}
	for _, w := range own() {
		tid, _ := windows.GetWindowThreadProcessId(windows.HWND(w.h), nil)
		if seen[tid] {
			continue
		}
		seen[tid] = true
		t, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, tid)
		if err != nil {
			return false
		}
		defer windows.CloseHandle(t)
		for range 50 {
			if n, _, _ := procSuspendThread.Call(uintptr(t)); int32(n) < 0 {
				return false
			}
		}
	}
	return len(seen) > 1 // the shell's and the taskbar's
}

// workPackaged is the package's program: it hides the taskbar until Windows ends it.
func workPackaged() int {
	if !platform.Packaged() {
		return 1
	}
	w := &worker{seen: &onlooker{ever: map[string]bool{}}}
	w.Alone, w.Scene = true, w.seen.scene
	defer w.Stop()
	if err := w.open(core.Style(*style), true); err != nil {
		return 1
	}
	if *child == "packaged-hung" && !hang() {
		return 1
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(*guard), pidFile), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return 1
	}
	time.Sleep(time.Minute) // the check takes seconds; without it nobody else would end this
	return 0
}

func checkUninstall(before bars, stop <-chan os.Signal) int {
	r := taskbarResult{Check: "uninstall", Monitors: monitors(), Taskbars: len(before.shown), State: before.state, Explorer: before.pid}
	defer func() { r.OK = len(r.Failed) == 0; say(r) }()
	bad := func(format string, a ...any) int {
		r.Failed = append(r.Failed, fmt.Sprintf(format, a...))
		return 1
	}
	if *guard == "" {
		return bad("-guard names the guard's exe")
	}
	if before.pid == 0 || len(before.shown) == 0 || before.hidden() {
		return bad("Windows shows no taskbar now")
	}
	dir, err := os.MkdirTemp("", "orbit-shell-package-")
	if err != nil {
		return bad("%v", err)
	}
	defer os.RemoveAll(dir)
	if err := layPackage(dir); err != nil {
		return bad("%v", err)
	}
	// If the guard fails, watch puts the taskbar back from this. Nothing here reads it before.
	if err := os.WriteFile(filepath.Join(*data, "glass-taskbar.json"), fmt.Appendf(nil, `{"state":%d}`, before.state), 0o600); err != nil {
		return bad("%v", err)
	}
	if err := removePackage(); err != nil { // of a run that was cut off
		return bad("%v", err)
	}
	// Explorer shows a hidden taskbar by itself now and then, but the auto-hide stays until someone undoes it. So the
	// check needs a taskbar without; watch gives the user's own back.
	if before.state&1 != 0 {
		setTaskbar(before.state &^ 1)
		before.state &^= 1
		if !r.step(before, stop, "the user's auto-hide is off for the check", func(b bars) bool { return b.same(before) }) {
			return 1
		}
	}
	for _, end := range []string{"killed", "removed", "hung"} {
		if uninstallOnce(&r, dir, end, before, stop) != 0 {
			return 1
		}
	}
	return 0
}

func uninstallOnce(r *taskbarResult, dir, end string, before bars, stop <-chan os.Signal) int {
	bad := func(format string, a ...any) int {
		r.Failed = append(r.Failed, fmt.Sprintf(format, a...))
		return 1
	}
	os.Remove(filepath.Join(dir, pidFile))
	if err := packages("Add-AppxPackage -Register $env:ORBIT_ARG", filepath.Join(dir, "AppxManifest.xml")); err != nil {
		return bad("registering the package (is Developer Mode on?): %v", err)
	}
	removed := false
	defer func() {
		if !removed {
			if err := removePackage(); err != nil {
				bad("removing the package: %v", err)
			}
		}
	}()

	// Its data is where Orbithread's is: in the package's private part of AppData\Local, which goes with it.
	local := os.Getenv("LOCALAPPDATA")
	child := "packaged"
	if end == "hung" {
		child = "packaged-hung"
	}
	args := fmt.Sprintf(`-child %s -style float -data "%s" -guard "%s"`, child, filepath.Join(local, checkPackage), filepath.Join(dir, core.GuardName))
	// Only a start through the package gives a program its identity, and that has no pipes.
	if err := packages(`Start-Process "shell:AppsFolder\$((Get-AppxPackage `+checkPackage+`).PackageFamilyName)!App" -ArgumentList $env:ORBIT_ARG`, args); err != nil {
		return bad("starting the package: %v", err)
	}
	var app windows.Handle
	for end := time.Now().Add(20 * time.Second); app == 0; time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, pidFile)); err == nil {
			if pid, err := strconv.Atoi(string(b)); err == nil {
				if app, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid)); err != nil {
					return bad("the shell is gone already: %v", err)
				}
			}
		}
		if time.Now().After(end) {
			return bad("the shell didn't start as the package's program")
		}
	}
	defer windows.CloseHandle(app)
	if !r.step(before, stop, "on: hidden", func(b bars) bool { return b.hidden() && len(b.shown) == len(before.shown) }) {
		return 1
	}
	if end == "killed" { // a crash: the package stays, and with it the marker unless the guard takes it away
		marker := filepath.Join(local, "Packages", checkPackage+"_*", "LocalCache", "Local", checkPackage, "glass-taskbar.json")
		if m, _ := filepath.Glob(marker); len(m) != 1 {
			return bad("no marker at %s", marker)
		}
		if err := windows.TerminateProcess(app, 1); err != nil {
			return bad("killing the shell: %v", err)
		}
		if !r.step(before, stop, "killed: the taskbar is as before", func(b bars) bool { return b.same(before) }) ||
			!r.step(before, stop, "killed: the guard took the marker away", func(bars) bool { m, _ := filepath.Glob(marker); return len(m) == 0 }) {
			return 1
		}
		return 0
	}
	how := "uninstalled"
	if end == "hung" {
		how = "uninstalled while it hung"
	}
	if err := removePackage(); err != nil {
		return bad("removing the package: %v", err)
	}
	removed = true
	if ev, err := windows.WaitForSingleObject(app, 10_000); ev != windows.WAIT_OBJECT_0 {
		return bad("the shell still runs after the uninstall: %v", err)
	}
	r.Steps = append(r.Steps, how+": Windows ended the shell")
	if !r.step(before, stop, how+": the taskbar is as before", func(b bars) bool { return b.same(before) }) {
		return 1
	}
	if left, _ := filepath.Glob(filepath.Join(local, "Packages", checkPackage+"_*")); len(left) > 0 {
		var files []string
		filepath.WalkDir(left[0], func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				files = append(files, p)
			}
			return nil
		})
		if len(files) > 0 {
			r.Steps = append(r.Steps, "left in its data folder: "+strings.Join(files, ", "))
		}
	}
	return 0
}
