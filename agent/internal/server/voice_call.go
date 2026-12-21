// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Meetings that start with a call (PROTOCOL 49.8: config voice.meeting.auto not off, and voice on). Every
// callTick Orbit lists who holds a microphone open (audio.MicUsers: the active capture sessions of the default
// microphones and the voice microphone, with their programs; listing opens no stream, so nothing is recorded and no
// device is kept awake). A call app (callApps) holding it for callHold without a break longer than callBreak is a
// call. With Ask (the default) the island shows "Meeting detected" with Start and Not now for callAskFor, and for that
// long the quick launcher's hotkey starts it too (launcher_hotkey.go); nothing is listened to before that. With Start
// by itself Orbit starts listening to the meeting and shows "Meeting detected" with a Cancel button. Cancel stops it
// and drops the transcript, and that call never starts one again; nor is a call offered again once it was offered, nor
// does one whose meeting was stopped any other way, or that was already being listened to when it was noticed. The
// call ends when its app let go of the microphone for callEnd: a meeting it started (by itself or accepted) and that
// isn't recorded stops then ("Meeting ended"); a recorded one, and one started by hand during which a call was seen,
// asks (voice_meet_watch.go). Calls are watched for that while a meeting is on even with the setting off. Dictation tools hold the microphone in bursts and are never call
// apps (callIgnore).

// callApps are the programs whose holding a microphone is a call, by file name (lowercase, without ".exe"), with the
// name shown for them: meeting and chat apps, and browsers (Google Meet, or Teams and Zoom on the web). Chromium-based
// apps record in a helper process of their own program, so that name is the one seen; apps built on WebView2 (the new
// Teams) record in msedgewebview2.
var callApps = map[string]string{
	"zoom": "Zoom", "teams": "Teams", "ms-teams": "Teams", "msteams": "Teams", "msedgewebview2": "Teams",
	"slack": "Slack", "discord": "Discord", "discordptb": "Discord", "discordcanary": "Discord",
	"webex": "Webex", "ciscocollabhost": "Webex", "webexmta": "Webex", "atmgr": "Webex",
	"whatsapp": "WhatsApp", "whatsapp.root": "WhatsApp", "skype": "Skype", "telegram": "Telegram", "signal": "Signal",
	"chrome": "Chrome", "msedge": "Edge", "firefox": "Firefox", "brave": "Brave", "arc": "Arc", "opera": "Opera",
	"vivaldi": "Vivaldi",
	// macOS executables (a window's or a process's program name, lower case)
	"zoom.us": "Zoom", "microsoft teams": "Teams", "microsoft teams (work or school)": "Teams",
	"google chrome": "Chrome", "microsoft edge": "Edge", "brave browser": "Brave",
}

// callIgnore are programs that never make a call, whatever else is said here: dictation and voice typing (they hold
// the microphone while you dictate, or all the time as Wispr Flow does), Orbit itself, and recorders.
var callIgnore = []string{"wispr flow", "wisprflow", "superwhisper", "textinputhost", "voiceaccess", "natspeak",
	"orbit", "obs64", "audiodg"}

// callApp is a call app's name for a program's file name ("": not a call app).
func callApp(exe string) string {
	k := strings.TrimSuffix(strings.ToLower(exe), ".exe")
	if slices.Contains(callIgnore, k) {
		return ""
	}
	return callApps[k]
}

const (
	callHold   = 15 * time.Second // a call app holding a microphone this long is a call …
	callBreak  = 3 * time.Second  // … with no break longer than this (a burst of dictation isn't one)
	callEnd    = 30 * time.Second // a call is over when its app let go of the microphone this long
	callCardID = "voice-meeting"  // "Meeting detected" with Cancel, or with Start and Not now
	callCardOn = 20 * time.Second
	callAskFor = 15 * time.Second // Start and the hotkey start an offered call's meeting this long
	// meetCallStop is meetStop's reason when the call that started a meeting ended
	meetCallStop = "call ended"
)

// The watch's parts that tests replace.
var (
	callTick = 2 * time.Second
	micUsers = audio.MicUsers
)

// callWatch is what's known about the call apps holding a microphone. Not safe for concurrent use (meetState.mu).
type callWatch struct {
	apps map[string]*callHeld // by call app name
	ask  *callAsk             // the call offered now (nil: none)
	last time.Time            // the last look
}

