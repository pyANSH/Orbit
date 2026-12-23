// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// One-time codes on the island (PROTOCOL 27.2). A paired phone forwards codes only with its "Forward one-time
// codes" on (off by default: the phone redacts them, so there's nothing to show); then a code found in one of its
// notifications or SMS (otpCode, the toast's pattern) becomes an "otp" card — Secret (hidden until the mouse is on
// it), "Code from <app / sender>", Copy / Dismiss, gone after 2 min. The phone's switch is the only consent: the PC
// has no setting or prompt of its own, and only paired phones' messages reach here (the pairing's signed
// transport). Privacy mode still keeps the card off the screen (msg.go). Copy puts the code on the clipboard marked private (never
// synced, never in any clipboard history, Orbit's or Windows') and empties the clipboard 60 s later if it still
// holds the code. Codes are never logged.

const (
	otpCardID     = "otp" // one card: a newer code replaces the older one
	otpCardTTL    = 2 * time.Minute
	otpClearAfter = 60 * time.Second
	otpSourceMax  = 40 // runes of the app / sender in the title
)

// privateClipboard is implemented by desktops that can mark a clip private (platformDesktop; tests).
type privateClipboard interface {
	// SetClipboardPrivate sets text marked so clipboard watchers skip it; "" empties the clipboard.
	SetClipboardPrivate(text string) error
}

func (platformDesktop) SetClipboardPrivate(text string) error {
	return platform.SetClipboardPrivate(text)
}

// otpTimers holds each server's pending "clear the code" timer.
var otpTimers sync.Map // *Server → *otpClear

type otpClear struct {
	mu   sync.Mutex
	stop func() bool
}

// otpIslandOn: always, except in demo mode (the phone's "Forward one-time codes" decides; no PC setting).
func (s *Server) otpIslandOn() bool { return !s.opt.Demo }

// otpCard shows the code in text (a phone notification's title and text, or an SMS body) on the island; source
// is the app or the sender. Nothing happens without a code.
func (s *Server) otpCard(source, text string) {
	if !s.otpIslandOn() {
		return
	}
	code := otpCode(text)
	if code == "" {
		return
	}
	title := "Code"
	if src := cleanLabel(source, otpSourceMax); src != "" {
		title = "Code from " + src
	}
	s.ShowCard(platform.IslandCard{ID: otpCardID, Kind: "otp", Icon: "key", Title: title, Text: code, Secret: true,
		Until:   time.Now().Add(otpCardTTL), // the island's clock (island_cards.go)
		Buttons: []platform.IslandButton{{ID: "copy", Label: "Copy", Primary: true}, {ID: "dismiss", Label: "Dismiss"}}},
		func(button string) {
			if button == "copy" {
				s.copyCode(code)
			}
		})
}

// setPrivateClip sets (or with "" empties) the clipboard, marked private when the desktop can.
func (s *Server) setPrivateClip(text string) error {
	if p, ok := s.opt.Desktop.(privateClipboard); ok {
		return p.SetClipboardPrivate(text)
	}
	return s.opt.Desktop.SetClipboard(text)
}

// copyCode puts a code on the clipboard (private: no sync, no history) and clears it after 60 s unless the
// clipboard holds something else by then.
func (s *Server) copyCode(code string) {
	if s.opt.Demo {
		return
	}
	s.clip.remember(clipHash(code)) // our listener takes it for our own write
	if err := s.setPrivateClip(code); err != nil {
		logf("one-time code: couldn't set the clipboard: %v", err)
		return
	}
	s.clearCodeLater(code)
}

// clearCodeLater empties the clipboard after 60 s if it still holds code.
func (s *Server) clearCodeLater(code string) {
	v, _ := otpTimers.LoadOrStore(s, &otpClear{})
	c := v.(*otpClear)
	c.mu.Lock()
	if c.stop != nil {
		c.stop()
	}
	c.stop = s.opt.After(otpClearAfter, func() {
		c.mu.Lock()
		c.stop = nil
		c.mu.Unlock()
		if cur, err := s.opt.Desktop.Clipboard(); err == nil && cur == code {
			if err := s.setPrivateClip(""); err != nil {
				logf("one-time code: couldn't clear the clipboard: %v", err)
			}
		}
	})
	c.mu.Unlock()
}

// feedCode reports whether text is the one-time code of a notification in the feed: copied from the dashboard
// (the browser's clipboard API can't mark it private) it must not reach the clipboard history or other devices.
func (s *Server) feedCode(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 16 {
		return false
	}
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	for _, it := range s.feed {
		if code := otpCode(it.Title + "\n" + it.Text); code != "" && code == text {
			return true
		}
	}
	return false
}

// sensitiveClip: text sent as a clip is a one-time code (one in the feed, or a lone 4–8 digit code, maybe split
// by single spaces or dashes); the clipboard Msg says so ("sensitive") so the phone hides it from its history
// and notification preview.
func (s *Server) sensitiveClip(text string) bool {
	t := strings.TrimSpace(text)
	if len(t) <= 15 && otpRun.FindString(t) == t {
		if n := len(otpStrip.Replace(t)); n >= 4 && n <= 8 {
			return true
		}
	}
	return s.feedCode(t)
}
