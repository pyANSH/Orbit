// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// OSPerms reports the macOS privacy permissions Orbit uses: Accessibility (exact Lock, controlling this Mac from
// another device, Dictation's shortcuts and typing), Screen Recording (viewing this Mac's screen, screenshots), Notifications, Automation of System
// Events (shut down, restart, log out), Bluetooth (the link to your phone, the accessories list), Microphone (voice
// commands, meetings, a remote mic), Full Disk Access (reading Focus, dnd_darwin.go) and, from macOS 15, Local
// Network (which macOS doesn't let Orbit read). Checking never shows a prompt. A permission the running macOS doesn't have
// (Screen Recording before 10.15) counts as granted.
func OSPerms() []OSPerm {
	loadLockFns()
	ax := OSPerm{ID: "accessibility", Label: "Accessibility", Why: "Lock this Mac exactly, control it from your other devices, and dictate into any app",
		Granted: lockFns.axTrusted == nil || lockFns.axTrusted()}
	if !ax.Granted && lockFns.asked {
		ax.Why = reopenHint
	}
	out := []OSPerm{ax}
	if loadCG() == nil {
		sc := OSPerm{ID: "screen", Label: "Screen & System Audio Recording",
			Why: "View this Mac’s screen, take screenshots, play its sound on your phone and hear meetings", Granted: cg.preflight == nil || cg.preflight()}
		captureAsk.Lock()
		asked := captureAsk.asked
		captureAsk.Unlock()
		if !sc.Granted && asked {
			sc.Why = reopenHint
		}
		out = append(out, sc)
	}
	if st, ok := notificationPerm(); ok {
		out = append(out, osPerm("notifications", "Notifications", "Calls, alerts and messages from your devices pop up here", st, false))
	}
	out = append(out,
		osPerm("automation", "Automation: System Events", "Shut down, restart or log out this Mac from your other devices", automationPerm(), true),
		osPerm("bluetooth", "Bluetooth", "Reach your phone over Bluetooth and show which accessories are connected", bluetoothPerm(), true),
		osPerm("mic", "Microphone", "Hear voice commands and meetings, and use this Mac’s mic as a remote mic", micPerm(), true),
		osPerm("fulldisk", "Full Disk Access", "See this Mac’s Focus (Do Not Disturb) so your other devices follow it. In System Settings add Orbithread with +", fullDiskAccess(), true))
	if localNetworkRow() {
		out = append(out, osPerm("localnet", "Local Network", "Reach your phone over your home Wi-Fi and wake devices there. macOS doesn’t let Orbithread check this one", permUnknown, true))
	}
	return out
}

// reopenHint replaces a permission's line once Orbit has asked for it: macOS keeps answering "not allowed" to the
// running Orbit after the switch is turned on (seen on macOS 27 for Accessibility), so Check again can't see it.
const reopenHint = "Turned Orbithread on in System Settings? Quit and reopen Orbithread: macOS applies it at the next start"

// osPermPane is the System Settings → Privacy & Security pane of each permission.
var osPermPane = map[string]string{
	"accessibility": "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
	"screen":        "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
	"notifications": paneNotifications,
	"automation":    paneAutomation,
	"bluetooth":     paneBluetooth,
	"mic":           "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone",
	"localnet":      paneLocalNetwork,
	"fulldisk":      "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles",
}

// OpenOSPerm opens the System Settings pane where id is turned on. While the permission is missing it first asks
// macOS for it (AXIsProcessTrustedWithOptions with the prompt, CGRequestScreenCaptureAccess): that puts this exact
// build of Orbit in the pane's list. Without it the list only has whatever an older build left there (ad-hoc
// grants are tied to one binary), and turning that row on changes nothing. Full Disk Access has no prompt: the pane
// opens and Orbit is added there with +. Notifications, Automation, Bluetooth and
// Microphone that were never asked show macOS's own prompt instead of the pane (the pane can't turn on what was
// never asked).
func OpenOSPerm(id string) error {
	u, ok := osPermPane[id]
	if !ok {
		return ErrUnsupported
	}
	switch id {
	case "accessibility":
		loadLockFns()
		if lockFns.axTrusted != nil && !lockFns.axTrusted() {
			lockFns.asked = false // the user asked: register again even if a Lock already prompted this run
			askAccessibility()
		}
	case "screen":
		if loadCG() == nil && cg.preflight != nil && !cg.preflight() {
			captureAsk.Lock()
			captureAsk.asked = true
			captureAsk.Unlock()
			cg.request()
		}
	case "notifications":
		if st, ok := notificationPerm(); ok && st == permNotAsked {
			askNotifications()
			return nil
		}
	case "automation":
		// unknown too: System Events isn't running, so only asking tells (and starts it)
		if st := automationPerm(); st == permNotAsked || st == permUnknown {
			askAutomation()
			return nil
		}
	case "bluetooth":
		if bluetoothPerm() == permNotAsked {
			askBluetooth()
			return nil
		}
	case "mic":
		if micPerm() == permNotAsked {
			askMic()
			return nil
		}
	}
	return OpenBrowser(u)
}
