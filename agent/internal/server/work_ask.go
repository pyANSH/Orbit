// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/voice"
)

// Heavy work on another paired PC (PROTOCOL 61): this computer as the one that asks. Everything it sends goes through
// workTransport, which knows two ways and no other:
//
//   - the home network: the address discovery found for that very PC a moment ago, on a network the person trusts,
//     over TLS with both ends pinned (lanpeers.go);
//   - Tailscale: an address of the tailnet whose node is the one the PC was paired on, and, before any sound or text,
//     only while Tailscale says that packets go straight between the two devices and not through a relay, asked right
//     before each send (workDirect). Tailscale may still change the way while a stretch is on it; it encrypts it end to
//     end either way.
//
// Any other address (a name, the internet, a private address discovery didn't confirm, this computer itself) is refused
// before a connection is opened, and an answer that redirects is an error. When the helper can't be reached the work is
// done here (work_read.go).

var (
	errWorkAddr   = errors.New("not reachable over your home network or Tailscale")
	errWorkRelay  = errors.New("Tailscale reaches it only through a relay now, so nothing is sent to it")
	errWorkSilent = errors.New("it isn't answering")
	errWorkOff    = errors.New("not paired, or paired one way only")
)

const (
	workDialWait = 3 * time.Second
	workLook     = 4 * time.Second // how long asking a device what it offers may take
	workEvery    = 30 * time.Second
	workFresh    = 70 * time.Second // an offer older than this is asked for again before it's used
	workDown     = time.Minute      // a device that failed isn't tried again until then
	workBeat     = time.Second      // … and while a reading runs there, it's asked this often whether it's still there
	workMisses   = 3                // … and taken for lost after so many in a row without an answer
	workColdWait = 15 * time.Second // more time for a reading that waits for the model to load there
	workAnswer   = 1 << 20          // the most an answer to a reading holds
)

// The parts tests replace.
var (
	// workBeatAsk asks a device that reads something whether it's still there.
	workBeatAsk = func(s *Server, ctx context.Context, id string) (o workOffer, err error) {
		err = s.workDo(ctx, http.MethodGet, id, workPath, "", nil, 64<<10, &o)
		return o, err
	}
	workDial = (&net.Dialer{Timeout: workDialWait}).DialContext
	// workDirect: packets to ip go straight to that device now.
	workDirect = func(s *Server, ctx context.Context, ip netip.Addr) bool {
		s.setup.invalidate() // now, not a few seconds ago
		st, err := s.tsStatus(ctx)
		if err != nil || st == nil {
			return false
		}
		for _, n := range st.Peers {
			if n.Has(ip.String()) {
				return n.Direct
			}
		}
		return false
	}
)

// workAsker is what this computer knows of the devices it may ask.
type workAsker struct {
	mu    sync.Mutex
	peers map[string]*workPeer
	last  map[string]workLast // kind → where its last job ran
	here  *workOffer          // this computer as the others see it, for Automatic (watchWork)
	tr    *http.Transport
	kick  chan struct{}
}

// workPeer is a paired PC as a helper.
type workPeer struct {
	offer  workOffer
	at     time.Time // when offer came
	rtt    time.Duration
	via    string // "lan" or "tailscale"
	direct bool
	err    string    // why it can't be used now ("" = it can, if offer says so)
	down   time.Time // it failed: not tried until then
	used   time.Time // it last did a job: its speech model is loaded
	denied bool      // its person doesn't allow this computer
}

// workLast is where a kind's last job ran.
type workLast struct {
	Device string    `json:"device"` // its id ("" = here)
	Name   string    `json:"name"`
	At     time.Time `json:"at"`
	Ms     int       `json:"ms,omitempty"`
	Why    string    `json:"why,omitempty"` // it ran here although another device was chosen: why
}

func (s *Server) workAsks() *workAsker { return &s.work().ask }

// ---- the guard -----------------------------------------------------------------------------------------------------

// workWay checks that host is device id's own address on the home network or in the tailnet, and says which.
func (s *Server) workWay(ctx context.Context, id, host string) (via string, ip netip.Addr, err error) {
	d, ok := s.cfg.Get().Device(id)
	if !ok || !d.Agent() || d.OutToken == "" {
		return "", ip, errWorkOff
	}
	ip, err = netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return "", ip, errWorkAddr
	}
	ip = ip.Unmap()
	if IsTailscale(ip) {
		idn, err := s.gate.Lookup(ctx, ip)
		if err != nil || idn == nil || d.NodeID == "" || idn.NodeID != d.NodeID {
			return "", ip, errWorkAddr
		}
		return "tailscale", ip, nil
	}
	if p, _, ok := s.lanPeerAt(host); ok && p.ID == id {
		return "lan", ip, nil
	}
	return "", ip, errWorkAddr
}

