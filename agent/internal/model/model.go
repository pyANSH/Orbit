// SPDX-License-Identifier: GPL-3.0-or-later

// Package model holds the wire types of the Orbit protocol (docs/PROTOCOL.md section 3).
package model

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	App          = "orbit"
	ProtoVersion = 1
	DefaultPort  = 17800
	// LegacyPort was the first default. WSL's mirrored networking reserves 44620-48715 on Windows,
	// so configs still on it are moved to DefaultPort.
	LegacyPort = 47800
)

// Battery is omitted (nil) for devices without a battery or when unknown.
type Battery struct {
	Level    int  `json:"level"`
	Charging bool `json:"charging"`
	Plugged  bool `json:"plugged"`
}

type Network struct {
	Type        string `json:"type"` // wifi | ethernet | cellular | vpn | none | unknown
	SSID        string `json:"ssid,omitempty"`
	Signal      int    `json:"signal,omitempty"`
	LanIP       string `json:"lanIp,omitempty"`
	TailscaleIP string `json:"tailscaleIp,omitempty"`
	LatencyMs   int    `json:"latencyMs,omitempty"`
	Open        bool   `json:"-"` // Wi-Fi the OS says is unencrypted; false: encrypted, wired or unknown
}

type WakeInfo struct {
	MAC       string `json:"mac"`
	Broadcast string `json:"broadcast,omitempty"`
	Iface     string `json:"iface,omitempty"`
}

// Location is a position fix (PROTOCOL 9). Source: gps | network | windows | macos | disconnect.
type Location struct {
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	AccuracyM float64   `json:"accuracyM,omitempty"`
	Time      time.Time `json:"time"`
	Source    string    `json:"source,omitempty"`
}

// Accessory is a Bluetooth device paired with a host (PROTOCOL 3, 9). Kind: headphones | earbuds | speaker | mouse |
// keyboard | controller | phone | watch | tag | other.
type Accessory struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Kind          string     `json:"kind"`
	Battery       *Battery   `json:"battery,omitempty"`
	Connected     bool       `json:"connected"`
	Location      *Location  `json:"location,omitempty"`      // where the host was when it last disconnected
	LastConnected *time.Time `json:"lastConnected,omitempty"` // last time it was seen connected
	// Ring: the host can ring it right now (an agent: it is connected and has an active audio output there). Agents
	// only get ring for accessories that say so; phones also for earbuds/headphones by kind (PROTOCOL 9).
	Ring bool `json:"ring,omitempty"`
	// Source "findhub": a tag in Google's Find Hub that the phone only lists (docs/PHONE-LINK.md 5): its Device gets
	// caps ["findhub"] and primary "find" (UIs open Find Hub), never ring. "" = a Bluetooth device of the host.
	Source string `json:"source,omitempty"`
	// Container is the PnP container id of the device on this PC ("{…}", lowercase) — ties it to its audio
	// endpoints. Never sent.
	Container string `json:"-"`
}

type CustomAction struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Output bool   `json:"output,omitempty"` // runs hidden with its output sent back (PROTOCOL 28.1)
}

type Status struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Hostname      string         `json:"hostname"`
	Kind          string         `json:"kind"`
	OS            string         `json:"os"`
	Version       string         `json:"version"`
	Battery       *Battery       `json:"battery,omitempty"`
	Network       Network        `json:"network"`
	Wake          []WakeInfo     `json:"wake,omitempty"`
	Accessories   []Accessory    `json:"accessories,omitempty"`
	UptimeSec     int64          `json:"uptimeSec"`
	Actions       []string       `json:"actions"`
	CustomActions []CustomAction `json:"customActions,omitempty"`
	DryRun        bool           `json:"dryRun"`
	Location      *Location      `json:"location,omitempty"` // laptops with Windows location on and config "location"
	Pending       *Pending       `json:"pending,omitempty"`  // a delayed action is scheduled (PROTOCOL 16)
	Upcoming      []Upcoming     `json:"upcoming,omitempty"` // routines about to run here, soonest first (PROTOCOL 26.6)
	KeepAwake     bool           `json:"keepAwake,omitempty"`
	// Orbit power saver is on (PROTOCOL 18): Orbit's own low-resource mode. powerSaver says the same for phones and
	// PCs from before it (it was the system power plan's switch until Orbit power saver took its place).
	OrbitSaver    bool      `json:"orbitSaver,omitempty"`
	OrbitSaverWhy string    `json:"orbitSaverWhy,omitempty"` // "hand" | "battery" (on by the battery rule) while on
	PowerSaver    bool      `json:"powerSaver,omitempty"`
	Volume        *Volume   `json:"volume,omitempty"`  // default render endpoint (Windows)
	Connect       *Connect  `json:"connect,omitempty"` // home network / Bluetooth transports (PROTOCOL 20.3)
	Media         *Media    `json:"media,omitempty"`   // the current Windows media session (PROTOCOL 22.1)
	DNDState                // Do Not Disturb: dnd, dndSettable, dndFollowing (docs/SYNC.md 4)
	Time          time.Time `json:"time"`

	// gaming mode is on (PROTOCOL 18.1); gamingUntil: switched on by hand until then (absent while on: a full-screen game)
	Gaming      bool       `json:"gaming,omitempty"`
	GamingUntil *time.Time `json:"gamingUntil,omitempty"`

	// Coding mode (feature "coding", PROTOCOL 53): absent while the feature is off here
	CodingMode *CodingStatus `json:"codingMode,omitempty"`

	// Features: the features on and off on this PC (PROTOCOL 48.5), so other devices can say "9 of 14 features on";
	// absent from an older PC
	Features *FeatureState `json:"features,omitempty"`

	// Look: how this PC is drawn on other devices (PROTOCOL 69); absent from an older PC
	Look *Look `json:"look,omitempty"`
	// Looks: what was chosen for devices that aren't PCs, by Device.ID (PROTOCOL 69.1)
	Looks Looks `json:"looks,omitempty"`
}

