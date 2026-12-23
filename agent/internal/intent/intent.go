// SPDX-License-Identifier: GPL-3.0-or-later

// Package intent reads a plain sentence as one of the things Orbit can already do: "put the desk to sleep in half an
// hour", "lock my laptop", "next song", "turn on do not disturb", "call mom".
// Quick search (GET /api/intent) and voice commands (for what their fixed phrases don't match) share it. It runs on
// this PC only, instantly: no model, no network.
//
// It never guesses. Every word of a sentence must be understood (polite words aside), a device must be named or
// referred to so that exactly one fits, and what can't be undone (shut down, restart, sign out, hibernate, sleep)
// comes only from its own verb. Anything else is no command (nil), and the caller does what it did before.
package intent

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Kinds of command.
const (
	KindDNDOn         = "dnd_on"         // Do Not Disturb on this PC: phone notifications paused for an hour
	KindDNDOff        = "dnd_off"        // the pause ends
	KindAction        = "action"         // Action on Device ("" = every phone, for ring / ring_stop), DelaySec later
	KindMedia         = "media"          // Action (MediaPause…) on Device
	KindCall          = "call"           // Contact: a name or a number, as typed
	KindMeetingOn     = "meeting_on"     // start listening to a meeting
	KindMeetingOff    = "meeting_off"    // stop listening to it (a recording is saved)
	KindMeetingAnswer = "meeting_answer" // suggest an answer in the meeting
	KindRecordOn      = "record_on"      // start a recorded meeting
	KindRecordOff     = "record_off"     // end the meeting, so its recording is saved
	KindTestOn        = "test_on"        // start a test session (PROTOCOL 66)
	KindScene         = "scene"          // Scene: a shortcut's id
)

// Media actions (KindMedia): the caller maps them to the device's own (pause → pause_media or play_pause…).
const (
	MediaPause      = "pause"
	MediaPlay       = "play"
	MediaNext       = "next"
	MediaPrevious   = "previous"
	MediaVolumeUp   = "volume_up"
	MediaVolumeDown = "volume_down"
	MediaMute       = "mute"
	MediaUnmute     = "unmute"
)

// Limits, as the rest of Orbit has them.
const (
	MaxDelay = 3600 // a delayed action: at most an hour (PROTOCOL 4.1)
	maxText  = 200  // runes: longer text is no command
)

// Command is what a sentence asks for.
type Command struct {
	Kind     string `json:"kind"`
	Action   string `json:"action,omitempty"`   // KindAction: a device action (lock, sleep, …); KindMedia: Media*
	Device   string `json:"device,omitempty"`   // KindAction, KindMedia: the device's id
	DelaySec int    `json:"delaySec,omitempty"` // KindAction: run it this many seconds from now (1..MaxDelay)
	Minutes  int    `json:"minutes,omitempty"`  // KindAction coding_on: for this long (1..1440; 0 = no end)
	Until    string `json:"until,omitempty"`    // KindAction coding_on: until this time, "HH:MM"
	Contact  string `json:"contact,omitempty"`  // KindCall
	Scene    string `json:"scene,omitempty"`    // KindScene
	Text     string `json:"text"`               // for people: "Sleep Desk in 30 min"
}

