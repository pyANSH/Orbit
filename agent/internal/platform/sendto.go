// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "strings"

// Explorer "Send to" entries (PROTOCOL 27.3; sendto_windows.go): one shortcut per paired device in the user's
// SendTo folder, named "<device> (Orbithread).lnk", running `Orbit.exe send --device <id>` with the selected files.
// Orbit only ever touches links with that suffix (or SendToSuffixOld) whose arguments start with SendToArgsPrefix.
//
//	SendToDir() (string, error)                         // the user's SendTo folder (ErrUnsupported elsewhere)
//	ReadLinkArgs(lnk string) (target, args string, err error)
//	WriteSendToLink(lnk, exe, args, desc string) error  // a link to exe with args and a tooltip
//	RemoveSendToLinks() int                             // uninstall: every entry Orbit wrote, and SendToState

const (
	SendToSuffix     = " (Orbithread).lnk"
	SendToSuffixOld  = " (Orbit).lnk" // versions up to 5.1: replaced by the entries under the new name
	SendToArgsPrefix = "send --device "
	SendToState      = "sendto.json" // in DataDir: the entries written, the ones the user deleted
)

// IsSendToName: a file name Orbit gives its "Send to" entries, now or in an older version.
func IsSendToName(n string) bool {
	return strings.HasSuffix(n, SendToSuffix) || strings.HasSuffix(n, SendToSuffixOld)
}