// workTransport carries requests to one device, by the two ways only.
type workTransport struct {
	s  *Server
	id string
}

func (t workTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	refuse := func(err error) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	if req.URL.Scheme != "http" {
		return refuse(errWorkAddr)
	}
	via, ip, err := t.s.workWay(req.Context(), t.id, req.URL.Hostname())
	if err != nil {
		return refuse(err)
	}
	if via == "lan" {
		resp, handled, err := t.s.lanRoundTrip(req)
		if !handled { // it left the network since: never any other way
			return refuse(errWorkAddr)
		}
		return resp, err
	}
	d, _ := t.s.cfg.Get().Device(t.id)
	tok, ok := t.s.unprotect(d.OutToken)
	if !ok {
		return refuse(errWorkOff)
	}
	// sound and text are in the body; a job's output is in the answer
	if (req.Body != nil && req.Body != http.NoBody || pathUnder(req.URL.Path, jobsPath)) && !workDirect(t.s, req.Context(), ip) {
		return refuse(errWorkRelay)
	}
	r2 := req.Clone(req.Context())
	r2.Header.Set("Authorization", "Bearer "+tok)
	return t.s.workTailnet().RoundTrip(r2)
}

// workTailnet is the plain transport inside Tailscale (which encrypts it): no proxy, and it connects to tailnet
// addresses only.
func (s *Server) workTailnet() *http.Transport {
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tr == nil {
		a.tr = &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 6, IdleConnTimeout: 90 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				ap, err := netip.ParseAddrPort(addr)
				if err != nil || !IsTailscale(ap.Addr()) {
					return nil, errWorkAddr
				}
				return workDial(ctx, network, addr)
			}}
	}
	return a.tr
}

