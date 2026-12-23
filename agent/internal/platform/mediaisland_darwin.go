// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// The media island on macOS (docs/SYNC.md 2 and 2a; logic in mediaisland.go and islandmac.go, the panel in
// pill_darwin.go):
//
//	notch     ▀▀▀                                        tucked away: on a display with a notch, a black shape hidden
//	                                                     behind the notch; elsewhere the invisible pill, a see-through
//	                                                     120 × 1 shape (there is no bar on the Mac, island.bar is
//	                                                     ignored)
//	card      (               ▀▀▀▀▀▀▀▀             ⚙ )   a new song for hideAfter; the pointer resting on the notch
//	          ( [art] Title                   ⏮ ⏯ ⏭ )   or the pill's hover area; the idle text (islandidle.go) without media.
//	          (       Artist · on Pixel 8              )   ⚙ sits beside the notch (or the pill's strip), top right
//	          (       ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━    )
//	          ( (🔒)(🔔)(🖥)(⋯)  Lock · Office PC         )   Home's shortcuts (prefs.Shortcuts, a list): ≤ 6 round
//	                                                     buttons, ⋯ for the rest (a menu), a caption of the hovered
//	                                                     one or how a run went; Hold ones arm on the first click
//	compact   ( [art] Title                 ⏯ )              hideAfter 0 (keep showing): while something plays
//	settings  ( Island                         [Done] )      ⚙, or right-click → Island settings…: chips that apply at
//	          ( Hide after   5 s 10 s 15 s 30 s Never )      once (host.Prefs), Snooze / Turn off, All settings…
//
// Every display (SPEC 4) has the island at its top centre, in its own window (mxDisp): the notch where there is one,
// else the invisible pill, whose hover area is notch-sized (mxTuckOf). island.side Left or Right moves it to the
// invisible pill at the left or right part of the top edge instead (clear of the notch; mxTuck.grown keeps what grows
// out of it on the display). mediaMachine decides the phase; it is drawn on
// one display at a time, the card's display (mxw.at): the one whose hover area the pointer rested on, else, for a
// peek, the compact pill or an island card, the pointer's. Opening on another display closes the first card at once,
// skipping the stay. The displays are read on every refresh and followed; nothing is saved, and island.pos is
// ignored (the Windows island still uses it). A shape moves between phases inside its window (islandPanel.motion: a
// spring growing, an ease-out shrinking, the new layout built first and cross-fading with the old; none with Reduce
// motion). With Reveal on, a hover-area window over each display's notch or pill reports the pointer coming and going
// (tracking-area events, no polling; SPEC 3.1): tucked away, resting there mxRest opens the island; while the card
// shows, the zone counts at once and keeps it open (mxZone).
//
// The shapes (SPEC 3.1, 3.2 and 4): behind a notch the resting shape (mxNotchRest) waits; first contact swells it and
// brightens it (mxMotionSwell, the glow fill), and leaving before the rest ends springs it back. The invisible pill
// shows nothing until it opens; its fill turns opaque as the open starts. Every layout grows out of the notch (or the
// pill's virtual one) in solid black, flush with the top (only its bottom corners round), with its content below it
// (mxNotchRect). When the active app, the Space or the displays change, each display is checked for a full-screen app
// or presentation (mxQuiet: no hover there; with the pointer there, no peek anywhere). The windows may show over
// full-screen apps (fullScreenAuxiliary), for a call; the media island shows nothing on such a display. Tucked away, the windows never take a click.
// Swiping the card up (it follows and fades) tucks it away; there is no dragging on the Mac.
//
// Like the Windows island: it never takes the focus or activates Orbit and it is not in screenshots. A click on the
// art or title shows the device in Orbit; right-click (or Control-click) has Snooze / Don't show for <device> /
// Island settings… / Hide / Hide shortcuts; a middle click plays or pauses. A call has priority: it
// is drawn in the same windows (callisland_darwin.go), and the media island yields the displays it is on.
// Album art is decoded in Go (decodeArt) and handed to AppKit as a re-encoded PNG; its dominant colour (artTint)
// tints the progress bar.

const (
	mxMediaErrShow = 4 * time.Second
	mxSkipDim      = 0.5              // the title, artist and art's opacity while a ⏮ or ⏭ waits
	mxArtPx        = 112              // album art pixels per side (56 points at 2×)
	mxOffHold      = 30 * time.Second // Snooze / Turn off hide the island at once until the agent's settings agree
	mxColBtn       = 22               // points: the card's ⚙ (beside the notch) and an island card's × (at its right)
)

// Context menu tags (button tags are indexes, below these).
const (
	mxMenuSnoozeHour = 100 + iota
	mxMenuSnoozeTomorrow
	mxMenuHideFor
	mxMenuSettings
	mxMenuHide
	mxMenuShortcuts       // Hide / Show shortcuts
	mxMenuHandoff         // Play on this Mac / Play on <phone> (PROTOCOL 29.3)
	mxMenuMore      = 200 // the ⋯ menu's shortcuts: mxMenuMore + their index in mxw.scMenu
)

// mxm is the media island's cross-goroutine state.
var mxm struct {
	sync.Mutex
	host     *MediaIslandHost
	item     *MediaIslandItem
	m        mediaMachine
	press    pressModel // the pending presses on item (SPEC 3.3)
	done     []string   // finished controls' errors ("" = ok)
	scDone   []mxScDone
	quit     bool
	queued   bool        // a refresh is queued on the main thread
	off      bool        // Snooze / Turn off was picked: off until the settings change (or offTill)
	offPrefs IslandPrefs // the settings then
	offTill  time.Time
	art      mxArtPrep // item's art, made ready off the main thread (SPEC 3.2)
}

// mxArtPrep is a piece of art ready for the island: decoded, tinted and re-encoded, so the main thread only makes
// the NSImage.
type mxArtPrep struct {
	src    string
	png    []byte // mxArtPx square; nil = no art
	color  uint32 // the dominant colour (artTint)
	tinted bool
}

// prepArt readies src (a data: URI; Go decoders, size-capped). Off the main thread.
func prepArt(src string) mxArtPrep {
	img := decodeArt(src)
	a := mxArtPrep{src: src, png: mxArtPNG(img, mxArtPx)}
	a.color, a.tinted = artTint(artPixels(img, 24))
	return a
}

func init() { mxm.m.mac = true } // the Mac's timings, and no bar (SPEC 6)

// mxOpeningNow is the opening style the card's open and close follow (island.opening; mxStyleOf). Main thread.
func mxOpeningNow() mxOpening { return mxOpeningOf(mxw.prefs.Opening) }

// mxScDone is a shortcut's finished run ("" err = it worked).
type mxScDone struct{ id, err string }

// mxDisp is one display's island (SPEC 4): a window resting tucked away there (behind the notch, or the invisible
// pill) that draws the card while it is the card's display (mxw.at), a hover area over the notch or the pill, and
// the display's full-screen check.
type mxDisp struct {
	mon     islandMonitor
	tuck    mxTuck // the notch or the invisible pill
	p       *islandPanel
	black   ID     // the shape's fills: solid black (ink: its colour now) …
	ink     uint32 // …
	glow    ID     // … and white over it while the notch swells
	cur     iRect  // where its shape is (or goes)
	hov     *mxHoverArea
	zone    mxZone // the pointer in its hover area
	restGen int    // bumps when a rest's timer is set: only the newest one counts
	quietW  *mxQuietWatch
	quiet   bool // a full-screen app or presentation covers it

	callOn   bool       // the call is on this display (callisland_darwin.go): the media island yields it
	call     mxCallShow // what it shows of the call
	callSig  string     // what the call's layout there was built from
	callBtns []mxPress  // the call's buttons there, by tag
	callSubs []mxSub    // the labels its timer refreshes
	callOver bool       // the pointer is on the call's shape there
}

// mxw is the media island's main-thread state.
var mxw struct {
	disps      []*mxDisp // one per display, in mxScreens' order
	spare      []*mxDisp // the islands of displays that went (hidden), for the next new display
	at         *mxDisp   // the card's display: the phase is drawn there (nil = no display)
	p          *islandPanel
	flung      bool        // a swiped card flew off the top: back behind the notch at once
	lay        mxLayout    // the layout on screen
	kept       mxLayout    // the card, kept built while something else shows (box 0 = none; SPEC 3.2)
	keepQueued bool        // mxMediaKeepCard waits for its turn on the main thread
	phase      islandPhase // what is drawn on the card's display (phaseHidden = its resting shape)
	item       *MediaIslandItem
	prefs      IslandPrefs
	artSrc     string
	art        ID   // retained NSImage, 0 = none
	skipping   bool // a ⏮ or ⏭ waits: the title, artist and art dim and the progress bar holds at 0
	err        string
	errAt      time.Time
	inside     bool // the mouse is on the card's shape (its panel's tracking area)
	down       bool
	slid       bool      // the press moved another way than up: no swipe, and no click (mxMoveStray)
	swiping    bool      // the card is being swiped up
	swipeD     int32     // how far up it has been swiped (points)
	swipeV     float64   // … and how fast, points/s (smoothed)
	swipeT     time.Time // the last sample
	swipeGen   int       // a released swipe's spring / flight; bumped to stop it
	downX      int32     // the mouse at the press (top-down points)
	downY      int32
	grab       iRect // the shape at the press
	timerGen   int

	artColor  uint32 // the art's dominant colour (artTint)
	artTinted bool

	sc      shortcutUI       // the shortcut row: armed, runs and their feedback
	scList  []IslandShortcut // Home's shortcuts at the last refresh
	scHover string           // the row button under the mouse
	scMenu  []IslandShortcut // what the ⋯ menu that is open lists

	cards []IslandCard // the island's cards (SetIslandCards): the first shows above the media part
	mini  *IslandMini  // the timer pill's contents (SetIslandMini; the last one kept while it folds away)
	// miniRoom and miniWords: what mini's wings need either side and whether its words show (mxMiniRoom), measured
	// when mini changes
	miniRoom  int32
	miniWords bool

	mons     []islandMonitor // the displays at the last refresh
	primaryH float64
	want     bool // the island needs its windows (mediaMachine.wantWindow)
	tucked   bool // tucked away or wings: a hover area has to be rested on, and the window takes no click
}

// mxLayout is a layout built on the card's display, and what its clicks, progress bar and labels need.
type mxLayout struct {
	box      ID     // the panel's box that holds it (newContent, newStowed; nil = none)
	content  ID     // where it is laid out: box, or the part of it below the notch
	card     bool   // the card (mxMediaCard): kept built while something else shows
	sig      string // what it was built from (mxMediaSig)
	title    string // the window's title while it shows
	btns     []mxBtn
	open     [4]float64 // art + title (x0, y0, x1, y1 in the island): a click shows the device
	fill     ID         // the progress bar's fill (a CALayer, mxBarFill) and its track's width
	progW    float64
	progRect [3]float64 // x, y, h of the progress bar
	barIn    mxBarIn    // what the bar's run was last planned from
	barWas   float64    // the old fill's part of its track when the layout was rebuilt (< 0 = none)

	scFrames []mxScFrame // the row's shortcut buttons (content box coordinates)
	scMore   cocoa.Rect  // the ⋯ button (zero = none)
	capT     ID          // the row's caption labels (nil = no row)
	capS     ID

	cardID    string // the card the drawn buttons belong to
	cardCount ID     // its countdown label (nil = none)
	miniTime  ID     // the timer pill's time label in its wings (nil = none)
}

// mxScFrame is a row button's shortcut and frame.
type mxScFrame struct {
	id string
	f  cocoa.Rect
}

// SetMediaIslandHost connects the island to the agent.
func SetMediaIslandHost(h *MediaIslandHost) {
	mxm.Lock()
	mxm.host = h
	mxm.Unlock()
}

