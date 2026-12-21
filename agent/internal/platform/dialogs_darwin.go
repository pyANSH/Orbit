// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"log"
	"sync"

	"orbit/internal/auth"
	"orbit/internal/cocoa"
)

// Native alerts (NSAlert). They run modally on the main thread and bring Orbit to the front first: a menu bar
// app's alert would otherwise open behind the active app.

func init() { auth.Consent = Consent }

const consentTimeoutMs = 30_000

// Confirm asks a Yes/No question; Return answers Yes.
func Confirm(title, text string) bool {
	return alert(title, text, []string{"Yes", "No"}, "", 0, false) == 0
}

// Alert shows a message with OK.
func Alert(title, text string) { alert(title, text, []string{"OK"}, "", 0, false) }

var consent sync.Mutex

// permTextMac says what a permission lets the other device do (PROTOCOL 19.5), for the prompt.
var permTextMac = map[string]string{
	auth.PermScreenView:    "see this Mac's screen",
	auth.PermScreenControl: "control this Mac's mouse and keyboard",
	auth.PermFiles:         "send files to this Mac",
	auth.PermClipboard:     "set this Mac's clipboard",
	auth.PermPower:         "shut down, restart or sleep this Mac",
	auth.PermMedia:         "control media and volume on this Mac",
	auth.PermNotify:        "show notifications on this Mac",
	auth.PermScenes:        "run shortcuts on this Mac",
	auth.PermRelay:         "relay messages through this Mac",
	auth.PermCommands:      "run a saved command on this Mac and see its output", // PROTOCOL 28
	auth.PermApprove:       "approve a command an AI agent wants to run on this Mac",
	auth.PermRunSaved:      "run a command you saved on this Mac and see its output",             // PROTOCOL 57
	auth.PermWork:          "use this Mac for its heavy work: speech reading and Claude prompts", // PROTOCOL 61
	auth.PermJobs:          "run a saved command on this Mac for an AI agent",                    // PROTOCOL 64
	auth.PermPrompt:        "write to an AI agent on this Mac, which then works here",            // PROTOCOL 62
	auth.PermMic:           "use its microphone as a microphone on this Mac",                     // PROTOCOL 29
	auth.PermListen:        "play this Mac's sound on it",
}

// Consent asks "Allow <device> to …?" with Deny as the default button, an "Always allow this device" checkbox,
// and Deny after 30 s without an answer (PROTOCOL 19.5).
func Consent(peerName, perm, detail string) (allow, always bool) {
	consent.Lock()
	defer consent.Unlock()
	name := CleanDisplay(peerName, 48)
	if name == "" {
		name = "A device"
	}
	what := permTextMac[perm]
	if what == "" {
		what = fmt.Sprintf("use %q", perm)
	}
	text := CleanDisplay(detail, 200)
	if text != "" {
		text += "\n\n"
	}
	text += "Only allow this if you are expecting it. Orbithread denies automatically after 30 seconds."
	var checked bool
	r := alert(fmt.Sprintf("Allow “%s” to %s?", name, what), text, []string{"Deny", "Allow"}, "Always allow this device",
		consentTimeoutMs, true, &checked)
	allow = r == 1
	log.Printf("consent: %s %s", perm, map[bool]string{true: "allowed", false: "denied"}[allow])
	return allow, allow && checked
}

// alert runs an NSAlert and returns the index of the clicked button (-1: timed out). buttons[0] is the default.
// check, when not "", adds a suppression checkbox whose state goes to checked[0]. timeoutMs > 0 closes it as -1.
func alert(title, text string, buttons []string, check string, timeoutMs int64, warn bool, checked ...*bool) int {
	res := -1
	cocoa.Main(func() {
		a := cocoa.New("NSAlert")
		defer cocoa.Release(a)
		cocoa.Send(a, "setMessageText:", cocoa.String(title))
		cocoa.Send(a, "setInformativeText:", cocoa.String(text))
		if warn {
			cocoa.Send(a, "setAlertStyle:", uint64(0)) // NSAlertStyleWarning
		}
		for _, b := range buttons {
			cocoa.Send(a, "addButtonWithTitle:", cocoa.String(b))
		}
		if check != "" {
			cocoa.Send(a, "setShowsSuppressionButton:", true)
			cocoa.Send(cocoa.Send(a, "suppressionButton"), "setTitle:", cocoa.String(check))
		}
		cocoa.Send(a, "layout")
		cocoa.Send(cocoa.Send(a, "window"), "setLevel:", int64(8)) // NSModalPanelWindowLevel: above other apps' windows
		cocoa.Activate()
		done := false
		if timeoutMs > 0 {
			cocoa.After(timeoutMs, func() {
				if !done {
					cocoa.Send(cocoa.App(), "abortModal")
				}
			})
		}
		r := cocoa.Get[int64](a, "runModal")
		done = true
		if r >= 1000 && int(r-1000) < len(buttons) { // NSAlertFirstButtonReturn = 1000
			res = int(r - 1000)
		}
		if check != "" && len(checked) > 0 {
			*checked[0] = cocoa.Get[int64](cocoa.Send(a, "suppressionButton"), "state") == 1
		}
	})
	return res
}

// Ask is a two-button question with the buttons' own words (macOS only; yes is the default button).
func Ask(title, text, yes, no string) bool {
	return alert(title, text, []string{yes, no}, "", 0, false) == 0
}
