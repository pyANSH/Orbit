// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Profile is what works between one pair of systems, and how. Every field is read by the code it names; a zero
// field is "no" (nothing special for this pair). Fields are about the pair, not about roles: whether a device is a
// PC or a phone, paired, an accessory and so on stays at the call site (auth.IsPC, config.Device.Agent).
type Profile struct {
	Pair Pair

	// ShareMouse: moving the mouse and keyboard onto the peer (server/sharemouse.go, server/peer_pc.go).
	ShareMouse ShareMouse

	// PhoneControl: this PC controls the peer phone, through the Orbit app on it or Wireless debugging (adb)
	// (server/phonecontrol.go controlPhones: GET/PUT /api/phonecontrol, Phone screen, the shared mouse's phone).
	PhoneControl bool

	// Files: what files and folders become on their way to the peer (server/sharefiles.go, crossfs.go).
	Files Files

	// Push: reaching the peer while its app is closed (server/iospush.go).
	Push Push

	// Clipboard: what of this PC's clipboard goes to the peer, and how (server/clippair.go).
	Clipboard Clipboard
}

// Clipboard is this PC's clipboard on its way to the peer. Whether the peer may have it at all is its clipboard
// permission; these say what the pair of systems can do with it. An iPhone takes clips only while its app is open:
// that is the app's, they wait in its inbox like any phone's.
type Clipboard struct {
	// Text: copied text goes to the peer, by itself (clipboard sync) or sent on purpose (server/msg.go deliverFor,
	// for "*" too).
	Text bool
	// Images: copied images go to the peer (server/clipimages.go sendClipImage, deliverFor), up to ImageMax bytes
	// of PNG each; a bigger one is made smaller first (fitClipImage: 8 MiB for every peer).
	Images   bool
	ImageMax int64
	// Mouse: copied text goes with the shared mouse, there and back (server/sharemouse.go shareClipOut).
	Mouse bool
	// MouseFiles: copied files and folders go with the shared mouse and land on the peer's clipboard
	// (server/sharefiles.go shareFilesOut). PCs only.
	MouseFiles bool
}

// ShareMouse is the shared mouse with the peer.
type ShareMouse struct {
	// PhoneTarget: the mouse can go onto the peer as a phone tile (server/sharemouse.go shareDevices, through
	// PhoneControl's way). Another PC is a target by its role (an Orbit PC), whatever its system.
	PhoneTarget bool

	// CtrlForCommand: this PC's capture sends the Mac's Command shortcuts (copy, paste, undo, ...) as Ctrl ones on
	// the peer, since the peer isn't a Mac (server/peer_pc.go shareKeys → platform.ShareTargetKeys →
	// macshare.go shareCtrlForCmd). Only a Mac host sets it: the Windows and Linux captures send keys as they are.
	CtrlForCommand bool
	// WindowsShortcuts: this PC's capture turns the Mac's own shortcuts (the screenshot keys, the desktops) into
	// Windows' for the peer (platform.ShareTargetKeys → sharemouse_darwin.go keys.remap.windows). Mac host,
	// Windows peer only.
	WindowsShortcuts bool

	// Around: the peer PC's displays can be laid out by the person in this PC's arrangement, phones can sit at them,
	// and nothing lies on anything else there (server/sharemouse_around.go). Without it the peer keeps its own layout
	// and a phone sits at this PC's own screens only.
	Around bool
}

// Files is how files sent to the peer are named (server/crossfs.go).
type Files struct {
	// WindowsNames: characters Windows forbids in a name go as their full-width twins, and a last dot as a
	// full-width one (crossNameTo).
	WindowsNames bool
	// LinkExt is the web link file the peer's system has (".url" Windows, ".webloc" Mac); the other kind is turned
	// into it (crossLink). "": link files go as they are.
	LinkExt string
}

// Push is reaching the peer while its app is closed.
type Push struct {
	// Relay: a non-PC peer of this system that registered a push target (PUT /api/push) gets AI agents' questions
	// and calls through its push relay (pushTargets, PROTOCOL 44). Every phone but an Android one: the Android app
	// keeps its own connection.
	Relay bool
}

// fallback is the profile with a peer whose system isn't known (PeerOS Unknown). It keeps what the server did for
// any device that wasn't named: a phone that didn't say Android may be an iPhone, so it gets pushes; nothing that
// needs a known system (control, the phone tile, file names) is on. A Mac sends Command as Ctrl to it (most of the
// owner's devices aren't Macs; a phone tile that didn't say its system was taken for Android). The clipboard goes to
// it as to a PC: another PC is one by its role, whatever system it names.
func fallback(host OS) Profile {
	return Profile{
		Pair:       Pair{host, Unknown},
		ShareMouse: ShareMouse{CtrlForCommand: host == Mac},
		Push:       Push{Relay: true},
		Clipboard:  Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
	}
}
