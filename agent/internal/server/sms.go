// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// SMS cache (PROTOCOL 14): per phone, in memory only (never written to disk), filled by sms_sync and sms Msgs.

const (
	smsThreads    = 40
	smsPerThread  = 30
	smsStale      = 10 * time.Minute
	smsAskEvery   = 15 * time.Second // at most one sms_request per phone in this time
	smsMaxBody    = 5000             // runes the dashboard may send at once
	smsMaxAddress = 64
)

type smsBox struct {
	threads  []model.SMSThread // newest thread first, messages newest first
	syncedAt time.Time
	askedAt  time.Time
}

type smsCache struct {
	mu sync.Mutex
	m  map[string]*smsBox
}

// drop forgets a phone (unpaired).
func (c *smsCache) drop(phone string) {
	c.mu.Lock()
	delete(c.m, phone)
	c.mu.Unlock()
}

func (c *smsCache) box(phone string) *smsBox {
	if c.m == nil {
		c.m = map[string]*smsBox{}
	}
	b := c.m[phone]
	if b == nil {
		b = &smsBox{}
		c.m[phone] = b
	}
	return b
}

// replace stores a full sync, newest thread first, trimmed to the protocol limits.
func (c *smsCache) replace(phone string, threads []model.SMSThread, now time.Time) {
	out := make([]model.SMSThread, 0, min(len(threads), smsThreads))
	for _, t := range threads {
		if t.ThreadID == "" && t.Address == "" {
			continue
		}
		t.Messages = slices.Clone(t.Messages)
		slices.SortStableFunc(t.Messages, func(a, b model.SMSMessage) int { return b.Time.Compare(a.Time) })
		t.Messages = t.Messages[:min(len(t.Messages), smsPerThread)]
		if t.Messages == nil {
			t.Messages = []model.SMSMessage{}
		}
		out = append(out, t)
	}
	slices.SortStableFunc(out, func(a, b model.SMSThread) int { return lastTime(b).Compare(lastTime(a)) })
	out = out[:min(len(out), smsThreads)]
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.box(phone)
	b.threads, b.syncedAt = out, now
}

func lastTime(t model.SMSThread) time.Time {
	if len(t.Messages) == 0 {
		return time.Time{}
	}
	return t.Messages[0].Time
}

// add files one message into its thread (by threadId, else address) and moves that thread to the top.
// It reports false for a repeat (same time, direction and text).
func (c *smsCache) add(phone string, m model.SMSBody) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.box(phone)
	i := slices.IndexFunc(b.threads, func(t model.SMSThread) bool {
		if m.ThreadID != "" && t.ThreadID != "" {
			return t.ThreadID == m.ThreadID
		}
		return sameAddress(t.Address, m.Address)
	})
	var t model.SMSThread
	if i >= 0 {
		t = b.threads[i]
		b.threads = slices.Delete(b.threads, i, i+1)
	} else {
		t = model.SMSThread{ThreadID: m.ThreadID, Address: m.Address}
	}
	t.Name = cmp.Or(m.Name, t.Name)
	t.ThreadID = cmp.Or(t.ThreadID, m.ThreadID)
	msg := model.SMSMessage{Body: m.Body, Time: m.Time, Inbound: m.Inbound}
	dup := slices.ContainsFunc(t.Messages, func(x model.SMSMessage) bool {
		return x.Body == msg.Body && x.Inbound == msg.Inbound && x.Time.Equal(msg.Time)
	})
	if !dup {
		t.Messages = slices.Insert(slices.Clone(t.Messages), 0, msg)
		slices.SortStableFunc(t.Messages, func(a, b model.SMSMessage) int { return b.Time.Compare(a.Time) })
		t.Messages = t.Messages[:min(len(t.Messages), smsPerThread)]
	}
	b.threads = slices.Insert(b.threads, 0, t)
	slices.SortStableFunc(b.threads, func(a, b model.SMSThread) int { return lastTime(b).Compare(lastTime(a)) })
	b.threads = b.threads[:min(len(b.threads), smsThreads)]
	return !dup
}

// get returns a copy and whether a sync should be requested now (empty or stale, not asked recently).
func (c *smsCache) get(phone string, now time.Time) (threads []model.SMSThread, syncedAt time.Time, ask bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.box(phone)
	threads = make([]model.SMSThread, len(b.threads))
	for i, t := range b.threads {
		t.Messages = slices.Clone(t.Messages)
		threads[i] = t
	}
	if (len(b.threads) == 0 || now.Sub(b.syncedAt) > smsStale) && now.Sub(b.askedAt) > smsAskEvery {
		b.askedAt, ask = now, true
	}
	return threads, b.syncedAt, ask
}

// sameAddress compares phone numbers ignoring spaces, dashes and brackets.
func sameAddress(a, b string) bool {
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			if strings.ContainsRune(" -().", r) {
				return -1
			}
			return r
		}, strings.ToLower(strings.TrimSpace(s)))
	}
	return norm(a) != "" && norm(a) == norm(b)
}

