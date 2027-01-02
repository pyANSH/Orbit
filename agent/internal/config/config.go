// SPDX-License-Identifier: GPL-3.0-or-later

// Package config is the agent config file (PROTOCOL section 5): JSON, atomic writes, mutex guarded.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"orbit/internal/adb"
	"orbit/internal/auth"
	"orbit/internal/codingmode"
	"orbit/internal/model"
	"orbit/internal/platform"
)

type Config struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	Kind           string              `json:"kind"`
	Port           int                 `json:"port"`
	Autostart      bool                `json:"autostart"`
	Overrides      map[string]Override `json:"overrides"`
	Manual         []Manual            `json:"manual"`
	Commands       []Command           `json:"commands"`
	Tailscale      string              `json:"tailscale"`
	Notify         bool                `json:"notify"`        // toast phone notifications (default true)
	Location       bool                `json:"location"`      // laptops: report Windows location (default true)
	ClipboardSync  bool                `json:"clipboardSync"` // automatic clipboard sync (default true)
	Screen         bool                `json:"screen"`        // others may view and control this screen (default true)
	Lock           Lock                `json:"lock"`          // dashboard app lock
	Scenes         []model.Scene       `json:"scenes"`        // this agent's scenes (PROTOCOL 16)
	ChargeLimit    int                 `json:"chargeLimit"`   // laptops: toast "Unplug" at this level; 0 = off, else 50–100
	WalkAwayLock   WalkAway            `json:"walkAwayLock"`
	TrustTags      []string            `json:"trustTags,omitempty"` // Tailscale tags whose nodes may connect (PROTOCOL 19.1)
	LAN            LAN                 `json:"lan"`                 // home network transport (PROTOCOL 20.1)
	Bluetooth      Bluetooth           `json:"bluetooth"`           // Bluetooth RFCOMM transport (PROTOCOL 20.2)
	Devices        []Device            `json:"devices"`             // paired devices (PROTOCOL 19.2)
	Labs           Labs                `json:"labs"`                // experimental features (docs/V3-API.md 5)
	Modules        Modules             `json:"modules"`             // optional modules (docs/V3-API.md 5)
	Defaults       int                 `json:"defaults,omitempty"`  // which defaults this file was written with (defaultsVersion); absent: from before 5.2
	LANAuto        bool                `json:"lanAuto"`             // home network transport on by itself on the networks confirmed as home, with or without Tailscale (default true; the Home network switch)
	LeftHomeNotice bool                `json:"leftHomeNotice"`      // notify when one phone leaves home while this PC is on a trusted home network (PROTOCOL 26.5)
	Island         Island              `json:"island"`              // media island (docs/SYNC.md 1, 2)
	HomeShortcuts  []HomeShortcut      `json:"homeShortcuts"`       // the dashboard's Home shortcuts, for the island (SYNC 2b)
	Sync           Sync                `json:"sync"`                // cross-device media / Do Not Disturb sync (docs/SYNC.md 1, 3)
	AdbPath        string              `json:"adbPath,omitempty"`   // the user's adb, when it isn't found by itself (PROTOCOL 24)
	Adb            map[string]string   `json:"adb,omitempty"`       // phone device id → its Wireless debugging endpoint "host:port" (PROTOCOL 24)
	PhoneVia       map[string]string   `json:"phoneVia,omitempty"`  // phone device id → how this PC controls it: PhoneViaApp | PhoneViaAdb (PROTOCOL 52.2); written only when the person chooses
	DND            DNDExceptions       `json:"dnd,omitzero"`        // what still reaches this PC while Do Not Disturb is on (PROTOCOL 25.3)
	Popups         Popups              `json:"popups"`              // which phone notifications also pop up as system notifications (PROTOCOL 33)
	Theme          Theme               `json:"theme"`               // dashboard and island look (PROTOCOL 34)
	// Private to this Mac. Kept outside Island, which is shared in the config event.
	IslandSites IslandSites `json:"islandSites,omitempty"`
	// --- clipboard history (PROTOCOL 27); false = on. Codes on the island have no PC setting (27.2) ---
	ClipHistoryOff bool `json:"clipHistoryOff,omitempty"` // "Clipboard history" off
	ClipImagesOff  bool `json:"clipImagesOff,omitempty"`  // images in clipboard sync and history off (PROTOCOL 41)
	// --- end PROTOCOL 27 ---
	// --- smart triggers (PROTOCOL 26) ---
	Rules []Rule `json:"rules"` // this PC's rules (rules.go), at most MaxRules
	// MeetingRoutines hand meetings to coding agents (PROTOCOL 66, meetroutines.go), at most MaxMeetingRoutines.
	// Never in the settings file (they hold folders), never synced.
	MeetingRoutines []MeetingRoutine `json:"meetingRoutines,omitempty"`
	// --- end PROTOCOL 26 ---
	// --- developer flow (PROTOCOL 28) ---
	WatchDownloads bool `json:"watchDownloads"` // tell phones when a long download finishes (default on)
	// --- end PROTOCOL 28 ---
	// FilesFolder is where received files, and screenshots without a folder of their own, are saved; "" = the defaults
	// (Downloads\Orbit, Pictures\Orbit Screenshots). PROTOCOL 60.4.
	FilesFolder string      `json:"filesFolder,omitempty"`
	Screenshots Screenshots `json:"screenshots"`         // screenshots from phones (PROTOCOL 29, screenshots.go)
	PCShots     PCShots     `json:"pcShots"`             // this PC's screenshots to the devices' clipboards (PROTOCOL 31, pcshots.go)
	AgentLink   *AgentLink  `json:"agentLink,omitempty"` // Orbit's own MCP server, allowed to use this Orbit (docs/PROTOCOL.md 40); never sent anywhere
	// RemoteAgents are the machines whose AI agents reach the user through this PC (PROTOCOL 46); never sent anywhere.
	RemoteAgents []RemoteAgent `json:"remoteAgents,omitempty"`
	Vault        Vault         `json:"vault"`                 // Orbit Notes (docs/NOTES.md)
	Voice        Voice         `json:"voice"`                 // voice commands (PROTOCOL 49, voice.go)
	AgentCalls   AgentCalls    `json:"agentCalls"`            // AI agents escalating an unanswered question into a call (docs/NOTES.md 6)
	Agents       AgentPrefs    `json:"agents,omitzero"`       // when AI agents stay quiet, and which ones always do (docs/NOTES.md 6)
	MeetingWake  *MeetingWake  `json:"meetingWake,omitempty"` // wake me before meetings (PROTOCOL 39); nil = the defaults
	// --- privacy mode and pausing Orbit (PROTOCOL 48) ---
	Privacy Privacy `json:"privacy"`
	// ScreenAdmin: phones and PCs viewing this screen see and control it as an administrator, through Orbit's
	// elevated screen helper (PROTOCOL 48.4, Windows). The helper is set up once with the user's consent.
	ScreenAdmin bool `json:"screenAdmin,omitempty"`
	// --- end PROTOCOL 48 ---
	// FeaturesOff: the features turned off on this PC that have no switch of their own (PROTOCOL 48.5,
	// server/features.go); absent = all on, as before. Never synced.
	FeaturesOff []string `json:"featuresOff,omitempty"`
	// ShareMouse: "Shared mouse and keyboard" (PROTOCOL 51): this PC's mouse and keyboard carry on onto the owner's
	// other PCs and Android phones placed around its screens. Never synced.
	ShareMouse ShareMouse `json:"shareMouse"`
	// Onboarded: setup (the dashboard's first-run pages) was finished on this PC. Kept here, not in the browser, so
	// every Orbit window and browser on this PC knows (boot JSON "onboarded", PUT /api/config).
	Onboarded bool `json:"onboarded,omitempty"`
	// AdvancedSettings: Settings → About → "Advanced settings": the dashboard shows every setting (tuning numbers,
	// per-place overrides, developer rows). Off (the default) hides those rows only; their values keep applying.
	// GET and PUT /api/config, the config event. Never synced.
	AdvancedSettings bool `json:"advancedSettings,omitempty"`
	// SetupBar: Home's "Set up Orbit" bar after setup (docs/ONBOARDING.md 5), kept here so it survives restarts and
	// every window and browser on this PC follows it (GET and PUT /api/config "setupBar"). Never synced.
	SetupBar SetupBar `json:"setupBar,omitzero"`
	// CodingOn: the feature "coding" (Settings → Features), off until turned on. CodingMode is its settings
	// (internal/codingmode; validated on every load and save, each bad value back to its default).
	CodingOn   bool              `json:"codingOn,omitempty"`
	CodingMode codingmode.Config `json:"codingMode"`
	// HomeOn: the feature "home" (Settings → Features, PROTOCOL 54), off until turned on. Its settings, devices and
	// cameras live in <DataDir>/Home (internal/home), its secrets sealed beside them, not here.
	HomeOn bool `json:"homeOn,omitempty"`
	// The control screen (PROTOCOL 55), the music screen (PROTOCOL 58) and the desktop clock (PROTOCOL 58.6) were
	// removed in 5.1.8: an older config's controlScreen, music and deskClock keys are ignored and go with the next save.
	// RunCommands: commands saved on this PC that an allowed phone can start by id (PROTOCOL 57, runcommands.go).
	// Written only by this PC's own dashboard. Never synced.
	RunCommands RunCommands `json:"runCommands,omitzero"`
	// Look: how this PC is drawn on the owner's other devices (PROTOCOL 69, look.go). Never synced.
	Look Look `json:"look,omitzero"`
	// Looks: the drawing or picture chosen for devices that aren't PCs, by Device.ID (PROTOCOL 69.1, look.go). Paired
	// PCs take newer entries from each other.
	Looks map[string]DeviceLook `json:"looks,omitempty"`
	// GlassShell: Windows' taskbar, notification centre and quick actions replaced by Orbithread's (PROTOCOL 70,
	// glassshell.go). Never synced.
	GlassShell GlassShell `json:"glassShell"`
}