// FeatureState is a PC's feature switches (PROTOCOL 48.5): the ids on and off there, in the shared list's order; with
// both a device knows which features that PC has at all.
type FeatureState struct {
	On  []string `json:"on"`
	Off []string `json:"off"`
}

// CodingStatus is Coding mode on a PC (PROTOCOL 53): on or off, who decided (auto | manual | test | pause, "" = off
// by the schedule), until when (RFC 3339; absent = no set end), the schedule mode (auto | manual | off), an agent's
// pause, the power meter's readings when one is set up, and whether a CPU setting needs admin rights.
type CodingStatus struct {
	On          bool     `json:"on"`
	Source      string   `json:"source,omitempty"`
	Until       string   `json:"until,omitempty"`
	Schedule    string   `json:"schedule"`
	PausedUntil string   `json:"pausedUntil,omitempty"`
	PausedBy    string   `json:"pausedBy,omitempty"`
	Watts       *float64 `json:"watts,omitempty"`
	CostToday   *float64 `json:"costToday,omitempty"`
	Currency    string   `json:"currency,omitempty"`
	NeedsAdmin  bool     `json:"needsAdmin,omitempty"`
	// Hand: "on" or "off" while a hand choice holds (HandUntil: until then, RFC 3339; absent = until changed). Auto
	// mode waits for it to end; POST /api/coding/mode {"auto":true} ends it at once.
	Hand      string `json:"hand,omitempty"`
	HandUntil string `json:"handUntil,omitempty"`
	// AutoAt: auto mode turns it on at this time (RFC 3339) if nobody touches the PC until then; absent otherwise.
	AutoAt string `json:"autoAt,omitempty"`
	// IdleSince: no keyboard or mouse input on the PC since then (RFC 3339; absent under a minute). AwaySince: Orbit has
	// taken the user as away from the PC since then (no input and the phone not at the desk); absent while at the PC.
	IdleSince string `json:"idleSince,omitempty"`
	AwaySince string `json:"awaySince,omitempty"`
}

// Connect tells paired devices how else to reach this agent (PROTOCOL 20.3); a nil member = that transport is off.
type Connect struct {
	LAN *ConnectLAN `json:"lan,omitempty"`
	BT  *ConnectBT  `json:"bt,omitempty"`
}

type ConnectLAN struct {
	On   bool     `json:"on"`
	Port int      `json:"port"`
	IPs  []string `json:"ips"`
	Pin  string   `json:"pin"`
}

// ConnectBT: On while the RFCOMM listener runs at Addr. State (v2.7) says why it is off: "off" (Orbit's switch),
// "radio_off", "no_radio", "error"; "on" while On.
type ConnectBT struct {
	On    bool   `json:"on"`
	Addr  string `json:"addr,omitempty"`
	State string `json:"state,omitempty"`
}

// Pending is a delayed action that is scheduled (sleep timer, shutdown in 30 min, …); cancel stops it.
type Pending struct {
	Action string    `json:"action"`
	At     time.Time `json:"at"`
}

// Upcoming is a routine that is about to run (PROTOCOL 26.6): its id and name, what it will do ("Sleep Desk PC" or
// the routine's name), and when (if nobody touches the PC, for a "PC idle" condition). Pending names the device whose
// Status.pending is this same timer (an action that is already waiting on its delay); empty otherwise.
type Upcoming struct {
	Rule    string    `json:"rule"`
	Name    string    `json:"name"`
	What    string    `json:"what"`
	At      time.Time `json:"at"`
	Idle    bool      `json:"idle,omitempty"`    // it waits for the PC to stay idle: input moves it
	Pending string    `json:"pending,omitempty"` // the device whose Status.pending this is
}

// Volume of the default playback device: Level 0..100.
type Volume struct {
	Level int  `json:"level"`
	Muted bool `json:"muted"`
}

// SameBTName reports whether two Bluetooth device names are the same after BTName normalisation (case, spacing,
// typographic quotes and dashes, Windows' Hands-Free suffixes); an empty name matches nothing.
func SameBTName(a, b string) bool {
	n := BTName(a)
	return n != "" && n == BTName(b)
}

// BTName normalises a Bluetooth device name for comparison: Windows' Hands-Free suffixes and a trailing
// "(Hands-Free)" removed, typographic apostrophes / quotes / dashes made ASCII, invisible characters dropped,
// whitespace collapsed, case folded. "Alex’s  Galaxy S24 Hands-Free HF Audio" → "alex's galaxy s24".
func BTName(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case '\u2018', '\u2019', '\u201B', '\u02BC', '\u2032', '\u00B4', '`':
			r = '\''
		case '\u201C', '\u201D', '\u201F', '\u2033':
			r = '"'
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			r = '-'
		case '\u200B', '\u200C', '\u200D', '\u2060', '\uFEFF', '\u00AD':
			continue
		}
		if unicode.IsSpace(r) || r == '\u00A0' {
			space = true
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(unicode.ToLower(r))
	}
	n := b.String()
	for changed := true; changed; {
		changed = false
		for _, suf := range []string{" hands-free hf audio", " hands-free ag audio", " hands-free audio", " hands-free",
			"(hands-free)"} {
			if len(n) > len(suf) && strings.HasSuffix(n, suf) {
				n, changed = strings.TrimSpace(n[:len(n)-len(suf)]), true
			}
		}
	}
	return n
}

// NormMAC: "aa-bb-cc-dd-ee-ff" / "AA:BB:…" / "aabbccddeeff" → "AABBCCDDEEFF", or "".
func NormMAC(s string) string {
	h := strings.ToUpper(strings.NewReplacer(":", "", "-", "", " ", "").Replace(s))
	if len(h) != 12 || strings.Trim(h, "0123456789ABCDEF") != "" || h == "000000000000" {
		return ""
	}
	return h
}