// ShowMediaIsland shows item (nil = nothing playing). The Mac ignores pos (SPEC 4: the island is on every display's
// top centre) and never saves one, so the Windows island's island.pos stays as it is. Cheap when nothing changed:
// the agent calls it on every device change and every few seconds.
func ShowMediaIsland(item *MediaIslandItem, _ *IslandPos) {
	now := time.Now()
	var art *mxArtPrep // new art is readied here, on the agent's goroutine, outside the lock
	if item != nil {
		mxm.Lock()
		stale := mxm.art.src != item.Art
		mxm.Unlock()
		if stale {
			a := prepArt(item.Art)
			art = &a
		}
	}
	mxm.Lock()
	defer mxm.Unlock()
	if mxm.quit {
		return
	}
	same := mxSameItem(mxm.item, item)
	if itraceOn() && item != nil && (mxm.item == nil || mxm.item.Playing != item.Playing || mxm.item.Title != item.Title) {
		itrace("item", item.Playing, fmt.Sprintf("%q", item.Title))
	}
	if item != nil {
		c := *item
		item = &c
	}
	if art != nil {
		mxm.art = *art
	}
	mxm.item = item
	mxm.press.feed(now, item)
	mxm.m.feed(now, item)
	mxm.m.feedCards(now, currentIslandCards(now))
	mxm.m.feedMini(currentIslandMini() != nil)
	if !same {
		mxMediaQueue()
	}
}

func mxSameItem(a, b *MediaIslandItem) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// CloseMediaIsland hides the island for good (the app quits).
func CloseMediaIsland() {
	mxm.Lock()
	mxm.quit = true
	mxMediaQueue()
	mxm.Unlock()
}

// mxMediaQueue refreshes the island on the main thread soon (once however often it is asked). Caller holds mxm.
func mxMediaQueue() {
	if mxm.queued {
		return
	}
	mxm.queued = true
	cocoa.Async(func() {
		mxm.Lock()
		mxm.queued = false
		mxm.Unlock()
		mxMediaRefresh()
	})
}

// mxMediaPrefs are the settings the island follows: the agent's, but off at once after Snooze / Turn off until the
// agent's settings change (or offTill). Caller holds mxm.
func mxMediaPrefs(now time.Time) IslandPrefs {
	p := currentIslandPrefs()
	if mxm.off && (p != mxm.offPrefs || !now.Before(mxm.offTill)) {
		mxm.off = false
	}
	if mxm.off {
		p.On = false
	}
	return p
}

// ---- main thread ------------------------------------------------------------------------------------------

// mxMediaRefresh takes the latest item, displays, settings and phase, lays the island out and puts it where it
// belongs: on the card's display a motion when the phase changes, a fade when it appears or goes; on every other
// display the resting shape.
func mxMediaRefresh() {
	now := time.Now()
	if itraceOn() {
		defer func() {
			var cur iRect
			if mxw.at != nil {
				cur = mxw.at.cur
			}
			itrace("refresh", usSince(now), mxw.phase, cur.L, cur.T, cur.R, cur.B)
		}()
	}
	mxw.mons, mxw.primaryH = mxScreens()
	mxMediaDisplays()
	share := currentIslandPrefs().InShare // island.inShare: both islands draw in these panels
	for _, d := range mxw.disps {
		d.p.setShared(share)
	}
	mxCallPlan(now) // the call has priority: it is drawn first, and the media island yields its displays
	for _, d := range mxw.disps {
		if d.callOn {
			mxCallDraw(d, now)
		}
	}
	tgt := mxMediaTarget()
	mxm.Lock()
	item, skipping := mxm.press.show(now) // the reading with the pending presses on top
	art := mxm.art
	quit := mxm.quit
	mxm.m.setPrefs(mxMediaPrefs(now))
	if tgt != nil { // full screen on the display a peek would use (SPEC 4): no peek anywhere
		mxm.m.setQuiet(tgt.quiet)
	}
	cards := currentIslandCards(now)
	mxm.m.feedCards(now, cards)
	mini := currentIslandMini()
	mxm.m.feedMini(mini != nil)
	prefs := plainPrefs(mxm.m.prefs)
	if islandPlain() {
		item = nil
	}
	phase, next, want := mxm.m.phase(now), mxm.m.next(now), mxm.m.wantWindow(now) && !quit
	if d := mxm.offTill.Sub(now); mxm.off && d > 0 && (next == 0 || d < next) {
		next = d
	}
	if d := mxm.press.next(now); d > 0 && (next == 0 || d < next) { // a pending press runs out
		next = d
	}
	done, scDone := mxm.done, mxm.scDone
	mxm.done, mxm.scDone = nil, nil
	mxm.Unlock()
	for _, d := range scDone {
		mxw.sc.finished(now, d.id, d.err)
	}
	mxw.scList = currentIslandShortcuts()
	mxw.cards = cards
	if mini != nil { // the last one is kept: the wings fold away with its time when the timer ends
		if mxw.mini == nil || *mxw.mini != *mini { // its words' room: a countdown always fits mxWingTimeRoom
			mxw.miniRoom, mxw.miniWords = mxMiniRoom(mxTextWidth(miniText(*mini, now), mxWingsText, mxSemibold))
		}
		mxw.mini = mini
	}
	for _, e := range done {
		itrace("control.done", fmt.Sprintf("%q", e))
		if e != "" {
			mxw.err, mxw.errAt = e, now
		}
	}
	if mxw.err != "" && now.Sub(mxw.errAt) >= mxMediaErrShow {
		mxw.err = ""
	}
	if item != nil {
		if mxw.item == nil || mxw.item.DeviceID != item.DeviceID || mxw.item.Start != item.Start {
			mxw.err = ""
		}
		if item.Art != mxw.artSrc {
			mxSetArt(item.Art, art)
		}
	}
	mxw.item, mxw.skipping = item, skipping
	mxw.prefs, mxw.want = prefs, want
	if quit || !prefs.On || len(mxw.disps) == 0 {
		mxMediaHide()
		mxMediaTimers(now, next)
		return
	}
	if mxw.at == nil || mxw.phase == phaseHidden && tgt != mxw.at { // it appears on the target display
		mxMediaSwitch(tgt)
	}
	wasTucked := mxw.tucked
	mxw.tucked = phase == phaseHidden || mxMediaWingRoom(phase) > 0
	if wasTucked && !mxw.tucked && mxw.inside { // the pointer already on the notch's shape counts now
		mxMediaPointer(now)
	}
	for _, d := range mxw.disps {
		if d != mxw.at {
			mxMediaRestOn(d)
		}
	}
	d, p := mxw.at, mxw.p
	if cardAppears(mxw.phase, phase) {
		MediaCardShown(item) // this PC's position, read once off the main thread
	}
	w, h := mxMediaSize(phase)
	r, vis := mxMediaRect(d, phase, w, h)
	if !vis || d.quiet { // the call is drawn there; or full screen, where only a call shows (SPEC 4)
		if vis {
			p.hide()
		}
		mxMediaCardGone()
		mxMediaTimers(now, next)
		return
	}
	switch {
	case mxw.swiping: // the mouse holds it: no motion
		if phase != mxw.phase || mxMediaSig(phase) != mxw.lay.sig {
			mxw.phase = phase
			mxMediaBuild()
			d.cur = r
			p.set(mxMediaGoal(phase, r), false)
		}
	case p.visible() && phase != mxw.phase:
		kind := mxMotionClose
		if int64(r.w())*int64(r.h()) > int64(d.cur.w())*int64(d.cur.h()) {
			kind = mxMotionOpen
		}
		mxw.phase, d.cur = phase, r
		mxMediaMorph(r, kind)
	case p.visible() && phase == phaseHidden && mxClockStale(d): // the clock came, went or changed (island.showTime)
		mxw.phase, d.cur = phase, r
		mxMediaMorph(r, mxMotionSwell)
	case p.visible() && phase == phaseHidden: // resting: first contact swells it, leaving springs it back
		mxRestMove(d, r)
	case p.visible() && !p.moving && (r.w() != d.cur.w() || r.h() != d.cur.h()): // the shortcut row came or went
		kind := mxMotionClose
		if r.h() > d.cur.h() {
			kind = mxMotionOpen
		}
		mxw.phase, d.cur = phase, r
		mxMediaMorph(r, kind)
	case p.visible() && p.moving: // nothing is rebuilt during a motion (SPEC 3.2): its end refreshes (onSettled)
	default:
		mxw.phase = phase
		if mxMediaSig(phase) != mxw.lay.sig {
			mxMediaBuild()
		}
		p.place(mxMediaGoal(phase, r))
		d.cur = r
	}
	mxMediaKeepSoon()
	mxMediaProgress(now)
	mxCardTick(now)
	mxMiniTick(now)
	mxClockTick(now)
	mxMediaCaption(now)
	mxMediaTimers(now, next)
}

// mxMediaDisplays gives every display its island, matched by name (a mirrored set is one NSScreen, so one display).
// A gone display's island hides and waits in mxw.spare for the next new one; if the card was there it is gone too
// (the next refresh puts it on another display).
func mxMediaDisplays() {
	side := currentIslandPrefs().Side // island.side: a change re-lays out (islandPrefsChanged refreshes)
	by := make(map[string]*mxDisp, len(mxw.disps))
	for _, d := range mxw.disps {
		by[d.mon.Name] = d
	}
	ds := make([]*mxDisp, 0, len(mxw.mons))
	for _, mon := range mxw.mons {
		d := by[mon.Name]
		delete(by, mon.Name)
		if d == nil {
			d = mxNewDisp()
		}
		d.mon, d.tuck = mon, mxTuckOf(mon, side)
		ds = append(ds, d)
	}
	mxw.disps = ds
	for _, d := range by {
		if d == mxw.at {
			mxMediaDropKept() // the window goes spare
			mxw.at, mxw.p = nil, nil
			mxMediaCardGone()
		}
		if d.callOn {
			mxCallLeave(d)
			d.callOn, d.call = false, mxCallShowsNone
		}
		d.p.hide()
		mxMediaZoneGone(d)
		if d.quietW != nil {
			d.quietW.stop()
		}
		d.quiet = false
		mxw.spare = append(mxw.spare, d)
	}
}

// mxNewDisp is an island for a new display: a spare one, else a new window with its fills (solid black, and white
// over it for the notch's glow), always drawn dark (light content on black).
func mxNewDisp() *mxDisp {
	if n := len(mxw.spare); n > 0 {
		d := mxw.spare[n-1]
		mxw.spare = mxw.spare[:n-1]
		return d
	}
	d := &mxDisp{}
	p := newIslandPanel("Orbithread now playing", false)
	p.onSettled = func() { // what changed during a motion shows once it ends (nothing is rebuilt during one)
		mxm.Lock()
		mxMediaQueue()
		mxm.Unlock()
	}
	p.onPress = func(tag int) {
		if d.callOn {
			mxCallPress(d, tag)
		} else {
			mxMediaPress(tag)
		}
	}
	p.onMouse = func(kind int, ev ID) { // the call's, else only the card's display's window has anything to click
		switch {
		case d.callOn:
			mxCallMouse(d, kind)
		case mxw.at == d:
			mxMediaMouse(kind, ev)
		}
	}
	p.onEsc = func() {
		if d.callOn {
			mxCallEsc()
		}
	}
	p.onRelayout = func() { // every window reports a display change: one refresh for all
		mxm.Lock()
		mxMediaQueue()
		mxm.Unlock()
	}
	name := cocoa.StringConst("AppKit", "NSAppearanceNameDarkAqua")
	if name == 0 {
		name = cocoa.String("NSAppearanceNameDarkAqua")
	}
	cocoa.Send(p.panel, "setAppearance:", cocoa.Send(cocoa.Class("NSAppearance"), "appearanceNamed:", name))
	d.black, d.glow, d.p = p.solidFill(0x000000), p.solidFill(0xFFFFFF), p
	return d
}

// mxMediaTarget is the display the card belongs on: the one it shows on; else the one whose hover area counts;
// else the pointer's (a peek, the compact pill and an island card appear there, SPEC 4).
func mxMediaTarget() *mxDisp {
	if len(mxw.disps) == 0 {
		return nil
	}
	if mxw.at != nil && mxw.phase != phaseHidden {
		return mxw.at
	}
	for _, d := range mxw.disps {
		if d.zone.on() && !d.callOn {
			return d
		}
	}
	x, y := mxMouseScreen(mxw.primaryH)
	mon := monitorAt(mxw.mons, x, y)
	for _, d := range mxw.disps {
		if d.mon.Name == mon.Name {
			return d
		}
	}
	return mxw.disps[0]
}

