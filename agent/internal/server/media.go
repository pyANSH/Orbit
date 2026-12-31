// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// PROTOCOL 22: now playing, media controls and audio output.
//
//	POST /api/media                       dev(media)  control this PC's media session
//	GET  /api/audio/outputs               dev(media)  this PC's playback devices
//	PUT  /api/audio/output                dev(media)  switch the default playback device (enumerated ids only)
//	POST /api/devices/{id}/media          local session or a paired phone: phone targets get a media_control Msg;
//	                                      this PC / other agents (relayed with our token) from the local session only
//	GET|PUT /api/devices/{id}/audio/outputs|output   local: this PC, or another agent (relayed)

// Injectable for tests.
var (
	mediaNow        = platform.NowPlaying
	mediaDo         = platform.MediaControl
	audioOutputs    = audio.Outputs
	audioSetOutput  = audio.SetOutput
	audioOutputName = audio.OutputName
)

const (
	mediaTTL    = 2 * time.Second // the session is read at most this often (Status, /api/devices)
	artRetries  = 3               // a track without art is asked again this often (apps often set it late)…
	artRetry    = 4 * time.Second // …at most this often
	maxSeek     = 24 * time.Hour
	relayWait   = 5 * time.Second
	maxOutputID = 512
)

type mediaState struct {
	fetch    sync.Mutex // one reader of the media session at a time
	mu       sync.Mutex // guards the fields below
	at       time.Time  // when cur was read (zero = stale)
	cur      *model.Media
	artKey   string // the track the cached art belongs to (platform.MediaInfo.Key)
	art      string
	cover    []byte // the same in full, and its id
	coverID  string
	artMiss  int       // reads of artKey that found no art
	artAt    time.Time // the last of them
	lastErr  string    // the read failure logged last ("" = the last read worked)
	demo     *demoPlayer
	demoOut  string // demo: the default output id
	demoOuts map[string]string
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/media", s.dev(auth.PermMedia, s.postMedia))
		s.mux.Handle("GET /api/audio/outputs", s.dev(auth.PermMedia, s.getOutputs))
		s.mux.Handle("PUT /api/audio/output", s.dev(auth.PermMedia, s.putOutput))
		s.mux.Handle("POST /api/devices/{id}/media", s.dev("", s.deviceMedia)) // callers checked inside
		s.mux.Handle("GET /api/devices/{id}/audio/outputs", s.localOnly(s.deviceOutputs))
		s.mux.Handle("PUT /api/devices/{id}/audio/output", s.localOnly(s.deviceOutput))
	})
}

// ---- now playing --------------------------------------------------------------------------------------

// nowPlaying is this PC's media for Status (nil = nothing has a media session). The session is read at most
// every 2 s and only when someone asks for the status; art is read only when the track changes.
func (s *Server) nowPlaying() *model.Media {
	if s.opt.Demo {
		return s.demoMedia()
	}
	m := &s.media
	m.fetch.Lock()
	defer m.fetch.Unlock()
	now := s.opt.Now()
	m.mu.Lock()
	if !m.at.IsZero() && now.Sub(m.at) < mediaTTL && !now.Before(m.at) {
		cur := cloneMedia(m.cur)
		m.mu.Unlock()
		return cur
	}
	key := m.artKey
	saver := s.saverOn()
	switch {
	case saver:
		key = platform.ArtSkip // Orbit power saver: no cover art is read (orbitsaver.go)
	case m.art == "" && m.artMiss > 0 && m.artMiss <= artRetries && now.Sub(m.artAt) >= artRetry:
		key = "" // no art yet for this track (or reading it failed): read it again, a few times
	}
	m.mu.Unlock()

	info, err := mediaNow(key)
	var cur *model.Media
	if err == nil && info != nil {
		m.mu.Lock()
		if info.ArtRead {
			if info.Key() != m.artKey {
				m.artMiss = 0
			}
			m.artKey, m.art, m.cover, m.coverID = info.Key(), info.Art, info.Cover, ""
			if len(m.cover) > 0 {
				m.coverID = lookID(m.cover)
			}
			if info.Art == "" {
				m.artMiss, m.artAt = m.artMiss+1, now
			}
		}
		art, cover := "", ""
		if m.artKey == info.Key() && !saver {
			art, cover = m.art, m.coverID
		}
		m.mu.Unlock()
		cur = toMedia(info, art, now)
		cur.Cover, cur.Output = cover, audioOutputName()
	}
	// The same failure is logged once, not on every poll (a player that doesn't answer fills the log otherwise).
	why := ""
	if err != nil && !errors.Is(err, platform.ErrUnsupported) {
		why = err.Error()
	}
	m.mu.Lock()
	again := why == m.lastErr
	m.cur, m.at, m.lastErr = cur, now, why
	m.mu.Unlock()
	if why != "" && !again {
		logf("media: %s", why)
	}
	return cloneMedia(cur)
}

