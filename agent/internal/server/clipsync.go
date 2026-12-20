// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Automatic clipboard sync (PROTOCOL 15, 19.6): a local change is sent to "*" after 300 ms of quiet, unless its
// hash is the last one this PC received or sent (that is our own write echoing back, or a clip going round).
// Clips marked private (password managers) are never read; incoming clips are applied only from paired
// devices holding the clipboard permission, with trailing newlines stripped (no pasted "command + Enter").

const clipDebounce = 300 * time.Millisecond

type clipState struct {
	mu    sync.Mutex
	last  string      // sha256 hex of the last clip received or sent ("px:…" for an image: PROTOCOL 41)
	gen   uint64      // bumped by every new clip (received, or copied here): a slow image fetch yields to it
	fetch int         // image clips being fetched (PROTOCOL 41; at most clipImageFetches)
	own   string      // the last hash remembered: Orbit's own write, until the listener sees a clip (PROTOCOL 27)
	timer func() bool // pending debounce

	watchMu sync.Mutex // guards the listener (not mu: stopping it may wait for a callback that takes mu)
	running bool       // between Start and Shutdown
	stop    func()     // clipboard listener; nil while sync is off
}

// syncClipWatch keeps the clipboard listener (AddClipboardFormatListener) running only while automatic clipboard
// sync or the clipboard history (PROTOCOL 27) is on and the server runs: with both off Orbit doesn't watch the
// clipboard at all. Config changes call it.
func (s *Server) syncClipWatch() {
	cfg := s.cfg.Get()
	want := (cfg.ClipboardSync || !cfg.ClipHistoryOff) && !s.opt.Demo
	c := &s.clip
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	switch {
	case want && c.running && c.stop == nil:
		stop, err := s.opt.Desktop.WatchClipboard(s.clipboardChanged)
		switch {
		case err == nil:
			c.stop = stop
		case !errors.Is(err, platform.ErrUnsupported):
			logf("clipboard sync: %v", err)
		}
	case (!want || !c.running) && c.stop != nil:
		c.stop()
		c.stop = nil
	}
}

// startClipWatch / stopClipWatch bracket the server's life (Start, Shutdown).
func (s *Server) startClipWatch() {
	s.clip.watchMu.Lock()
	s.clip.running = true
	s.clip.watchMu.Unlock()
	s.syncClipWatch()
}

func (s *Server) stopClipWatch() {
	s.clip.watchMu.Lock()
	s.clip.running = false
	s.clip.watchMu.Unlock()
	s.syncClipWatch()
}

func clipHash(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// remember makes hash the last clip and reports whether it differs from the previous one.
func (c *clipState) remember(hash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.own = hash
	if c.last == hash {
		return false
	}
	c.last = hash
	return true
}

// isLast: hash is the last clip received or sent.
func (c *clipState) isLast(hash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last == hash
}

// bump starts a new clip generation and returns it.
func (c *clipState) bump() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	return c.gen
}

// rememberIf is remember for a clip of generation gen: false (nothing remembered) when a newer clip came since.
func (c *clipState) rememberIf(hash string, gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return false
	}
	c.own = hash
	if c.last == hash {
		return false
	}
	c.last = hash
	return true
}

// takeOwn reports whether hash is what Orbit itself last put on the clipboard (or sent), and forgets that: the
// next clip the listener sees is the user's.
func (c *clipState) takeOwn(hash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	own := c.own == hash
	c.own = ""
	return own
}

// clipboardChanged is the clipboard listener callback; bursts of changes collapse into one sync.
func (s *Server) clipboardChanged() {
	s.clip.mu.Lock()
	defer s.clip.mu.Unlock()
	if s.clip.timer != nil {
		s.clip.timer()
	}
	s.clip.timer = s.opt.After(clipDebounce, s.syncClipboard)
}

