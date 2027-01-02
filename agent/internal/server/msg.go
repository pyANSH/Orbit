// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Messages, phone inboxes and the notification feed (PROTOCOL 10).

const (
	maxFeedText  = 4 << 10 // bytes of a mirrored notification's title, and of its text
	maxFeedApp   = 256
	maxFeedKey   = 256     // bytes of a notification key (longer ones are refused) and of its package name (capped)
	maxMsg       = 2 << 20 // a clipboard Msg carries up to 1 MB of text, JSON-escaped
	maxClipboard = 1 << 20
	hopHeader    = "X-Orbit-Hop"
	ttlHeader    = "X-Orbit-TTL" // s a forwarded message may wait in a phone's inbox at the next agent (PROTOCOL 10)
	seenTTL      = 10 * time.Minute
	seenMax      = 1024
	inboxMax     = 200
	inboxBytes   = 8 << 20  // per phone; oldest messages go first
	inboxTotal   = 64 << 20 // all phones together (PROTOCOL 19.6)
	inboxTTL     = 10 * time.Minute
	ringTTL      = 2 * time.Minute
	maxWait      = 25 // s; the server's WriteTimeout is 30 s
	feedMax      = 100
	fwdTimeout   = 3 * time.Second
	keyMismatch  = "not paired" // registry note of an agent this PC holds no token for
	clockSkew    = 5 * time.Minute
)

// Desktop is what handling a message does on this machine; tests replace it.
type Desktop interface {
	Notify(n platform.Note)
	Clipboard() (string, error)
	SetClipboard(text string) error
	OpenURL(url string) error
	// Automatic clipboard sync (PROTOCOL 15).
	WatchClipboard(onChange func()) (stop func(), err error)
	ClipboardSnapshot() (text string, sensitive bool, err error)
}

type platformDesktop struct{}

func (platformDesktop) Notify(n platform.Note)         { platform.Notify(n) }
func (platformDesktop) Clipboard() (string, error)     { return platform.ClipboardText() }
func (platformDesktop) SetClipboard(text string) error { return platform.SetClipboardText(text) }
func (platformDesktop) OpenURL(url string) error       { return platform.OpenBrowser(url) }
func (platformDesktop) WatchClipboard(f func()) (func(), error) {
	return platform.WatchClipboard(f)
}
func (platformDesktop) ClipboardSnapshot() (string, bool, error) { return platform.ClipboardSnapshot() }

// ---- dedupe --------------------------------------------------------------------------------------------

// seenSet remembers message ids for 10 min, at most the last 1024 (a ring buffer evicts the oldest).
type seenSet struct {
	mu   sync.Mutex
	at   map[string]seenEntry
	ring [seenMax]string
	next int
}

type seenEntry struct {
	at   time.Time
	slot int
}

// first records id and reports whether it is new (not seen in the last 10 min).
func (s *seenSet) first(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at == nil {
		s.at = map[string]seenEntry{}
	}
	if e, ok := s.at[id]; ok && now.Sub(e.at) < seenTTL {
		return false
	}
	if old := s.ring[s.next]; old != "" {
		if e, ok := s.at[old]; ok && e.slot == s.next { // a re-seen id lives in a newer slot: keep it
			delete(s.at, old)
		}
	}
	s.ring[s.next] = id
	s.at[id] = seenEntry{now, s.next}
	s.next = (s.next + 1) % seenMax
	return true
}

// ---- phone inboxes -------------------------------------------------------------------------------------

type queued struct {
	msg  model.Msg
	exp  time.Time
	size int
}

type inbox struct {
	msgs  []queued
	bytes int
	wake  chan struct{} // closed (and replaced) when a message arrives
}

type inboxes struct {
	mu    sync.Mutex
	m     map[string]*inbox
	total int // bytes over every inbox
}

// drop deletes a phone's inbox (unpaired); a waiting long poll returns empty.
func (b *inboxes) drop(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if in := b.m[id]; in != nil {
		b.total -= in.bytes
		close(in.wake)
		delete(b.m, id)
	}
}

func (b *inboxes) get(id string) *inbox {
	if b.m == nil {
		b.m = map[string]*inbox{}
	}
	in := b.m[id]
	if in == nil {
		in = &inbox{wake: make(chan struct{})}
		b.m[id] = in
	}
	return in
}

func (in *inbox) prune(now time.Time) (freed int) {
	in.msgs = slices.DeleteFunc(in.msgs, func(q queued) bool {
		if now.After(q.exp) {
			freed += q.size
			return true
		}
		return false
	})
	in.bytes -= freed
	return freed
}

func (in *inbox) dropOldest() int {
	n := in.msgs[0].size
	in.bytes -= n
	in.msgs = in.msgs[1:]
	return n
}

func (b *inboxes) push(id string, m model.Msg, now time.Time) { b.pushFor(id, m, now, 0) }

// pushFor queues m for ttl: shorter than its type's time only, never longer (0 = its type's).
func (b *inboxes) pushFor(id string, m model.Msg, now time.Time, ttl time.Duration) {
	def := inboxTTL
	if m.Type == model.MsgRing || m.Type == model.MsgMediaControl || m.Type == model.MsgMediaSync || m.Type == model.MsgMediaLink ||
		m.Type == model.MsgNotificationAction || m.Type == model.MsgPhotosReq { // PROTOCOL 45: nobody waits for photos after 2 min
		def = ringTTL // a phone that comes back much later should not start ringing (or skip tracks, or send an old reply)
	}
	if ttl <= 0 || ttl > def {
		ttl = def
	}
	q := queued{msg: m, exp: now.Add(ttl), size: len(m.Body) + 256}
	b.mu.Lock()
	defer b.mu.Unlock()
	in := b.get(id)
	b.total -= in.prune(now)
	in.msgs = append(in.msgs, q)
	in.bytes += q.size
	b.total += q.size
	for len(in.msgs) > inboxMax || (in.bytes > inboxBytes && len(in.msgs) > 1) {
		b.total -= in.dropOldest()
	}
	// over the total: the fullest inbox gives up its oldest messages first
	for b.total > inboxTotal {
		var big *inbox
		for _, o := range b.m {
			if len(o.msgs) > 0 && (big == nil || o.bytes > big.bytes) {
				big = o
			}
		}
		if big == nil || (big == in && len(in.msgs) == 1) {
			break
		}
		b.total -= big.dropOldest()
	}
	close(in.wake)
	in.wake = make(chan struct{})
}

