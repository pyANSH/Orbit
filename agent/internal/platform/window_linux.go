// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The dashboard window, dialogs, the consent prompt and the screen-sharing banner on Linux.
//
// There is no WebView2 here: the dashboard opens in a Chromium-family browser's app window (--app=, no tabs or
// address bar) when one is installed, else in the default browser (xdg-open). The URL is the one-time launch link
// (PROTOCOL 19.4): its token is spent by the first page load and the loopback peer check (ipcauth_linux.go) refuses
// another user's browser, so the security model stays the one of the Windows window.
//
// Dialogs use zenity (GNOME, installed on Ubuntu desktops) or kdialog (KDE). Consent falls back to a notification
// with Allow / Deny buttons; with neither, a request is denied.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"orbit/internal/auth"
)

func init() { auth.Consent = Consent }

// appBrowsers are Chromium-family browsers whose --app= window looks like a native app window.
var appBrowsers = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable",
	"microsoft-edge", "microsoft-edge-stable", "brave-browser", "vivaldi-stable"}

// OpenWindow shows the dashboard: a browser app window, else a tab of the default browser. Non-blocking.
func OpenWindow(url string) {
	if sessionKind() == SessionNone {
		log.Printf("dashboard: no graphical session to open it in (open http://127.0.0.1 with `orbit` from the desktop)")
		return
	}
	for _, b := range appBrowsers {
		p, err := exec.LookPath(b)
		if err != nil {
			continue
		}
		cmd := exec.Command(p, "--app="+url)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err == nil {
			go cmd.Wait()
			return
		}
	}
	if err := OpenBrowser(url); err != nil {
		log.Printf("dashboard: %v", err)
	}
}

// CloseWindow: the dashboard lives in the browser; Orbit doesn't close the user's browser windows.
func CloseWindow() {}

// OpenFlyout (tray click): the dashboard, since a browser can't be a tray flyout.
func OpenFlyout(launch func() string) {
	if launch != nil {
		OpenWindow(launch())
	}
}

// ---- dialogs ---------------------------------------------------------------------------------------------------

// dialogTool is zenity or kdialog ("" = none, or no graphical session).
func dialogTool() string {
	if sessionKind() == SessionNone {
		return ""
	}
	for _, t := range []string{"zenity", "kdialog"} {
		if have(t) {
			return t
		}
	}
	return ""
}

// runDialog runs a dialog tool and returns its exit code and stdout (-1 when it couldn't run or timed out).
func runDialog(timeout time.Duration, name string, args ...string) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return -1, ""
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, strings.TrimSpace(string(out))
	case errors.As(err, &ee):
		return ee.ExitCode(), strings.TrimSpace(string(out))
	}
	log.Printf("dialog: %v", err)
	return -1, ""
}

// Confirm asks a Yes/No question.
func Confirm(title, text string) bool {
	switch dialogTool() {
	case "zenity":
		code, _ := runDialog(time.Hour, "zenity", "--question", "--no-markup", "--title="+title, "--text="+text,
			"--ok-label=Yes", "--cancel-label=No")
		return code == 0
	case "kdialog":
		code, _ := runDialog(time.Hour, "kdialog", "--title", title, "--yesno", text)
		return code == 0
	}
	log.Printf("confirm %q: no dialog tool (zenity or kdialog): answered No", title)
	return false
}

// Alert shows a message with OK (a notification when there is no dialog tool).
func Alert(title, text string) {
	switch dialogTool() {
	case "zenity":
		runDialog(time.Hour, "zenity", "--info", "--no-markup", "--title="+title, "--text="+text)
		return
	case "kdialog":
		runDialog(time.Hour, "kdialog", "--title", title, "--msgbox", text)
		return
	}
	Notify(Note{Title: title, Text: text})
}

// ---- consent ---------------------------------------------------------------------------------------------------

const consentTimeout = 30 * time.Second

var consent sync.Mutex

// permTextLinux says what a permission lets the other device do (PROTOCOL 19.5), for the prompt.
var permTextLinux = map[string]string{
	auth.PermScreenView:    "see this computer's screen",
	auth.PermScreenControl: "control this computer's mouse and keyboard",
	auth.PermFiles:         "send files to this computer",
	auth.PermClipboard:     "set this computer's clipboard",
	auth.PermPower:         "shut down, restart or sleep this computer",
	auth.PermMedia:         "control media and volume on this computer",
	auth.PermNotify:        "show notifications on this computer",
	auth.PermScenes:        "run shortcuts on this computer",
	auth.PermRelay:         "relay messages through this computer",
	auth.PermCommands:      "run a saved command on this computer and see its output",
	auth.PermApprove:       "approve a command an AI agent wants to run on this computer",
	auth.PermRunSaved:      "run a command you saved on this computer and see its output",             // PROTOCOL 57
	auth.PermWork:          "use this computer for its heavy work: speech reading and Claude prompts", // PROTOCOL 61
	auth.PermJobs:          "run a saved command on this computer for an AI agent",                    // PROTOCOL 64
	auth.PermPrompt:        "write to an AI agent on this computer, which then works here",            // PROTOCOL 62
	auth.PermMic:           "use its microphone or camera as one of this computer's",
	auth.PermListen:        "play this computer's sound on it",
}