// IOSStatus describes the iPhone app, separately from the phone's network reachability.
// Foreground is derived locally from reads of this PC's inbox, never from a report.
type IOSStatus struct {
	Foreground    bool   `json:"foreground"`
	Find          bool   `json:"find"`
	CameraEnabled bool   `json:"cameraEnabled"`
	Camera        string `json:"camera"`
	Microphone    string `json:"microphone"`
	Notifications string `json:"notifications"`
	Push          string `json:"push"`
}

type Report struct {
	IOS         *IOSStatus  `json:"ios,omitempty"`
	ClipImages  bool        `json:"clipImages,omitempty"` // iPhone accepts image clips (41)
	PCShots     bool        `json:"pcShots,omitempty"`    // iPhone wants saved screenshots (31.1)
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Kind        string      `json:"kind"`
	OS          string      `json:"os"`
	Version     string      `json:"version"`
	Battery     *Battery    `json:"battery,omitempty"`
	Network     Network     `json:"network"`
	Accessories []Accessory `json:"accessories,omitempty"`
	Location    *Location   `json:"location,omitempty"`
	BtName      string      `json:"btName,omitempty"`    // the phone's Bluetooth name (PROTOCOL 14)
	Telephony   bool        `json:"telephony,omitempty"` // it can send SMS and place calls
	LiveCalls   bool        `json:"liveCalls,omitempty"` // its app has the live call screen (an older app gets the opening as a question)
	Media       *Media      `json:"media,omitempty"`     // its active MediaSession (PROTOCOL 22.1)
	DNDState                // Do Not Disturb; dndSettable = the phone has DND access (docs/SYNC.md 4)
	Via         string      `json:"via,omitempty"`     // set by the agent: transport the report came over ("lan" | "bt"; "" = Tailscale)
	Off         bool        `json:"off,omitempty"`     // Orbit was turned off on the phone: its last report until it's on (PROTOCOL 11.1)
	Control     *Control    `json:"control,omitempty"` // what the Orbit app can do to control the phone (PROTOCOL 52.1); nil = an older app
	Time        time.Time   `json:"time"`
}

// Control is what a phone's Orbit app says it can do for "Control from your PC" (PROTOCOL 52.1).
type Control struct {
	V    int    `json:"v"`              // 1
	On   bool   `json:"on"`             // the Accessibility service is on and connected, and Orbit is on there
	Keys string `json:"keys,omitempty"` // ControlKeysFull | ControlKeysText
}

// Control key modes (PROTOCOL 52.1).
const (
	ControlKeysFull = "full" // Android 13+: real key presses into the focused field
	ControlKeysText = "text" // older: text is put into the focused field
)

// MsgControl wakes a phone's control stream or asks for its screen (PROTOCOL 52.3); body ControlBody, this PC → one
// phone's inbox here only (never forwarded).
const MsgControl = "control"

// ControlBody is the body of MsgControl: Open (the shared mouse or Phone screen wants the stream) or Screen.
type ControlBody struct {
	Open   bool           `json:"open,omitempty"`
	Screen *ControlScreen `json:"screen,omitempty"`
}

// ControlScreen asks the phone to capture its screen into POST /api/control/screen?session=Session.
type ControlScreen struct {
	Session string `json:"session"`
	Max     int    `json:"max"`  // the longest side, px
	Kbps    int    `json:"kbps"` // about this bitrate
}

type Device struct {
	IOS           *IOSStatus     `json:"ios,omitempty"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	OS            string         `json:"os,omitempty"`
	Source        string         `json:"source"` // self | agent | report | tailscale | manual | accessory
	Agent         bool           `json:"agent"`
	Online        bool           `json:"online"`
	LastSeen      *time.Time     `json:"lastSeen,omitempty"`
	Host          string         `json:"host,omitempty"`
	DNS           string         `json:"dns,omitempty"`
	Port          int            `json:"port,omitempty"`
	Battery       *Battery       `json:"battery,omitempty"`
	Network       *Network       `json:"network,omitempty"`
	ParentID      string         `json:"parentId,omitempty"`
	Connected     *bool          `json:"connected,omitempty"`
	Wake          *WakeInfo      `json:"wake,omitempty"`
	Location      *Location      `json:"location,omitempty"`
	LastConnected *time.Time     `json:"lastConnected,omitempty"` // accessories only
	Actions       []string       `json:"actions"`
	CustomActions []CustomAction `json:"customActions,omitempty"`
	Note          string         `json:"note,omitempty"`
	Hidden        bool           `json:"hidden"`
	Off           bool           `json:"off,omitempty"`      // Orbit was turned off there (PROTOCOL 11.1): offline, not an error
	Pending       *Pending       `json:"pending,omitempty"`  // agents: copied from Status
	Upcoming      []Upcoming     `json:"upcoming,omitempty"` // agents: copied from Status (PROTOCOL 26.6)
	KeepAwake     bool           `json:"keepAwake,omitempty"`
	PowerSaver    bool           `json:"powerSaver,omitempty"` // = orbitSaver, for older clients (PROTOCOL 18)
	OrbitSaver    bool           `json:"orbitSaver,omitempty"` // agents: from Status (PROTOCOL 18)
	OrbitSaverWhy string         `json:"orbitSaverWhy,omitempty"`
	Gaming        bool           `json:"gaming,omitempty"` // PROTOCOL 18.1
	GamingUntil   *time.Time     `json:"gamingUntil,omitempty"`
	CodingMode    *CodingStatus  `json:"codingMode,omitempty"` // agents: from Status (PROTOCOL 53)
	Features      *FeatureState  `json:"features,omitempty"`   // agents: from Status (PROTOCOL 48.5)
	Look          *Look          `json:"look,omitempty"`       // agents: from Status (PROTOCOL 69); others: what was chosen for them (69.1)
	Volume        *Volume        `json:"volume,omitempty"`
	Media         *Media         `json:"media,omitempty"`     // agents: from Status; phones: from their report (PROTOCOL 22.1)
	Via           string         `json:"via,omitempty"`       // phones: transport of their last report, "lan" | "bt" (PROTOCOL 20.3)
	Control       *Control       `json:"control,omitempty"`   // phones: what their Orbit app can do for control (PROTOCOL 52.1)
	LiveCalls     bool           `json:"liveCalls,omitempty"` // phones: their app has the live call screen
	DNDState                     // Do Not Disturb (docs/SYNC.md 4)
	Caps          []string       `json:"caps"`              // what UIs offer for it (docs/V3-API.md 3, Cap*)
	Trust         string         `json:"trust,omitempty"`   // paired devices, local session only: full | control | ask | custom
	Primary       string         `json:"primary,omitempty"` // the action its tile shows as the one button
	UpdatedAt     time.Time      `json:"updatedAt"`
}

// Device capabilities (docs/V3-API.md 3): UIs render only what a device lists.
const (
	CapPower  = "power"  // lock, sleep, shutdown, restart, sign out, hibernate, screen off
	CapWake   = "wake"   // magic packet
	CapMedia  = "media"  // now playing + controls
	CapVolume = "volume" // volume slider
	CapRing   = "ring"
	CapSend   = "send"   // clipboard, link, file
	CapRemote = "remote" // trackpad + keyboard (modules.remote)
	CapScreen = "screen" // screen view/control (labs.screen)
	CapCalls  = "calls"  // a phone whose calls this PC carries or relays (modules.calls)
	CapNotify = "notify" // a phone that mirrors notifications (modules.notifications)
	CapDND    = "dnd"    // Orbit can switch its Do Not Disturb (docs/SYNC.md 4)
	// CapFindHub: a Find Hub tag (Accessory.Source "findhub"); its primary is ActFind, which UIs handle themselves
	// (open Find Hub) — no agent route runs it.
	CapFindHub = "findhub"
	ActFind    = "find"
)

// AccFindHub is Accessory.Source for a Find Hub tag listed by a phone.
const AccFindHub = "findhub"

type DevicesResponse struct {
	Self    string    `json:"self"`
	Devices []Device  `json:"devices"`
	Time    time.Time `json:"time"`
}

// Ping is GET /api/ping. Over the home network or Bluetooth without a device token only App, Proto and ID are
// set (PROTOCOL 20.1): the rest is left out.
type Ping struct {
	App     string `json:"app"`
	Proto   int    `json:"proto"`
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind,omitempty"`
	OS      string `json:"os,omitempty"`
	Version string `json:"version,omitempty"`
}