// Privacy is privacy mode and the pause (PROTOCOL 48). Privacy mode keeps personal content off this PC's screen and
// out of its event stream: phone notifications, texts, codes and clipboard previews don't pop up or reach the
// dashboard while it's on. A pause turns Orbit off for a while: nothing pops up, rings or syncs, and paired devices
// can't control this PC or reach it. Off is the pause with no end ("Turn Orbit off", PROTOCOL 48.2): it lasts over a
// restart until the user turns Orbit on again, and wins over pausedUntil.
type Privacy struct {
	On          bool       `json:"on,omitempty"`          // turned on by hand: stays on until turned off
	AutoOff     bool       `json:"autoOff,omitempty"`     // don't turn on by itself while this screen is shared (default: it does)
	PausedUntil *time.Time `json:"pausedUntil,omitempty"` // Orbit is paused until then (nil = not paused)
	Off         bool       `json:"off,omitempty"`         // Orbit is off until turned on (no end)
}

// ShareMouse is "Shared mouse and keyboard" (PROTOCOL 51). On is the Features switch (default off); Clipboard: copy
// and paste follows the mouse (default on); Accept: the owner's other PCs may use their mouse and keyboard here
// (default on; they still need the screen-control permission). Places: where the phones sit around this PC's
// screens (server/sharemouse.go checks them). Spots: where the other PCs' desktops lie beside it.
type ShareMouse struct {
	On        bool         `json:"on,omitempty"`
	Clipboard bool         `json:"clipboard"`
	Accept    bool         `json:"accept"`
	Places    []SharePlace `json:"places,omitempty"`
	Spots     []ShareSpot  `json:"spots,omitempty"`
	// Layouts: what this PC knows of the other Windows PCs' displays, and how the person laid them out here.
	Layouts []ShareLayout `json:"layouts,omitempty"`
	// Sound: the PCs whose sound plays on this one while they are online (server/pcsound.go). Each mutes its own
	// speakers meanwhile.
	Sound []string `json:"sound,omitempty"`
	// SoundVol: how loud each of those PCs' sound plays here, 0..1 (missing: 1). The volume keys change it while the
	// mouse is on that PC (server/sharevolume.go); this PC's own volume stays.
	SoundVol map[string]float64 `json:"soundVol,omitempty"`
	// MicOff: this PC never lends its microphone to a PC whose sound it plays. Off (the default): a program
	// recording on such a PC, a call for one, hears this PC's microphone for as long as it records (server/pcmic.go).
	MicOff bool `json:"micOff,omitempty"`
	// BrightOff: the brightness keys only ever dim this PC's built-in screen, as without Orbit. Off (the default):
	// they act on the screen the pointer is on (server/sharebright.go).
	BrightOff bool `json:"brightOff,omitempty"`
	// Scroll: how far this PC's mouse scrolls on the device it is on, in percent (0: 100). Its scrolling here stays.
	Scroll int `json:"scroll,omitempty"`
	// WiFi (a Mac only): Orbit switches AirDrop's direct link off while a mouse is shared, so the Wi-Fi doesn't leave its
	// channel twice a second. Off (the default) until the person allows it once (server/sharewifi.go).
	WiFi bool `json:"wifi,omitempty"`
	// Dim: the screens whose picture Orbit makes darker because their backlight can't be reached, and how far
	// (platform.BrightResult.Key → 0..1). Such dimming ends with the process, so it is put back at the start.
	Dim map[string]float64 `json:"dim,omitempty"`
	// Pointer: the mouse pointer's size on every device while they are connected, 1..15 as Windows counts them (0: each
	// device's own size). PointerAt (Unix milliseconds) is when a person last chose it here; between two Windows PCs the
	// newest choice counts, a reset too (server/sharepointer.go).
	Pointer   int   `json:"pointer,omitempty"`
	PointerAt int64 `json:"pointerAt,omitempty"`
	// Admin: for each Windows PC (device id), the key its admin password makes (PBKDF2 with that PC's salt and
	// iterations), typed once on this PC. With it this PC answers that PC's admin helper, and its mouse and keyboard
	// work on UAC prompts and windows run as administrator there (server/shareadmin.go). Only the key is kept.
	Admin map[string]ShareAdminKey `json:"admin,omitempty"`
}

// ShareAdminKey is a Windows PC's admin password as its helper checks it: PBKDF2-HMAC-SHA256(password, Salt, Iter).
type ShareAdminKey struct {
	Salt []byte `json:"salt"`
	Iter int    `json:"iter"`
	Key  []byte `json:"key"`
}

// ShareSpot is where another PC's desktop lies beside this one's: its origin (the top left of its primary display)
// at X, Y of this PC's desktop, in this PC's own units (points on a Mac, 96 dpi on Windows). The other PC holds the
// same with both signs turned; T (Unix milliseconds) is when a person last arranged it, on either PC, and the newer
// one wins. Off: taken out of the arrangement (kept, so the older arrangement of the other PC doesn't bring it back).
type ShareSpot struct {
	ID  string  `json:"id"`
	X   float64 `json:"x"`
	Y   float64 `json:"y"`
	T   int64   `json:"t,omitempty"`
	Off bool    `json:"off,omitempty"`
}

// ShareLayout is another Windows PC's displays (internal/sharemouse/around.go), all in that PC's own desktop pixels.
// Own: as it last said them (Scale of its pixels to one of its units), so they are drawn, and phones stay at them,
// while it is off. At: the corners a person gave them here, for as long as the PC has the displays For; with others
// its own layout counts, and this one again when they are back.
type ShareLayout struct {
	ID    string       `json:"id"`
	Scale float64      `json:"scale,omitempty"`
	Own   []ShareRect  `json:"own,omitempty"`
	For   []ShareRect  `json:"for,omitempty"`
	At    []SharePoint `json:"at,omitempty"`
}

// ShareRect is one display, SharePoint its top left corner.
type ShareRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type SharePoint struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// SharePlace is one placed device: on screen index Screen, side Edge (left | right | top | bottom), At pixels from
// the start of that edge. On: the other PC whose display Screen is; "" = one of this PC's own.
type SharePlace struct {
	ID     string `json:"id"`
	Screen int    `json:"screen"`
	Edge   string `json:"edge"`
	At     int    `json:"at"`
	On     string `json:"on,omitempty"`
}

// MaxSharePlaces is an abuse bound on the arrangement, not a device limit (PROTOCOL 51.1, 52): any number of PCs
// and phones may be placed; nothing a person reads mentions it.
const MaxSharePlaces = 1000

// How this PC controls a phone (PROTOCOL 52.2): through the Orbit app on the phone, or Wireless debugging (adb).
const (
	PhoneViaApp = "app"
	PhoneViaAdb = "adb"
)

// MaxPause is the longest pause.
const MaxPause = 24 * time.Hour

// Paused reports whether Orbit is paused at now: off until turned on, or paused until a time still ahead.
func (p Privacy) Paused(now time.Time) bool {
	return p.Off || p.PausedUntil != nil && now.Before(*p.PausedUntil)
}

// AgentCalls: what AI agents may do to reach the user by phone (docs/NOTES.md 6). Calls are on by default; a question
// rings as a priority call (through Silent / DND / Focus), news as a normal one; the bypass ("alarm") mode is opt-in.
type AgentCalls struct {
	Off         bool `json:"off,omitempty"`         // no calls at all
	PriorityOff bool `json:"priorityOff,omitempty"` // calls ring as normal calls, never through Silent / DND / Focus
	// Bypass ("alarm mode"): an unanswered question may ring again every 2 minutes while the user is away, 5 rings at
	// most; a priority call then rings as an alarm. With PriorityOff it only repeats the call, as a normal call.
	Bypass bool `json:"bypass,omitempty"`
	// Pace is how often agents may call, all of them together: PaceRarely, "" (normal, the default) or PaceOften.
	// Anything else counts as normal.
	Pace string `json:"pace,omitempty"`
	// LiveOff: no live calls (an agent and the user talking back and forth while it works). On by default.
	LiveOff bool `json:"liveOff,omitempty"`
}

