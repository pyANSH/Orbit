// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// One PC's microphone on another, the other way round from its sound (pcsound.go). The person sits at the PC that
// plays the other one's sound, so a call made on that other PC (Phone Link, a meeting in a browser) hears nothing:
// its own microphone is somewhere else, under a closed lid. While a PC's sound is played elsewhere:
//
//   - its default microphone is its virtual cable (audio.UseCableMic), so a call app opens the cable from the start
//     and never has to change devices in the middle of a call;
//   - when a program on it records from the microphone (audio.MicUsers: a call, a dictation tool while it is
//     spoken to; for a Phone Link call that program is the Windows Audio service), it asks the listening PC for that one's microphone, GET /api/pc/mic, and plays it into the cable.
//     pcMicLinger after the last program stopped recording, the stream ends: the next sentence dictated within
//     that time loses no first word, and the listening PC's microphone is never open for longer than that without
//     a program on the other PC recording.
//
// Who may: the listening PC lends its microphone only to a PC whose sound it plays (ShareMouse.Sound, chosen on the
// listening PC itself), unless ShareMouse.MicOff. No cable on the playing PC: said once in its log.

const (
	pcMicTick    = 250 * time.Millisecond // a dictation starts with its first word: the recording is noticed fast
	pcMicLinger  = 15 * time.Second       // nothing records for this long: the stream ends
	pcMicRetry   = 2 * time.Second
	pcMicRefused = time.Minute
	pcMicIdle    = 5 * time.Second // silence is sent too: a stream that brings nothing is gone
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/pc/mic", s.devSoft(auth.PermMic, s.pcMicStream))
	})
}

// ---- the PC the person sits at: it lends its microphone ----------------------------------------------------------

var pcMicSaid sync.Map // {server, device} → said once this run

// pcMicStream: GET /api/pc/mic → this PC's microphone as 16 kHz mono PCM16, until either side ends it.
func (s *Server) pcMicStream(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p == nil || p.Local || !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only another of your PCs uses this PC's microphone")
		return
	}
	cfg := s.cfg.Get()
	if s.opt.Demo || s.opt.DryRun || cfg.ShareMouse.MicOff || !slices.Contains(cfg.ShareMouse.Sound, p.DeviceID) {
		writeErr(w, http.StatusForbidden, s.cfg.Name()+" lends its microphone only to a PC whose sound it plays")
		return
	}
	chunks := make(chan []byte, 50) // about a second; what doesn't fit is dropped, never played late
	var dropped atomic.Int64
	capture, err := audioCapture("", func(b []byte) {
		select {
		case chunks <- b:
		default:
			dropped.Add(1)
		}
	})
	if err != nil {
		logf("pc mic: this PC's microphone didn't open: %v", err)
		writeErr(w, http.StatusConflict, s.cfg.Name()+"'s microphone didn't open")
		return
	}
	defer capture.Stop()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", micContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	began := time.Now()
	logf("pc mic: %s hears this PC's microphone (a program there records)", p.Name)
	type key struct {
		s  *Server
		id string
	}
	if _, said := pcMicSaid.LoadOrStore(key{s, p.DeviceID}, true); !said {
		s.notify(platform.Note{Security: true, Device: p.Name, Title: "Uses this PC's microphone",
			Text: "Only while a program there records, a call for one. Turn it off under Settings → Mouse and keyboard."})
	}
	loudest := 0 // the largest sample sent, of 32767
	defer func() {
		logf("pc mic: %s stopped hearing this PC's microphone after %s (loudest %s, %d packets dropped)", p.Name,
			time.Since(began).Round(time.Second), pcMicLevel(loudest), dropped.Load())
	}()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-capture.Done():
			return
		case b := <-chunks:
			for i := 0; i+1 < len(b); i += 2 {
				if v := int(int16(binary.LittleEndian.Uint16(b[i:]))); v > loudest {
					loudest = v
				} else if -v > loudest {
					loudest = -v
				}
			}
			rc.SetWriteDeadline(time.Now().Add(pcMicIdle))
			if _, err := w.Write(b); err != nil {
				return
			}
			rc.Flush()
		}
	}
}

// pcMicLevel is a sample's size as a level: "-12 dB" below the loudest a microphone can send, "silence" for none.
func pcMicLevel(sample int) string {
	if sample <= 0 {
		return "silence"
	}
	return fmt.Sprintf("%.0f dB", 20*math.Log10(float64(sample)/32767))
}

// ---- the PC whose sound is played elsewhere: its programs hear that PC's microphone -----------------------------

var pcMicNoCable sync.Once

// pcMicIgnore are the programs whose recording asks for nothing: Orbit itself and Windows' own audio engine.
var pcMicIgnore = []string{"orbit", "audiodg"}

// pcMicUnnamed stands for a recording program whose name can't be read.
const pcMicUnnamed = "a Windows service"