type ActionRequest struct {
	Action   string `json:"action"`
	DelaySec int    `json:"delaySec,omitempty"`
	Value    *int   `json:"value,omitempty"`    // volume_set: 0..100; coding_on: minutes (1..1440)
	Until    string `json:"until,omitempty"`    // coding_on: "HH:MM" local time (the next one)
	ActionID string `json:"actionId,omitempty"` // client generated (≤ 64 of [A-Za-z0-9_-]): ties its "action" events to the tap (docs/V3-API.md 2)
}

// MaxActionID is the longest ActionRequest.ActionID.
const MaxActionID = 64

// ValidActionID reports whether id is empty or ≤ MaxActionID characters of [A-Za-z0-9_-].
func ValidActionID(id string) bool {
	if len(id) > MaxActionID {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Action states of the "action" event (docs/V3-API.md 2).
const (
	ActionPending = "pending"
	ActionDone    = "done"
	ActionFailed  = "failed"
)

// ActionEvent is one state of an action on the event stream (docs/V3-API.md 2). UndoUntil: a delayed
// shutdown/restart/… that "cancel" stops until then.
type ActionEvent struct {
	ActionID  string     `json:"actionId,omitempty"`
	Device    string     `json:"device"`
	Action    string     `json:"action"`
	State     string     `json:"state"`
	Message   string     `json:"message,omitempty"`
	Error     string     `json:"error,omitempty"`
	UndoUntil *time.Time `json:"undoUntil,omitempty"`
}

type ActionResult struct {
	CanStop *bool  `json:"canStop,omitempty"` // ring: false for an iPhone push alert
	OK      bool   `json:"ok"`
	Action  string `json:"action"`
	Message string `json:"message"`
}

type WolRequest struct {
	MAC       string `json:"mac"`
	Broadcast string `json:"broadcast,omitempty"`
}

// Built-in action ids (PROTOCOL 4.1). Custom actions are "custom:<id>". "wake" is client-side.
const (
	ActShutdown      = "shutdown"
	ActRestart       = "restart"
	ActSleep         = "sleep"
	ActHibernate     = "hibernate"
	ActLock          = "lock"
	ActLogoff        = "logoff"
	ActScreenOff     = "screen_off"
	ActCancel        = "cancel"
	ActMute          = "mute"
	ActVolumeDown    = "volume_down"
	ActVolumeUp      = "volume_up"
	ActPlayPause     = "play_pause"
	ActNext          = "next"
	ActPrevious      = "previous"
	ActPauseMedia    = "pause_media"
	ActRing          = "ring"
	ActRingStop      = "ring_stop"
	ActWake          = "wake"
	ActCall          = "call"   // phones with telephony; client-side: open the dialer
	ActSMS           = "sms"    // phones with telephony; client-side: open messages
	ActScreen        = "screen" // agents with config "screen": client-side, opens the screen viewer (PROTOCOL 15)
	ActKeepAwake     = "keep_awake_on"
	ActAllowSleep    = "keep_awake_off"
	ActVolumeSet     = "volume_set" // ActionRequest.Value 0..100
	ActMuteOn        = "mute_on"
	ActMuteOff       = "mute_off"
	ActSaverOn       = "power_saver_on" // PROTOCOL 18: older phones' and PCs' id for Orbit power saver (ActOrbitSaverOn)
	ActSaverOff      = "power_saver_off"
	ActOrbitSaverOn  = "orbit_saver_on" // PROTOCOL 18: Orbit power saver, Orbit's own low-resource mode
	ActOrbitSaverOff = "orbit_saver_off"
	ActGamingOn      = "gaming_on" // PROTOCOL 18.1: gaming mode for its usual 3 hours
	ActGamingOff     = "gaming_off"
	ActCodingOn      = "coding_on" // PROTOCOL 53: Coding mode; value = minutes, until = "HH:MM", neither = no end
	ActCodingOff     = "coding_off"
	CustomPrefix     = "custom:"
)

// Delayable actions honour ActionRequest.DelaySec; shutdown/restart through shutdown.exe /t, the others on an
// agent timer. Either way Status.pending shows it and "cancel" stops it.
var Delayable = map[string]bool{ActShutdown: true, ActRestart: true, ActLogoff: true, ActHibernate: true,
	ActSleep: true, ActLock: true}

// Destructive actions must be confirmed by every client UI.
var Destructive = map[string]bool{ActShutdown: true, ActRestart: true, ActLogoff: true, ActHibernate: true}

// Scene is a named list of device actions run in order (PROTOCOL 16). UpdatedAt decides which copy wins when
// several agents hold the same id.
type Scene struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Icon      string      `json:"icon,omitempty"`
	Steps     []SceneStep `json:"steps"`
	UpdatedAt time.Time   `json:"updatedAt,omitzero"`
}

type SceneStep struct {
	DeviceID string `json:"deviceId"`
	Action   string `json:"action"`
	DelaySec int    `json:"delaySec,omitempty"`
	Value    *int   `json:"value,omitempty"`
}

// Destructive reports whether running the scene needs the usual confirmation.
func (s Scene) Destructive() bool {
	for _, st := range s.Steps {
		if Destructive[st.Action] {
			return true
		}
	}
	return false
}

// SceneIcons is the icon set clients draw scenes with; anything else is shown as the default.
var SceneIcons = []string{"moon", "sun", "power", "film", "gamepad", "briefcase", "home", "coffee"}

// StepResult is one step of POST /api/scenes/{id}/run.
type StepResult struct {
	DeviceID string `json:"deviceId"`
	Action   string `json:"action"`
	OK       bool   `json:"ok"`
	Message  string `json:"message"`
}

type SceneRun struct {
	OK      bool         `json:"ok"` // every step succeeded
	Name    string       `json:"name"`
	Message string       `json:"message"` // "Goodnight · 3 of 3 done"
	Results []StepResult `json:"results"`
}

// Msg is the envelope of POST /api/msg and GET /api/inbox (PROTOCOL 10). Body stays raw so agents relay it
// unchanged; the typed bodies below are decoded where a message is handled.
type Msg struct {
	ID       string          `json:"id"`   // 16 hex, set by the sender; dedupe key everywhere
	Type     string          `json:"type"` // Msg* below
	From     string          `json:"from"`
	FromName string          `json:"fromName,omitempty"`
	To       string          `json:"to"` // device id or "*" (every phone and agent except the sender)
	Time     time.Time       `json:"time"`
	Body     json.RawMessage `json:"body,omitempty"`
	Origin   string          `json:"origin,omitempty"` // "local" (a PC's own dashboard) or "remote", set by the agent (PROTOCOL 19.3)
	// RelayedBy: the paired PC that relayed someone else's message to this agent (perm relay), set by the receiving
	// agent from the authenticated peer — never taken from the sender. Empty for messages posted by their sender.
	RelayedBy string `json:"relayedBy,omitempty"`
}

// Msg origins (PROTOCOL 19.3).
const (
	OriginLocal  = "local"
	OriginRemote = "remote"
)

// Message types.
const (
	MsgNotification        = "notification"
	MsgNotificationRemoved = "notification_removed"
	MsgNotificationDismiss = "notification_dismiss"
	MsgRing                = "ring"
	MsgRingStop            = "ring_stop"
	MsgAgentCall           = "agent_call"        // an AI agent\'s question escalated into a call (docs/NOTES.md 6); to phones
	MsgAgentCallEnd        = "agent_call_end"    // that call is over (answered, dismissed, expired)
	MsgAgentMorning        = "agent_morning"     // the Morning card (PROTOCOL 63): what agents did in the quiet hours; to the phone in use
	MsgAgentMorningEnd     = "agent_morning_end" // … seen on another device: its notification goes
	MsgPhoneAction         = "phone_action"      // a paired phone controlling another phone through this PC (docs/PHONE-LINK.md)
	MsgClipboard           = "clipboard"
	MsgShare               = "share"
	MsgAlert               = "alert"
	MsgSMS                 = "sms"
	MsgSMSSync             = "sms_sync"
	MsgSMSRequest          = "sms_request"
	MsgSMSSend             = "sms_send"
	MsgCall                = "call"
	MsgCallAction          = "call_action"
	MsgContactsRequest     = "contacts_request"
	MsgContactsSync        = "contacts_sync"
	MsgMediaControl        = "media_control" // body MediaRequest; to a phone, from paired PCs (PROTOCOL 22.2)
	MsgSyncSettings        = "sync_settings" // body SyncSettingsBody, to "*" (docs/SYNC.md 3)
	MsgMediaSync           = "media_sync"    // body MediaSyncBody, to "*"
	MsgDNDSync             = "dnd_sync"      // body DNDSyncBody, to "*"
	MsgDNDSet              = "dnd_set"       // body DNDSetBody, to one device: the dashboard's DND switch for it
	MsgToAll               = "*"
)

// PROTOCOL 47: press a phone notification's button or reply to it from a PC, and the phone's answer.
const (
	MsgNotificationAction       = "notification_action"        // body NotificationActionBody; PC → the phone that owns key
	MsgNotificationActionResult = "notification_action_result" // body NotificationActionResultBody; phone → the PC that asked
)

// PROTOCOL 50: a phone confirms it rang or got the clipboard.
const MsgAck = "ack" // body AckBody; phone → the PC that sent the ring or clipboard

// AckBody answers one ring or clipboard message (PROTOCOL 50).
type AckBody struct {
	Of string `json:"of"`           // "ring" or "clipboard"
	ID string `json:"id,omitempty"` // the id of the Msg it answers
}

// SyncSettingsBody: the two sync switches changed on From at At (docs/SYNC.md 3; newest At wins).
type SyncSettingsBody struct {
	Media bool      `json:"media"`
	DND   bool      `json:"dnd"`
	At    time.Time `json:"at"`
}

// MediaSyncBody: a local, user-initiated play-start on Device at At (docs/SYNC.md 3).
type MediaSyncBody struct {
	Device string    `json:"device"`
	App    string    `json:"app,omitempty"`
	Title  string    `json:"title,omitempty"`
	At     time.Time `json:"at"`
}

// DNDSyncBody: a local, user-initiated Do Not Disturb change on Device at At (docs/SYNC.md 3).
type DNDSyncBody struct {
	On     bool      `json:"on"`
	Device string    `json:"device"`
	At     time.Time `json:"at"`
}

// DNDSetBody asks one device to switch its Do Not Disturb (only devices whose DND.Settable is true).
type DNDSetBody struct {
	On bool `json:"on"`
}

// DNDState is a device's Do Not Disturb (docs/SYNC.md 4), embedded flat in Status, Report and Device:
// "dnd" (nil = unknown), "dndSettable" = Orbit can switch it there (caps "dnd"), "dndFollowing" = a PC that can't
// switch Windows' own DND names the device whose DND it follows by silencing Orbit's own toasts (dnd is then true).
type DNDState struct {
	DND          *bool  `json:"dnd,omitempty"`
	DNDSettable  bool   `json:"dndSettable,omitempty"`
	DNDFollowing string `json:"dndFollowing,omitempty"`
}

type NotificationBody struct {
	Key      string `json:"key"`
	Pkg      string `json:"pkg,omitempty"`
	App      string `json:"app,omitempty"`
	Title    string `json:"title,omitempty"`
	Text     string `json:"text,omitempty"`
	Category string `json:"category,omitempty"`
	// An ongoing status notification (phones before 5.1 sent a food or grocery order on its way, for the order card
	// that is gone): Live, and the app's own progress (Progress of ProgressMax). A PC keeps it in Notifications and
	// never pops it up, since it changes all the time.
	Live        bool `json:"live,omitempty"`
	Progress    int  `json:"progress,omitempty"`
	ProgressMax int  `json:"progressMax,omitempty"`
	// The notification's buttons a PC may press (PROTOCOL 47); none when the phone keeps them to itself (replies from
	// PCs off, a banking or security app, a hidden one-time code) or the phone is older.
	Actions []NotifAction `json:"actions,omitempty"`
}

// NotifAction is one button of a phone notification (PROTOCOL 47). Index is its place among the notification's
// actions on the phone; Reply = it takes typed text (a RemoteInput); Hint is the app's meaning for it, when it says:
// reply, mark_read, mark_unread, delete, archive, mute, unmute, thumbs_up, thumbs_down, call.
type NotifAction struct {
	Index int    `json:"index"`
	Title string `json:"title"`
	Reply bool   `json:"reply,omitempty"`
	Hint  string `json:"hint,omitempty"`
}

// NotificationActionBody: press action Index of the phone's notification Key (Title as the PC saw it, so a changed
// notification isn't pressed blindly), with Text for a reply action. RequestID comes back in the result.
type NotificationActionBody struct {
	RequestID string `json:"requestId"`
	Key       string `json:"key"`
	Index     int    `json:"index"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
}

// NotificationActionResultBody: the phone's answer to a NotificationActionBody. Error is short and user-facing.
type NotificationActionResultBody struct {
	RequestID string `json:"requestId"`
	Key       string `json:"key,omitempty"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
}

// RingBody: Target is an accessory device id ("acc:bt:…") when the parent should ring that accessory.
type RingBody struct {
	Target string `json:"target,omitempty"`
}

// ClipboardBody: Auto marks automatic clipboard sync (PROTOCOL 15); Hash is the hex sha256 of Text.
type ClipboardBody struct {
	Text string `json:"text"`
	Auto bool   `json:"auto,omitempty"`
	Hash string `json:"hash,omitempty"`
	// Sensitive: a one-time code or other secret; the receiver keeps it out of clipboard history and previews.
	Sensitive bool `json:"sensitive,omitempty"`
	// Image (PROTOCOL 41): an image clip instead of text (Text is ""; Hash is then the image's "px:" pixel key).
	Image *ClipImage `json:"image,omitempty"`
}

// ClipImage is where an image clip's PNG waits (PROTOCOL 41): staged like a shared file in the uploads of agent Via,
// fetched with GET /api/files/{FileID}.
type ClipImage struct {
	FileID string `json:"fileId"`
	Via    string `json:"via"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // hex, of the PNG bytes
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type ShareBody struct {
	Kind   string `json:"kind"` // url | text | file
	URL    string `json:"url,omitempty"`
	Text   string `json:"text,omitempty"`
	Name   string `json:"name,omitempty"`
	Size   int64  `json:"size,omitempty"`
	FileID string `json:"fileId,omitempty"`
	Via    string `json:"via,omitempty"` // agent id holding the file
	// PROTOCOL 43 (older devices ignore these): the SHA-256 of the whole file (hex) when the sender knows it, and
	// for one file of a folder send the folder's name, the file's '/'-separated path inside it, the send's id and
	// how many files it has.
	SHA256 string `json:"sha256,omitempty"`
	Folder string `json:"folder,omitempty"`
	Rel    string `json:"rel,omitempty"`
	Batch  string `json:"batch,omitempty"`
	Count  int    `json:"count,omitempty"`
	Total  int64  `json:"total,omitempty"` // a folder send's bytes in all (a phone asks before a big one)
}

// AlertAsk is a question in an alert: what the computer showing it needs to answer it on the one that sent it.
type AlertAsk struct {
	ID        string          `json:"id"`
	Agent     string          `json:"agent,omitempty"`
	Questions []AlertQuestion `json:"questions,omitempty"` // one, or a form's in order
	Until     int64           `json:"until,omitempty"`     // Unix ms: open until then
	Done      bool            `json:"done,omitempty"`      // closed: take its card away (nothing else is set)
}

type AlertQuestion struct {
	Question string   `json:"question"`
	Options  []string `json:"options,omitempty"`
}

type AlertBody struct {
	Title    string `json:"title"`
	Text     string `json:"text,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	// Kind AlertApp: a notification like an app's (an extension's, a job's), which a phone in "In Orbit only" keeps
	// in Orbit unless App is allowed (PROTOCOL 33). "" = one of Orbit's own notices (an agent's question, leave
	// prep), which always pops up; older PCs send only that.
	Kind string `json:"kind,omitempty"`
	App  string `json:"app,omitempty"`
	// Note: a vault note the alert opens when tapped (a checklist an AI agent made, docs/NOTES.md 8), read from
	// DeviceID's vault (GET /api/vault/note?path=). Older phones ignore it and show a plain alert.
	Note string `json:"note,omitempty"`
	// Camera: a Home camera on DeviceID (a PC) the alert opens when tapped (PROTOCOL 54), live view from
	// GET /api/home/cameras/{id}/live. Older phones ignore it.
	Camera string `json:"camera,omitempty"`
	// Ask: an agent's question another computer can answer (PROTOCOL 40). Only computers get it.
	Ask *AlertAsk `json:"ask,omitempty"`
	// Open: the AI agent's chat to go back to ("Open in T3 Code", PROTOCOL 42.6): the phone shows Label as a button
	// and asks DeviceID to open it (POST /api/agent/open with kind, env, thread). Older phones ignore it.
	Open *AgentOpen `json:"open,omitempty"`
}

// AgentOpen is where an AI agent's chat is (PROTOCOL 42.6): ids the agent sent (Kind, Env, Thread), and what the PC
// adds from its own table (Label, and Web for an app with a hosted version). Never a link from the agent.
type AgentOpen struct {
	Kind   string `json:"kind"`
	Env    string `json:"env,omitempty"`
	Thread string `json:"thread"`
	Label  string `json:"label,omitempty"`
	Web    string `json:"web,omitempty"`
}

// AlertApp is AlertBody.Kind for an app-like notification (PROTOCOL 33).
const AlertApp = "app"

// FileInfo answers POST /api/files.
type FileInfo struct {
	FileID string `json:"fileId"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"` // PROTOCOL 43
}

// FeedItem is one mirrored phone notification (GET /api/notifications).
type FeedItem struct {
	ID       string    `json:"id"`
	From     string    `json:"from"`
	FromName string    `json:"fromName,omitempty"`
	Time     time.Time `json:"time"`
	Key      string    `json:"key"`
	Pkg      string    `json:"pkg,omitempty"`
	App      string    `json:"app,omitempty"`
	Title    string    `json:"title,omitempty"`
	Text     string    `json:"text,omitempty"`
	// Actions: what the dashboard can press or reply to on the phone (PROTOCOL 47).
	Actions []NotifAction `json:"actions,omitempty"`
}

// ---- SMS and calls (PROTOCOL 14) ----

// FlexID is an id that phones may send as a JSON number or string; it is always written as a string.
type FlexID string

func (f *FlexID) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = FlexID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	if _, err := strconv.ParseFloat(n.String(), 64); err != nil {
		return err
	}
	*f = FlexID(n.String())
	return nil
}