// callAsk is a call offered with "Meeting detected": until then Start or the hotkey starts its meeting.
type callAsk struct {
	app   string
	until time.Time
}

type callHeld struct {
	since, seen time.Time // its hold began; it was last seen holding
	call        bool      // it's a call (held callHold)
	handled     bool      // … a meeting was on, started or refused for it: nothing starts by itself again
}

// see takes the call apps holding a microphone at now.
func (w *callWatch) see(now time.Time, apps []string) {
	now = now.Round(0)                                                 // the wall clock: this one goes on while the computer sleeps
	if gap := now.Sub(w.last); !w.last.IsZero() && gap >= meetNapMin { // it slept: a call gets callEnd to come back
		for _, h := range w.apps {
			h.since, h.seen = h.since.Add(gap), h.seen.Add(gap)
		}
	}
	w.last = now
	if w.apps == nil {
		w.apps = map[string]*callHeld{}
	}
	for _, a := range apps {
		h := w.apps[a]
		switch {
		case h == nil:
			h = &callHeld{since: now}
			w.apps[a] = h
		case !h.call && now.Sub(h.seen) > callBreak: // a new hold
			h.since = now
		}
		h.seen = now
		if !h.call && now.Sub(h.since) >= callHold {
			h.call = true
		}
	}
	for a, h := range w.apps {
		if gone := now.Sub(h.seen); h.call && gone >= callEnd || !h.call && gone > callBreak {
			delete(w.apps, a)
		}
	}
}