// count is how many messages wait for id.
func (b *inboxes) count(id string, now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	in := b.m[id]
	if in == nil {
		return 0
	}
	b.total -= in.prune(now)
	return len(in.msgs)
}

// take removes and returns the waiting messages, plus the channel that signals the next one.
func (b *inboxes) take(id string, now time.Time) ([]model.Msg, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	in := b.get(id)
	in.prune(now)
	out := make([]model.Msg, len(in.msgs))
	for i, q := range in.msgs {
		out[i] = q.msg
	}
	b.total -= in.bytes
	in.msgs, in.bytes = nil, 0
	return out, in.wake
}

// wait is the long poll: messages at once if there are any, else the first to arrive within d.
func (b *inboxes) wait(ctx context.Context, id string, d time.Duration, now func() time.Time) []model.Msg {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		msgs, wake := b.take(id, now())
		if len(msgs) > 0 || d <= 0 {
			return msgs
		}
		select {
		case <-wake:
		case <-t.C:
			msgs, _ = b.take(id, now())
			return msgs
		case <-ctx.Done():
			return msgs
		}
	}
}

// ---- delivery ------------------------------------------------------------------------------------------

func (s *Server) now() time.Time { return s.opt.Now().UTC() }

// newMsg builds a message from this agent (origin "remote": nobody at this PC asked for it).
func (s *Server) newMsg(typ, to string, body any) model.Msg {
	raw, _ := json.Marshal(body)
	cfg := s.cfg.Get()
	return model.Msg{ID: config.RandomHex(8), Type: typ, From: cfg.ID, FromName: cfg.Name, To: to, Time: s.now(), Body: raw,
		Origin: model.OriginRemote}
}

// newMsgFor is newMsg on behalf of the request's peer: origin "local" only for this PC's dashboard session.
func (s *Server) newMsgFor(r *http.Request, typ, to string, body any) model.Msg {
	return withOrigin(s.newMsg(typ, to, body), originOf(r))
}

func withOrigin(m model.Msg, origin string) model.Msg {
	m.Origin = cmp.Or(origin, model.OriginRemote)
	return m
}

// originOf is "local" for the dashboard session on this PC, else "remote" (PROTOCOL 19.3).
func originOf(r *http.Request) string {
	if p := peerOf(r); p != nil && p.Local {
		return model.OriginLocal
	}
	return model.OriginRemote
}

// send delivers a message that starts here.
func (s *Server) send(m model.Msg) { s.sendFor(m, 0) }

// sendFor is send with the time m waits in a phone's inbox here (0 = by its type).
func (s *Server) sendFor(m model.Msg, ttl time.Duration) {
	s.seen.first(m.ID, s.now())
	s.deliverFor(m, false, ttl)
}

// deliver routes a message (PROTOCOL 10 "Delivery"). hop: it came from another agent and is not forwarded again.
// Local handling and forwarding run in the background so the sender gets its answer at once.
func (s *Server) deliver(m model.Msg, hop bool) { s.deliverFor(m, hop, 0) }

// deliverFor is deliver with the time m waits in a phone's inbox (0 = by its type), here and at the agents it is
// forwarded to.
func (s *Server) deliverFor(m model.Msg, hop bool, ttl time.Duration) { s.deliverTo(m, hop, ttl, true) }

// sendToComputer sends m, which starts here, to every paired phone as send does, and to the paired computers of route
// only: an agent's message for all devices goes to the computer in use, not to every one (computers.go). When none of
// them takes it and route doesn't show it here already, lost shows it here: the message is never gone without a trace.
// ask: what those computers need to answer it (askaway.go; nil: nothing); the phones don't get it.
func (s *Server) sendToComputer(m model.Msg, route agentRoute, ask *model.AlertAsk, lost func()) {
	s.seen.first(m.ID, s.now())
	s.deliverTo(m, false, 0, false)
	if len(route.to) == 0 || s.paused() || s.opt.Demo {
		return
	}
	away := m
	if ask != nil {
		var b model.AlertBody
		if json.Unmarshal(m.Body, &b) == nil {
			b.Ask = ask
			away.Body, _ = json.Marshal(b)
		}
	}
	s.goBG(func() {
		var took atomic.Bool
		var wg sync.WaitGroup
		for _, id := range route.to {
			wg.Go(func() {
				rec, paired := s.cfg.Get().Device(id)
				d, ok := s.reg.Device(id)
				if paired && rec.Agent() && ok && d.Online && s.forwardMsg(d, away, 0) {
					if ask != nil {
						s.askShown(ask.ID, id)
					}
					took.Store(true)
					return
				}
				logf("agents: %s didn't take a message", cmp.Or(rec.Name, "a computer"))
			})
		}
		wg.Wait()
		if !took.Load() && !route.here {
			lost()
		}
	})
}