// SMSBody is one received or sent SMS ("sms" Msg).
type SMSBody struct {
	ThreadID FlexID    `json:"threadId"`
	Address  string    `json:"address"`
	Name     string    `json:"name,omitempty"`
	Body     string    `json:"body"`
	Time     time.Time `json:"time"`
	Inbound  bool      `json:"inbound"`
}

type SMSMessage struct {
	Body    string    `json:"body"`
	Time    time.Time `json:"time"`
	Inbound bool      `json:"inbound"`
}

// SMSThread lists its messages newest first.
type SMSThread struct {
	ThreadID FlexID       `json:"threadId"`
	Address  string       `json:"address"`
	Name     string       `json:"name,omitempty"`
	Messages []SMSMessage `json:"messages"`
}

type SMSSyncBody struct {
	Threads []SMSThread `json:"threads"`
}

type SMSSendBody struct {
	RequestID string `json:"requestId"`
	Address   string `json:"address"`
	Body      string `json:"body"`
}

// Call states.
const (
	CallRinging = "ringing"
	CallOffhook = "offhook"
	CallIdle    = "idle"
)

// CallBody is a phone's call state change ("call" Msg).
type CallBody struct {
	CallID   string    `json:"callId"`
	State    string    `json:"state"` // ringing | offhook | idle
	Number   string    `json:"number,omitempty"`
	Name     string    `json:"name,omitempty"`
	Incoming bool      `json:"incoming"`
	Time     time.Time `json:"time"`
	Starred  bool      `json:"starred,omitempty"` // a starred contact (PROTOCOL 25.3: rings through Do Not Disturb)
}