// mxMediaSwitch makes d the card's display. A card showing on the old one closes into its resting shape at once,
// skipping the stay (SPEC 4: one card at a time); d draws its resting shape until the refresh opens the card there.
func mxMediaSwitch(d *mxDisp) {
	old := mxw.at
	if d == nil || d == old {
		return
	}
	if old != nil && mxw.phase != phaseHidden && old.p.visible() {
		if r, vis := mxMediaRect(old, phaseHidden, 0, 0); vis {
			mxRestBuild(old)
			old.cur = r
			old.p.motion(mxGoalOn(old, phaseHidden, r), mxMotionClose)
		} // else the call is drawn there
	}
	if mxw.swiping && old != nil { // a swipe there ends where it is
		old.p.swipeTo(0, 1)
	}
	itrace("display", fmt.Sprintf("%q", d.mon.Name))
	mxMediaDropKept() // the card is built on the old display's window
	mxw.at, mxw.p = d, d.p
	mxw.phase, mxw.lay = phaseHidden, mxLayout{}
	mxw.down, mxw.slid, mxw.swiping = false, false, false
	mxw.swipeGen++
	mxScLeave()
	if in := d.p.over && !d.callOn; in != mxw.inside {
		mxw.inside = in
		mxMediaPointer(time.Now())
	}
}

// mxMediaRestOn keeps display d (not the card's) at its resting shape: behind the notch, swelling while the pointer
// rests there, or the invisible pill; nothing over a full-screen app, and the call's where it is.
func mxMediaRestOn(d *mxDisp) {
	r, vis := mxMediaRect(d, phaseHidden, 0, 0)
	switch {
	case !vis:
	case d.quiet:
		d.p.hide()
	case !d.p.visible():
		mxRestBuild(d)
		d.cur = r
		d.p.place(mxGoalOn(d, phaseHidden, r))
	case mxClockStale(d): // the clock came, went or changed (island.showTime)
		mxRestBuild(d)
		d.cur = r
		d.p.motion(mxGoalOn(d, phaseHidden, r), mxMotionSwell)
	default:
		mxRestMove(d, r)
	}
}

// mxRestMove moves d's visible resting shape to r: first contact's swell, or back, on the swell's spring; anything
// else (the display changed) at once.
func mxRestMove(d *mxDisp, r iRect) {
	if r == d.cur {
		return
	}
	rest := func(x iRect) bool { return x == mxRestOf(d, false) || x == mxRestOf(d, true) }
	g := mxGoalOn(d, phaseHidden, r)
	if rest(r) && rest(d.cur) {
		d.p.motion(g, mxMotionSwell)
	} else {
		d.p.set(g, false)
	}
	d.cur = r
}

// mxRestBuild gives d's window an empty content box, the resting shape's (the card's content fades out).
func mxRestBuild(d *mxDisp) ID {
	r := mxRestOf(d, false)
	cocoa.Send(d.p.panel, "setTitle:", cocoa.String("Orbithread now playing (tucked away)"))
	if mxClockShows(d) { // the clock's shape, with the time in it
		r = mxRestShape(d)
	}
	box := d.p.newContent(r.w(), r.h())
	mxClockFill(d, box)
	return box
}

// mxMediaHide takes every display's island off screen, except where the call is.
func mxMediaHide() {
	for _, d := range mxw.disps {
		if !d.callOn {
			d.p.hide()
		}
	}
	mxMediaCardGone()
}

// mxMediaCardGone: the card's window is off screen (or gone). The mouse can't be on it any more: the machine is told
// (once).
func mxMediaCardGone() {
	mxw.down, mxw.slid, mxw.swiping = false, false, false
	mxw.swipeGen++ // a released swipe's flight stops
	mxw.phase = phaseHidden
	mxScLeave()
	if mxw.inside {
		mxw.inside = false
		mxMediaPointer(time.Now())
		cocoa.Async(mxMediaRefresh) // the machine may want something else now
	}
}

// mxMediaZoneOn: the pointer is in a hover area that counts (on any display).
func mxMediaZoneOn() bool {
	for _, d := range mxw.disps {
		if d.zone.on() && !d.callOn {
			return true
		}
	}
	return false
}

// mxMediaPointer tells the machine whether the pointer is on the island: on the card's shape (not while it is
// tucked away: the hover area's rest decides then), or in a hover area that counts.
func mxMediaPointer(now time.Time) {
	on := mxw.inside && !mxw.tucked || mxMediaZoneOn()
	mxm.Lock()
	mxm.m.pointer(now, on)
	mxm.Unlock()
}

// mxMediaTimers asks for the next refresh (the phase changing by itself, an error going away) and keeps the hover
// areas and the full-screen checks up while the island needs them. The progress bar needs none: Core Animation
// moves it.
func mxMediaTimers(now time.Time, next time.Duration) {
	want := func(d time.Duration) {
		if d > 0 && (next == 0 || d < next) {
			next = d
		}
	}
	if mxw.err != "" {
		want(mxw.errAt.Add(mxMediaErrShow).Sub(now))
	}
	want(mxw.sc.next(now)) // an arm or a ✓ / ✕ runs out
	want(mxClockNext(now)) // the clock's minute
	if mxw.phase == phaseExpanded && len(mxw.cards) > 0 {
		want(cardNextTick(mxw.cards[0], now)) // the card's countdown
	}
	if mxw.phase == phaseMini {
		want(miniNextTick(mxw.mini, now)) // the timer pill's
	}
	mxw.timerGen++
	if next > 0 {
		gen := mxw.timerGen
		cocoa.AfterExact(next+time.Millisecond, func() { // the stay and the peek are delays the user feels (SPEC 3.1.6)
			if mxw.timerGen == gen {
				mxMediaRefresh()
			}
		})
	}
	mxMediaHoverAreas()
}

// mxMediaHoverAreas keeps each display's full-screen check and its hover area over the notch or the pill while the
// island watches it (Reveal on, no full-screen app there); without it that zone counts no more.
func mxMediaHoverAreas() {
	for _, d := range mxw.disps {
		if d.quietW == nil { // always: the windows may show over full screen, and only a call does
			d.quietW = newQuietWatch(func(q bool) { mxMediaQuiet(d, q) })
		}
		d.quietW.watch(d.mon.Bounds)
		if d.callOn {
			mxCallHoverArea(d)
			continue
		}
		if !mxw.want || !mxw.prefs.Reveal || d.quiet {
			mxMediaZoneGone(d)
			continue
		}
		if d.hov == nil {
			d.hov = newHoverArea("Orbithread hover area", func(in bool) { mxMediaZone(d, in) })
		}
		wings := int32(0)
		if d == mxw.at {
			wings = mxMediaWings(d.tuck, mxw.phase)
		}
		d.hov.show(d.tuck.hover(wings), mxw.primaryH) // SPEC 3.1.1: the real notch, or the pill's area; and the wings
	}
}

// mxMediaZoneGone takes d's hover area away; if it counted, the machine is told (on the next turn: this runs
// inside a refresh).
func mxMediaZoneGone(d *mxDisp) {
	if d.hov != nil {
		d.hov.hide()
	}
	was := d.zone.on()
	d.zone.reset()
	d.restGen++
	if was {
		mxMediaPointer(time.Now())
		cocoa.Async(mxMediaRefresh)
	}
}

// mxMediaZone: the pointer entered or left d's hover area. Where the card doesn't show (and no close runs) it has to
// rest there first, while the notch swells; otherwise it counts at once. Counting on another display than the
// card's moves the card there.
func mxMediaZone(d *mxDisp, in bool) {
	if d.callOn {
		mxCallZone(d, in)
		return
	}
	now := time.Now()
	was, swelled := mxMediaZoneOn(), d.zone.resting()
	card := d == mxw.at && !mxw.tucked
	d.zone.at(now, in, !card && !d.p.closing())
	if left := d.zone.restLeft(now); left > 0 {
		mxMediaRest(d, left)
	}
	moved := d.zone.on() && d != mxw.at
	if moved {
		mxMediaSwitch(d)
	}
	if on := mxMediaZoneOn(); on != was || d.zone.resting() != swelled || moved {
		if on != was {
			mxMediaPointer(now)
		}
		mxMediaRefresh() // in the same turn as the event: the swell's first frame is the next one
	}
}

// mxMediaRest runs d's rest timer: when it ends with the pointer still in the hover area, the island opens there.
func mxMediaRest(d *mxDisp, left time.Duration) {
	d.restGen++
	gen := d.restGen
	cocoa.AfterExact(left, func() { // SPEC 3.1.6: a 100 ms rest mustn't land 10 ms late
		if d.restGen != gen || d.callOn {
			return
		}
		now := time.Now()
		if d.zone.rested(now, d.hov != nil && d.hov.still()) {
			itrace("edge.open")
			mxMediaSwitch(d)
			mxMediaPointer(now)
			mxMediaRefresh()
		} else if !d.zone.resting() { // it left without an exit: the notch springs back
			mxMediaRefresh()
		} else if left := d.zone.restLeft(now); left > 0 { // the timer came early
			mxMediaRest(d, left)
		}
	})
}

// mxMediaQuiet is a full-screen check's result for d.
func mxMediaQuiet(d *mxDisp, q bool) {
	if q != d.quiet {
		d.quiet = q
		mxMediaRefresh()
	}
}

// mxMediaGoal is where the card's display's shape goes for phase at r (mxGoalOn).
func mxMediaGoal(phase islandPhase, r iRect) mxGoal { return mxGoalOn(mxw.at, phase, r) }

// mxGoalOn is where d's shape goes for phase at r: solid black (the look's Ink on a display without a notch), flush
// with the top, only its bottom corners round (the look's), in a window that also holds the card (or the settings)
// it may open into. Tucked away it has no shadow and takes no
// click: behind the notch it glows while it swells; the invisible pill is see-through, and turns black at once when
// the open starts (decision 11). Wings have no shadow and take no click either (SPEC 5).
func mxGoalOn(d *mxDisp, phase islandPhase, r iRect) mxGoal {
	cw, ch := mxMediaSize(phaseExpanded) // as wide as a wide card when one shows (the settings are mxOpenW)
	room, _ := mxMediaRect(d, phaseExpanded, max(cw, mxOpenW()), max(ch, mxMediaSetH))
	st := mxStyle()
	art := uint32(0)
	if mxw.item != nil && mxw.art != 0 && mxw.artTinted {
		art = mxw.artColor
	}
	if ink := mxInkOn(d.tuck, st, art); ink != d.ink {
		setFillColor(d.black, ink)
		d.ink = ink
	}
	g := mxGoal{R: r, Rad: mxCardRad(st), Flush: true, Mon: d.mon.Bounds, Room: room, PrimaryH: mxw.primaryH,
		Passive: phase == phaseHidden || mxMediaWingRoom(phase) > 0, // tucked away or wings: clicks go to the app below
		Fills:   []mxFill{{View: d.black, Alpha: 1, Snap: true}, {View: d.glow}}}
	g.Card = !g.Passive // the card and the settings move on the opening style, the wings and the rest on Swell's
	if mxMediaWingRoom(phase) > 0 {
		g.Rad, g.NoShadow = mxWingsRad, true
	}
	if phase == phaseHidden {
		g.Rad, g.NoShadow = mxNotchRad, true
		switch {
		case mxClockShows(d): // the clock's wings (or its pill), opaque
			g.Rad = mxWingsRad
		case d.tuck.Pill:
			if _, rad, flush, vis := mxRestLook(d.tuck, false, st, mxRestShows(mxw.prefs)); vis { // the look's rest shape
				g.Rad, g.Flush = rad, flush
			} else {
				g.Fills[0].Alpha = 0
			}
		case d.zone.resting():
			g.Fills[1].Alpha = mxGlowAlpha
		}
	}
	return g
}