// The paces of AgentCalls.Pace (the numbers are the server's, internal/server/agentcalls.go agentPaceOf).
const (
	PaceRarely = "rarely"
	PaceOften  = "often"
)

// AgentPrefs: when AI agents may show things, and which never do (docs/NOTES.md 6). While quiet or muted an agent's
// messages are only kept in the Agent inbox.
type AgentPrefs struct {
	Quiet  Quiet    `json:"quiet,omitzero"`
	Muted  []string `json:"muted,omitempty"` // agent names (as shown), compared case-insensitively
	Gaming Gaming   `json:"gaming,omitzero"` // gaming mode: only priority calls get through
	// FullPage: alerts and calls also open the dashboard over everything. Off (the default), they stay on the island
	// card and the notification; the page opens from Open.
	FullPage bool `json:"fullPage,omitempty"`
	// FinishedOnly: an agent's own hooks show only that it finished. Its permission requests and "needs you" news stay in
	// the agent's own app (docs/PROTOCOL.md 42); what it sends with Orbit's MCP tools shows as before.
	FinishedOnly bool `json:"finishedOnly,omitempty"`
	// QuietPriorityOff: priority calls don't break through the quiet hours, a pause or gaming mode either.
	QuietPriorityOff bool `json:"quietPriorityOff,omitempty"`
	// Questions: who asked the user the questions of AI agents while Orbit worked with Forge. Orbit always asks them
	// now; the setting is kept (and still answered by the API) so saved settings and older clients keep working.
	Questions string `json:"questions,omitempty"`
	// ReadNotifications: Orbit's MCP on this PC may read the phone notifications Orbit mirrored, cleaned of numbers,
	// codes, e-mail addresses and links (GET /api/x/v1/notifications, docs/PROTOCOL.md 40). Off by default.
	ReadNotifications bool `json:"readNotifications,omitempty"`
	// Ladder: how far each urgency of an agent's messages may go (docs/NOTES.md 6, "escalation ladder"). Key "" =
	// every agent; an agent's name (as shown, any case) = that agent, and it wins. Missing = today's behaviour.
	Ladder map[string]Ladder `json:"ladder,omitempty"`
	// PresencePushOff: agents aren't told when the user leaves the PC or comes back (presence push).
	PresencePushOff bool `json:"presencePushOff,omitempty"`
	// MorningOff: no Morning card after the quiet hours (docs/PROTOCOL.md 63); the count card shows instead.
	MorningOff bool `json:"morningOff,omitempty"`
	// Talk: the user may write to an agent's session from the dashboard and from devices with the agent_prompt
	// permission. Content: Orbit keeps a session's code changes, command output and replies, in memory. Both off by
	// default (PROTOCOL 62).
	Talk    bool `json:"talk,omitempty"`
	Content bool `json:"content,omitempty"`
}

// Ladder is the highest step per urgency: LadderIsland, LadderNotify or LadderRing ("" = LadderRing, the default).
// Low: alerts and reports of level info or success. Normal: questions, and warn or error alerts. Urgent: calls.
type Ladder struct {
	Low    string `json:"low,omitempty"`
	Normal string `json:"normal,omitempty"`
	Urgent string `json:"urgent,omitempty"`
}

// The steps of a Ladder, lowest first.
const (
	LadderIsland = "island" // the island card on this PC, nothing else
	LadderNotify = "notify" // + notifications: this PC's and the paired devices'
	LadderRing   = "ring"   // + a call rings the phones (today's behaviour)
)

// QuestionsOrbit is AgentPrefs.Questions "always Orbit".
const QuestionsOrbit = "orbit"

// AgentLink is Orbit's own MCP server (`Orbit mcp`) allowed to use this Orbit (docs/PROTOCOL.md 40): the user
// allowed it once; Revoke in Settings removes it.
type AgentLink struct {
	Token   string    `json:"token"` // SHA-256 hex of the token `Orbit mcp` keeps in <ConfigDir>/mcp.json
	AddedAt time.Time `json:"addedAt"`
}

// migrateAgentLink keeps the connection of `Orbit mcp` from a config written while it was an extension (4.2–4.7:
// "extensions" [{id: "orbit-mcp", kind: "service", token: <SHA-256>, enabled}]), so agents don't have to be
// allowed again. The other entries (extensions, removed in 5.1) are ignored and go with the next save.
func migrateAgentLink(raw map[string]json.RawMessage, c *Config) {
	v, ok := raw["extensions"]
	if !ok || c.AgentLink != nil {
		return
	}
	var list []struct {
		ID      string    `json:"id"`
		Kind    string    `json:"kind"`
		Enabled bool      `json:"enabled"`
		Token   string    `json:"token"`
		AddedAt time.Time `json:"addedAt"`
	}
	if json.Unmarshal(v, &list) != nil {
		return
	}
	for _, e := range list {
		if e.ID == "orbit-mcp" && e.Kind == "service" && e.Enabled && len(e.Token) == 64 {
			c.AgentLink = &AgentLink{Token: e.Token, AddedAt: e.AddedAt}
		}
	}
}

// Gaming is gaming mode (docs/NOTES.md 6): agents stay quiet (their messages wait in the inbox) and only a priority
// call rings the phones. On by hand until a time, or by itself while a full-screen game runs (Windows).
type Gaming struct {
	Auto  bool       `json:"auto,omitempty"`  // on while a full-screen game or app has the screen
	Until *time.Time `json:"until,omitempty"` // switched on by hand until then (a past time = off)
}

// MaxGaming is the longest gaming mode switched on by hand.
const MaxGaming = 12 * time.Hour

// On: gaming mode switched on by hand and running.
func (g Gaming) On(now time.Time) bool { return g.Until != nil && now.Before(*g.Until) }

// Limits of AgentPrefs.Muted.
const (
	MaxMutedAgents  = 32
	MaxMutedNameLen = 64 // characters
)

// IsMuted: name is one of the muted agents ("" never is).
func (a AgentPrefs) IsMuted(name string) bool {
	return name != "" && slices.ContainsFunc(a.Muted, func(m string) bool { return strings.EqualFold(m, name) })
}

// OwnAgentName is what this PC's own MCP connection is called in the inbox and the Agents settings. Up to 5.1 it was
// oldOwnAgentName; mutes and ladders are kept by name, so renameOwn carries them over.
const (
	OwnAgentName    = "Orbithread MCP"
	oldOwnAgentName = "Orbit MCP"
)

func (a *AgentPrefs) renameOwn() (changed bool) {
	for i, m := range a.Muted {
		if strings.EqualFold(m, oldOwnAgentName) {
			a.Muted[i], changed = OwnAgentName, true
		}
	}
	for n, l := range a.Ladder {
		if strings.EqualFold(n, oldOwnAgentName) {
			delete(a.Ladder, n)
			if _, ok := a.Ladder[OwnAgentName]; !ok {
				a.Ladder[OwnAgentName] = l
			}
			changed = true
		}
	}
	return changed
}

// Vault is Orbit Notes' settings (docs/NOTES.md 1, 4).
type Vault struct {
	Dir     string `json:"dir,omitempty"`     // the vault folder; "" = Documents/Orbit Vault
	SyncOff bool   `json:"syncOff,omitempty"` // don't sync with paired PCs (default: sync)
	// ChecklistDays: how long a new checklist is kept ("Keep checklists for", docs/NOTES.md 8): days, 0 = until
	// deleted; nil = the default, 7
	ChecklistDays *int `json:"checklistDays,omitempty"`
	// DigestAt: when the daily digest of agent reports goes out (docs/NOTES.md 6.1): "HH:MM" local time, "off" =
	// never; "" = the default, 08:00
	DigestAt string `json:"digestAt,omitempty"`
}

// ChecklistDayChoices are the values "Keep checklists for" offers (0 = until I delete them).
var ChecklistDayChoices = []int{1, 3, 7, 30, 0}

// KeepChecklists is how many days a new checklist is kept (0 = until deleted).
func (v Vault) KeepChecklists() int {
	if v.ChecklistDays == nil || !slices.Contains(ChecklistDayChoices, *v.ChecklistDays) {
		return 7
	}
	return *v.ChecklistDays
}

// MaxAdbPhones bounds the remembered Wireless debugging endpoints (an abuse bound, not a device limit).
const MaxAdbPhones = MaxSharePlaces

