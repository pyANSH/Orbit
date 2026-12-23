// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// AllPerms lists every permission in display order (PROTOCOL 19.5).
var AllPerms = []string{PermPower, PermMedia, PermRing, PermWake, PermNotify, PermClipboard, PermFiles, PermTelephony,
	PermLocation, PermScenes, PermRelay, PermScreenView, PermScreenControl, PermCommands,
	PermMic, PermListen, PermApprove, PermHome, PermRunSaved, PermWork, PermJobs, PermPrompt}

// askFirst are the permissions every trust level but "ask" still asks for by default (screen, saved commands with
// output, PROTOCOL 28; a phone's mic and listening to this PC, PROTOCOL 29); "Always allow" on the
// prompt sets them to allow without leaving the level.
func askFirst(p string) bool {
	return p == PermScreenView || p == PermScreenControl || p == PermCommands || p == PermMic ||
		p == PermListen
}

// ownPerm are the permissions no trust level touches: only the person turns them on, one by one.
func ownPerm(p string) bool { return p == PermWork || p == PermJobs || p == PermPrompt }

// KnownPerm reports whether p is a permission name.
func KnownPerm(p string) bool {
	for _, x := range AllPerms {
		if x == p {
			return true
		}
	}
	return false
}

// Valid reports whether d is allow, ask or deny.
func (d Decision) Valid() bool { return d == Allow || d == Ask || d == Deny }

// IsPC reports whether a device kind is an Orbit agent (a PC), as opposed to a phone, tablet or watch.
func IsPC(kind string) bool { return kind == "pc" || kind == "laptop" || kind == "server" }

// DefaultPerms are the permissions a newly paired device gets: phones allow everything except screen, commands,
// mic and listen (ask) and relay (deny); PCs allow everything except those, approve and home (ask). Running the
// commands saved on this PC (run_saved, PROTOCOL 57) and heavy work for a PC (heavy_work, PROTOCOL 61) and
// its agents' jobs (agent_jobs, PROTOCOL 64) are denied for both until the person allows it here.
func DefaultPerms(kind string) map[string]Decision {
	m := make(map[string]Decision, len(AllPerms))
	for _, p := range AllPerms {
		m[p] = Allow
	}
	for _, p := range AllPerms {
		if askFirst(p) {
			m[p] = Ask
		}
	}
	if IsPC(kind) {
		m[PermApprove] = Ask
		m[PermHome] = Ask
	} else {
		m[PermRelay] = Deny
	}
	m[PermRunSaved] = Deny // nobody until the person here allows them (PROTOCOL 57)
	m[PermWork] = Deny     // nor does this PC work for another one until then (PROTOCOL 61)
	m[PermJobs] = Deny     // nor run anything for its agents (PROTOCOL 64)
	m[PermPrompt] = Deny   // nor may anything write to an AI agent here (PROTOCOL 62): no trust level changes this one
	return m
}

// FillPerms completes perms with the defaults for kind (permissions added in later versions) and drops unknown
// names or values. A table where every permission asks (the "ask" trust level) gets the new ones as ask too.
func FillPerms(perms map[string]Decision, kind string) map[string]Decision {
	out := DefaultPerms(kind)
	if allAsk(perms) {
		out = TrustPerms(TrustAsk, kind)
	} else if allAllow(perms) {
		out = TrustPerms(TrustAll, kind) // an "everything" table gets the new ones as allow: no prompt appears later
	}
	for p, d := range perms {
		if KnownPerm(p) && d.Valid() {
			out[p] = d
		}
	}
	return out
}

// allAsk reports whether perms has at least one known permission and every known one is ask.
func allAsk(perms map[string]Decision) bool {
	n := 0
	for p, d := range perms {
		if !KnownPerm(p) || ownPerm(p) {
			continue
		}
		if d != Ask {
			return false
		}
		n++
	}
	return n > 0
}

