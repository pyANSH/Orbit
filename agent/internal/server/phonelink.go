// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Phone ↔ PC media (PROTOCOL 29): a paired phone's mic into this PC's virtual cable, what this PC plays on the
// phone ("listen"), what the phone plays on this PC's speakers, and the phone's camera in a dashboard viewer.
// The phone is always the HTTP client. It asks for a link (POST /api/phone/link: the permission check, or a ticket
// this PC minted when its user started the link here), gets a stream id (single use, 30 s, bound to the phone) and
// opens the stream with it. Only paired phones and tablets; paired PCs get 403. Streams end when the phone closes
// them, when it or this PC presses Stop, when nothing arrives for linkIdle, when the phone is unpaired or its
// permission for the link is taken back, and when Orbit quits.

const (
	ticketTTL       = 2 * time.Minute  // a link this PC asked for waits this long for the phone
	streamTTL       = 30 * time.Second // a granted stream id
	linkIdle        = 10 * time.Second // an upload that delivers nothing this long ends (the camera sends a keep-alive every 2 s)
	linkWriteWait   = 5 * time.Second  // a listen / camera viewer write that takes longer ends the stream
	linkConsentWait = 75 * time.Second // write deadline while an "ask" prompt (30 s) is up
	listenPacket    = 10 * time.Millisecond
	listenMaxQueue  = 20 // packets (200 ms): never queued beyond this; older audio is dropped
	listenKeep      = 2  // packets kept when the queue overflows
	outputCacheTTL  = 10 * time.Second
	maxLinkReq      = 4 << 10
)

// readerWait is how long a stopped upload waits for its reader (its read deadline has passed); tests shorten it.
var readerWait = 2 * time.Second

// The audio package, as variables so tests can fake it.
var (
	linkRender     = audio.StartRender
	linkLoopback   = audio.StartLoopback
	linkPCLoopback = audio.StartPCLoopback
	linkLoopbackOK = audio.LoopbackAvailable
	linkHasOutput  = audio.HasOutput
)

type linkTicket struct {
	phone, kind string
	exp         time.Time
}

type linkGrant struct {
	id   string
	exp  time.Time
	low  bool
	mute bool // listen: mute this PC's speakers while it runs (listenmute.go)
	tick bool // granted by a ticket (the user at this PC started it)
}

type activeLink struct {
	key   string
	seq   uint64
	since time.Time
	low   bool
	muted bool   // listen: holds this PC's speakers muted (listenmute.go; endpointMute.mu)
	stop  func() // ends it at once; any goroutine, more than once
}

type linkHub struct {
	mu       sync.Mutex
	seq      uint64
	tickets  map[string]linkTicket // ticket hash →
	grants   map[string]linkGrant  // phone \x00 kind → the latest granted stream (one per phone and kind)
	active   map[string]*activeLink
	pcStarts map[string]*activeLink // PC listeners still opening capture
	errs     map[string]string      // phone \x00 kind → why the link last ended or was refused
	cams     map[string]*camRelay   // phone → its running camera stream

	outAt  time.Time // HasOutput cache (the island asks every few seconds)
	output bool
}

var linkHubs sync.Map // *Server → *linkHub

func (s *Server) plink() *linkHub {
	v, _ := linkHubs.LoadOrStore(s, &linkHub{tickets: map[string]linkTicket{}, grants: map[string]linkGrant{},
		active: map[string]*activeLink{}, pcStarts: map[string]*activeLink{}, errs: map[string]string{}, cams: map[string]*camRelay{}})
	return v.(*linkHub)
}

func linkKey(phone, kind string) string { return phone + "\x00" + kind }

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m := s.mux
		m.Handle("GET /api/phone/link", s.dev("", s.getPhoneLink))
		m.Handle("POST /api/phone/link", s.dev("", s.postPhoneLink)) // per kind (or a ticket), checked inside
		m.Handle("POST /api/phone/link/mic", s.dev("", s.phoneMicStream))
		m.Handle("POST /api/phone/link/speakers", s.dev("", s.phoneSpeakersStream))
		m.Handle("GET /api/phone/link/listen", s.dev("", s.phoneListenStream))
		m.Handle("POST /api/phone/link/listen/mute", s.dev("", s.postListenMute))
		m.Handle("POST /api/phone/link/camera", s.dev("", s.phoneCameraStream))
		m.Handle("DELETE /api/phone/link/{kind}", s.dev("", s.deletePhoneLink))
		m.Handle("GET /api/devices/{id}/link", s.localOnly(s.getDeviceLink))
		m.Handle("POST /api/devices/{id}/link", s.localOnly(s.postDeviceLink))
		m.Handle("DELETE /api/devices/{id}/link/{kind}", s.localOnly(s.deleteDeviceLink))
		m.Handle("GET /api/devices/{id}/camera", s.localOnly(s.getDeviceCamera))
		s.cfg.Watch(s.phoneLinkConfig)
	})
}

// phoneLinkStream: an open-ended upload the body size limit doesn't apply to (each handler bounds what it reads).
func phoneLinkStream(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/phone/link/mic", "/api/phone/link/speakers", "/api/phone/link/camera":
		return true
	}
	return false
}

func isPhoneKind(kind string) bool { return kind == "phone" || kind == "tablet" }

// linkPhone: the peer is a paired phone or tablet (not this PC's session, not a PC, not a watch).
func linkPhone(p *auth.Peer) bool { return p != nil && !p.Local && isPhoneKind(p.Kind) }