// mxMediaSize is the island's size in phase (points).
func mxMediaSize(phase islandPhase) (int32, int32) {
	switch {
	case phase == phaseSettings:
		return mxOpenW(), mxMediaSetH
	case mxMediaWingRoom(phase) > 0:
		return mxMediaWings(mxw.at.tuck, phase), 0
	}
	w := mxOpenW()
	if cardsWide(mxw.cards) {
		w = max(w, mxMediaWideW)
	}
	return w, mxOpenH(mxw.cards, mxMediaShown(), mxMediaRowShows())
}

// mxMediaCard: phase draws as the open card (with or without media; where the shortcut row goes).
func mxMediaCard(phase islandPhase) bool {
	return phase != phaseSettings && phase != phaseHidden && mxMediaWingRoom(phase) == 0
}

// mxMediaWingRoom is how much each of phase's wings shows (SPEC 4): the compact pill's, a waiting card's, the timer
// pill's (SYNC 2d), at least the design's Wings; 0 = phase has none.
func mxMediaWingRoom(phase islandPhase) int32 {
	need := int32(0)
	switch {
	case mxMediaCompact(phase):
		need = mxWingArtRoom
	case phase == phaseWaiting:
		need = mxWingWordRoom
	case phase == phaseMini:
		need = max(mxw.miniRoom, mxWingTimeRoom)
	default:
		return 0
	}
	return max(need, mxStyle().Wings)
}

// mxMediaWings is how wide phase's wings are on a display tucked as t (0 = phase has none).
func mxMediaWings(t mxTuck, phase islandPhase) int32 {
	if room := mxMediaWingRoom(phase); room > 0 {
		return mxWingsWidth(t, room)
	}
	return 0
}

// mxMediaRowShows: the open card has the shortcut row (the setting is on and Home has shortcuts).
func mxMediaRowShows() bool {
	row, _ := islandRow(mxw.scList, mxw.prefs.Shortcuts)
	return len(row) > 0
}

// mxMediaCompact: phase draws as the compact pill (without an item it is the idle card: islandidle.go).
func mxMediaCompact(phase islandPhase) bool { return phase == phaseCompact && mxw.item != nil }

// mxMediaRect is where d's island goes at w×h for phase: tucked away its resting (or swelling) shape, wings w wide
// at the notch's height, else the layout grown out of its notch or pill, flush with the top. false = the call is on
// d (the media island yields it).
func mxMediaRect(d *mxDisp, phase islandPhase, w, h int32) (iRect, bool) {
	r := d.tuck.grown(w, h)
	switch {
	case phase == phaseHidden:
		r = mxRestShape(d)
	case mxMediaWingRoom(phase) > 0:
		r = mxWingsRect(d.tuck, mxMediaWings(d.tuck, phase))
	}
	return r, !d.callOn
}

// mxSetArt shows src: a retained NSImage made from a (which ShowMediaIsland readied), and a's dominant colour.
func mxSetArt(src string, a mxArtPrep) {
	if itraceOn() {
		defer func(t time.Time) { itrace("art", usSince(t), len(src)) }(time.Now())
	}
	if a.src != src { // not the art ShowMediaIsland readied last: ready it here
		a = prepArt(src)
	}
	mxw.artSrc = src
	if mxw.art != 0 {
		cocoa.Release(mxw.art)
		mxw.art = 0
	}
	mxw.artColor, mxw.artTinted = a.color, a.tinted
	if a.png != nil {
		if img := cocoa.Image(a.png, cocoa.Size{W: mxArtPx / 2, H: mxArtPx / 2}); img != 0 {
			mxw.art = cocoa.Retain(img)
		}
	}
}

// mxMediaSig is what the layout of phase depends on (it is rebuilt when this changes).
func mxMediaSig(phase islandPhase) string {
	dark := mxw.p.dark()
	if phase == phaseHidden { // behind the notch: nothing in it, or the clock
		return fmt.Sprintf("%d %v %q", phase, dark, mxClockSig(mxw.at))
	}
	if mxMediaCard(phase) { // the card is the same layout in every phase that draws it
		phase = phaseExpanded
	}
	s := fmt.Sprintf("%d %v %06X %v %q %d %d %d %v", phase, dark, mxAccent(dark), mxw.skipping, mxw.err, mxw.art,
		len(mxw.cards), mxMediaNotchH(), mxw.at.tuck.Pill) // the content sits below the notch (or the pill's strip)
	if it := mxw.item; it != nil {
		s += fmt.Sprintf("|%q %q %q %q %q %v %v %v %v", it.DeviceID, it.Title, it.App, it.Artist, it.Device, it.Playing,
			it.CanPrev, it.CanNext, it.DurationMs > 0)
	}
	if phase == phaseSettings {
		s += fmt.Sprintf("|%+v", mxw.prefs)
	}
	if phase == phaseWaiting && len(mxw.cards) > 0 {
		c := mxw.cards[0]
		s += fmt.Sprintf("|%q %q %q %q", c.Kind, c.Icon, c.Accent, cardTitle(c))
	}
	if m := mxw.mini; phase == phaseMini && m != nil { // its time ticks without a rebuild (mxMiniTick)
		s += fmt.Sprintf("|%q %q %q %q", m.Icon, m.Accent, m.Title, m.Text)
	}
	if mxMediaCard(phase) {
		btns, looks, _ := mxMediaRow(time.Now())
		s += fmt.Sprintf("|%v %v", btns, looks)
		if len(mxw.cards) > 0 { // the first card as drawn; its countdown ticks without a rebuild (mxCardTick)
			c := mxw.cards[0]
			s += fmt.Sprintf("|%q %q %q %q %q %v %q %d %d %v %q %q %d %q", c.ID, c.Kind, c.Icon, cardTitle(c),
				cardText(c, mxw.inside), c.Buttons, c.Accent, len(cardCountdown(c.Ends, time.Now())), len(mxw.cards),
				c.Progress, c.Style, c.Steps, c.Step, c.Note)
			if c.Thumb != "" {
				h := fnv.New64a()
				h.Write([]byte(c.Thumb))
				s += fmt.Sprintf(" %x", h.Sum64())
			}
		}
	}
	return s
}

// mxMediaAccent is the island's accent: the user's own (island.accent) made readable, else the art's dominant colour
// made readable (islandTint), else the system's.
func mxMediaAccent(dark bool) uint32 {
	if mxw.art != 0 && mxw.artTinted {
		_, a := islandTint(mxw.artColor, dark)
		return mxLookAccent(mxw.prefs.Look, dark, a)
	}
	return mxLookAccent(mxw.prefs.Look, dark, mxAccent(dark))
}

// mxMediaRow is the shortcut row at now: its buttons (⋯ last when they don't all fit), how each looks, and the
// shortcuts behind ⋯. No buttons = no row.
func mxMediaRow(now time.Time) (btns []mxBtn, looks []scLook, more []IslandShortcut) {
	row, more := islandRow(mxw.scList, mxw.prefs.Shortcuts)
	for _, sc := range row {
		l := mxw.sc.look(now, sc.ID)
		btns, looks = append(btns, mxScButton(sc, l)), append(looks, l)
	}
	if len(more) > 0 {
		l := mxw.sc.lookOf(now, more)
		btns, looks = append(btns, mxScMoreButton(l)), append(looks, l)
	}
	return btns, looks, more
}

// mxMediaBuild puts mxw.phase's layout on the island's shape in place of the one there; it shows, or fades in, with
// the next place or motion. The card is kept built while something else shows (SPEC 3.2): leaving it stows it, and
// coming back to it unstows it with no build when nothing it shows changed.
func mxMediaBuild() {
	sig, card := mxMediaSig(mxw.phase), mxMediaCard(mxw.phase)
	if !card && mxw.lay.card {
		mxMediaStow()
	}
	if card && mxw.kept.box != 0 {
		if mxw.kept.sig == sig && mxw.p.unstow(mxw.kept.box) {
			mxw.lay, mxw.kept = mxw.kept, mxLayout{}
			cocoa.Send(mxw.p.panel, "setTitle:", cocoa.String(mxw.lay.title))
			itrace("unstow", mxw.phase)
			return
		}
		mxMediaDropKept()
	}
	mxMediaLayOut(sig, mxw.p.newContent)
}

// mxMediaStow keeps the card on screen built (mxw.kept) while the next layout shows.
func mxMediaStow() {
	mxMediaDropKept()
	if mxw.p.stow(mxw.lay.box) {
		mxw.kept = mxw.lay
	}
	mxw.lay = mxLayout{}
}

// mxMediaDropKept removes the kept card: what it shows changed, or its display goes to another use.
func mxMediaDropKept() {
	if mxw.kept.box != 0 && mxw.p != nil {
		mxw.p.dropStowed(mxw.kept.box)
	}
	mxw.kept = mxLayout{}
}

// mxMediaKeepCard builds the card again out of sight when what it shows changed while something else is on screen,
// so the next open needs no build (SPEC 3.2). Never during a motion (the refresh at its end does it) or a swipe.
func mxMediaKeepCard() {
	p := mxw.p
	if p == nil || mxw.lay.card || p.moving || mxw.swiping || !p.visible() {
		return
	}
	sig := mxMediaSig(phaseExpanded)
	if mxw.kept.box != 0 && mxw.kept.sig == sig {
		return
	}
	mxMediaDropKept()
	d := mxw.at
	lay, phase, cur, title := mxw.lay, mxw.phase, d.cur, cocoa.GoString(cocoa.Send(p.panel, "title"))
	mxw.phase = phaseExpanded
	w, h := mxMediaSize(phaseExpanded)
	d.cur, _ = mxMediaRect(d, phaseExpanded, w, h) // where it opens: the island trace's buttons and bar are there
	mxMediaLayOut(sig, p.newStowed)
	mxw.kept, mxw.lay, mxw.phase, d.cur = mxw.lay, lay, phase, cur
	cocoa.Send(p.panel, "setTitle:", cocoa.String(title))
}

// mxMediaKeepSoon runs mxMediaKeepCard in a main-thread turn of its own when the kept card is out of date, so a
// refresh that rebuilds what is on screen doesn't also build the card.
func mxMediaKeepSoon() {
	if mxw.keepQueued || mxw.p == nil || mxw.lay.card || (mxw.kept.box != 0 && mxw.kept.sig == mxMediaSig(phaseExpanded)) {
		return
	}
	mxw.keepQueued = true
	cocoa.Async(func() {
		mxw.keepQueued = false
		mxMediaKeepCard()
	})
}

// mxMediaLayOut lays mxw.phase out (built from sig) in a box from newBox: newContent puts it in place of the one on
// screen, newStowed out of sight.
func mxMediaLayOut(sig string, newBox func(w, h int32) ID) {
	p := mxw.p
	dark := p.dark()
	if itraceOn() {
		t0 := time.Now()
		defer func() {
			title, playing := "", false
			if it := mxw.item; it != nil {
				title, playing = it.Title, it.Playing
			}
			skip := "" // bench/analyze.py: "" = nothing waits (it was the busy action's name)
			if mxw.skipping {
				skip = "skip"
			}
			itrace("build", usSince(t0), mxw.phase, playing, fmt.Sprintf("%q", title), fmt.Sprintf("%q", skip))
		}()
	}
	barWas := -1.0
	if old := mxw.lay; old.fill != 0 && old.barIn.fill == old.fill { // the new bar (if any) carries on from this one
		barWas = mxBarPart(mxBarShown(old.fill), old.progW, old.progRect[2])
	}
	// a new fill may reuse the old one's address: the fresh barIn never takes it for the planned one
	mxw.lay = mxLayout{sig: sig, card: mxMediaCard(mxw.phase), barWas: barWas}
	defer func() { mxw.lay.title = cocoa.GoString(cocoa.Send(p.panel, "title")) }()
	w, h := mxMediaSize(mxw.phase)
	if mxw.phase == phaseHidden { // the resting shape: nothing in it
		mxw.lay.box = mxRestBuild(mxw.at)
		mxw.lay.content = mxw.lay.box
		return
	}
	if ww := mxMediaWings(mxw.at.tuck, mxw.phase); ww > 0 { // the notch's height: no content below it
		r, _ := mxMediaRect(mxw.at, mxw.phase, ww, 0)
		mxw.lay.box = newBox(r.w(), r.h())
		mxw.lay.content = mxw.lay.box
		mxMediaWingsLayout(mxw.lay.content, r.w(), r.h(), dark)
		return
	}
	nh := mxMediaNotchH()
	mxw.lay.box = newBox(w, h+nh)                              // shows (or fades in) with the next place or motion
	mxw.lay.content = mxBox(mxw.lay.box, mxFr(0, nh, w, h), 0) // the content goes below the notch (or the pill's menu bar strip)
	switch {
	case mxw.phase == phaseSettings:
		mxMediaSettingsLayout(mxw.lay.content, w, h, dark)
	default:
		mxMediaCardLayout(mxw.lay.content, w, h, dark)
	}
}