// deliverTo is deliverFor; forward false: only here and to the phones, not to the other paired computers.
func (s *Server) deliverTo(m model.Msg, hop bool, ttl time.Duration, forward bool) {
	if s.paused() { // PROTOCOL 48: nothing goes out or is handled while Orbit is paused
		return
	}
	self := s.cfg.ID()
	if m.Type == model.MsgShare { // a device sharing a file it uploaded here: its target may fetch it (PROTOCOL 43.2)
		var b model.ShareBody
		if json.Unmarshal(m.Body, &b) == nil {
			s.noteShare(m, b)
		}
	}
	devs := s.reg.Snapshot(true)
	byID := make(map[string]model.Device, len(devs))
	for _, d := range devs {
		byID[d.ID] = d
	}
	// Use only one route for a local iPhone ring. Opening the app to silence
	// a push must not trigger a second ring, and local rings need no push repeats.
	if d := byID[m.To]; m.Type == model.MsgRing && m.From == self && d.IOS != nil {
		if !d.IOS.Foreground {
			if s.canAlertIPhone(d) && d.IOS.Find {
				s.msgPush(m)
			}
			return
		}
	} else {
		s.msgPush(m)
	}
	if d, ok := byID[m.To]; ok && d.Source == "accessory" {
		if d.ParentID == "" {
			return
		}
		m.Body, m.To = withTarget(m.Body, d.ID), d.ParentID
	}
	// An explicit target is handled even when we sent it (ringing our own headphones); "*" never echoes.
	if m.To == self || (m.To == model.MsgToAll && m.From != self) {
		s.goBG(func() { s.handle(m) })
	}
	now := s.now()
	cfg := s.cfg.Get()
	paired := func(d model.Device, agent bool) bool {
		rec, ok := cfg.Device(d.ID)
		return ok && rec.Agent() == agent && (!agent || rec.OutToken != "")
	}
	// What one phone broadcasts (its SMS, calls and notifications) reaches another phone only when that phone holds
	// the message's permission here: they are not for a phone the user denied "telephony" or "notify" (PROTOCOL
	// 19.5). A PC's own broadcasts (alerts, sync) go to every paired phone as before.
	perm := msgPerm(m)
	sender, known := cfg.Device(m.From)
	fromPhone := known && !sender.Agent()
	mayRead := func(d model.Device) bool {
		if !fromPhone {
			return true
		}
		rec, _ := cfg.Device(d.ID)
		return peerFor(rec).Can(perm) == auth.Allow
	}
	takes := s.clipTaker(m)
	for _, d := range devs {
		if !takes(d) { // a clip this pair of systems doesn't carry (clippair.go)
			continue
		}
		// Only paired phones have inboxes (PROTOCOL 19.3). A phone's contacts broadcast after a call is for the
		// agents only.
		if d.Off && ringMsg[m.Type] { // Orbit is off on that phone (PROTOCOL 11.1): nothing waits to ring it later
			continue
		}
		if d.Source == "report" && d.ID != m.From && paired(d, false) &&
			(m.To == d.ID || (m.To == model.MsgToAll && m.Type != model.MsgContactsSync && m.Type != model.MsgCalendarSync && !ruleMsgForPCs[m.Type] && mayRead(d))) { // ruleMsgForPCs: PROTOCOL 26
			s.inbox.pushFor(d.ID, m, now, ttl)
		}
	}
	if hop || !forward || m.To == self || s.opt.Demo { // demo's paired agents are fake
		return
	}
	toAgent := byID[m.To].Source == "agent"
	for _, d := range devs {
		// Forward only to agents this PC is paired with (the transport adds their token).
		if d.Source != "agent" || !d.Online || !paired(d, true) || d.ID == m.From || (toAgent && d.ID != m.To) || !takes(d) {
			continue
		}
		s.goBG(func() { s.forwardMsg(d, m, ttl) })
	}
}

// ringMsg: the messages that ring a phone, never kept for one where Orbit is off (PROTOCOL 11.1).
var ringMsg = map[string]bool{model.MsgRing: true, model.MsgRingStop: true, model.MsgAgentCall: true, model.MsgAgentCallEnd: true}

// withTarget sets body.target, keeping every other body field as it was.
func withTarget(body json.RawMessage, target string) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["target"], _ = json.Marshal(target)
	out, _ := json.Marshal(fields)
	return out
}

