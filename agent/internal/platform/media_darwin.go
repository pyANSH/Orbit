// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// Now playing on a Mac (PROTOCOL 22) for the apps that can be asked: Music and Spotify over Apple events, and Cider
// over its own API (media_cider_darwin.go). macOS has no public API for the system-wide "Now Playing" (MediaRemote is
// private), so other players aren't seen.
//
// Orbit only talks to an app that is already running (NSRunningApplication first, and every script re-checks
// "is running" so it can never launch one). macOS asks the user once per app to let Orbit control it
// (Automation permission). The scripts are constants; actions and positions are passed as arguments.

type mediaApp struct {
	bundle, name     string
	now, art, action string
}

// nowSep is the field separator the now-playing scripts return (mediaSep).
const nowSep = `set sep to character id 31`

var mediaApps = []mediaApp{
	{bundle: "com.apple.Music", name: "Music", now: `if application id "com.apple.Music" is running then
	tell application id "com.apple.Music"
		` + nowSep + `
		set pstate to "stopped"
		if player state is playing or player state is fast forwarding or player state is rewinding then
			set pstate to "playing"
		else if player state is paused then
			set pstate to "paused"
		end if
		set {ti, ar, al, po, du} to {"", "", "", 0, 0}
		try
			set t to current track
			set ti to name of t
			set ar to artist of t
			set al to album of t
			set du to (duration of t) * 1000 div 1
		end try
		try
			set po to player position * 1000 div 1
		end try
		return pstate & sep & ti & sep & ar & sep & al & sep & po & sep & du
	end tell
end if
return ""`,
		art: `if application id "com.apple.Music" is running then
	tell application id "com.apple.Music"
		try
			return raw data of artwork 1 of current track
		end try
	end tell
end if
return ""`,
		action: `on run argv
	if application id "com.apple.Music" is not running then return
	set v to item 1 of argv
	tell application id "com.apple.Music"
		if v is "play_pause" then
			playpause
		else if v is "play" then
			play
		else if v is "pause" then
			pause
		else if v is "stop" then
			stop
		else if v is "next" then
			next track
		else if v is "previous" then
			previous track
		else if v is "seek" then
			set player position to ((item 2 of argv) as integer) / 1000
		end if
	end tell
end run`},
	{bundle: "com.spotify.client", name: "Spotify", now: `if application id "com.spotify.client" is running then
	tell application id "com.spotify.client"
		` + nowSep + `
		set pstate to "stopped"
		if player state is playing then
			set pstate to "playing"
		else if player state is paused then
			set pstate to "paused"
		end if
		set {ti, ar, al, po, du} to {"", "", "", 0, 0}
		try
			set t to current track
			set ti to name of t
			set ar to artist of t
			set al to album of t
			set du to duration of t
		end try
		try
			set po to player position * 1000 div 1
		end try
		return pstate & sep & ti & sep & ar & sep & al & sep & po & sep & du
	end tell
end if
return ""`,
		// Spotify only offers an https artwork URL; fetching it would be a network request Orbit doesn't make.
		action: `on run argv
	if application id "com.spotify.client" is not running then return
	set v to item 1 of argv
	tell application id "com.spotify.client"
		if v is "play_pause" then
			playpause
		else if v is "play" then
			play
		else if v is "pause" or v is "stop" then
			pause
		else if v is "next" then
			next track
		else if v is "previous" then
			previous track
		else if v is "seek" then
			set player position to ((item 2 of argv) as integer) / 1000
		end if
	end tell
end run`},
}

// runningMedia lists the supported apps that are running now (in mediaApps order).
func runningMedia() []mediaApp {
	var out []mediaApp
	for _, a := range mediaApps {
		if bundleRunning(a.bundle) {
			out = append(out, a)
		}
	}
	return out
}

// bundleRunning reports whether an app with this bundle id runs.
func bundleRunning(bundle string) (on bool) {
	cocoa.Pool(func() {
		cocoa.Load("AppKit")
		if cls := cocoa.Class("NSRunningApplication"); cls != 0 {
			on = cocoa.Get[uint64](cocoa.Send(cls, "runningApplicationsWithBundleIdentifier:", cocoa.String(bundle)), "count") > 0
		}
	})
	return on
}

// ---- in-process reads -----------------------------------------------------------------------------------------

// The reads run AppleScript compiled once inside Orbit (cocoa.Script: about 10 ms for a position or the artwork,
// 60 to 110 ms for a whole now-playing script), never osascript (about 200 ms a spawn). They need the same
// Automation permission. The controls (MediaControl) still use osascript: they take arguments, and the pending
// press covers their delay.

