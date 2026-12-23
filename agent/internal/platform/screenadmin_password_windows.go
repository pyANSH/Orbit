// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The admin password for screen sharing's admin mode (PROTOCOL 48.4). The elevated `screen-admin install` asks for it
// in its own console window (a window of an elevated process: programs running as the user can't read it or type
// into it) and stores only its PBKDF2 key, in %ProgramFiles%\Orbit Screen Helper\password, which only SYSTEM and
// administrators can read (a folder under Program Files: a user's program can't create it first and own it). A
// marker file next to the helper's copy, readable by everyone, tells the normal Orbit that a password is set; the
// helper itself only trusts the record.

const (
	// The password folder and its files: owned by Administrators; SYSTEM and Administrators full, nobody else;
	// inheritance from Program Files off.
	screenAdminSecretSD = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	screenAdminMarker   = "password-set"
	passwordWait        = 10 * time.Minute // typing the password twice, with time to think of one
)

var (
	procAllocConsole     = kernel32.NewProc("AllocConsole")
	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	procSetConsoleTitleW = kernel32.NewProc("SetConsoleTitleW")
	procNormalizeString  = windows.NewLazySystemDLL("normaliz.dll").NewProc("NormalizeString")
)

// ScreenAdminPasswordDir is the folder of the admin password's record and try count.
func ScreenAdminPasswordDir() (string, error) {
	dir, err := screenAdminDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "password"), nil
}

// ScreenAdminHasPassword reports whether an admin password was set (the marker the elevated step leaves).
func ScreenAdminHasPassword() bool {
	dir, err := screenAdminDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, screenAdminMarker))
	return err == nil
}

// SetScreenAdminPassword sets or changes the admin password through Windows' UAC prompt on this PC. It runs the
// whole setup again (so the helper's copy is this Orbit's), which then asks for the password in its own window.
// ErrScreenAdminNoPassword: that window was closed without a password.
func SetScreenAdminPassword() error {
	had := ScreenAdminHasPassword()
	before := time.Now()
	if err := InstallScreenAdmin(); err != nil {
		return err
	}
	if !ScreenAdminHasPassword() {
		return ErrScreenAdminNoPassword
	}
	if had && !markerSince(before) {
		return ErrScreenAdminNoPassword // the old one stays
	}
	return nil
}

func markerSince(t time.Time) bool {
	dir, err := screenAdminDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, screenAdminMarker))
	return err == nil && !st.ModTime().Before(t.Add(-2*time.Second))
}

func secretSD() (owner *windows.SID, dacl *windows.ACL, err error) {
	sd, err := windows.SecurityDescriptorFromString(screenAdminSecretSD)
	if err != nil {
		return nil, nil, err
	}
	if owner, _, err = sd.Owner(); err != nil {
		return nil, nil, err
	}
	if dacl, _, err = sd.DACL(); err != nil {
		return nil, nil, err
	}
	return owner, dacl, nil
}

