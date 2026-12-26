// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// One PC's sound on another (beside the shared mouse and keyboard, PROTOCOL 51): a video playing on the PC whose
// screen the mouse went to is heard on the PC the person sits at, through whatever that one plays on (its
// earphones). The listening PC is the HTTP client: GET /api/pc/listen gives what the other PC plays as 48 kHz stereo
// PCM16, the stream a phone's "listen" link gets (phonelink.go: 10 ms packets on a steady clock, never more than
// 200 ms behind). The other PC mutes its own speakers for as long as it runs.
//
// Who may: a paired PC holding the "listen" permission ("ask" is asked on the playing PC, once with "Always allow").
// The listening side keeps the list in ShareMouse.Sound and connects by itself whenever such a PC is online.

const (
	linkPCListen = "pclisten" // the hub's kind for a PC listening (never a phone's kind: no banner, its own rules)

	pcSoundRetry     = 2 * time.Second  // a stream that ended is asked for again this soon
	pcSoundRetryMax  = 20 * time.Second // … at most this far apart while it keeps failing
	pcSoundRefused   = time.Minute      // after a refusal: never a question on the other PC every few seconds
	pcSoundIdle      = 5 * time.Second  // nothing arrived for this long (silence is sent too): the stream is gone
	pcSoundFrame     = 4                // bytes in one frame of 48 kHz stereo PCM16
	pcSoundReadBytes = 3840             // 20 ms
)

// The states the dashboard shows for a PC whose sound should play here.
const (
	soundPlaying = "playing"
	soundWaiting = "waiting" // asking, or about to ask again
	soundOffline = "offline"
	soundRefused = "refused" // the other PC said no (its permission, or its person)
	soundCant    = "cant"    // the other PC can't capture what it plays, or plays this PC's sound itself
	soundUpdate  = "update"  // an Orbit there from before this
	soundNoOut   = "nooutput"
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/pc/listen", s.devSoft(auth.PermListen, s.pcListenStream))
		s.cfg.Watch(s.pcSoundConfig)
	})
}

// ---- the PC that plays -----------------------------------------------------------------------------------------

// pcListenStream: GET /api/pc/listen?mute=1 → audio/L16 of what this PC plays, until either side ends it.
func (s *Server) pcListenStream(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p == nil || p.Local || !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only another of your PCs plays this PC's sound")
		return
	}
	if aerr := s.linkCapable(model.LinkListen); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	// Two PCs playing each other's sound would each capture what the other sent: a loop that grows louder.
	if slices.Contains(s.cfg.Get().ShareMouse.Sound, p.DeviceID) {
		writeErr(w, http.StatusConflict, s.cfg.Name()+" already plays "+p.Name+"'s sound")
		return
	}
	if p.Can(auth.PermListen) == auth.Ask {
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(linkConsentWait))
	}
	if !s.allowed(p, auth.PermListen, linkDetail(model.LinkListen, cleanLabel(p.Name, 48))) {
		s.deny(w, p, auth.PermListen)
		return
	}
	s.listenServe(w, r, linkPCListen, false, r.URL.Query().Get("mute") == "1")
}

var pcSoundSaid sync.Map // {server, device} → said once this run

// pcSoundStarted tells the person at this PC that another PC plays its sound: once a run for each PC (the stream
// comes back by itself after every break, and a note each time would only be noise). No banner: unlike a phone
// somewhere else, this is the person's own PC beside this one, allowed here to do so.
func (s *Server) pcSoundStarted(p *auth.Peer) {
	type key struct {
		s  *Server
		id string
	}
	if _, said := pcSoundSaid.LoadOrStore(key{s, p.DeviceID}, true); said {
		return
	}
	s.notify(platform.Note{Security: true, Device: p.Name, Title: "Plays this PC's sound",
		Text: "This PC's speakers stay muted meanwhile. Turn it off on that PC under Settings → Mouse and keyboard."})
}