const scriptWait = 5 * time.Second

var scripts = struct {
	sync.Mutex
	m map[string]*cocoa.Script
}{m: map[string]*cocoa.Script{}}

// script is src compiled once. It waits at most 4 s for the app (AppleScript's own default is 2 minutes).
func script(src string) *cocoa.Script {
	scripts.Lock()
	defer scripts.Unlock()
	s, ok := scripts.m[src]
	if !ok {
		s = cocoa.NewScript("with timeout of 4 seconds\n" + src + "\nend timeout")
		scripts.m[src] = s
	}
	return s
}

// posScript reads bundle's player position in ms ("" when the app isn't running or has no track).
func posScript(bundle string) string {
	return `if application id "` + bundle + `" is running then
	tell application id "` + bundle + `"
		try
			return (player position * 1000 div 1) as text
		end try
	end tell
end if
return ""`
}

// readPosition reads app's player position. Caller holds macMedia.
func readPosition(app *mediaApp) (time.Duration, bool) {
	if app == &ciderApp {
		n := ciderReading()
		if n == nil {
			return 0, false
		}
		return n.positionAt(time.Now()), true
	}
	t := time.Now()
	out, err := script(posScript(app.bundle)).Text(scriptWait)
	itrace("media.pos", app.name, usSince(t), err == nil)
	if err != nil {
		mediaErr(app, err)
		return 0, false
	}
	ms, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return 0, false
	}
	return time.Duration(max(ms, 0)) * time.Millisecond, true
}

// readNow runs app's now-playing script; false when it failed. Caller holds macMedia.
func readNow(app *mediaApp) (*MediaInfo, bool) {
	t := time.Now()
	out, err := script(app.now).Text(scriptWait)
	itrace("media.now", app.name, usSince(t), err == nil)
	if err != nil {
		mediaErr(app, err)
		return nil, false
	}
	delete(macMedia.lastErr, app.bundle)
	return parseMediaOutput(out, app.bundle, app.name, time.Now().UTC()), true
}

// mediaErr logs a read's error once, not on every poll (e.g. Automation denied). Caller holds macMedia.
func mediaErr(app *mediaApp, err error) {
	if msg := err.Error(); macMedia.lastErr[app.bundle] != msg {
		log.Printf("media: %s: %v", app.name, err)
		macMedia.lastErr[app.bundle] = msg
	}
}

// readArt asks the app for the current track's artwork: a MediaInfo with only Art and Cover (empty when none).
func readArt(app *mediaApp) (n MediaInfo) {
	if app == nil || app.art == "" && app != &ciderApp {
		return n
	}
	t := time.Now()
	var raw []byte
	var err error
	if app == &ciderApp {
		raw, err = ciderArt()
	} else {
		raw, err = script(app.art).Data(scriptWait)
	}
	itrace("media.art", app.name, usSince(t), len(raw))
	if err != nil {
		log.Printf("media art: %s: %v", app.name, err)
		return n
	}
	if len(raw) > 0 && len(raw) <= maxArtIn {
		n.setArt(raw)
	}
	return n
}

// ---- the session ----------------------------------------------------------------------------------------------

const mediaTTL = 1500 * time.Millisecond

var macMedia = struct {
	sync.Mutex
	at    time.Time
	read  map[string]*MediaInfo // bundle id → its last reading (nil = no track)
	cur   *MediaInfo
	app   *mediaApp
	artK  string    // art cache: the track it belongs to
	art   MediaInfo // its Art and Cover
	artOK bool

	lastErr map[string]string // bundle id → last logged error
}{read: map[string]*MediaInfo{}, lastErr: map[string]string{}}

// current is the session to show and control (cached 1.5 s; a notification or a position read refreshes it): a
// playing app beats a paused one; nil when no supported app has a track. Caller holds macMedia.
func current() (*MediaInfo, *mediaApp) {
	if !macMedia.at.IsZero() && time.Since(macMedia.at) < mediaTTL {
		return macMedia.cur, macMedia.app
	}
	read := map[string]*MediaInfo{}
	for _, a := range runningMedia() {
		if n, ok := readNow(&a); ok {
			read[a.bundle] = n
		}
	}
	ciderStart()
	read[ciderApp.bundle] = ciderReading()
	macMedia.read = read
	mediaPick()
	return macMedia.cur, macMedia.app
}