// Call actions.
const (
	CallAnswer  = "answer"
	CallDecline = "decline"
	CallHangup  = "hangup"
	CallDial    = "dial"
)

type CallActionBody struct {
	CallID string `json:"callId,omitempty"`
	Action string `json:"action"` // answer | decline | hangup | dial
	Number string `json:"number,omitempty"`
}

// CallInfo is one row of GET /api/calls. Audio: "pc" (this PC carries it), "phone", or "" (not chosen here).
type CallInfo struct {
	PhoneID   string    `json:"phoneId"`
	PhoneName string    `json:"phoneName"`
	CallID    string    `json:"callId,omitempty"`
	State     string    `json:"state"`
	Number    string    `json:"number,omitempty"`
	Name      string    `json:"name,omitempty"`
	Incoming  bool      `json:"incoming"`
	Since     time.Time `json:"since"`
}

// ---- contacts and recent calls (PROTOCOL 17) ----

type ContactNumber struct {
	Number string `json:"number"`
	Label  string `json:"label,omitempty"`
}

type Contact struct {
	ID      FlexID          `json:"id"`
	Name    string          `json:"name"`
	Starred bool            `json:"starred,omitempty"`
	Numbers []ContactNumber `json:"numbers"`
}

// Recent call types.
const (
	RecentIn     = "in"
	RecentOut    = "out"
	RecentMissed = "missed"
)

