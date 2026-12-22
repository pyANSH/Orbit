// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"slices"
	"strings"

	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/music"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// settingForbid are the settings the file never has, in either direction, by the start of their name, and why. Anything
// else that isn't in settingKeys is simply unknown.
var settingForbid = []struct{ prefix, why string }{
	{"id", whySecret}, {"name", whyThisPC}, {"kind", whyThisPC}, {"port", whyThisPC}, {"tailscale", whyPath}, {"defaults", whyThisPC},
	{"token", whySecret}, {"key", whySecret}, {"secret", whySecret}, {"password", whySecret}, {"agentLink", whySecret}, {"remoteAgents", whySecret},
	{"devices", whyAccess}, {"overrides", whyAccess}, {"manual", whyAccess}, {"trustTags", whyAccess}, {"permissions", whyAccess}, {"pairing", whyAccess},
	{"lanAuto", whyAccess}, {"lan", whyAccess}, {"bluetooth", whyAccess}, {"walkAwayLock", whyAccess}, {"network", whyAccess}, {"fullAccess", whyAccess},
	{"lock", whyAccess}, {"appLock", whyAccess}, {"screenAdmin", whyAccess}, {"screen", whyAccess}, {"agents.readNotifications", whyAccess},
	{"update", whyAccess}, {"commands", whyRuns}, {"runCommands", whyRuns}, {"features.commands", whyRuns}, {"voice.custom", whyRuns},
	{"voice.claude.mcp", whyRuns}, {"voice.claude.where", whyPath}, {"voice.claude.distro", whyPath}, {"voice.claude.wslDir", whyPath},
	{"voice.claude.dir", whyPath}, {"coding.profile.elevate", whyRuns}, {"coding.meter.tuya", whySecret}, {"rules", whyRuns}, {"scenes", whyRuns},
	{"adb", whyPath}, {"phoneVia", whyPath}, {"vault.dir", whyPath}, {"screenshots.folder", whyPath}, {"filesFolder", whyPath}, {"files.folder", whyPath}, {"home", whySecret},
	{"voice.work", whyAccess}, {"voice.mic", whyThisPC}, {"control.monitor", whyThisPC}, {"deskClock.monitor", whyThisPC}, {"island.pos", whyThisPC},
	// what lets another device see or control this PC
	{"shareMouse.accept", whyControl}, {"features.screen", whyControl}, {"features.remote", whyControl}, {"features.sharemouse", whyControl},
	{"shareMouse.places", whyThisPC}, {"shareMouse.spots", whyThisPC}, {"shareMouse.layouts", whyThisPC}, {"shareMouse.sound", whyThisPC},
	{"shareMouse.soundVol", whyThisPC}, {"shareMouse.admin", whySecret}, {"shareMouse.micOff", whyControl},
}

const (
	whySecret  = "ids, keys and passwords are never in this file"
	whyAccess  = "who may use this PC is set in Orbithread only, never from a file"
	whyControl = "what lets another device see or control this PC is turned on in Orbithread only, never from a file"
	whyRuns    = "nothing that runs programs is taken from a file"
	whyPath    = "programs and folders are set in Orbithread only"
	whyThisPC  = "it belongs to one computer: set it in Orbithread"
	whyWhat    = "Orbithread has no setting with that name"
)

// settingForbidden is why key isn't taken.
func settingForbidden(key string) string {
	for _, f := range settingForbid {
		if rest, ok := strings.CutPrefix(strings.ToLower(key), strings.ToLower(f.prefix)); ok && (rest == "" || rest[0] == '.') {
			return f.why
		}
	}
	return whyWhat
}

type (
	settingGet  = func(c config.Config) any
	settingHas  = func(s *Server, c config.Config, v any) string
	settingKeyF = func(k *settingKey)
)

// The rows of settingKeys: the name, the handler and the place in its body, then what it does.
func setBoolKey(key, group, path, doc string, get func(c config.Config) bool, more ...settingKeyF) settingKey {
	return setKey(key, group, path, "bool", doc, func(c config.Config) any { return get(c) }, more...)
}

func setIntKey(key, group, path, doc string, get func(c config.Config) int, more ...settingKeyF) settingKey {
	return setKey(key, group, path, "int", doc, func(c config.Config) any { return get(c) }, more...)
}

func setTextKey(key, group, path, doc string, vals []string, get func(c config.Config) string, more ...settingKeyF) settingKey {
	k := setKey(key, group, path, "text", doc, func(c config.Config) any { return get(c) }, more...)
	k.vals = vals
	return k
}

func setListKey(key, group, path, doc string, vals []string, get func(c config.Config) []string, more ...settingKeyF) settingKey {
	k := setKey(key, group, path, "list", doc, func(c config.Config) any { return append([]string{}, get(c)...) }, more...)
	k.vals = vals
	return k
}

func setKey(key, group, path, kind, doc string, get settingGet, more ...settingKeyF) settingKey {
	k := settingKey{key: key, group: group, path: path, kind: kind, doc: doc, get: func(_ *Server, c config.Config) any { return get(c) }}
	for _, f := range more {
		f(&k)
	}
	return k
}

func has(f settingHas) settingKeyF { return func(k *settingKey) { k.here = f } }

// shellKey is a setting the desktop part keeps (this PC's shortcuts).
func shellKey(key, path, kind, doc string, get func(st ShellState) any, ids func() []platform.LauncherKey) settingKey {
	return settingKey{key: key, group: "shell", path: path, kind: kind, doc: doc, apart: true,
		get: func(s *Server, _ config.Config) any { return get(s.opt.Shell.State()) },
		here: func(s *Server, _ config.Config, v any) string {
			if s.opt.Shell == nil || (ids != nil && len(ids()) == 0) {
				return "this PC has no such shortcut"
			}
			return notKeyHere(v, ids)
		}}
}

// notKeyHere: each system has its own shortcuts, so one from another computer's file is left out rather than wrong.
func notKeyHere(v any, ids func() []platform.LauncherKey) string {
	if id, ok := v.(string); ok && id != "" && ids != nil && !slices.ContainsFunc(ids(), func(k platform.LauncherKey) bool { return k.ID == id }) {
		return "this PC has no shortcut " + id
	}
	return ""
}

func launcherKeys() []platform.LauncherKey { return platform.LauncherKeys }
func actionKeys(action string) func() []platform.LauncherKey {
	return func() []platform.LauncherKey { return platform.ActionKeys[action] }
}

// What a switch needs on this PC before it can be turned on.
func needsMic(_ *Server, c config.Config, v any) string {
	if on, _ := v.(bool); on && c.Voice.Mic == "" {
		return "choose a microphone in Orbithread first"
	} else if on && !voiceSupported() {
		return "this PC can't do that"
	}
	return ""
}

func needsVoice(_ *Server, _ config.Config, v any) string {
	if on, _ := v.(bool); on && !voiceSupported() {
		return "this PC can't do that"
	}
	return ""
}

