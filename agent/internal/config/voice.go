// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Voice commands (PROTOCOL 49): "Orbit pause", "Hey Orbit, next track", recognized on this PC by a small offline
// model, from one chosen microphone only. Off by default; Windows only.

// Limits of the voice settings.
const (
	MaxVoiceMic     = 512
	MaxVoiceAliases = 3
	MaxVoiceAlias   = 40
	MaxVoiceOff     = 32
	MaxVoiceCustom  = 100
	MaxVoicePhrase  = 80
	MaxVoiceTarget  = 600
	MaxClaudeDir    = 1024
	MaxClaudeModel  = 64
	MaxClaudeMCP    = 32 // MCP servers allowed in meetings (VoiceClaude.MCP)
	MaxClaudeMCPLen = 64 // … each name's length
	MaxSpeakVoice   = 512
	MinSpeakRate    = -5 // speak.MinRate..MaxRate: how much slower or faster than normal answers are read
	MaxSpeakRate    = 5
	MaxNaturalVoice = 8
	MaxMeetConsent  = 500  // the consent message (VoiceMeeting.Consent), characters
	MaxMeetInstruct = 4000 // the owner's instructions for Claude in meetings (VoiceMeeting.Instructions), characters
)

// DefaultMeetConsent is the consent message the recording card offers to copy (VoiceMeeting.Consent "").
const DefaultMeetConsent = "I'm using a notetaker to record and transcribe this meeting for my notes. Let me know if you'd rather I didn't."

// MeetKeepDays are the choices for how long a meeting's audio and screenshots are kept (VoiceMeeting.KeepDays): -1
// never deleted, else days; 0 in config is the default, MeetKeepDefault.
var MeetKeepDays = []int{-1, 7, 30, 90}

const MeetKeepDefault = 30

// What a recorded meeting's screenshots are of (VoiceMeeting.Shots, PROTOCOL 49.9).
const (
	MeetShotsWindow = "window" // the meeting's window only (the default; "" in config)
	MeetShotsScreen = "screen" // the whole screen the meeting's window is on (or the main one)
	MeetShotsOff    = "off"    // none
)

// Engines that read Claude's answers aloud (VoiceClaude.SpeakEngine).
const (
	SpeakWindows = "windows" // Windows' own speech engine (the default)
	SpeakNatural = "natural" // the natural voice, an offline neural voice downloaded on request
)

// What a call does (VoiceMeeting.Auto, PROTOCOL 49.8).
const (
	MeetAutoOff   = "off"   // nothing
	MeetAutoAsk   = "ask"   // "Meeting detected" offers to start it: Start, or the launcher's hotkey, for 15 s
	MeetAutoStart = "start" // it starts by itself, with Cancel on the island
)

// Speech models (Voice.Model, PROTOCOL 49.1): the ids of voice.Models, the catalogue.
const (
	SpeechLight = "light" // the small model alone (the default; "" too)
	SpeechHeavy = "heavy" // Parakeet 0.6B too, downloaded on request: the small one while it isn't installed
)

// SpeechModels are the ids voice.model takes: SpeechLight, and the models downloaded on request that read what's
// said to Orbit and meetings (the small one while the chosen one isn't installed).
var SpeechModels = []string{SpeechLight, SpeechHeavy, "whisper-distil", "whisper-turbo", "whisper-large"}

// The languages voice reads what's said to Claude in (Voice.Language, PROTOCOL 49.15).
const (
	SpeechEnglish      = "en"    // the default ("" too)
	SpeechHindiEnglish = "hi-en" // Hindi, English, or both in one sentence: needs one of SpeechHindiModels
)

// SpeechHindiModels are the speech models that can read Hindi (voice.Model.Hindi: the multilingual Whispers).
var SpeechHindiModels = []string{"whisper-turbo", "whisper-large"}

// VoiceCommand is the user's own voice command: Phrase (as typed, or as heard when Orbit asked "Did you mean…?" and
// was told) runs Target (voice.Target ID). Learned: added by answering Orbit, not typed.
type VoiceCommand struct {
	Phrase  string `json:"phrase"`
	Target  string `json:"target"`
	Label   string `json:"label,omitempty"` // the target's name when saved, for the list
	Learned bool   `json:"learned,omitempty"`
}