// ---- messages ------------------------------------------------------------------------------------------

func (s *Server) onSMS(m model.Msg) {
	var b model.SMSBody
	if json.Unmarshal(m.Body, &b) != nil || (b.Address == "" && b.ThreadID == "") {
		return
	}
	if b.Time.IsZero() {
		b.Time = m.Time
	}
	if !s.sms.add(m.From, b) || !b.Inbound {
		return
	}
	logf("sms: received on %s", s.phoneName(m.From, m.FromName)) // never numbers or text (PROTOCOL 19.6)
	if s.cfg.Get().Notify &&                                     // a text is important; "none" keeps it in Orbit, and so does Do Not Disturb unless it carries a code or texts are an exception (PROTOCOL 25.3, 33)
		s.popsUp(smsApp, catMessage, capText(b.Body, otpMax)) {
		s.notify(platform.Note{Device: s.phoneName(m.From, m.FromName), Title: cmp.Or(b.Name, b.Address), Text: b.Body,
			Args: platform.ToastPrefix + "show"})
	}
	s.otpCard(cmp.Or(b.Name, b.Address), capText(b.Body, otpMax)) // a one-time code on the island (PROTOCOL 27.2)
}

func (s *Server) onSMSSync(m model.Msg) {
	var b model.SMSSyncBody
	if json.Unmarshal(m.Body, &b) != nil {
		return
	}
	s.sms.replace(m.From, b.Threads, s.now())
	logf("sms: synced %d threads from %s", len(b.Threads), s.phoneName(m.From, m.FromName))
}

// ---- endpoints -----------------------------------------------------------------------------------------

// pcOnly: only this PC's dashboard and paired PCs may use a phone's messages and calls through this agent;
// phones and watches may not (PROTOCOL 19.6). It writes 403 otherwise.
func (s *Server) pcOnly(w http.ResponseWriter, r *http.Request) bool {
	if p := peerOf(r); p != nil && !p.Local && !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only PCs can use a phone's messages and calls")
		return false
	}
	return true
}

// telephonyPhone looks up a paired phone that can do SMS/calls, for callers pcOnly lets in.
func (s *Server) telephonyPhone(w http.ResponseWriter, r *http.Request, id string) (model.Device, bool) {
	if !s.pcOnly(w, r) {
		return model.Device{}, false
	}
	d, found := s.reg.Device(id)
	switch {
	case !found || d.Source != "report" || !s.pairedPhone(d.ID):
		writeErr(w, http.StatusNotFound, "unknown phone")
	case !slices.Contains(d.Actions, model.ActSMS):
		writeErr(w, http.StatusBadRequest, d.Name+" can't send messages or calls (update Orbithread on the phone and allow SMS and phone access)")
	default:
		return d, true
	}
	return d, false
}

func (s *Server) getSMS(w http.ResponseWriter, r *http.Request) {
	d, ok := s.telephonyPhone(w, r, r.PathValue("phoneId"))
	if !ok {
		return
	}
	threads, synced, ask := s.sms.get(d.ID, s.now())
	for i := range threads { // PROTOCOL 17: names from the contacts cache
		if threads[i].Name == "" {
			threads[i].Name = s.cts.name(d.ID, threads[i].Address)
		}
	}
	if ask && !s.opt.Demo {
		logf("sms: asking %s for its messages", d.Name)
		s.send(s.newMsgFor(r, model.MsgSMSRequest, d.ID, struct{}{}))
	}
	out := struct {
		Threads  []model.SMSThread `json:"threads"`
		SyncedAt *time.Time        `json:"syncedAt,omitempty"`
	}{Threads: threads}
	if !synced.IsZero() {
		out.SyncedAt = &synced
	}
	writeJSON(w, http.StatusOK, out)
}

// postSMS sends an SMS through the phone: {"address","body"} → {"ok":true,"requestId"}.
func (s *Server) postSMS(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address, Body string }
	if !decode(w, r, &in) {
		return
	}
	in.Address = strings.TrimSpace(in.Address)
	switch {
	case in.Address == "" || len(in.Address) > smsMaxAddress:
		writeErr(w, http.StatusBadRequest, "enter a phone number")
		return
	case strings.TrimSpace(in.Body) == "":
		writeErr(w, http.StatusBadRequest, "the message is empty")
		return
	case utf8.RuneCountInString(in.Body) > smsMaxBody:
		writeErr(w, http.StatusBadRequest, "the message is too long")
		return
	}
	d, ok := s.telephonyPhone(w, r, r.PathValue("phoneId"))
	if !ok {
		return
	}
	id := config.RandomHex(8)
	logf("sms: sending via %s (request %s)", d.Name, id)
	if !s.opt.Demo {
		s.send(s.newMsgFor(r, model.MsgSMSSend, d.ID, model.SMSSendBody{RequestID: id, Address: in.Address, Body: in.Body}))
	} else {
		s.sms.add(d.ID, model.SMSBody{Address: in.Address, Body: in.Body, Time: s.now()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "requestId": id, "message": "Sending via " + d.Name})
}