// forwardMsg relays to another agent once (X-Orbit-Hop: 1), with X-Orbit-TTL when ttl > 0. false: it didn't take it.
func (s *Server) forwardMsg(dev model.Device, m model.Msg, ttl time.Duration) bool {
	if dev.Host == "" {
		return false
	}
	port := cmp.Or(dev.Port, model.DefaultPort)
	ctx, cancel := context.WithTimeout(context.Background(), fwdTimeout)
	defer cancel()
	body, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+net.JoinHostPort(dev.Host, strconv.Itoa(port))+"/api/msg",
		bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(hopHeader, "1")
	if ttl > 0 {
		req.Header.Set(ttlHeader, strconv.FormatInt(int64((ttl+time.Second-1)/time.Second), 10))
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode/100 == 2
}

// ---- local handling ------------------------------------------------------------------------------------

// senderName is the name this PC knows the sender by: its pairing record, else what the message says.
func (s *Server) senderName(m model.Msg) string {
	if d, ok := s.cfg.Get().Device(m.From); ok {
		return d.Name
	}
	return platform.CleanDisplay(cmp.Or(m.FromName, m.From), maxDeviceLen)
}

// telephony messages fill caches and toasts only when they come from a paired phone (PROTOCOL 19.6).
var phoneOnly = map[string]bool{model.MsgSMS: true, model.MsgSMSSync: true, model.MsgContactsSync: true, model.MsgCall: true,
	model.MsgCalendarSync: true, model.MsgNotificationActionResult: true, model.MsgAck: true} // PROTOCOL 25.1, 40, 50

// maxAckBody caps an ack's body: {"of":"clipboard","id":<64 chars>} and some room.
const maxAckBody = 256

// ackEvent is the "ack" event (PROTOCOL 50): device rang, or got the clipboard, at At (unix ms, when it arrived here).
type ackEvent struct {
	Device string `json:"device"`
	Of     string `json:"of"`
	ID     string `json:"id,omitempty"`
	At     int64  `json:"at"`
}

// msgModuleOn: the module a message type belongs to is on (docs/V3-API.md 5). Messages of a module that is off
// are accepted and dropped, so a phone's outbox doesn't retry them.
func (s *Server) msgModuleOn(typ string) bool {
	switch typ {
	case model.MsgNotification, model.MsgNotificationRemoved, model.MsgNotificationActionResult:
		return s.moduleOn("notifications")
	case model.MsgSMS, model.MsgSMSSync: // an SMS is a notification with a reply
		return s.moduleOn("notifications") || s.moduleOn("calls")
	case model.MsgContactsSync, model.MsgCall:
		return s.moduleOn("calls")
	}
	return true
}

func (s *Server) handle(m model.Msg) {
	from := s.senderName(m)
	if phoneOnly[m.Type] && !s.pairedPhone(m.From) || !s.msgModuleOn(m.Type) || !s.msgFeatureOn(m) {
		return
	}
	switch m.Type {
	case model.MsgNotification:
		var b model.NotificationBody
		if json.Unmarshal(m.Body, &b) != nil || b.Key == "" || len(b.Key) > maxFeedKey {
			return
		}
		it := s.addFeed(m, b)
		private := s.privacyOn() // PROTOCOL 48: kept in the feed, not streamed, no code card
		if !private {
			s.publishFeedItem(it) // docs/V3-API.md 1
		}
		s.dndSeenApp(b.Pkg, it.App)         // for Do Not Disturb's exceptions (dnd.go)
		if !b.Live && s.cfg.Get().Notify && // an ongoing status update only refreshes Notifications
			!s.notifsElsewhere() && // another PC took notifications (PROTOCOL 26.4)
			s.popsUp(b.Pkg, b.Category, it.Title+"\n"+it.Text) { // Do Not Disturb and the rest stay in Notifications (PROTOCOL 25.3, 33)
			s.notify(feedNote(from, it))
		}
		if !private {
			s.otpCard(cmp.Or(it.App, from), it.Title+"\n"+it.Text) // a one-time code on the island (PROTOCOL 27.2)
		}
	case model.MsgNotificationActionResult: // PROTOCOL 47: the phone pressed (or couldn't press) what this PC asked
		if m.To == s.cfg.ID() {
			s.onNotifActionResult(m, from)
		}
	case model.MsgAck: // PROTOCOL 50: the phone rang, or got the clipboard, this PC sent it
		var b model.AckBody
		// straight from the phone (a PC relaying one in a phone's name is dropped), small, and a known kind
		if m.To != s.cfg.ID() || m.RelayedBy != "" || len(m.Body) > maxAckBody || json.Unmarshal(m.Body, &b) != nil ||
			b.Of != model.MsgRing && b.Of != model.MsgClipboard ||
			b.ID != "" && (!validID(b.ID) || len(b.ID) > 64) {
			return
		}
		s.events.PublishLocal("ack", ackEvent{Device: m.From, Of: b.Of, ID: b.ID, At: s.now().UnixMilli()})
	case model.MsgNotificationRemoved:
		var b model.NotificationBody
		if json.Unmarshal(m.Body, &b) == nil && b.Key != "" {
			s.removeFeed(func(it model.FeedItem) bool { return it.From == m.From && it.Key == b.Key })
		}
	case model.MsgRing, model.MsgRingStop:
		var b model.RingBody
		if json.Unmarshal(m.Body, &b) == nil && b.Target != "" { // one of our accessories (PROTOCOL 10 delivery)
			if err := s.ringAccessory(b.Target, m.Type == model.MsgRing); err != nil {
				logf("%s %s: %v", m.Type, b.Target, err)
			}
			return
		}
		s.localAction(m.Type)
	case model.MsgClipboard:
		var b model.ClipboardBody
		switch {
		case json.Unmarshal(m.Body, &b) != nil:
		case b.Image != nil: // PROTOCOL 41
			s.receiveClipImage(b, m.From, m.RelayedBy, from)
		default:
			s.receiveClip(b, m.From, from)
		}
	case model.MsgShare:
		var b model.ShareBody
		if json.Unmarshal(m.Body, &b) == nil {
			s.share(b, m.From, m.RelayedBy, from)
		}
	case model.MsgSMS:
		s.onSMS(m)
	case model.MsgSMSSync:
		s.onSMSSync(m)
	case model.MsgContactsSync:
		s.onContactsSync(m)
	case model.MsgCall:
		s.onCall(m)
	case model.MsgSyncSettings: // docs/SYNC.md 3 (sync.go)
		s.onSyncSettings(m)
	case model.MsgMediaSync:
		s.onMediaSync(m)
	case model.MsgDNDSync:
		s.onDNDSync(m)
	case model.MsgDNDSet:
		if m.To == s.cfg.ID() {
			s.onDNDSet(m)
		}
	case model.MsgHomeState, model.MsgAccessoryState, model.MsgRulesHere: // smart triggers (rules.go)
		s.onRuleMsg(m)
	case model.MsgCalendarSync: // PROTOCOL 25 (p25.go)
		s.onP25Msg(m)
	case model.MsgLeftBehindAlert: // PROTOCOL 32 (leftbehind.go)
		s.onLeftBehindMsg(m)
	case model.MsgAlert:
		var b model.AlertBody
		if json.Unmarshal(m.Body, &b) == nil && !s.onAlertAsk(m, b.Ask, from) && (b.Title != "" || b.Text != "") {
			s.notify(platform.Note{Device: from, Title: b.Title, Text: b.Text})
		}
	}
}

func (s *Server) share(b model.ShareBody, sender, relayedBy, from string) {
	switch b.Kind {
	case "url":
		// Never opened automatically: a toast with an Open button, and only for public hosts (PROTOCOL 19.6).
		if !httpURL(b.URL) || !publicHost(b.URL) {
			logf("share: refused a link from %s", from)
			return
		}
		args := platform.ToastPrefix + "link:" + s.links.put(b.URL, s.now())
		s.notify(platform.Note{Device: from, Title: "Link", Text: b.URL, Args: args, Silent: true,
			Buttons: []platform.NoteButton{{Label: "Open", Args: args}}})
	case "text":
		if b.Text != "" && len(b.Text) <= maxClipboard {
			s.setClipboard(b.Text, "Text from "+from)
			s.recordClip(b.Text, "", from) // clipboard history (PROTOCOL 27)
		}
	case "file":
		path, err := s.receiveFile(b, sender, relayedBy)
		switch {
		case errors.Is(err, errPaused), errors.Is(err, errCancelled): // goes on in the background (incoming.go), or the user stopped it
			logf("share: a file from %s: %v", from, err)
		case err != nil:
			logf("share: a file from %s: %v", from, err)
			s.notify(platform.Note{Device: from, Title: "Couldn't receive a file", Text: cleanName(b.Name) + ": " + err.Error()})
		default:
			s.savedNote(from, sender, b, path)
		}
	}
}

// setClipboard sets received text; title "" = silently. The hash is remembered so that the clipboard
// listener does not send the same text straight back out.
func (s *Server) setClipboard(text, title string) {
	if s.opt.Demo {
		return
	}
	s.clip.remember(clipHash(text))
	if err := s.opt.Desktop.SetClipboard(text); err != nil {
		logf("clipboard: %v", err)
		return
	}
	if title != "" {
		s.notify(platform.Note{Title: title, Text: preview(text), Silent: true})
	}
}

func (s *Server) notify(n platform.Note) {
	if !n.Security && (s.paused() || s.privacyOn()) { // PROTOCOL 48: nothing pops up; security always shows
		logf("notify: held back (privacy mode or paused)")
		return
	}
	if !n.Security && s.dndQuiet() { // following another device's Do Not Disturb (docs/SYNC.md 4); security always shows
		logf("notify: quiet (Do Not Disturb): %s", n.Title)
		return
	}
	if !s.opt.Demo {
		s.opt.Desktop.Notify(n)
	}
}

// localAction runs ring/ring_stop asked for by a message.
func (s *Server) localAction(action string) {
	switch {
	case s.opt.Demo:
	case s.opt.DryRun:
		logf("dry-run: %s (message)", action)
	default:
		if err := s.opt.Exec.Do(action, 0); err != nil {
			logf("%s: %v", action, err)
		}
	}
}

func joinNonEmpty(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.TrimSpace(p) == "" }), sep)
}