// mxMediaNotchH is how far down a layout puts its content: below the notch, or the pill's menu bar strip.
func mxMediaNotchH() int32 { return mxw.at.tuck.Area.h() }

// mxMediaMorph moves the visible island into mxw.phase at r with a motion of kind (an open's spring, a close's
// ease-out): the new layout is built first and fades in as the old one fades out; a swiped (faded) island comes back
// to full opacity on the way. A card that flew off the top is back at its resting shape at once.
func mxMediaMorph(r iRect, kind mxMotion) {
	mxMediaBuild()
	g := mxMediaGoal(mxw.phase, r)
	if mxw.flung {
		mxw.flung = false
		mxw.p.set(g, false)
		mxw.p.swipeTo(0, 1)
		return
	}
	mxw.p.motion(g, kind)
}

// mxMediaCardLayout fills box (w×h) with the card — art, title, second line, controls and progress, with ⚙ up
// beside the notch (mxMediaGear); without an item a music tile and a hint; under it the shortcut row when it shows (the
// compact pill is wings: mxMediaWingsLayout). With island cards (docs/SYNC.md 2c) the first one sits above the media
// part (mxCardSection), or alone instead of the idle text.
func mxMediaCardLayout(box ID, w, h int32, dark bool) {
	p, it := mxw.p, mxw.item
	full := h // the row (if any) goes under the card's content, which keeps its own height
	oy := int32(0)
	cards := len(mxw.cards) > 0
	if cards {
		oy = mxCardSecH(mxw.cards[0])
	}
	fr := func(x, y, w, h int32) cocoa.Rect { return mxFr(x, y+oy, w, h) } // the media part, under the card
	white := mxSystemColor("labelColor", cocoa.RGB(0, 0, 0))
	sub := mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A))
	if cards && !mxMediaShown() { // the card alone (and the row)
		mxHit(box, mxFr(0, 0, w, full))
		var btns []mxBtn
		var frames []cocoa.Rect
		var looks []scLook
		if full > oy {
			btns, frames, looks = mxMediaRowLayout(box, oy-2, w, 10, nil, nil, white, sub)
		}
		mxw.lay.btns = btns
		mxMediaDrawBtns(box, btns, frames, 0, looks, dark)
		mxCardSection(box, w, dark)
		mxMediaCaption(time.Now())
		cocoa.Send(p.panel, "setTitle:", cocoa.String("Orbithread: "+cardTitle(mxw.cards[0])))
		return
	}
	st := mxStyle()
	g := mxPlayerGeom(st, w, it) // the player layout (island.player): the same places as the Windows island's
	h = g.H
	red := mxSystemColor("systemRedColor", cocoa.RGB(0xDC, 0x26, 0x26))
	dim := func(v ID) { // a pending ⏮ or ⏭: the title, artist and art at half until the new track arrives
		if mxw.skipping {
			cocoa.Send(v, "setAlphaValue:", mxSkipDim)
		}
	}
	pr := func(r pRect) cocoa.Rect { return fr(r.X, r.Y, r.W, r.H) }
	art, artRad := pr(g.Art), float64(g.ArtRad)
	if g.ArtFlush { // Cover: square, flush with the island's left, cut by its corners
		artRad = 0
	}
	a := g.Art.W
	switch {
	case it != nil && mxw.art != 0:
		dim(mxImageView(box, art, mxw.art, artRad))
	case it != nil:
		dim(mxChip(box, art, mxColorFor(it.DeviceID+it.App), 1, artRad))
		dim(mxSymbolView(box, art, "music.note", "♪", float64(a)*0.45, cocoa.RGB(255, 255, 255)))
	default: // nothing playing
		mxChip(box, art, 0x808080, 0.22, artRad)
		mxSymbolView(box, art, "music.note", "♪", float64(a)*0.45, sub)
	}

	var btns []mxBtn
	if it != nil {
		btns = mxMediaButtons(it, true)
	}
	mxw.lay.btns = btns
	frames := make([]cocoa.Rect, len(btns))
	for i, b := range btns { // ⏮ ⏯ ⏭ where the layout puts them (⚙ is up beside the notch: mxMediaGear)
		switch b.Act {
		case model.MediaPrevious:
			frames[i] = pr(g.Prev)
		case model.MediaNext:
			frames[i] = pr(g.Next)
		default:
			frames[i] = pr(g.Play)
		}
	}
	if st.Player == PlayerCard { // the grab handle, at the bottom: swipe up to close
		gy := h - 5 - islandGripH
		mxChip(box, fr(w/2-islandGripW/2, gy, islandGripW, islandGripH), 0x808080, 0.4, islandGripH/2)
	}
	title, line := g.Title, g.Sub // no line: Wide, the title and the artist on one line
	if it == nil {
		idle := currentIslandIdle(time.Now()) // the date, the next meeting, a phone's battery (islandidle.go)
		mxLabel(box, pr(title), idle.Title, 14, mxSemibold, white, false, 0)
		if !line.none() {
			mxLabel(box, pr(line), idle.Sub, 11, mxRegular, sub, false, 0)
		}
	} else {
		name, text, col := mxMediaName(it), mxMediaSub(it), sub
		if mxw.err != "" {
			text, col = mxw.err, red
		}
		if line.none() && text != "" && mxw.err == "" {
			name += " · " + text
		}
		dim(mxLabel(box, pr(title), name, 14, mxSemibold, white, false, 0))
		if !line.none() {
			l := mxLabel(box, pr(line), text, 11, mxRegular, col, false, 0)
			if mxw.err == "" {
				dim(l)
			}
		}
		if it.DurationMs > 0 { // the layout's progress line (Compact's ring: a line along the bottom of the text)
			p := g.Prog
			if g.ProgRing || p.none() {
				p = pRect{title.X, g.H - 7, title.W, 3}
			}
			bx, by, bw := float64(p.X), float64(p.Y+oy), float64(p.W)
			track, fill := uint32(0x000000), uint32(0x18181B)
			ta, fa := 0.12, 0.9
			if dark {
				track, fill, ta = 0xFFFFFF, 0xFAFAFA, 0.18
			}
			if mxw.art != 0 && mxw.artTinted || mxw.prefs.Look.Accent != 0 { // the art's colour, or the user's
				fill, fa = mxMediaAccent(dark), 1
			}
			mxChip(box, cocoa.Rect{X: bx, Y: by, W: bw, H: 3}, track, ta, 1.5)
			mxw.lay.fill = mxBarFill(box, cocoa.Rect{X: bx, Y: by, W: bw, H: 3}, fill, fa)
			mxw.lay.progW, mxw.lay.progRect = bw, [3]float64{bx, by, 3}
			if itraceOn() {
				l, t := int32(bx)+mxw.at.cur.L, int32(by)+mxw.at.cur.T+mxMediaNotchH()
				itrace("bar", l, t, l+int32(bw), t+3)
			}
		}
	}
	if it != nil {
		mxw.lay.open = [4]float64{float64(g.Art.X), float64(oy), float64(max(title.r(), g.Art.r())), float64(oy + h)}
	}
	var looks []scLook // the row's buttons' (from index rowAt in btns)
	rowAt := len(btns)
	if full > oy+h {
		btns, frames, looks = mxMediaRowLayout(box, oy+h-2, w, 10, btns, frames, white, sub)
		mxw.lay.btns = btns
	}
	mxHit(box, mxFr(0, 0, w, full))
	mxMediaDrawBtns(box, btns, frames, rowAt, looks, dark)
	if cards {
		mxCardSection(box, w, dark)
	}
	mxMediaGear(w, dark)
	mxMediaCaption(time.Now())
	t := "Orbithread: nothing playing"
	if it != nil {
		t = "Now playing on " + CleanDisplay(it.Device, 32) + ": " + mxMediaName(it)
		if a := CleanDisplay(it.Artist, 64); a != "" {
			t += " by " + a
		}
	}
	if cards {
		t = "Orbithread: " + cardTitle(mxw.cards[0]) + ". " + t
	}
	cocoa.Send(p.panel, "setTitle:", cocoa.String(t))
}

// mxMediaGear puts the card's ⚙ (Island settings; there is no ×: swipe the card away) at the top right of the
// island, beside the notch or in the pill's strip above the content, lined up with an island card's ×. It is on the
// island's box, not the content box, so it rides the box's right edge as the card opens.
func mxMediaGear(w int32, dark bool) {
	b := mxBtn{Act: "settings", Symbol: "gearshape", Tip: "Island settings", Style: mxClose}
	tag := len(mxw.lay.btns)
	mxw.lay.btns = append(mxw.lay.btns, b)
	f := mxFr(w-8-mxColBtn, (mxMediaNotchH()-mxColBtn)/2, mxColBtn, mxColBtn)
	mxw.p.mxButton(mxw.lay.box, f, b, tag, dark)
	if itraceOn() {
		itrace("btn", b.Act, int32(f.X+f.W/2)+mxw.at.cur.L, int32(f.Y+f.H/2)+mxw.at.cur.T)
	}
}

// mxMediaWingsLayout fills box (w×h, the wings) with something either side of the notch (SPEC 4): the compact pill's
// art and a playing indicator, or a waiting card's icon in its colour and a short word. They follow a pending press:
// ⏯ flips the indicator, ⏮ or ⏭ dims the art. Nothing in them takes a click.
func mxMediaWingsLayout(box ID, w, h int32, dark bool) {
	p, it := mxw.p, mxw.item
	s, pad := int32(mxWingsArt), int32(mxWingsPad)
	left, right := mxFr(pad, (h-s)/2, s, s), mxFr(w-pad-s, (h-s)/2, s, s)
	if mxw.phase == phaseMini { // the timer pill (SYNC 2d): its icon in the accent's colour, the time left in the right wing
		m := mxw.mini
		if m == nil {
			return
		}
		mc := miniCard(*m)
		acc := cardAccent(mc, dark, mxMediaAccent(dark))
		mxChip(box, left, acc, 0.2, float64(s)/2)
		mxSymbolView(box, left, islandSymbol(cardIcon(mc)), "•", 11, mxColor(acc, 1))
		if mxw.miniWords { // else only the icon: never cut-off words
			room := mxWingRoom(mxw.at.tuck, w)
			mxw.lay.miniTime = mxLabel(box, mxFr(w-room+2, (h-16)/2, room-2-pad, 16), miniText(*m, time.Now()), mxWingsText,
				mxSemibold, mxColor(acc, 1), true, 1)
		}
		t := "Orbithread: Timer"
		if n := CleanDisplay(m.Title, 80); n != "" {
			t = "Orbithread: " + n
		}
		cocoa.Send(p.panel, "setTitle:", cocoa.String(t))
		return
	}
	if mxw.phase == phaseWaiting {
		if len(mxw.cards) == 0 {
			return
		}
		c := mxw.cards[0]
		acc := cardAccent(c, dark, mxMediaAccent(dark))
		mxChip(box, left, acc, 0.2, float64(s)/2)
		mxSymbolView(box, left, islandSymbol(cardIcon(c)), "•", 11, mxColor(acc, 1))
		room := mxWingRoom(mxw.at.tuck, w) // right-aligned in what shows of the wing; a longer word truncates
		mxLabel(box, mxFr(w-room+2, (h-16)/2, room-2-pad, 16), cardWord(c), mxWingsText, mxSemibold, mxColor(acc, 1),
			false, 1)
		cocoa.Send(p.panel, "setTitle:", cocoa.String("Orbithread: "+cardTitle(c)+" (waiting)"))
		return
	}
	dim := func(v ID) { // a pending ⏮ or ⏭
		if mxw.skipping {
			cocoa.Send(v, "setAlphaValue:", mxSkipDim)
		}
	}
	if mxw.art != 0 {
		dim(mxImageView(box, left, mxw.art, 5))
	} else {
		dim(mxChip(box, left, mxColorFor(it.DeviceID+it.App), 1, 5))
		dim(mxSymbolView(box, left, "music.note", "♪", 10, cocoa.RGB(255, 255, 255)))
	}
	if it.Playing {
		v := mxSymbolView(box, right, "waveform", "♫", 13, mxColor(mxMediaAccent(dark), 1))
		cocoa.Send(v, "setWantsLayer:", true) // mxPulse animates its layer
		mxPulse(v)
	} else {
		mxSymbolView(box, right, "pause.fill", "Ⅱ", 11, mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A)))
	}
	t := "Now playing on " + CleanDisplay(it.Device, 32) + ": " + mxMediaName(it)
	if !it.Playing {
		t = "Paused on " + CleanDisplay(it.Device, 32) + ": " + mxMediaName(it)
	}
	cocoa.Send(p.panel, "setTitle:", cocoa.String(t))
}

