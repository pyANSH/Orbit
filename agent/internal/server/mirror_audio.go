// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"orbit/internal/adb"
)

// Phone audio (PROTOCOL 24): while a phone's screen or one of its app windows is open, the viewer can play the phone's sound on this PC. The
// Orbit app records it from the phone's remote submix, which takes it off the phone's speaker until the stream
// ends, so the phone goes quiet.

var (
	audioStart = 10 * time.Second // the capture's header must come this soon
	audioWrite = 5 * time.Second  // a viewer that takes no sound this long is gone
	audioChunk = 48000 / 50 * 4   // 20 ms of 48 kHz stereo s16
	audioType  = "audio/L16;rate=48000;channels=2;endian=little"
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/devices/{id}/mirror/audio", s.localOnly(s.mirrorAudio))
	})
}

// audioErr: what the viewer shows for the capture's error output.
func audioErr(out string) string {
	switch {
	case adb.CaptureMissing(out):
		return "Update Orbithread on the phone to hear it here."
	case strings.Contains(out, "Android 11"):
		return "Hearing the phone here needs Android 11 or newer."
	default:
		return "The phone didn’t share its sound. Unlock it and try again."
	}
}

// mirrorAudio: GET …/mirror/audio → the phone's sound as raw PCM (audioType) until the viewer or the phone's
// screen closes. 409 when the screen isn't open or the app is missing, 502 when the phone refused.
func (s *Server) mirrorAudio(w http.ResponseWriter, r *http.Request) {
	d, found := s.adbPhone(w, r)
	if !found {
		return
	}
	if s.viaApp(d.ID) { // PROTOCOL 52.5: no phone sound through the Orbit app in this version
		writeErr(w, http.StatusConflict, appNoSound)
		return
	}
	m := s.anyStream(d.ID) // the phone's screen or one of its app windows: the whole phone's sound either way
	if m == nil {
		writeErr(w, http.StatusConflict, "open "+nameOrID(d)+"’s screen first")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() { // the sound stops when the last stream of the phone closes
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.anyStream(d.ID) == nil {
					cancel()
					return
				}
			}
		}
	}()
	c := s.adbClient()
	apk, err := c.PackagePath(ctx, m.serial)
	if err != nil {
		if errors.Is(err, adb.ErrNotInstalled) {
			writeErr(w, http.StatusConflict, "Install Orbithread on the phone to hear it here.")
		} else {
			writeErr(w, http.StatusBadGateway, "adb: "+err.Error())
		}
		return
	}
	c.StopAudio(ctx, m.serial)
	cmd, err := c.Audio(ctx, m.serial, apk)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	defer func() {
		cancel()
		cmd.Wait()
		c.StopAudio(context.Background(), m.serial) // gives the phone its speaker back if the capture lingers
	}()
	head := make([]byte, len(adb.AudioMagic))
	t := time.AfterFunc(audioStart, cancel)
	n, _ := io.ReadFull(stdout, head)
	t.Stop()
	if n < len(head) || !bytes.Equal(head, []byte(adb.AudioMagic)) {
		rest, _ := io.ReadAll(io.LimitReader(stdout, 2048))
		out := string(head[:n]) + string(rest)
		logf("mirror: %s's sound: %s", nameOrID(d), firstText(out))
		writeErr(w, http.StatusBadGateway, audioErr(out))
		return
	}
	logf("mirror: playing %s's sound here", nameOrID(d))
	defer logf("mirror: %s's sound stopped", nameOrID(d))
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", audioType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	buf := make([]byte, audioChunk)
	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			rc.SetWriteDeadline(time.Now().Add(audioWrite))
			if _, werr := w.Write(buf[:n]); werr != nil || rc.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