// fresh is a call nothing was done about yet ("": none).
func (w *callWatch) fresh() string {
	var out []string
	for a, h := range w.apps {
		if h.call && !h.handled {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	if len(out) == 0 {
		return ""
	}
	return out[0]
}

// handled: something was done about the calls on now.
func (w *callWatch) handled() {
	for _, h := range w.apps {
		if h.call {
			h.handled = true
		}
	}
}

// inCall is the call on now ("": none).
func (w *callWatch) inCall() string {
	name := ""
	for a, h := range w.apps {
		if h.call && (name == "" || a < name) {
			name = a
		}
	}
	return name
}

// callLoop watches for calls while ctx lasts (startVoice). Nothing is listed while voice is off, or the setting is
// and no meeting is on.
func (v *voiceState) callLoop(ctx context.Context) {
	if !meetSupported() {
		return
	}
	t := time.NewTicker(callTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c := v.s.cfg.Get().Voice
		if !c.Enabled || !c.Meeting.AutoOn() && !v.meetOn() || !v.s.featureOn("meetings") { // Meetings off here (PROTOCOL 48.5): no offers
			v.meet.mu.Lock()
			asked := v.meet.call.ask != nil
			v.meet.call = callWatch{}
			v.s.game().inCall.Store(false)
			v.meet.mu.Unlock()
			if asked {
				v.s.HideCard(callCardID)
			}
			continue
		}
		users, err := micUsers(c.Mic)
		if err != nil {
			continue
		}
		v.callStep(time.Now(), callHolders(users))
	}
}

// callHolders are the call apps among who holds a microphone (Orbit itself left out).
func callHolders(users []audio.MicUser) []string {
	var apps []string
	for _, u := range users {
		if a := cmp.Or(callApp(u.Exe), bundleApp(u.Bundle)); a != "" && int(u.PID) != os.Getpid() && !slices.Contains(apps, a) {
			apps = append(apps, a)
		}
	}
	return apps
}

// callStep takes the call apps holding a microphone at now, and starts, offers or stops a meeting.
func (v *voiceState) callStep(now time.Time, apps []string) {
	m := &v.meet
	r := v.meetNow()
	paused := v.s.paused()
	m.mu.Lock()
	m.call.see(now, apps)
	fresh, on := m.call.fresh(), m.call.inCall()
	v.s.game().inCall.Store(on != "") // a call on: a full-screen window is the call, not a game (gaming.go)
	gaming := v.s.gameOn()            // takes no lock
	ask := m.call.ask
	if ask != nil && (!now.Before(ask.until) || r != nil || paused || gaming) { // over: in time, a meeting is on, paused, gaming
		m.call.ask = nil
	} else {
		ask = nil
	}
	m.mu.Unlock()
	if ask != nil {
		v.s.HideCard(callCardID)
		logf("voice: the %s call wasn't started", ask.app)
	}
	mode := v.s.cfg.Get().Voice.Meeting.AutoMode()
	if r != nil {
		v.callFollow(r, now, on)
	}
	switch {
	case fresh == "" || paused || mode == config.MeetAutoOff: // paused: it may start once Orbit isn't
	case r != nil: // already listened to (started by hand): it stays as it is
		v.callHandled()
	case gaming: // neither offered nor started, then or later; the island says why once (gaming.go)
		v.callHandled()
		logf("voice: a %s call: not offered in gaming mode", fresh)
		v.s.gameSay(gameMeetText, false)
	case mode == config.MeetAutoAsk:
		v.callHandled()
		v.callOffer(now, fresh)
	default:
		err := v.meetBegin(fresh)
		v.callHandled()
		if err != nil {
			logf("voice: a %s call: couldn't start listening: %v", fresh, err)
			return
		}
		if r := v.meetNow(); r != nil && r.call == fresh {
			v.callCard(r)
		}
	}
}

func (v *voiceState) callHandled() {
	v.meet.mu.Lock()
	v.meet.call.handled()
	v.meet.mu.Unlock()
}

// callCard says on the island that Orbit started listening by itself; Cancel stops that meeting.
func (v *voiceState) callCard(r *meetRun) {
	v.s.ShowCard(platform.IslandCard{ID: callCardID, Kind: "info", Icon: "mic", Title: "Meeting detected", Text: "Orbithread is listening",
		Accent: "live", Sticky: true, Until: time.Now().Add(callCardOn), Buttons: []platform.IslandButton{{ID: "cancel", Label: "Cancel"}}},
		func(b string) {
			if b == "cancel" && v.meetNow() == r && v.meetStop("") {
				logf("voice: listening to the %s call cancelled", r.call)
				v.meetCard("Stopped listening", "")
			}
		})
}

// callOffer shows "Meeting detected" for a call in app: Start (or the hotkey, named on the card when it's on) starts
// its meeting until callAskFor from now; Not now, or a dismissal, lets it go. Nothing is listened to before.
func (v *voiceState) callOffer(now time.Time, app string) {
	a := &callAsk{app: app, until: now.Add(callAskFor)}
	v.meet.mu.Lock()
	v.meet.call.ask = a
	v.meet.mu.Unlock()
	mc := v.s.cfg.Get().Voice.Meeting
	does, text := "listen", "Orbithread can listen to it" // what a started meeting does (recorded: PROTOCOL 49.9)
	if mc.Record {
		does, text = "record", "Orbithread can record it"
	}
	if k := v.s.launcherKeyName(); k != "" && mc.HotkeyOn() {
		text = "Press " + k + " to " + does
	}
	logf("voice: a %s call: asked whether to start", app)
	v.s.ShowCard(platform.IslandCard{ID: callCardID, Kind: "info", Icon: "mic", Title: "Meeting detected", Text: text,
		Sticky: true, Until: time.Now().Add(callAskFor),
		Buttons: []platform.IslandButton{{ID: "later", Label: "Not now"}, {ID: "start", Label: "Start", Primary: true}}},
		func(b string) {
			if !v.callTake(a, hotkeyNow()) {
				return
			}
			if b != "start" {
				logf("voice: the %s call: not now", app)
				return
			}
			go v.callAccept(app, "Start")
		})
}

// callTake takes offer a if it's still the one offered and in time at now (the hotkey's clock): false when it isn't.
func (v *voiceState) callTake(a *callAsk, now time.Time) bool {
	v.meet.mu.Lock()
	defer v.meet.mu.Unlock()
	if v.meet.call.ask != a || !now.Before(a.until) {
		return false
	}
	v.meet.call.ask = nil
	return true
}

// callAccept starts the meeting of the call in app that was offered, as "Orbit, start meeting" does (the consent card
// when it's recorded), except that it ends with the call; how ("Start", "the hotkey") is for the log.
func (v *voiceState) callAccept(app, how string) {
	v.s.HideCard(callCardID)
	if err := v.meetBegin(app); err != nil {
		logf("voice: a %s call: couldn't start listening: %v", app, err)
		v.meetCard(err.Error(), "bad")
		return
	}
	if r := v.meetNow(); r != nil && r.call == app {
		logf("voice: the %s call: started with %s", app, how)
		v.meetCard("Meeting: listening", "live")
	}
}