// Island is the media island's settings (docs/SYNC.md 1). The island window reads them; the dashboard and the
// island's own menu change them (Store.Update, or the helpers SnoozeIsland / SetIslandPos / HideIslandFor).
type Island struct {
	Media          bool       `json:"media"`          // show the media island at all (default true)
	ThisPC         bool       `json:"thisPc"`         // also for this PC's own media (default true)
	SnoozeUntil    *time.Time `json:"snoozeUntil"`    // hidden until then; nil = not snoozed
	SnoozedDevices []string   `json:"snoozedDevices"` // never show for these device ids ("Don't show for <device>")
	Pos            *IslandPos `json:"pos"`            // last drop position; nil = primary monitor, top-centre
	HideAfter      int        `json:"hideAfter"`      // seconds a new song shows before tucking away; 0 = keep showing (default 10)
	CallHideAfter  int        `json:"callHideAfter"`  // seconds the call island stays open; 0 = until the call ends (default)
	Bar            bool       `json:"bar"`            // the small bar while tucked away (default true; Windows 4.9+: false)
	Reveal         bool       `json:"reveal"`         // the mouse at the screen edge opens it (default true)
	PopUp          bool       `json:"popUp"`          // opens by itself on a new song (default true; Windows 4.9+: false)
	Shortcuts      bool       `json:"shortcuts"`      // Home's shortcuts as a row on the island (default true)
	Opening        string     `json:"opening"`        // the Mac Island's opening style (Openings; default "swell")
	Side           string     `json:"side"`           // where on the top edge the Mac Island sits (Sides; default "center")
	Width          string     `json:"width"`          // how wide the open island is (Widths; default "normal")
	InShare        bool       `json:"inShare"`        // both islands show in screen shares and recordings (default off: hidden)
	// --- meeting reminders (PROTOCOL 25.1) ---
	Meetings    *bool `json:"meetings,omitempty"`    // a card before meetings from the phones' calendars; nil = on
	MeetingLead int   `json:"meetingLead,omitempty"` // minutes before (1–15); 0 = 5
	// --- end PROTOCOL 25.1 ---
	TimerPill *bool `json:"timerPill,omitempty"` // the small pill of the tucked-away island (docs/SYNC.md 2d); nil = on
	// --- the island's look (docs/SYNC.md 2a, 2e, 2f; the layout and the ring: Windows) ---
	Layout         string `json:"layout,omitempty"`         // before 5.0: minimal | compact | classic (Layouts); follows the look
	Design         string `json:"design,omitempty"`         // 5.0's first builds: one of twenty looks (Designs); follows the look
	ShowTime       bool   `json:"showTime,omitempty"`       // the tucked-away bar shows the time (every design; default off)
	ShowDate       bool   `json:"showDate,omitempty"`       // with showTime, the date before the time (default off)
	BatteryRing    *bool  `json:"batteryRing,omitempty"`    // one ring with every device's battery; nil = on (false = off wherever it shows)
	BatteryRingAt  string `json:"batteryRingAt,omitempty"`  // where it shows: "island" | "taskbar" (RingPlaces); "" = taskbar
	FloatShortcuts *bool  `json:"floatShortcuts,omitempty"` // the shortcuts float in their own pill left of the open island; nil = on
	FloatStatus    *bool  `json:"floatStatus,omitempty"`    // what is on (voice, a meeting, Claude) in a pill right of the island; nil = on
	ListenButtons  *bool  `json:"listenButtons,omitempty"`  // Listen / Record (and a meeting's Pause, Stop) right of the shortcuts, even with them off; nil = on
	AnswerStay     string `json:"answerStay,omitempty"`     // how long Claude's answers stay: "read" | "closed" (AnswerStays); "" = read
	// --- 5.0: the look as separate choices (docs/SYNC.md 2f); unset = the design's (fix fills them in) ---
	Rest          string `json:"rest,omitempty"`          // notch | pill | line (Rests; Hidden is bar off)
	Player        string `json:"player,omitempty"`        // compact | card | wide | cover (Players)
	ShortcutStyle string `json:"shortcutStyle,omitempty"` // icons | tiles (ShortcutStyles)
	Background    string `json:"background,omitempty"`    // art | dark | light | system | glass (Backgrounds)
	Outline       string `json:"outline,omitempty"`       // none | thin | accent | glow (Outlines)
	Corners       string `json:"corners,omitempty"`       // round | soft | square (CornerStyles)
	Accent        string `json:"accent,omitempty"`        // "#rrggbb"; "" = Same as Orbit
}