// mediaPick chooses the session from the readings, fresh as of now. Caller holds macMedia.
func mediaPick() {
	apps := make([]*mediaApp, 0, len(mediaApps)+1)
	for i := range mediaApps {
		apps = append(apps, &mediaApps[i])
	}
	apps = append(apps, &ciderApp)
	order := make([]string, len(apps))
	for i, a := range apps {
		order[i] = a.bundle
	}
	last := ""
	if macMedia.app != nil {
		last = macMedia.app.bundle
	}
	cur, i := pickMedia(order, macMedia.read, last)
	macMedia.cur, macMedia.app, macMedia.at = cur, nil, time.Now()
	if cur != nil {
		macMedia.app = apps[i]
	}
}

// NowPlaying reads Music, Spotify and Cider; nil, nil when none has a track. Art (not Spotify's) is read only when
// the track's Key differs from artKey.
func NowPlaying(artKey string) (*MediaInfo, error) {
	macMedia.Lock()
	defer macMedia.Unlock()
	cur, app := current()
	if cur == nil {
		return nil, nil
	}
	n := *cur
	if artKey != ArtSkip && n.Key() != artKey {
		n.ArtRead = true
		if !macMedia.artOK || macMedia.artK != n.Key() {
			macMedia.artK, macMedia.art, macMedia.artOK = n.Key(), readArt(app), true
			if app == &ciderApp && macMedia.art.Art == "" {
				macMedia.artOK = false // the download failed: the caller asks again (server/media.go artRetries)
			}
		}
		n.Art, n.Cover = macMedia.art.Art, macMedia.art.Cover
	}
	return &n, nil
}

// ---- hearing changes ------------------------------------------------------------------------------------------

// Music and Spotify post a distributed notification when playback changes (play, pause, another track; not a
// seek or a volume change). Orbit listens for both, updates the session at once and tells the agent
// (SetMediaChanged), which wakes the island without waiting for the device feed. No permission is needed to
// listen. com.apple.iTunes.playerInfo is not observed: Music posts it as an exact duplicate.

var mediaHook = struct {
	sync.Mutex
	f    func()
	once sync.Once
}{}

// SetMediaChanged registers f (nil = none) to run, off the main thread, whenever this Mac's session changed by
// itself: a player's notification, or the position read when the island's card appears (MediaCardShown). The
// first call starts listening for the notifications.
func SetMediaChanged(f func()) {
	mediaHook.Lock()
	mediaHook.f = f
	mediaHook.Unlock()
	if f != nil {
		mediaHook.once.Do(func() { cocoa.Async(mediaListen) })
		ciderStart()
	}
}

func mediaChanged() {
	mediaHook.Lock()
	f := mediaHook.f
	mediaHook.Unlock()
	if f != nil {
		f()
	}
}

// The notifications, and the app each one belongs to.
var mediaNotes = map[string]string{
	"com.apple.Music.playerInfo":              "com.apple.Music",
	"com.spotify.client.PlaybackStateChanged": "com.spotify.client",
}

// mediaListen registers the observer (main thread).
func mediaListen() {
	cls := cocoa.Define("OrbitMediaObserver", "NSObject", nil, cocoa.Method{Sel: "playerInfo:",
		Fn: func(_ cocoa.ID, _ cocoa.SEL, note cocoa.ID) {
			defer cocoa.Recover("media notification")
			at := time.Now()
			bundle := mediaNotes[cocoa.GoString(cocoa.Send(note, "name"))]
			ui := cocoa.Send(note, "userInfo")
			val := func(k string) cocoa.ID { return cocoa.Send(ui, "objectForKey:", cocoa.String(k)) }
			str := func(k string) string { return cocoa.GoString(cocoa.Send(val(k), "description")) } // NSString or NSNumber
			p := playerNote{State: str("Player State"), Name: str("Name"), Artist: str("Artist"), Album: str("Album"),
				TotalMs: cocoa.Get[int64](val("Total Time"), "longLongValue")}
			itraceAt(at, "media.note", bundle, p.State, fmt.Sprintf("%q", p.Name))
			go mediaNoted(bundle, p, at)
		}})
	obs := cocoa.Send(cls, "new") // kept for good
	dnc := cocoa.Send(cocoa.Class("NSDistributedNotificationCenter"), "defaultCenter")
	for name := range mediaNotes {
		cocoa.Send(dnc, "addObserver:selector:name:object:suspensionBehavior:", obs, cocoa.Sel("playerInfo:"),
			cocoa.String(name), cocoa.ID(0), uint64(4)) // NSNotificationSuspensionBehaviorDeliverImmediately: Orbit is a background app
	}
}

