// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net/http"

	"orbit/internal/platform"
	"orbit/internal/voice"
)

// The meeting shortcuts (PROTOCOL 49.10): a global shortcut for each, off until picked in Settings (shell.go,
// platform/hotkeyaction.go), and the same two in the command palette and the quick launcher.
//
//   - Meeting: starts listening to a meeting, or ends the one on (as Settings' switch and "Orbit, start meeting").
//   - Recording: with no meeting, starts one that is recorded (even with Record meetings off), with the consent card
//     as always: with Ask before recording on, nothing is recorded until Start recording is pressed on the island,
//     or the shortcut again. While it asks, a press is that Start recording. While it records, a press ends the
//     meeting, so the recording is saved and its notes are written. Skipping (which deletes what was recorded) stays
//     a button: a stray key press never throws a recording away.
//
// Each press says on the island what it did, or why it couldn't.
//
// The island's Listen and Record group (platform/islandlisten.go, Windows) does the same from the open island: a
// click on Listen starts a hands-free dictation (or stops the one being spoken, and types it), a double click is the
// recording shortcut; while a meeting is on, Pause (Resume) and Stop are its controls card's.
//
//	POST /api/voice/meeting/toggle (local) {record?} → GET /api/voice (409 {error} when it couldn't; the island says so too)

const (
	meetKeyStarted = "Meeting: listening"
	meetKeyEnded   = "Meeting ended"
	recKeySaved    = "Meeting ended: recording saved"
)

var (
	errRecNotNow = errors.New("This meeting isn’t being recorded. End it, then start recording")
	errRecOver   = errors.New("This meeting’s recording was skipped or has stopped")
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/meeting/toggle", s.localOnly(s.voiceMeetingToggle))
	})
}

// MeetingHotkey is told about each press of the meeting shortcut (cmd/orbit).
func (s *Server) MeetingHotkey() { s.voice().meetToggle() }

// RecordHotkey is told about each press of the recording shortcut (cmd/orbit).
func (s *Server) RecordHotkey() { s.voice().recToggle() }

// meetToggle starts listening to a meeting, or ends the one on; the island says which, or why it couldn't.
func (v *voiceState) meetToggle() error {
	if v.meetOn() {
		if v.meetStop("") {
			v.meetCard(meetKeyEnded, "")
		}
		return nil
	}
	if err := v.meetStart(); err != nil {
		v.meetCard(err.Error(), "bad")
		return err
	}
	v.meetCard(meetKeyStarted, "live")
	return nil
}

// recToggle starts recording (and the meeting, when none is on), presses Start recording when the consent card asks,
// or ends a recorded meeting so its recording is saved; the island says which, or why it couldn't.
func (v *voiceState) recToggle() error {
	err := v.recToggleRun()
	if err != nil {
		v.meetCard(err.Error(), "bad")
	}
	return err
}

func (v *voiceState) recToggleRun() error {
	r := v.meetNow()
	if r == nil {
		if err := v.meetBeginRec("", true); err != nil {
			return err
		}
		if r := v.meetNow(); r == nil || !r.rec.recording() { // asking first: the consent card stays; else it says it's recording
			v.meetCard(meetKeyStarted, "live")
		}
		return nil
	}
	if r.rec == nil {
		return errRecNotNow
	}
	switch r.rec.now() {
	case recAsking: // as Start recording on the consent card
		if err := v.recStart(r); err != nil {
			return errors.New("Couldn't record: " + err.Error())
		}
		v.recCard(r, false)
	case recOn:
		if v.meetStop("") {
			v.meetCard(recKeySaved, "")
		}
	default:
		return errRecOver
	}
	return nil
}

func (s *Server) voiceMeetingToggle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Record bool `json:"record"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	err := v.meetToggle
	if in.Record {
		err = v.recToggle
	}
	if e := err(); e != nil {
		code := http.StatusConflict
		if errors.Is(e, errMeetWindows) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, e.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.voiceView())
}

// islandListen is a button of the island's Listen and Record group (platform.MediaIslandHost.Listen).
func (s *Server) islandListen(act string) {
	v := s.voice()
	var err error
	switch act {
	case platform.ListenDictate: // as the hands-free shortcut: a press starts it, the next stops it and types
		if r := v.dict.spoken(); r != nil {
			r.finish(true)
		} else {
			v.dictStart(dictToggle, dictClock())
		}
	case platform.ListenRecord:
		v.recToggle() // says on the island what it did, or why it couldn't
	case platform.ListenPause, platform.ListenResume:
		err = v.meetHold(act == platform.ListenPause)
	case platform.ListenStop:
		r := v.meetNow()
		if r == nil {
			break
		}
		v.meetStopSay(r)
	}
	if err != nil {
		v.meetCard(err.Error(), "bad")
	}
	islandListenSet(v.listenNow())
}

// The Shelf has separate controls for starting and stopping. A second click on an
// old control must never end a new meeting or accept a recording consent prompt.
func (s *Server) islandListenFor(seen platform.IslandListen, act string) {
	v := s.voice()
	v.shelf.Lock()
	defer v.shelf.Unlock()
	defer func() { islandListenSet(v.listenNow()) }()
	var err error
	switch act {
	case platform.ListenDictate, platform.DictActCancel:
		r := v.dict.spoken()
		if seen.Dict {
			if r != nil && r.at == seen.DictSince {
				r.finish(act != platform.DictActCancel)
			}
		} else if act == platform.ListenDictate && seen.CanDictate && r == nil && !seen.Meeting && !v.meetOn() {
			v.keyYield()
			v.dictStart(dictToggle, dictClock())
		}
	case platform.ListenRecord:
		if seen.CanRecord && !seen.Meeting && !seen.Dict && v.dict.spoken() == nil && !v.meetOn() {
			err = v.meetBeginRec("", true) // never recToggle: it can consent or end a meeting
		}
	case platform.ListenRecordStart, platform.ListenPause, platform.ListenResume, platform.ListenStop:
		r := v.meetNow()
		if !seen.Meeting || r == nil || r.start != seen.MeetingSince {
			return
		}
		switch act {
		case platform.ListenRecordStart:
			if !seen.Asking || r.rec.now() != recAsking {
				return
			}
			if err = v.recStart(r); err != nil {
				err = errors.New("Couldn't record: " + err.Error())
			} else if v.meetNow() == r && r.rec.now() == recOn {
				v.recCard(r, false)
			}
		case platform.ListenStop:
			v.meetStopSay(r)
		default:
			v.meetHoldRun(r, act == platform.ListenPause)
		}
	}
	if err != nil {
		v.meetCard(err.Error(), "bad")
	}
}

// listenNow is what the island's Listen and Record group shows: Listen while voice can listen here (lit while a
// dictation is spoken), Pause (Resume) and Stop while a meeting is on.
func (v *voiceState) listenNow() platform.IslandListen {
	l := platform.IslandListen{On: voiceSupported() && voice.Installed(voiceDir()) && !v.s.paused()}
	if l.On {
		cfg := v.s.cfg.Get()
		l.CanDictate = cfg.Voice.Dictation.On && cfg.Voice.Mic != ""
		l.CanRecord = cfg.Voice.Enabled && meetSupported() && v.s.featureOnIn(featureByID("meetings"), cfg)
	}
	if d := v.dict.spoken(); d != nil {
		l.Dict, l.DictSince = true, d.at
	}
	if r := v.meetNow(); r != nil {
		rec := r.rec.now()
		l.Meeting, l.MeetingSince, l.Paused = true, r.start, r.held()
		l.Rec, l.Asking = rec == recOn, rec == recAsking
	}
	return l
}