// workDo asks device id: the answer is read into out (nil: not read). Its refusal is the error (workRefused).
func (s *Server) workDo(ctx context.Context, method, id, path, contentType string, body []byte, most int64, out any) error {
	resp, err := s.workSend(ctx, method, id, path, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > most {
		return errors.New("its answer is too long")
	}
	return json.Unmarshal(b, out)
}

// workRefused is a helper's refusal: it answered, and won't.
type workRefused struct {
	code int
	why  string
}

func (e workRefused) Error() string { return e.why }

// workSend sends a request to device id and returns its answer when that is a yes (2xx), else its refusal as an error.
func (s *Server) workSend(ctx context.Context, method, id, path, contentType string, body []byte) (*http.Response, error) {
	if s.reg == nil || s.opt.Demo {
		return nil, errWorkOff
	}
	d, ok := s.reg.Device(id)
	if !ok || d.Host == "" || d.Source == "self" {
		return nil, errWorkAddr
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.peerURL(d, path), rd)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	c := &http.Client{Transport: workTransport{s, id}, CheckRedirect: noRedirects}
	resp, err := c.Do(req)
	if errors.Is(err, errWorkRelay) && body != nil { // idle, Tailscale has no way at all yet: ask it something, then look again
		if p := s.workLookAt(ctx, id); p.direct {
			req.Body = io.NopCloser(bytes.NewReader(body))
			resp, err = c.Do(req)
		}
	}
	if errors.Is(err, errWorkRelay) && pathUnder(path, jobsPath) { // likewise; what it answers doesn't matter
		s.workDo(ctx, http.MethodGet, id, workPath, "", nil, 64<<10, nil)
		resp, err = c.Do(req)
	}
	if err != nil {
		if u, ok := errors.AsType[*url.Error](err); ok {
			err = u.Err // without the address
		}
		return nil, err
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
	why := strings.TrimSpace(e.Error)
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		why = "its Orbithread is too old for this: update it"
	case why == "":
		why = fmt.Sprintf("it answered %d", resp.StatusCode)
	}
	return nil, workRefused{resp.StatusCode, clip(why, 200)}
}

// ---- what the devices offer ----------------------------------------------------------------------------------------

// workPaired are the paired PCs this computer can ask at all (ids).
func (s *Server) workPaired() []config.Device {
	var out []config.Device
	for _, d := range s.cfg.Get().Devices {
		if d.Agent() && d.OutToken != "" {
			out = append(out, d)
		}
	}
	return out
}

// workLookAt asks device id what it offers, and keeps the answer.
func (s *Server) workLookAt(ctx context.Context, id string) workPeer {
	ctx, cancel := context.WithTimeout(ctx, workLook)
	defer cancel()
	p := workPeer{at: time.Now()}
	d, ok := s.reg.Device(id)
	if !ok || !d.Online || d.Host == "" {
		p.err = "off or away"
	} else if via, ip, err := s.workWay(ctx, id, d.Host); err != nil {
		p.err = err.Error()
	} else {
		p.via = via
		t0 := time.Now()
		switch err := s.workDo(ctx, http.MethodGet, id, workPath, "", nil, 64<<10, &p.offer); {
		case errors.Is(err, context.DeadlineExceeded):
			p.err = "it isn't answering"
		case err != nil:
			p.err = err.Error()
			no, ok := errors.AsType[workRefused](err)
			p.denied = ok && no.code == http.StatusForbidden
		default:
			p.rtt = max(time.Millisecond, time.Since(t0)-workLoadTook)
			// asked just now, so Tailscale has a way to it: straight, or through a relay
			if p.direct = via == "lan" || workDirect(s, ctx, ip); !p.direct {
				p.err = errWorkRelay.Error()
			} else if !p.offer.Allowed && !p.offer.Asks {
				p.err = nonEmpty(p.offer.Why, "it doesn't do heavy work for this computer")
			}
		}
	}
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.peers == nil {
		a.peers = map[string]*workPeer{}
	}
	if old := a.peers[id]; old != nil {
		p.used = old.used
		if p.down = old.down; old.denied && p.err == "" && s.winPeer(id) {
			p.down = time.Time{} // it was refused, and is allowed now: no need to wait
		}
		if p.err != "" && old.via != "" {
			p.offer.Models = old.offer.Models // what it had, for the list
		}
	}
	a.peers[id] = &p
	return p
}

// workLoadTook is how long a helper watches its processor before it answers (platform.LoadNow): not the network's time.
const workLoadTook = 250 * time.Millisecond

// workLookAll asks every paired PC, side by side, and looks at this computer.
func (s *Server) workLookAll(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() {
		o := s.workHere()
		a := s.workAsks()
		a.mu.Lock()
		a.here = &o
		a.mu.Unlock()
		c := s.cfg.Get().Voice
		for _, kind := range workKindsOn { // how fast this one is, once
			if m := workModelFor(c, kind); kind != config.WorkPrompts && kind != config.WorkJobs && c.Work.Effective(kind) == config.WorkAuto && m != config.SpeechLight {
				s.workMeasure(m)
			}
		}
	})
	for _, d := range s.workPaired() {
		wg.Go(func() { s.workLookAt(ctx, d.ID) })
	}
	wg.Wait()
}