// linkPerm is the PC-side permission of a kind ("" = the camera: only with a ticket); ok = a known kind.
func linkPerm(kind string) (perm string, ok bool) {
	switch kind {
	case model.LinkMic:
		return auth.PermMic, true
	case model.LinkListen:
		return auth.PermListen, true
	case model.LinkSpeakers:
		return auth.PermMedia, true
	case model.LinkCamera:
		return "", true
	}
	return "", false
}

// linkFormat is the stream's PCM16 format (0/0 = video).
func linkFormat(kind string, low bool) (rate, channels int) {
	switch kind {
	case model.LinkMic:
		return 16000, 1
	case model.LinkSpeakers:
		return 48000, 2
	case model.LinkListen:
		if low {
			return audio.ListenLowRate, audio.ListenLowChannels
		}
		return audio.ListenRate, audio.ListenChannels
	}
	return 0, 0
}

func (s *Server) hasOutput() bool {
	if s.opt.Demo {
		return false
	}
	h := s.plink()
	now := time.Now()
	h.mu.Lock()
	if now.Sub(h.outAt) < outputCacheTTL {
		out := h.output
		h.mu.Unlock()
		return out
	}
	h.mu.Unlock()
	out := linkHasOutput()
	h.mu.Lock()
	h.outAt, h.output = now, out
	h.mu.Unlock()
	return out
}

func (s *Server) loopbackOK() bool { return !s.opt.Demo && linkLoopbackOK() }

// linkCapable: this PC can carry kind (409 with what to do otherwise).
func (s *Server) linkCapable(kind string) *apiError {
	name := s.cfg.Name()
	switch kind {
	case model.LinkMic:
		if id, _ := s.virtualMic(); id == "" {
			return &apiError{http.StatusConflict, cableHint(name)}
		}
	case model.LinkListen:
		if !s.loopbackOK() {
			return &apiError{http.StatusConflict, name + " can't share what it plays (Windows and Mac only)"}
		}
	case model.LinkSpeakers:
		if !s.hasOutput() {
			return &apiError{http.StatusConflict, name + " has no speakers to play on"}
		}
	}
	return nil
}

// ---- tickets and stream grants ----------------------------------------------------------------------------

// prune drops expired tickets and grants. Caller holds h.mu.
func (h *linkHub) prune(now time.Time) {
	for k, t := range h.tickets {
		if !now.Before(t.exp) {
			delete(h.tickets, k)
		}
	}
	for k, g := range h.grants {
		if !now.Before(g.exp) {
			delete(h.grants, k)
		}
	}
}

// mintTicket replaces any ticket for phone and kind with a new one (single use, ticketTTL).
func (h *linkHub) mintTicket(phone, kind string, now time.Time) string {
	tok := auth.NewToken()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(now)
	for k, t := range h.tickets {
		if t.phone == phone && t.kind == kind {
			delete(h.tickets, k)
		}
	}
	h.tickets[auth.HashToken(tok)] = linkTicket{phone: phone, kind: kind, exp: now.Add(ticketTTL)}
	delete(h.errs, linkKey(phone, kind))
	return tok
}

// useTicket consumes a ticket; it must be alive and minted for this phone and kind. A ticket shown for another
// phone or kind is burnt too.
func (h *linkHub) useTicket(tok, phone, kind string, now time.Time) bool {
	if tok == "" || len(tok) > 128 {
		return false
	}
	key := auth.HashToken(tok)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(now)
	t, ok := h.tickets[key]
	if !ok {
		return false
	}
	delete(h.tickets, key)
	return t.phone == phone && t.kind == kind
}

// grant mints the stream id for phone and kind (replacing an unused one).
func (h *linkHub) grant(phone, kind string, low, mute, tick bool, now time.Time) string {
	id := auth.NewToken()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(now)
	h.grants[linkKey(phone, kind)] = linkGrant{id: id, exp: now.Add(streamTTL), low: low, mute: mute, tick: tick}
	return id
}

// useGrant consumes the stream id for phone and kind.
func (h *linkHub) useGrant(id, phone, kind string, now time.Time) (linkGrant, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(now)
	k := linkKey(phone, kind)
	g, ok := h.grants[k]
	if !ok || id == "" || subtle.ConstantTimeCompare([]byte(id), []byte(g.id)) != 1 {
		return linkGrant{}, false
	}
	delete(h.grants, k)
	return g, true
}

// waiting: this PC asked for the link (or granted it) and the phone hasn't connected yet.
func (h *linkHub) waiting(phone, kind string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(now)
	if _, ok := h.grants[linkKey(phone, kind)]; ok {
		return true
	}
	for _, t := range h.tickets {
		if t.phone == phone && t.kind == kind {
			return true
		}
	}
	return false
}

// forget drops what was asked or granted for phone and kind ("" = every kind); reports whether anything was.
func (h *linkHub) forget(phone, kind string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	any := false
	for k, t := range h.tickets {
		if t.phone == phone && (kind == "" || t.kind == kind) {
			delete(h.tickets, k)
			any = true
		}
	}
	for _, kd := range model.LinkKinds {
		if kind == "" || kd == kind {
			if _, ok := h.grants[linkKey(phone, kd)]; ok {
				delete(h.grants, linkKey(phone, kd))
				any = true
			}
		}
	}
	return any
}

