// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"slices"
	"strings"
)

// Built-in never-kill names (not editable): Windows' own processes the session needs, and security software.
var (
	criticalNames = []string{"System", "Registry", "Idle", "Memory Compression", "smss", "csrss", "wininit", "winlogon",
		"lsass", "lsaiso", "services", "svchost", "dwm", "explorer", "fontdrvhost", "audiodg", "sihost", "ctfmon", "conhost",
		"LogonUI", "userinit", "StartMenuExperienceHost", "ShellExperienceHost", "SearchHost", "TextInputHost", "WUDFHost",
		// macOS (most of its own processes run as root or from /System and count as the system's already, sys_darwin.go)
		"kernel_task", "launchd", "WindowServer", "loginwindow", "Dock", "Finder", "SystemUIServer", "ControlCenter",
		"NotificationCenter", "WindowManager", "Spotlight", "cfprefsd", "distnoted", "coreaudiod", "UserEventAgent",
		"universalaccessd", "TextInputMenuAgent", "pboard", "lsd", "trustd", "secd", "usernoted", "sharingd", "mds*",
		"corespotlightd", "coreservicesd", "tccd", "AirPlayUIAgent"}
	securityNames = []string{"MsMpEng", "NisSrv", "SecurityHealthService", "SecurityHealthSystray", "MpDefenderCoreService",
		"MpCmdRun", "MsSense", "SenseIR", "SenseCncProxy", "smartscreen", "avp", "avpui", "ekrn", "egui", "bdagent",
		"bdservicehost", "vsserv", "mcshield", "mfemms", "ccSvcHst", "NortonSecurity", "AvastSvc", "AvastUI", "AVGSvc",
		"MBAMService", "mbam", "CSFalconService", "SentinelAgent", "SentinelServiceHost", "SophosHealth", "savservice", "WRSA",
		// macOS
		"XProtect*", "MRT", "com.apple.MRTAgent", "falcond", "com.crowdstrike*", "Little Snitch*", "LuLu", "BlockBlock*",
		"RTProtectionDaemon", "Malwarebytes*", "SophosScanD", "SophosAntiVirus", "SentinelOne*", "sentineld*"}

	// osName names the system in the never-kill reasons ("part of Windows"); a Mac says macOS (sys_darwin.go).
	osName = "Windows"
)

// isOrbitName: the app's own program (Orbit.exe on Windows, Orbit in the Mac app).
func isOrbitName(name string) bool {
	return slices.ContainsFunc([]string{"Orbit.exe", "Orbit", "Orbithread.exe", "Orbithread-arm64.exe"},
		func(n string) bool { return strings.EqualFold(n, name) }) // Orbithread: run straight from the download
}

// Guard is what the never-kill rules look at besides the process: Orbit's pid, the foreground window's process
// and the processes typed into lately.
type Guard struct {
	Self       int
	Foreground int
	Typed      func(pid int) bool
}

// NeverKill says why p must not be killed ("" = it may be). soft reasons (the foreground app, typed into lately,
// the ignore and never-kill lists) stop the watchdog only: the user may still kill it with a confirmed tap. The hard
// ones (Orbit, another user's or a service's process, the system's own, security software) stop everyone.
func NeverKill(p Proc, cfg Config, g Guard) (reason string, soft bool) {
	switch {
	case p.PID == g.Self || isOrbitName(p.Name):
		return "Orbithread itself", false
	case p.Owner == OwnerSystem:
		return "a " + osName + " service", false
	case p.Owner == OwnerOther:
		return "another user's program", false
	case p.Owner == OwnerUnknown:
		return "its owner can't be read", false
	case MatchAny(criticalNames, p.Name):
		return "part of " + osName, false
	case MatchAny(securityNames, p.Name):
		return "security software", false
	case p.PID == g.Foreground && p.PID != 0:
		return "the app in front", true
	case g.Typed != nil && g.Typed(p.PID):
		return "typed into in the last 30 min", true
	case MatchAny(cfg.Watchdog.IgnoreList, p.Name):
		return "on the ignore list", true
	case MatchAny(cfg.Watchdog.AutoKill.NeverKill, p.Name):
		return "on the never-kill list", true
	}
	return "", false
}

// Protected: p is on the protect list (terminals, editors, runtimes, agents): never throttled, killed by the
// watchdog only as an orphan.
func Protected(p Proc, cfg Config) bool { return MatchAny(cfg.Profile.EfficiencyMode.Protect, p.Name) }

// Orphan answers.
const (
	OrphanYes     = "yes"
	OrphanNo      = "no"
	OrphanUnknown = "unknown"
)

// Orphaned says whether p lost its parent: yes when the parent is gone (not running, or its pid now belongs to a
// newer process) and p isn't a live agent session's process; no when its parent runs or it is (a descendant of) a
// live agent session; unknown when that can't be told (no parent id or times, or the parent runs outside this
// session). procs is this session's list by pid; parentAlive (may be nil) checks a pid that isn't in it.
func Orphaned(p Proc, procs map[int]Proc, agents []int, parentAlive func(pid int) bool) string {
	for cur, i := p, 0; i < 64; i++ { // a live agent session's process, or below one: never an orphan
		if slices.Contains(agents, cur.PID) {
			return OrphanNo
		}
		par, ok := procs[cur.PPID]
		if !ok || cur.PPID == 0 || par.Created == 0 || cur.Created == 0 || par.Created > cur.Created || par.PID == cur.PID {
			break
		}
		cur = par
	}
	if p.PPID == 0 || p.Created == 0 {
		return OrphanUnknown
	}
	par, ok := procs[p.PPID]
	switch {
	case !ok && parentAlive != nil && parentAlive(p.PPID):
		return OrphanUnknown // runs outside this session: its age can't be compared
	case !ok:
		return OrphanYes
	case par.Created == 0:
		return OrphanUnknown
	case par.Created > p.Created:
		return OrphanYes // the pid was reused: the real parent ended
	}
	return OrphanNo
}

// Descendant says whether p was started, directly or further down, by the process ancestor (not ancestor itself).
// Each step up must be older than the one below it: a parent id that now belongs to a newer process ends the chain
// (that is not who started it). Unknown creation times end it too. procs is this session's list by pid.
func Descendant(p Proc, ancestor int, procs map[int]Proc) bool {
	if ancestor <= 0 || p.PID == ancestor {
		return false
	}
	for cur, i := p, 0; i < 64; i++ {
		if cur.PPID == 0 || cur.PPID == cur.PID {
			return false
		}
		par, ok := procs[cur.PPID]
		if !ok || par.Created == 0 || cur.Created == 0 || par.Created > cur.Created {
			return false
		}
		if par.PID == ancestor {
			return true
		}
		cur = par
	}
	return false
}