// mxMediaShown: the open card has its media part — something to show, or no island card (but a quiet one) instead
// of "Nothing playing".
func mxMediaShown() bool { return mxw.item != nil || !cardsWaiting(mxw.cards) }

// mxMediaRowLayout adds the shortcut row at y (its buttons after btns / frames, their captions' labels) and
// returns the buttons, frames and the row's looks.
func mxMediaRowLayout(box ID, y, w, pad int32, btns []mxBtn, frames []cocoa.Rect, white, sub ID) ([]mxBtn, []cocoa.Rect, []scLook) {
	row, looks, _ := mxMediaRow(time.Now())
	xs := islandRowXs(len(row), pad, mxScBtn, mxScGap)
	for i, b := range row {
		f := mxFr(xs[i], y, mxScBtn, mxScBtn)
		btns, frames = append(btns, b), append(frames, f)
		if id := mxScID(b.Act); id != "" {
			mxw.lay.scFrames = append(mxw.lay.scFrames, mxScFrame{id, f})
		} else {
			mxw.lay.scMore = f
		}
	}
	if n := len(xs); n > 0 {
		x := xs[n-1] + mxScBtn + 10
		mxw.lay.capT = mxLabel(box, mxFr(x, y+1, w-14-x, 16), "", 12, mxSemibold, white, false, 0)
		mxw.lay.capS = mxLabel(box, mxFr(x, y+17, w-14-x, 15), "", 11, mxRegular, sub, false, 0)
	}
	return btns, frames, looks
}

// mxMediaDrawBtns puts the buttons on box (tags: their indexes); the row's shortcuts (from rowAt) dim under a
// spinner while they run.
func mxMediaDrawBtns(box ID, btns []mxBtn, frames []cocoa.Rect, rowAt int, looks []scLook, dark bool) {
	for i, b := range btns {
		btn := mxw.p.mxButton(box, frames[i], b, i, dark)
		if itraceOn() && b.Act != "" {
			itrace("btn", b.Act, int32(frames[i].X+frames[i].W/2)+mxw.at.cur.L, int32(frames[i].Y+frames[i].H/2)+mxw.at.cur.T+mxMediaNotchH())
		}
		if i >= rowAt && i-rowAt < len(looks) && looks[i-rowAt] == scRunning {
			cocoa.Send(btn, "setAlphaValue:", float64(0.3))
			mxSpinner(box, frames[i])
		}
	}
}

// mxCardSection draws the first island card at the top of box (docs/SYNC.md 2c): a tinted round icon, the title,
// the text (a Secret one masked until the mouse is on the island), the countdown to Ends at the right, × above
// "+N" (cards waiting), the buttons (tags after mxw.lay.btns) and a hairline when the media part follows.
func mxCardSection(box ID, w int32, dark bool) {
	p, c := mxw.p, mxw.cards[0]
	acc := cardAccent(c, dark, mxMediaAccent(dark))
	label := mxSystemColor("labelColor", cocoa.RGB(0, 0, 0))
	sub := mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A))
	mxw.lay.cardID, mxw.lay.cardCount = c.ID, 0
	ic := mxFr(12, 12, 34, 34)
	if img := mxThumb(c, 34); img != 0 { // a picture instead (islandthumb.go)
		ic = mxFr(12, 12, thumbW(34), 34)
		mxImageView(box, ic, img, 6)
	} else {
		mxChip(box, ic, acc, 0.2, 17)
		mxSymbolView(box, ic, islandSymbol(cardIcon(c)), "•", 15, mxColor(acc, 1))
	}
	bs := mxCardButtons(c)
	colX := w - 8 - mxColBtn
	x0 := mxFr(colX, 9, mxColBtn, mxColBtn)
	right := colX - 10
	if cd := cardCountdown(c.Ends, time.Now()); cd != "" {
		cw := mxTextWidth("0"+cd, 20, mxSemibold) // room for a wider digit as it counts
		mxw.lay.cardCount = mxLabel(box, mxFr(right-cw, 12, cw, 26), cd, 20, mxSemibold, mxColor(acc, 1), true, 1)
		right -= cw + 8
	}
	if more := cardMore(mxw.cards); more != "" {
		mw := mxTextWidth(more, 10, mxMedium) + 10
		f := mxFr(colX+mxColBtn/2-mw/2, 9+mxColBtn+3, mw, 16)
		mxChip(box, f, 0x808080, 0.18, 8)
		mxLabel(box, cocoa.Rect{X: f.X, Y: f.Y + 1, W: f.W, H: 14}, more, 10, mxMedium, sub, false, 2)
	}
	tx := int32(ic.X+ic.W) + 12
	wide := cardWide(c)
	if note := CleanDisplay(c.Note, 32); wide && note != "" { // under the countdown; the text stops short of it
		nw := mxTextWidth(note, 11, mxRegular) + 2
		r0 := colX - 10
		mxLabel(box, mxFr(r0-nw, 36, nw, 15), note, 11, mxRegular, sub, false, 1)
		right = min(right, r0-nw-8)
	}
	mxLabel(box, mxFr(tx, 11, right-tx, 19), cardTitle(c), 14, mxSemibold, label, false, 0)
	if t := cardText(c, mxw.inside); t != "" {
		size, weight, col := 11.0, mxRegular, sub
		if c.Secret { // a code reads better large
			size, weight = 14, mxSemibold
			if mxw.inside {
				col = label
			}
		}
		mxLabel(box, mxFr(tx, 31, right-tx, 18), t, size, weight, col, c.Secret, 0)
	}
	mxCardProgress(box, c, w, tx, colX, acc, label, sub)
	x := tx
	var want []int32
	for _, b := range bs {
		if b.Style != mxClose {
			want = append(want, max(mxTextWidth(b.Title, 11, mxMedium)+28, 60))
		}
	}
	ws := fitButtons(want, w-14-tx, 8, 52) // long answers shrink (their titles end in …) instead of running off
	for _, b := range bs {
		tag := len(mxw.lay.btns)
		if b.Style == mxClose {
			mxw.lay.btns = append(mxw.lay.btns, b)
			p.mxButton(box, x0, b, tag, dark)
			continue
		}
		bw := ws[0]
		ws = ws[1:]
		b.Title = fitLabel(b.Title, bw-20, func(t string) int32 { return mxTextWidth(t, 11, mxMedium) })
		mxw.lay.btns = append(mxw.lay.btns, b)
		by := int32(mxCardBtnY)
		if wide {
			by += mxCardWideX
		}
		p.mxPrefChip(box, mxFr(x, by, bw, mxCardBtnTop), b, tag, dark, acc)
		x += bw + 8
	}
	if mxMediaShown() { // the media part follows
		mxChip(box, mxFr(14, mxCardSecH(c)-1, w-28, 1), 0x808080, 0.22, 0)
	}
}

// mxMiniTick shows the timer pill's time at now in its wings.
func mxMiniTick(now time.Time) {
	if mxw.lay.miniTime == 0 || mxw.mini == nil || mxw.phase != phaseMini {
		return
	}
	cocoa.Send(mxw.lay.miniTime, "setStringValue:", cocoa.String(miniText(*mxw.mini, now)))
}

// mxCardTick shows the card's countdown at now (it is rebuilt when its width class or the card changes).
func mxCardTick(now time.Time) {
	if mxw.lay.cardCount == 0 || len(mxw.cards) == 0 {
		return
	}
	cocoa.Send(mxw.lay.cardCount, "setStringValue:", cocoa.String(cardCountdown(mxw.cards[0].Ends, now)))
}

// mxMediaSettingsLayout fills box (w×h) with the settings card: a header with Done, a row of chips per setting
// (mxSettingsRows: the selected one in the accent colour), and Snooze / Turn off / All settings… at the bottom.
func mxMediaSettingsLayout(box ID, w, h int32, dark bool) {
	p := mxw.p
	label := mxSystemColor("labelColor", cocoa.RGB(0, 0, 0))
	sub := mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A))
	const pad, chipH, rowH = int32(14), int32(22), int32(28)
	type chip struct {
		b mxBtn
		f cocoa.Rect
	}
	var chips []chip
	width := func(b mxBtn) int32 { return mxTextWidth(b.Title, 11, mxMedium) + 18 }

	mxLabel(box, mxFr(pad, 12, 160, 20), "Island", 14, mxSemibold, label, false, 0)
	done := mxBtn{Act: "done", Title: "Done", Tip: "Close the island settings"}
	chips = append(chips, chip{done, mxFr(w-pad-width(done), 11, width(done), chipH)})
	rows := mxSettingsRows(mxw.prefs)
	lw := int32(0)
	for _, r := range rows {
		lw = max(lw, mxTextWidth(r.Label, 11, mxRegular))
	}
	lw = min(lw+12, 170)
	y := int32(44)
	for _, r := range rows {
		mxLabel(box, mxFr(pad, y+3, lw, 16), r.Label, 11, mxRegular, sub, false, 0)
		x := pad + lw
		for _, c := range r.Chips {
			chips = append(chips, chip{c, mxFr(x, y, width(c), chipH)})
			x += width(c) + 4
		}
		y += rowH
	}
	y, x := h-12-chipH, pad
	for _, b := range []mxBtn{
		{Act: "snooze_hour", Title: "Snooze 1 h", Tip: "Snooze the island for an hour"},
		{Act: "snooze_tomorrow", Title: "Until tomorrow", Tip: "Snooze the island until tomorrow morning"},
		{Act: "turn_off", Title: "Turn off", Tip: "Turn the media island off"},
	} {
		chips = append(chips, chip{b, mxFr(x, y, width(b), chipH)})
		x += width(b) + 4
	}
	all := mxBtn{Act: "all_settings", Title: "All settings…", Tip: "Open Orbithread's settings"}
	chips = append(chips, chip{all, mxFr(w-pad-width(all), y, width(all), chipH)})

	mxHit(box, mxFr(0, 0, w, h)) // swipes and right-clicks between the chips
	accent := mxAccent(dark)
	for _, c := range chips {
		mxw.lay.btns = append(mxw.lay.btns, c.b)
		p.mxPrefChip(box, c.f, c.b, len(mxw.lay.btns)-1, dark, accent)
	}
	cocoa.Send(p.panel, "setTitle:", cocoa.String("Orbithread island settings"))
}

// mxBarIn is what the progress bar's run is planned from: its fill and the shown reading.
type mxBarIn struct {
	fill              ID
	pos, dur          int64
	at                time.Time
	playing, skipping bool
}

