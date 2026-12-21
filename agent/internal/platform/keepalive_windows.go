// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

func bootTime() (time.Time, bool) {
	ms, _, _ := procGetTickCount64.Call()
	return bootTimeFrom(time.Duration(ms) * time.Millisecond), true
}

// keepAliveTask is the scheduled task that starts Orbit again (keepalive.go).
const keepAliveTask = "Orbithread keep running"

// keepAliveXML is the task: every minute while the person is signed in, "Orbit.exe --keepalive", on battery too,
// at normal priority (a task's default is below normal), never stopped for running long (the Orbit it starts is the
// task's own process), and no second one while that Orbit runs.
func keepAliveXML(exe string) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Starts Orbithread again if it stopped without you quitting it. Orbithread's "Start with Windows" switch adds and removes this task.</Description>
  </RegistrationInfo>
  <Triggers>
    <TimeTrigger>
      <Repetition><Interval>PT1M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition>
      <StartBoundary>2025-01-01T00:00:00</StartBoundary>
      <Enabled>true</Enabled>
    </TimeTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author"><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>false</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec><Command>` + esc(exe) + `</Command><Arguments>--keepalive</Arguments></Exec>
  </Actions>
</Task>
`
}

// setKeepAlive adds or removes the task.
func setKeepAlive(on bool) error {
	if !on {
		if _, err := schtasks("/Query", "/TN", keepAliveTask); err != nil {
			return nil // there is none
		}
		_, err := schtasks("/Delete", "/TN", keepAliveTask, "/F")
		return err
	}
	f, err := os.CreateTemp("", "orbit-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	u := utf16.Encode([]rune("\ufeff" + keepAliveXML(InstalledExe())))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if out, err := schtasks("/Create", "/TN", keepAliveTask, "/XML", f.Name(), "/F"); err != nil {
		return &keepAliveErr{strings.TrimSpace(string(out)), err}
	}
	return nil
}

type keepAliveErr struct {
	out string
	err error
}

func (e *keepAliveErr) Error() string { return "schtasks: " + e.err.Error() + ": " + e.out }

// RefreshKeepAlive makes the task match the autostart switch (an Orbit from before it had one gets it), and points
// it at the installed Orbit.
func RefreshKeepAlive() error {
	if !Autostart() {
		return setKeepAlive(false)
	}
	out, err := schtasks("/Query", "/TN", keepAliveTask, "/XML")
	if x := decodeTaskXML(out); err == nil && strings.Contains(strings.ToLower(x), strings.ToLower(filepath.Clean(InstalledExe()))) &&
		strings.Contains(x, "--keepalive") {
		return nil
	}
	return setKeepAlive(true)
}

// decodeTaskXML is schtasks' /XML output as text (it writes UTF-16 when that is the console's, else the code page).
func decodeTaskXML(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || len(b) > 3 && b[1] == 0 && b[3] == 0) {
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}