type RecentCall struct {
	Number      string    `json:"number"`
	Name        string    `json:"name,omitempty"`
	Type        string    `json:"type"` // in | out | missed
	Time        time.Time `json:"time"`
	DurationSec int64     `json:"durationSec"`
}

// ContactsSyncBody is a phone's contacts (≤ 3000, all with a number) and its last 50 calls ("contacts_sync" Msg).
type ContactsSyncBody struct {
	Contacts []Contact    `json:"contacts"`
	Recents  []RecentCall `json:"recents"`
}

// ---- now playing, media controls, audio output (PROTOCOL 22) ----

// Media is what a device is playing. PositionMs is as of At; clients extrapolate while State is playing.
// Art is a data:image/jpeg URI (≤ 96×96, ≤ 24 KB); in a phone report an omitted Art means "unchanged".
type Media struct {
	App        string    `json:"app,omitempty"`
	Title      string    `json:"title,omitempty"`
	Artist     string    `json:"artist,omitempty"`
	Album      string    `json:"album,omitempty"`
	State      string    `json:"state"` // playing | paused | stopped
	PositionMs int64     `json:"positionMs,omitempty"`
	DurationMs int64     `json:"durationMs,omitempty"`
	At         time.Time `json:"at,omitzero"`
	CanPrev    bool      `json:"canPrev"`
	CanNext    bool      `json:"canNext"`
	CanSeek    bool      `json:"canSeek"`
	Art        string    `json:"art,omitempty"`
	Cover      string    `json:"cover,omitempty"`  // id of the full cover (GET /api/media/cover); PCs only
	Output     string    `json:"output,omitempty"` // current output device name
}

