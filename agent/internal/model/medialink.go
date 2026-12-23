// SPDX-License-Identifier: GPL-3.0-or-later

package model

// MsgMediaLink asks one phone to start, stop or change a phone ↔ PC media link (PROTOCOL 29.4); body
// MediaLinkBody. It expires from the inbox after 2 min, like ring.
const MsgMediaLink = "media_link"

// Media link kinds (PROTOCOL 29.1).
const (
	LinkMic      = "mic"      // the phone's microphone → this PC's virtual cable
	LinkListen   = "listen"   // this PC's sound → the phone
	LinkSpeakers = "speakers" // the phone's sound → this PC's speakers
	LinkCamera   = "camera"   // the phone's camera → a viewer in this PC's dashboard
)

// LinkKinds lists every media link kind in display order.
var LinkKinds = []string{LinkMic, LinkListen, LinkSpeakers, LinkCamera}

// MediaLinkBody is the body of a media_link message.
type MediaLinkBody struct {
	Kind   string `json:"kind"`
	Op     string `json:"op"` // start | stop | switch | torch
	Ticket string `json:"ticket,omitempty"`
	Low    bool   `json:"low,omitempty"`
	Facing string `json:"facing,omitempty"` // front | back
	On     *bool  `json:"on,omitempty"`     // torch
	Webcam bool   `json:"webcam,omitempty"` // camera start: the PC uses it as its webcam, not (only) its dashboard
}
