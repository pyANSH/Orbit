// SPDX-License-Identifier: GPL-3.0-or-later

package screenhelper

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"log"
	"os"
	"sync"
	"time"

	"orbit/internal/platform"
)

// idleExit: the helper exits after this long without a connection (the normal Orbit starts it again on demand).
const idleExit = 2 * time.Minute

// Main runs `Orbit.exe screen-admin <command>` (PROTOCOL 48.4):
//
//	install --user SID --client PATH   (elevated, from the UAC prompt) copy Orbit to Program Files, register the task,
//	                                   then ask for the admin password in this elevated console and store it
//	uninstall                          (elevated) remove the task, the copy and the admin password
//	serve --client PATH                (the task, as SYSTEM in session 0) start `session` on the user's desktop
//	session --client PATH              (SYSTEM on the user's desktop) answer the normal Orbit's pipe until idle
func Main(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: Orbit.exe screen-admin install|uninstall|serve|session")
		return 2
	}
	fs := flag.NewFlagSet("screen-admin "+args[0], flag.ContinueOnError)
	user := fs.String("user", "", "the user allowed to start the helper (SID)")
	client := fs.String("client", "", "the Orbit.exe allowed to connect")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	closeLog := platform.ScreenAdminLog()
	defer closeLog()
	var err error
	switch args[0] {
	case "install":
		if err = platform.ScreenAdminInstallTask(*user, *client); err == nil {
			if err = askPassword(*user); errors.Is(err, platform.ErrScreenAdminNoPassword) {
				log.Printf("screen-admin install: no new admin password")
				err = nil // set up; the normal Orbit sees whether a password is set
			}
		}
	case "uninstall":
		err = platform.ScreenAdminRemoveTask()
	case "serve":
		err = platform.ScreenAdminLaunch(*client)
	case "session":
		err = runSession(*client)
	default:
		fmt.Fprintf(os.Stderr, "unknown screen-admin command %q\n", args[0])
		return 2
	}
	if err != nil {
		log.Printf("screen-admin %s: %v", args[0], err)
		if errors.Is(err, platform.ErrScreenAdminUnsupported) {
			return 3
		}
		return 1
	}
	return 0
}

// askPassword (elevated, after the task was set up) asks for a new admin password in an elevated console window
// (programs running as the user can't read or type into it) and stores its key where only SYSTEM and administrators
// can read it. Closing the prompt keeps the password there was (if any): ErrScreenAdminNoPassword.
func askPassword(user string) error {
	if user == "" {
		return errors.New("--user is required")
	}
	// Reading the console can't be interrupted, so a prompt nobody answers ends the process: the task is set up
	// already, and the normal Orbit sees that no (new) password was set.
	limit := time.AfterFunc(platform.ScreenAdminPromptLimit, func() {
		log.Printf("screen-admin install: no admin password typed in %s", platform.ScreenAdminPromptLimit)
		os.Exit(0)
	})
	pw, err := platform.ScreenAdminAskPassword(CheckPassword)
	limit.Stop()
	if err != nil {
		return err
	}
	rec, err := NewPasswordRecord(pw, user)
	if err != nil {
		return err
	}
	dir, err := platform.ScreenAdminPrepPasswordDir()
	if err != nil {
		return fmt.Errorf("the admin password's folder: %w", err)
	}
	if err := (DirStore{Dir: dir}).WriteRecord(rec); err != nil {
		return fmt.Errorf("storing the admin password: %w", err)
	}
	if err := platform.ScreenAdminSecureFiles(dir); err != nil {
		return err
	}
	if err := platform.ScreenAdminMarkPassword(); err != nil {
		return err
	}
	log.Printf("screen helper: admin password set for %s", user)
	return nil
}

// runSession answers connections until none came for idleExit.
func runSession(client string) error {
	l, err := platform.ScreenAdminListen(client)
	if err != nil {
		return err
	}
	defer l.Close()
	dir, err := platform.ScreenAdminPasswordDir()
	if err != nil {
		return err
	}
	gate := &Gate{Store: DirStore{Dir: dir}, User: l.User()}
	log.Printf("screen helper: ready (process %d)", os.Getpid())
	var mu sync.Mutex
	active := 0
	idle := time.AfterFunc(idleExit, func() {
		mu.Lock()
		defer mu.Unlock()
		if active == 0 {
			log.Printf("screen helper: idle, exiting")
			l.Close()
		}
	})
	for {
		conn, err := l.Accept()
		if err != nil {
			if errors.Is(err, platform.ErrScreenAdminClosed) {
				return nil
			}
			log.Printf("screen helper: %v", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		mu.Lock()
		active++
		idle.Stop()
		mu.Unlock()
		go func(c io.ReadWriteCloser) {
			if err := Serve(c, DesktopBackend{}, gate); err != nil {
				log.Printf("screen helper: connection: %v", err)
			}
			c.Close()
			mu.Lock()
			if active--; active == 0 {
				idle.Reset(idleExit)
			}
			mu.Unlock()
		}(conn)
	}
}

// DesktopBackend captures and injects through the platform on the current input desktop: the normal one, or the
// secure desktop of a UAC prompt or the sign-in screen (the helper's thread follows it).
type DesktopBackend struct{}

func (DesktopBackend) Monitors() ([]platform.Monitor, error) { return platform.Monitors() }

func (DesktopBackend) Open(m platform.Monitor, scale float64) (platform.Grabber, error) {
	platform.FollowInputDesktop()
	g, err := platform.OpenScreen(m, scale)
	if err != nil {
		return nil, err
	}
	return &followGrabber{g: g, m: m, scale: scale}, nil
}

func (DesktopBackend) Input(m platform.Monitor, evs []platform.InputEvent) error {
	platform.FollowInputDesktop()
	return platform.SendInputEvents(m, evs)
}

func (DesktopBackend) ShareInput(m platform.Monitor, evs []platform.InputEvent) error {
	platform.FollowInputDesktop()
	return platform.ShareInputEvents(m, evs)
}

// followGrabber re-opens the capture on the new desktop when the input desktop changed (a UAC prompt came up or
// went away).
type followGrabber struct {
	g     platform.Grabber
	m     platform.Monitor
	scale float64
	hide  bool
}

func (f *followGrabber) HideCursor(hide bool) {
	f.hide = hide
	if h, ok := f.g.(platform.CursorHider); ok {
		h.HideCursor(hide)
	}
}

func (f *followGrabber) reopen() error {
	if f.g != nil {
		f.g.Close()
		f.g = nil
	}
	platform.FollowInputDesktop()
	g, err := platform.OpenScreen(f.m, f.scale)
	if err != nil {
		return err
	}
	f.g = g
	f.HideCursor(f.hide)
	return nil
}

func (f *followGrabber) GrabRaw() (platform.Frame, error) {
	if f.g == nil || platform.InputDesktopChanged() {
		if err := f.reopen(); err != nil {
			return platform.Frame{}, err
		}
	}
	fr, err := grab(f.g)
	if err != nil && platform.InputDesktopChanged() { // switched mid-grab: once more on the new desktop
		if err := f.reopen(); err != nil {
			return platform.Frame{}, err
		}
		fr, err = grab(f.g)
	}
	return fr, err
}

func (f *followGrabber) Grab() (*image.RGBA, error) {
	if f.g == nil || platform.InputDesktopChanged() {
		if err := f.reopen(); err != nil {
			return nil, err
		}
	}
	return f.g.Grab()
}

func (f *followGrabber) Close() {
	if f.g != nil {
		f.g.Close()
		f.g = nil
	}
}