// consentText is the prompt's question and text.
func consentText(peerName, perm, detail string) (question, text string) {
	name := CleanDisplay(peerName, 48)
	if name == "" {
		name = "A device"
	}
	what := permTextLinux[perm]
	if what == "" {
		what = fmt.Sprintf("use %q", perm)
	}
	text = CleanDisplay(detail, 200)
	if text != "" {
		text += "\n\n"
	}
	text += "Only allow this if you are expecting it. Orbithread denies automatically after 30 seconds."
	return fmt.Sprintf("Allow “%s” to %s?", name, what), text
}

// Consent asks "Allow <device> to …?" with Deny as the default, an "Always allow" choice, and Deny after 30 s
// without an answer (PROTOCOL 19.5).
func Consent(peerName, perm, detail string) (allow, always bool) {
	consent.Lock()
	defer consent.Unlock()
	q, text := consentText(peerName, perm, detail)
	switch dialogTool() {
	case "zenity":
		code, out := runDialog(consentTimeout+2*time.Second, "zenity", "--question", "--no-markup", "--title=Orbithread",
			"--text="+q+"\n\n"+text, "--ok-label=Allow", "--cancel-label=Deny", "--extra-button=Always allow",
			"--default-cancel", "--timeout=30", "--icon-name=dialog-warning")
		allow = code == 0 || out == "Always allow"
		always = out == "Always allow"
	case "kdialog":
		// kdialog has no timeout of its own (killed after 30 s); "Deny" is the default button.
		code, _ := runDialog(consentTimeout, "kdialog", "--title", "Orbithread", "--warningyesnocancel", q+"\n\n"+text,
			"--yes-label", "Deny", "--no-label", "Allow", "--cancel-label", "Always allow")
		allow, always = code == 1 || code == 2, code == 2
	default:
		allow, always = consentByNote(q, text)
	}
	log.Printf("consent: %s %s", perm, map[bool]string{true: "allowed", false: "denied"}[allow])
	return allow, allow && always
}

var consentAnswer = make(chan string, 1)

// consentByNote asks with a critical notification (Deny / Allow / Always allow), when the server shows buttons.
func consentByNote(q, text string) (allow, always bool) {
	if !notifyActions() {
		log.Printf("consent: no dialog tool and no notification buttons: denied")
		return false, false
	}
	for len(consentAnswer) > 0 {
		<-consentAnswer
	}
	id := notify(Note{Title: q, Text: text, Security: true, Long: true, Buttons: []NoteButton{
		{Label: "Deny", Args: "consent:deny"}, {Label: "Allow", Args: "consent:allow"},
		{Label: "Always allow", Args: "consent:always"}}}, 0, func() {
		select {
		case consentAnswer <- "":
		default:
		}
	})
	if id == 0 {
		return false, false
	}
	defer closeNote(id)
	select {
	case a := <-consentAnswer:
		return a == "allow" || a == "always", a == "always"
	case <-time.After(consentTimeout):
		return false, false
	}
}

// ---- screen-sharing banner ---------------------------------------------------------------------------------------

var banner struct {
	sync.Mutex
	id     uint32
	text   string
	onStop func()
	onOpen func()
}

// ShowShareBanner shows (or updates) the "Screen shared with …" notice: a resident critical notification with
// Stop (and Open Orbit) — Linux has no always-on-top banner Orbit can draw on Wayland. Closing the notification
// doesn't stop sharing; the tray tooltip keeps saying so.
func ShowShareBanner(text string, onStop, onOpen func()) {
	banner.Lock()
	defer banner.Unlock()
	banner.onStop, banner.onOpen = onStop, onOpen
	if banner.id != 0 && banner.text == text {
		return
	}
	banner.text = text
	buttons := []NoteButton{{Label: "Stop", Args: "banner:stop"}}
	if onOpen != nil {
		buttons = append(buttons, NoteButton{Label: "Open Orbithread", Args: "banner:open"})
	}
	banner.id = notify(Note{Title: CleanDisplay(text, 120), Text: "Orbithread is sharing this screen.", Security: true,
		Silent: banner.id != 0, Buttons: buttons}, banner.id, func() {
		banner.Lock()
		banner.id = 0
		banner.Unlock()
	})
}

// HideShareBanner removes the notice.
func HideShareBanner() {
	banner.Lock()
	id := banner.id
	banner.id, banner.text, banner.onStop, banner.onOpen = 0, "", nil, nil
	banner.Unlock()
	closeNote(id)
}

// bannerAction runs the banner's buttons and the consent notification's answers (notify_linux.go).
func bannerAction(key string) bool {
	switch key {
	case "banner:stop", "banner:open":
		banner.Lock()
		f := banner.onStop
		if key == "banner:open" {
			f = banner.onOpen
		}
		banner.Unlock()
		if f != nil {
			go f()
		}
		return true
	case "consent:deny", "consent:allow", "consent:always":
		select {
		case consentAnswer <- strings.TrimPrefix(key, "consent:"):
		default:
		}
		return true
	}
	return false
}