// Parse reads text as a command; nil when it isn't one (or not clearly).
func Parse(text string, c Ctx) *Command {
	if len([]rune(text)) > maxText {
		return nil
	}
	w0 := polite(words(text))
	if len(w0) == 0 {
		return nil
	}
	if cmd := call(text, w0); cmd != nil {
		return cmd
	}
	s := strings.Join(polite(durations(numbers(w0))), " ")
	for _, f := range []func(string, string, Ctx) *Command{dnd, meeting, scene, coding, saver, device} {
		if cmd := f(s, text, c); cmd != nil {
			return cmd
		}
	}
	return nil
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// orig is part of the sentence as typed (its casing), found by its lowercase words; part itself when it isn't there
// as such.
func orig(text, part string) string {
	if i := strings.Index(strings.ToLower(text), part); i >= 0 && len(text) == len(strings.ToLower(text)) {
		return text[i : i+len(part)]
	}
	return part
}

// ---- calls -----------------------------------------------------------------------------------------------

var (
	reCall = []*regexp.Regexp{
		re(`^(?:call|dial|phone|ring up|video call|facetime) (.+?)(?: (?:on|from|with|using) (?:my |the )?(?:phone|mobile|cell))?$`),
		re(`^give (.+?) a (?:call|ring)$`),
	}
	reNumber    = re(`^\+?\d[\d ]{2,}$`)
	notContacts = []string{"me", "it", "back", "him", "her", "them", "someone", "somebody", "anyone", "my phone", "the phone", "phone"}
)

func call(text string, w []string) *Command {
	s := strings.Join(w, " ")
	for _, r := range reCall {
		m := r.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		who := strings.TrimPrefix(strings.TrimPrefix(m[1], "my "), "the ")
		ww := strings.Fields(who)
		if who == "" || slices.Contains(notContacts, who) || slices.ContainsFunc(durations(numbers(ww)), func(x string) bool { return strings.HasPrefix(x, "#d") }) {
			return nil
		}
		if !reNumber.MatchString(who) {
			who = orig(text, who)
		}
		return &Command{Kind: KindCall, Contact: who, Text: "Call " + who}
	}
	return nil
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// ---- Do Not Disturb ----------------------------------------------------------------------------------------

// Until 5.1 "focus" started a focus session; it now means Do Not Disturb too.
var (
	reDNDOn = []*regexp.Regexp{
		re(`^(?:start|begin|turn on|switch on|enable|enter|go into|activate|start up)? ?(?:the |a |my )?(?:focus|do not disturb|dnd)(?: mode| session| time)?(?: on)?$`),
		re(`^turn (?:the )?(?:focus|do not disturb|dnd)(?: mode)? on$`),
		re(`^(?:i need to|i have to|let me|time to|help me) focus$`),
		re(`^(?:pause|mute|silence) (?:the |my |all )?notifications$`),
	}
	reDNDOff = []*regexp.Regexp{
		re(`^(?:stop|end|turn off|switch off|disable|exit|leave|cancel|quit|finish) (?:the |my )?(?:focus|do not disturb|dnd)(?: mode| session| time)?$`),
		re(`^(?:turn )?(?:the )?(?:focus|do not disturb|dnd)(?: mode)? off$`),
		re(`^(?:resume|unpause|unmute) (?:the |my |all )?notifications$`),
	}
)

func dnd(s, _ string, _ Ctx) *Command {
	for _, r := range reDNDOn {
		if r.MatchString(s) {
			return &Command{Kind: KindDNDOn, Text: "Do Not Disturb for an hour"}
		}
	}
	for _, r := range reDNDOff {
		if r.MatchString(s) {
			return &Command{Kind: KindDNDOff, Text: "End Do Not Disturb"}
		}
	}
	return nil
}

// ---- meetings ----------------------------------------------------------------------------------------------

var meetingPats = []struct {
	kind, text string
	re         *regexp.Regexp
}{
	{KindMeetingOn, "Start listening to this meeting", re(`^(?:start |begin )?(?:listening|listen)(?: in)? (?:to|on) (?:this|the|my|our|a) (?:meeting|call)$`)},
	{KindMeetingOn, "Start listening to this meeting", re(`^(?:start|begin|follow) (?:listening to )?(?:this |the |a |my |our )?meeting(?: mode)?$`)},
	{KindMeetingOn, "Start listening to this meeting", re(`^(?:(?:turn|switch) on meeting mode|meeting mode on)$`)},
	{KindMeetingOff, "Stop listening to the meeting", re(`^(?:stop|end|quit|finish) (?:listening|following)(?: (?:to|on) (?:this|the|my|our) (?:meeting|call))?$`)},
	{KindMeetingOff, "Stop listening to the meeting", re(`^(?:stop|end|finish|leave) (?:the |this |my )?meeting(?: mode)?$`)},
	{KindMeetingOff, "Stop listening to the meeting", re(`^(?:(?:turn|switch) off meeting mode|meeting mode off)$`)},
	{KindMeetingAnswer, "Answer that", re(`^(?:answer (?:that|this)|what should i say|what do i say|help me answer(?: that| this)?|suggest an answer)$`)},
	{KindTestOn, "Start a test session", re(`^(?:start|begin) (?:a |the )?(?:testing|test session)$`)},
	{KindRecordOn, "Start recording a meeting", re(`^(?:start recording|record)(?: (?:this|the|my|our|a) (?:meeting|call))$|^start recording$`)},
	{KindRecordOff, "End the meeting and save the recording", re(`^(?:stop|end|finish) (?:the )?recording(?: (?:of )?(?:this|the|my|our) (?:meeting|call))?$`)},
}

func meeting(s, _ string, _ Ctx) *Command {
	for _, p := range meetingPats {
		if p.re.MatchString(s) {
			return &Command{Kind: p.kind, Text: p.text}
		}
	}
	return nil
}

// ---- shortcuts ---------------------------------------------------------------------------------------------

var reScene = re(`^(?:(?:run|start|play|do|activate|launch|trigger|begin|turn on|switch on) )?(?:the |my )?(.+?)(?: (?:shortcut|scene|routine))?$`)

func scene(s, _ string, c Ctx) *Command {
	m := reScene.FindStringSubmatch(s)
	var hit []Scene
	for _, sc := range c.Scenes {
		n := strings.Join(durations(numbers(words(sc.Name))), " ")
		if n != "" && (n == s || m != nil && n == m[1]) {
			hit = append(hit, sc)
		}
	}
	if len(hit) != 1 {
		return nil
	}
	return &Command{Kind: KindScene, Scene: hit[0].ID, Text: "Run " + hit[0].Name}
}

// ---- Coding mode --------------------------------------------------------------------------------------------

// Coding mode on this PC (PROTOCOL 53): "coding mode on", "coding 2h", "coding until 9", "coding off". Only when this
// PC has it (the feature is on). "eco" and "save power" are Orbit power saver's now (saver).
var (
	codingHead  = `(?:(?:turn|switch) on |start |enable |enter |go into |activate )?(?:the )?coding(?: mode)?(?: on)?`
	reCodingOn  = []*regexp.Regexp{re(`^` + codingHead + `$`), re(`^(?:turn|switch) (?:the )?coding(?: mode)? on$`)}
	reCodingFor = re(`^` + codingHead + `(?: for)? #d(\d+)$`)
	reCodingTil = re(`^` + codingHead + ` (?:until|till|til) (\d{1,2})(?: (\d{2}))?(?: ?(am|pm|oclock))?$`)
	reCodingOff = []*regexp.Regexp{
		re(`^(?:(?:turn|switch) off|stop|end|disable|exit|leave|quit) (?:the )?coding(?: mode)?$`),
		re(`^(?:(?:turn|switch) )?(?:the )?coding(?: mode)? off$`),
	}
)

// ---- Orbit power saver ---------------------------------------------------------------------------------------

// Orbit power saver on this PC (PROTOCOL 18): "power saver on", "orbit power saver", "eco", "eco mode off",
// "save power", "battery saver off". Every PC that lists orbit_saver_on (or, older, power_saver_on) has it.
var (
	saverWord  = `(?:(?:orbit )?(?:power|battery|energy) saver(?: mode)?|orbit saver|eco(?: mode)?)`
	reSaverOn  = []*regexp.Regexp{re(`^(?:(?:turn|switch) on |start |enable |enter |go into |activate )?(?:the )?` + saverWord + `(?: on)?$`), re(`^(?:turn|switch) (?:the )?` + saverWord + ` on$`), re(`^save (?:power|energy|battery)$`)}
	reSaverOff = []*regexp.Regexp{
		re(`^(?:(?:turn|switch) off|stop|end|disable|exit|leave|quit) (?:the )?` + saverWord + `$`),
		re(`^(?:(?:turn|switch) )?(?:the )?` + saverWord + ` off$`),
	}
)

func saver(s, _ string, c Ctx) *Command {
	self, ok := c.self()
	if !ok {
		return nil
	}
	on, off := "orbit_saver_on", "orbit_saver_off"
	if !self.can(on) {
		if !self.can("power_saver_on") { // an older Orbit: the same switch by its old id
			return nil
		}
		on, off = "power_saver_on", "power_saver_off"
	}
	for _, r := range reSaverOff {
		if r.MatchString(s) {
			return &Command{Kind: KindAction, Action: off, Device: self.ID, Text: "Orbithread power saver off"}
		}
	}
	for _, r := range reSaverOn {
		if r.MatchString(s) {
			return &Command{Kind: KindAction, Action: on, Device: self.ID, Text: "Orbithread power saver on"}
		}
	}
	return nil
}

func coding(s, _ string, c Ctx) *Command {
	self, ok := c.self()
	if !ok || !self.can("coding_on") {
		return nil
	}
	on := func(t string) *Command {
		return &Command{Kind: KindAction, Action: "coding_on", Device: self.ID, Text: t}
	}
	for _, r := range reCodingOff {
		if r.MatchString(s) {
			return &Command{Kind: KindAction, Action: "coding_off", Device: self.ID, Text: "Coding mode off"}
		}
	}
	for _, r := range reCodingOn {
		if r.MatchString(s) {
			return on("Coding mode on")
		}
	}
	if m := reCodingFor.FindStringSubmatch(s); m != nil {
		sec := atoi(m[1])
		if sec < 60 || sec > 1440*60 {
			return nil
		}
		cmd := on("Coding mode for " + HumanDelay(sec/60*60))
		cmd.Minutes = sec / 60
		return cmd
	}
	if m := reCodingTil.FindStringSubmatch(s); m != nil {
		h, min := atoi(m[1]), atoi(m[2])
		switch {
		case m[3] == "pm" && h >= 1 && h <= 11:
			h += 12
		case m[3] == "am" && h == 12:
			h = 0
		case m[3] == "am" || m[3] == "pm":
			if h < 1 || h > 12 {
				return nil
			}
		}
		if h > 23 || min > 59 {
			return nil
		}
		at := fmt.Sprintf("%02d:%02d", h, min)
		cmd := on("Coding mode until " + at)
		cmd.Until = at
		return cmd
	}
	return nil
}

// ---- devices -----------------------------------------------------------------------------------------------

// actionPat is a way of saying a device action; d is the device's words in it, need: the device must be said.
type actionPat struct {
	act  string
	need bool
	re   *regexp.Regexp
}

// Device actions, in the order they're tried (the screen before shutting down: "turn off the screen").
var actionPats = []actionPat{
	{"screen_off", false, re(`^(?:turn|switch|shut) off (?:the )?(?:screen|display|monitor)s?(?: (?:on|of) (?P<d>.+))?$`)},
	{"screen_off", false, re(`^(?:turn|switch) (?:the )?(?:screen|display|monitor)s? off(?: (?:on|of) (?P<d>.+))?$`)},
	{"screen_off", false, re(`^(?:screen|display|monitor)s? off(?: (?:on )?(?P<d>.+))?$`)},
	{"screen_off", true, re(`^(?:turn|switch) off (?P<d>.+?) (?:screen|display|monitor)$`)},
	{"screen_off", true, re(`^(?:turn|switch) (?P<d>.+?) (?:screen|display|monitor) off$`)},
	{"lock", false, re(`^lock (?:the |my )?screen$`)},
	{"lock", false, re(`^lock(?: up)?(?: (?P<d>.+?))?(?: up)?$`)},
	{"sleep", true, re(`^(?:put|send|make) (?P<d>.+?) (?:to|into|in) (?:sleep|standby)(?: mode)?$`)},
	{"sleep", true, re(`^(?:put|send) to sleep (?P<d>.+)$`)},
	{"sleep", false, re(`^(?:sleep|suspend|standby)(?: (?P<d>.+))?$`)},
	{"sleep", false, re(`^go to sleep$`)},
	{"hibernate", false, re(`^hibernate(?: (?P<d>.+))?$`)},
	{"hibernate", true, re(`^put (?P<d>.+?) (?:in|into|to) hibernation$`)},
	{"shutdown", false, re(`^(?:shut down|shutdown|power off|power down)(?: (?P<d>.+))?$`)},
	{"shutdown", true, re(`^(?:shut|power) (?P<d>.+?) (?:down|off)$`)},
	{"shutdown", true, re(`^(?:turn|switch) off (?P<d>.+)$`)},
	{"shutdown", true, re(`^(?:turn|switch) (?P<d>.+?) off$`)},
	{"restart", false, re(`^(?:restart|reboot)(?: (?P<d>.+))?$`)},
	{"logoff", false, re(`^(?:log off|logoff|log out|logout|sign out|signout|sign off)(?: (?:of |from )?(?P<d>.+))?$`)},
	{"logoff", true, re(`^(?:log|sign) (?P<d>.+?) (?:off|out)$`)},
	{"keep_awake_on", true, re(`^keep (?P<d>.+?) awake$`)},
	{"keep_awake_on", false, re(`^(?:keep|stay) awake(?: (?:on )?(?P<d>.+))?$`)},
	{"keep_awake_on", true, re(`^(?:do not|never) let (?P<d>.+?) (?:go to )?sleep$`)},
	{"keep_awake_on", false, re(`^(?:turn on|start) keep awake(?: on (?P<d>.+))?$`)},
	{"keep_awake_off", true, re(`^(?:let|allow) (?P<d>.+?) (?:to )?(?:go to )?sleep$`)},
	{"keep_awake_off", false, re(`^allow sleep(?: (?:on )?(?P<d>.+))?$`)},
	{"keep_awake_off", true, re(`^stop keeping (?P<d>.+?) awake$`)},
	{"keep_awake_off", false, re(`^(?:turn off|stop) keep awake(?: on (?P<d>.+))?$`)},
	{"wake", true, re(`^(?:wake up|wake|boot up|boot|turn on|switch on|power on|power up|start up)(?: (?P<d>.+?))?(?: up)?$`)},
	{"ring_stop", false, re(`^stop (?:the )?ringing(?: (?:on )?(?P<d>.+))?$`)},
	{"ring_stop", true, re(`^stop ring (?P<d>.+)$`)},
	{"ring_stop", true, re(`^(?:stop|silence) (?P<d>.+?) (?:from )?ringing$`)},
	{"ring_stop", true, re(`^make (?P<d>.+?) stop ringing$`)},
	{"ring", true, re(`^(?:ring|find|locate|beep|ping)(?: (?P<d>.+))?$`)},
	{"ring", true, re(`^where is (?P<d>.+)$`)},
	{"ring", true, re(`^make (?P<d>.+?) (?:ring|beep)$`)},
	{"ring", true, re(`^(?:i can not|i cannot|i cant|can not|cannot) find (?P<d>.+)$`)},
	{"ring", true, re(`^help me find (?P<d>.+)$`)},
	{"screenshot", true, re(`^(?:take |grab |get |capture )?(?:a )?(?:screenshot|screen shot|screen capture)(?: (?:of|on|from) (?P<d>.+))?$`)},
	{"screenshot", true, re(`^screenshot (?P<d>.+)$`)},
	{"send_clip", true, re(`^(?:send|share|copy|push) (?:my |the )?(?:clipboard|clip)(?: to| with) (?P<d>.+)$`)},
}

// Delayable actions take a delay (PROTOCOL 4.1).
var delayable = map[string]bool{"shutdown": true, "restart": true, "logoff": true, "hibernate": true, "sleep": true, "lock": true}

// actText is how an action reads before the device's name.
var actText = map[string]string{"lock": "Lock", "sleep": "Sleep", "shutdown": "Shut down", "restart": "Restart",
	"logoff": "Sign out", "hibernate": "Hibernate", "screen_off": "Screen off", "wake": "Wake",
	"keep_awake_on": "Keep awake", "keep_awake_off": "Allow sleep", "ring": "Ring", "ring_stop": "Stop ringing",
	"screenshot": "Screenshot", "send_clip": "Send clipboard to"}

var mediaPats = []actionPat{
	{MediaVolumeUp, false, re(`^(?:volume up|louder|(?:a bit |a little )?louder|turn (?:it |the volume |the sound |the music |that )?up|turn up(?: the)?(?: volume| sound| music)?|(?:raise|increase|boost) (?:the )?(?:volume|sound)|make it louder)(?: (?:on|of) (?P<d>.+))?$`)},
	{MediaVolumeDown, false, re(`^(?:volume down|quieter|softer|(?:a bit |a little )?quieter|turn (?:it |the volume |the sound |the music |that )?down|turn down(?: the)?(?: volume| sound| music)?|(?:lower|decrease|reduce) (?:the )?(?:volume|sound)|make it quieter)(?: (?:on|of) (?P<d>.+))?$`)},
	{MediaUnmute, false, re(`^unmute(?: (?:the )?(?:sound|audio|volume))?(?: (?:on )?(?P<d>.+?))?$`)},
	{MediaUnmute, false, re(`^(?:sound on|turn (?:the )?sound (?:back )?on|turn on (?:the )?sound)(?: on (?P<d>.+))?$`)},
	{MediaMute, false, re(`^mute(?: (?:the )?(?:sound|audio|volume))?(?: (?:on )?(?P<d>.+?))?$`)},
	{MediaMute, false, re(`^(?:sound off|turn (?:the )?sound off|turn off (?:the )?sound)(?: on (?P<d>.+))?$`)},
	{MediaNext, false, re(`^(?:next|skip)(?: (?:the |this )?(?:song|track|video|one|it|this))?(?: on (?P<d>.+))?$`)},
	{MediaNext, false, re(`^(?:play |go to )?(?:the )?next (?:song|track|video)(?: on (?P<d>.+))?$`)},
	{MediaPrevious, false, re(`^(?:previous|go back|back)(?: (?:song|track|video))?(?: on (?P<d>.+))?$`)},
	{MediaPrevious, false, re(`^(?:play |go to )?(?:the )?(?:previous|last) (?:song|track|video)(?: again)?(?: on (?P<d>.+))?$`)},
	{MediaPause, false, re(`^(?:pause|stop|halt)(?: (?:the |my |this )?(?:music|song|track|video|media|playback|audio|it|podcast|movie))?(?: on (?P<d>.+))?$`)},
	{MediaPause, true, re(`^pause (?P<d>.+)$`)},
	{MediaPlay, false, re(`^(?:play|resume|continue|unpause)(?: (?:the |my )?(?:music|song|track|video|media|playback|audio|it|podcast|movie))?(?: on (?P<d>.+))?$`)},
	{MediaPlay, false, re(`^start (?:the |my )?(?:music|playback)(?: on (?P<d>.+))?$`)},
	{MediaPlay, true, re(`^resume (?P<d>.+)$`)},
}

var mediaText = map[string]string{MediaPause: "Pause music", MediaPlay: "Play music", MediaNext: "Next track",
	MediaPrevious: "Previous track", MediaVolumeUp: "Volume up", MediaVolumeDown: "Volume down", MediaMute: "Mute",
	MediaUnmute: "Unmute"}

var (
	reDelayEnd   = re(`^(.+?) (?:in|after) (?:#d(\d+)|(\d+(?:\.\d+)?))(?: from now| time)?$`)
	reDelayNow   = re(`^(.+?) #d(\d+) from now$`)
	reDelayStart = re(`^(?:in|after) #d(\d+) (?:then |and )?(.+)$`)
)

// splitDelay takes a delay off a sentence: "sleep desk in 30" → "sleep desk", 1800 (a bare number is minutes).
func splitDelay(s string) (string, int, bool) {
	if m := reDelayEnd.FindStringSubmatch(s); m != nil {
		if m[2] != "" {
			return m[1], atoi(m[2]), true
		}
		f, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			return s, 0, false
		}
		return m[1], int(f*60 + 0.5), true
	}
	if m := reDelayNow.FindStringSubmatch(s); m != nil {
		return m[1], atoi(m[2]), true
	}
	if m := reDelayStart.FindStringSubmatch(s); m != nil {
		return m[2], atoi(m[1]), true
	}
	return s, 0, false
}

func device(s, _ string, c Ctx) *Command {
	core, delay, delayed := splitDelay(s)
	if delayed && (delay < 1 || delay > MaxDelay) {
		return nil
	}
	for _, p := range actionPats {
		m := p.re.FindStringSubmatch(core)
		if m == nil {
			continue
		}
		if cmd := c.action(p, devWords(p.re, m), delay); cmd != nil {
			return cmd
		}
	}
	if delayed {
		return nil
	}
	for _, p := range mediaPats {
		m := p.re.FindStringSubmatch(core)
		if m == nil {
			continue
		}
		if cmd := c.media(p, devWords(p.re, m)); cmd != nil {
			return cmd
		}
	}
	return nil
}

func devWords(r *regexp.Regexp, m []string) []string {
	if i := r.SubexpIndex("d"); i > 0 && i < len(m) {
		return strings.Fields(m[i])
	}
	return nil
}

// action is a device action for the device dw says (none said: this PC, unless the action needs one).
func (c Ctx) action(p actionPat, dw []string, delay int) *Command {
	if delay > 0 && !delayable[p.act] {
		return nil
	}
	devs, said := c.pick(dw)
	if !said {
		if p.need {
			return nil
		}
		if p.act == "ring_stop" { // "stop ringing": every phone that rings
			return &Command{Kind: KindAction, Action: p.act, Text: "Stop ringing"}
		}
		self, ok := c.self()
		if !ok {
			return nil
		}
		devs = []Device{self}
	}
	if len(devs) > 1 && (p.act == "ring" || p.act == "ring_stop") {
		devs = slices.DeleteFunc(devs, func(d Device) bool { return !d.can(p.act) })
		if len(devs) > 1 {
			t := "Ring your phones"
			if p.act == "ring_stop" {
				t = "Stop ringing"
			}
			return &Command{Kind: KindAction, Action: p.act, Text: t}
		}
	}
	if len(devs) != 1 || !devs[0].can(p.act) {
		return nil
	}
	d := devs[0]
	t := actText[p.act] + " " + nameOf(d)
	if delay > 0 {
		t += " in " + HumanDelay(delay)
	}
	return &Command{Kind: KindAction, Action: p.act, Device: d.ID, DelaySec: delay, Text: t}
}

// media is a media action for the device dw says (none said: this PC).
func (c Ctx) media(p actionPat, dw []string) *Command {
	devs, said := c.pick(dw)
	if !said {
		if p.need {
			return nil
		}
		self, ok := c.self()
		if !ok {
			return nil
		}
		devs = []Device{self}
	}
	if len(devs) != 1 {
		return nil
	}
	d := devs[0]
	t := mediaText[p.act]
	if !d.Self {
		t += " on " + nameOf(d)
	}
	return &Command{Kind: KindMedia, Action: p.act, Device: d.ID, Text: t}
}

func nameOf(d Device) string {
	if d.Name == "" {
		return "this PC"
	}
	return d.Name
}
