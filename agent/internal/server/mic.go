// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/model"
)

// Remote mic (PROTOCOL 15): while a dashboard controls another PC, it can stream this PC's microphone there.
// The viewed PC plays it into a virtual audio cable (VB-CABLE), so apps on it (Wispr Flow, Teams, …) that use the
// cable's "CABLE Output" as their microphone hear the person sitting at the viewing PC.
//
//	viewed PC:  POST /api/screen/mic?session=…  body: 16 kHz mono PCM16LE, streamed. 200 {"ok","mic"} is sent at
//	            once (full duplex); the audio plays until the body ends, the session ends or screen control goes off.
//	            409 = no virtual cable installed. Needs a control session with an open stream.
//	viewing PC: POST /api/devices/{id}/screen/mic?session=… {"mic"?} (local) starts capture + upload;
//	            GET → {"on","mic","error"}; DELETE stops it.

const micContentType = "audio/L16; rate=16000; channels=1"

// The audio package, as variables so tests can fake it.
var (
	audioVirtualMic = audio.VirtualMic
	audioMicName    = audio.MicName
	audioCapture    = audio.StartCapture
	audioPlayback   = audio.StartPlayback
	audioCableMic   = audio.UseCableMic
)

// micState holds this PC's outgoing mic streams, one per viewed PC.
type micState struct {
	mu    sync.Mutex
	links map[string]*micLink // device id →
	last  map[string]string   // device id → why its last stream ended ("" = stopped on purpose)
}

type micLink struct {
	name    string // the microphone's name
	cancel  context.CancelFunc
	done    chan struct{}
	stopped bool // ended by DELETE / a new start, not by an error
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/screen/mic", s.devSoft(auth.PermScreenControl, s.screenMic))
		s.mux.Handle("POST /api/devices/{id}/screen/mic", s.localOnly(s.startMic))
		s.mux.Handle("GET /api/devices/{id}/screen/mic", s.localOnly(s.micStatus))
		s.mux.Handle("DELETE /api/devices/{id}/screen/mic", s.localOnly(s.deleteMic))
	})
}

// virtualMic is the render endpoint of an installed virtual cable ("" = none).
func (s *Server) virtualMic() (id, name string) {
	if s.opt.Demo {
		return "", ""
	}
	return audioVirtualMic()
}

// ---- viewed PC -----------------------------------------------------------------------------------------