// mxMediaProgress plans the progress bar's run again when the shown reading changed (or the bar is new): Core
// Animation then moves it every frame with no work here (SPEC.md 3.5).
func mxMediaProgress(now time.Time) {
	if mxw.lay.fill == 0 || mxw.lay.progW <= 0 || mxw.item == nil {
		return
	}
	it := mxw.item
	in := mxBarIn{mxw.lay.fill, it.PositionMs, it.DurationMs, it.At, it.Playing, mxw.skipping}
	if in == mxw.lay.barIn {
		return
	}
	w, h := mxw.lay.progW, mxw.lay.progRect[2]
	shown := mxw.lay.barWas // a new bar: where the old one was, if any
	if mxw.lay.barIn.fill == mxw.lay.fill {
		shown = mxBarPart(mxBarShown(mxw.lay.fill), w, h)
	}
	mxw.lay.barIn, mxw.lay.barWas = in, -1
	run := mxBarRun(shown, it, mxw.skipping, now)
	if run.Keys == nil {
		return
	}
	caBar(mxw.lay.fill, run, w, h)
	if itraceOn() {
		last := run.Keys[len(run.Keys)-1]
		itrace("progress", run.Keys[0].F, last.F, last.T.Milliseconds(), run.Glide)
	}
}

// mxMediaPress runs a button (tag: its index), a context menu item or a ⋯ menu shortcut. Anything but a shortcut's
// own button disarms the armed one.
func mxMediaPress(tag int) {
	mxm.Lock()
	host := mxm.host
	mxm.Unlock()
	switch {
	case tag >= mxMenuMore: // the menu is the confirmation: it runs at once
		if i := tag - mxMenuMore; i < len(mxw.scMenu) {
			mxMediaRunShortcut(host, mxw.scMenu[i])
		}
		return
	case tag >= mxMenuSnoozeHour:
		mxMediaDisarm()
		mxMediaMenuPick(host, tag)
		return
	case tag < 0 || tag >= len(mxw.lay.btns):
		return
	}
	act := mxw.lay.btns[tag].Act
	if id := mxScID(act); id != "" {
		mxMediaShortcutClick(host, id)
		return
	}
	if btn, ok := mxCardAct(act); ok { // an island card's button or × (the agent updates the cards)
		mxMediaDisarm()
		if host != nil && host.Card != nil && mxw.lay.cardID != "" {
			go host.Card(mxw.lay.cardID, btn)
		}
		return
	}
	mxMediaDisarm()
	if act == "sc_more" {
		mxMediaMoreMenu()
		return
	}
	if mxMediaLocal(host, act) {
		return
	}
	mxMediaControl(host, act)
}

// mxMediaControl is a press of ⏮ ⏯ ⏭ (button; a middle click is ⏯): the island shows it at once as a pending press
// and its command goes out in order with the device's others (pressModel); results come back through mxm.done.
func mxMediaControl(host *MediaIslandHost, button string) {
	if host == nil || mxw.item == nil || host.Control == nil {
		return
	}
	mxm.Lock()
	cmds := mxm.press.press(time.Now(), button)
	mxm.Unlock()
	if itraceOn() {
		sent := ""
		if len(cmds) > 0 {
			sent = cmds[0].act
		}
		itrace("press", button, sent)
	}
	mxw.err = ""
	mxMediaSend(host, cmds)
	cocoa.Async(mxMediaRefresh) // not inside the button's own action
}

// mxMediaSend runs the commands, each on its own goroutine; when one returns, its device's next one starts.
func mxMediaSend(host *MediaIslandHost, cmds []pressCmd) {
	for _, c := range cmds {
		go func() {
			msg := ""
			if err := host.Control(c.dev, c.act); err != nil {
				msg = CleanDisplay(err.Error(), 120)
			}
			mxm.Lock()
			next := mxm.press.done(time.Now(), c.id, msg != "")
			mxm.done = append(mxm.done, msg)
			mxMediaQueue()
			mxm.Unlock()
			mxMediaSend(host, next)
		}()
	}
}

// mxMediaShortcutClick is a click on a shortcut's button: it runs, or a Hold shortcut arms (shortcutUI.click).
func mxMediaShortcutClick(host *MediaIslandHost, id string) {
	for _, sc := range mxw.scList {
		if sc.ID == id {
			if mxw.sc.click(time.Now(), sc) {
				mxMediaRunShortcut(host, sc)
			} else {
				cocoa.Async(mxMediaRefresh) // armed (or still running): not inside the button's own action
			}
			return
		}
	}
}

// mxMediaRunShortcut runs sc on its own goroutine (host.Shortcut blocks while it runs); the row shows a spinner,
// then ✓ or ✕ and the error.
func mxMediaRunShortcut(host *MediaIslandHost, sc IslandShortcut) {
	now := time.Now()
	mxw.sc.disarm()
	switch {
	case mxw.sc.look(now, sc.ID) == scRunning:
		return
	case host == nil || host.Shortcut == nil:
		mxw.sc.finished(now, sc.ID, "Orbithread isn’t connected")
	default:
		mxw.sc.started(sc.ID)
		id := sc.ID
		go func() {
			msg := ""
			if err := host.Shortcut(id); err != nil {
				if msg = CleanDisplay(err.Error(), 120); msg == "" {
					msg = "It didn’t work"
				}
			}
			mxm.Lock()
			mxm.scDone = append(mxm.scDone, mxScDone{id, msg})
			mxMediaQueue()
			mxm.Unlock()
		}()
	}
	cocoa.Async(mxMediaRefresh) // not inside the button's (or menu's) own action
}

// mxMediaMoreMenu shows the shortcuts that don't fit in the row in a menu under ⋯ ("Label — Sub"; running ones
// greyed out).
func mxMediaMoreMenu() {
	cocoa.Async(func() { // not inside the button's own action
		_, _, more := mxMediaRow(time.Now())
		at, box := mxw.lay.scMore, mxw.lay.content
		if len(more) == 0 || box == 0 || at.W == 0 || mxw.p == nil {
			return
		}
		menu := cocoa.New("NSMenu")
		defer cocoa.Release(menu)
		cocoa.Send(menu, "setAutoenablesItems:", false)
		now := time.Now()
		for i, sc := range more {
			mi := cocoa.Send(menu, "addItemWithTitle:action:keyEquivalent:", cocoa.String(mxScTitle(sc)), cocoa.Sel("press:"), cocoa.String(""))
			cocoa.Send(mi, "setTarget:", mxw.p.target)
			cocoa.Send(mi, "setTag:", int64(mxMenuMore+i))
			if img := mxSymbol(islandSymbol(sc.Icon), "", 13, mxRegular); img != 0 {
				cocoa.Send(mi, "setImage:", img)
			}
			if mxw.sc.look(now, sc.ID) == scRunning {
				cocoa.Send(mi, "setEnabled:", false)
			}
		}
		mxw.scMenu = more
		mxw.down, mxw.slid, mxw.swiping = false, false, false
		// under ⋯ (the content box is flipped); returns when the menu closes
		cocoa.Get[bool](menu, "popUpMenuPositioningItem:atLocation:inView:", ID(0), cocoa.Point{X: at.X, Y: at.Y + at.H + 4}, box)
	})
}

// mxMediaCaption shows the row's caption at now (shortcutUI.caption): the hovered or armed shortcut, or how a run
// went — red when armed or failed, green when it worked.
func mxMediaCaption(now time.Time) {
	if mxw.lay.capT == 0 {
		return
	}
	title, line, look := mxw.sc.caption(now, mxw.scList, mxw.scHover)
	col := mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A))
	switch look {
	case scArmed, scFailed:
		col = mxSystemColor("systemRedColor", cocoa.RGB(0xDC, 0x26, 0x26))
	case scOK:
		col = mxSystemColor("systemGreenColor", cocoa.RGB(0x28, 0xC8, 0x40))
	}
	cocoa.Send(mxw.lay.capT, "setStringValue:", cocoa.String(title))
	cocoa.Send(mxw.lay.capS, "setStringValue:", cocoa.String(line))
	cocoa.Send(mxw.lay.capS, "setTextColor:", col)
}

// mxMediaDisarm disarms an armed shortcut (anything but its second click) and shows it.
func mxMediaDisarm() {
	if mxw.sc.armed != "" {
		mxw.sc.disarm()
		cocoa.Async(mxMediaRefresh)
	}
}

// mxScLeave: the mouse left the island — nothing is hovered and an armed shortcut disarms. true = that changed
// something.
func mxScLeave() bool {
	changed := mxw.sc.armed != "" || mxw.scHover != ""
	mxw.sc.disarm()
	mxw.scHover = ""
	return changed
}

// mxScHoverAt follows the mouse over the row (ev: a mouse event): the caption shows the shortcut under it.
func mxScHoverAt(ev ID) {
	id := ""
	if mxw.lay.content != 0 && len(mxw.lay.scFrames) > 0 {
		x, y := mxw.p.boxPoint(ev, mxw.lay.content)
		for _, b := range mxw.lay.scFrames {
			if x >= b.f.X && x < b.f.X+b.f.W && y >= b.f.Y && y < b.f.Y+b.f.H {
				id = b.id
				break
			}
		}
	}
	if id != mxw.scHover {
		mxw.scHover = id
		mxMediaCaption(time.Now())
	}
}

// mxMediaLocal runs the island's own buttons — the card's ⚙ and ×, the settings card's — and reports whether act
// was one (else it is a media control). A settings chip applies at once and goes to the agent (host.Prefs), which
// saves it and sends the same settings back; Snooze and Turn off hide the island at once.
func mxMediaLocal(host *MediaIslandHost, act string) bool {
	now := time.Now()
	if p, ok := mxApplyPref(currentIslandPrefs(), act); ok {
		SetIslandPrefs(p)
		if host != nil && host.Prefs != nil {
			go host.Prefs(p)
		}
		return true
	}
	switch act {
	case "settings", "done":
		mxm.Lock()
		mxm.m.openSettings(now, act == "settings")
		mxm.Unlock()
	case "close":
		mxMediaDismiss()
	case "snooze_hour", "snooze_tomorrow":
		until := now.Add(time.Hour)
		if act == "snooze_tomorrow" {
			until = snoozeTomorrow(now)
		}
		if host != nil && host.Snooze != nil {
			go host.Snooze(until)
		}
		mxMediaOff(now)
	case "turn_off":
		if host != nil && host.Off != nil {
			go host.Off()
		}
		mxMediaOff(now)
	case "all_settings":
		if host != nil && host.Settings != nil {
			go host.Settings()
		}
	default:
		return false
	}
	cocoa.Async(mxMediaRefresh) // not inside the button's own action
	return true
}

// mxMediaDismiss is a swipe (or Hide): the card tucks away, dismissing the island card on top of it if one
// shows, and the mouse has to leave before hovering reopens it (its exit tells the machine when it did).
func mxMediaDismiss() {
	mxm.Lock()
	host := mxm.host
	mxm.m.dismiss()
	mxm.Unlock()
	if mxw.phase == phaseExpanded && len(mxw.cards) > 0 && host != nil && host.Card != nil {
		go host.Card(mxw.cards[0].ID, "")
	}
	mxMediaLeft()
}

// mxMediaLeft ends a tuck-away's mute at once when the pointer is on neither the shape nor a counting hover area
// (else its exit does).
func mxMediaLeft() {
	if !mxw.inside && !mxMediaZoneOn() {
		mxMediaPointer(time.Now())
	}
}

// mxMediaOff hides the island at once (Snooze, Turn off) until the agent's settings catch up.
func mxMediaOff(now time.Time) {
	mxm.Lock()
	mxm.off, mxm.offPrefs, mxm.offTill = true, currentIslandPrefs(), now.Add(mxOffHold)
	mxm.Unlock()
}

