// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Admin mode for screen sharing (PROTOCOL 48.4, docs/TRANSPARENCY.md):
//
//   - Setup, once, after Windows' UAC prompt: `Orbit.exe screen-admin install` (elevated) copies Orbit.exe to
//     %ProgramFiles%\Orbit Screen Helper (only administrators can change it there, so the SYSTEM task never runs a
//     file the user's own programs could replace) and registers the task "Orbit screen helper": no trigger, runs
//     `OrbitScreenHelper.exe screen-admin serve` as SYSTEM, and only this user (besides administrators) may start it.
//   - On demand the normal Orbit runs the task (schtasks /run). As SYSTEM in session 0 it starts a copy of itself in
//     the console session with its own (SYSTEM) token moved to that session, on winsta0\default, inside a job that
//     ends it with the task.
//   - That copy serves \\.\pipe\orbit-screen-admin-<session>: owned by SYSTEM, open only to SYSTEM and the signed-in
//     user, and it only talks to that user's Orbit.exe from the path recorded at setup. The normal Orbit checks the
//     pipe is owned by SYSTEM (or Administrators) before it sends anything.
//   - Every connection must then prove the admin password (screenhelper/password.go) before the helper captures or
//     injects anything: the Orbit.exe path is a file the user's own programs can replace, so it is only a second
//     check. The password is asked by the same elevated setup step (screenadmin_password_windows.go).

const (
	screenAdminTask = `Orbit screen helper`
	screenAdminExe  = "OrbitScreenHelper.exe"
	// The user may read and run the task (FRFX); administrators and SYSTEM own it.
	screenAdminTaskSD = "D:(A;;FA;;;BA)(A;;FA;;;SY)(A;;FRFX;;;%s)"
	// The pipe: SYSTEM all; the user read and write data but not create instances (no FILE_APPEND_DATA), medium label.
	screenAdminPipeSD = "O:SYD:P(A;;GA;;;SY)(A;;0x0012018B;;;%s)S:(ML;;NW;;;ME)"
	screenAdminWait   = 10 * time.Second
)

func ScreenAdminSupported() bool { return true }

func screenAdminDir() (string, error) {
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(pf) {
		return "", fmt.Errorf("odd Program Files folder %q", pf)
	}
	return filepath.Join(pf, "Orbit Screen Helper"), nil
}

// schtasks runs System32's schtasks.exe without a window, only ever for the task above with fixed arguments
// (HiddenCommand refuses schtasks by name: it is for system tools that take no code).
func schtasks(args ...string) ([]byte, error) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(sys, "schtasks.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = 2 * time.Second
	return cmd.CombinedOutput()
}

var screenAdminCache struct {
	sync.Mutex
	at time.Time
	ok bool
}

// ScreenAdminInstalled reports whether the helper is set up (the task exists and this user may see it, and the
// protected copy is there). Cached for a few seconds (schtasks takes a moment).
func ScreenAdminInstalled() bool {
	c := &screenAdminCache
	c.Lock()
	defer c.Unlock()
	if time.Since(c.at) < 5*time.Second {
		return c.ok
	}
	c.ok = false
	if dir, err := screenAdminDir(); err == nil {
		if _, err := os.Stat(filepath.Join(dir, screenAdminExe)); err == nil {
			_, err := schtasks("/query", "/tn", screenAdminTask)
			c.ok = err == nil
		}
	}
	c.at = time.Now()
	return c.ok
}

func forgetScreenAdmin() {
	screenAdminCache.Lock()
	screenAdminCache.at = time.Time{}
	screenAdminCache.Unlock()
}

// InstallScreenAdmin sets the helper up through Windows' UAC prompt on this PC, then the elevated step asks for the
// admin password, and waits for it (the prompt has no time limit of its own: callers cap their wait).
func InstallScreenAdmin() error {
	defer forgetScreenAdmin()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if e, err := filepath.EvalSymlinks(exe); err == nil {
		exe = e
	}
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	// The setup asks for the admin password in its own elevated window: time to type it twice.
	err = runElevated(exe, fmt.Sprintf(`screen-admin install --user %s --client "%s"`, sid, exe), passwordWait)
	if errors.Is(err, errUACDeclined) {
		return ErrScreenAdminDeclined
	}
	if err != nil {
		return fmt.Errorf("setting up the admin screen helper: %w", err)
	}
	if !ScreenAdminInstalled() {
		return errors.New("the admin screen helper was set up but Windows doesn't let Orbithread start it")
	}
	return nil
}

// UninstallScreenAdmin removes the helper through a UAC prompt (nothing to do when it isn't set up).
func UninstallScreenAdmin() error {
	defer forgetScreenAdmin()
	if !ScreenAdminInstalled() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	err = runElevated(exe, "screen-admin uninstall", time.Minute)
	if errors.Is(err, errUACDeclined) {
		return ErrScreenAdminDeclined
	}
	return err
}

