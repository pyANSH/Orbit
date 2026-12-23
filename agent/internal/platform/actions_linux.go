// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Built-in actions on Linux (PROTOCOL 4.1). Power and sign-out go through systemd-logind (and the desktop's own
// session manager for a clean sign-out), lock through logind's session Lock (the desktop's screen locker answers it)
// with the desktop's ScreenSaver interface as fallback; nothing needs root.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/model"
)

const (
	volumeStep        = 6
	errNoPendingPower = "no shutdown or restart is pending"
)

// Do runs a built-in action. delaySec (0..3600) applies to shutdown, restart and sign out (a timer; "cancel"
// stops it).
func Do(action string, delaySec int) error {
	delay := min(max(delaySec, 0), 3600)
	switch action {
	case model.ActShutdown:
		return delayed(delay, func() error { return powerOff("PowerOff", "poweroff") })
	case model.ActRestart:
		return delayed(delay, func() error { return powerOff("Reboot", "reboot") })
	case model.ActLogoff:
		return delayed(delay, signOut)
	case model.ActCancel:
		if cancelDelayed() {
			return nil
		}
		return errors.New(errNoPendingPower)
	case model.ActSleep:
		return powerOff("Suspend", "suspend")
	case model.ActHibernate:
		if !HibernateAvailable() {
			return ErrUnsupported
		}
		return powerOff("Hibernate", "hibernate")
	case model.ActLock:
		return lockScreen()
	case model.ActScreenOff:
		return screenOff()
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

// powerOff asks logind (method), then systemctl (verb) when logind refused or isn't reachable.
func powerOff(method, verb string) error {
	err := logindPower(method)
	if err == nil {
		return nil
	}
	if _, e2 := tool(toolWait, "systemctl", "--no-ask-password", verb); e2 == nil {
		return nil
	}
	return err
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

// ---- session ---------------------------------------------------------------------------------------------------

// lockScreen: logind's Session.Lock (GNOME, KDE, Cinnamon, … lock on it), then the desktop's ScreenSaver Lock, then
// loginctl / xdg-screensaver.
func lockScreen() error {
	err := sessionCall("Lock")
	if err == nil {
		return nil
	}
	if conn, e := sessionBus(); e == nil {
		for _, s := range []struct{ dest, path, method string }{
			{"org.gnome.ScreenSaver", "/org/gnome/ScreenSaver", "org.gnome.ScreenSaver.Lock"},
			{"org.freedesktop.ScreenSaver", "/ScreenSaver", "org.freedesktop.ScreenSaver.Lock"},
			{"org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.Lock"},
		} {
			if dbusHasOwner(conn, s.dest) && dbusCall(conn, s.dest, dbusPath(s.path), s.method, nil) == nil {
				return nil
			}
		}
	}
	if _, e := tool(toolWait, "loginctl", "lock-session"); e == nil {
		return nil
	}
	if have("xdg-screensaver") {
		if _, e := tool(toolWait, "xdg-screensaver", "lock"); e == nil {
			return nil
		}
	}
	return fmt.Errorf("lock: %w", err)
}

// signOut asks the desktop's session manager to log out without a confirmation dialog (GNOME, MATE, Cinnamon:
// Logout(1); KDE: logout), else ends the logind session.
func signOut() error {
	if conn, err := sessionBus(); err == nil {
		switch {
		case dbusHasOwner(conn, "org.gnome.SessionManager"):
			if dbusCall(conn, "org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.Logout", nil, uint32(1)) == nil {
				return nil
			}
		case dbusHasOwner(conn, "org.kde.Shutdown"):
			if dbusCall(conn, "org.kde.Shutdown", "/Shutdown", "org.kde.Shutdown.logout", nil) == nil {
				return nil
			}
		case dbusHasOwner(conn, "org.kde.ksmserver"):
			if dbusCall(conn, "org.kde.ksmserver", "/KSMServer", "org.kde.KSMServerInterface.logout", nil, int32(0), int32(0), int32(0)) == nil {
				return nil
			}
		}
	}
	if err := sessionCall("Terminate"); err != nil {
		return fmt.Errorf("sign out: %w", err)
	}
	return nil
}

// screenOff turns the display off where the session allows it: X11 DPMS (xset), GNOME's screen saver (blanks, and
// GNOME powers the monitors down right after), KDE's "Turn Off Screen" global shortcut, else the freedesktop
// ScreenSaver.
func screenOff() error {
	if sessionKind() == SessionX11 && have("xset") {
		if _, err := tool(toolWait, "xset", "dpms", "force", "off"); err == nil {
			return nil
		}
	}
	conn, err := sessionBus()
	if err != nil {
		return err
	}
	if dbusHasOwner(conn, "org.gnome.ScreenSaver") &&
		dbusCall(conn, "org.gnome.ScreenSaver", "/org/gnome/ScreenSaver", "org.gnome.ScreenSaver.SetActive", nil, true) == nil {
		return nil
	}
	if dbusHasOwner(conn, "org.kde.kglobalaccel") &&
		dbusCall(conn, "org.kde.kglobalaccel", "/component/org_kde_powerdevil", "org.kde.kglobalaccel.Component.invokeShortcut",
			nil, "Turn Off Screen") == nil {
		return nil
	}
	if dbusHasOwner(conn, "org.freedesktop.ScreenSaver") &&
		dbusCall(conn, "org.freedesktop.ScreenSaver", "/ScreenSaver", "org.freedesktop.ScreenSaver.SetActive", nil, true) == nil {
		return nil
	}
	return errors.New("screen off: this desktop offers no way to turn the display off")
}

// ---- keep awake -------------------------------------------------------------------------------------------------

var awake struct {
	sync.Mutex
	inhibit *os.File // logind sleep + idle inhibitor
	cookie  uint32   // desktop idle inhibitor (org.gnome.SessionManager or org.freedesktop.ScreenSaver)
	gnome   bool
}

// SetSystemAwake is Coding mode's system-only keep awake: Windows and Mac only.
func SetSystemAwake(on bool) error { return ErrUnsupported }
func SetAwayAwake(on bool) error   { return ErrUnsupported }

// SetKeepAwake keeps the system and display on (on) or lets them sleep again (PROTOCOL 16): a logind
// "sleep:idle" inhibitor plus the desktop's idle inhibitor (GNOME and KDE blank the screen on their own timers).
func SetKeepAwake(on bool) error {
	awake.Lock()
	defer awake.Unlock()
	if !on {
		if awake.inhibit != nil {
			awake.inhibit.Close()
			awake.inhibit = nil
		}
		if awake.cookie != 0 {
			if conn, err := sessionBus(); err == nil {
				if awake.gnome {
					dbusCall(conn, "org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.Uninhibit", nil, awake.cookie)
				} else {
					dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.UnInhibit", nil, awake.cookie)
				}
			}
			awake.cookie = 0
		}
		return nil
	}
	var errs []error
	if awake.inhibit == nil {
		f, err := logindInhibit("sleep:idle", "Kept awake from Orbithread")
		if err != nil {
			errs = append(errs, err)
		} else {
			awake.inhibit = f
		}
	}
	if awake.cookie == 0 {
		if conn, err := sessionBus(); err == nil {
			const inhibitSuspend, inhibitIdle = 4, 8
			var c uint32
			switch {
			case dbusHasOwner(conn, "org.gnome.SessionManager") &&
				dbusCall(conn, "org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.Inhibit",
					[]any{&c}, "orbit", uint32(0), "Kept awake from Orbithread", uint32(inhibitSuspend|inhibitIdle)) == nil:
				awake.cookie, awake.gnome = c, true
			case dbusHasOwner(conn, "org.freedesktop.ScreenSaver") &&
				dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.Inhibit",
					[]any{&c}, "Orbithread", "Kept awake from Orbithread") == nil:
				awake.cookie, awake.gnome = c, false
			}
		}
	}
	if awake.inhibit == nil && awake.cookie == 0 {
		return keepAwakeFailed(errs)
	}
	return nil
}

// errKeepAwake is what the user sees when nothing here holds sleep off: logind refused (as under WSL) and no
// desktop session offers an inhibitor.
var errKeepAwake = errors.New("Couldn't keep this PC awake: Linux didn't allow it")

// keepAwakeFailed logs why (logind's error, a desktop without an inhibitor) and says it plainly in one sentence.
func keepAwakeFailed(errs []error) error {
	log.Printf("keep awake: neither logind nor the desktop accepted an inhibitor %v", errs)
	return errKeepAwake
}

// ---- ring ----------------------------------------------------------------------------------------------------------

const (
	ringFor    = 30 * time.Second
	ringVolume = 80 // at least this loud while ringing; the old volume and mute come back afterwards
)

// ringStopArgs is the ring notification's Stop button (notify_linux.go calls stopRing for it).
const ringStopArgs = ToastPrefix + "ring_stop"

// ringSounds are freedesktop sound theme files (sound-theme-freedesktop, installed on Ubuntu desktops).
var ringSounds = []string{
	"/usr/share/sounds/freedesktop/stereo/phone-incoming-call.oga",
	"/usr/share/sounds/freedesktop/stereo/alarm-clock-elapsed.oga",
	"/usr/share/sounds/freedesktop/stereo/complete.oga",
	"/usr/share/sounds/freedesktop/stereo/bell.oga",
}

var ringing struct {
	sync.Mutex
	t       *time.Timer
	cancel  context.CancelFunc
	restore func()
}

// startRing loops a sound for 30 s (or until stopRing) at a raised volume and shows a notification with a Stop
// button. With no sound file, Orbit's own beep (beep.go) is played.
func startRing() error {
	sound := ""
	for _, s := range ringSounds {
		if isFile(s) {
			sound = s
			break
		}
	}
	if sound == "" {
		f := filepath.Join(DataDir(), "ring.wav")
		if err := os.WriteFile(f, alertBeepWAV(), 0o600); err != nil {
			return err
		}
		sound = f
	}
	player := soundPlayer()
	if player == "" {
		return errors.New("ring: no sound player (install pipewire-bin for pw-play or pulseaudio-utils for paplay)")
	}
	ringing.Lock()
	if ringing.t != nil {
		ringing.t.Reset(ringFor) // already ringing: ring longer
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), ringFor+5*time.Second)
		ringing.cancel, ringing.restore = cancel, raiseVolume()
		ringing.t = time.AfterFunc(ringFor, stopRing)
		go loopSound(ctx, player, sound)
	}
	ringing.Unlock()
	Notify(Note{Title: Hostname() + " is ringing", Text: "Someone is looking for this computer.", Ring: true,
		Buttons: []NoteButton{{Label: "Stop", Args: ringStopArgs}}})
	return nil
}

// soundPlayer is pw-play (PipeWire), paplay (PulseAudio / pipewire-pulse) or aplay (ALSA, WAV only), "" = none.
func soundPlayer() string {
	for _, p := range []string{"pw-play", "paplay", "canberra-gtk-play"} {
		if have(p) {
			return p
		}
	}
	return ""
}

// playArgs is the command line that plays file once with player.
func playArgs(player, file string) []string {
	if player == "canberra-gtk-play" {
		return []string{"-f", file}
	}
	return []string{file}
}

// loopSound plays sound again and again until ctx ends.
func loopSound(ctx context.Context, player, sound string) {
	for ctx.Err() == nil {
		start := time.Now()
		if err := exec.CommandContext(ctx, player, playArgs(player, sound)...).Run(); err != nil && ctx.Err() == nil {
			log.Printf("ring: %s: %v", player, err)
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
	closeRingNote()
}