// ---- running links ----------------------------------------------------------------------------------------

// begin registers a running link, ending the one it replaces.
func (h *linkHub) begin(phone, kind string, low bool, now time.Time, stop func()) *activeLink {
	h.mu.Lock()
	l, old := h.beginLocked(linkKey(phone, kind), low, now, stop)
	h.mu.Unlock()
	if old != nil {
		old.stop()
	}
	return l
}

func (h *linkHub) beginLocked(key string, low bool, now time.Time, stop func()) (*activeLink, *activeLink) {
	h.seq++
	l := &activeLink{key: key, seq: h.seq, since: now, low: low, stop: stop}
	old := h.active[key]
	h.active[key] = l
	delete(h.errs, key)
	return l, old
}

// end unregisters l (if it is still the running one) and remembers why it ended ("" = on purpose).
func (h *linkHub) end(phone, kind string, l *activeLink, why string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.active[linkKey(phone, kind)] == l {
		delete(h.active, linkKey(phone, kind))
		if why != "" {
			h.errs[linkKey(phone, kind)] = why
		}
	}
}

// stopLink ends the running link of phone and kind, if any, and reports whether there was one.
func (h *linkHub) stopLink(phone, kind, why string) bool {
	h.mu.Lock()
	key := linkKey(phone, kind)
	pending := h.pcStarts[key]
	delete(h.pcStarts, key)
	l := h.active[key]
	if l != nil {
		delete(h.active, key)
		if why != "" {
			h.errs[key] = why
		}
	}
	h.mu.Unlock()
	if pending != nil {
		pending.stop()
	}
	if l != nil {
		l.stop()
	}
	return l != nil || pending != nil
}

func (h *linkHub) running(phone, kind string) (*activeLink, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l, ok := h.active[linkKey(phone, kind)]
	return l, ok
}

// endPhone ends every link of phone and forgets its tickets, grants and errors (unpaired).
func (s *Server) endPhone(phone, why string) {
	h := s.plink()
	for _, kind := range model.LinkKinds {
		h.stopLink(phone, kind, why)
	}
	h.forget(phone, "")
	h.mu.Lock()
	for _, kind := range model.LinkKinds {
		delete(h.errs, linkKey(phone, kind))
	}
	h.mu.Unlock()
}

// StopPhoneLinks ends every phone link (quit).
func (s *Server) StopPhoneLinks() {
	h := s.plink()
	h.mu.Lock()
	all := make([]*activeLink, 0, len(h.active))
	for k, l := range h.pcStarts {
		all = append(all, l)
		delete(h.pcStarts, k)
	}
	for k, l := range h.active {
		all = append(all, l)
		delete(h.active, k)
	}
	h.mu.Unlock()
	for _, l := range all {
		l.stop()
	}
	speakerMute.restore() // Orbit quits: never leave this PC muted, even if a listen handler is slow to return
}

// phoneLinkConfig ends links when their phone is unpaired or its permission for them is narrowed (allow → ask or
// deny, ask → deny). Granted, not yet opened streams and tickets of such a phone are dropped too.
func (s *Server) phoneLinkConfig(old, new config.Config) {
	for _, od := range old.Devices {
		if !isPhoneKind(od.Kind) {
			continue
		}
		nd, ok := new.Device(od.ID)
		if !ok {
			s.endPhone(od.ID, "")
			continue
		}
		for _, kind := range model.LinkKinds {
			perm, _ := linkPerm(kind)
			if perm == "" || od.Perms[perm] == nd.Perms[perm] || nd.Perms[perm] == auth.Allow {
				continue
			}
			h := s.plink()
			h.forget(od.ID, kind)
			if h.stopLink(od.ID, kind, "Stopped: "+od.Name+"'s permission changed") {
				logf("phone link: %s %s stopped (permission changed)", od.Name, kind)
			}
		}
	}
}

// ---- phone → PC -------------------------------------------------------------------------------------------

// getPhoneLink: GET /api/phone/link → what this PC can do and the calling phone's decisions.
func (s *Server) getPhoneLink(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones use media links")
		return
	}
	_, cable := s.virtualMic()
	h := s.plink()
	active := []string{}
	for _, kind := range model.LinkKinds {
		if _, ok := h.running(p.DeviceID, kind); ok {
			active = append(active, kind)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cable": cable, "loopback": s.loopbackOK(), "speakers": s.hasOutput(),
		"perms":  map[string]auth.Decision{"mic": p.Can(auth.PermMic), "listen": p.Can(auth.PermListen), "media": p.Can(auth.PermMedia)},
		"active": active, "webcam": s.webcamInfo()})
}

// linkDetail is what the consent prompt says about a link.
func linkDetail(kind, phone string) string {
	switch kind {
	case model.LinkMic:
		return "Use " + phone + "'s microphone as a microphone on this PC (" + cableMicName() + ")"
	case model.LinkListen:
		return "Play what this PC plays on " + phone
	case model.LinkSpeakers:
		return "Play " + phone + "'s sound on this PC's speakers"
	case model.LinkCamera:
		return webcamDetail(phone)
	}
	return ""
}