// IslandPos is where the pill's centre was dropped: a monitor device name (e.g. `\\.\DISPLAY2`) and the
// position as a fraction (0..1) of that monitor's work area.
type IslandPos struct {
	Monitor string  `json:"monitor"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
}

// Snoozed reports whether the island is snoozed at now.
func (i Island) Snoozed(now time.Time) bool {
	return i.SnoozeUntil != nil && now.Before(*i.SnoozeUntil)
}

// HiddenFor reports whether the user chose "Don't show for <device>" for that device id.
func (i Island) HiddenFor(id string) bool { return slices.Contains(i.SnoozedDevices, id) }

// Sync holds the two cross-device sync flags (docs/SYNC.md 1, 3), both off by default. At is when they last
// changed (here or by a sync_settings message), so the newest change wins across devices.
type Sync struct {
	Media bool      `json:"media"` // start playing anywhere, everything else pauses
	DND   bool      `json:"dnd"`   // Do Not Disturb follows across devices
	At    time.Time `json:"at,omitzero"`
}

// Limits of the island settings.
const (
	MaxSnoozedDevices = 64
	DefaultHideAfter  = 10 // island.hideAfter
	MaxHideAfter      = 60 // island.hideAfter / callHideAfter
	MinHideAfter      = 3
	MinCallHideAfter  = 5
	maxDeviceIDLen    = 128
	maxMonitorLen     = 64
)

// Openings are the Mac Island's opening styles (island.opening, docs/SYNC.md 2a); DefaultOpening is the one a
// missing or unknown value means. The island defines both (platform.Openings).
var Openings = platform.Openings

const DefaultOpening = platform.DefaultOpening

// ValidOpening: name is one of Openings.
func ValidOpening(name string) bool { return slices.Contains(Openings, name) }

// Widths are how wide the open island can be (island.width); DefaultWidth is the one a missing or unknown value
// means. The island defines both (platform.IslandWidths).
var Widths = platform.IslandWidths

const DefaultWidth = platform.DefaultIslandWidth

// ValidWidth: name is one of Widths.
func ValidWidth(name string) bool { return slices.Contains(Widths, name) }

// Sides are where on the top edge the Mac Island can sit (island.side, docs/SYNC.md 2a): center, left or right;
// DefaultSide is the one a missing or unknown value means. The island defines both (platform.Sides).
var Sides = platform.Sides

const DefaultSide = platform.DefaultSide

// ValidSide: name is one of Sides.
func ValidSide(name string) bool { return slices.Contains(Sides, name) }

// IslandForever is "until I turn it back on": a snooze that far in the future.
var IslandForever = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// Labs are experimental features, all off by default and never turned on by a migration.
type Labs struct {
	Screen  bool `json:"screen"`  // screen view/control: routes answer 404 and no device lists the "screen" cap while off
	IOSPush bool `json:"iosPush"` // AI agents' questions and calls reach iPhones through their push relay (PROTOCOL 44)
}

// Modules are the optional parts of Orbit: off = hidden from UIs and their routes answer 403 "module off".
type Modules struct {
	Calls         bool `json:"calls"`         // calls, SMS reply, contacts
	Notifications bool `json:"notifications"` // mirrored phone notifications (and SMS threads in them)
	Remote        bool `json:"remote"`        // trackpad + keyboard
}

// On reports whether module name ("calls", "notifications", "remote") is on; unknown names are off.
func (m Modules) On(name string) bool {
	switch name {
	case "calls":
		return m.Calls
	case "notifications":
		return m.Notifications
	case "remote":
		return m.Remote
	}
	return false
}

// migrateModules decides the modules of a config written before they existed (no "modules" key): a module whose
// feature was in use turns on (calls and notifications came with every paired phone; remote was always there),
// so an upgrade hides nothing that worked. A fresh install keeps the defaults (only remote on).
func migrateModules(raw map[string]json.RawMessage, c *Config) (migrated bool) {
	if _, ok := raw["modules"]; ok {
		return false
	}
	phone := slices.ContainsFunc(c.Devices, func(d Device) bool { return !d.Agent() })
	callReady := true // v2's "get calls ready" switch (default on): off meant calls weren't wanted on this PC
	if v, ok := raw["callReady"]; ok {
		json.Unmarshal(v, &callReady)
	}
	c.Modules = Modules{Calls: phone && callReady, Notifications: phone && c.Notify, Remote: true}
	return true
}

// LAN serves the API over TLS on the home network while the PC is on a trusted network (PROTOCOL 20.1).
type LAN struct {
	Enabled    bool     `json:"enabled"`
	Port       int      `json:"port"`
	Networks   []string `json:"networks"`   // trusted Wi-Fi names; "Ethernet" = any wired network
	AnyNetwork bool     `json:"anyNetwork"` // every network, public Wi-Fi included (not recommended)
	// Labels: the user's own names for entries of Networks (PROTOCOL 20.1); a label never changes which network an
	// entry matches.
	Labels map[string]string `json:"labels,omitempty"`
	// Full: "Everything on the home network" (PROTOCOL 20.8): paired phones coming in over a home network the user
	// confirmed (never one that only AnyNetwork lets in) get every "ask" permission as allow; a deny stays denied. On by default since 5.2 (migrateHomeFull).
	Full bool `json:"full"`
	// NotHome: networks the user answered "Not here" for (the "Is this your home network?" question is asked once per
	// network, PROTOCOL 20.1). Asking only: a network is served only when it is in Networks.
	NotHome []string `json:"notHome,omitempty"`
	// Carried: entries of Networks the user never confirmed by name (the old "Ethernet" entry became the wired network
	// the PC was on). Served as before, but Full doesn't apply there until the user answers the home question.
	Carried []string `json:"carried,omitempty"`
	// Allowed: the user let Orbit through the Windows firewall for it (the dashboard's "Allow Orbit on your home
	// network?"). lanAuto never raises that UAC prompt by itself; switching the transport on (Enabled) does.
	Allowed bool `json:"allowed,omitempty"`
}

// Bluetooth serves the API over RFCOMM to bonded devices (PROTOCOL 20.2). On by default (v2.7); UserSet records
// that the choice was made in the dashboard (or by hand), so a later version never flips it.
type Bluetooth struct {
	Enabled bool `json:"enabled"`
	UserSet bool `json:"userSet"`
	// Notice: the v2.7 migration turned an old {"enabled": false} on, so the dashboard shows a one-time notice
	// (with "Turn off") until the user answers it; any PUT of "bluetooth" clears it.
	Notice bool `json:"notice,omitempty"`
}

// migrateBluetooth turns the Bluetooth transport on for configs written before it was on by default: no
// "bluetooth" key at all, or one without "userSet" (versions 2.2–2.6 always wrote {"enabled": false} as the
// default, so their false is indistinguishable from "never touched"). A config with "userSet" keeps its choice.
// When it actually flips false to on, Notice asks the dashboard to say so once. It reports whether the file
// must be rewritten (which stores "userSet", so this runs once per config).
func migrateBluetooth(raw map[string]json.RawMessage, b *Bluetooth) (migrated bool) {
	if v, ok := raw["bluetooth"]; ok {
		var keys map[string]json.RawMessage
		if json.Unmarshal(v, &keys) == nil {
			if _, set := keys["userSet"]; set {
				return false
			}
		}
	}
	b.Notice = b.Notice || !b.Enabled && raw["bluetooth"] != nil
	b.Enabled = true
	return true
}

// migrateRingTaskbar moves the battery ring into the taskbar for configs written before 4.9 (no
// "island.batteryRingAt"), and on Windows also turns off the tucked-away bar and the pop-up on new songs, as for a new
// install (quietIsland): the island stops keeping something on screen. Storing batteryRingAt makes it run once; the
// user can turn the bar and the pop-up back on in Settings. It reports whether the file must be rewritten.
func migrateRingTaskbar(raw map[string]json.RawMessage, c *Config) (migrated bool) {
	var isl map[string]json.RawMessage
	if v, ok := raw["island"]; ok && json.Unmarshal(v, &isl) == nil {
		if _, set := isl["batteryRingAt"]; set {
			return false
		}
	}
	c.Island.BatteryRingAt = RingTaskbar
	if quietIsland {
		c.Island.Bar, c.Island.PopUp = false, false
	}
	return true
}

// migratePCShots: before 5.2 an off switch wasn't stored, and neither was the default, off. Devices picked without the
// switch on mean it was turned off by hand: it stays off. Anything else takes the default, on.
func migratePCShots(raw map[string]json.RawMessage, p *PCShots) {
	var keys map[string]json.RawMessage
	json.Unmarshal(raw["pcShots"], &keys)
	if _, set := keys["on"]; !set && (len(p.Targets) > 0 || p.Phone != "") {
		p.On = false
	}
}

// before52: raw was written by an Orbit before 5.2, whose defaults were others (Config.Defaults).
func before52(raw map[string]json.RawMessage) bool {
	_, ok := raw["defaults"]
	return !ok
}

// migrateHomeFull: before 5.2 an off lan.full wasn't stored, and neither was the default, off: it takes the new
// default, on, except where the home network itself is off (full alone would turn it on). One switched on before 5.2
// had the user's yes to the firewall prompt, which the default doesn't.
func migrateHomeFull(raw map[string]json.RawMessage, c *Config) {
	if !before52(raw) {
		return
	}
	var lan map[string]json.RawMessage
	json.Unmarshal(raw["lan"], &lan)
	_, full := lan["full"]
	switch {
	case full && c.LAN.Full:
		c.LAN.Allowed = true
	case !full && !c.LANAuto && !c.LAN.Enabled:
		c.LAN.Full = false
	}
}

// DefaultLANPort is the home network TLS (and UDP discovery) port.
const DefaultLANPort = 17801

// MaxLANNetworks caps the trusted network list.
const MaxLANNetworks = 16

// MaxDevices is the most paired devices an agent keeps (PROTOCOL 19.6).
const MaxDevices = 1000

// Device is a paired device (PROTOCOL 19.2). TokenHash is the SHA-256 of the token it sends us; OutToken is
// the token we send it (agents only), DPAPI-encrypted and base64 encoded. Neither ever leaves config.json.
type Device struct {
	ID        string                   `json:"id"`
	Name      string                   `json:"name"`
	Kind      string                   `json:"kind"`
	OS        string                   `json:"os,omitempty"`
	NodeID    string                   `json:"nodeId"`
	TokenHash string                   `json:"tokenHash"`
	OutToken  string                   `json:"outToken,omitempty"`
	LastLook  model.Look               `json:"lastLook,omitzero"` // paired PC's last drawing and image ids, even after a restart
	Perms     map[string]auth.Decision `json:"perms"`
	PairedAt  time.Time                `json:"pairedAt"`
	Host      string                   `json:"host,omitempty"`   // last Tailscale IP it was seen at
	Port      int                      `json:"port,omitempty"`   // agents: their API port
	BtAddr    string                   `json:"btAddr,omitempty"` // phones: Bluetooth address, learnt from its authenticated RFCOMM requests
	Push      *PushTarget              `json:"push,omitempty"`   // iPhones: where their push relay reaches them (PROTOCOL 44)

	// Pin (agents): SHA-256 pin of the PC's home network certificate (PROTOCOL 20.1b). It checks that PC as the
	// server of a home network connection and as its client; learnt at home network pairing from the connection
	// itself, or from a status polled over Tailscale, never from a home network answer.
	Pin string `json:"pin,omitempty"`
}

// PushTarget is how this PC reaches a paired iPhone through its push relay (PROTOCOL 44.6). The phone sends it
// with PUT /api/push; the PC never learns the phone's APNs token.
type PushTarget struct {
	Kinds   []string  `json:"kinds,omitempty"` // extra alerts requested by this iPhone (44.6)
	Relay   string    `json:"relay"`           // https:// URL of the relay the phone registered with
	To      string    `json:"to"`              // the pair's relay address (derived from Key)
	Key     string    `json:"key"`             // the pair's Ed25519 seed, protected like OutToken; never shown by the API
	Box     string    `json:"box"`             // the phone's X25519 public key (base64url) pushes are sealed to
	Updated time.Time `json:"updated"`
}

// Agent reports whether the device is another Orbit agent (a PC), as opposed to a phone.
func (d Device) Agent() bool { return auth.IsPC(d.Kind) }

// Device returns the paired device with that id.
func (c Config) Device(id string) (Device, bool) {
	for _, d := range c.Devices {
		if d.ID == id {
			return d, true
		}
	}
	return Device{}, false
}

// WalkAway locks this PC when the Bluetooth device named BtName (paired here) has been disconnected for
// GraceSec after being connected. With MinRSSI (dBm, e.g. -75; 0 = off) distance counts too: while the device's
// BLE advertisements are heard weaker than MinRSSI it counts as gone even if still connected, and heard at least
// that strong it counts as present even when not connected (docs/PROTOCOL.md 16).
type WalkAway struct {
	Enabled  bool   `json:"enabled"`
	BtName   string `json:"btName"`
	GraceSec int    `json:"graceSec"`
	MinRSSI  int    `json:"minRssi,omitempty"`
}

// Grace is GraceSec as a duration, defaulting to 60 s.
func (w WalkAway) Grace() time.Duration {
	if w.GraceSec <= 0 {
		return DefaultGraceSec * time.Second
	}
	return time.Duration(w.GraceSec) * time.Second
}

const (
	DefaultGraceSec = 60
	MinGraceSec     = 10
	MaxGraceSec     = 3600
	MinChargeLimit  = 50
)

// Lock modes of the dashboard (PROTOCOL 15).
const (
	LockOff   = "off"
	LockPIN   = "pin"
	LockHello = "hello" // Windows Hello, falls back to the PIN
)

// Lock: PinHash is "pbkdf2-sha256$<iter>$<salt b64>$<hash b64>"; empty in API responses.
type Lock struct {
	Mode    string `json:"mode"`
	PinHash string `json:"pinHash,omitempty"`
}

// Locked reports whether the dashboard needs a PIN or Windows Hello before it gets the key.
func (c Config) Locked() bool { return c.Lock.Mode == LockPIN || c.Lock.Mode == LockHello }

// defaultsVersion is Config.Defaults since 5.2, which changed some defaults (lan.full, pcShots.on, watchDownloads, the
// island's look) and stores their "off"; migrations for older files read it (before52).
const defaultsVersion = 52

// quietIsland: the Windows island keeps nothing on screen by default (4.9): no tucked-away bar, no pop-up on a new
// song — the battery ring is in the taskbar, and the island comes out for questions, calls and meetings.
// The Mac keeps its defaults (it has no bar). A variable for tests.
var quietIsland = runtime.GOOS == "windows"

// defaults are the values of keys missing from config.json; unmarshalling over them keeps them.
func defaults() Config {
	return Config{Notify: true, Location: true, ClipboardSync: true, Screen: true, Lock: Lock{Mode: LockOff},
		WalkAwayLock: WalkAway{GraceSec: DefaultGraceSec}, LAN: LAN{Port: DefaultLANPort, Full: true},
		Bluetooth: Bluetooth{Enabled: true}, Modules: Modules{Remote: true}, LANAuto: true, ShareMouse: ShareMouse{Clipboard: true, Accept: true},
		PCShots: PCShots{On: true}, WatchDownloads: true, Voice: Voice{Dictation: VoiceDictation{Copy: true, Pointer: true}},
		Island: Island{Media: true, ThisPC: true, HideAfter: DefaultHideAfter, Bar: !quietIsland, Reveal: true, PopUp: !quietIsland,
			Shortcuts: true, Opening: DefaultOpening, Side: DefaultSide, Width: DefaultWidth, BatteryRingAt: RingTaskbar},
		CodingMode: codingmode.Defaults(), GlassShell: defaultGlassShell}
}

// islandUnset: an in-memory config built without island settings at all (Memory starts it with the defaults).
func islandUnset(i Island) bool {
	return !i.Media && !i.ThisPC && i.SnoozeUntil == nil && len(i.SnoozedDevices) == 0 && i.Pos == nil &&
		i.HideAfter == 0 && i.CallHideAfter == 0 && !i.Bar && !i.Reveal && !i.PopUp && !i.Shortcuts && i.Opening == "" &&
		i.Side == "" && i.Width == "" && !i.InShare
}

// HomeShortcut is one of the dashboard's Home shortcuts as the island shows and runs it (docs/SYNC.md 2b). ID is
// the dashboard's: find | lockall | clip | scene:<id> | act:<device>:<action> | screen:<device> | app:<device>:<app>.
type HomeShortcut struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
	Sub   string `json:"sub,omitempty"`  // e.g. the device's name
	Hold  bool   `json:"hold,omitempty"` // destructive: the island asks for a second click
}

// MaxHomeShortcuts caps what the dashboard may hand the island.
const MaxHomeShortcuts = 12

// Override is a user edit of any device row, applied last when merging.
type Override struct {
	Name   string          `json:"name,omitempty"`
	Kind   string          `json:"kind,omitempty"`
	Hidden bool            `json:"hidden,omitempty"`
	Wake   *model.WakeInfo `json:"wake,omitempty"`
}

func (o Override) IsZero() bool { return o.Name == "" && o.Kind == "" && !o.Hidden && o.Wake == nil }

// Manual is a user-added device ("m:<8 hex>").
type Manual struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Kind      string `json:"kind,omitempty"`
	MAC       string `json:"mac,omitempty"`
	Broadcast string `json:"broadcast,omitempty"`
}

// Command is a custom action; it can only be defined by editing config.json, never over the network.
type Command struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Run   string   `json:"run"`
	Args  []string `json:"args"`
	// PROTOCOL 28.1: run hidden with its output sent back to the device that ran it; killOnClose stops it when
	// that device stops watching.
	Output      bool `json:"output,omitempty"`
	KillOnClose bool `json:"killOnClose,omitempty"`
}

// Command returns the custom command with that id.
func (c Config) Command(id string) (Command, bool) {
	for _, cmd := range c.Commands {
		if cmd.ID == id {
			return cmd, true
		}
	}
	return Command{}, false
}

// Store guards one Config and persists it.
type Store struct {
	mu      sync.RWMutex
	path    string // "" = in memory only (demo)
	c       Config
	watchMu sync.Mutex
	watch   []func(old, new Config)
}

// DefaultPath is DataDir/config.json (%LOCALAPPDATA%\Orbit, PROTOCOL 19.3).
func DefaultPath() string { return filepath.Join(platform.DataDir(), "config.json") }

// legacyFiles move from the old ConfigDir (%APPDATA%\Orbit) to the directory of DefaultPath once.
var legacyFiles = []string{"config.json", "reports.json"}

// Migrate moves config.json and reports.json from oldDir to newDir when newDir has no config yet, and removes
// oldDir if that leaves it empty. The network key inside is dropped by the next Load.
func Migrate(oldDir, newDir string) error {
	if filepath.Clean(oldDir) == filepath.Clean(newDir) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(newDir, "config.json")); err == nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(oldDir, "config.json")); err != nil {
		return nil
	}
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		return err
	}
	for _, name := range legacyFiles {
		from, to := filepath.Join(oldDir, name), filepath.Join(newDir, name)
		data, err := os.ReadFile(from)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = WriteAtomic(to, data)
		}
		if err != nil {
			return fmt.Errorf("move %s: %w", name, err)
		}
		os.Remove(from)
	}
	os.Remove(oldDir) // only succeeds when empty
	return nil
}

// MigrateDefault runs Migrate from platform.ConfigDir to the directory of DefaultPath.
func MigrateDefault() error {
	return Migrate(platform.ConfigDir(), filepath.Dir(DefaultPath()))
}

// removedKeys are settings of older versions that must not survive a load (the network key, PROTOCOL 19).
var removedKeys = []string{"key", "allowLan"}

// Load reads path, filling and persisting defaults. created reports a first run (no file before).
func Load(path string) (s *Store, created bool, err error) {
	s = &Store{path: path, c: defaults()}
	legacy := false
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		created = true
	case err != nil:
		return nil, false, err
	default:
		if err := json.Unmarshal(data, &s.c); err != nil {
			return nil, false, fmt.Errorf("%s: %w", path, err)
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &raw) == nil {
			for _, k := range removedKeys {
				_, has := raw[k]
				legacy = legacy || has
			}
			migrateAgentLink(raw, &s.c)
			legacy = migrateBluetooth(raw, &s.c.Bluetooth) || legacy
			legacy = migrateModules(raw, &s.c) || legacy
			legacy = migrateRingTaskbar(raw, &s.c) || legacy
			legacy = migrateFocus(raw, &s.c) || legacy
			migrateHomeFull(raw, &s.c)
			migrateIslandLook(raw, &s.c.Island)
			migratePCShots(raw, &s.c.PCShots)
			legacy = migrateVoiceWork(raw, &s.c) || legacy
		}
	}
	if s.c.fillDefaults(created) || created || legacy {
		if err := s.save(s.c); err != nil {
			return nil, created, err
		}
	}
	return s, created, nil
}

// Read parses path without creating or rewriting anything.
func Read(path string) (Config, error) {
	c := defaults()
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	var raw map[string]json.RawMessage
	if err == nil && json.Unmarshal(data, &raw) == nil {
		migrateBluetooth(raw, &c.Bluetooth)
		migrateModules(raw, &c)
		migrateAgentLink(raw, &c)
		migrateRingTaskbar(raw, &c)
		migrateFocus(raw, &c)
		migrateHomeFull(raw, &c)
		migrateIslandLook(raw, &c.Island)
		migratePCShots(raw, &c.PCShots)
		migrateVoiceWork(raw, &c)
	}
	c.fixIslandSites()
	c.PCShots.fix()
	if c.Port == 0 || c.Port == model.LegacyPort {
		c.Port = model.DefaultPort
	}
	return c, err
}

// Memory returns a store that never touches the disk (demo, tests). Modules left all off start all on, so an
// in-memory agent has every feature unless the caller picks.
func Memory(c Config) *Store {
	if c.Modules == (Modules{}) {
		c.Modules = Modules{Calls: true, Notifications: true, Remote: true}
	}
	if islandUnset(c.Island) {
		c.Island = defaults().Island
		c.Island.newLook()
	}
	if sm := c.ShareMouse; !sm.On && !sm.Clipboard && !sm.Accept && sm.Places == nil && sm.Spots == nil && sm.Layouts == nil && sm.Sound == nil &&
		!sm.BrightOff && !sm.WiFi && sm.Scroll == 0 && sm.Dim == nil && sm.Admin == nil && sm.SoundVol == nil {
		c.ShareMouse = defaults().ShareMouse
	}
	c.fillDefaults(false)
	return &Store{c: c}
}

func (s *Store) Path() string { return s.path }

// Get returns a deep copy.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.c.clone()
}

func (s *Store) ID() string   { s.mu.RLock(); defer s.mu.RUnlock(); return s.c.ID }
func (s *Store) Name() string { s.mu.RLock(); defer s.mu.RUnlock(); return s.c.Name }
func (s *Store) Port() int    { s.mu.RLock(); defer s.mu.RUnlock(); return s.c.Port }

// Trial is a copy of the settings that is never saved and tells nobody: changes are tried on it first.
func (s *Store) Trial() *Store { return &Store{c: s.Get()} }

// Update applies fn to a copy, saves it and only then makes it current. fn may abort with an error. Watchers
// run after it, outside the lock.
func (s *Store) Update(fn func(c *Config) error) (Config, error) {
	s.mu.Lock()
	old := s.c
	c := s.c.clone()
	if err := fn(&c); err != nil {
		s.mu.Unlock()
		return old.clone(), err
	}
	c.fillDefaults(false)
	if err := s.save(c); err != nil {
		s.mu.Unlock()
		return old.clone(), err
	}
	s.c = c
	s.mu.Unlock()
	s.watchMu.Lock()
	watch := slices.Clone(s.watch)
	s.watchMu.Unlock()
	for _, f := range watch {
		f(old.clone(), c.clone())
	}
	return c.clone(), nil
}

// SnoozeIsland hides the media island until until (zero = un-snooze; IslandForever = until turned back on).
func (s *Store) SnoozeIsland(until time.Time) (Config, error) {
	return s.Update(func(c *Config) error {
		if until.IsZero() {
			c.Island.SnoozeUntil = nil
		} else {
			u := until.UTC()
			c.Island.SnoozeUntil = &u
		}
		return nil
	})
}

// SetIslandPos stores the island's drop position (nil = back to the default, primary monitor top-centre).
func (s *Store) SetIslandPos(p *IslandPos) (Config, error) {
	return s.Update(func(c *Config) error {
		if p == nil {
			c.Island.Pos = nil
		} else {
			v := *p
			c.Island.Pos = &v
		}
		return nil
	})
}

// HideIslandFor adds (hide = true) or removes a device id from the island's "Don't show for" list.
func (s *Store) HideIslandFor(id string, hide bool) (Config, error) {
	return s.Update(func(c *Config) error {
		c.Island.SnoozedDevices = slices.DeleteFunc(c.Island.SnoozedDevices, func(d string) bool { return d == id })
		if hide && id != "" {
			c.Island.SnoozedDevices = append(c.Island.SnoozedDevices, id)
		}
		return nil
	})
}

// Watch registers f to run after every successful Update with the config before and after it (the live event
// stream: docs/V3-API.md 1). f must not call Update.
func (s *Store) Watch(f func(old, new Config)) {
	s.watchMu.Lock()
	s.watch = append(s.watch, f)
	s.watchMu.Unlock()
}

func (s *Store) save(c Config) error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(s.path, append(data, '\n'))
}

// WriteAtomic writes via a temp file in the same directory + rename, so readers never see half a file.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// fillDefaults completes a config and reports whether anything changed.
func (c *Config) fillDefaults(created bool) (changed bool) {
	set := func(cond bool, f func()) {
		if cond {
			f()
			changed = true
		}
	}
	set(c.ID == "", func() { c.ID = RandomHex(8) })
	set(c.Defaults != defaultsVersion, func() { c.Defaults = defaultsVersion })
	if c.fixIslandSites() {
		changed = true
	}
	set(created, c.Island.newLook) // a new install's island: one look per OS (docs/SYNC.md 2f)
	set(strings.TrimSpace(c.Name) == "", func() {
		if c.Name = platform.Hostname(); c.Name == "" {
			c.Name = "Orbithread"
		}
	})
	set(c.Kind != "pc" && c.Kind != "laptop", func() {
		if c.Kind = "pc"; platform.Battery() != nil {
			c.Kind = "laptop"
		}
	})
	set(c.Port <= 0 || c.Port > 65535 || c.Port == model.LegacyPort, func() { c.Port = model.DefaultPort })
	set(c.LAN.Port <= 1024 || c.LAN.Port > 65535 || c.LAN.Port == c.Port, func() { c.LAN.Port = DefaultLANPort })
	if c.LAN.Networks == nil {
		c.LAN.Networks = []string{}
	}
	// An unknown mode, or a lock without a PIN to fall back to, would shut the user out: unlock.
	set(c.Lock.Mode != LockOff && (!c.Locked() || c.Lock.PinHash == ""), func() { c.Lock = Lock{Mode: LockOff} })
	if created {
		c.Autostart = true
	}
	if c.Overrides == nil {
		c.Overrides = map[string]Override{}
	}
	if c.Manual == nil {
		c.Manual = []Manual{}
	}
	if c.Commands == nil {
		c.Commands = []Command{}
	}
	if c.Scenes == nil {
		c.Scenes = []model.Scene{}
	}
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		before := len(d.Perms)
		d.Perms = auth.FillPerms(d.Perms, d.Kind)
		set(len(d.Perms) != before, func() {})
	}
	set(c.ChargeLimit != 0 && (c.ChargeLimit < MinChargeLimit || c.ChargeLimit > 100), func() { c.ChargeLimit = 0 })
	set(c.WalkAwayLock.GraceSec < MinGraceSec || c.WalkAwayLock.GraceSec > MaxGraceSec, func() {
		c.WalkAwayLock.GraceSec = DefaultGraceSec
	})
	set(c.Island.fix(), func() {})
	set(c.Voice.fix(), func() {})   // PROTOCOL 49
	set(c.PCShots.fix(), func() {}) // PROTOCOL 31.4: phone → targets
	set(c.AgentLink != nil && c.AgentLink.Token == "", func() { c.AgentLink = nil })
	set(c.fixRemoteAgents(), func() {}) // PROTOCOL 46
	set(c.dropRetired(), func() {})     // features removed in 5.1
	set(c.Agents.Questions != "" && c.Agents.Questions != QuestionsOrbit, func() { c.Agents.Questions = "" })
	set(c.Agents.renameOwn(), func() {})
	set(c.fixCoding(), func() {})
	set(c.RunCommands.fix(), func() {}) // PROTOCOL 57
	set(c.Look.fix(), func() {})        // PROTOCOL 69
	set(c.fixLooks(), func() {})        // PROTOCOL 69.1
	set(c.GlassShell.fix(), func() {})  // PROTOCOL 70
	set(c.AdbPath != "" && !adb.ValidConfigPath(c.AdbPath, runtime.GOOS), func() { c.AdbPath = "" })
	for id, ep := range c.Adb {
		set(id == "" || len(id) > maxDeviceIDLen || !adb.ValidSerial(ep), func() { delete(c.Adb, id) })
	}
	for id := range c.Adb {
		if len(c.Adb) <= MaxAdbPhones {
			break
		}
		set(true, func() { delete(c.Adb, id) })
	}
	for id, v := range c.PhoneVia { // PROTOCOL 52.2
		set(id == "" || len(id) > maxDeviceIDLen || (v != PhoneViaApp && v != PhoneViaAdb), func() { delete(c.PhoneVia, id) })
	}
	for id := range c.PhoneVia {
		if len(c.PhoneVia) <= MaxSharePlaces {
			break
		}
		set(true, func() { delete(c.PhoneVia, id) })
	}
	return changed
}

// fix validates the island settings in place and reports whether anything changed: a zero snooze is no
// snooze, the hidden-for list is deduplicated, trimmed and capped, an unusable position is dropped, an unknown
// opening style or side is the default, the design is always one of Designs (DesignName), and every choice of the
// look is set (fixLook).
func (i *Island) fix() (changed bool) {
	if i.SnoozeUntil != nil && i.SnoozeUntil.IsZero() {
		i.SnoozeUntil, changed = nil, true
	}
	if i.SnoozedDevices == nil {
		i.SnoozedDevices = []string{}
	}
	ids := make([]string, 0, len(i.SnoozedDevices))
	for _, id := range i.SnoozedDevices {
		id = strings.TrimSpace(id)
		if id != "" && len(id) <= maxDeviceIDLen && !slices.Contains(ids, id) && len(ids) < MaxSnoozedDevices {
			ids = append(ids, id)
		}
	}
	if !slices.Equal(ids, i.SnoozedDevices) {
		i.SnoozedDevices, changed = ids, true
	}
	if p := i.Pos; p != nil && !ValidIslandPos(*p) {
		i.Pos, changed = nil, true
	}
	if !ValidHideAfter(i.HideAfter, MinHideAfter) {
		i.HideAfter, changed = DefaultHideAfter, true
	}
	if !ValidHideAfter(i.CallHideAfter, MinCallHideAfter) {
		i.CallHideAfter, changed = 0, true
	}
	if !ValidOpening(i.Opening) {
		i.Opening, changed = DefaultOpening, true
	}
	if !ValidSide(i.Side) {
		i.Side, changed = DefaultSide, true
	}
	if !ValidWidth(i.Width) {
		i.Width, changed = DefaultWidth, true
	}
	if i.Layout != "" && !ValidLayout(i.Layout) {
		i.Layout, changed = "", true
	}
	if !ValidDesign(i.Design) {
		i.Design, changed = i.DesignName(), true
	}
	if i.fixLook(islandOS) {
		changed = true
	}
	if i.BatteryRingAt != "" && !ValidRingPlace(i.BatteryRingAt) {
		i.BatteryRingAt, changed = RingTaskbar, true
	}
	return changed
}

// ValidHideAfter: 0 (keep showing) or min..MaxHideAfter seconds.
func ValidHideAfter(sec, min int) bool { return sec == 0 || sec >= min && sec <= MaxHideAfter }

// ValidIslandPos: a monitor name of at most 64 bytes and both fractions within 0..1.
func ValidIslandPos(p IslandPos) bool {
	in01 := func(f float64) bool { return f >= 0 && f <= 1 } // false for NaN
	return len(p.Monitor) <= maxMonitorLen && in01(p.X) && in01(p.Y)
}

func (c Config) clone() Config {
	out := c
	out.Overrides = make(map[string]Override, len(c.Overrides))
	for k, v := range c.Overrides {
		if v.Wake != nil {
			w := *v.Wake
			v.Wake = &w
		}
		out.Overrides[k] = v
	}
	out.Looks = maps.Clone(c.Looks)
	out.Manual = append([]Manual{}, c.Manual...)
	out.Commands = make([]Command, len(c.Commands))
	for i, cmd := range c.Commands {
		cmd.Args = append([]string{}, cmd.Args...)
		out.Commands[i] = cmd
	}
	out.Scenes = make([]model.Scene, len(c.Scenes))
	for i, sc := range c.Scenes {
		sc.Steps = slices.Clone(sc.Steps)
		for j, st := range sc.Steps {
			if st.Value != nil {
				v := *st.Value
				sc.Steps[j].Value = &v
			}
		}
		out.Scenes[i] = sc
	}
	out.RunCommands.List = slices.Clone(c.RunCommands.List)
	out.TrustTags = slices.Clone(c.TrustTags)
	out.IslandSites = c.IslandSites.clone()
	out.HomeShortcuts = slices.Clone(c.HomeShortcuts)
	out.Island.SnoozedDevices = slices.Clone(c.Island.SnoozedDevices)
	out.PCShots.Targets = slices.Clone(c.PCShots.Targets)
	out.ShareMouse.Places = slices.Clone(c.ShareMouse.Places)
	out.ShareMouse.Spots = slices.Clone(c.ShareMouse.Spots)
	out.ShareMouse.Layouts = slices.Clone(c.ShareMouse.Layouts) // (a layout's displays are never changed in place)
	out.ShareMouse.Sound = slices.Clone(c.ShareMouse.Sound)
	out.ShareMouse.Dim = maps.Clone(c.ShareMouse.Dim)
	out.ShareMouse.SoundVol = maps.Clone(c.ShareMouse.SoundVol)
	out.ShareMouse.Admin = maps.Clone(c.ShareMouse.Admin) // the keys' bytes are never changed in place
	if c.Island.SnoozeUntil != nil {
		u := *c.Island.SnoozeUntil
		out.Island.SnoozeUntil = &u
	}
	if c.Island.Pos != nil {
		p := *c.Island.Pos
		out.Island.Pos = &p
	}
	out.LAN.Networks = slices.Clone(c.LAN.Networks)
	out.LAN.NotHome = slices.Clone(c.LAN.NotHome)
	out.LAN.Carried = slices.Clone(c.LAN.Carried)
	out.Adb = maps.Clone(c.Adb)
	out.PhoneVia = maps.Clone(c.PhoneVia)
	out.Devices = make([]Device, len(c.Devices))
	for i, d := range c.Devices {
		d.Perms = maps.Clone(d.Perms)
		if d.Push != nil {
			p := *d.Push
			p.Kinds = slices.Clone(p.Kinds)
			d.Push = &p
		}
		out.Devices[i] = d
	}
	out.Rules = CloneRules(c.Rules)                        // PROTOCOL 26
	out.MeetingRoutines = CloneRoutines(c.MeetingRoutines) // PROTOCOL 66
	// PROTOCOL 25
	out.DND, out.Island.Meetings = c.DND.clone(), cloneBool(c.Island.Meetings)
	out.Popups.Apps = slices.Clone(c.Popups.Apps) // PROTOCOL 33
	out.Popups.Quiet = c.Popups.Quiet.clone()
	out.Agents.Quiet, out.Agents.Muted = c.Agents.Quiet.clone(), slices.Clone(c.Agents.Muted)
	if c.AgentLink != nil {
		l := *c.AgentLink
		out.AgentLink = &l
	}
	out.RemoteAgents = slices.Clone(c.RemoteAgents) // PROTOCOL 46
	out.Island.TimerPill = cloneBool(c.Island.TimerPill)
	out.Island.BatteryRing, out.Island.FloatShortcuts = cloneBool(c.Island.BatteryRing), cloneBool(c.Island.FloatShortcuts)
	out.Island.ListenButtons = cloneBool(c.Island.ListenButtons)
	out.Island.FloatStatus = cloneBool(c.Island.FloatStatus)
	// PROTOCOL 49: the lists are edited in Update (a learned phrase replaces an older one)
	out.Voice.Aliases, out.Voice.Off = slices.Clone(c.Voice.Aliases), slices.Clone(c.Voice.Off)
	out.Voice.Custom = slices.Clone(c.Voice.Custom)
	out.Voice.Languages = slices.Clone(c.Voice.Languages)
	out.Voice.Mid = cloneBool(c.Voice.Mid)
	// PROTOCOL 49.7
	out.Voice.Claude = c.Voice.Claude.clone()
	out.Voice.Work = c.Voice.Work.clone()
	out.CodingMode = c.CodingMode.Clone()
	if c.MeetingWake != nil { // PROTOCOL 39
		w := *c.MeetingWake
		w.WorkWords = slices.Clone(w.WorkWords)
		out.MeetingWake = &w
	}
	return out
}

// fixCoding fills Coding mode's settings (all of them when there are none) and sets each bad value back to its
// default; it reports whether anything changed.
func (c *Config) fixCoding() bool {
	if c.CodingMode.IsZero() {
		c.CodingMode = codingmode.Defaults()
		return true
	}
	fixed, problems := codingmode.Validate(c.CodingMode)
	c.CodingMode = fixed
	return len(problems) > 0
}

// NormalizeKey strips dashes and whitespace and uppercases (the network key of versions before PROTOCOL 19).
func NormalizeKey(k string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, k))
}

// RandomHex returns 2n lowercase hex chars.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// SetupBar is Home's "Set up Orbit" bar (docs/ONBOARDING.md 5). Done: finished with Done, it never opens by itself
// again (Home's count chip still opens it). Later: put away with Later, until the chip opens it. Seen: the shown
// features (lib/shared/features.json "shownFeatures") already decided there, so it resumes at the first one that
// isn't (at most MaxSetupSeen).
type SetupBar struct {
	Done  bool     `json:"done,omitempty"`
	Later bool     `json:"later,omitempty"`
	Seen  []string `json:"seen,omitempty"`
}

// MaxSetupSeen caps SetupBar.Seen.
const MaxSetupSeen = 64
