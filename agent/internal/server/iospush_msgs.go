// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/pushrelay"
)

// A push and its Inbox message have the same ID. Only opted-in kinds may be broadcast.
const pushMsgTTL = 30 * time.Minute

func (s *Server) msgPush(m model.Msg) {
	if m.To == "" {
		return
	}
	switch m.Type {
	case model.MsgLeftBehindAlert:
		if !s.canPushLeftBehind(m) {
			return
		}
	case model.MsgAlert, model.MsgNotification:
		if m.From != s.cfg.ID() {
			return
		}
	default:
		if m.To == model.MsgToAll || m.From != s.cfg.ID() {
			return
		}
	}
	pm, ok := pushMsgOf(m)
	if !ok {
		return
	}
	extra := pm.Kind == "alert" || pm.Kind == "left_behind" || pm.Kind == "notification"
	if extra {
		feature := "alerts"
		if pm.Kind == "notification" {
			feature = "notifications"
		}
		if !s.featureOn(feature) {
			return
		}
	}
	targets := s.pushTargets()
	if len(targets) == 0 {
		return
	}
	now := s.now()
	targets = slices.DeleteFunc(targets, func(d config.Device) bool {
		if d.ID == m.From || m.To != model.MsgToAll && m.To != d.ID {
			return true
		}
		if !extra {
			return false
		}
		if !slices.Contains(d.Push.Kinds, pm.Kind) || peerFor(d).Can(auth.PermNotify) != auth.Allow {
			return true
		}
		if r, ok := s.reg.Report(d.ID); ok && (r.Off || strings.EqualFold(r.OS, "android")) {
			return true
		}
		return !s.pushInit().extra.Allow(d.ID+"/"+pm.Kind, 3, now)
	})
	if len(targets) == 0 {
		return
	}
	cfg := s.cfg.Get()
	ttl := pushMsgTTL
	if extra {
		ttl = inboxTTL
	} else {
		pm.PCName = cfg.Name
	}
	pm.V, pm.ID, pm.PC, pm.Sent = 1, m.ID, cfg.ID, now.Unix()
	pm.Expires = now.Add(ttl).Unix()
	pt, err := pm.Marshal()
	if err != nil {
		logf("push: %v", err)
		return
	}
	s.pushTo(targets, pm.Kind, pushrelay.KindAlert, pt, m.ID, int(ttl/time.Second))
}

// The detecting phone originates left_behind. Only accept it on a trusted route and never push a dismissal.
func (s *Server) canPushLeftBehind(m model.Msg) bool {
	if m.From != s.cfg.ID() {
		source := m.From
		if m.RelayedBy != "" {
			source = m.RelayedBy
		}
		d, ok := s.cfg.Get().Device(source)
		if !ok || peerFor(d).Can(auth.PermNotify) != auth.Allow || m.RelayedBy != "" && (!d.Agent() || peerFor(d).Can(auth.PermRelay) != auth.Allow) {
			return false
		}
	}
	var b model.LeftBehindAlertBody
	if json.Unmarshal(m.Body, &b) != nil || !b.On || b.ID == "" || b.ID == "*" || len(b.ID) > 128 || strings.TrimSpace(b.Item) == "" {
		return false
	}
	st := s.lb()
	st.mu.Lock()
	defer st.mu.Unlock()
	_, gone := st.gone[b.ID]
	return !gone && !st.snooze.After(s.now())
}

// No notification content, location or device label belongs in the extra alerts. The Inbox has the details.
func pushMsgOf(m model.Msg) (pushrelay.Message, bool) {
	switch m.Type {
	case model.MsgAlert:
		var b model.AlertBody
		if json.Unmarshal(m.Body, &b) != nil || strings.TrimSpace(b.Title) == "" {
			return pushrelay.Message{}, false
		}
		if b.Kind == model.AlertApp {
			return pushrelay.Message{Kind: "notification"}, true
		}
		return pushrelay.Message{Kind: "alert"}, true
	case model.MsgNotification:
		var b model.NotificationBody
		if json.Unmarshal(m.Body, &b) != nil || b.Live || b.Key == "" {
			return pushrelay.Message{}, false
		}
		return pushrelay.Message{Kind: "notification"}, true
	case model.MsgLeftBehindAlert:
		return pushrelay.Message{Kind: "left_behind"}, true
	case model.MsgRing:
		var b model.RingBody
		if len(m.Body) > 0 && (json.Unmarshal(m.Body, &b) != nil || b.Target != "") { // headphones, not the phone
			return pushrelay.Message{}, false
		}
		return pushrelay.Message{Kind: "ring", Title: "Find my phone"}, true
	case model.MsgShare:
		var b model.ShareBody
		if json.Unmarshal(m.Body, &b) != nil {
			return pushrelay.Message{}, false
		}
		switch {
		case b.Kind == "url" && strings.TrimSpace(b.URL) != "":
			return pushrelay.Message{Kind: "link", Body: b.URL}, true
		case b.Kind == "text" && strings.TrimSpace(b.Text) != "":
			return pushrelay.Message{Kind: "text", Body: b.Text}, true
		case b.Kind == "file" && b.Name != "" && b.Folder == "": // not each file of a folder send (the relay's rate limit)
			return pushrelay.Message{Kind: "file", Body: b.Name}, true
		}
	}
	return pushrelay.Message{}, false
}