func (s *Server) screenMic(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if p := peerOf(r); p == nil || p.Can(auth.PermScreenControl) == auth.Deny {
		writeErr(w, http.StatusForbidden, "this device may not control this screen")
		return
	}
	id, name := s.virtualMic()
	if id == "" {
		writeErr(w, http.StatusConflict, "no virtual microphone on "+s.cfg.Get().Name+
			". Install "+cableInstall("there")+" as the microphone in Wispr Flow or your call app")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.screenMu.Lock()
	ss, aerr := s.sessionOf(r)
	switch {
	case aerr != nil:
	case !ss.control:
		aerr = &apiError{http.StatusForbidden, "this screen session is view-only"}
	case !ss.streaming:
		aerr = &apiError{http.StatusConflict, "open the screen stream before the mic"}
	default:
		if ss.mic != nil {
			ss.mic()
		}
		ss.mic = cancel
		ss.micGen++
	}
	var gen int
	if aerr == nil {
		gen = ss.micGen
	}
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	defer func() {
		s.screenMu.Lock()
		if ss.micGen == gen {
			ss.mic = nil
		}
		s.screenMu.Unlock()
		s.updateBanner()
		logf("mic: remote mic ended")
	}()
	player, err := audioPlayback(id)
	if err != nil {
		logf("mic: playback: %v", err)
		writeErr(w, http.StatusInternalServerError, "couldn't play into "+name)
		return
	}
	defer player.Stop()
	logf("mic: remote mic started")
	s.updateBanner()

	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	if err := rc.EnableFullDuplex(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mic": name})
	rc.Flush()

	chunks := make(chan []byte, 16)
	go func() {
		defer close(chunks)
		buf := make([]byte, 4096)
		var odd []byte // half a sample left over from the previous read
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				b := append(odd, buf[:n]...)
				even := len(b) &^ 1
				out := make([]byte, even)
				copy(out, b[:even])
				odd = append([]byte(nil), b[even:]...)
				select {
				case chunks <- out:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-player.Done():
			return
		case b, ok := <-chunks:
			if !ok {
				return
			}
			if len(b) > 0 {
				player.Write(b)
			}
		}
	}
}

// ---- viewing PC ----------------------------------------------------------------------------------------

func (s *Server) mics() *micState {
	st := &s.ext().mic
	st.mu.Lock()
	if st.links == nil {
		st.links, st.last = map[string]*micLink{}, map[string]string{}
	}
	st.mu.Unlock()
	return st
}

func (s *Server) startMic(w http.ResponseWriter, r *http.Request) {
	dev, found := s.reg.Device(r.PathValue("id"))
	session := r.URL.Query().Get("session")
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case dev.Source == "self" || !dev.Agent:
		writeErr(w, http.StatusBadRequest, "the mic goes to another PC running Orbithread")
		return
	case dev.Host == "":
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	case session == "":
		writeErr(w, http.StatusBadRequest, "start the screen session first")
		return
	}
	var in struct {
		Mic string `json:"mic"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if s.opt.Demo || s.opt.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"on": true, "mic": "Microphone (demo)"})
		return
	}
	s.stopMic(dev.ID)

	ctx, cancel := context.WithCancel(context.Background())
	chunks := make(chan []byte, 50) // ~0.5–1 s of packets; older audio is dropped rather than delayed
	capture, err := audioCapture(in.Mic, func(b []byte) {
		select {
		case chunks <- b:
		default:
		}
	})
	if err != nil {
		cancel()
		logf("mic: capture: %v", err)
		writeErr(w, http.StatusInternalServerError, "Couldn't open this PC's microphone")
		return
	}
	pr, pw := io.Pipe()
	go func() {
		for {
			select {
			case <-ctx.Done():
				pw.CloseWithError(context.Canceled)
				return
			case <-capture.Done():
				pw.CloseWithError(errors.New("microphone stopped"))
				return
			case b := <-chunks:
				if _, err := pw.Write(b); err != nil {
					return
				}
			}
		}
	}()
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))),
		Path: "/api/screen/mic", RawQuery: url.Values{"session": {session}}.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), pr)
	if err != nil {
		cancel()
		capture.Stop()
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	req.Header.Set("Content-Type", micContentType)
	timer := time.AfterFunc(proxyRequest, cancel) // until the response headers arrive
	resp, err := s.opt.Client.Do(req)
	if err != nil || !timer.Stop() {
		if err == nil {
			resp.Body.Close()
		}
		cancel()
		capture.Stop()
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
		return
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		resp.Body.Close()
		cancel()
		capture.Stop()
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			writeErr(w, http.StatusBadGateway, "this PC isn't paired with "+dev.Name+" — pair them first")
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			writeErr(w, http.StatusNotImplemented, "Update Orbithread on "+dev.Name+" to use its microphone")
		default:
			writeErr(w, cmp.Or(resp.StatusCode, http.StatusBadGateway), cmp.Or(e.Error, "the mic was refused"))
		}
		return
	}
	link := &micLink{name: cmp.Or(audioMicName(), "Microphone"), cancel: cancel, done: make(chan struct{})}
	st := s.mics()
	st.mu.Lock()
	st.links[dev.ID] = link
	delete(st.last, dev.ID)
	st.mu.Unlock()
	logf("mic: streaming to another PC")
	go func() {
		// The viewed PC ends its response when the mic stops there (session over, device gone).
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		cancel()
		capture.Stop()
		st.mu.Lock()
		if st.links[dev.ID] == link {
			delete(st.links, dev.ID)
			if !link.stopped {
				st.last[dev.ID] = "The mic stopped on " + dev.Name
			}
		}
		st.mu.Unlock()
		close(link.done)
		logf("mic: stream ended")
	}()
	writeJSON(w, http.StatusOK, map[string]any{"on": true, "mic": link.name})
}

// stopMic ends the mic stream to device id, if any, and waits briefly for it to close.
func (s *Server) stopMic(id string) {
	st := s.mics()
	st.mu.Lock()
	link := st.links[id]
	if link != nil {
		link.stopped = true
	}
	st.mu.Unlock()
	if link == nil {
		return
	}
	link.cancel()
	select {
	case <-link.done:
	case <-time.After(2 * time.Second):
	}
}

// StopMics ends every outgoing mic stream (quit).
func (s *Server) StopMics() {
	st := s.mics()
	st.mu.Lock()
	ids := make([]string, 0, len(st.links))
	for id := range st.links {
		ids = append(ids, id)
	}
	st.mu.Unlock()
	for _, id := range ids {
		s.stopMic(id)
	}
}

func (s *Server) micStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st := s.mics()
	st.mu.Lock()
	link, last := st.links[id], st.last[id]
	st.mu.Unlock()
	out := map[string]any{"on": link != nil, "error": last}
	if link != nil {
		out["mic"] = link.name
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteMic(w http.ResponseWriter, r *http.Request) {
	s.stopMic(r.PathValue("id"))
	ok(w)
}