// toMedia converts a platform reading; a playing position is moved forward to now (At = now).
func toMedia(n *platform.MediaInfo, art string, now time.Time) *model.Media {
	pos, at := n.Position, n.At
	if at.IsZero() || at.After(now) {
		at = now
	}
	if n.State == model.MediaPlaying {
		pos += now.Sub(at)
		at = now
	}
	if n.Duration > 0 {
		pos = min(pos, n.Duration)
	}
	return &model.Media{App: n.App, Title: n.Title, Artist: n.Artist, Album: n.Album, State: n.State,
		PositionMs: max(pos, 0).Milliseconds(), DurationMs: n.Duration.Milliseconds(), At: at.UTC(),
		CanPrev: n.CanPrev, CanNext: n.CanNext, CanSeek: n.CanSeek && n.Duration > 0, Art: art}
}

func cloneMedia(m *model.Media) *model.Media {
	if m == nil {
		return nil
	}
	c := *m
	return &c
}

// staleMedia makes the next Status read the session again (after a control or an output switch).
func (s *Server) staleMedia() {
	s.media.mu.Lock()
	s.media.at = time.Time{}
	s.media.mu.Unlock()
	s.devicesChanged()
}

// ---- controls -----------------------------------------------------------------------------------------

// checkMedia validates a media request; phone targets also take volume and output_picker.
func checkMedia(req model.MediaRequest, phone bool) *apiError {
	switch {
	case slices.Contains(model.MediaActions, req.Action):
	case phone && req.Action == model.MediaOutputPicker:
	case phone && req.Action == model.MediaVolume:
		if req.Value == nil || *req.Value < 0 || *req.Value > 100 {
			return &apiError{http.StatusBadRequest, "value must be between 0 and 100"}
		}
	default:
		return &apiError{http.StatusBadRequest, "unknown media action"}
	}
	if req.Action == model.MediaSeek && (req.PositionMs == nil || *req.PositionMs < 0 || *req.PositionMs > maxSeek.Milliseconds()) {
		return &apiError{http.StatusBadRequest, "seek needs positionMs"}
	}
	return nil
}

func (s *Server) postMedia(w http.ResponseWriter, r *http.Request) {
	var req model.MediaRequest
	if !decode(w, r, &req) {
		return
	}
	if aerr := s.runMedia(req); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	ok(w)
}

// runMedia controls this PC's media session.
func (s *Server) runMedia(req model.MediaRequest) *apiError {
	if aerr := checkMedia(req, false); aerr != nil {
		return aerr
	}
	var pos time.Duration
	if req.PositionMs != nil {
		pos = time.Duration(*req.PositionMs) * time.Millisecond
	}
	switch {
	case s.opt.Demo:
		return s.demoControl(req.Action, pos)
	case s.opt.DryRun:
		logf("dry-run: media %s", req.Action)
		return nil
	}
	s.markOrbitMedia() // the play-start this causes isn't the user's (docs/SYNC.md 3)
	err := mediaDo(req.Action, pos)
	s.staleMedia()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, platform.ErrUnsupported):
		return &apiError{http.StatusNotImplemented, "not supported on this machine"}
	case errors.Is(err, platform.ErrNoMedia):
		return &apiError{http.StatusConflict, "Nothing is playing on " + s.cfg.Name()}
	}
	logf("media %s: %v", req.Action, err)
	return &apiError{http.StatusBadGateway, "Couldn't " + strings.ReplaceAll(req.Action, "_", "/") + ": " + err.Error()}
}

// deviceMedia: POST /api/devices/{id}/media. A phone target gets a media_control message in its inbox (from
// the local session or another paired phone); this PC and other agents only from the local session.
func (s *Server) deviceMedia(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	var req model.MediaRequest
	if !decode(w, r, &req) {
		return
	}
	dev, found := s.reg.Device(r.PathValue("id"))
	if !found {
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	}
	if dev.Source == "report" {
		if !p.Local && auth.IsPC(p.Kind) {
			writeErr(w, http.StatusForbidden, "only this PC's dashboard and paired phones control a phone's media here")
			return
		}
		if !p.Local && !s.permit(w, r, auth.PermMedia, "control media on "+dev.Name) {
			return
		}
		s.phoneMedia(w, r, dev, req)
		return
	}
	if !p.Local {
		writeErr(w, http.StatusForbidden, "only available on this PC")
		return
	}
	switch {
	case dev.Source == "self":
		if aerr := s.runMedia(req); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		ok(w)
	case !dev.Agent || dev.Note == "not paired":
		writeErr(w, http.StatusBadRequest, "device cannot run this action")
	case s.opt.Demo:
		if aerr := checkMedia(req, false); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		ok(w)
	default:
		if aerr := checkMedia(req, false); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		body, _ := json.Marshal(req)
		s.relay(w, r.Context(), dev, http.MethodPost, "/api/media", body)
	}
}