// StartScreenAdmin runs the task (already running: nothing happens).
func StartScreenAdmin() error {
	if out, err := schtasks("/run", "/tn", screenAdminTask); err != nil {
		return fmt.Errorf("starting the admin screen helper: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func screenAdminPipe(session uint32) string {
	return `\\.\pipe\orbit-screen-admin-` + strconv.FormatUint(uint64(session), 10)
}

func currentSession() (uint32, error) {
	var s uint32
	err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &s)
	return s, err
}

// DialScreenAdmin connects to the helper on this session's desktop, waiting up to timeout for it to come up, and
// checks it is the real one (the pipe is owned by SYSTEM or Administrators, which a user's program can't fake).
func DialScreenAdmin(timeout time.Duration) (io.ReadWriteCloser, error) {
	sess, err := currentSession()
	if err != nil {
		return nil, err
	}
	name16, err := windows.UTF16PtrFromString(screenAdminPipe(sess))
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		h, err := windows.CreateFile(name16, windows.GENERIC_READ|windows.FILE_WRITE_DATA, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			if err := checkPipeOwner(h); err != nil {
				windows.CloseHandle(h)
				return nil, err
			}
			return &pipeConn{h: h}, nil
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("admin screen helper: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, errors.New("the admin screen helper didn't start (is someone signed in at this PC's own screen?)")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func checkPipeOwner(h windows.Handle) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("admin screen helper: %w", err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return errors.New("admin screen helper: pipe has no owner")
	}
	if owner.IsWellKnown(windows.WinLocalSystemSid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return nil
	}
	return fmt.Errorf("%w: the admin screen pipe belongs to %s", ErrPipeImpostor, owner)
}

// pipeConn is a connected pipe handle (synchronous I/O).
type pipeConn struct {
	h    windows.Handle
	once sync.Once
}

func (c *pipeConn) Read(p []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(c.h, p, &n, nil)
	if n > 0 {
		return int(n), nil
	}
	if err == nil || errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return 0, io.EOF
	}
	return 0, err
}

func (c *pipeConn) Write(p []byte) (int, error) {
	done := 0
	for done < len(p) {
		var n uint32
		if err := windows.WriteFile(c.h, p[done:], &n, nil); err != nil {
			return done, err
		}
		done += int(n)
	}
	return done, nil
}

func (c *pipeConn) Close() error {
	c.once.Do(func() {
		windows.CancelIoEx(c.h, nil)
		windows.CloseHandle(c.h)
	})
	return nil
}

// ---- elevated: install / uninstall -------------------------------------------------------------------------

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// ScreenAdminInstallTask (elevated) copies this Orbit.exe to the protected folder and registers the task, which
// user (a SID) may run; client is the Orbit.exe that may connect to the helper.
func ScreenAdminInstallTask(user, client string) error {
	if !elevated() {
		return errors.New("needs to run elevated")
	}
	sid, err := windows.StringToSid(user)
	if err != nil {
		return fmt.Errorf("--user: %w", err)
	}
	if !filepath.IsAbs(client) {
		return errors.New("--client must be the full path of Orbit.exe")
	}
	if st, err := os.Stat(client); err != nil || st.IsDir() {
		return fmt.Errorf("--client: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := screenAdminDir()
	if err != nil {
		return err
	}
	schtasks("/end", "/tn", screenAdminTask) // a running helper holds the old copy
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	exe := filepath.Join(dir, screenAdminExe)
	if err := replaceFile(self, exe); err != nil {
		return fmt.Errorf("copying Orbithread: %w", err)
	}
	var task bytes.Buffer
	esc := func(s string) string { var b bytes.Buffer; xml.EscapeText(&b, []byte(s)); return b.String() }
	fmt.Fprintf(&task, `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>Orbithread</Author>
    <Description>Lets phones and PCs you allowed to control this screen see and control admin windows and Windows' permission prompts, while Admin mode is on in Orbithread. Started by Orbithread only when needed.</Description>
    <SecurityDescriptor>%s</SecurityDescriptor>
  </RegistrationInfo>
  <Principals>
    <Principal id="System">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>true</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
  </Settings>
  <Actions Context="System">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`, esc(fmt.Sprintf(screenAdminTaskSD, sid.String())), esc(exe), esc(`screen-admin serve --client "`+client+`"`))
	xmlPath := filepath.Join(dir, "task.xml")
	if err := os.WriteFile(xmlPath, utf16File(task.String()), 0o644); err != nil {
		return err
	}
	defer os.Remove(xmlPath)
	if out, err := schtasks("/create", "/tn", screenAdminTask, "/xml", xmlPath, "/f"); err != nil {
		return fmt.Errorf("schtasks /create: %v: %s", err, strings.TrimSpace(string(out)))
	}
	log.Printf("screen helper: set up for %s (Orbithread at %s)", sid, client)
	return nil
}

// utf16File is s as UTF-16LE with a byte order mark (what schtasks /xml reads reliably).
func utf16File(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2+2*len(u))
	b[0], b[1] = 0xFF, 0xFE
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*i:], c)
	}
	return b
}