// postPhoneLink: POST /api/phone/link {"kind","ticket"?,"low"?,"mute"?,"webcam"?} →
// {"stream","kind","rate","channels","mic"?,"webcam"?}.
func (s *Server) postPhoneLink(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones open media links")
		return
	}
	var in struct {
		Kind   string `json:"kind"`
		Ticket string `json:"ticket"`
		Low    bool   `json:"low"`
		Mute   bool   `json:"mute"` // listen: mute this PC's speakers while the phone listens
		// listen: the phone's current Bluetooth media output (PROTOCOL 29.7)
		Out     string `json:"out"`
		OutName string `json:"outName"`
		Webcam  bool   `json:"webcam"` // camera: be this PC's webcam (webcam.go), the only camera a phone starts itself
	}
	r.Body = http.MaxBytesReader(baseWriter(w), r.Body, maxLinkReq)
	if !decode(w, r, &in) {
		return
	}
	perm, known := linkPerm(in.Kind)
	if !known {
		writeErr(w, http.StatusBadRequest, "unknown kind")
		return
	}
	if aerr := s.linkCapable(in.Kind); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	h, now := s.plink(), s.opt.Now()
	tick := in.Ticket != ""
	webcam := in.Kind == model.LinkCamera && in.Webcam && !tick
	if webcam {
		if aerr := s.webcamCapable(); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		perm = auth.PermMic
	}
	switch {
	case tick:
		if !h.useTicket(in.Ticket, p.DeviceID, in.Kind, now) {
			writeErr(w, http.StatusForbidden, "that request from "+s.cfg.Name()+" expired or isn't for this phone")
			return
		}
	case perm == "":
		writeErr(w, http.StatusForbidden, "the camera only opens when "+s.cfg.Name()+"'s dashboard asks for it")
		return
	default:
		if p.Can(perm) == auth.Ask {
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(linkConsentWait))
		}
		if !s.allowed(p, perm, linkDetail(in.Kind, cleanLabel(p.Name, 48))) {
			h.mu.Lock()
			h.errs[linkKey(p.DeviceID, in.Kind)] = "Not allowed on this PC"
			h.mu.Unlock()
			writeErr(w, http.StatusForbidden, permMessage(p, perm))
			return
		}
	}
	if in.Kind == model.LinkListen && (in.Out != "" || in.OutName != "") && s.loopbackOK() {
		if name, direct := s.listenDirect(p.DeviceID, in.Out, cleanLabel(in.OutName, 64)); direct {
			writeJSON(w, http.StatusOK, map[string]any{"kind": in.Kind, "direct": true, "output": name})
			return
		}
	}
	low := in.Low && in.Kind == model.LinkListen
	if webcam {
		s.webcam().setWant(p.DeviceID, true)
	}
	id := h.grant(p.DeviceID, in.Kind, low, in.Mute && in.Kind == model.LinkListen, tick, s.opt.Now())
	rate, ch := linkFormat(in.Kind, low)
	out := map[string]any{"stream": id, "kind": in.Kind, "rate": rate, "channels": ch}
	if in.Kind == model.LinkMic {
		_, out["mic"] = s.virtualMic()
	}
	if in.Kind == model.LinkCamera && s.webcam().wants(p.DeviceID) {
		out["webcam"] = platform.WebcamName
	}
	writeJSON(w, http.StatusOK, out)
}

// takeStream checks the caller and consumes ?stream= for kind (403 otherwise).
func (s *Server) takeStream(w http.ResponseWriter, r *http.Request, kind string) (linkGrant, bool) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones open media links")
		return linkGrant{}, false
	}
	g, ok := s.plink().useGrant(r.URL.Query().Get("stream"), p.DeviceID, kind, s.opt.Now())
	if !ok {
		writeErr(w, http.StatusForbidden, "unknown or expired stream — ask with POST /api/phone/link first")
		return linkGrant{}, false
	}
	return g, true
}

// upload reads a streamed request body in chunks of whole frames (frame bytes) until it ends, nothing arrives for
// linkIdle, or the link is stopped; each chunk goes to sink, which must not block for long. It returns why it
// ended ("" = the body ended or the link was stopped on purpose) and whether this PC stopped it.
type uploadStop struct {
	mu      sync.Mutex
	stopped bool
	rc      *http.ResponseController
	cancel  context.CancelFunc
	writes  bool // a download (listen): unblock a write in progress too
}

func (u *uploadStop) stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return
	}
	u.stopped = true
	u.cancel()
	u.rc.SetReadDeadline(time.Now()) // unblocks a read in progress
	if u.writes {
		u.rc.SetWriteDeadline(time.Now())
	}
}

// arm sets the idle deadline for the next read unless the link was stopped.
func (u *uploadStop) arm() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return false
	}
	u.rc.SetReadDeadline(time.Now().Add(linkIdle))
	return true
}

// finish makes a later stop do nothing: the request is over.
func (u *uploadStop) finish() { u.mu.Lock(); defer u.mu.Unlock(); u.stopped = true }

func (u *uploadStop) wasStopped() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.stopped }