// mediaNoted applies a player's notification (posted at at). Music's payload has the state and the track, so
// only the position is read. Spotify's keys other than Player State are unverified: its state shows at once, then
// everything is read again.
func mediaNoted(bundle string, p playerNote, at time.Time) {
	var app *mediaApp
	for i := range mediaApps {
		if mediaApps[i].bundle == bundle {
			app = &mediaApps[i]
		}
	}
	if app == nil {
		return
	}
	macMedia.Lock()
	prev := macMedia.read[bundle]
	var n *MediaInfo
	if bundle == "com.apple.Music" {
		n = p.reading(prev, bundle, app.name, time.Now().UTC())
		if n != nil && n.State != model.MediaStopped {
			if pos, ok := readPosition(app); ok {
				n.Position, n.At = pos, time.Now().UTC()
				if n.Duration > 0 {
					n.Position = min(pos, n.Duration)
				}
			}
		}
	} else {
		if prev != nil {
			c := *prev
			c.Position, c.At, c.State = prev.positionAt(time.Now()), time.Now().UTC(), playerState(p.State)
			macMedia.read[bundle] = &c
			mediaPick()
			macMedia.Unlock()
			itrace("media.noted", app.name, usSince(at))
			mediaChanged()
			macMedia.Lock()
			prev = macMedia.read[bundle]
		}
		var ok bool
		if n, ok = readNow(app); !ok {
			n = prev
		}
	}
	macMedia.read[bundle] = n
	mediaPick()
	macMedia.Unlock()
	itrace("media.noted", app.name, usSince(at))
	mediaChanged()
}

// MediaCardShown is the island's card appearing with item: when item is this Mac's session, its position is read
// once (off the main thread), so the progress bar starts from where the player really is (a seek in Music's
// window posts nothing).
func MediaCardShown(item *MediaIslandItem) {
	if item == nil || !item.Local {
		return
	}
	go func() {
		macMedia.Lock()
		cur, app := macMedia.cur, macMedia.app
		if cur == nil || app == nil || cur.App != item.App || cur.Title != item.Title {
			macMedia.Unlock()
			return
		}
		pos, ok := readPosition(app)
		if ok {
			c := *cur
			c.Position, c.At = pos, time.Now().UTC()
			if c.Duration > 0 {
				c.Position = min(pos, c.Duration)
			}
			macMedia.read[app.bundle] = &c
			mediaPick()
		}
		macMedia.Unlock()
		if ok {
			mediaChanged()
		}
	}()
}

// MediaControl runs a PC media action (model.Media*) on the app NowPlaying shows (else the first running one);
// ErrNoMedia when none of them runs.
func MediaControl(action string, pos time.Duration) error {
	switch action {
	case model.MediaPlayPause, model.MediaPlay, model.MediaPause, model.MediaStop, model.MediaNext,
		model.MediaPrevious, model.MediaSeek:
	default:
		return fmt.Errorf("unknown media action %q", action)
	}
	macMedia.Lock()
	_, app := current()
	macMedia.at = time.Time{} // the state changes: read it again next time
	macMedia.Unlock()
	if app == nil {
		running := runningMedia()
		switch {
		case len(running) > 0:
			app = &running[0]
		case ciderClient.Allowed() && ciderRunning():
			app = &ciderApp
		default:
			return ErrNoMedia
		}
	}
	return controlApp(app, action, pos)
}

// ControlIslandMedia binds a Shelf click to its original player and track. In
// particular never fall back to a different running app when the player exits.
func ControlIslandMedia(seen MediaIslandItem, action string, pos time.Duration) error {
	macMedia.Lock()
	n, app := current()
	ok := seen.Local && app != nil && n != nil && n.App == seen.App && n.Title == seen.Title &&
		n.Artist == seen.Artist && n.Album == seen.Album && (action != model.MediaSeek || n.CanSeek)
	if ok {
		macMedia.at = time.Time{}
	}
	macMedia.Unlock()
	if !ok {
		return ErrNoMedia
	}
	if action == IslandShuffle || action == IslandRepeat {
		if app != &ciderApp {
			return ErrUnsupported
		}
		return ciderMode(action, seen)
	}
	return controlApp(app, action, pos)
}

func controlApp(app *mediaApp, action string, pos time.Duration) error {
	if app == &ciderApp {
		return ciderControl(action, pos)
	}
	argv := []string{action}
	if action == model.MediaSeek {
		argv = append(argv, strconv.FormatInt(max(pos.Milliseconds(), 0), 10))
	}
	_, err := osascript(5*time.Second, app.action, argv...)
	return err
}