func preview(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 120 {
		s = string([]rune(s)[:119]) + "…"
	}
	return s
}

// publicHost: a shared link may not point at this PC, the LAN or link-local addresses (PROTOCOL 19.6) — also
// not in the numeric forms browsers accept ("http://2130706433/", "http://0x7f.1/").
func publicHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".home.arpa") || !strings.Contains(h, ".") &&
		!strings.Contains(h, ":") {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		ip = ip.Unmap()
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			ip.IsUnspecified() || ip.IsMulticast() || IsTailscale(ip) || ip.IsInterfaceLocalMulticast())
	}
	labels := strings.Split(h, ".")
	last := labels[len(labels)-1]
	if strings.HasPrefix(last, "0x") || strings.Trim(last, "0123456789") == "" {
		return false // the WHATWG parser would read an IPv4 address
	}
	return true
}

func httpURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 8192 && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) &&
		u.Host != "" && !strings.ContainsAny(raw, " \t\r\n")
}

// ---- shared links ----------------------------------------------------------------------------------------

// linkStore keeps shared links for the toast's Open button for an hour: the toast carries only an id, so a
// local process activating "orbit:link:…" can't make Orbit open an arbitrary URL.
type linkStore struct {
	mu sync.Mutex
	m  map[string]linkEntry
}

type linkEntry struct {
	url string
	exp time.Time
}

const (
	linkTTL = time.Hour
	linkMax = 64
)

func (l *linkStore) put(u string, now time.Time) string {
	id := config.RandomHex(8)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]linkEntry{}
	}
	for k, e := range l.m {
		if now.After(e.exp) || len(l.m) >= linkMax {
			delete(l.m, k)
		}
	}
	l.m[id] = linkEntry{url: u, exp: now.Add(linkTTL)}
	return id
}

func (l *linkStore) get(id string, now time.Time) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.m[id]
	if !ok || now.After(e.exp) {
		return "", false
	}
	return e.url, true
}

// openLink opens a shared link the user clicked in a toast.
func (s *Server) openLink(id string) {
	u, ok := s.links.get(id, s.now())
	if !ok || s.opt.Demo || !httpURL(u) { // put only takes web links; checked again before the shell sees it
		return
	}
	if err := s.opt.Desktop.OpenURL(u); err != nil {
		logf("share: open link: %v", err)
	}
}

// ---- notification feed ---------------------------------------------------------------------------------

func (s *Server) addFeed(m model.Msg, b model.NotificationBody) model.FeedItem {
	t := m.Time
	if t.IsZero() {
		t = s.now()
	}
	// Every free-form field is capped (a mirrored notification can be as big as a Msg): the feed, toasts and the
	// one-time-code search only ever see maxFeedText bytes of title and text; handle refuses keys over maxFeedKey;
	// From and FromName were bounded when the Msg was accepted.
	it := model.FeedItem{ID: config.RandomHex(8), From: m.From, FromName: m.FromName, Time: t.UTC(), Key: b.Key,
		Pkg: capText(b.Pkg, maxFeedKey),
		App: capText(b.App, maxFeedApp), Title: capText(b.Title, maxFeedText), Text: capText(b.Text, maxFeedText),
		Actions: feedActions(m.From, b.Actions)}
	s.feedMu.Lock()
	// an update of the same phone notification replaces it
	s.feed = slices.DeleteFunc(s.feed, func(o model.FeedItem) bool { return o.From == m.From && o.Key == b.Key })
	s.feed = append([]model.FeedItem{it}, s.feed...)
	if len(s.feed) > feedMax {
		s.feed = s.feed[:feedMax]
	}
	n := s.unreadLocked()
	s.feedMu.Unlock()
	s.unreadChanged(n)
	return it
}

// publishFeedItem streams a mirrored notification like GET /api/notifications shows it: to this PC's dashboard,
// paired PCs and the phone it came from, never to another phone or tablet. Each needs "notify" allowed.
func (s *Server) publishFeedItem(it model.FeedItem) {
	s.events.publishWith("notify", func(sub *eventSub) (any, bool) {
		p := sub.peer
		return it, p != nil && p.Can(auth.PermNotify) == auth.Allow && (p.Local || auth.IsPC(p.Kind) || p.DeviceID == it.From)
	})
}

func (s *Server) removeFeed(match func(model.FeedItem) bool) (removed []model.FeedItem) {
	s.feedMu.Lock()
	s.feed = slices.DeleteFunc(s.feed, func(it model.FeedItem) bool {
		if match(it) {
			removed = append(removed, it)
			return true
		}
		return false
	})
	n := s.unreadLocked()
	s.feedMu.Unlock()
	if len(removed) > 0 {
		s.unreadChanged(n)
	}
	return removed
}

// dismissFeed drops one item and dismisses it on the phone that owns it; false = unknown id.
func (s *Server) dismissFeed(id, origin string) bool {
	gone := s.removeFeed(func(it model.FeedItem) bool { return it.ID == id })
	if len(gone) == 0 {
		return false
	}
	it := gone[0]
	if strings.HasPrefix(it.From, "x:") { // an AI agent's notification (agentlink.go): no phone to tell
		return true
	}
	s.send(withOrigin(s.newMsg(model.MsgNotificationDismiss, it.From, model.NotificationBody{Key: it.Key}), origin))
	return true
}