// replaceFile copies src over dst; a dst still running is renamed out of the way first (deleted at reboot).
func replaceFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	}
	old := dst + ".old"
	os.Remove(old)
	if err := os.Rename(dst, old); err != nil && !os.IsNotExist(err) {
		os.Remove(tmp)
		return err
	}
	if os.Remove(old) != nil {
		deleteAtReboot(old)
	}
	return os.Rename(tmp, dst)
}

func deleteAtReboot(path string) {
	if p, err := windows.UTF16PtrFromString(path); err == nil {
		windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
	}
}

// ScreenAdminRemoveTask (elevated) ends and deletes the task and removes the protected copy, with the admin
// password's folder and marker in it.
func ScreenAdminRemoveTask() error {
	if !elevated() {
		return errors.New("needs to run elevated")
	}
	schtasks("/end", "/tn", screenAdminTask) // its job ends the helper on the desktop too
	var errs []error
	if out, err := schtasks("/delete", "/tn", screenAdminTask, "/f"); err != nil {
		if _, qerr := schtasks("/query", "/tn", screenAdminTask); qerr == nil { // still there
			errs = append(errs, fmt.Errorf("schtasks /delete: %v: %s", err, strings.TrimSpace(string(out))))
		}
	}
	if dir, err := screenAdminDir(); err == nil {
		for i := 0; i < 10; i++ {
			if err = os.RemoveAll(dir); err == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if err != nil {
			filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error { deleteAtReboot(p); return nil })
			deleteAtReboot(dir)
		}
	}
	return errors.Join(errs...)
}

// ScreenAdminLog sends the helper's log to helper.log next to its protected copy (a folder only administrators can
// change); elsewhere (install from the user's Orbit) logging stays off.
func ScreenAdminLog() func() {
	exe, err := os.Executable()
	dir, derr := screenAdminDir()
	if err != nil || derr != nil || !strings.EqualFold(filepath.Dir(exe), dir) {
		return func() {}
	}
	path := filepath.Join(dir, "helper.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return func() {}
	}
	log.SetOutput(f)
	return func() { f.Close() }
}

// ---- SYSTEM, session 0: start the helper on the user's desktop -------------------------------------------------

func enablePrivilege(tok windows.Token, name string) error {
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid); err != nil {
		return err
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	return windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil)
}

// ScreenAdminLaunch (the task, SYSTEM in session 0) starts `screen-admin session` in the console session with a
// copy of its own token, and waits for it. A job ends that copy when this process ends (the task is stopped).
func ScreenAdminLaunch(client string) error {
	sess := windows.WTSGetActiveConsoleSessionId()
	if sess == 0xFFFFFFFF {
		return errors.New("no console session")
	}
	var user windows.Token
	if err := windows.WTSQueryUserToken(sess, &user); err != nil {
		return fmt.Errorf("no one is signed in at the console (session %d): %w", sess, err)
	}
	user.Close()
	var self windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &self); err != nil {
		return fmt.Errorf("process token: %w", err)
	}
	defer self.Close()
	for _, p := range []string{"SeTcbPrivilege", "SeAssignPrimaryTokenPrivilege", "SeIncreaseQuotaPrivilege"} {
		if err := enablePrivilege(self, p); err != nil {
			log.Printf("screen helper: %s: %v", p, err)
		}
	}
	var tok windows.Token
	if err := windows.DuplicateTokenEx(self, windows.MAXIMUM_ALLOWED, nil, windows.SecurityIdentification, windows.TokenPrimary, &tok); err != nil {
		return fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	defer tok.Close()
	if err := windows.SetTokenInformation(tok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sess)), 4); err != nil {
		return fmt.Errorf("token session: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	defer windows.CloseHandle(job)
	limit := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limit.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err != nil {
		return fmt.Errorf("job limits: %w", err)
	}
	cmd := windows.ComposeCommandLine([]string{exe, "screen-admin", "session", "--client", client})
	si := windows.StartupInfo{Desktop: windows.StringToUTF16Ptr(`winsta0\default`)}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const createSuspended, createNoWindow = 0x4, 0x08000000
	if err := windows.CreateProcessAsUser(tok, windows.StringToUTF16Ptr(exe), windows.StringToUTF16Ptr(cmd), nil, nil, false,
		createSuspended|createNoWindow|windows.CREATE_UNICODE_ENVIRONMENT, nil, windows.StringToUTF16Ptr(filepath.Dir(exe)), &si, &pi); err != nil {
		return fmt.Errorf("CreateProcessAsUser: %w", err)
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		return fmt.Errorf("job: %w", err)
	}
	windows.ResumeThread(pi.Thread)
	log.Printf("screen helper: started process %d in session %d", pi.ProcessId, sess)
	windows.WaitForSingleObject(pi.Process, windows.INFINITE)
	var code uint32
	windows.GetExitCodeProcess(pi.Process, &code)
	log.Printf("screen helper: process %d exited (%d)", pi.ProcessId, code)
	return nil
}

// ---- SYSTEM, the user's desktop: the pipe ----------------------------------------------------------------------

type adminListener struct {
	mu     sync.Mutex
	next   windows.Handle
	name16 *uint16
	sa     *windows.SecurityAttributes
	user   *windows.SID
	client string
	sess   uint32
	closed bool
}

// ScreenAdminListen (the helper on the user's desktop) creates the pipe for the session's signed-in user; Accept
// returns only connections from that user's Orbit.exe at client.
func ScreenAdminListen(client string) (ScreenAdminListener, error) {
	if !filepath.IsAbs(client) {
		return nil, errors.New("--client must be the full path of Orbit.exe")
	}
	sess, err := currentSession()
	if err != nil {
		return nil, err
	}
	var ut windows.Token
	if err := windows.WTSQueryUserToken(sess, &ut); err != nil {
		return nil, fmt.Errorf("session %d has no signed-in user: %w", sess, err)
	}
	tu, err := ut.GetTokenUser()
	ut.Close()
	if err != nil {
		return nil, err
	}
	user, err := tu.User.Sid.Copy()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf(screenAdminPipeSD, user.String()))
	if err != nil {
		return nil, err
	}
	l := &adminListener{
		name16: windows.StringToUTF16Ptr(screenAdminPipe(sess)),
		sa:     &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd},
		user:   user, client: client, sess: sess,
	}
	if l.next, err = l.create(true); err != nil {
		return nil, fmt.Errorf("the admin screen pipe is already taken%s: %w", pipeServerDesc(l.name16), err)
	}
	return l, nil
}