// pcmUpload runs a mic / speakers upload into player.
func (s *Server) pcmUpload(w http.ResponseWriter, r *http.Request, kind string, g linkGrant, frame int, player audio.Player) {
	p := peerOf(r)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Time{}) // the answer comes when the body ends
	u := &uploadStop{rc: rc, cancel: cancel}
	h := s.plink()
	link := h.begin(p.DeviceID, kind, g.low, s.opt.Now(), u.stop)
	logf("phone link: %s %s started", p.Name, kind)
	chunks := make(chan []byte, 16)
	readErr := make(chan error, 1)
	go func() {
		defer close(chunks)
		buf := make([]byte, 8192)
		var part []byte // a frame split between reads
		for u.arm() {
			n, err := r.Body.Read(buf)
			if n > 0 {
				b := append(part, buf[:n]...)
				whole := len(b) / frame * frame
				out := make([]byte, whole)
				copy(out, b[:whole])
				part = append([]byte(nil), b[whole:]...)
				select {
				case chunks <- out:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()
	why := ""
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-player.Done():
			why = "The sound device on this PC went away"
			break loop
		case b, ok := <-chunks:
			if !ok {
				break loop
			}
			if len(b) > 0 {
				player.Write(b)
			}
		}
	}
	cancel()
	select { // the reader ends at once: its read deadline has passed (or the body ended)
	case err := <-readErr:
		if err != nil && !errors.Is(err, io.EOF) && !u.wasStopped() && why == "" {
			why = "The phone's stream stopped (" + nonEmpty(netErrWord(err), "connection lost") + ")"
		}
	case <-time.After(readerWait):
	}
	h.end(p.DeviceID, kind, link, why)
	logf("phone link: %s %s ended", p.Name, kind)
	if u.wasStopped() {
		w.Header().Set("Connection", "close")
	}
	ok(w)
}

// netErrWord says what ended a read in one word, for the dashboard.
func netErrWord(err error) string {
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) && ne.Timeout() {
		return "nothing arrived for " + strconv.Itoa(int(linkIdle/time.Second)) + " s"
	}
	return ""
}

// phoneMicStream: POST /api/phone/link/mic?stream=… body 16 kHz mono PCM16LE → the virtual cable.
func (s *Server) phoneMicStream(w http.ResponseWriter, r *http.Request) {
	g, ok := s.takeStream(w, r, model.LinkMic)
	if !ok {
		return
	}
	id, name := s.virtualMic()
	if id == "" {
		writeErr(w, http.StatusConflict, cableHint(s.cfg.Name()))
		return
	}
	player, err := audioPlayback(id)
	if err != nil {
		logf("phone link: mic playback: %v", err)
		writeErr(w, http.StatusInternalServerError, "couldn't play into "+name)
		return
	}
	defer player.Stop()
	defer audioCableMic(id)() // apps that follow the default microphone hear the phone
	s.pcmUpload(w, r, model.LinkMic, g, 2, player)
}

// phoneSpeakersStream: POST /api/phone/link/speakers?stream=… body 48 kHz stereo PCM16LE → the default output.
func (s *Server) phoneSpeakersStream(w http.ResponseWriter, r *http.Request) {
	g, ok := s.takeStream(w, r, model.LinkSpeakers)
	if !ok {
		return
	}
	if s.opt.Demo {
		writeErr(w, http.StatusConflict, "demo mode")
		return
	}
	player, err := linkRender("", 48000, 2)
	if err != nil {
		logf("phone link: speakers: %v", err)
		writeErr(w, http.StatusConflict, s.cfg.Name()+" couldn't open its speakers")
		return
	}
	defer player.Stop()
	s.pcmUpload(w, r, model.LinkSpeakers, g, 4, player)
}

// pcmPacer holds captured PCM between the capture thread and the network: at most listenMaxQueue packets; when
// more piles up (the network or the capture clock ran ahead) it keeps only the newest listenKeep packets.
type pcmPacer struct {
	mu     sync.Mutex
	buf    []byte
	packet int // bytes in one 10 ms packet
	drops  int
	padded uint64 // bytes supplied by the pacer, owned by the writer
}

func (q *pcmPacer) push(b []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.buf = append(q.buf, b...)
	if len(q.buf) > listenMaxQueue*q.packet {
		keep := listenKeep * q.packet
		q.buf = append(q.buf[:0], q.buf[len(q.buf)-keep:]...)
		q.drops++
	}
}

// take returns n packets: queued audio first, silence for the rest.
func (q *pcmPacer) take(n int) []byte {
	out := make([]byte, n*q.packet)
	q.mu.Lock()
	m := copy(out, q.buf)
	q.padded += uint64(len(out) - m)
	q.buf = append(q.buf[:0], q.buf[m:]...)
	q.mu.Unlock()
	return out
}

// trim keeps at most n packets (after the network stalled: what is older would only add delay).
func (q *pcmPacer) trim(n int) {
	q.mu.Lock()
	if keep := n * q.packet; len(q.buf) > keep {
		q.buf = append(q.buf[:0], q.buf[len(q.buf)-keep:]...)
	}
	q.mu.Unlock()
}

// phoneListenStream: GET /api/phone/link/listen?stream=… → PCM16LE of what this PC plays, 10 ms packets on a
// steady clock (silence when nothing plays), never more than 200 ms behind.
func (s *Server) phoneListenStream(w http.ResponseWriter, r *http.Request) {
	g, ok := s.takeStream(w, r, model.LinkListen)
	if !ok {
		return
	}
	if !s.loopbackOK() {
		writeErr(w, http.StatusConflict, s.cfg.Name()+" can't share what it plays (Windows only)")
		return
	}
	if g.mute {
		defer listenAway()() // runs after the speakers are unmuted (PROTOCOL 29.7)
	}
	s.listenServe(w, r, model.LinkListen, g.low, g.mute)
}