// pcSoundConfig ends a PC's stream when it is unpaired or its "listen" permission is no longer "allow".
func (s *Server) pcSoundConfig(old, new config.Config) {
	h := s.plink()
	for _, od := range old.Devices {
		if !auth.IsPC(od.Kind) {
			continue
		}
		nd, ok := new.Device(od.ID)
		if ok && (od.Perms[auth.PermListen] == nd.Perms[auth.PermListen] || nd.Perms[auth.PermListen] == auth.Allow) {
			continue
		}
		if h.stopLink(od.ID, linkPCListen, "") {
			logf("pc sound: %s stopped (unpaired, or its permission changed)", od.Name)
		}
	}
	if !slices.Equal(old.ShareMouse.Sound, new.ShareMouse.Sound) {
		for _, id := range new.ShareMouse.Sound { // this PC now plays that one's sound: it can't play this one's too
			h.stopLink(id, linkPCListen, "")
		}
		s.pcSoundKick()
	}
}

// ---- the PC that listens ---------------------------------------------------------------------------------------

type pcSoundHub struct {
	kick chan struct{}

	mu    sync.Mutex
	run   map[string]context.CancelFunc // PC id → its loop
	state map[string]string
}

var pcSoundHubs sync.Map // *Server → *pcSoundHub

func (s *Server) pcSound() *pcSoundHub {
	v, _ := pcSoundHubs.LoadOrStore(s, &pcSoundHub{kick: make(chan struct{}, 1), run: map[string]context.CancelFunc{}, state: map[string]string{}})
	return v.(*pcSoundHub)
}

// pcSoundAgain asks PC id again now, where it had refused.
func (s *Server) pcSoundAgain(id string) {
	h := s.pcSound()
	h.mu.Lock()
	if stop := h.run[id]; stop != nil && h.state[id] == soundRefused {
		stop()
		delete(h.run, id)
		delete(h.state, id)
	}
	h.mu.Unlock()
	s.pcSoundKick()
}

func (s *Server) pcSoundKick() {
	select {
	case s.pcSound().kick <- struct{}{}:
	default:
	}
}

// pcSoundState is what the dashboard shows for PC id ("" = its sound isn't asked for here).
func (s *Server) pcSoundState(id string) string {
	h := s.pcSound()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state[id]
}

func (s *Server) pcSoundSet(ctx context.Context, id, state string) {
	h := s.pcSound()
	h.mu.Lock()
	_, running := h.run[id]
	changed := running && ctx.Err() == nil && h.state[id] != state
	if changed {
		h.state[id] = state
	}
	h.mu.Unlock()
	if changed {
		logf("pc sound: %s: %s", s.pcSoundName(id), state)
		s.sharePublish()
	}
}

func (s *Server) pcSoundName(id string) string {
	if d, ok := s.cfg.Get().Device(id); ok && d.Name != "" {
		return d.Name
	}
	return id
}

// watchPCSound keeps one loop for every PC whose sound plays here (ShareMouse.Sound), until ctx ends.
func (s *Server) watchPCSound(ctx context.Context) {
	h := s.pcSound()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		cfg := s.cfg.Get()
		want := map[string]bool{}
		if !s.paused() {
			for _, id := range cfg.ShareMouse.Sound {
				if d, ok := cfg.Device(id); ok && auth.IsPC(d.Kind) && d.Agent() {
					want[id] = true
				}
			}
		}
		h.mu.Lock()
		for id, stop := range h.run {
			if !want[id] {
				stop()
				delete(h.run, id)
				delete(h.state, id)
			}
		}
		for id := range want {
			if _, ok := h.run[id]; !ok {
				lctx, cancel := context.WithCancel(ctx)
				h.run[id], h.state[id] = cancel, soundWaiting
				go s.pcSoundLoop(lctx, id)
			}
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			h.mu.Lock()
			for id, stop := range h.run {
				stop()
				delete(h.run, id)
			}
			h.mu.Unlock()
			return
		case <-h.kick:
		case <-t.C:
		}
	}
}