// Voice is the voice-command settings. Mic is a capture endpoint id: only that microphone is listened to, so a
// headset or earbuds connecting (and becoming the default) never start it listening somewhere else. Aliases are
// the learned ways this user's "Orbit" is heard ("a bit"), from training. Off are intents turned off.
type Voice struct {
	Enabled    bool           `json:"enabled"`
	Mic        string         `json:"mic,omitempty"`
	MicName    string         `json:"micName,omitempty"`
	Aliases    []string       `json:"aliases,omitempty"`
	AllowSleep bool           `json:"allowSleep,omitempty"` // "Orbit, go to sleep" puts this PC to sleep
	Off        []string       `json:"off,omitempty"`
	Custom     []VoiceCommand `json:"custom,omitempty"`
	// Mid: "Orbit, <command>" in the middle of other speech runs too (PROTOCOL 49.2); nil = on
	Mid *bool `json:"mid,omitempty"`
	// Model is the speech model for everything voice reads (PROTOCOL 49.1): one of SpeechModels ("" = SpeechLight)
	Model   string       `json:"model,omitempty"`
	Claude  VoiceClaude  `json:"claude"`  // "Orbit, ask Claude …" (PROTOCOL 49.7)
	Meeting VoiceMeeting `json:"meeting"` // listening to a meeting (PROTOCOL 49.8)
	// Language is what questions for Claude are said in (PROTOCOL 49.15): SpeechEnglish ("") or SpeechHindiEnglish
	Language string `json:"language,omitempty"`
	// Languages are the languages spoken (SpeechLanguages codes, the first one first), when they are others than
	// English or Hindi and English, which stay in Language for an older Orbit. One: everything is read in it; more: each
	// clip in whichever of them it is. It takes a multilingual model, as Hindi does.
	Languages []string `json:"languages,omitempty"`
	// Dictation: hold a shortcut, speak, and the words are typed into the app in front (PROTOCOL 49.18)
	Dictation VoiceDictation `json:"dictation"`
	// Launcher is what the quick launcher's shortcut opens (PROTOCOL 49.20): LauncherSearch ("") or LauncherVoice
	Launcher string `json:"launcher,omitempty"`
	// Fallback: what Orbit doesn't know goes to Claude Code (PROTOCOL 49.20); off by default
	Fallback VoiceFallback `json:"fallback,omitzero"`
	// Listen is how voice listens (PROTOCOL 49.22): ListenLive ("", always listening for "Orbit, …") or ListenDemand
	// (only when a shortcut, a meeting or an answer's follow-up asks for it)
	Listen string `json:"listen,omitempty"`
	// Work is where heavy work runs: here, or on another paired PC (PROTOCOL 61, voice_work.go)
	Work VoiceWork `json:"work,omitzero"`
}

// How voice listens (Voice.Listen, PROTOCOL 49.22).
const (
	ListenLive   = ""       // always listening for "Orbit, …" (the default)
	ListenDemand = "demand" // the microphone is opened only when a shortcut, a meeting or a follow-up asks for it
)

// Live: voice listens for "Orbit, …" all the time it's on (the default); false: only on demand.
func (v Voice) Live() bool { return v.Listen != ListenDemand }

// VoiceDictation is Dictation's settings (PROTOCOL 49.18): off, and each shortcut unset, until picked. Works with voice
// commands off; uses Voice's microphone and speech model, and its languages unless Language says otherwise.
type VoiceDictation struct {
	On     bool   `json:"on,omitempty"`
	Hold   string `json:"hold,omitempty"`   // hold to dictate: a preset id (platform.DictKeys); "" = none
	Toggle string `json:"toggle,omitempty"` // hands-free, press to start and again to stop: the same
	// Clean: the text goes to Claude Code to be tidied before it's typed (PROTOCOL 49.18); off by default
	Clean      bool   `json:"clean,omitempty"`
	CleanModel string `json:"cleanModel,omitempty"` // Claude's model for it ("" = ClaudeModelFast)
	// Copy: what was typed also goes on this PC's clipboard, marked private (never synced or kept in the history);
	// on by default since 5.2
	Copy bool `json:"copy"`
	// Pointer: while a dictation is heard or written, a small sign follows the mouse pointer instead of the island's
	// sign and panel (Windows); on by default since 5.2
	Pointer bool `json:"pointer"`
	// Language is what dictations are read in: "" (as Language above says), SpeechEnglish or SpeechHindiEnglish
	Language string `json:"language,omitempty"`
	// Speech is the speech model that reads dictations (PROTOCOL 49.20): "" the one commands use (Voice.Speech), else
	// one of SpeechModels
	Speech string `json:"speech,omitempty"`
}

