// SPDX-License-Identifier: GPL-3.0-or-later

// Package auth holds the authenticated peer of a request and per-device permissions (PROTOCOL 19).
package auth

import "context"

// Permission names (PROTOCOL 19.5).
const (
	PermPower         = "power"
	PermMedia         = "media"
	PermRing          = "ring"
	PermWake          = "wake"
	PermNotify        = "notify"
	PermClipboard     = "clipboard"
	PermFiles         = "files"
	PermTelephony     = "telephony"
	PermLocation      = "location"
	PermScenes        = "scenes"
	PermRelay         = "relay"
	PermScreenView    = "screen_view"
	PermScreenControl = "screen_control"
	PermCommands      = "commands"     // run a saved command with its output sent back (PROTOCOL 28.1)
	PermMic           = "mic"          // a phone's microphone into this PC's virtual cable, a phone's or PC's camera as its webcam (PROTOCOL 29.1, 29.8)
	PermListen        = "listen"       // what this PC plays, on a phone (PROTOCOL 29.1)
	PermApprove       = "approve"      // answer an AI agent's request to run a tool, such as "Allow once" (PROTOCOL 19.5)
	PermHome          = "home"         // Home: smart devices, cameras and their clips (PROTOCOL 54)
	PermRunSaved      = "run_saved"    // a phone starts a command saved on this PC's Commands page (PROTOCOL 57)
	PermWork          = "heavy_work"   // a PC's speech reading and Claude prompts done on this one (PROTOCOL 61)
	PermPrompt        = "agent_prompt" // a phone writes to an AI agent's session on this PC (PROTOCOL 62)
	PermJobs          = "agent_jobs"   // a PC's AI agents start the saved commands marked for agents here (PROTOCOL 64)
)

// Decision is a permission value.
type Decision string

const (
	Allow Decision = "allow"
	Ask   Decision = "ask"
	Deny  Decision = "deny"
)

// Peer is who made the request: a paired device, or the local dashboard session (Local).
type Peer struct {
	DeviceID string
	Name     string
	Kind     string
	Local    bool
	Perms    map[string]Decision
}

// Can reports the decision for perm. The local session may do everything; unknown perms are denied.
func (p *Peer) Can(perm string) Decision {
	if p == nil {
		return Deny
	}
	if p.Local {
		return Allow
	}
	if d, ok := p.Perms[perm]; ok {
		return d
	}
	return Deny
}

type ctxKey struct{}

// WithPeer attaches p to ctx.
func WithPeer(ctx context.Context, p *Peer) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the request's peer, or nil.
func FromContext(ctx context.Context) *Peer { p, _ := ctx.Value(ctxKey{}).(*Peer); return p }

// Consent asks the user at this PC whether peer may use perm (an "ask" decision). always = remember "allow".
// The platform layer replaces it; the default denies.
var Consent = func(peerName, perm, detail string) (allow, always bool) { return false, false }
