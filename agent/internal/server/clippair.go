// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"

	"orbit/internal/compat"
	"orbit/internal/config"
	"orbit/internal/model"
)

// What of this PC's clipboard goes to which device: compat.Profile.Clipboard, one pair of systems at a time
// (docs/COMPAT.md). A clipboard message to "*" stays one message to "*"; deliverFor leaves out the devices whose pair
// doesn't take it.

// clipPair is the clipboard part of the pair with device id (an unpaired or unknown one: the fallback's).
func (s *Server) clipPair(id string) compat.Clipboard {
	if s.reg != nil {
		if d, ok := s.reg.Device(id); ok {
			return s.clipboardFor(d)
		}
	}
	d, _ := s.cfg.Get().Device(id)
	return s.clipboardFor(model.Device{ID: id, Kind: d.Kind, OS: d.OS})
}

// Check at staging and again at delivery, including phone broadcasts that weren't staged here.
func (s *Server) clipboardFor(d model.Device) compat.Clipboard {
	c := peerProfile(d.Kind, d.OS).Clipboard
	if compat.PeerOS(d.Kind, d.OS) == compat.IOS {
		if s.reg == nil {
			c.Images = false
			return c
		}
		rep, ok := s.reg.Report(d.ID)
		c.Images = c.Images && ok && !rep.Off && rep.ClipImages
	}
	return c
}

// clipTaker: which devices of reach take m, a clipboard message; any other message goes to all of them.
func (s *Server) clipTaker(m model.Msg) func(model.Device) bool {
	var b model.ClipboardBody
	if m.Type != model.MsgClipboard || json.Unmarshal(m.Body, &b) != nil {
		return func(model.Device) bool { return true }
	}
	return func(d model.Device) bool {
		c := s.clipboardFor(d)
		if b.Image != nil {
			return c.Images && b.Image.Size <= c.ImageMax
		}
		return c.Text
	}
}

// clipImageTakers are the clipRecipients whose pair takes a copied image of size bytes.
func (s *Server) clipImageTakers(cfg config.Config, size int64) []string {
	var out []string
	for _, id := range clipRecipients(cfg) {
		if c := s.clipPair(id); c.Images && size <= c.ImageMax {
			out = append(out, id)
		}
	}
	return out
}

// shareClipOn: text (files: copied files) goes along with the mouse onto dev and back.
func (s *Server) shareClipOn(dev model.Device, files bool) bool {
	c := peerProfile(dev.Kind, dev.OS).Clipboard
	if files {
		return s.cfg.Get().ShareMouse.Clipboard && c.MouseFiles
	}
	return s.cfg.Get().ShareMouse.Clipboard && c.Mouse
}