// MaxDictKey is the longest preset id kept.
const MaxDictKey = 32

// Keys is what the shortcut watcher needs ("" while it watches nothing): on, with at least one shortcut.
func (d VoiceDictation) Keys() string {
	if !d.On || d.Hold == "" && d.Toggle == "" {
		return ""
	}
	return d.Hold + "\x00" + d.Toggle
}

// VoiceMeeting is listening to a meeting (PROTOCOL 49.8). A meeting itself is never on after a restart; these are
// how it starts and the hotkey.
type VoiceMeeting struct {
	// Model is where the speech model was chosen before Voice.Model (meetings only): read as its fallback, moved
	// there by fix, never written.
	Model string `json:"model,omitempty"`
	// Auto is what a call does (MeetAutoOff, MeetAutoAsk or MeetAutoStart; "" or anything else: read from AutoOff)
	Auto string `json:"auto,omitempty"`
	// AutoOff is the older switch: a call doesn't start a meeting by itself (on by default). Read when Auto is unset,
	// where on means MeetAutoAsk; kept in step with Auto so an older Orbit reads the same.
	AutoOff bool `json:"autoOff,omitempty"`
	// HotkeyOff: the quick launcher's hotkey always opens the launcher, also during a meeting (by default it asks for an
	// answer then)
	HotkeyOff bool `json:"hotkeyOff,omitempty"`
	// Record: a meeting Orbit listens to is also recorded (audio, screenshots of the meeting window, the transcript,
	// notes after it: PROTOCOL 49.9); off by default
	Record bool `json:"record,omitempty"`
	// AskOff: recording starts without waiting for Start recording on the island (by default it waits)
	AskOff bool `json:"askOff,omitempty"`
	// Consent is the message the recording card offers to copy into the meeting's chat ("" = DefaultMeetConsent)
	Consent string `json:"consent,omitempty"`
	// KeepDays: a recording's audio and screenshots are deleted after this many days (-1 never; 0 = MeetKeepDefault);
	// the notes and the transcript stay
	KeepDays int `json:"keepDays,omitempty"`
	// Instructions are the owner's own words for Claude in meetings (who they are, their role, the project, how they
	// like to answer): sent before Orbit's instruction with every answer and with the notes. Never logged.
	Instructions string `json:"instructions,omitempty"`
	// Shots is what a recording's screenshots are of: MeetShotsScreen, MeetShotsOff, else ("") the meeting's window
	Shots string `json:"shots,omitempty"`
	// ClaudeModel is Claude's model for meetings: answers during one, the notes after. "" (an older config, or none
	// chosen yet) is Claude.Model's, which the first change of Ask Claude's model copies here (Voice.KeepMeetModel).
	ClaudeModel string `json:"claudeModel,omitempty"`
	// Speech is the speech model that reads meetings: "" the one commands use (Voice.Speech), else one of SpeechModels
	Speech string `json:"speech,omitempty"`
	// CatchOff: what the reader skipped in a recorded meeting is dropped, as before (by default it's read from the
	// saved sound after the meeting, before the notes: PROTOCOL 49.9)
	CatchOff bool `json:"catchOff,omitempty"`
	// Readers is how many stretches the passes after meetings read side by side, all of them together: 0 (the
	// default) decides: one, measured quickest (PROTOCOL 49.9); at most MeetReadersMost
	Readers int `json:"readers,omitempty"`
}

// MeetReadersMost is the most voice.meeting.readers may be.
const MeetReadersMost = 8

