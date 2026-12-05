// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// OSPerms reports the macOS privacy permissions Orbit uses: Accessibility (exact Lock, controlling this Mac from
// another device) and Screen Recording (viewing this Mac's screen, screenshots). Checking never shows a prompt.
// A permission the running macOS doesn't have (Screen Recording before 10.15) counts as granted.
func OSPerms() []OSPerm {
	loadLockFns()
	ax := OSPerm{ID: "accessibility", Label: "Accessibility", Why: "Lock this Mac exactly and control it from your other devices",
		Granted: lockFns.axTrusted == nil || lockFns.axTrusted()}
	if !ax.Granted && lockFns.asked {
		ax.Why = reopenHint
	}
	out := []OSPerm{ax}
	if loadCG() == nil {
		sc := OSPerm{ID: "screen", Label: "Screen & System Audio Recording",
			Why: "View this Mac’s screen and take screenshots from your other devices", Granted: cg.preflight == nil || cg.preflight()}
		captureAsk.Lock()
		asked := captureAsk.asked
		captureAsk.Unlock()
		if !sc.Granted && asked {
			sc.Why = reopenHint
		}
		out = append(out, sc)
	}
	return out
}

// reopenHint replaces a permission's line once Orbit has asked for it: macOS keeps answering "not allowed" to the
// running Orbit after the switch is turned on (seen on macOS 27 for Accessibility), so Check again can't see it.
const reopenHint = "Turned Orbit on in System Settings? Quit and reopen Orbit: macOS applies it at the next start"

// osPermPane is the System Settings → Privacy & Security pane of each permission.
var osPermPane = map[string]string{
	"accessibility": "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
	"screen":        "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
}

// OpenOSPerm opens the System Settings pane where id is turned on. While the permission is missing it first asks
// macOS for it (AXIsProcessTrustedWithOptions with the prompt, CGRequestScreenCaptureAccess): that puts this exact
// build of Orbit in the pane's list. Without it the list only has whatever an older build left there (ad-hoc
// grants are tied to one binary), and turning that row on changes nothing.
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
	}
	return OpenBrowser(u)
}