// unreadLocked counts the items newer than what the dashboard has shown (tray "Notifications (n)"). Caller holds feedMu.
func (s *Server) unreadLocked() int {
	n := 0
	for _, it := range s.feed {
		if it.Time.After(s.feedSeen) {
			n++
		}
	}
	return n
}

// UnreadNotifications is the tray's count.
func (s *Server) UnreadNotifications() int {
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	return s.unreadLocked()
}

func (s *Server) unreadChanged(n int) {
	if s.opt.OnUnread != nil {
		s.opt.OnUnread(n)
	}
}

// feedNote is a mirrored phone notification as a toast (title prefixed with the device, PROTOCOL 19.6). A click opens
// the dashboard's notification centre; "Copy code" (only when the text carries a one-time code) and "Dismiss" (on the
// phone too) name the feed item by id only, so the activator, which any local process can reach, can't inject text.
func feedNote(from string, it model.FeedItem) platform.Note {
	n := platform.Note{Device: from, Title: it.App, Text: joinNonEmpty("\n", it.Title, it.Text), Args: platform.ToastPrefix + "notifs"}
	if otpCode(it.Title+"\n"+it.Text) != "" {
		n.Buttons = append(n.Buttons, platform.NoteButton{Label: "Copy code", Args: platform.ToastPrefix + "notif:code:" + it.ID})
	}
	// PROTOCOL 47: the first reply action gets a text box on the toast; its Send names the feed item and the action
	// by index only (the text comes from the box, read by the activator).
	if a, ok := replyAction(it); ok {
		n.Reply = &platform.NoteReply{Placeholder: "Reply", Label: "Send",
			Args: platform.ToastReplyPrefix + it.ID + ":" + strconv.Itoa(a.Index)}
	}
	n.Buttons = append(n.Buttons, platform.NoteButton{Label: "Dismiss", Args: platform.ToastPrefix + "notif:dismiss:" + it.ID})
	return n
}

// feedToast handles "orbit:notifs" and "orbit:notif:<code|dismiss>:<id>" toast activations; false = not ours.
func (s *Server) feedToast(rest string) bool {
	if rest == "notifs" {
		s.ShowNotifications()
		return true
	}
	rest, ok := strings.CutPrefix(rest, "notif:")
	if !ok {
		return false
	}
	act, id, _ := strings.Cut(rest, ":")
	s.feedMu.Lock()
	i := slices.IndexFunc(s.feed, func(it model.FeedItem) bool { return it.ID == id })
	var it model.FeedItem
	if i >= 0 {
		it = s.feed[i]
	}
	s.feedMu.Unlock()
	switch {
	case i < 0 || !validID(id):
		logf("toast: notification %s: gone", act)
	case act == "code":
		if code := otpCode(it.Title + "\n" + it.Text); code != "" {
			s.copyCode(code) // private: no history, no sync, cleared after 60 s
			s.notify(platform.Note{Title: "Code copied", Text: preview(code), Silent: true})
		}
	case act == "dismiss":
		s.dismissFeed(id, model.OriginLocal) // a toast click: the user is here
	default:
		logf("toast: ignored a notification action")
	}
	return true
}

// ---- endpoints -----------------------------------------------------------------------------------------

func validID(id string) bool {
	return id != "" && len(id) <= 128 && !strings.ContainsAny(id, " \t\r\n")
}

// retiredMsgs are the messages of features removed in 5.1 (timers and focus, PROTOCOL 25.2, 25.3) that older phones
// and PCs still send: postMsg drops them.
var retiredMsgs = map[string]bool{"timer": true, "focus": true}

// msgPerm is the permission a message type needs from the peer that posts it (PROTOCOL 19.5).
func msgPerm(m model.Msg) string {
	switch m.Type {
	case model.MsgRing, model.MsgRingStop:
		return auth.PermRing
	case model.MsgPhoneAction: // signed end to end; the target phone checks its own trust level, this PC only forwards
		return auth.PermRing
	case model.MsgMediaControl:
		return auth.PermMedia
	case model.MsgMediaSync, model.MsgDNDSync, model.MsgSyncSettings, model.MsgDNDSet:
		return auth.PermMedia // docs/SYNC.md 3: "control" trust devices take part
	case model.MsgClipboard:
		return auth.PermClipboard
	case model.MsgPhoneShot: // a screenshot's announcement; its bytes follow as a share file
		return auth.PermFiles
	case model.MsgShare:
		var b struct{ Kind string }
		json.Unmarshal(m.Body, &b)
		switch b.Kind {
		case "file":
			return auth.PermFiles
		case "text":
			return auth.PermClipboard
		}
		return auth.PermNotify
	case model.MsgSMS, model.MsgSMSSync, model.MsgSMSRequest, model.MsgSMSSend, model.MsgCall, model.MsgCallAction,
		model.MsgContactsRequest, model.MsgContactsSync:
		return auth.PermTelephony
	case model.MsgNotificationAction: // PROTOCOL 47: a reply goes out as the phone's user, like sms_send
		return auth.PermTelephony
	case model.MsgNotification, model.MsgNotificationRemoved, model.MsgNotificationDismiss, model.MsgAlert,
		model.MsgAgentCall, model.MsgAgentCallEnd, model.MsgAgentMorning, model.MsgAgentMorningEnd, MsgPresenceProbe, model.MsgPCShot, model.MsgMediaLink,
		model.MsgCalendarSync, model.MsgHomeState, model.MsgAccessoryState, model.MsgLeftBehind,
		model.MsgLeftBehindAlert, model.MsgRulesHere, model.MsgNotificationActionResult, model.MsgAck:
		// Named, so that "notify" is a choice for each of them: a new type that should need more gets its own
		// case instead of landing in the fallback below unnoticed.
		return auth.PermNotify
	}
	return auth.PermNotify // anything newer
}

// clampTime keeps a client timestamp within ±5 min of receipt (PROTOCOL 19.3).
// A missing time is now.
func clampTime(t, now time.Time) time.Time {
	switch {
	case t.IsZero():
		return now.UTC()
	case t.Before(now.Add(-clockSkew)):
		return now.Add(-clockSkew).UTC()
	case t.After(now.Add(clockSkew)):
		return now.Add(clockSkew).UTC()
	}
	return t.UTC()
}