// CatchOn: what the reader skipped in a recorded meeting is read from the saved sound after it (the default).
func (m VoiceMeeting) CatchOn() bool { return !m.CatchOff }

// ShotsMode is what a recording's screenshots are of: MeetShotsWindow, MeetShotsScreen or MeetShotsOff.
func (m VoiceMeeting) ShotsMode() string {
	if m.Shots == MeetShotsScreen || m.Shots == MeetShotsOff {
		return m.Shots
	}
	return MeetShotsWindow
}

// AskOn: recording waits for Start recording on the island (the default).
func (m VoiceMeeting) AskOn() bool { return !m.AskOff }

// ConsentText is the consent message to offer.
func (m VoiceMeeting) ConsentText() string {
	if t := strings.TrimSpace(m.Consent); t != "" {
		return t
	}
	return DefaultMeetConsent
}

// Keep is how many days a recording's audio and screenshots are kept (-1: never deleted).
func (m VoiceMeeting) Keep() int {
	if m.KeepDays == 0 {
		return MeetKeepDefault
	}
	return m.KeepDays
}

// Speech is the speech model chosen (Model, or the meeting's older choice): one of SpeechModels.
func (v Voice) Speech() string {
	m := v.Model
	if m == "" && v.Meeting.Model == SpeechHeavy {
		m = SpeechHeavy
	}
	if m == "" || !slices.Contains(SpeechModels, m) {
		return SpeechLight
	}
	return m
}

// Heavy: a model other than the light one is chosen (a download of its own that reads what's said to Orbit and
// meetings).
func (v Voice) Heavy() bool { return v.Speech() != SpeechLight }

// MaxSpeechLanguages is how many languages voice tells apart at once: a short clip is guessed wrong more often among
// many.
const MaxSpeechLanguages = 8

// SpeechLanguages are the languages the multilingual models (SpeechHindiModels, Whisper) read well, by Whisper's codes.
var SpeechLanguages = []SpeechLanguage{{"en", "English"}, {"hi", "Hindi"}, {"ar", "Arabic"}, {"bg", "Bulgarian"}, {"ca", "Catalan"},
	{"zh", "Chinese"}, {"hr", "Croatian"}, {"cs", "Czech"}, {"da", "Danish"}, {"nl", "Dutch"}, {"fi", "Finnish"},
	{"fr", "French"}, {"de", "German"}, {"el", "Greek"}, {"he", "Hebrew"}, {"hu", "Hungarian"}, {"id", "Indonesian"},
	{"it", "Italian"}, {"ja", "Japanese"}, {"kn", "Kannada"}, {"ko", "Korean"}, {"mr", "Marathi"}, {"ne", "Nepali"},
	{"no", "Norwegian"}, {"fa", "Persian"}, {"pl", "Polish"}, {"pt", "Portuguese"}, {"ro", "Romanian"}, {"ru", "Russian"},
	{"sr", "Serbian"}, {"sk", "Slovak"}, {"es", "Spanish"}, {"sv", "Swedish"}, {"ta", "Tamil"}, {"th", "Thai"},
	{"tr", "Turkish"}, {"uk", "Ukrainian"}, {"ur", "Urdu"}, {"vi", "Vietnamese"}}

// SpeechLanguage is a language voice can read: its code and English name.
type SpeechLanguage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SpeechLanguageName is language id's name ("" when voice doesn't have it).
func SpeechLanguageName(id string) string {
	if i := slices.IndexFunc(SpeechLanguages, func(l SpeechLanguage) bool { return l.ID == id }); i >= 0 {
		return SpeechLanguages[i].Name
	}
	return ""
}

// Langs are the languages spoken to Orbit: Languages, else what Language says.
func (v Voice) Langs() []string {
	switch {
	case len(v.Languages) > 0:
		return slices.Clone(v.Languages)
	case v.Language == SpeechHindiEnglish:
		return []string{"en", "hi"}
	}
	return []string{SpeechEnglish}
}