// phoneMedia queues media_control for a paired phone (PROTOCOL 22.2); the phone applies it to its MediaSession.
func (s *Server) phoneMedia(w http.ResponseWriter, r *http.Request, dev model.Device, req model.MediaRequest) {
	if aerr := checkMedia(req, true); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if !s.pairedPhone(dev.ID) {
		writeErr(w, http.StatusBadRequest, dev.Name+" isn't paired with this PC")
		return
	}
	if dev.Media == nil && req.Action != model.MediaVolume && req.Action != model.MediaOutputPicker {
		writeErr(w, http.StatusConflict, "Nothing is playing on "+dev.Name)
		return
	}
	body := model.MediaRequest{Action: req.Action, PositionMs: req.PositionMs, Value: req.Value}
	if !s.opt.Demo {
		ttl, _ := r.Context().Value(pressTTLKey{}).(time.Duration) // the Mac island's presses (0 = the usual)
		s.sendFor(s.newMsgFor(r, model.MsgMediaControl, dev.ID, body), ttl)
	}
	ok(w)
}

// ---- audio outputs ------------------------------------------------------------------------------------

type outputsResponse struct {
	Outputs []model.AudioOutput `json:"outputs"`
}

func (s *Server) outputs() ([]model.AudioOutput, error) {
	if s.opt.Demo {
		return s.demoOutputs(), nil
	}
	outs, err := audioOutputs()
	if err != nil {
		return nil, err
	}
	res := make([]model.AudioOutput, 0, len(outs))
	for _, o := range outs {
		res = append(res, model.AudioOutput{ID: o.ID, Name: o.Name, Default: o.Default})
	}
	return res, nil
}

func (s *Server) getOutputs(w http.ResponseWriter, r *http.Request) {
	outs, err := s.outputs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't list audio devices: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, outputsResponse{Outputs: outs})
}

type outputRequest struct {
	ID string `json:"id"`
}

func (s *Server) putOutput(w http.ResponseWriter, r *http.Request) {
	var in outputRequest
	if !decode(w, r, &in) {
		return
	}
	if aerr := s.setOutput(in.ID); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	ok(w)
}

// setOutput switches the default playback device to id, which must be one of the enumerated outputs.
func (s *Server) setOutput(id string) *apiError {
	if strings.TrimSpace(id) == "" || len(id) > maxOutputID {
		return &apiError{http.StatusBadRequest, "id is required"}
	}
	outs, err := s.outputs()
	if err != nil {
		return &apiError{http.StatusInternalServerError, "couldn't list audio devices: " + err.Error()}
	}
	i := slices.IndexFunc(outs, func(o model.AudioOutput) bool { return o.ID == id })
	if i < 0 {
		return &apiError{http.StatusBadRequest, "unknown audio device"}
	}
	if s.opt.Demo {
		s.media.mu.Lock()
		s.media.demoOut = id
		s.media.mu.Unlock()
		return nil
	}
	if err := audioSetOutput(id); err != nil {
		logf("audio: output %s: %v", id, err)
		return &apiError{http.StatusInternalServerError, "couldn't switch the output: " + err.Error()}
	}
	logf("audio: output is now %s", outs[i].Name)
	s.staleMedia()
	return nil
}

// deviceOutputs / deviceOutput: the dashboard's view of another agent's outputs (relayed) or this PC's.
func (s *Server) deviceOutputs(w http.ResponseWriter, r *http.Request) {
	dev, aerr := s.outputTarget(r.PathValue("id"))
	switch {
	case aerr != nil:
		writeErr(w, aerr.code, aerr.msg)
	case dev.Source == "self" || s.opt.Demo:
		s.getOutputs(w, r)
	default:
		s.relay(w, r.Context(), dev, http.MethodGet, "/api/audio/outputs", nil)
	}
}

func (s *Server) deviceOutput(w http.ResponseWriter, r *http.Request) {
	var in outputRequest
	if !decode(w, r, &in) {
		return
	}
	dev, aerr := s.outputTarget(r.PathValue("id"))
	switch {
	case aerr != nil:
		writeErr(w, aerr.code, aerr.msg)
	case dev.Source == "self" || s.opt.Demo:
		if aerr := s.setOutput(in.ID); aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		ok(w)
	case strings.TrimSpace(in.ID) == "" || len(in.ID) > maxOutputID:
		writeErr(w, http.StatusBadRequest, "id is required")
	default:
		body, _ := json.Marshal(in)
		s.relay(w, r.Context(), dev, http.MethodPut, "/api/audio/output", body)
	}
}