// Media states.
const (
	MediaPlaying = "playing"
	MediaPaused  = "paused"
	MediaStopped = "stopped"
)

// Media actions (POST /api/media, media_control Msg). Volume and OutputPicker are phone-only.
const (
	MediaPlayPause    = "play_pause"
	MediaPlay         = "play"
	MediaPause        = "pause"
	MediaNext         = "next"
	MediaPrevious     = "previous"
	MediaSeek         = "seek" // PositionMs
	MediaStop         = "stop"
	MediaVolume       = "volume"        // Value 0..100 (phone: STREAM_MUSIC)
	MediaOutputPicker = "output_picker" // phone: notification that opens the system output switcher
)

// MediaActions are the actions a PC takes; phones also take MediaVolume and MediaOutputPicker.
var MediaActions = []string{MediaPlayPause, MediaPlay, MediaPause, MediaNext, MediaPrevious, MediaSeek, MediaStop}

// MediaRequest is the body of POST /api/media and of a media_control Msg.
type MediaRequest struct {
	Action     string `json:"action"`
	PositionMs *int64 `json:"positionMs,omitempty"`
	Value      *int   `json:"value,omitempty"`
}

// SameTrack reports whether m and o show the same track of the same app.
func (m *Media) SameTrack(o *Media) bool {
	return m != nil && o != nil && m.App == o.App && m.Title == o.Title && m.Artist == o.Artist && m.Album == o.Album
}

// Media limits: text fields are cut to MaxMediaText runes, art over MaxMediaArt bytes (or not a JPEG/PNG data URI) is dropped.
const (
	MaxMediaText = 200
	MaxMediaArt  = 32 << 10
)

// Clean returns a copy of a reported Media that is safe to keep and show: known state, bounded non-negative
// times, short single-line text, art only as a small JPEG/PNG data URI. nil stays nil.
func (m *Media) Clean() *Media {
	if m == nil {
		return nil
	}
	c := *m
	for _, f := range []*string{&c.App, &c.Title, &c.Artist, &c.Album, &c.Output} {
		*f = cleanText(*f, MaxMediaText)
	}
	switch c.State {
	case MediaPlaying, MediaPaused, MediaStopped:
	default:
		c.State = MediaPaused
	}
	const day = int64(24 * time.Hour / time.Millisecond)
	c.DurationMs = min(max(c.DurationMs, 0), day)
	c.PositionMs = min(max(c.PositionMs, 0), day)
	if c.DurationMs > 0 {
		c.PositionMs = min(c.PositionMs, c.DurationMs)
	}
	c.CanSeek = c.CanSeek && c.DurationMs > 0
	if len(c.Art) > MaxMediaArt || !(strings.HasPrefix(c.Art, "data:image/jpeg;base64,") || strings.HasPrefix(c.Art, "data:image/png;base64,")) ||
		strings.ContainsAny(c.Art, "\"'<> \r\n") {
		c.Art = ""
	}
	if len(c.Cover) > MaxLookID {
		c.Cover = ""
	}
	return &c
}

// cleanText keeps one line of printable text, at most n runes.
func cleanText(s string, n int) string {
	var b strings.Builder
	k := 0
	for _, r := range s {
		if k == n {
			break
		}
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			r = ' '
		case r < 0x20 || r == 0x7f || (r >= 0x200e && r <= 0x200f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069):
			continue
		}
		b.WriteRune(r)
		k++
	}
	return strings.TrimSpace(b.String())
}

// AudioOutput is one playback device of GET /api/audio/outputs.
type AudioOutput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}