// SetLangs chooses the languages spoken (false: none, too many, or one voice doesn't have). English alone, and English
// with Hindi, are kept as Language, as before 5.2.
func (v *Voice) SetLangs(ids []string) bool {
	var out []string
	for _, id := range ids {
		if SpeechLanguageName(id) == "" {
			return false
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 || len(out) > MaxSpeechLanguages {
		return false
	}
	v.Language, v.Languages = "", nil
	switch {
	case len(out) == 1 && out[0] == SpeechEnglish:
	case len(out) == 2 && slices.Contains(out, "en") && slices.Contains(out, "hi"):
		v.Language = SpeechHindiEnglish
	default:
		v.Languages = out
	}
	return true
}

// ReadLang is what questions are read in, as voice.Engine.TranscribeLang takes it: SpeechEnglish, SpeechHindiEnglish,
// or the codes of Languages with commas.
func (v Voice) ReadLang() string {
	if len(v.Languages) > 0 {
		return strings.Join(v.Languages, ",")
	}
	return v.Lang()
}

// DictReadLang is ReadLang for dictations: Dictation's own language when it has one.
func (v Voice) DictReadLang() string {
	if l := v.Dictation.Language; l == SpeechEnglish || l == SpeechHindiEnglish {
		return l
	}
	return v.ReadLang()
}

// Lang is the language chosen for questions: SpeechEnglish or SpeechHindiEnglish (other ones: Langs).
func (v Voice) Lang() string {
	if v.Language == SpeechHindiEnglish {
		return SpeechHindiEnglish
	}
	return SpeechEnglish
}

// DictHindi: dictations are read in Hindi and English, or in the other languages chosen (DictReadLang), by a speech
// model reading dictations (DictSpeech) that can.
func (v Voice) DictHindi() bool {
	return v.DictReadLang() != SpeechEnglish && slices.Contains(SpeechHindiModels, v.DictSpeech())
}

// Hindi: questions are read in Hindi and English, or in the other languages chosen (ReadLang), which needs a speech
// model that can (SpeechHindiModels; whether it is installed and loaded is the listener's).
func (v Voice) Hindi() bool {
	return v.ReadLang() != SpeechEnglish && slices.Contains(SpeechHindiModels, v.Speech())
}

// AutoMode is what a call does: MeetAutoOff, MeetAutoAsk (the default, and the older switch on) or MeetAutoStart.
func (m VoiceMeeting) AutoMode() string {
	switch {
	case m.Auto == MeetAutoOff || m.Auto == MeetAutoAsk || m.Auto == MeetAutoStart:
		return m.Auto
	case m.AutoOff:
		return MeetAutoOff
	}
	return MeetAutoAsk
}

// SetAuto chooses what a call does (one of AutoMode's), keeping the older switch in step.
func (m *VoiceMeeting) SetAuto(mode string) { m.Auto, m.AutoOff = mode, mode == MeetAutoOff }

// AutoOn: calls are watched for (asked about or started by themselves; the default).
func (m VoiceMeeting) AutoOn() bool { return m.AutoMode() != MeetAutoOff }

// HotkeyOn: the quick launcher's hotkey asks for an answer while a meeting is on (the default).
func (m VoiceMeeting) HotkeyOn() bool { return !m.HotkeyOff }

// MidOn: "Orbit, <command>" in the middle of speech runs (the default).
func (v Voice) MidOn() bool { return v.Mid == nil || *v.Mid }

// VoiceClaude is asking Claude by voice (PROTOCOL 49.7): what follows "Orbit, ask Claude" goes as text to Claude
// Code on this PC, which may read the files in Dir and search the web, nothing else. Off by default.
type VoiceClaude struct {
	Enabled    bool   `json:"enabled"`
	Dir        string `json:"dir,omitempty"`        // the folder Claude works in ("" = the user's home folder)
	FollowUp   *bool  `json:"followUp,omitempty"`   // listen for a follow-up question after an answer; nil = on
	Model      string `json:"model,omitempty"`      // "" = ClaudeModelDefault; else an alias or a model's full name
	Speak      *bool  `json:"speak,omitempty"`      // read answers aloud; nil = on
	SpeakVoice string `json:"speakVoice,omitempty"` // the Windows voice's id ("" = the system's default voice)
	SpeakRate  int    `json:"speakRate,omitempty"`  // MinSpeakRate..MaxSpeakRate, 0 = normal (both engines)
	// SpeakEngine reads them: SpeakWindows ("" too) or SpeakNatural
	SpeakEngine  string `json:"speakEngine,omitempty"`
	NaturalVoice string `json:"naturalVoice,omitempty"` // the natural voice's id ("F1"…"M5"; "" = F1)
	// MCP are the user's own Claude Code MCP servers (by name) a meeting's Claude session may use; none by default
	MCP []string `json:"mcp,omitempty"`
	// MCPAsk are the MCP servers the plain conversation may use (outside meetings): "" none, ClaudeMCPAskTicked, ClaudeMCPAskAll
	MCPAsk string `json:"mcpAsk,omitempty"`
	// Where Claude Code runs (voice_claude_where.go): "" = on this computer, ClaudeWhereWSL = inside WSL (Windows)
	Where  string `json:"where,omitempty"`
	Distro string `json:"distro,omitempty"` // the WSL distribution ("" = WSL's default)
	WSLDir string `json:"wslDir,omitempty"` // the folder Claude works in inside WSL, a Linux path ("" = the user's home)
}

// ClaudeModelDefault is the model Claude answers with when none is chosen: Claude Code's alias for the latest Opus.
const ClaudeModelDefault = "opus"

// ModelName is the model to pass to Claude Code: Model, else ClaudeModelDefault.
func (c VoiceClaude) ModelName() string {
	if c.Model == "" {
		return ClaudeModelDefault
	}
	return c.Model
}

// ClaudeMCPName reports whether n can be an allowed MCP server's name: what Claude Code's tool names
// (mcp__<name>__<tool>) can carry, and nothing a command line or a settings file could read as anything else.
func ClaudeMCPName(n string) bool {
	if n == "" || len(n) > MaxClaudeMCPLen {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Natural: the natural voice reads answers (when it's installed).
func (c VoiceClaude) Natural() bool { return c.SpeakEngine == SpeakNatural }

// FollowUpOn: listen for a follow-up after an answer (the default).
func (c VoiceClaude) FollowUpOn() bool { return c.FollowUp == nil || *c.FollowUp }

// SpeakOn: read answers aloud (the default).
func (c VoiceClaude) SpeakOn() bool { return c.Speak == nil || *c.Speak }

func (c VoiceClaude) clone() VoiceClaude {
	c.FollowUp = cloneBool(c.FollowUp)
	c.Speak = cloneBool(c.Speak)
	c.MCP = slices.Clone(c.MCP)
	return c
}

// VoiceAlias reports whether a is a usable learned alias: one or two lowercase words.
func VoiceAlias(a string) bool {
	if a == "" || len(a) > MaxVoiceAlias || a != strings.TrimSpace(a) {
		return false
	}
	f := strings.Fields(a)
	if len(f) > 2 || strings.Join(f, " ") != a {
		return false
	}
	for _, r := range a {
		if !(r >= 'a' && r <= 'z' || r == '\'' || r == ' ') {
			return false
		}
	}
	return true
}

// Key is what needs the listener restarted when it changes ("" = off).
func (v Voice) Key() string {
	if !v.Enabled {
		return ""
	}
	k := v.Mic + "\x00" + strings.Join(v.Aliases, "\x01")
	if v.Claude.Enabled { // the listener hears "ask Claude" only while this is on
		k += "\x00claude"
	}
	if !v.MidOn() { // … and "Orbit, <command>" in the middle of speech only while this is on
		k += "\x00nomid"
	}
	if v.Heavy() { // … and loads the chosen model only while it's chosen
		k += "\x00" + v.Speech()
	}
	if v.Hindi() { // … and reads questions in Hindi and English (or others) only while that is chosen
		k += "\x00" + v.ReadLang()
	}
	return k
}

// fix drops bad values (a hand-edited file) and turns voice off without a microphone.
func (v *Voice) fix() (changed bool) {
	if len(v.Mic) > MaxVoiceMic {
		v.Mic, changed = "", true
	}
	if len(v.MicName) > MaxVoiceMic {
		v.MicName, changed = "", true
	}
	var keep []string
	for _, a := range v.Aliases {
		if VoiceAlias(a) && len(keep) < MaxVoiceAliases {
			keep = append(keep, a)
		}
	}
	if len(keep) != len(v.Aliases) {
		v.Aliases, changed = keep, true
	}
	if len(v.Off) > MaxVoiceOff {
		v.Off, changed = v.Off[:MaxVoiceOff], true
	}
	var cust []VoiceCommand
	for _, c := range v.Custom {
		if c.Phrase != "" && len(c.Phrase) <= MaxVoicePhrase && c.Target != "" && len(c.Target) <= MaxVoiceTarget &&
			len(c.Label) <= MaxVoicePhrase && len(cust) < MaxVoiceCustom {
			cust = append(cust, c)
		}
	}
	if len(cust) != len(v.Custom) {
		v.Custom, changed = cust, true
	}
	if v.Enabled && v.Mic == "" {
		v.Enabled, changed = false, true
	}
	if len(v.Claude.Dir) > MaxClaudeDir {
		v.Claude.Dir, changed = "", true
	}
	if len(v.Claude.Model) > MaxClaudeModel {
		v.Claude.Model, changed = "", true
	}
	var mcp []string
	for _, n := range v.Claude.MCP {
		if ClaudeMCPName(n) && !slices.Contains(mcp, n) && len(mcp) < MaxClaudeMCP {
			mcp = append(mcp, n)
		}
	}
	if len(mcp) != len(v.Claude.MCP) {
		v.Claude.MCP, changed = mcp, true
	}
	if !ClaudeMCPAskOK(v.Claude.MCPAsk) {
		v.Claude.MCPAsk, changed = "", true
	}
	if v.Claude.fixWhere() {
		changed = true
	}
	if len(v.Claude.SpeakVoice) > MaxSpeakVoice {
		v.Claude.SpeakVoice, changed = "", true
	}
	if v.Claude.SpeakRate < MinSpeakRate || v.Claude.SpeakRate > MaxSpeakRate {
		v.Claude.SpeakRate, changed = 0, true
	}
	if e := v.Claude.SpeakEngine; e != "" && e != SpeakWindows && e != SpeakNatural {
		v.Claude.SpeakEngine, changed = "", true
	}
	if len(v.Claude.NaturalVoice) > MaxNaturalVoice {
		v.Claude.NaturalVoice, changed = "", true
	}
	if m := v.Model; m != "" && !slices.Contains(SpeechModels, m) {
		v.Model, changed = "", true
	}
	if l := v.Language; l != "" && l != SpeechEnglish && l != SpeechHindiEnglish {
		v.Language, changed = "", true
	}
	if l := v.Languages; len(l) > 0 && (!v.SetLangs(l) || !slices.Equal(l, v.Languages)) {
		v.Languages, changed = nil, true
	}
	if m := v.Meeting.Model; m != "" { // the older place of the choice: moved to Model
		if v.Model == "" && (m == SpeechLight || m == SpeechHeavy) {
			v.Model = m
		}
		v.Meeting.Model, changed = "", true
	}
	if utf8.RuneCountInString(v.Meeting.Consent) > MaxMeetConsent {
		v.Meeting.Consent, changed = "", true
	}
	if utf8.RuneCountInString(v.Meeting.Instructions) > MaxMeetInstruct {
		v.Meeting.Instructions, changed = "", true
	}
	if d := v.Meeting.KeepDays; d != 0 && !slices.Contains(MeetKeepDays, d) {
		v.Meeting.KeepDays, changed = 0, true
	}
	if v.Listen != ListenLive && v.Listen != ListenDemand {
		v.Listen, changed = ListenLive, true
	}
	if v.Work.fix() {
		changed = true
	}
	if v.fixUses() { // PROTOCOL 49.20 (voice_uses.go)
		changed = true
	}
	if d := &v.Dictation; len(d.Hold) > MaxDictKey || len(d.Toggle) > MaxDictKey || d.Hold != "" && d.Hold == d.Toggle {
		d.Hold, d.Toggle, changed = "", "", true
	}
	if l := v.Dictation.Language; l != "" && l != SpeechEnglish && l != SpeechHindiEnglish {
		v.Dictation.Language, changed = "", true
	}
	return changed
}