// mxMediaMouse: hover opens the card, swiping it up tucks it away (a drag any other way does nothing: no dragging on
// the Mac), a click on the art or title opens the device, a right (or Control-) click shows the menu.
func mxMediaMouse(kind int, ev ID) {
	p := mxw.p
	switch kind {
	case mxMouseEnter, mxMouseExit:
		on := kind == mxMouseEnter
		left := !on && mxScLeave()
		if mxw.swiping || mxw.inside == on {
			if left {
				mxMediaRefresh()
			}
			return
		}
		mxw.inside = on
		mxMediaPointer(time.Now())
		mxMediaRefresh()
	case mxMouseMoved:
		if !mxw.swiping {
			mxScHoverAt(ev)
		}
	case mxMouseOther: // a middle click plays or pauses what shows
		if cocoa.Get[int64](ev, "buttonNumber") != 2 || mxw.item == nil || mxw.phase == phaseSettings ||
			mxw.phase == phaseHidden {
			return
		}
		mxm.Lock()
		host := mxm.host
		mxm.Unlock()
		mxMediaDisarm()
		mxMediaControl(host, model.MediaPlayPause)
	case mxMouseRight:
		mxMediaMenu(ev)
	case mxMouseDown:
		if cocoa.Get[uint64](ev, "modifierFlags")&(1<<18) != 0 { // NSEventModifierFlagControl
			mxMediaMenu(ev)
			return
		}
		mxw.swipeGen++ // a press stops a released swipe's spring
		mxw.down, mxw.slid, mxw.swiping, mxw.grab = true, false, false, mxw.at.cur
		mxw.swipeD, mxw.swipeV, mxw.swipeT = 0, 0, time.Time{}
		mxw.downX, mxw.downY = mxMouseScreen(mxw.primaryH)
	case mxMouseDragged:
		if !mxw.down || mxw.slid {
			return
		}
		x, y := mxMouseScreen(mxw.primaryH)
		dy := y - mxw.downY
		if !mxw.swiping {
			switch mxPressMove(x-mxw.downX, dy) {
			case mxMoveSwipe:
				mxw.swiping = true
			case mxMoveStray: // not a drag (SPEC 4), and no longer a click
				mxw.slid = true
				return
			default:
				return
			}
		}
		d := swipeToward(dy, true) // it follows the mouse up, fading
		if now := time.Now(); !mxw.swipeT.IsZero() {
			if dt := now.Sub(mxw.swipeT).Seconds(); dt > 0 {
				mxw.swipeV = 0.6*mxw.swipeV + 0.4*float64(d-mxw.swipeD)/dt
			}
			mxw.swipeT = now
		} else {
			mxw.swipeT = now
		}
		mxw.swipeD = d
		mxSwipeAt(mxSwipeOffset(d))
	case mxMouseUp:
		wasDown, wasSlid, wasSwipe := mxw.down, mxw.slid, mxw.swiping
		mxw.down, mxw.slid = false, false
		mxMediaDisarm() // a click anywhere else
		switch {
		case wasSwipe:
			mxMediaSwipeEnd()
		case wasDown && !wasSlid:
			x, y := -1.0, -1.0
			if mxw.lay.content != 0 {
				x, y = p.boxPoint(ev, mxw.lay.content)
			}
			if o := mxw.lay.open; x >= o[0] && x < o[2] && y >= o[1] && y < o[3] {
				mxm.Lock()
				host := mxm.host
				mxm.Unlock()
				if host != nil && host.Open != nil && mxw.item != nil {
					go host.Open(mxw.item.DeviceID)
				}
			}
		}
	}
}

// mxSwipeAt puts the swiped card off points up (< 0: a spring-back overshoot), faded to match: the shape moves
// inside the window, never the window.
func mxSwipeAt(off int32) {
	mxw.p.swipeTo(float64(-off), mxSwipeAlpha(off, mxw.grab.h()))
}

// mxMediaSwipeEnd lets go of a swipe: far or fast enough up flies the card off the top (then it is back at its
// resting shape at once), else it springs back to where it was.
func mxMediaSwipeEnd() {
	mxw.swiping = false
	_, y := mxMouseScreen(mxw.primaryH)
	if time.Since(mxw.swipeT) > 80*time.Millisecond {
		mxw.swipeV = 0 // held still before letting go: no fling
	}
	away := swipeFling(y-mxw.downY, mxw.swipeV, true, 96) // 1 px = 1 point (mxScreens)
	from := mxSwipeOffset(swipeToward(y-mxw.downY, true))
	gone := func() {
		mxw.p.swipeTo(0, 0) // gone: it fades out from where it is
		mxw.flung = true
		mxMediaDismiss()
		mxMediaRefresh()
		mxw.flung = false
	}
	back := func() {
		mxw.p.swipeTo(0, 1)
		mxMediaRefresh()
	}
	if mxReduceMotion() {
		if away {
			gone()
		} else {
			back()
		}
		return
	}
	mxw.swipeGen++
	gen := mxw.swipeGen
	mxw.p.frames(func(t float64) bool { // on the display's frames, from the display link
		if mxw.swipeGen != gen {
			return false
		}
		if away {
			off, done := swipeFlyAt(from, mxw.grab.h()+pillMargin, t)
			if mxSwipeAt(off); done {
				gone()
				return false
			}
		} else if mxSwipeAt(swipeBackAt(from, t)); t >= swipeBackDur.Seconds() {
			back()
			return false
		}
		return true
	})
}

// mxMediaMenu is the context menu (right-click or Control-click).
func mxMediaMenu(ev ID) {
	p := mxw.p
	if p == nil {
		return
	}
	menu := cocoa.New("NSMenu")
	defer cocoa.Release(menu)
	cocoa.Send(menu, "setAutoenablesItems:", false)
	add := func(title string, tag int) {
		mi := cocoa.Send(menu, "addItemWithTitle:action:keyEquivalent:", cocoa.String(title), cocoa.Sel("press:"), cocoa.String(""))
		cocoa.Send(mi, "setTarget:", p.target)
		cocoa.Send(mi, "setTag:", int64(tag))
	}
	if it := mxw.item; it != nil && it.Handoff != "" {
		if h := CleanDisplay(it.Handoff, 48); h != "" {
			add(h, mxMenuHandoff)
			cocoa.Send(menu, "addItem:", cocoa.Send(cocoa.Class("NSMenuItem"), "separatorItem"))
		}
	}
	add("Snooze 1 Hour", mxMenuSnoozeHour)
	add("Snooze Until Tomorrow", mxMenuSnoozeTomorrow)
	if it := mxw.item; it != nil {
		if dev := CleanDisplay(it.Device, 32); dev != "" {
			add("Don’t Show for "+dev, mxMenuHideFor)
		}
	}
	cocoa.Send(menu, "addItem:", cocoa.Send(cocoa.Class("NSMenuItem"), "separatorItem"))
	add("Island Settings…", mxMenuSettings)
	if len(mxw.scList) > 0 {
		t := "Hide Shortcuts"
		if !currentIslandPrefs().Shortcuts {
			t = "Show Shortcuts"
		}
		add(t, mxMenuShortcuts)
	}
	add("Hide", mxMenuHide)
	mxw.down, mxw.slid, mxw.swiping = false, false, false
	cocoa.Send(cocoa.Class("NSMenu"), "popUpContextMenu:withEvent:forView:", menu, ev, p.root) // returns when it closes
}

// mxMediaMenuPick runs a menu item: Island Settings… opens the settings card, Hide tucks the card away like ×, Hide /
// Show Shortcuts flips the setting, Snooze hides the island at once, Don't show for <device> drops its item (the
// agent's next update agrees).
func mxMediaMenuPick(host *MediaIslandHost, tag int) {
	switch tag {
	case mxMenuHandoff:
		if it := mxw.item; it != nil && host != nil && host.Handoff != nil {
			go host.Handoff(it.DeviceID)
		}
	case mxMenuSnoozeHour:
		mxMediaLocal(host, "snooze_hour")
	case mxMenuSnoozeTomorrow:
		mxMediaLocal(host, "snooze_tomorrow")
	case mxMenuSettings:
		mxMediaLocal(host, "settings")
	case mxMenuHide:
		mxMediaLocal(host, "close")
	case mxMenuShortcuts:
		act := "shortcuts:1"
		if currentIslandPrefs().Shortcuts {
			act = "shortcuts:0"
		}
		mxMediaLocal(host, act)
	case mxMenuHideFor:
		it := mxw.item
		if it == nil {
			return
		}
		if host != nil && host.HideFor != nil {
			go host.HideFor(it.DeviceID)
		}
		mxm.Lock()
		mxm.item = nil
		mxm.press.feed(time.Now(), nil)
		mxm.m.feed(time.Now(), nil)
		mxm.m.dismiss()
		mxm.Unlock()
		mxMediaLeft()
		cocoa.Async(mxMediaRefresh)
	}
}

// islandPrefsChanged re-lays both islands out with new settings.
func islandPrefsChanged() {
	mxm.Lock()
	mxMediaQueue()
	mxm.Unlock()
	cocoa.Async(mxCallPrefsChanged)
}

// islandCardsChanged: the island cards changed (SetIslandCards). Only the media island shows cards.
func islandCardsChanged() {
	mxm.Lock()
	mxMediaQueue()
	mxm.Unlock()
}

// mxCardProgress draws a card's progress in its style (IslandCard.Style): a thin bar under the text, one segment
// per step, or (wide) a track across the card with a dot per step, the current one ringed, and the steps named
// under it. tx is the text column's left, colX the × column's.
func mxCardProgress(box ID, c IslandCard, w, tx, colX int32, acc uint32, label, sub ID) {
	f, ok := cardProgress(c)
	if !ok {
		return
	}
	const grey, th = 0x808080, 4.0
	n, steps := cardSteps(c)
	switch {
	case steps && cardWide(c):
		x0, x1, cy := 30.0, float64(w)-30, float64(mxCardH+3)
		k := len(c.Steps)
		gap := (x1 - x0) / float64(k-1)
		mxChip(box, cocoa.Rect{X: x0, Y: cy - th/2, W: x1 - x0, H: th}, grey, 0.22, 2)
		if n > 0 {
			mxChip(box, cocoa.Rect{X: x0, Y: cy - th/2, W: gap * float64(n), H: th}, acc, 1, 2)
		}
		for i, name := range c.Steps {
			x := x0 + gap*float64(i)
			if i == n && n < k-1 { // the current step: a ring round its dot
				mxChip(box, cocoa.Rect{X: x - 8, Y: cy - 8, W: 16, H: 16}, acc, 0.3, 8)
			}
			if i <= n {
				mxChip(box, cocoa.Rect{X: x - 5, Y: cy - 5, W: 10, H: 10}, acc, 1, 5)
			} else {
				mxChip(box, cocoa.Rect{X: x - 5, Y: cy - 5, W: 10, H: 10}, grey, 0.35, 5)
			}
			col := sub
			if i == n {
				col = label
			}
			lx0, lx1 := max(x-gap/2, 4), min(x+gap/2, float64(w)-4)
			mxLabel(box, cocoa.Rect{X: lx0, Y: cy + 8, W: lx1 - lx0, H: 14}, CleanDisplay(name, 16), 10, mxMedium, col, false, 2)
		}
	case steps:
		x0, x1 := float64(tx), float64(colX-10)
		k := len(c.Steps)
		const gap = 4.0
		sw := (x1 - x0 - gap*float64(k-1)) / float64(k)
		for i := range k {
			r := cocoa.Rect{X: x0 + float64(i)*(sw+gap), Y: 51, W: sw, H: th}
			switch {
			case i < n || n == k-1:
				mxChip(box, r, acc, 1, 2)
			case i == n:
				mxChip(box, r, acc, 0.5, 2)
			default:
				mxChip(box, r, grey, 0.22, 2)
			}
		}
	default: // a thin bar under the text
		bw := float64(colX - 10 - tx)
		mxChip(box, mxFr(tx, 51, colX-10-tx, 4), grey, 0.22, 2)
		mxChip(box, cocoa.Rect{X: float64(tx), Y: 51, W: max(bw*f, th), H: th}, acc, 1, 2)
	}
}

// mxThumb is card c's picture as an image h points high (0: none that can be read).
func mxThumb(c IslandCard, h int32) ID {
	if c.Thumb == "" {
		return 0
	}
	w := thumbW(h)
	b := thumbPNG(c.Thumb, int(w)*2, int(h)*2)
	if b == nil {
		return 0
	}
	return cocoa.Image(b, cocoa.Size{W: float64(w), H: float64(h)})
}