// postMsg: the sender is whoever authenticated (PROTOCOL 19.3). The dashboard session posts as this PC with
// origin "local"; a phone always as itself ("remote"); a paired PC as itself, or — relaying, with perm relay —
// another device's message keeping its from/fromName, but with origin "remote" and relayedBy = the relaying PC. A PC
// never relays as a PC this agent knows (it would speak with that PC's trust); phones apply PC trust only to
// messages without relayedBy.
func (s *Server) postMsg(w http.ResponseWriter, r *http.Request) {
	var m model.Msg
	if !decode(w, r, &m) {
		return
	}
	if !validID(m.ID) || len(m.ID) > 64 || !validID(m.Type) || len(m.Type) > 64 || !validID(m.To) {
		writeErr(w, http.StatusBadRequest, "message needs id, type and to")
		return
	}
	if retiredMsgs[m.Type] { // accepted, so an older device's outbox doesn't retry it; never kept, relayed or logged
		ok(w)
		return
	}
	p, now, hop := peerOf(r), s.now(), false
	cfg := s.cfg.Get()
	switch {
	case p.Local:
		m.From, m.FromName, m.Origin, m.RelayedBy = cfg.ID, cfg.Name, model.OriginLocal, ""
	case auth.IsPC(p.Kind) && m.From != "" && m.From != p.DeviceID:
		if m.From == cfg.ID || !validDeviceID(m.From) {
			writeErr(w, http.StatusBadRequest, "invalid from")
			return
		}
		if s.knownPC(m.From) {
			writeErr(w, http.StatusForbidden, "a PC can't relay as another PC")
			return
		}
		if !s.permit(w, r, auth.PermRelay, "relay a message") {
			return
		}
		m.FromName = platform.CleanDisplay(m.FromName, maxDeviceLen)
		m.Origin, m.RelayedBy = model.OriginRemote, p.DeviceID // nobody at the relaying PC vouches for another device's user
		hop = r.Header.Get(hopHeader) == "1"
	case auth.IsPC(p.Kind):
		m.From, m.FromName, m.RelayedBy = p.DeviceID, p.Name, ""
		if m.Origin != model.OriginLocal {
			m.Origin = model.OriginRemote
		}
		hop = r.Header.Get(hopHeader) == "1"
	default:
		m.From, m.FromName, m.Origin, m.RelayedBy = p.DeviceID, p.Name, model.OriginRemote, ""
	}
	if m.Type == model.MsgMediaLink && !p.Local && !auth.IsPC(p.Kind) { // PCs ask phones, never phones each other (PROTOCOL 29.4)
		writeErr(w, http.StatusForbidden, "only PCs send media_link")
		return
	}
	if m.Type == model.MsgPhotosReq && !p.Local && !auth.IsPC(p.Kind) { // PCs ask phones for their photos (PROTOCOL 45)
		writeErr(w, http.StatusForbidden, "only PCs send photos_req")
		return
	}
	if m.Type == model.MsgPhoneShot { // phone → phone through this PC (PROTOCOL 31.4)
		if p.Local || auth.IsPC(p.Kind) {
			writeErr(w, http.StatusForbidden, "only phones send phone_shot")
			return
		}
		if m.To == p.DeviceID || !s.pairedPhone(m.To) {
			writeErr(w, http.StatusBadRequest, "phone_shot goes to another phone paired with this PC")
			return
		}
	}
	if !p.Local && !s.permit(w, r, msgPerm(m), m.Type) {
		return
	}
	if m.Type == model.MsgAck && m.To != cfg.ID { // PROTOCOL 50: for this PC only, never relayed or queued; accepted
		ok(w) // so the phone's outbox doesn't retry it
		return
	}
	m.Time = clampTime(m.Time, now)
	if s.seen.first(m.ID, now) {
		s.deliverFor(m, hop, hopTTL(r, hop))
	}
	ok(w)
}

// hopTTL is a forwarded message's X-Orbit-TTL (0 = none, or not forwarded). pushFor only ever shortens a message's
// time with it.
func hopTTL(r *http.Request, hop bool) time.Duration {
	n, err := strconv.ParseInt(r.Header.Get(ttlHeader), 10, 64)
	if !hop || err != nil || n <= 0 || n > int64(inboxTTL/time.Second) {
		return 0
	}
	return time.Duration(n) * time.Second
}

// knownPC: id is a PC this agent is paired with or sees on the tailnet.
func (s *Server) knownPC(id string) bool {
	if d, ok := s.cfg.Get().Device(id); ok && d.Agent() {
		return true
	}
	for _, d := range s.reg.Snapshot(true) {
		if d.ID == id && d.Source == "agent" {
			return true
		}
	}
	return false
}

// getInbox: GET /api/inbox?wait=<s> — the calling phone's own inbox; only paired phones have one.
func (s *Server) getInbox(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p.Local || auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only paired phones have an inbox")
		return
	}
	id, q := p.DeviceID, r.URL.Query()
	s.notePhonePresence(id, r)
	resumed, finish := s.reg.BeginInbox(id)
	if finish != nil {
		defer finish()
	}
	if resumed {
		s.kickQueue()
		s.devicesChanged()
	}
	wait, _ := strconv.Atoi(q.Get("wait"))
	wait = min(max(wait, 0), maxWait)
	msgs := s.inbox.wait(r.Context(), id, time.Duration(wait)*time.Second, s.now)
	// A downgrade or a switch change may have happened while the inbox waited.
	if rep, ok := s.reg.Report(id); ok && strings.EqualFold(rep.OS, "ios") {
		msgs = slices.DeleteFunc(msgs, func(m model.Msg) bool {
			if m.Type == model.MsgPCShot {
				return rep.Off || !rep.ClipImages || !rep.PCShots
			}
			if m.Type != model.MsgClipboard || rep.ClipImages && !rep.Off {
				return false
			}
			var b model.ClipboardBody
			return json.Unmarshal(m.Body, &b) == nil && b.Image != nil
		})
	}
	writeJSON(w, http.StatusOK, map[string][]model.Msg{"msgs": msgs})
}

