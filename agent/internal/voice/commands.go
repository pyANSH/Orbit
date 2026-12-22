// SPDX-License-Identifier: GPL-3.0-or-later

// Package voice is Orbit's own offline voice commands (PROTOCOL 49): one chosen microphone is watched for speech
// (Silero VAD); each stretch of speech is written down by a speech model (NVIDIA Parakeet 110M, English, run by
// sherpa-onnx) and, when it starts with "Orbit" ("Orbit pause", "Hey Orbit, next track"), matched to something Orbit
// can do. The models and their runtime are downloaded once when the feature is turned on; recognition then runs on
// this PC only.
//
// commands.go has the built-in commands, match.go finds "Orbit" and the commands in what was heard, fuzzy.go
// matches a command to what Orbit can run, session.go is the listening loop, learn.go learns how this user says
// "Orbit", meeting.go cuts a meeting into a transcript, install.go fetches the models, sherpa_windows.go runs them.
package voice

// Intents: what a command does. The server maps each to an Orbit action.
const (
	Pause      = "pause"
	Play       = "play"
	Next       = "next"
	Previous   = "previous"
	VolumeUp   = "volume_up"
	VolumeDown = "volume_down"
	Mute       = "mute"
	Unmute     = "unmute"
	Lock       = "lock"
	ScreenOff  = "screen_off"
	FindPhone  = "find_phone"
	StopRing   = "stop_ring"
	DNDOn      = "focus_on"  // Do Not Disturb (the id is focus's, which it replaced in 5.1: stored settings name it)
	DNDOff     = "focus_off" //
	Sleep      = "sleep"     // only with "Allow sleep by voice"
	// meetings (PROTOCOL 49.8)
	MeetingOn     = "meeting_on"
	MeetingOff    = "meeting_off"
	MeetingAnswer = "meeting_answer"
	MeetingTest   = "meeting_test" // a test session (PROTOCOL 66)
)

// Command is one thing that can be said after the wake word.
type Command struct {
	Intent  string   `json:"intent"`
	Label   string   `json:"label"`   // for people: "Pause music"
	Phrases []string `json:"phrases"` // lowercase, the first is the one to show
}

// Commands are every command, in the order the settings page lists them.
var Commands = []Command{
	{Pause, "Pause music or video", []string{"pause", "pause music", "pause the music", "stop", "stop music", "stop the music"}},
	{Play, "Play / resume", []string{"play", "resume", "play music", "continue"}},
	{Next, "Next track", []string{"next", "next track", "next song", "skip", "skip song", "skip this"}},
	{Previous, "Previous track", []string{"previous", "previous track", "previous song", "go back", "last song"}},
	{VolumeUp, "Volume up", []string{"volume up", "louder", "turn it up", "turn up"}},
	{VolumeDown, "Volume down", []string{"volume down", "quieter", "softer", "turn it down", "turn down"}},
	{Mute, "Mute", []string{"mute", "sound off"}},
	{Unmute, "Unmute", []string{"unmute", "sound on"}},
	{Lock, "Lock this PC", []string{"lock", "lock the computer", "lock computer", "lock the pc", "lock pc", "lock screen"}},
	{ScreenOff, "Turn the screen off", []string{"screen off", "turn off the screen", "turn off screen"}},
	{FindPhone, "Ring my phone", []string{"find my phone", "ring my phone", "where is my phone", "find phone", "ring phone"}},
	{StopRing, "Stop ringing", []string{"stop ringing", "stop ring"}},
	{DNDOn, "Turn on Do Not Disturb for an hour", []string{"do not disturb", "do not disturb on", "focus", "start focus", "focus on", "focus mode", "pause notifications"}},
	{DNDOff, "Turn off Do Not Disturb", []string{"do not disturb off", "stop focus", "end focus", "focus off", "resume notifications"}},
	{Sleep, "Put this PC to sleep", []string{"go to sleep", "sleep"}},
	{MeetingOn, "Start listening to a meeting", []string{"start meeting", "start the meeting", "meeting mode on"}},
	{MeetingOff, "Stop listening to the meeting", []string{"stop meeting", "end meeting", "meeting mode off", "stop the meeting", "end the meeting"}},
	{MeetingAnswer, "Suggest an answer in a meeting", []string{"answer that", "answer this", "what should i say", "help me answer"}},
	{MeetingTest, "Start a test session", []string{"start testing", "start test session", "begin testing"}},
}

// Wake is the wake word; Lead are words that may come before it ("hey Orbit").
var (
	Wake = "orbit"
	Lead = []string{"hey", "hi", "okay", "ok"}
)

// Find is the command with this intent.
func Find(intent string) (Command, bool) {
	for _, c := range Commands {
		if c.Intent == intent {
			return c, true
		}
	}
	return Command{}, false
}