// pcSoundLoop plays PC id's sound for as long as it is wanted: it asks whenever the PC is online, and again after
// every end.
func (s *Server) pcSoundLoop(ctx context.Context, id string) {
	wait := pcSoundRetry
	for ctx.Err() == nil {
		state, played := soundOffline, false
		if dev, ok := s.pcSoundDevice(id); ok {
			state, played = s.pcSoundPlay(ctx, dev)
		}
		if ctx.Err() != nil {
			return
		}
		s.pcSoundSet(ctx, id, state)
		pause := wait
		switch {
		case state == soundRefused:
			pause = pcSoundRefused
		case played:
			wait, pause = pcSoundRetry, pcSoundRetry
		default:
			wait = min(wait*2, pcSoundRetryMax)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// pcSoundDevice is PC id as it is reached now (ok false: not online).
func (s *Server) pcSoundDevice(id string) (model.Device, bool) {
	if s.reg == nil {
		return model.Device{}, false
	}
	d, ok := s.reg.Device(id)
	return d, ok && d.Online && d.Host != ""
}

// pcSoundPlay runs one stream from dev into this PC's default output. It returns the state the stream ended in
// (never soundPlaying) and whether any sound was played.
func (s *Server) pcSoundPlay(ctx context.Context, dev model.Device) (state string, played bool) {
	if !s.hasOutput() {
		return soundNoOut, false
	}
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, agentURL(dev, "/api/pc/listen", url.Values{"mute": {"1"}}), nil)
	if err != nil {
		return soundOffline, false
	}
	// Until the answer's headers: the other PC may be asking its person (30 s).
	timer := time.AfterFunc(linkConsentWait, cancel)
	resp, err := s.opt.Client.Do(req)
	if !timer.Stop() || err != nil {
		if err == nil {
			resp.Body.Close()
		}
		return soundOffline, false
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusUnauthorized:
		return soundRefused, false
	case http.StatusConflict:
		return soundCant, false
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return soundUpdate, false
	default:
		return soundOffline, false
	}
	rate, ch := pcSoundFormat(resp.Header.Get("Content-Type"))
	if rate != audio.ListenRate || ch != audio.ListenChannels {
		return soundUpdate, false
	}
	var write func([]byte)
	if runtime.GOOS == "darwin" {
		out := &macPCOutput{ctx: rctx, state: func(state string) { s.pcSoundSet(rctx, dev.ID, state) }}
		defer out.stop()
		out.start()
		write = out.write
	} else {
		player, err := linkRender("", rate, ch)
		if err != nil {
			logf("pc sound: %s: this PC's output didn't open: %v", dev.Name, err)
			return soundNoOut, false
		}
		defer player.Stop()
		s.pcSoundSet(rctx, dev.ID, soundPlaying)
		go func() {
			select {
			case <-player.Done(): // the output went away
				cancel()
			case <-rctx.Done():
			}
		}()
		write = player.Write
	}
	began := time.Now()
	// Silence is sent too, so a stream that delivers nothing is a dead one: end it and ask again.
	idle := time.AfterFunc(pcSoundIdle, cancel)
	defer idle.Stop()
	buf := make([]byte, pcSoundReadBytes)
	var part []byte // a frame split between reads
	total := 0
	gain := 1.0 // the last gain applied (sharevolume.go)
	for {
		n, err := resp.Body.Read(buf)
		if err == nil && rctx.Err() != nil {
			n, err = 0, rctx.Err()
		}
		if n > 0 {
			idle.Reset(pcSoundIdle)
			b := append(part, buf[:n]...)
			whole := len(b) / pcSoundFrame * pcSoundFrame
			volApply(b[:whole], &gain, s.pcVolGain(dev.ID))
			write(b[:whole])
			part = append([]byte(nil), b[whole:]...)
			total += whole
		}
		if err != nil {
			why := "the stream ended"
			if err != io.EOF && ctx.Err() == nil {
				why = err.Error()
			}
			logf("pc sound: %s's sound stopped after %s (%s)", dev.Name, time.Since(began).Round(time.Second), why)
			return soundWaiting, total > 0
		}
	}
}

// pcSoundFormat reads rate and channels out of "audio/L16; rate=48000; channels=2" (0, 0: something else).
func pcSoundFormat(contentType string) (rate, channels int) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "audio/l16" {
		return 0, 0
	}
	rate, _ = strconv.Atoi(params["rate"])
	channels, _ = strconv.Atoi(params["channels"])
	return rate, channels
}

// pcSoundCheck is the list PUT /api/sharemouse may store: paired PCs only, each once.
func pcSoundCheck(cfg config.Config, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if d, ok := cfg.Device(id); ok && auth.IsPC(d.Kind) && d.Agent() && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