func (s *Server) outputTarget(id string) (model.Device, *apiError) {
	dev, found := s.reg.Device(id)
	switch {
	case !found:
		return dev, &apiError{http.StatusNotFound, "unknown device"}
	case dev.Source == "self":
		return dev, nil
	case !dev.Agent || dev.Note == "not paired":
		return dev, &apiError{http.StatusBadRequest, "only PCs running Orbithread switch outputs from here"}
	}
	return dev, nil
}

// relay sends a request to another agent as this PC (the client adds our token) and passes its JSON answer on.
func (s *Server) relay(w http.ResponseWriter, ctx context.Context, dev model.Device, method, path string, body []byte) {
	if dev.Host == "" {
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	}
	ctx, cancel := s.askWait(ctx, w, dev.ID, relayWait)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	u := "http://" + net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))) + path
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.opt.Client.Do(req)
	if errors.Is(err, errNotPaired) {
		writeErr(w, http.StatusBadGateway, "Pair this PC with "+dev.Name+" first")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		writeErr(w, http.StatusBadGateway, dev.Name+" no longer accepts this PC — pair them again")
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		writeErr(w, http.StatusNotImplemented, "Update Orbithread on "+dev.Name+" to control its media")
	case err != nil || !json.Valid(data):
		writeErr(w, http.StatusBadGateway, "Unexpected reply from "+dev.Name)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		w.Write(data)
	}
}

// ---- demo ---------------------------------------------------------------------------------------------

type demoTrack struct {
	title, artist, album string
	dur                  time.Duration
	art                  string
}

type demoPlayer struct {
	tracks  []demoTrack
	i       int
	playing bool
	pos     time.Duration // as of at
	at      time.Time
}

func (s *Server) demoState(now time.Time) *demoPlayer {
	m := &s.media
	if m.demo == nil {
		rgb := func(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }
		m.demo = &demoPlayer{playing: true, pos: 61 * time.Second, at: now, tracks: []demoTrack{
			{"Midnight City", "M83", "Hurry Up, We're Dreaming", 243 * time.Second, platform.DemoArt(rgb(124, 58, 237), rgb(236, 72, 153))},
			{"Nightcall", "Kavinsky", "OutRun", 258 * time.Second, platform.DemoArt(rgb(14, 165, 233), rgb(30, 27, 75))},
			{"Instant Crush", "Daft Punk", "Random Access Memories", 337 * time.Second, platform.DemoArt(rgb(234, 179, 8), rgb(194, 65, 12))},
		}}
		m.demoOuts = map[string]string{"demo:spk": "Speakers (Realtek(R) Audio)", "demo:hp": "Headphones (WH-1000XM5)",
			"demo:mon": "LG ULTRAGEAR (NVIDIA High Definition Audio)"}
		m.demoOut = "demo:spk"
	}
	p := m.demo
	if p.playing { // move on, track to track
		p.pos += now.Sub(p.at)
		for p.pos >= p.tracks[p.i].dur {
			p.pos -= p.tracks[p.i].dur
			p.i = (p.i + 1) % len(p.tracks)
		}
	}
	p.at = now
	return p
}

func (s *Server) demoMedia() *model.Media {
	now := s.opt.Now()
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	p := s.demoState(now)
	t := p.tracks[p.i]
	st := model.MediaPaused
	if p.playing {
		st = model.MediaPlaying
	}
	return &model.Media{App: "Spotify", Title: t.title, Artist: t.artist, Album: t.album, State: st,
		PositionMs: p.pos.Milliseconds(), DurationMs: t.dur.Milliseconds(), At: now.UTC(), CanPrev: true, CanNext: true,
		CanSeek: true, Art: t.art, Output: s.media.demoOuts[s.media.demoOut]}
}

func (s *Server) demoControl(action string, pos time.Duration) *apiError {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	p := s.demoState(s.opt.Now())
	switch action {
	case model.MediaPlayPause:
		p.playing = !p.playing
	case model.MediaPlay:
		p.playing = true
	case model.MediaPause:
		p.playing = false
	case model.MediaStop:
		p.playing, p.pos = false, 0
	case model.MediaNext:
		p.i, p.pos = (p.i+1)%len(p.tracks), 0
	case model.MediaPrevious:
		if p.pos < 3*time.Second {
			p.i = (p.i + len(p.tracks) - 1) % len(p.tracks)
		}
		p.pos = 0
	case model.MediaSeek:
		p.pos = min(pos, p.tracks[p.i].dur-time.Second)
	}
	return nil
}

func (s *Server) demoOutputs() []model.AudioOutput {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	s.demoState(s.opt.Now())
	out := []model.AudioOutput{}
	for _, id := range []string{"demo:hp", "demo:mon", "demo:spk"} {
		out = append(out, model.AudioOutput{ID: id, Name: s.media.demoOuts[id], Default: id == s.media.demoOut})
	}
	return out
}