func needsDictation(s *Server, c config.Config, v any) string {
	if !s.dictView().Supported {
		return "this PC has no dictation"
	}
	return needsMic(s, c, v)
}

func dictShortcut(s *Server, c config.Config, v any) string {
	if why := needsDictation(s, c, nil); why != "" {
		return why
	}
	if id, _ := v.(string); id != "" {
		if _, ok := dictKeyOf(id); !ok {
			return "this PC has no shortcut " + id
		}
	}
	return ""
}

func dictModel(s *Server, c config.Config, v any) string {
	if why := needsDictation(s, c, nil); why != "" {
		return why
	}
	if id, _ := v.(string); slices.Contains(config.SpeechModels, id) {
		return dictSpeechWhyNot(id)
	}
	return ""
}

func needsMusic(_ *Server, _ config.Config, _ any) string {
	if !musicSupported() {
		return "this PC has no music screen"
	}
	return ""
}

func needsDesk(_ *Server, _ config.Config, _ any) string {
	if !deskSupport() {
		return "this PC has no desktop clock"
	}
	return ""
}

func lay(get func(l config.ControlLayout) any) settingGet {
	return func(c config.Config) any { return get(controlLayoutOf(c)) }
}

func withEmpty(vals []string) []string { return append([]string{""}, vals...) }

const (
	docModel    = `Claude's model: an alias ("haiku", "sonnet", "opus") or a model's full name.`
	docPrograms = "Program names, * allowed."
)