func (l *adminListener) create(first bool) (windows.Handle, error) {
	flags := uint32(windows.PIPE_ACCESS_DUPLEX)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	return windows.CreateNamedPipe(l.name16, flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, 1<<20, 1<<16, 0, l.sa) // out: frames, in: requests
}

func (l *adminListener) Accept() (io.ReadWriteCloser, error) {
	l.mu.Lock()
	h := l.next
	l.mu.Unlock()
	if h == 0 {
		return nil, ErrScreenAdminClosed
	}
	err := windows.ConnectNamedPipe(h, nil)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		windows.CloseHandle(h)
		return nil, ErrScreenAdminClosed
	}
	nh, cerr := l.create(false)
	if cerr != nil {
		nh = 0
	}
	l.next = nh
	l.mu.Unlock()
	if cerr != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("pipe: %w", cerr)
	}
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("pipe: %w", err)
	}
	if err := l.checkClient(h); err != nil {
		windows.DisconnectNamedPipe(h)
		windows.CloseHandle(h)
		return nil, err
	}
	return &pipeConn{h: h}, nil
}

// checkClient: the process at the other end is the session user's Orbit.exe from the recorded path.
func (l *adminListener) checkClient(h windows.Handle) error {
	var pid uint32
	if err := windows.GetNamedPipeClientProcessId(h, &pid); err != nil {
		return fmt.Errorf("client process: %w", err)
	}
	var sess uint32
	if err := windows.ProcessIdToSessionId(pid, &sess); err != nil || sess != l.sess {
		return fmt.Errorf("refused process %d: another session", pid)
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Errorf("client process %d: %w", pid, err)
	}
	defer windows.CloseHandle(p)
	var tok windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY, &tok); err != nil {
		return fmt.Errorf("client process %d token: %w", pid, err)
	}
	tu, err := tok.GetTokenUser()
	tok.Close()
	if err != nil {
		return err
	}
	if !tu.User.Sid.Equals(l.user) {
		return fmt.Errorf("refused process %d: runs as %s", pid, tu.User.Sid)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(p, 0, &buf[0], &n); err != nil {
		return fmt.Errorf("client process %d image: %w", pid, err)
	}
	if img := windows.UTF16ToString(buf[:n]); !strings.EqualFold(filepath.Clean(img), filepath.Clean(l.client)) {
		return fmt.Errorf("refused process %d: %s isn't Orbithread", pid, img)
	}
	return nil
}

func (l *adminListener) User() string { return l.user.String() }

func (l *adminListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	// Unblock ConnectNamedPipe with a connection of our own (SYSTEM may open the pipe).
	if h, err := windows.CreateFile(l.name16, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
		windows.CloseHandle(h)
	}
	return nil
}