// listenServe streams what this PC plays to the caller until it ends: a phone's listen link (kind LinkListen), or
// another of the owner's PCs playing this PC's sound (linkPCListen, pcsound.go). mute: this PC's speakers are
// muted for as long as it runs.
func (s *Server) listenServe(w http.ResponseWriter, r *http.Request, kind string, low, mute bool) {
	p := peerOf(r)
	phone := kind == model.LinkListen
	rate, ch := linkFormat(model.LinkListen, low)
	q := &pcmPacer{packet: rate * ch * 2 * int(listenPacket/time.Millisecond) / 1000}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var dm audio.Downmixer
	openPC := linkPCLoopback
	open := func() (audio.Stream, error) {
		if kind == linkPCListen {
			return openPC(func(b []byte) {
				if ctx.Err() == nil {
					q.push(b)
				}
			})
		}
		return linkLoopback(func(b []byte) {
			if low {
				b = dm.Downmix(b)
			}
			q.push(b)
		})
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	u := &uploadStop{rc: rc, cancel: cancel, writes: true}
	h := s.plink()
	var (
		link    *activeLink
		capture audio.Stream
		err     error
	)
	if phone {
		capture, err = open()
		if err == nil {
			link = h.begin(p.DeviceID, kind, low, s.opt.Now(), u.stop)
		}
	} else {
		capture, link, err = h.startPCCapture(ctx, p.DeviceID, u, open, s.opt.Now)
	}
	if err != nil {
		if !phone && ctx.Err() != nil {
			return
		}
		logf("phone link: loopback: %v", err)
		writeErr(w, http.StatusConflict, s.cfg.Name()+" couldn't capture what it plays")
		return
	}
	if !phone {
		defer s.pcMicFollow(ctx, p)() // only a registered listener owns a microphone
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "audio/L16; rate="+strconv.Itoa(rate)+"; channels="+strconv.Itoa(ch))
	hdr.Set("Cache-Control", "no-store")
	defer s.listenMute(link, false) // every way out restores this PC's speakers (StopPhoneLinks too)
	ended := capture.Done()
	pc, windowsPC := capture.(pcCapture)
	if windowsPC && !phone {
		ended = nil
		var follow func(pcCapture) bool
		if mute {
			follow = func(c pcCapture) bool {
				return s.holdListenMute(link, c.OutputID(), func() bool { return pcCaptureLive(ctx, c) })
			}
			if follow(pc) {
				hdr.Set("X-Orbit-Muted", "1")
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			keepPCCapture(ctx, pc, q, open, follow)
		}()
		defer func() {
			cancel()
			<-done
			logf("pc sound: padded_frames=%d", q.padded/4)
		}()
	} else {
		defer capture.Stop()
		if mute && s.listenMute(link, true) {
			hdr.Set("X-Orbit-Muted", "1")
		}
	}
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	if phone {
		logf("phone link: %s listening", p.Name)
		s.listenStarted(p.DeviceID)
	} else {
		logf("pc sound: %s plays this PC's sound (speakers here muted: %v)", p.Name, mute && hdr.Get("X-Orbit-Muted") == "1")
		s.pcSoundStarted(p)
	}
	why := ""
	tick := time.NewTicker(listenPacket)
	defer tick.Stop()
	start, sent := time.Now(), 0
	nextReport := int(time.Minute / listenPacket)
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ended:
			why = "This PC's sound capture stopped"
			break loop
		case <-tick.C:
		}
		due := int(time.Since(start)/listenPacket) + 1 - sent
		if due <= 0 {
			continue
		}
		if due > listenMaxQueue { // the network fell behind: skip what is late instead of queueing it
			sent += due - 1
			due = 1
			q.trim(listenKeep)
		}
		u.mu.Lock()
		if u.stopped {
			u.mu.Unlock()
			break
		}
		rc.SetWriteDeadline(time.Now().Add(linkWriteWait))
		u.mu.Unlock()
		if _, err := w.Write(q.take(due)); err != nil {
			if !u.wasStopped() && ctx.Err() == nil {
				why = "The phone stopped receiving"
				if !phone {
					why = "The other PC stopped receiving"
				}
			}
			break
		}
		rc.Flush()
		sent += due
		if windowsPC && sent >= nextReport {
			logf("pc sound: padded_frames=%d", q.padded/4)
			nextReport = sent + int(time.Minute/listenPacket)
		}
	}
	h.end(p.DeviceID, kind, link, why)
	if phone {
		s.updateBanner() // the banner drops this phone
		logf("phone link: %s stopped listening", p.Name)
	} else {
		logf("pc sound: %s stopped playing this PC's sound%s", p.Name, map[bool]string{true: " (" + why + ")"}[why != ""])
	}
}

// deletePhoneLink: DELETE /api/phone/link/{kind} — the phone's own Stop (or its refusal of a link this PC asked for).
func (s *Server) deletePhoneLink(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones use media links")
		return
	}
	kind := r.PathValue("kind")
	if _, known := linkPerm(kind); !known {
		writeErr(w, http.StatusBadRequest, "unknown kind")
		return
	}
	h := s.plink()
	asked := h.forget(p.DeviceID, kind)
	if !h.stopLink(p.DeviceID, kind, "") && asked {
		h.mu.Lock()
		why := cleanLabel(p.Name, 48) + " didn't start it"
		if kind == model.LinkCamera {
			switch r.URL.Query().Get("reason") {
			case "permission":
				why = "Allow camera access for Orbithread in iPhone Settings."
			case "background":
				why = openIPhone
			case "busy":
				why = "The iPhone camera is already in use."
			case "disabled":
				why = "Turn on Phone microphone and camera in Orbithread on iPhone."
			}
		}
		h.errs[linkKey(p.DeviceID, kind)] = why
		h.mu.Unlock()
	}
	ok(w)
}