// settingKeys is the whole settings file: nothing that isn't here is read or written. A new setting of the dashboard is
// added here too, unless settingForbid's reasons speak against it.
var settingKeys = slices.Concat([]settingKey{
	// General and look
	setBoolKey("autostart", "config", "autostart", "Orbithread starts when I sign in to this PC.", func(c config.Config) bool { return c.Autostart }),
	setBoolKey("notify", "config", "notify", "Notifications from my phone also show on this PC.", func(c config.Config) bool { return c.Notify }),
	setBoolKey("location", "config", "location", "A laptop tells my other devices where it is.", func(c config.Config) bool { return c.Location }),
	setIntKey("chargeLimit", "config", "chargeLimit", "Laptops: say when to unplug, at this battery level: 50 to 100, or 0 for never.", func(c config.Config) int { return c.ChargeLimit }),
	setBoolKey("leftHomeNotice", "config", "leftHomeNotice", "Tell me when one of my phones leaves home.", func(c config.Config) bool { return c.LeftHomeNotice }),
	setTextKey("theme.mode", "config", "theme.mode", "Orbithread's look: as the system, dark or light.", config.ThemeModes, func(c config.Config) string { return cmp.Or(c.Theme.Mode, "system") }),
	setTextKey("theme.palette", "config", "theme.palette", "Orbithread's colour.", config.ThemePalettes, func(c config.Config) string { return cmp.Or(c.Theme.Palette, "mono") }),
	setBoolKey("iosPush", "config", "labs.iosPush", "Push to an iPhone while Orbithread isn't open on it.", func(c config.Config) bool { return c.Labs.IOSPush }),
	setBoolKey("downloads.watch", "devflow", "watchDownloads", "Tell me when a long download is done.", func(c config.Config) bool { return c.WatchDownloads }),

	// Notifications and Do Not Disturb
	setTextKey("popups.mode", "config", "popups.mode", "Which notifications from my phone pop up here: the important ones, all or none.", []string{config.PopupsImportant, config.PopupsAll, config.PopupsNone}, func(c config.Config) string { return c.Popups.Policy() }),
	setListKey("popups.apps", "config", "popups.apps", `Android apps that always pop up, by package ("com.whatsapp"; "sms" for texts).`, nil, func(c config.Config) []string { return c.Popups.Apps }),
	setBoolKey("popups.inOrbitOnly", "config", "popups.inOrbitOnly", "My phone's notifications stay inside Orbithread, except those apps, texts, calls and codes.", func(c config.Config) bool { return c.Popups.InOrbitOnly }),
	setBoolKey("popups.quiet.hours", "config", "popups.quiet.hours", "Quiet hours: nothing pops up between the two times, every day.", func(c config.Config) bool { return c.Popups.Quiet.Hours }),
	setTextKey("popups.quiet.from", "config", "popups.quiet.from", `They begin, like "22:00".`, nil, func(c config.Config) string { return cmp.Or(c.Popups.Quiet.From, config.QuietFrom) }),
	setTextKey("popups.quiet.to", "config", "popups.quiet.to", `They end, like "07:00".`, nil, func(c config.Config) string { return cmp.Or(c.Popups.Quiet.To, config.QuietTo) }),
	setBoolKey("dnd.sync", "config", "sync.dnd", "Do Not Disturb turned on or off on one of my devices is on or off on all of them.", func(c config.Config) bool { return c.Sync.DND }),
	setTextKey("dnd.calls", "config", "dnd.calls", "Whose calls get through Do Not Disturb.", []string{config.CallsAll, config.CallsStarred, config.CallsNone}, func(c config.Config) string { return cmp.Or(c.DND.Calls, config.CallsAll) }),
	setBoolKey("dnd.repeatCallers", "config", "dnd.repeatCallers", "A second call within 3 minutes gets through Do Not Disturb.", func(c config.Config) bool { return c.DND.RepeatCallers == nil || *c.DND.RepeatCallers }),
	setListKey("dnd.apps", "config", "dnd.allowApps", "Android apps that get through Do Not Disturb, by package.", nil, func(c config.Config) []string { return c.DND.AllowApps }),

	// Clipboard, screenshots, the shared mouse
	setBoolKey("clipboard.sync", "config", "clipboardSync", "What I copy on one device can be pasted on the others.", func(c config.Config) bool { return c.ClipboardSync }),
	setBoolKey("clipboard.images", "clips", "images", "Pictures too.", func(c config.Config) bool { return !c.ClipImagesOff }),
	setBoolKey("clipboard.history", "clips", "history", "Orbithread keeps what I copied lately. Off also forgets it.", func(c config.Config) bool { return !c.ClipHistoryOff }),
	setBoolKey("clipboard.codes", "clips", "otpIsland", "Sign-in codes from my phone show on the island, ready to copy.", func(c config.Config) bool { return !c.OtpIslandOff }),
	setBoolKey("screenshots.fromPC", "pcshots", "on", "A screenshot taken here goes to my other devices' clipboards.", func(c config.Config) bool { return c.PCShots.On }),
	setBoolKey("screenshots.fromPhone", "screenshots", "on", "Screenshots taken on my phone come to this PC.", func(c config.Config) bool { return !c.Screenshots.Off }),
	setBoolKey("screenshots.copy", "screenshots", "clipboard", "They go on this PC's clipboard.", func(c config.Config) bool { return !c.Screenshots.NoClipboard }),
	setBoolKey("screenshots.save", "screenshots", "save", "They are saved as files on this PC.", func(c config.Config) bool { return !c.Screenshots.NoSave }),
	setBoolKey("shareMouse.clipboard", "sharemouse", "clipboard", "Copy on one PC and paste on the other while the mouse is shared.", func(c config.Config) bool { return c.ShareMouse.Clipboard }),
	setBoolKey("shareMouse.brightness", "sharemouse", "bright", "The brightness keys work on the screen the mouse is on.", func(c config.Config) bool { return !c.ShareMouse.BrightOff }),

	// The island
	setBoolKey("island.media", "config", "island.media", "The island, the small panel at the top of the screen, shows (music, calls, timers, agents).", func(c config.Config) bool { return c.Island.Media }),
	setBoolKey("island.mediaSync", "config", "sync.media", "Music controls for what plays on my other devices.", func(c config.Config) bool { return c.Sync.Media }),
	setBoolKey("island.thisPc", "config", "island.thisPc", "What plays on this PC is on it too.", func(c config.Config) bool { return c.Island.ThisPC }),
	setBoolKey("island.bar", "config", "island.bar", "A thin line stays at the edge while the island has nothing to show. Off: nothing shows at rest.", func(c config.Config) bool { return c.Island.Bar }),
	setBoolKey("island.reveal", "config", "island.reveal", "It opens when the mouse touches the screen's edge there.", func(c config.Config) bool { return c.Island.Reveal }),
	setBoolKey("island.popUp", "config", "island.popUp", "It opens by itself when something new happens.", func(c config.Config) bool { return c.Island.PopUp }),
	setIntKey("island.hideAfter", "config", "island.hideAfter", "Seconds until it tucks away: 3 to 60, or 0 for never.", func(c config.Config) int { return c.Island.HideAfter }),
	setIntKey("island.callHideAfter", "config", "island.callHideAfter", "The same during a call: 5 to 60, or 0 for never.", func(c config.Config) int { return c.Island.CallHideAfter }),
	setTextKey("island.side", "config", "island.side", "Where on the screen's top edge it is.", config.Sides, func(c config.Config) string { return c.Island.Side }),
	setTextKey("island.width", "config", "island.width", "How wide it opens.", config.Widths, func(c config.Config) string { return cmp.Or(c.Island.Width, config.Widths[0]) }),
	setTextKey("island.opening", "config", "island.opening", "How it opens.", config.Openings, func(c config.Config) string { return c.Island.Opening }),
	setTextKey("island.rest", "config", "island.rest", "What it looks like at rest.", config.Rests, func(c config.Config) string { return c.Island.Look().Rest }),
	setTextKey("island.player", "config", "island.player", "How music looks on it.", config.Players, func(c config.Config) string { return c.Island.Look().Player }),
	setTextKey("island.background", "config", "island.background", "Its background.", config.Backgrounds, func(c config.Config) string { return c.Island.Look().Background }),
	setTextKey("island.outline", "config", "island.outline", "Its outline.", config.Outlines, func(c config.Config) string { return c.Island.Look().Outline }),
	setTextKey("island.corners", "config", "island.corners", "Its corners.", config.CornerStyles, func(c config.Config) string { return c.Island.Look().Corners }),
	setTextKey("island.shortcutStyle", "config", "island.shortcutStyle", "How its shortcuts look.", config.ShortcutStyles, func(c config.Config) string {
		if c.Island.Look().Tiles {
			return platform.ShortcutTiles
		}
		return config.ShortcutStyles[slices.IndexFunc(config.ShortcutStyles, func(s string) bool { return s != platform.ShortcutTiles })]
	}),
	setTextKey("island.accent", "config", "island.accent", `Its colour, like "#4f8cff"; "" is Orbithread's own.`, nil, func(c config.Config) string { return c.Island.Accent }),
	setBoolKey("island.shortcuts", "config", "island.shortcuts", "My shortcuts are on it.", func(c config.Config) bool { return c.Island.Shortcuts }),
	setBoolKey("island.floatShortcuts", "config", "island.floatShortcuts", "… in a pill of their own beside it.", func(c config.Config) bool { return c.Island.FloatShortcutsOn() }),
	setBoolKey("island.floatStatus", "config", "island.floatStatus", "What is on (a recording, a timer) has a pill of its own beside it.", func(c config.Config) bool { return c.Island.FloatStatusOn() }),
	setBoolKey("island.showTime", "config", "island.showTime", "The line at rest shows the time.", func(c config.Config) bool { return c.Island.ShowTime }),
	setBoolKey("island.showDate", "config", "island.showDate", "… and the date.", func(c config.Config) bool { return c.Island.ShowDate }),
	setBoolKey("island.batteryRing", "config", "island.batteryRing", "A small ring shows my phone's battery.", func(c config.Config) bool { return c.Island.BatteryRingOn() }),
	setTextKey("island.batteryRingAt", "config", "island.batteryRingAt", "Where the ring is.", config.RingPlaces, func(c config.Config) string { return c.Island.BatteryRingPlace() }),
	setBoolKey("island.timerPill", "config", "island.timerPill", "A running timer shows on it.", func(c config.Config) bool { return c.Island.TimerPillOn() }),
	setBoolKey("island.meetings", "config", "island.meetings", "The next meeting shows on it.", func(c config.Config) bool { return c.Island.MeetingsOn() }),
	setIntKey("island.meetingLead", "config", "island.meetingLead", "… this many minutes before: 1 to 15.", func(c config.Config) int { return c.Island.Lead() }),
	setBoolKey("island.listenButtons", "config", "island.listenButtons", "Buttons to listen to and record a meeting are on it.", func(c config.Config) bool { return c.Island.ListenButtonsOn() }),
	setTextKey("island.answerStay", "config", "island.answerStay", "How long Claude's answer stays: until it's read, or until I close it.", config.AnswerStays, func(c config.Config) string { return cmp.Or(c.Island.AnswerStay, config.AnswerStays[0]) }),
	setBoolKey("island.inShare", "config", "island.inShare", "It shows in screen shares and recordings: while an app shares this screen, only as a small icon.", func(c config.Config) bool { return c.Island.InShare }),

	// Notes
	setBoolKey("notes.sync", "vault", "sync", "Notes are the same on all my PCs.", func(c config.Config) bool { return !c.Vault.SyncOff }),
	setIntKey("notes.checklistDays", "vault", "checklistDays", "Keep checklists this many days: 1, 3, 7 or 30, or 0 until I delete them.", func(c config.Config) int { return c.Vault.KeepChecklists() }),

	// AI agents
	setBoolKey("agents.calls", "agents", "calls", "AI agents may call my phone when they need me.", func(c config.Config) bool { return !c.AgentCalls.Off }),
	setBoolKey("agents.priorityCalls", "agents", "priority", "Their important calls ring through Silent and Do Not Disturb.", func(c config.Config) bool { return !c.AgentCalls.PriorityOff }),
	setBoolKey("agents.alarm", "agents", "bypass", "A call I miss rings again every 2 minutes, up to 5 times, as an alarm.", func(c config.Config) bool { return c.AgentCalls.Bypass }),
	setTextKey("agents.pace", "agents", "pace", "How often they may call.", []string{config.PaceRarely, "normal", config.PaceOften}, func(c config.Config) string { return paceName(c.AgentCalls.Pace) }),
	setBoolKey("agents.quiet.hours", "agents", "quiet.hours", "Quiet hours for agents: their messages wait in the inbox between the two times.", func(c config.Config) bool { return c.Agents.Quiet.Hours }),
	setTextKey("agents.quiet.from", "agents", "quiet.from", `They begin, like "22:00".`, nil, func(c config.Config) string { return cmp.Or(c.Agents.Quiet.From, config.QuietFrom) }),
	setTextKey("agents.quiet.to", "agents", "quiet.to", `They end, like "07:00".`, nil, func(c config.Config) string { return cmp.Or(c.Agents.Quiet.To, config.QuietTo) }),
	setBoolKey("agents.quietPriority", "agents", "quietPriority", "An important call still gets through them.", func(c config.Config) bool { return !c.Agents.QuietPriorityOff }),
	setListKey("agents.muted", "agents", "muted", "Agents that only ever write to the inbox, by name.", nil, func(c config.Config) []string { return c.Agents.Muted }),
	setBoolKey("agents.fullPage", "agents", "fullPage", "Their alerts and calls open Orbithread's window over everything.", func(c config.Config) bool { return c.Agents.FullPage }),
	setKey("agents.ladder", "agents", "ladder", "json", `How far a message may go, by how urgent it is: {"": {"low": "island", "normal": "notify", "urgent": "ring"}}; "" is every agent, a name that one; each step "island", "notify" or "ring". {} is Orbithread's own way.`, func(c config.Config) any {
		if c.Agents.Ladder == nil {
			return map[string]config.Ladder{}
		}
		return c.Agents.Ladder
	}),
	setBoolKey("agents.tellWhenAway", "agents", "presencePush", "Agents are told when I leave this PC and come back.", func(c config.Config) bool { return !c.Agents.PresencePushOff }),
	setBoolKey("agents.morningCard", "agents", "morning", "One card after the quiet hours, when I'm back: what agents finished, what failed and what waits for me.", func(c config.Config) bool { return !c.Agents.MorningOff }),
	setBoolKey("agents.writeToSessions", "agents", "talk", "I can write to an agent's session from here, and from devices I allow to.", func(c config.Config) bool { return c.Agents.Talk }),
	setBoolKey("agents.showChanges", "agents", "content", "A session shows its code changes, command output and replies. Kept in memory only.", func(c config.Config) bool { return c.Agents.Content }),
	setTextKey("agents.digestAt", "agents", "digestAt", `When the day's reports come as one summary, like "08:00", or "off".`, nil, digestAtView),
	setBoolKey("agents.quietInGames", "agents", "gaming.auto", "Only important calls get through while a full-screen game runs.", func(c config.Config) bool { return c.Agents.Gaming.Auto }),

	// Voice
	setBoolKey("voice.enabled", "voice", "enabled", `Voice commands: this PC listens for "Orbit, …".`, func(c config.Config) bool { return c.Voice.Enabled }, has(needsMic)),
	setTextKey("voice.listen", "voice", "listen", "It listens all the time, or only when asked to.", []string{"live", "demand"}, func(c config.Config) string {
		if c.Voice.Live() {
			return "live"
		}
		return "demand"
	}),
	setBoolKey("voice.mid", "voice", "mid", `"Orbit, …" also counts in the middle of a sentence.`, func(c config.Config) bool { return c.Voice.MidOn() }),
	setBoolKey("voice.allowSleep", "voice", "allowSleep", "This PC may be put to sleep by voice.", func(c config.Config) bool { return c.Voice.AllowSleep }),
	setListKey("voice.languages", "voice", "languages", "The languages I speak to Orbithread, at most 8, by code. Anything but English needs the speech model whisper-turbo or whisper-large.", langIDs(), func(c config.Config) []string { return c.Voice.Langs() }),
	setTextKey("voice.model", "voice", "model", "The speech model: light is quickest, whisper-large the most careful and slowest.", config.SpeechModels, func(c config.Config) string { return c.Voice.Speech() }),
	setListKey("voice.off", "voice", "off", "Voice commands that are turned off.", voiceIntents(), func(c config.Config) []string { return c.Voice.Off }),
	setTextKey("voice.shortcutOpens", "voicekey", "launcher", "What the quick search shortcut does: opens the search box, or listens for one sentence.", []string{"search", "voice"}, func(c config.Config) string {
		if c.Voice.LauncherListens() {
			return "voice"
		}
		return "search"
	}, has(func(s *Server, c config.Config, v any) string { return needsMic(s, c, v == "voice") })),
	setBoolKey("voice.fallback", "voicekey", "fallback", "What Orbithread doesn't understand goes to Claude.", func(c config.Config) bool { return c.Voice.Fallback.On }, has(needsVoice)),
	setTextKey("voice.fallbackModel", "voicekey", "fallbackModel", docModel, nil, func(c config.Config) string { return c.Voice.FallbackModel() }),

	// Asking Claude
	setBoolKey("voice.claude.enabled", "voice", "claude.enabled", `"Orbit, ask Claude …" works on this PC (with Claude Code).`, func(c config.Config) bool { return c.Voice.Claude.Enabled }, has(needsVoice)),
	setTextKey("voice.claude.model", "voice", "claude.model", docModel, nil, func(c config.Config) string { return c.Voice.AskModel() }),
	setBoolKey("voice.claude.followUp", "voice", "claude.followUp", "After an answer it listens for another question.", func(c config.Config) bool { return c.Voice.Claude.FollowUpOn() }),
	setBoolKey("voice.claude.speak", "voice", "claude.speak", "Answers are read aloud.", func(c config.Config) bool { return c.Voice.Claude.SpeakOn() }),
	setIntKey("voice.claude.speakRate", "voice", "claude.speakRate", "How fast: -5 to 5, 0 is normal.", func(c config.Config) int { return c.Voice.Claude.SpeakRate }),
	setTextKey("voice.claude.speakEngine", "voice", "claude.speakEngine", "With the system's voices or Orbithread's natural one.", []string{config.SpeakWindows, config.SpeakNatural}, func(c config.Config) string {
		if c.Voice.Claude.Natural() {
			return config.SpeakNatural
		}
		return config.SpeakWindows
	}, has(func(_ *Server, _ config.Config, v any) string {
		if v == config.SpeakNatural && !naturalInstalled() {
			return "install the natural voice in Orbithread first"
		}
		return ""
	})),
	setTextKey("voice.claude.speakVoice", "voice", "claude.speakVoice", `The system voice's id; "" is the usual one.`, nil, func(c config.Config) string { return c.Voice.Claude.SpeakVoice },
		has(func(s *Server, _ config.Config, v any) string {
			if id, ok := v.(string); ok && !s.voice().knownVoice(id) {
				return "that voice isn't on this PC"
			}
			return ""
		})),
	setTextKey("voice.claude.naturalVoice", "voice", "claude.naturalVoice", `The natural voice: "F1" to "F5" or "M1" to "M5".`, nil, func(c config.Config) string { return cmp.Or(c.Voice.Claude.NaturalVoice, "F1") }),

	// Meetings
	setTextKey("voice.meeting.auto", "voice", "meeting.autoMode", "When a call starts: nothing, Orbithread asks whether to listen, or it starts by itself.", []string{config.MeetAutoOff, config.MeetAutoAsk, config.MeetAutoStart}, func(c config.Config) string { return c.Voice.Meeting.AutoMode() }),
	setBoolKey("voice.meeting.shortcutAnswers", "voice", "meeting.hotkey", "In a meeting the quick search shortcut suggests an answer.", func(c config.Config) bool { return c.Voice.Meeting.HotkeyOn() }),
	setBoolKey("voice.meeting.record", "voice", "meeting.record", "Meetings are recorded too.", func(c config.Config) bool { return c.Voice.Meeting.Record }),
	setBoolKey("voice.meeting.recordAsks", "voice", "meeting.ask", "… only after I press Start recording.", func(c config.Config) bool { return c.Voice.Meeting.AskOn() }),
	setTextKey("voice.meeting.consent", "voice", "meeting.consent", `The message to copy that tells the others (at most 500 characters); "" is Orbithread's own.`, nil, func(c config.Config) string { return c.Voice.Meeting.Consent }),
	setIntKey("voice.meeting.keepDays", "voice", "meeting.keepDays", "Days until a recording's sound and pictures are deleted: 7, 30 or 90, or -1 for never. Notes stay.", func(c config.Config) int { return c.Voice.Meeting.Keep() }),
	setTextKey("voice.meeting.instructions", "voice", "meeting.instructions", "What Claude should know in meetings: who I am, how I like to answer (at most 4000 characters).", nil, func(c config.Config) string { return c.Voice.Meeting.Instructions }),
	setTextKey("voice.meeting.shots", "voice", "meeting.shots", "Pictures in a recording: of the meeting's window, the whole screen, or none.", []string{config.MeetShotsWindow, config.MeetShotsScreen, config.MeetShotsOff}, func(c config.Config) string { return c.Voice.Meeting.ShotsMode() }),
	setBoolKey("voice.meeting.catchUp", "voice", "meeting.catch", "What was missed is read again after the meeting.", func(c config.Config) bool { return c.Voice.Meeting.CatchOn() }),
	setIntKey("voice.meeting.readers", "voice", "meeting.readers", "How many stretches are read at once afterwards: 0 to 8, 0 lets Orbithread choose.", func(c config.Config) int { return c.Voice.Meeting.Readers }),
	setTextKey("voice.meeting.model", "voicekey", "meetModel", docModel, nil, func(c config.Config) string { return c.Voice.MeetModel() }),
	setTextKey("voice.meeting.speech", "voicekey", "meetSpeech", `The speech model for meetings; "" is the one for commands.`, withEmpty(config.SpeechModels), func(c config.Config) string { return c.Voice.Meeting.Speech }),

	// Dictation
	setBoolKey("dictation.on", "dictation", "on", "I speak and Orbithread types it where the cursor is.", func(c config.Config) bool { return c.Voice.Dictation.On }, has(needsDictation)),
	setTextKey("dictation.hold", "dictation", "hold", `The shortcut to hold while speaking; "" is none.`, nil, func(c config.Config) string { return c.Voice.Dictation.Hold }, has(dictShortcut)),
	setTextKey("dictation.toggle", "dictation", "toggle", `The shortcut to press to start and to stop; "" is none.`, nil, func(c config.Config) string { return c.Voice.Dictation.Toggle }, has(dictShortcut)),
	setTextKey("dictation.language", "dictation", "language", `The language dictations are in; "" is the ones of voice.languages.`, []string{"", config.SpeechEnglish, config.SpeechHindiEnglish}, func(c config.Config) string { return c.Voice.Dictation.Language }, has(dictModel)),
	setTextKey("dictation.speech", "dictation", "speech", `The speech model for dictation; "" is the one for commands.`, withEmpty(config.SpeechModels), func(c config.Config) string { return c.Voice.Dictation.Speech }, has(dictModel)),
	setBoolKey("dictation.clean", "dictation", "clean", "Claude tidies what I said before it is typed.", func(c config.Config) bool { return c.Voice.Dictation.Clean }, has(needsDictation)),
	setTextKey("dictation.cleanModel", "dictation", "cleanModel", docModel, nil, func(c config.Config) string { return c.Voice.CleanModel() }, has(dictModel)),
	setBoolKey("dictation.copy", "dictation", "copy", "What was typed is on the clipboard too.", func(c config.Config) bool { return c.Voice.Dictation.Copy }, has(needsDictation)),
	setBoolKey("dictation.pointer", "dictation", "pointer", "What I say shows next to the mouse pointer.", func(c config.Config) bool { return c.Voice.Dictation.Pointer }, has(needsDictation)),

	// Waking me before meetings
	setIntKey("meetingWake.nudge", "wake", "nudge", `Minutes before a meeting Orbithread asks "Are you ready?": 0 to 120, 0 is never.`, func(c config.Config) int { return c.Wake().Nudge }),
	setIntKey("meetingWake.call", "wake", "call", "Minutes before it calls my phone if I didn't answer: 0 to 120, 0 is never.", func(c config.Config) int { return c.Wake().Call }),
	setIntKey("meetingWake.last", "wake", "last", "Minutes before the last call if I'm still away: 0 to 120, 0 is never.", func(c config.Config) int { return c.Wake().Last }),
	setIntKey("meetingWake.awayAfter", "wake", "awayAfter", "Minutes without mouse or keyboard that count as away: 1 to 60.", func(c config.Config) int { return c.Wake().AwayAfter }),
	setBoolKey("meetingWake.priority", "wake", "priority", "Those calls ring through Silent and Do Not Disturb.", func(c config.Config) bool { return c.Wake().Priority }),
	setBoolKey("meetingWake.workCall", "wake", "workCall", "Work meetings: call straight away.", func(c config.Config) bool { return c.Wake().WorkCall }),
	setListKey("meetingWake.workWords", "wake", "workWords", "Words in a meeting's title that make it work.", nil, func(c config.Config) []string { return c.Wake().WorkWords }),
	setBoolKey("meetingWake.off", "wake", "off", "true turns waking me before meetings off.", func(c config.Config) bool { return c.Wake().Off }),

	// The control screen, the desktop clock, the music screen
	setBoolKey("control.onTop", "control", "onTop", "The control screen is in front of every window, on black; false: behind them all, see-through.", func(c config.Config) bool { return !c.ControlScreen.Behind }),
	setBoolKey("control.enabled", "control", "enabled", "The control screen, a page of controls on a second display, opens when Orbithread starts.", func(c config.Config) bool { return c.ControlScreen.Enabled },
		has(func(_ *Server, c config.Config, v any) string {
			if v == true && c.ControlScreen.Monitor == "" {
				return "choose its display in Orbithread first"
			}
			return ""
		})),
	layoutKey("control.theme", "theme", "text", "Its colours; orbit is the same as Orbithread.", config.ControlThemes, func(l config.ControlLayout) any { return l.Theme }),
	layoutKey("control.accent", "colors.accent", "text", `Its accent colour, like "#4f8cff"; "" is the theme's own.`, nil, func(l config.ControlLayout) any { return l.Colors["accent"] }),
	layoutKey("control.glow", "glow", "bool", "It takes the colour of the music's cover.", nil, func(l config.ControlLayout) any { return l.Glow }),
	layoutKey("control.density", "density", "text", "How large things are on it.", config.ControlDensities, func(l config.ControlLayout) any { return l.Density }),
	layoutKey("control.idleAfter", "idle.after", "int", "Seconds without a touch until it shows the clock: 0 to 86400, 0 is never.", nil, func(l config.ControlLayout) any { return l.Idle.After }),
	layoutKey("control.clock.style", "clock.style", "text", "Its clock.", config.ControlClockStyles, func(l config.ControlLayout) any { return l.Clock.Style }),
	layoutKey("control.clock.seconds", "clock.seconds", "bool", "… with seconds.", nil, func(l config.ControlLayout) any { return l.Clock.Seconds }),
	layoutKey("control.clockOnly", "desk.on", "bool", "The clock fills it, with a few quiet lines around it.", nil, func(l config.ControlLayout) any { return l.Desk.On }),
	layoutKey("control.night.from", "desk.night.from", "int", "The hour it gets dark for the night: 0 to 23.", nil, func(l config.ControlLayout) any { return l.Desk.Night.From }),
	layoutKey("control.night.to", "desk.night.to", "int", "The hour that ends; the same hour twice is never.", nil, func(l config.ControlLayout) any { return l.Desk.Night.To }),
	layoutKey("control.takeover.calls", "takeover.calls", "bool", "A call fills it.", nil, func(l config.ControlLayout) any { return l.Takeover.Calls }),
	layoutKey("control.takeover.agents", "takeover.agents", "bool", "An AI agent's question fills it.", nil, func(l config.ControlLayout) any { return l.Takeover.Agents }),
	layoutKey("control.takeover.notifications", "takeover.notifications", "bool", "A notification fills it.", nil, func(l config.ControlLayout) any { return l.Takeover.Notifications }),
	layoutKey("control.takeover.seconds", "takeover.seconds", "int", "… for this many seconds: 3 to 60.", nil, func(l config.ControlLayout) any { return l.Takeover.Seconds }),
	layoutKey("control.edge.done", "alerts.edge.done", "bool", "Its edge lights when an agent is done.", nil, func(l config.ControlLayout) any { return l.Alerts.Edge.Done }),
	layoutKey("control.edge.turn", "alerts.edge.turn", "bool", "… when it is my turn.", nil, func(l config.ControlLayout) any { return l.Alerts.Edge.Turn }),
	layoutKey("control.edge.caution", "alerts.edge.caution", "bool", "… on a warning.", nil, func(l config.ControlLayout) any { return l.Alerts.Edge.Caution }),
	layoutKey("control.edge.urgent", "alerts.edge.urgent", "bool", "… when it is urgent.", nil, func(l config.ControlLayout) any { return l.Alerts.Edge.Urgent }),
	layoutKey("control.edge.size", "alerts.edge.size", "text", "How wide that light is.", config.ControlEdgeSizes, func(l config.ControlLayout) any { return l.Alerts.Edge.Size }),
	layoutKey("control.sound.done", "alerts.sound.done", "bool", "A sound when an agent is done.", nil, func(l config.ControlLayout) any { return l.Alerts.Sound.Done }),
	layoutKey("control.sound.turn", "alerts.sound.turn", "bool", "… when it is my turn.", nil, func(l config.ControlLayout) any { return l.Alerts.Sound.Turn }),
	layoutKey("control.sound.caution", "alerts.sound.caution", "bool", "… on a warning.", nil, func(l config.ControlLayout) any { return l.Alerts.Sound.Caution }),
	layoutKey("control.sound.urgent", "alerts.sound.urgent", "bool", "… when it is urgent.", nil, func(l config.ControlLayout) any { return l.Alerts.Sound.Urgent }),
	layoutKey("control.sound.set", "alerts.sound.set", "text", "Which sounds.", config.ControlSoundSets, func(l config.ControlLayout) any { return l.Alerts.Sound.Set }),
	layoutKey("control.sound.volume", "alerts.sound.volume", "int", "How loud: 0 to 100.", nil, func(l config.ControlLayout) any { return l.Alerts.Sound.Volume }),
	layoutKey("control.film", "alerts.film", "text", "A short film with them.", config.ControlFilmModes, func(l config.ControlLayout) any { return l.Alerts.Film }),
	setBoolKey("deskClock.enabled", "deskclock", "enabled", "A clock on the desktop, behind the windows.", func(c config.Config) bool { return c.DeskClock.Enabled }, has(needsDesk)),
	setTextKey("deskClock.place", "deskclock", "place", "Where on the display.", config.DeskPlaces, func(c config.Config) string { return cmp.Or(c.DeskClock.Place, config.DeskPlaces[0]) }, has(needsDesk)),
	setTextKey("deskClock.size", "deskclock", "size", "How large.", config.DeskSizes, func(c config.Config) string { return cmp.Or(c.DeskClock.Size, "medium") }, has(needsDesk)),
	setBoolKey("music.enabled", "music", "enabled", "The control screen follows the music that plays on this PC.", func(c config.Config) bool { return c.Music.Enabled }, has(needsMusic)),
	setTextKey("music.mood", "music", "mood", "The mood it shows; auto follows the music.", append([]string{"auto"}, music.Moods...), func(c config.Config) string { return cmp.Or(c.Music.Mood, "auto") }, has(needsMusic)),
	setTextKey("music.control", "music", "control", "The control screen turns into the player while music plays.", []string{"on", "off"}, func(c config.Config) string { return cmp.Or(c.Music.Control, "on") }, has(needsMusic)),

	// Coding mode
	setTextKey("coding.schedule.mode", "coding", "schedule.mode", "Coding mode (the PC saves power while agents work) turns on by itself, only by hand, or never.", []string{codingmode.ModeAuto, codingmode.ModeManual, codingmode.ModeOff}, func(c config.Config) string { return c.CodingMode.Schedule.Mode }),
	setKey("coding.schedule.cheapWindows", "coding", "schedule.cheapWindows", "json", `When power is cheap (auto stays off then): [{"name": "Day", "start": "09:00", "end": "17:00", "days": ["mon", "tue"]}].`, func(c config.Config) any { return c.CodingMode.Schedule.CheapWindows }),
	setTextKey("coding.schedule.autoOnWhen", "coding", "schedule.autoOnWhen", "When auto turns it on.", []string{codingmode.OutsideCheapAndIdle, codingmode.OutsideCheap, codingmode.IdleOnly}, func(c config.Config) string { return c.CodingMode.Schedule.AutoOnWhen }),
	setIntKey("coding.schedule.idleMinutes", "coding", "schedule.idleMinutes", "Minutes without me that count as idle: 1 to 240.", func(c config.Config) int { return c.CodingMode.Schedule.IdleMinutes }),
	setBoolKey("coding.schedule.exitWhenUserActive", "coding", "schedule.exitWhenUserActive", "Auto ends when I'm back.", func(c config.Config) bool { return c.CodingMode.Schedule.ExitWhenUserActive }),
	setBoolKey("coding.profile.powerSaver", "coding", "profile.powerSaver", "It turns on the system's power saver.", func(c config.Config) bool { return c.CodingMode.Profile.PowerSaver }),
	setBoolKey("coding.profile.keepAwake", "coding", "profile.keepAwake", "The PC stays awake in it; the display may sleep.", func(c config.Config) bool { return c.CodingMode.Profile.KeepAwake }),
	setIntKey("coding.profile.screenOffAfterMinutes", "coding", "profile.screenOffAfterMinutes", "Minutes until the display sleeps in it: 0 to 240, 0 leaves it as it is.", func(c config.Config) int { return c.CodingMode.Profile.ScreenOffAfterMinutes }),
	setTextKey("coding.profile.cpuBoost", "coding", "profile.cpuBoost", "The processor's boost in it.", []string{codingmode.BoostOff, codingmode.BoostEfficient, codingmode.BoostOn}, func(c config.Config) string { return c.CodingMode.Profile.CPUBoost }),
	setIntKey("coding.profile.cpuMaxPercent", "coding", "profile.cpuMaxPercent", "The processor's limit in it: 30 to 100 percent.", func(c config.Config) int { return c.CodingMode.Profile.CPUMaxPercent }),
	setBoolKey("coding.efficiency.enabled", "coding", "profile.efficiencyMode.enabled", "Programs in the background run slowly in it.", func(c config.Config) bool { return c.CodingMode.Profile.EfficiencyMode.Enabled }),
	setListKey("coding.efficiency.apps", "coding", "profile.efficiencyMode.apps", "… these. "+docPrograms, nil, func(c config.Config) []string { return c.CodingMode.Profile.EfficiencyMode.Apps }),
	setListKey("coding.efficiency.protect", "coding", "profile.efficiencyMode.protect", "… never these. "+docPrograms, nil, func(c config.Config) []string { return c.CodingMode.Profile.EfficiencyMode.Protect }),
	setListKey("coding.agents.processNames", "coding", "agents.processNames", "Programs that count as coding agents. "+docPrograms, nil, func(c config.Config) []string { return c.CodingMode.Agents.ProcessNames }),
	setBoolKey("coding.agents.heavyRunPrompt", "coding", "agents.heavyRunPrompt", "Orbithread asks before an agent's heavy run.", func(c config.Config) bool { return c.CodingMode.Agents.HeavyRunPrompt }),
	setBoolKey("coding.watchdog.enabled", "coding", "watchdog.enabled", "Tell me when a program keeps the PC busy.", func(c config.Config) bool { return c.CodingMode.Watchdog.Enabled }),
	setIntKey("coding.watchdog.cpuPercent", "coding", "watchdog.cpuPercent", "… over this much of the processor: 1 to 100.", func(c config.Config) int { return c.CodingMode.Watchdog.CPUPercent }),
	setIntKey("coding.watchdog.gpuPercent", "coding", "watchdog.gpuPercent", "… or of the graphics card: 1 to 100.", func(c config.Config) int { return c.CodingMode.Watchdog.GPUPercent }),
	setIntKey("coding.watchdog.sustainedMinutes", "coding", "watchdog.sustainedMinutes", "… for this many minutes: 1 to 240.", func(c config.Config) int { return c.CodingMode.Watchdog.SustainedMinutes }),
	setBoolKey("coding.watchdog.onlyWhenAway", "coding", "watchdog.onlyWhenAway", "… only while I'm away.", func(c config.Config) bool { return c.CodingMode.Watchdog.OnlyWhenAway }),
	setListKey("coding.watchdog.notify", "coding", "watchdog.notify", "Where it tells me.", []string{"island", "phones"}, func(c config.Config) []string { return c.CodingMode.Watchdog.Notify }),
	setListKey("coding.watchdog.ignoreList", "coding", "watchdog.ignoreList", "Programs it doesn't mind. "+docPrograms, nil, func(c config.Config) []string { return c.CodingMode.Watchdog.IgnoreList }),
	setKey("coding.watchdog.cpuFullLoadWatts", "coding", "watchdog.cpuFullLoadWatts", "number", "What the processor draws at full load, in watts: 1 to 2000.", func(c config.Config) any { return c.CodingMode.Watchdog.CPUFullLoadWatts }),
	setBoolKey("coding.autoClose.enabled", "coding", "watchdog.autoKill.enabled", "Such a program is closed by itself, after a warning.", func(c config.Config) bool { return c.CodingMode.Watchdog.AutoKill.Enabled }),
	setBoolKey("coding.autoClose.onlyInAutoMode", "coding", "watchdog.autoKill.onlyInAutoMode", "… only when Coding mode turned on by itself.", func(c config.Config) bool { return c.CodingMode.Watchdog.AutoKill.OnlyInAutoMode }),
	setBoolKey("coding.autoClose.onlyWhenAway", "coding", "watchdog.autoKill.onlyWhenAway", "… only while I'm away.", func(c config.Config) bool { return c.CodingMode.Watchdog.AutoKill.OnlyWhenAway }),
	setIntKey("coding.autoClose.throttleFirstMinutes", "coding", "watchdog.autoKill.throttleFirstMinutes", "Minutes it is only slowed down first: 1 to 60.", func(c config.Config) int { return c.CodingMode.Watchdog.AutoKill.ThrottleFirstMinutes }),
	setIntKey("coding.autoClose.warningSeconds", "coding", "watchdog.autoKill.warningSeconds", "Seconds the warning stays: 10 to 600.", func(c config.Config) int { return c.CodingMode.Watchdog.AutoKill.WarningSeconds }),
	setIntKey("coding.autoClose.graceSeconds", "coding", "watchdog.autoKill.graceSeconds", "Seconds it gets to close: 1 to 120.", func(c config.Config) int { return c.CodingMode.Watchdog.AutoKill.GraceSeconds }),
	setIntKey("coding.autoClose.maxPerHour", "coding", "watchdog.autoKill.maxKillsPerHour", "At most this many an hour: 0 to 20.", func(c config.Config) int { return c.CodingMode.Watchdog.AutoKill.MaxKillsPerHour }),
	setBoolKey("coding.autoClose.orphans", "coding", "watchdog.autoKill.killOrphansOfProtected", "Also what a protected program left behind.", func(c config.Config) bool { return c.CodingMode.Watchdog.AutoKill.KillOrphansOfProtected }),
	setListKey("coding.autoClose.never", "coding", "watchdog.autoKill.neverKill", "Programs never closed. "+docPrograms, nil, func(c config.Config) []string { return c.CodingMode.Watchdog.AutoKill.NeverKill }),
	setBoolKey("coding.nightSleep.enabled", "coding", "nightSleep.enabled", "The PC sleeps once the agents are done.", func(c config.Config) bool { return c.CodingMode.NightSleep.Enabled }),
	setIntKey("coding.nightSleep.afterIdleMinutes", "coding", "nightSleep.afterIdleMinutes", "… after this many idle minutes: 1 to 720.", func(c config.Config) int { return c.CodingMode.NightSleep.AfterIdleMinutes }),
	setBoolKey("coding.nightSleep.onlyWhenNoAgentRunning", "coding", "nightSleep.onlyWhenNoAgentRunning", "… never while one still works.", func(c config.Config) bool { return c.CodingMode.NightSleep.OnlyWhenNoAgentRunning }),
	setBoolKey("coding.meter.enabled", "coding", "meter.enabled", "Show what the PC draws and what Coding mode saves.", func(c config.Config) bool { return c.CodingMode.Meter.Enabled }),
	setTextKey("coding.meter.source", "coding", "meter.source", "Where the watts come from; the smart plug itself is set up in Orbithread.", []string{codingmode.SourceNone, codingmode.SourceTuyaLocal, codingmode.SourceManual}, func(c config.Config) string { return c.CodingMode.Meter.Source }),
	setKey("coding.meter.manualWatts", "coding", "meter.manualWatts", "number", "The PC's watts, with manual-watts: 0 to 5000.", func(c config.Config) any { return c.CodingMode.Meter.ManualWatts }),
	setKey("coding.meter.baselineWatts", "coding", "meter.baselineWatts", "number", "Its watts without Coding mode: 0 to 5000, 0 measures it.", func(c config.Config) any { return c.CodingMode.Meter.BaselineWatts }),
	setKey("coding.meter.ratePerUnit", "coding", "meter.ratePerUnit", "number", "The price of a kWh: 0 to 1000.", func(c config.Config) any { return c.CodingMode.Meter.RatePerUnit }),
	setKey("coding.meter.cheapRatePerUnit", "coding", "meter.cheapRatePerUnit", "number", "… when power is cheap.", func(c config.Config) any { return c.CodingMode.Meter.CheapRatePerUnit }),
	setTextKey("coding.meter.currency", "coding", "meter.currency", `The currency, like "EUR".`, nil, func(c config.Config) string { return c.CodingMode.Meter.Currency }),

	// Privacy mode, the power saver, this PC's shortcuts
	setBoolKey("privacy.auto", "privacy", "auto", "Private things are hidden by themselves while I share my screen.", func(c config.Config) bool { return !c.Privacy.AutoOff }),
	{key: "saver.autoBelow", group: "saver", path: "autoBelow", kind: "int", apart: true,
		doc: "Orbithread's power saver turns on when the battery falls to this level: 0 to 80, 0 is never.",
		get: func(s *Server, _ config.Config) any { return s.opt.Saver.Get().AutoBelow }},
	shellKey("shortcuts.open", "hotkeyOn", "bool", "The shortcut that opens Orbithread works.", func(st ShellState) any { return st.HotkeyOn }, nil),
	shellKey("shortcuts.searchOn", "launcherOn", "bool", "Quick search and its shortcut are on.", func(st ShellState) any { return st.Launcher.On }, nil),
	shellKey("shortcuts.search", "launcherKey", "text", `Quick search's shortcut; "" lets Orbithread choose.`, func(st ShellState) any { return st.Launcher.Key }, launcherKeys),
	shellKey("shortcuts.meeting", "meetingKey", "text", `Starts and stops listening to a meeting; "" is none.`, func(st ShellState) any { return st.Meeting.Key }, actionKeys(platform.HotkeyMeeting)),
	shellKey("shortcuts.record", "recordKey", "text", `Starts and stops recording one; "" is none.`, func(st ShellState) any { return st.Record.Key }, actionKeys(platform.HotkeyRecord)),
	claudeShortcut("shortcuts.claude", "claudeKey", platform.HotkeyClaude, "Asks Claude by voice"),
	claudeShortcut("shortcuts.claudeChat", "claudeChatKey", platform.HotkeyClaudeChat, "Opens the chat with Claude"),
	claudeShortcut("shortcuts.claudeNew", "claudeNewKey", platform.HotkeyClaudeNew, "Starts a new chat with Claude"),
	claudeShortcut("shortcuts.claudeTerminal", "claudeTerminalKey", platform.HotkeyClaudeTerminal, "Goes on with that chat in a terminal"),
	claudeShortcut("shortcuts.claudeLanguage", "claudeLangKey", platform.HotkeyClaudeLang, "Switches between English and Hindi with English"),
}, featureKeys(
	"calls", "Calls from my phone on this PC.",
	"notifications", "My phone's notifications on this PC.",
	"phone-screen", "My phone's screen on this PC.",
	"files", "Sending files and photos.",
	"find", "Ringing a lost phone.",
	"alerts", "A warning when I leave a device behind.",
	"sync", "Music and Do Not Disturb together on my devices.",
	"automation", "Rules: when this happens, do that.",
	"calendar", "My calendar's meetings.",
	"notes", "Notes.",
	"meetings", "Listening to meetings and taking notes.",
	"agents", "AI agents' messages, questions and calls.",
	"coding", "Coding mode.",
	"home", "Smart devices and cameras at home.",
))

func claudeShortcut(key, path, action, doc string) settingKey {
	return shellKey(key, path, "text", doc+`; "" is none.`, func(st ShellState) any { return st.Claude[action].Key }, actionKeys(action))
}

func layoutKey(key, path, kind, doc string, vals []string, get func(l config.ControlLayout) any) settingKey {
	k := setKey(key, "control", "layout."+path, kind, doc, lay(get))
	k.vals = vals
	return k
}

// featureKeys are the switches in idDoc (an id, what it is, …).
func featureKeys(idDoc ...string) []settingKey {
	var out []settingKey
	for i := 0; i < len(idDoc); i += 2 {
		id := idDoc[i]
		out = append(out, settingKey{key: "features." + id, group: "feature", path: id, kind: "bool", doc: "Feature: " + idDoc[i+1],
			get: func(s *Server, c config.Config) any { return s.featureOnIn(featureByID(id), c) }})
	}
	return out
}

func langIDs() []string {
	var out []string
	for _, l := range config.SpeechLanguages {
		out = append(out, l.ID)
	}
	return out
}

func voiceIntents() []string {
	var out []string
	for _, c := range voice.Commands {
		out = append(out, c.Intent)
	}
	return out
}