// syncClipboard sends this PC's clipboard text to every device, skipping sensitive clips and echoes, and keeps
// it in the clipboard history (PROTOCOL 27) when that is on.
func (s *Server) syncClipboard() {
	s.clip.mu.Lock()
	s.clip.timer = nil
	s.clip.mu.Unlock()
	cfg := s.cfg.Get()
	if s.opt.Demo || !cfg.ClipboardSync && cfg.ClipHistoryOff {
		return
	}
	text, sensitive, err := s.opt.Desktop.ClipboardSnapshot()
	switch {
	case err != nil:
		logf("clipboard sync: %v", err)
		return
	case sensitive, len(text) > maxClipboard:
		return
	case strings.TrimSpace(text) == "": // an image, perhaps (PROTOCOL 41); text wins when a clip has both
		s.syncClipImage(cfg)
		return
	case s.feedCode(text): // a one-time code copied from the dashboard: no history, no sync, cleared in 60 s
		s.clearCodeLater(text)
		return
	}
	h := clipHash(text)
	if !cfg.ClipboardSync { // history only: our own writes (received or copied clips) are already in it
		if !s.clip.takeOwn(h) {
			s.recordClip(text, cfg.ID, cfg.Name)
		}
		return
	}
	if !s.clip.remember(h) {
		return
	}
	s.clip.bump()
	s.recordClip(text, cfg.ID, cfg.Name)
	s.send(s.newMsg(model.MsgClipboard, model.MsgToAll, model.ClipboardBody{Text: text, Auto: true, Hash: h, Sensitive: s.sensitiveClip(text)}))
}

// clipAllowed: the sender is this PC or a paired device whose clipboard permission is allow, or "ask" and the
// user agrees (prompt: only for clips sent on purpose, never for automatic sync).
func (s *Server) clipAllowed(fromID string, prompt bool) bool {
	cfg := s.cfg.Get()
	if fromID == cfg.ID {
		return true
	}
	d, ok := cfg.Device(fromID)
	if !ok {
		return false
	}
	p := peerFor(d)
	switch p.Can(auth.PermClipboard) {
	case auth.Allow:
		return true
	case auth.Ask:
		return prompt && s.allowed(p, auth.PermClipboard, "set this PC's clipboard")
	}
	return false
}

// receiveClip applies a received clipboard Msg from device fromID (fromName: its authenticated name): auto clips
// silently (and only with sync on), others with a toast.
func (s *Server) receiveClip(b model.ClipboardBody, fromID, fromName string) {
	text := strings.TrimRight(b.Text, "\r\n")
	if strings.TrimSpace(text) == "" || len(text) > maxClipboard {
		return
	}
	if b.Auto && !s.cfg.Get().ClipboardSync {
		return
	}
	if !s.clipAllowed(fromID, !b.Auto) {
		logf("clipboard: refused a clip from a device without the clipboard permission")
		return
	}
	s.clip.bump()    // an image still being fetched is older than this clip (PROTOCOL 41)
	if b.Sensitive { // a one-time code: private (no history, no sync), cleared after 60 s, no preview in the toast
		if !s.opt.Demo {
			s.copyCode(text)
			if !b.Auto {
				s.notify(platform.Note{Device: fromName, Title: "Copied to the clipboard", Text: "Sensitive text", Silent: true})
			}
		}
		return
	}
	if !b.Auto {
		s.applyClip(text, fromName)
		s.recordClip(text, fromID, fromName) // PROTOCOL 27
		return
	}
	if s.clip.remember(clipHash(text)) {
		s.applyClip(text, "")
		s.recordClip(text, fromID, fromName)
	}
}

// applyClip sets the clipboard; device "" = silently, else a toast titled with that device. The hash is
// remembered so that the clipboard listener does not send the same text straight back out.
func (s *Server) applyClip(text, device string) {
	if s.opt.Demo {
		return
	}
	s.clip.remember(clipHash(text))
	if err := s.opt.Desktop.SetClipboard(text); err != nil {
		logf("clipboard: %v", err)
		return
	}
	if device != "" {
		s.notify(platform.Note{Device: device, Title: "Copied to the clipboard", Text: preview(text), Silent: true})
	}
}