// ---- this PC's dashboard and island -----------------------------------------------------------------------

// linkTarget is the paired phone {id} (404 otherwise).
func (s *Server) linkTarget(w http.ResponseWriter, r *http.Request) (config.Device, bool) {
	d, found := s.cfg.Get().Device(r.PathValue("id"))
	if !found || d.Agent() || !isPhoneKind(d.Kind) {
		writeErr(w, http.StatusNotFound, "not a paired phone")
		return config.Device{}, false
	}
	return d, true
}

// getDeviceLink: GET /api/devices/{id}/link → {"cable","loopback","links":{kind:{on,waiting,since?,error?,low?}}}.
func (s *Server) getDeviceLink(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	h, now := s.plink(), s.opt.Now()
	links := map[string]map[string]any{}
	for _, kind := range model.LinkKinds {
		st := map[string]any{"on": false, "waiting": h.waiting(d.ID, kind, now)}
		if l, on := h.running(d.ID, kind); on {
			st["on"], st["waiting"], st["since"] = true, false, l.since.UTC()
			if l.low {
				st["low"] = true
			}
		}
		h.mu.Lock()
		if e := h.errs[linkKey(d.ID, kind)]; e != "" {
			st["error"] = e
		}
		h.mu.Unlock()
		if kind == model.LinkCamera {
			on, why := s.webcamOf(d.ID)
			st["webcam"] = on
			if why != "" && st["error"] == nil {
				st["error"] = why
			}
		}
		links[kind] = st
	}
	_, cable := s.virtualMic()
	writeJSON(w, http.StatusOK, map[string]any{"cable": cable, "loopback": s.loopbackOK(), "links": links,
		"webcam": s.webcamInfo()})
}

// linkStart is what POST /api/devices/{id}/link asks.
type linkStart struct {
	Kind   string `json:"kind"`
	Op     string `json:"op"`
	Low    bool   `json:"low"`
	Facing string `json:"facing"`
	On     *bool  `json:"on"`
	Webcam bool   `json:"webcam"` // camera: be this PC's webcam (webcam.go)
}

// startLink mints a ticket and asks the phone to start kind (the user at this PC wants it).
func (s *Server) startLink(phone, kind string, in linkStart) *apiError {
	d, _ := s.reg.Device(phone)
	if strings.EqualFold(d.OS, "ios") {
		switch {
		case kind == model.LinkMic:
			return &apiError{http.StatusConflict, "Start the microphone on this PC's page in Orbithread on iPhone."}
		case kind == model.LinkListen:
			return &apiError{http.StatusConflict, "Start listening on this PC's page in Orbithread on iPhone."}
		case kind != model.LinkCamera:
			return &apiError{http.StatusConflict, "Orbithread on iPhone doesn't support this audio link."}
		case d.Off:
			return &apiError{http.StatusConflict, "Turn on Orbithread on iPhone."}
		case d.IOS != nil && !d.IOS.Foreground:
			return &apiError{http.StatusConflict, openIPhone}
		case d.IOS != nil && !d.IOS.CameraEnabled:
			return &apiError{http.StatusConflict, "Turn on Phone microphone and camera in Orbithread on iPhone."}
		case d.IOS != nil && d.IOS.Camera == "denied":
			return &apiError{http.StatusConflict, "Allow camera access for Orbithread in iPhone Settings."}
		}
	}
	if aerr := s.linkCapable(kind); aerr != nil {
		return aerr
	}
	if in.Facing != "" && in.Facing != "front" && in.Facing != "back" {
		return &apiError{http.StatusBadRequest, "facing is front or back"}
	}
	webcam := in.Webcam && kind == model.LinkCamera
	if webcam {
		if aerr := s.webcamCapable(); aerr != nil {
			return aerr
		}
	}
	if kind == model.LinkCamera {
		on, _ := s.webcamOf(phone) // watching the webcam's camera leaves it the webcam
		s.webcam().setWant(phone, webcam || on)
	}
	tok := s.plink().mintTicket(phone, kind, s.opt.Now())
	body := model.MediaLinkBody{Kind: kind, Op: "start", Ticket: tok, Low: in.Low && kind == model.LinkListen}
	if kind == model.LinkCamera {
		body.Facing, body.Webcam = in.Facing, webcam
		if webcam && in.Facing == "" {
			body.Facing = "front" // a call shows the person
		}
	}
	m := withOrigin(s.newMsg(model.MsgMediaLink, phone, body), model.OriginLocal)
	s.send(m)
	if d.IOS != nil {
		s.opt.After(iPhonePickupWait, func() {
			if !s.inbox.withdraw(phone, m.ID) {
				return
			}
			h := s.plink()
			h.mu.Lock()
			defer h.mu.Unlock()
			key := auth.HashToken(tok)
			if _, ok := h.tickets[key]; ok {
				delete(h.tickets, key)
				h.errs[linkKey(phone, kind)] = openIPhone
			}
		})
	}
	logf("phone link: asked a phone to start %s", kind)
	return nil
}