// pcMicWant is the programs recording now for which the other PC's microphone is wanted: every one but pcMicIgnore.
// A dictation tool counts (Wispr Flow on Windows holds the microphone only while it is spoken to). So does a
// program without a readable name: a Phone Link call is recorded by the Windows Audio service (svchost.exe), not
// by Phone Link, and a program that isn't elevated can't always read a service's name.
func pcMicWant(users []audio.MicUser) []string {
	var out []string
	for _, u := range users {
		name := u.Exe
		if name == "" {
			name = pcMicUnnamed
		}
		k := strings.TrimSuffix(strings.ToLower(name), ".exe")
		if slices.Contains(pcMicIgnore, k) || int(u.PID) == os.Getpid() || slices.Contains(out, name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// pcMicFollow runs for as long as PC p plays this PC's sound: this PC's default microphone is its virtual cable, and
// p's microphone plays into it whenever a program here records. stop ends it and puts the microphone back.
func (s *Server) pcMicFollow(ctx context.Context, p *auth.Peer) (stop func()) {
	id, name := s.virtualMic()
	if id == "" {
		pcMicNoCable.Do(func() {
			logf("pc mic: no virtual cable here, so programs on this PC can't hear %s's microphone (%s)", p.Name, cableHint("this PC"))
		})
		return func() {}
	}
	release := audioCableMic(id)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.pcMicLoop(ctx, p, id, name)
	}()
	return func() {
		cancel()
		<-done
		release()
	}
}

func (s *Server) pcMicLoop(ctx context.Context, p *auth.Peer, cableID, cableName string) {
	t := time.NewTicker(pcMicTick)
	defer t.Stop()
	var (
		stopStream context.CancelFunc
		ended      chan bool // the stream's end: true = refused
		wanted     time.Time // a program was last seen recording
		retry      time.Time
	)
	defer func() {
		if stopStream != nil {
			stopStream()
			<-ended
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case refused := <-ended:
			stopStream()
			stopStream, ended = nil, nil
			retry = time.Now().Add(pcMicRetry)
			if refused {
				retry = time.Now().Add(pcMicRefused)
			}
			continue
		case <-t.C:
		}
		now := time.Now()
		users, _ := micUsers()
		who := pcMicWant(users)
		if len(who) > 0 {
			wanted = now
		}
		switch {
		case stopStream == nil && len(who) > 0 && !now.Before(retry):
			dev, ok := s.pcSoundDevice(p.DeviceID)
			if !ok {
				continue
			}
			sctx, cancel := context.WithCancel(ctx)
			ch := make(chan bool, 1)
			stopStream, ended = cancel, ch
			logf("pc mic: %s records here: asking %s for its microphone (into %s)", strings.Join(who, ", "), p.Name, cableName)
			go func() { ch <- s.pcMicPull(sctx, dev, cableID) }()
		case stopStream != nil && now.Sub(wanted) > pcMicLinger:
			stopStream()
			<-ended
			stopStream, ended = nil, nil
			logf("pc mic: nothing records here any more: %s's microphone is let go", p.Name)
		}
	}
}

// pcMicPull plays dev's microphone into the cable until ctx ends or the stream does. refused: dev said no.
func (s *Server) pcMicPull(ctx context.Context, dev model.Device, cableID string) (refused bool) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, agentURL(dev, "/api/pc/mic", nil), nil)
	if err != nil {
		return false
	}
	timer := time.AfterFunc(proxyRequest, cancel) // until the answer's headers
	resp, err := s.opt.Client.Do(req)
	if !timer.Stop() || err != nil {
		if err == nil {
			resp.Body.Close()
		}
		if ctx.Err() == nil {
			logf("pc mic: %s didn't answer", dev.Name)
		}
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logf("pc mic: %s doesn't lend its microphone (%s)", dev.Name, resp.Status)
		return resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed
	}
	player, err := audioPlayback(cableID)
	if err != nil {
		logf("pc mic: the virtual cable didn't open: %v", err)
		return false
	}
	defer player.Stop()
	began := time.Now()
	idle := time.AfterFunc(pcMicIdle, cancel)
	defer idle.Stop()
	go func() {
		select {
		case <-player.Done():
			cancel()
		case <-rctx.Done():
		}
	}()
	buf := make([]byte, 4096)
	var odd []byte // half a sample split between reads
	total := 0
	last, longest := time.Now(), time.Duration(0) // the longest wait for sound, the first one aside
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if now := time.Now(); total > 0 && now.Sub(last) > longest {
				longest, last = now.Sub(last), now
			} else {
				last = now
			}
			idle.Reset(pcMicIdle)
			b := append(odd, buf[:n]...)
			even := len(b) &^ 1
			player.Write(b[:even:even])
			odd = append([]byte(nil), b[even:]...)
			total += even
		}
		if err != nil {
			why := "the stream ended"
			if err != io.EOF && ctx.Err() == nil {
				why = err.Error()
			}
			health := ""
			if h, ok := player.(interface {
				Health() (gaps int, cut time.Duration)
			}); ok {
				gaps, cut := h.Health()
				health = fmt.Sprintf("; %d gaps, %s dropped, longest wait %s", gaps, cut.Round(time.Millisecond), longest.Round(time.Millisecond))
			}
			logf("pc mic: %s's microphone played here for %s (%d KB; %s%s)", dev.Name, time.Since(began).Round(time.Second), total/1024, why, health)
			return false
		}
	}
}