// allAllow reports whether perms reads as the "everything" level: every known permission allow (relay aside, it
// is denied for phones, ownPerm ones are the person's own) and the ones no other level allows (screen control, commands, run_saved) among them.
func allAllow(perms map[string]Decision) bool {
	for p, d := range perms {
		if KnownPerm(p) && p != PermRelay && !ownPerm(p) && d != Allow {
			return false
		}
	}
	return perms[PermRunSaved] == Allow && perms[PermScreenControl] == Allow && perms[PermCommands] == Allow
}

// Trust levels (docs/V3-API.md 6): one word for a whole permission table. TrustCustom is a table that matches
// no level (edited per permission); it is shown, never set.
const (
	TrustAll     = "everything"
	TrustFull    = "full"
	TrustControl = "control"
	TrustAsk     = "ask"
	TrustCustom  = "custom"
)

// TrustLevels are the levels a device can be set to, most trusted first. "everything" sits above full: every
// permission allows, with no prompt at all (screen, commands, mic, listen, approve, home and run_saved included).
var TrustLevels = []string{TrustAll, TrustFull, TrustControl, TrustAsk}

// controlDenied are what "control" takes away: anything that reads or writes data on this PC.
var controlDenied = []string{PermClipboard, PermFiles, PermNotify, PermTelephony, PermLocation}

// TrustPerms is the permission table of level for a device of kind; nil for an unknown level. everything = every
// permission allows (relay stays denied for phones, where it means nothing; those of ownPerm stay denied); full = the
// defaults (screen asks; run_saved stays denied; relay too for phones, where it means nothing); control = full minus
// controlDenied; ask = every permission asks, but those of ownPerm stay denied.
func TrustPerms(level, kind string) map[string]Decision {
	m := DefaultPerms(kind)
	switch level {
	case TrustAll:
		for p := range m {
			if (p != PermRelay || IsPC(kind)) && !ownPerm(p) { // heavy_work, agent_jobs, agent_prompt stay the person's own
				m[p] = Allow
			}
		}
	case TrustFull:
	case TrustControl:
		for _, p := range controlDenied {
			m[p] = Deny
		}
	case TrustAsk:
		for p := range m {
			if !ownPerm(p) { // those are off until the person turns them on themselves, whatever the level
				m[p] = Ask
			}
		}
	default:
		return nil
	}
	return m
}

// TrustOf names the level perms matches, or TrustCustom. "everything" needs every permission at allow, run_saved too
// (a full table whose prompts were all "always allowed" but run_saved left denied stays full). Screen view/control (and a PC's approve and home) may be
// "allow" in full and control too: "Always allow" on the consent prompt sets them without leaving the level. Nor does
// run_saved, heavy_work, agent_jobs or agent_prompt leave it: those are permissions given on their own, for any level.
func TrustOf(perms map[string]Decision, kind string) string {
	for _, level := range TrustLevels {
		want := TrustPerms(level, kind)
		match := true
		for _, p := range AllPerms {
			got := perms[p]
			if got == "" && level == TrustAll {
				got = DefaultPerms(kind)[p] // a missing permission is its default, never a silent allow
			} else if got == "" {
				got = want[p]
			}
			if ownPerm(p) || p == PermRunSaved && level != TrustAsk && level != TrustAll {
				continue
			}
			if got != want[p] && !((askFirst(p) || p == PermApprove || p == PermHome) && level != TrustAsk && level != TrustAll && got == Allow) {
				match = false
				break
			}
		}
		if match {
			return level
		}
	}
	return TrustCustom
}

// NewToken returns 32 random bytes, base64url without padding (device tokens, session cookies, launch tokens).
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is the hex SHA-256 of a token; only hashes of incoming tokens are stored.
func HashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// CodeAlphabet is Crockford base32 (no I, L, O, U).
const CodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// CodeLen is the length of a pairing code.
const CodeLen = 8

// NewCode returns a fresh pairing code of CodeLen Crockford base32 characters.
func NewCode() string {
	b := make([]byte, CodeLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = CodeAlphabet[b[i]&31] // 256 % 32 == 0: no modulo bias
	}
	return string(b)
}

// NormalizeCode uppercases a typed code, drops spaces and dashes and maps the Crockford look-alikes
// (O → 0, I and L → 1).
func NormalizeCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-', '\t':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	return b.String()
}