func (s *Server) getNotifications(w http.ResponseWriter, r *http.Request) {
	s.feedMu.Lock()
	items := uniqueIDs(slices.Clone(s.feed), func(it model.FeedItem) string { return it.ID })
	s.feedMu.Unlock()
	// A phone or tablet sees only what it mirrored itself, never another phone's notifications; this PC's own
	// session and paired PCs see the whole feed.
	if p := peerOf(r); p != nil && !p.Local && !auth.IsPC(p.Kind) {
		items = slices.DeleteFunc(items, func(it model.FeedItem) bool { return it.From != p.DeviceID })
	}
	if len(items) == 0 {
		items = []model.FeedItem{}
	}
	writeJSON(w, http.StatusOK, map[string][]model.FeedItem{"items": items})
}

func (s *Server) clearNotifications(w http.ResponseWriter, r *http.Request) {
	s.removeFeed(func(model.FeedItem) bool { return true })
	ok(w)
}

// deleteNotification drops one item and dismisses it on the phone that owns it.
func (s *Server) deleteNotification(w http.ResponseWriter, r *http.Request) {
	if !s.dismissFeed(r.PathValue("id"), originOf(r)) {
		writeErr(w, http.StatusNotFound, "unknown notification")
		return
	}
	ok(w)
}

// postNotificationCode: POST /api/notifications/{id}/copy-code (local) → copies the item's one-time code as the
// toast's "Copy code" does: private (no history, no sync) and cleared after 60 s. 404: no such item or no code.
func (s *Server) postNotificationCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.feedMu.Lock()
	code := ""
	if i := slices.IndexFunc(s.feed, func(it model.FeedItem) bool { return it.ID == id }); i >= 0 {
		code = otpCode(s.feed[i].Title + "\n" + s.feed[i].Text)
	}
	s.feedMu.Unlock()
	if code == "" {
		writeErr(w, http.StatusNotFound, "no one-time code in that notification")
		return
	}
	s.copyCode(code)
	ok(w)
}

// postNotificationsSeen: POST /api/notifications/seen {"time"} — the dashboard showed everything up to time.
func (s *Server) postNotificationsSeen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Time time.Time `json:"time"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.feedMu.Lock()
	if in.Time.After(s.feedSeen) {
		s.feedSeen = in.Time
	}
	n := s.unreadLocked()
	s.feedMu.Unlock()
	s.unreadChanged(n)
	ok(w)
}

// postClipboard sends this PC's clipboard text to a device or "*".
func (s *Server) postClipboard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.To = cmp.Or(strings.TrimSpace(in.To), model.MsgToAll)
	if in.To != model.MsgToAll {
		if _, found := s.reg.Device(in.To); !found {
			writeErr(w, http.StatusNotFound, "unknown device")
			return
		}
	}
	text, aerr := s.clipboardText()
	if aerr != nil && aerr.code == http.StatusBadRequest { // no text: its image, if it holds one (PROTOCOL 41)
		if sent, err := s.sendClipboardImageTo(originOf(r), in.To); sent {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Image sent"})
			return
		} else if err != nil {
			aerr = &apiError{http.StatusBadRequest, "the clipboard image can't be sent: " + err.Error()}
		}
	}
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	s.send(s.newMsgFor(r, model.MsgClipboard, in.To, model.ClipboardBody{Text: text, Sensitive: s.sensitiveClip(text)}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Clipboard sent"})
}

func (s *Server) clipboardText() (string, *apiError) {
	text, err := s.opt.Desktop.Clipboard()
	switch {
	case err != nil:
		return "", execError(err)
	case strings.TrimSpace(text) == "":
		return "", &apiError{http.StatusBadRequest, "the clipboard has no text"}
	case len(text) > maxClipboard:
		return "", &apiError{http.StatusRequestEntityTooLarge, "the clipboard text is larger than 1 MB"}
	}
	return text, nil
}

// btSettingsURL is the one non-web link the dashboard may open: Windows Bluetooth settings (pair a phone for calls).
const btSettingsURL = "ms-settings:bluetooth"

func (s *Server) openURL(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL    string `json:"url"`
		Intent string `json:"intent"` // PROTOCOL 23.4: show the Orbit window and leave it this intent (the launcher)
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Intent != "" {
		if !validIntent(in.Intent) {
			writeErr(w, http.StatusBadRequest, "unknown intent")
			return
		}
		s.Show(in.Intent)
		ok(w)
		return
	}
	if !httpURL(in.URL) && in.URL != btSettingsURL {
		writeErr(w, http.StatusBadRequest, "only http and https links can be opened")
		return
	}
	if !s.opt.Demo {
		if err := s.opt.Desktop.OpenURL(in.URL); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	ok(w)
}

// ---- tray ----------------------------------------------------------------------------------------------

// phones are the visible report devices (phones and tablets).
func (s *Server) phones() []model.Device {
	return slices.DeleteFunc(s.reg.Snapshot(false), func(d model.Device) bool { return d.Source != "report" })
}

// RingPhones rings every known phone ("Find my phone" in the tray) and returns how many were asked.
func (s *Server) RingPhones() int {
	asked := 0
	for _, d := range s.phones() {
		if d.Off || s.iPhoneRingError(d, false) != "" {
			continue
		}
		s.sendPhoneRing(d, model.ActionRequest{Action: model.ActRing})
		asked++
	}
	return asked
}

// SendClipboardToPhones sends this PC's clipboard text to every known phone.
func (s *Server) SendClipboardToPhones() (int, error) {
	text, aerr := s.clipboardText()
	ps := s.phones()
	if aerr != nil && aerr.code == http.StatusBadRequest && len(ps) > 0 { // no text: its image (PROTOCOL 41)
		ids := make([]string, len(ps))
		for i, d := range ps {
			ids[i] = d.ID
		}
		if sent, err := s.sendClipboardImageTo(model.OriginLocal, ids...); sent {
			return len(ps), nil
		} else if err != nil {
			return 0, err
		}
	}
	if aerr != nil {
		return 0, errors.New(aerr.msg)
	}
	for _, d := range ps {
		s.send(s.newMsg(model.MsgClipboard, d.ID, model.ClipboardBody{Text: text, Sensitive: s.sensitiveClip(text)}))
	}
	return len(ps), nil
}
