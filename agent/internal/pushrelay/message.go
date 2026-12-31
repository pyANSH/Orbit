// SPDX-License-Identifier: GPL-3.0-or-later

package pushrelay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"
)

// Message is the plaintext inside a box (PROTOCOL 44.5). Short keys keep it inside APNs' 4 KB.
type Message struct {
	V         int      `json:"v"`  // 1
	Kind      string   `json:"k"`  // question | call (agent messages), ring | link | text | file (this PC to one iPhone)
	ID        string   `json:"id"` // the agent message id (answer with POST /api/agent/messages/{id}/answer)
	PC        string   `json:"pc"` // the PC's device id (which paired PC to answer)
	PCName    string   `json:"pn,omitempty"`
	Agent     string   `json:"a,omitempty"`
	Title     string   `json:"t"`
	Body      string   `json:"b,omitempty"` // may be cut short: the full text is on the PC
	Cut       bool     `json:"cut,omitempty"`
	Form      bool     `json:"f,omitempty"` // a form needs every answer together (PROTOCOL 67)
	Options   []string `json:"o,omitempty"`
	AllowText bool     `json:"x,omitempty"`
	Reason    string   `json:"r,omitempty"` // calls: why the agent calls
	Priority  bool     `json:"p,omitempty"` // a priority call
	Expires   int64    `json:"e,omitempty"` // unix seconds
	Sent      int64    `json:"s"`           // unix seconds: the phone drops a push sent long ago, or one it has seen
	Ring      int      `json:"n,omitempty"` // calls: which ring (with id and kind, what the phone dedupes on)
}

// Marshal encodes m, cutting its body (then its title) until it fits MaxPlain, and pads it (Pad).
func (m Message) Marshal() ([]byte, error) {
	for {
		b, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		if len(b) <= MaxPlain {
			return Pad(b), nil
		}
		over := len(b) - MaxPlain
		switch {
		case m.Body != "":
			// cut in proportion to the body's encoded size (escapes make it longer than the text)
			nb := m
			nb.Body = ""
			rest, _ := json.Marshal(nb)
			enc := len(b) - len(rest)
			keep := len(m.Body) * (enc - over - 8) / max(enc, 1)
			m.Body, m.Cut = cutBytes(m.Body, min(keep, len(m.Body)-1)), true
		case len(m.Title) > 80:
			m.Title, m.Cut = cutBytes(m.Title, max(80, len(m.Title)-over-8)), true
		default:
			m.Options, m.Reason = nil, "" // only a pathological message gets here
			b, err = json.Marshal(m)
			if err == nil && len(b) > MaxPlain {
				return nil, ErrTooLarge
			}
			return Pad(b), err
		}
	}
}

// cutBytes keeps at most n bytes of s without splitting a rune.
func cutBytes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// CollapseID is the apns-collapse-id for message id on a pair: keyed with the pair's seed so the relay and Apple
// can't link it to the agent message id, yet stable, so a later push for the same message replaces the shown one.
func CollapseID(seed []byte, id string) string {
	h := hmac.New(sha256.New, seed)
	h.Write([]byte("orbit-push collapse\n" + id))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:12])
}