// postDeviceLink: POST /api/devices/{id}/link {"kind","op":"start"|"switch"|"torch"|"webcam","low"?,"facing"?,"on"?,
// "webcam"?}.
func (s *Server) postDeviceLink(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	var in linkStart
	if !decode(w, r, &in) {
		return
	}
	if _, known := linkPerm(in.Kind); !known {
		writeErr(w, http.StatusBadRequest, "unknown kind")
		return
	}
	switch in.Op {
	case "start":
		if aerr := s.startLink(d.ID, in.Kind, in); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "waiting": true})
		return
	case "switch", "torch", "webcam":
	default:
		writeErr(w, http.StatusBadRequest, "op is start, switch, torch or webcam")
		return
	}
	if in.Kind != model.LinkCamera {
		writeErr(w, http.StatusBadRequest, in.Op+" is for the camera")
		return
	}
	if _, on := s.plink().running(d.ID, model.LinkCamera); !on {
		writeErr(w, http.StatusConflict, "the camera isn't running")
		return
	}
	if in.Op == "webcam" { // the running camera becomes this PC's webcam, or no longer is: the phone needn't know
		s.setWebcam(w, d.ID, in.On)
		return
	}
	body := model.MediaLinkBody{Kind: model.LinkCamera, Op: in.Op}
	switch {
	case in.Op == "switch" && in.Facing != "front" && in.Facing != "back":
		writeErr(w, http.StatusBadRequest, "facing is front or back")
		return
	case in.Op == "switch":
		body.Facing = in.Facing
	case in.On == nil:
		writeErr(w, http.StatusBadRequest, "torch needs on")
		return
	default:
		body.On = in.On
	}
	s.send(withOrigin(s.newMsg(model.MsgMediaLink, d.ID, body), model.OriginLocal))
	ok(w)
}

// setWebcam makes the phone's running camera this PC's webcam or takes it away again.
func (s *Server) setWebcam(w http.ResponseWriter, phone string, on *bool) {
	switch {
	case on == nil:
		writeErr(w, http.StatusBadRequest, "webcam needs on")
		return
	case *on:
		if aerr := s.webcamCapable(); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		s.webcam().setWant(phone, true)
		if err := s.webcamPhone(phone); err != nil {
			s.webcam().setWant(phone, false)
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
	default:
		s.webcam().setWant(phone, false)
		s.webcamStop(phone, "")
	}
	ok(w)
}

// deleteDeviceLink: DELETE /api/devices/{id}/link/{kind} — ends the link here at once and tells the phone.
func (s *Server) deleteDeviceLink(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	kind := r.PathValue("kind")
	if _, known := linkPerm(kind); !known {
		writeErr(w, http.StatusBadRequest, "unknown kind")
		return
	}
	h := s.plink()
	h.forget(d.ID, kind)
	h.stopLink(d.ID, kind, "")
	h.mu.Lock()
	delete(h.errs, linkKey(d.ID, kind))
	h.mu.Unlock()
	s.send(withOrigin(s.newMsg(model.MsgMediaLink, d.ID, model.MediaLinkBody{Kind: kind, Op: "stop"}), model.OriginLocal))
	ok(w)
}

// handoffTarget is what the island's menu offers for the device whose media shows: this PC's media → listen on
// the paired phone seen most recently (online); a paired phone's media → its sound on this PC's speakers.
func (s *Server) handoffTarget(id string, devs []model.Device) (kind string, phone model.Device) {
	cfg := s.cfg.Get()
	paired := func(d model.Device) bool {
		rec, ok := cfg.Device(d.ID)
		return ok && !rec.Agent() && isPhoneKind(rec.Kind) && d.Source == "report" && d.Online && !strings.EqualFold(d.OS, "ios")
	}
	for _, d := range devs {
		if d.ID != id {
			continue
		}
		switch {
		case d.Source == "self":
			if !s.loopbackOK() {
				return "", model.Device{}
			}
			var best model.Device
			var bestAt time.Time
			for _, o := range devs {
				if !paired(o) {
					continue
				}
				var at time.Time
				if o.LastSeen != nil {
					at = *o.LastSeen
				}
				if best.ID == "" || at.After(bestAt) {
					best, bestAt = o, at
				}
			}
			if best.ID != "" {
				return model.LinkListen, best
			}
		case paired(d) && s.hasOutput():
			return model.LinkSpeakers, d
		}
		break
	}
	return "", model.Device{}
}

// withHandoff sets the island item's handoff menu entry.
func (s *Server) withHandoff(it *platform.MediaIslandItem, devs []model.Device) *platform.MediaIslandItem {
	if it == nil {
		return nil
	}
	switch kind, phone := s.handoffTarget(it.DeviceID, devs); kind {
	case model.LinkListen:
		it.Handoff = "Play on " + cleanLabel(phone.Name, 32)
	case model.LinkSpeakers:
		it.Handoff = "Play on this PC"
		if goos == "darwin" {
			it.Handoff = "Play on this Mac"
		}
	}
	return it
}

// islandHandoff runs the island's handoff entry for deviceID's media.
func (s *Server) islandHandoff(deviceID string) {
	kind, phone := s.handoffTarget(deviceID, s.reg.Snapshot(false))
	if kind == "" {
		return
	}
	if aerr := s.startLink(phone.ID, kind, linkStart{Kind: kind, Op: "start"}); aerr != nil {
		logf("media island: handoff: %s", aerr.msg)
	}
}