func secure(path string) error {
	owner, dacl, err := secretSD()
	if err != nil {
		return err
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
	if err != nil {
		return fmt.Errorf("access of %s: %w", path, err)
	}
	return nil
}

// ScreenAdminPrepPasswordDir (elevated) creates the password folder, or takes back one that exists, with access for
// SYSTEM and administrators only.
func ScreenAdminPrepPasswordDir() (string, error) {
	if !elevated() {
		return "", errors.New("needs to run elevated")
	}
	dir, err := ScreenAdminPasswordDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := secure(dir); err != nil {
		return "", err
	}
	return dir, ScreenAdminSecureFiles(dir)
}

// ScreenAdminSecureFiles (elevated) gives every file in the password folder the folder's access.
func ScreenAdminSecureFiles(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := secure(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// ScreenAdminMarkPassword (elevated) leaves the marker that a password is set, next to the helper's copy (readable by
// the user, changeable by administrators only).
func ScreenAdminMarkPassword() error {
	dir, err := screenAdminDir()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, screenAdminMarker), []byte("The admin password for Orbithread's admin mode is set.\r\n"), 0o644)
}

// ScreenAdminAskPassword (elevated) asks for a new admin password twice in a console window of this elevated
// process, without showing it. check says what's wrong with one ("" = fine). The answer is in Unicode NFC. An empty
// answer, or three failed attempts: ErrScreenAdminNoPassword.
func ScreenAdminAskPassword(check func(string) string) (string, error) {
	procAllocConsole.Call() // Orbit is a GUI program: a console of its own (fails harmlessly when it has one)
	if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd != 0 {
		// Started hidden by the UAC launch, and Windows answers a process's first ShowWindow with the way it was
		// launched (hidden), whatever was asked: so ask twice, then check.
		const swShowNormal, swRestore = 1, 9
		procShowWindow.Call(hwnd, swShowNormal)
		procShowWindow.Call(hwnd, swRestore)
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return "", errors.New("the password window could not be shown")
		}
		procSetForegroundWindow.Call(hwnd)
	}
	procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(wstr("Orbithread: admin password"))))
	in, err := openConsole("CONIN$")
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(in)
	out, err := openConsole("CONOUT$")
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(out)
	var mode uint32
	if err := windows.GetConsoleMode(in, &mode); err != nil {
		return "", err
	}
	defer windows.SetConsoleMode(in, mode)
	if err := windows.SetConsoleMode(in, (mode|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT)&^windows.ENABLE_ECHO_INPUT); err != nil {
		return "", err
	}
	say := func(s string) {
		u := utf16.Encode([]rune(s))
		if len(u) > 0 {
			var n uint32
			windows.WriteConsole(out, &u[0], uint32(len(u)), &n, nil)
		}
	}
	say("Orbithread: admin password for screen sharing\r\n\r\n" +
		"Phones that view this PC's screen ask for this password each time they turn on Admin mode.\r\n" +
		"Use at least 8 characters. A longer phrase of several words is safer.\r\n" +
		"It is not shown while you type. Press Enter on an empty line to cancel.\r\n\r\n")
	for range 3 {
		say("New admin password: ")
		pw, err := readConsoleLine(in)
		say("\r\n")
		if err != nil {
			return "", err
		}
		if pw == "" {
			return "", ErrScreenAdminNoPassword
		}
		if pw, err = nfc(pw); err != nil {
			return "", err
		}
		if msg := check(pw); msg != "" {
			say(msg + "\r\n\r\n")
			continue
		}
		say("Type it again: ")
		again, err := readConsoleLine(in)
		say("\r\n")
		if err != nil {
			return "", err
		}
		if again, err = nfc(again); err != nil {
			return "", err
		}
		if again != pw {
			say("The two passwords are different. Try again.\r\n\r\n")
			continue
		}
		say("\r\nSaving it. This window closes by itself.\r\n")
		return pw, nil
	}
	say("\r\nNo password was set. This window closes in a few seconds.\r\n")
	time.Sleep(3 * time.Second)
	return "", ErrScreenAdminNoPassword
}

func openConsole(name string) (windows.Handle, error) {
	return windows.CreateFile(wstr(name), windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// readConsoleLine reads one line (without its end) from the console.
func readConsoleLine(in windows.Handle) (string, error) {
	var line []uint16
	buf := make([]uint16, 256)
	for len(line) < 4096 {
		var n uint32
		if err := windows.ReadConsole(in, &buf[0], uint32(len(buf)), &n, nil); err != nil {
			return "", err
		}
		if n == 0 {
			return "", ErrScreenAdminNoPassword // the console was closed
		}
		line = append(line, buf[:n]...)
		if l := len(line); l > 0 && line[l-1] == '\n' {
			line = line[:l-1]
			if l := len(line); l > 0 && line[l-1] == '\r' {
				line = line[:l-1]
			}
			return string(utf16.Decode(line)), nil
		}
	}
	return "", errors.New("the password is too long")
}

// nfc is s in Unicode normalization form C (what the phone uses too), through Windows' NormalizeString.
func nfc(s string) (string, error) {
	if s == "" {
		return s, nil
	}
	const normalizationC = 1
	src := utf16.Encode([]rune(s))
	dst := make([]uint16, 3*len(src)+16)
	n, _, err := procNormalizeString.Call(normalizationC, uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)),
		uintptr(unsafe.Pointer(&dst[0])), uintptr(len(dst)))
	if int32(n) <= 0 {
		return "", fmt.Errorf("NormalizeString: %v", err)
	}
	return string(utf16.Decode(dst[:n])), nil
}