// watchWork keeps the offers fresh while some heavy work may run on another device.
func (s *Server) watchWork(ctx context.Context) {
	a := s.workAsks()
	a.mu.Lock()
	if a.kick == nil {
		a.kick = make(chan struct{}, 1)
	}
	kick := a.kick
	a.mu.Unlock()
	workClaudeSweep()
	t := time.NewTicker(workEvery)
	defer t.Stop()
	for {
		if s.cfg.Get().Voice.Work.Away() && s.workRest() == "" && !s.paused() {
			s.workLookAll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

// workKick has the offers asked for now.
func (s *Server) workKick() {
	a := s.workAsks()
	a.mu.Lock()
	k := a.kick
	a.mu.Unlock()
	if k != nil {
		voicePoke(k)
	}
}

// workKnown is what is known of device id (false: nothing yet).
func (s *Server) workKnown(id string) (workPeer, bool) {
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.peers[id]; p != nil {
		return *p, true
	}
	return workPeer{}, false
}

// workFailed keeps device id out for workDown.
func (s *Server) workFailed(id string) {
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.peers == nil {
		a.peers = map[string]*workPeer{}
	}
	p := a.peers[id]
	if p == nil {
		p = &workPeer{}
		a.peers[id] = p
	}
	p.down = time.Now().Add(workDown)
}

// workRan notes where a kind's job ran.
func (s *Server) workRan(kind, id string, ms int, why string) {
	name := s.cfg.Name()
	if id != "" {
		d, _ := s.cfg.Get().Device(id)
		name = d.Name
	}
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.peers[id]; p != nil {
		p.used, p.down = time.Now(), time.Time{}
	}
	if a.last == nil {
		a.last = map[string]workLast{}
	}
	a.last[kind] = workLast{Device: id, Name: name, At: s.opt.Now().UTC(), Ms: ms, Why: why}
}

// workCan lists the devices to ask for kind now, the one to try first in front (none: it's done here). Where kind runs
// is the Processing device, or kind's own choice (config.VoiceWork.Effective). One chosen by hand is the only one: the
// person didn't choose the others.
func (s *Server) workCan(kind string) []string {
	where := s.cfg.Get().Voice.Work.Effective(kind)
	if where == config.WorkHere || s.opt.Demo {
		return nil
	}
	if where == config.WorkAuto {
		return s.workAuto(workAs(kind))
	}
	a := s.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.peers[where]; p != nil && time.Now().Before(p.down) {
		return nil
	}
	return []string{where}
}

// ---- asking for a reading ------------------------------------------------------------------------------------------

func workQuery(model, lang, kind string) string {
	q := url.Values{"use": {kind}}
	if model != "" {
		q.Set("model", model)
	}
	if lang != "" {
		q.Set("lang", lang)
	}
	return "?" + q.Encode()
}

// workWarm tells device id that sound for model is about to come.
func (s *Server) workWarm(id, model, lang, kind string) error {
	ctx, cancel := context.WithTimeout(context.Background(), workLook)
	defer cancel()
	return s.workDo(ctx, http.MethodPost, id, workPath+"/ready"+workQuery(model, lang, kind), "", []byte{}, 0, nil)
}

// workAs is the kind a device is asked for: a phone's recording is read as a meeting.
func workAs(kind string) string {
	if kind == config.WorkPhoneMeetings {
		return config.WorkMeetings
	}
	return kind
}

// workRead has device id read samples.
func (s *Server) workRead(ctx context.Context, id, model, lang, kind string, samples []float32) (workReading, error) {
	pcm := workPCM(samples)
	defer clear(pcm)
	var out workReading
	err := s.workDo(ctx, http.MethodPost, id, workPath+"/read"+workQuery(model, lang, workAs(kind)), "application/octet-stream", pcm, workAnswer, &out)
	return out, err
}

// workPCM is samples as 16-bit little-endian PCM.
func workPCM(samples []float32) []byte {
	b := make([]byte, 2*len(samples))
	for i, x := range samples {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(max(-32768, min(32767, math.Round(float64(x)*32768))))))
	}
	return b
}

// workWait is the longest a reading of n samples on device p may take before it's read elsewhere. That the device is
// still there is watched meanwhile (workAlive), so this only ends a reading that is slow beyond hope.
func workWait(p workPeer, kind, model string, n int) time.Duration {
	est := 0
	for _, m := range p.offer.Models {
		if m.ID == model && m.Ms > 0 {
			est = m.Ms
			break
		}
		if m.Ms > 0 && (est == 0 || m.Ms < est) {
			est = m.Ms
		}
	}
	if est == 0 {
		est = 2000
	}
	d := 3 * time.Duration(est) * time.Millisecond * time.Duration(max(10*voice.Rate, n)) / (10 * voice.Rate)
	if time.Since(p.used) > workKeep-time.Minute {
		d += workColdWait
	}
	if workAs(kind) == config.WorkMeetings { // nobody waits for it: it may stand behind the device's own work
		d = 2*d + 10*time.Second
	}
	return min(max(3*time.Second, d)+p.rtt, 60*time.Second)
}

// workAlive ends a reading (stop) when device id takes this computer's work no more, or is silent workMisses times in a
// row (a busy processor or a short gap in the Wi-Fi isn't the end): it's asked every workBeat until ctx ends.
func (s *Server) workAlive(ctx context.Context, id string, stop context.CancelCauseFunc) {
	for misses := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(workBeat):
		}
		pctx, cancel := context.WithTimeout(ctx, 2*workBeat)
		o, err := workBeatAsk(s, pctx, id)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if _, ok := errors.AsType[workRefused](err); !ok {
				if misses++; misses < workMisses {
					continue
				}
				err = errWorkSilent
			}
			stop(err)
			return
		case !o.Allowed && !o.Asks:
			stop(errors.New(nonEmpty(o.Why, "it takes no work now")))
			return
		}
		misses = 0
	}
}

// workPermHere is the permission a device needs to use this computer, for the list in Settings.
func workPermHere(d config.Device) auth.Decision { return peerFor(d).Can(auth.PermWork) }
