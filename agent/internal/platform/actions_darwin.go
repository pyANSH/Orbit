// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"orbit/internal/audio"
	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// Built-in actions on macOS (PROTOCOL 4.1). Power goes through Apple events (osascript with constant scripts:
// System Events first, which macOS asks the user to allow once, then loginwindow) and pmset; nothing needs admin.

// Constant AppleScripts: never built from input.
const (
	scriptShutdown    = `tell application "System Events" to shut down`
	scriptShutdownLW  = `tell application "loginwindow" to «event aevtrsdn»`
	scriptRestart     = `tell application "System Events" to restart`
	scriptRestartLW   = `tell application "loginwindow" to «event aevtrrst»`
	scriptLogout      = `tell application "System Events" to log out`
	scriptLogoutLW    = `tell application "loginwindow" to «event aevtrlgo»`
	volumeStep        = 6
	errNoPendingPower = "no shutdown or restart is pending"
)

// osascript runs a constant script (argv are passed to its `on run argv` handler as data, never as code).
func osascript(timeout time.Duration, script string, argv ...string) (string, error) {
	return tool(timeout, "/usr/bin/osascript", append([]string{"-e", script, "--"}, argv...)...) // "--": argv never read as options
}

// appleEvent runs the first script that works (System Events, then loginwindow).
func appleEvent(scripts ...string) error {
	var errs []error
	for _, s := range scripts {
		_, err := osascript(toolWait, s)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Do runs a built-in action. delaySec (0..3600) applies to shutdown, restart and logoff (a timer; "cancel" stops it).
func Do(action string, delaySec int) error {
	delay := min(max(delaySec, 0), 3600)
	switch action {
	case model.ActShutdown:
		return delayed(delay, func() error { return appleEvent(scriptShutdown, scriptShutdownLW) })
	case model.ActRestart:
		return delayed(delay, func() error { return appleEvent(scriptRestart, scriptRestartLW) })
	case model.ActLogoff:
		return delayed(delay, func() error { return appleEvent(scriptLogout, scriptLogoutLW) })
	case model.ActCancel:
		if cancelDelayed() {
			return nil
		}
		return errors.New(errNoPendingPower)
	case model.ActSleep:
		_, err := tool(toolWait, "/usr/bin/pmset", "sleepnow")
		return err
	case model.ActHibernate:
		return ErrUnsupported
	case model.ActLock:
		return lockScreen()
	case model.ActScreenOff:
		_, err := tool(toolWait, "/usr/bin/pmset", "displaysleepnow")
		return err
	case model.ActMute:
		_, muted, err := audio.Volume()
		if err != nil {
			return err
		}
		return audio.SetMute(!muted)
	case model.ActVolumeUp, model.ActVolumeDown:
		level, _, err := audio.Volume()
		if err != nil {
			return err
		}
		if action == model.ActVolumeUp {
			return audio.SetVolume(min(level+volumeStep, 100))
		}
		return audio.SetVolume(max(level-volumeStep, 0))
	case model.ActPlayPause:
		return MediaControl(model.MediaPlayPause, 0)
	case model.ActNext:
		return MediaControl(model.MediaNext, 0)
	case model.ActPrevious:
		return MediaControl(model.MediaPrevious, 0)
	case model.ActPauseMedia:
		return MediaControl(model.MediaPause, 0)
	case model.ActRing:
		return startRing()
	case model.ActRingStop:
		stopRing()
		return nil
	}
	return ErrUnsupported
}

var pending struct {
	sync.Mutex
	t *time.Timer
}

// delayed runs f now, or after sec seconds (replacing any earlier delayed action).
func delayed(sec int, f func() error) error {
	if sec <= 0 {
		return f()
	}
	pending.Lock()
	defer pending.Unlock()
	if pending.t != nil {
		pending.t.Stop()
	}
	pending.t = time.AfterFunc(time.Duration(sec)*time.Second, func() {
		if err := f(); err != nil {
			log.Printf("delayed action: %v", err)
		}
	})
	return nil
}

func cancelDelayed() bool {
	pending.Lock()
	defer pending.Unlock()
	stopped := pending.t != nil && pending.t.Stop()
	pending.t = nil
	return stopped
}

// ---- lock ----------------------------------------------------------------------------------------------

var lockFns struct {
	once       sync.Once
	axTrusted  func() bool        // ApplicationServices
	axAsk      func(opts ID) bool // AXIsProcessTrustedWithOptions: shows the system prompt
	asked      bool               // the Accessibility prompt was shown in this run
	keyEvent   func(source uintptr, key uint16, down bool) uintptr
	setFlags   func(event uintptr, flags uint64)
	postEvent  func(tap uint32, event uintptr)
	cfRelease  func(obj uintptr)
	haveEvents bool
}

func loadLockFns() {
	lockFns.once.Do(func() {
		if !cocoa.Func(&lockFns.axTrusted, "ApplicationServices", "AXIsProcessTrusted") {
			lockFns.axTrusted = nil
		}
		if !cocoa.Func(&lockFns.axAsk, "ApplicationServices", "AXIsProcessTrustedWithOptions") {
			lockFns.axAsk = nil
		}
		lockFns.haveEvents = cocoa.Func(&lockFns.keyEvent, "CoreGraphics", "CGEventCreateKeyboardEvent") &&
			cocoa.Func(&lockFns.setFlags, "CoreGraphics", "CGEventSetFlags") &&
			cocoa.Func(&lockFns.postEvent, "CoreGraphics", "CGEventPost") &&
			cocoa.Func(&lockFns.cfRelease, "CoreFoundation", "CFRelease")
	})
}

// lockScreen posts the system Lock Screen shortcut with public APIs. Display sleep alone
// can leave the session unlocked until the user's password grace period expires.
func lockScreen() error {
	loadLockFns()
	if lockFns.axTrusted == nil || !lockFns.haveEvents {
		return ErrUnsupported
	}
	if !lockFns.axTrusted() {
		return errors.New("To lock this Mac, allow Orbithread in System Settings → Privacy & Security → Accessibility")
	}
	const keyQ, cmd, ctrl, hidTap = 12, 0x100000, 0x40000, 0 // kVK_ANSI_Q, kCGEventFlagMask{Command,Control}, kCGHIDEventTap
	for _, down := range []bool{true, false} {
		ev := lockFns.keyEvent(0, keyQ, down)
		if ev == 0 {
			return errors.New("Could not create the Lock Screen shortcut")
		}
		lockFns.setFlags(ev, cmd|ctrl)
		lockFns.postEvent(hidTap, ev)
		lockFns.cfRelease(ev)
	}
	return nil
}

// askAccessibility shows macOS's "Orbit would like to control this computer using accessibility features" prompt
// (once per run): granting it makes Lock exact.
func askAccessibility() {
	if lockFns.axAsk == nil || lockFns.asked {
		return
	}
	lockFns.asked = true
	key := cocoa.StringConst("ApplicationServices", "kAXTrustedCheckOptionPrompt")
	if key == 0 {
		return
	}
	cocoa.Pool(func() {
		yes := cocoa.Send(cocoa.Class("NSNumber"), "numberWithBool:", true)
		lockFns.axAsk(cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObject:forKey:", yes, key))
	})
}

// ---- ring ----------------------------------------------------------------------------------------------

const (
	ringFor    = 30 * time.Second
	ringVolume = 80 // at least this loud while ringing; the old volume and mute come back afterwards
)

// ringStopArgs is the ring notification's Stop button; the notification layer calls stopRing for it (Windows: the
// toast's "ring_stop" argument).
const ringStopArgs = ToastPrefix + "ring_stop"

var ringSounds = []string{"/System/Library/Sounds/Sosumi.aiff", "/System/Library/Sounds/Glass.aiff",
	"/System/Library/Sounds/Ping.aiff"}

var ringing struct {
	sync.Mutex
	t       *time.Timer
	cancel  context.CancelFunc
	restore func()
}

// startRing loops a system sound with afplay for 30 s (or until stopRing) at a raised volume and shows a
// notification with a Stop button (ringStopArgs).
func startRing() error {
	sound := ""
	for _, s := range ringSounds {
		if isFile(s) {
			sound = s
			break
		}
	}
	if sound == "" {
		return errors.New("no system sound found in /System/Library/Sounds")
	}
	ringing.Lock()
	if ringing.t != nil {
		ringing.t.Reset(ringFor) // already ringing: ring longer
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), ringFor+5*time.Second)
		ringing.cancel, ringing.restore = cancel, raiseVolume()
		ringing.t = time.AfterFunc(ringFor, stopRing)
		go loopSound(ctx, sound)
	}
	ringing.Unlock()
	Notify(Note{Title: Hostname() + " is ringing", Text: "Someone is looking for this Mac.", Ring: true,
		Buttons: []NoteButton{{Label: "Stop", Args: ringStopArgs}}})
	return nil
}

// loopSound plays sound again and again until ctx ends.
func loopSound(ctx context.Context, sound string) {
	for ctx.Err() == nil {
		start := time.Now()
		if err := exec.CommandContext(ctx, "/usr/bin/afplay", sound).Run(); err != nil && ctx.Err() == nil {
			log.Printf("ring: afplay: %v", err)
			if time.Since(start) < 200*time.Millisecond {
				return // fails at once: don't spin
			}
		}
	}
}

// raiseVolume unmutes and turns the output up to ringVolume; the returned func puts both back.
func raiseVolume() func() {
	level, muted, err := audio.Volume()
	if err != nil {
		log.Printf("ring: volume: %v", err)
		return func() {}
	}
	if muted {
		audio.SetMute(false)
	}
	if level < ringVolume {
		audio.SetVolume(ringVolume)
	}
	return func() {
		if level < ringVolume {
			audio.SetVolume(level)
		}
		if muted {
			audio.SetMute(true)
		}
	}
}

func stopRing() {
	ringing.Lock()
	defer ringing.Unlock()
	if ringing.t == nil {
		return
	}
	ringing.t.Stop()
	ringing.cancel()
	ringing.restore()
	ringing.t, ringing.cancel, ringing.restore = nil, nil, nil
}

// ---- processes -----------------------------------------------------------------------------------------

// RunDetached starts a program in its own process group (custom commands, the installed Orbit after an update).
// Only real programs (Mach-O executables) are started directly; apps (.app), documents, folders, URLs and scripts
// go to `open`, so they run exactly as a double-click in Finder would — a script interpreter is never started
// invisibly (a script opens in Terminal or its editor, whatever Finder does with it).
func RunDetached(path string, args []string) error {
	target := path
	if !strings.Contains(path, "/") && !strings.Contains(path, "://") {
		if p, err := exec.LookPath(path); err == nil {
			target = p
		}
	}
	if !strings.Contains(path, "://") && isMachO(target) {
		cmd := exec.Command(target, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if filepath.IsAbs(target) {
			cmd.Dir = filepath.Dir(target)
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait() // reap it when it exits
		return nil
	}
	return openWith(path, args)
}

// isMachO: path is a regular file starting with a Mach-O (thin or universal) magic number.
func isMachO(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	var magic [4]byte
	if _, err := f.Read(magic[:]); err != nil {
		return false
	}
	for _, m := range [][]byte{{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf}, {0xce, 0xfa, 0xed, 0xfe},
		{0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe}} {
		if bytes.Equal(magic[:], m) {
			return true
		}
	}
	return false
}

// openWith hands target (a file, folder, app or URL) to LaunchServices with /usr/bin/open; args go to the app
// after --args. A target starting with "-" would read as an option: refused.
func openWith(target string, args []string) error {
	if target == "" || strings.HasPrefix(target, "-") {
		return fmt.Errorf("refusing to open %q", target)
	}
	argv := []string{target}
	if len(args) > 0 {
		argv = append(append(argv, "--args"), args...)
	}
	_, err := tool(toolWait, "/usr/bin/open", argv...)
	return err
}

// HiddenCommand returns a command for system tools whose output Orbit reads (tailscale). Script interpreters
// (sh, zsh, osascript, python, …) are refused: Orbit never runs hidden scripts.
func HiddenCommand(name string, args ...string) *exec.Cmd {
	return HiddenCommandContext(context.Background(), name, args...)
}

// HiddenCommandContext is HiddenCommand killed when ctx ends (adb, PROTOCOL 24).
func HiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if scriptInterpreter(name) {
		cmd.Err = fmt.Errorf("refusing to run %s without a window", filepath.Base(name))
		return cmd
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// OpenBrowser opens an http(s) (or other scheme) URL in the default handler.
func OpenBrowser(url string) error {
	if !strings.Contains(url, ":") {
		return fmt.Errorf("not a URL: %q", url)
	}
	return openWith(url, nil)
}

// OpenPath opens a file or folder like a double-click in Finder.
func OpenPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return openWith(abs, nil)
}
