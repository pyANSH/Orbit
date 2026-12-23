// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "time"

// The quick launcher's hotkey during a meeting (PROTOCOL 49.8; the hotkey itself is registered by cmd/orbit/shell.go,
// RegisterHotKey on Windows, a Carbon hot key on macOS). While a meeting is listened to and config
// voice.meeting.hotkeyOff is unset (the default), a press asks Claude what to say, as "Orbit, answer that" does, and
// the answer shows on the island; the launcher doesn't open. A second press within hotkeyTwice opens the launcher (the
// answer asked for goes on), and so does each press within hotkeyTwice of the one before, so a third closes it again.
// While a call is offered with "Meeting detected" (voice_call.go, callAskFor) a press starts its meeting instead, as
// Start does, and the same two quick presses open the launcher. With no meeting and no offer, the setting off, or in
// gaming mode (gaming.go), every press opens the launcher as always.

const hotkeyTwice = 2 * time.Second

// hotkeyNow is the hotkey's clock (tests replace it).
var hotkeyNow = time.Now

// hotkeyState is the hotkey's part of meetState.
type hotkeyState struct {
	last time.Time // the last press during a meeting
}

// LauncherHotkey is told about each press of the quick launcher's hotkey (cmd/orbit). true: it asked for an answer in
// the meeting, or started the meeting of the call offered, and the launcher stays as it is; false: open (or close)
// the launcher.
func (s *Server) LauncherHotkey() bool {
	v := s.voice()
	if !s.cfg.Get().Voice.Meeting.HotkeyOn() || s.gameOn() { // gaming mode: never for a meeting (gaming.go)
		return false
	}
	on := v.meetOn()
	now := hotkeyNow()
	v.meet.mu.Lock()
	ask := v.meet.call.ask
	if on || ask != nil && !now.Before(ask.until) {
		ask = nil
	}
	if !on && ask == nil {
		v.meet.mu.Unlock()
		return false
	}
	again := !v.meet.hot.last.IsZero() && now.Sub(v.meet.hot.last) < hotkeyTwice
	v.meet.hot.last = now
	if !again && ask != nil {
		v.meet.call.ask = nil
	}
	v.meet.mu.Unlock()
	if again {
		return false
	}
	if ask != nil {
		v.callAccept(ask.app, "the hotkey")
		return true
	}
	if r := v.meetNow(); r != nil && r.test != nil { // a test session: mark an issue now (meet_test_session.go)
		r.test.markNow(v, r)
		return true
	}
	if err := v.meetAnswer(); err != nil {
		v.meetCard(err.Error(), "bad")
	}
	return true
}

// launcherKeyName is the quick launcher's hotkey as Settings shows it ("Alt+Space"; "": none is registered).
func (s *Server) launcherKeyName() string {
	if s.opt.Shell == nil {
		return ""
	}
	return s.opt.Shell.State().Launcher.Name
}
