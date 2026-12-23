// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"image"
	"log"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

// The media island window (docs/SYNC.md 2, 2a; the logic is in mediaisland.go, the drawing engine in
// pill_windows.go):
//
//	bar       ▬                                             tucked away: a small bar at the island's spot
//	card      ( [art] Title                     ⏮ ⏯ ⏭  ⚙ )   a new song (hideAfter s), the mouse on the bar,
//	          (       Artist · on Pixel 8              × )   or resting at the screen edge above it
//	          (       ━━━━━━━━━━━━━━──────────           )
//	          ( (🔒) (☾) (🔔) (▢) (⚡) (⋯)  Lock all       )   Home's shortcuts (docs/SYNC.md 2b), when there are
//	          (                            All PCs        )   any and island.shortcuts is on
//	compact   ( [art] Title                 ⏯ )              hideAfter 0 (keep showing), while something plays
//	settings  ( Island                          [Done] )     ⚙ or right-click → Island settings: chips for every
//	          ( Hide after   [5 s][10 s][15 s][30 s][Never]) island setting, snooze and turn off
//	+ a card  ( (⏱) Focus 2/4 · Write report      24:13  × )   docs/SYNC.md 2c: the first card above the media card
//	          (     Pomodoro                            +2 )   (or alone when nothing plays): icon, title, text
//	          (     [Pause] [+5 min] [Stop]                )   (Secret: •••••• until the mouse is on it), a
//	          ( ─────────────────────────────────────────── )   countdown to Ends, ≤ 3 buttons, ×, +N waiting
//
// The card is tinted by the album art's dominant colour (artTint, once per art) and floats on a soft shadow drawn
// into the layered window's margin. It grows out of the bar with a spring and its content fades in once the shape
// has nearly arrived. Middle-click plays / pauses. × or a
// swipe towards the edge tucks it away. A layered, topmost tool window that never takes the focus
// (WS_EX_NOACTIVATE, MA_NOACTIVATE — buttons and drags work without activating it; only the right-click menu
// briefly makes it foreground so the menu closes like any other), hidden from screen capture
// (WDA_EXCLUDEFROMCAPTURE) and drawn per monitor DPI. Drag it to the top or bottom of any monitor; the agent stores
// where it was dropped. While it is a bar (or hidden) with island.reveal on, it reads the cursor position every
// 50 ms to see whether the mouse rests at its edge; nothing else, no hooks. The call island has priority (withCall).

const (
	mediaClass       = "OrbitMediaIsland"
	wmMediaUpdate    = 0x8000 + 7 // WM_APP+7: item, position, settings or the call island changed
	wmRButtonUp      = 0x0205
	wmCaptureChanged = 0x0215
	wmNull           = 0x0000
	mfString         = 0x0
	mfSeparator      = 0x800
	tpmReturnCmd     = 0x0100
	tpmRightButton   = 0x0002
	tpmNoNotify      = 0x0080
	idPoll           = 2                      // the edge / full-screen timer
	mediaSpringDur   = 900 * time.Millisecond // the spring has settled by then
	mediaErrShow     = 4 * time.Second
	wmMButtonDown    = 0x0207
	wmMButtonUp      = 0x0208
	mExpH            = 84      // the height a dropped island's position is worked out for (posOf), logical px
	mWideW           = 540     // … under a wide island card (an order's steps, named)
	mCardWideX       = 32      // a wide card's step track and names under its text
	mCardProgX       = 8       // a card with progress: room under its bar for the island's grab handle
	mCardH           = 64      // an island card's section above the media card (docs/SYNC.md 2c)
	mCardBtnH        = 38      // … plus its button row
	mCardBtn         = 30      // a card button's height (answers within 36)
	dtRight          = 0x2     // DT_RIGHT
	mRowH            = 44      // the shortcut row under it
	mCmpW, mCmpH     = 248, 40 // compact
	mMiniW, mMiniH   = 112, 30 // the timer pill (docs/SYNC.md 2d): at least this wide, wider for longer words
	mMiniIcon        = 16      // … its icon
	mMiniGap         = 7       // … between the icon and the words
	mMiniPad         = 10      // … at either end
	mSetH            = 282     // settings (as wide as the card)
	mRad             = 22      // the card's corner radius
	mScBtn, mScGap   = 34, 8   // a shortcut button and the space between two
	mShadow          = 16      // the shadow's margin around the card
	mDragSlop        = 4       // logical px the mouse moves before a press becomes a drag or a swipe
	posHold          = 5 * time.Second
	mSpinEvery       = 33 * time.Millisecond // a running shortcut's spinner turns at this frame rate
	mSetLayoutH      = 30                    // settings: the Layout row
)

// The slim pills and cards (every player but Card) and the bar with content, logical px.
const (
	mSlimBarW, mSlimBarH   = 216, 26 // the Pill's bar with what plays or a waiting card (and the ring)
	mRingBarW              = 40      // the bar that is just the ring (× mSlimBarH)
	mSlimCardH             = 54      // an island card's section (its buttons inline at the right when they fit)
	mSlimCardBtnH          = 36      // … plus a button row when they don't
	mSlimCardBtn           = 28      // a card button's height
	mSlimCmpW, mSlimCmpH   = 280, 32 // the compact pill (hideAfter 0, while playing)
	mSlimMiniW, mSlimMiniH = 104, 26 // the timer pill
	mFloatH, mFloatBtn     = 40, 30  // the floating shortcuts' pill and its buttons
	mFloatPad, mFloatGap   = 5, 4
	mFloatSep              = 10 // between the floating shortcuts and the island
)

// The voice pill (CardStyleVoice), logical px: the same in every layout.
const (
	mVoiceH     = 38                        // its height
	mVoiceMinW  = 150                       // its narrowest (it grows with the words up to island.width's)
	mVoiceDot   = 26                        // the mic's round
	mVoicePadL  = (mVoiceH - mVoiceDot) / 2 // left of the mic's round (as above and below it)
	mVoiceGap   = 9                         // between the round and the words
	mVoicePadR  = 17                        // right of the words
	mVoiceFade  = 22                        // words that run past the left fade out over this
	voicePulse  = 1400 * time.Millisecond   // a live mic's ripple
	voiceTickMs = 40 * time.Millisecond     // … redrawn this often while nothing else moves
)

// The answer card (CardStyleAnswer), logical px: ( (✦) Claude        ◉ Listening… ) a title row, the answer under
// it on up to answerLines lines, its buttons under that.
const (
	mAnswerW    = 540 // the open island under an answer (at least)
	mAnswerPad  = 16  // left and right of the text
	mAnswerDot  = 26  // the icon's round
	mAnswerTop  = 46  // the title row (the text starts here)
	mAnswerLine = 20  // a line of the text
	mAnswerBtnY = 8   // between the text and the buttons
	mAnswerBot  = 14  // under the last row
)

const (
	menuSnoozeHour = 1 + iota
	menuSnoozeTomorrow
	menuHideFor
	menuSettings
	menuHide
	menuShortcuts
	menuHandoff        // Play on this PC / Play on <phone> (PROTOCOL 29.3)
	menuMore    = 1000 // + index: a shortcut behind ⋯
)

// Island actions besides the media ones (miTarget.act).
const (
	actOpen     = "open"     // the title: that device in the dashboard
	actSettings = "settings" // ⚙
	actDone     = "done"     // settings → the card
	actDismiss  = "dismiss"  // ×
	actHide     = "hide:"    // + seconds: hideAfter
	actCalls    = "calls:"   // + seconds: callHideAfter
	actPopUp    = "popup"
	actBar      = "bar"
	actReveal   = "reveal"
	actSnooze1h = "snooze1h"
	actSnoozeTm = "snoozeTomorrow"
	actOff      = "off"
	actAll      = "all"       // All settings… (the dashboard)
	actRow      = "shortcuts" // the shortcut row on / off
	actSc       = "sc:"       // + id: a shortcut
	actMore     = "more"      // ⋯: the shortcuts that don't fit
	actCardBtn  = "cardbtn:"  // + button id: a card's button (miTarget.card: the card)
	actCardX    = "cardx"     // a card's ×: dismissed
	actBattery  = "battery"   // the battery ring: names the batteries while the mouse is on it
	actPlayer   = "player:"   // + an island.player value (settings)
)

// Segoe Fluent Icons / Segoe MDL2 Assets glyphs (the same code points in both).
const (
	mglyphPrev  = "\ue892"
	mglyphNext  = "\ue893"
	mglyphPlay  = "\ue768"
	mglyphPause = "\ue769"
	mglyphMusic = "\uec4f"
	mglyphGear  = "\ue713"
	mglyphClose = "\ue711"
	mglyphMore  = "\ue712"
	mglyphCheck = "\ue73e"
	mglyphFail  = "\ue711"
)

var (
	procCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	procAppendMenuW     = user32.NewProc("AppendMenuW")
	procTrackPopupMenu  = user32.NewProc("TrackPopupMenu")
	procDestroyMenu     = user32.NewProc("DestroyMenu")
	procSetCapture      = user32.NewProc("SetCapture")
	procReleaseCapture  = user32.NewProc("ReleaseCapture")
	procGetCapture      = user32.NewProc("GetCapture")
	procGetTextFaceW    = gdi32.NewProc("GetTextFaceW")
)

// mi is the cross-goroutine state of the media island.
var mi struct {
	sync.Mutex
	running bool    // window thread alive
	hwnd    uintptr // 0 while being created or after it was destroyed
	closing bool    // destroyed, thread still finishing
	again   bool    // a show arrived while closing
	quit    bool    // CloseMediaIsland: no more windows
	host    *MediaIslandHost
	item    *MediaIslandItem
	pos     *IslandPos
	holdPos time.Time // a drop's position wins over the agent's until then (it is being saved)
	m       mediaMachine
	done    []pressDone // finished controls (their pending press, docs/wayfinder/island-smoothness/SPEC.md 3.3)
	scDone  []scDone    // finished shortcuts
}

// scDone is a shortcut that finished (err "" = it worked).
type scDone struct{ id, err string }

// callBox is where the call island is going (callpopup_windows.go reports its target, so animation frames don't move it).
var callBox struct {
	sync.Mutex
	r  rect
	up bool
}

// callIslandAt records the call island's window rect (up = it shows) and tells the media island when it moved.
func callIslandAt(r rect, up bool) {
	callBox.Lock()
	changed := callBox.up != up || up && callBox.r != r
	callBox.r, callBox.up = r, up
	callBox.Unlock()
	if !changed {
		return
	}
	mi.Lock()
	if mi.hwnd != 0 {
		procPostMessageW.Call(mi.hwnd, wmMediaUpdate, 0, 0)
	}
	mi.Unlock()
}

// SetMediaIslandHost connects the island to the agent.
func SetMediaIslandHost(h *MediaIslandHost) {
	mi.Lock()
	mi.host = h
	mi.Unlock()
	if h != nil && h.SendFiles != nil {
		islandDropStart() // drop to send (islanddrop_windows.go)
	}
}

// ShowMediaIsland shows item (nil = nothing plays: the idle text) at pos (nil = primary monitor, top-centre). Cheap when
// nothing changed: the agent calls it on every device change and every few seconds.
func ShowMediaIsland(item *MediaIslandItem, pos *IslandPos) {
	now := time.Now()
	mi.Lock()
	defer mi.Unlock()
	if mi.quit {
		return
	}
	if now.Before(mi.holdPos) {
		pos = mi.pos
	}
	same := sameItem(mi.item, item) && samePos(mi.pos, pos)
	if item != nil {
		c := *item
		item = &c
	}
	if pos != nil {
		p := *pos
		pos = &p
	}
	mi.item, mi.pos = item, pos
	mi.m.setPrefs(currentIslandPrefs())
	mi.m.feed(now, item)
	mi.m.feedCards(now, currentIslandCards(now))
	want := mi.m.wantWindow(now)
	if same && want == (mi.running && !mi.closing) {
		return
	}
	mediaEnsure(want)
}

// mediaPrefsChanged: the island settings changed (SetIslandPrefs, island_windows.go).
func mediaPrefsChanged() {
	mi.Lock()
	defer mi.Unlock()
	if mi.quit {
		return
	}
	now := time.Now()
	mi.m.setPrefs(currentIslandPrefs())
	mi.m.feedCards(now, currentIslandCards(now)) // SetIslandCards comes here too
	mediaEnsure(mi.m.wantWindow(now))
}

func sameItem(a, b *MediaIslandItem) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func samePos(a, b *IslandPos) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// mediaEnsure posts an update to the window, or starts it when show and none is up. Caller holds mi.
func mediaEnsure(show bool) {
	switch {
	case mi.hwnd != 0 && !mi.closing:
		procPostMessageW.Call(mi.hwnd, wmMediaUpdate, 0, 0)
	case !show:
	case !mi.running:
		mi.running, mi.closing, mi.again = true, false, false
		go mediaThread()
	case mi.closing:
		mi.again = true
	}
}

// CloseMediaIsland closes the island for good (the app quits).
func CloseMediaIsland() {
	mi.Lock()
	mi.quit = true
	if mi.hwnd != 0 {
		procPostMessageW.Call(mi.hwnd, wmClose, 0, 0)
	}
	mi.Unlock()
	islandDropStop()
}

var mediaClass1 struct {
	sync.Once
	err error
}

// registerMediaClass registers the window class once (a func, not a OnceValue: mediaProc reaches SetIslandPrefs,
// which reaches back here — an initialization cycle for a package variable).
func registerMediaClass() error {
	mediaClass1.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
		wc := wndClassEx{WndProc: windows.NewCallback(mediaProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
			ClassName: wstr(mediaClass)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
			mediaClass1.err = e
		}
	})
	return mediaClass1.err
}

func mediaThread() {
	runtime.LockOSThread() // never unlocked: the window lives on this thread
	for {
		runMediaIsland()
		mi.Lock()
		if !mi.again || mi.quit {
			mi.running, mi.hwnd, mi.closing = false, 0, false
			mi.Unlock()
			return
		}
		mi.again, mi.closing = false, false
		mi.Unlock()
	}
}

// ---- window thread ---------------------------------------------------------------------------------------

type miTarget struct {
	r    rect   // where it is drawn
	hit  rect   // where it answers the mouse (empty: r), so small buttons still get 32 px
	act  string // model.MediaPrevious / MediaPlayPause / MediaNext, or an act* above
	icon string // a glyph
	text string // a chip's label
	kind tKind
	sel  bool   // a selected chip; a card's primary button
	card string // a card's button or ×: the card's ID
	side bool   // drawn in the floating shortcuts' pill (r is still relative to the card's corner)
	tile bool   // a shortcut drawn as a tile with its name (island.shortcutStyle tiles)
}

// tKind is how a target looks.
type tKind int

const (
	tkOpen     tKind = iota // the art and title: nothing of its own
	tkControl               // ⏮ ⏭: a glyph, a circle under the mouse
	tkPlay                  // ⏯: a filled circle
	tkQuiet                 // ⚙ ×: a small glyph, a circle under the mouse
	tkChip                  // a settings chip
	tkShortcut              // a shortcut, or ⋯
	tkCardBtn               // a card's button: a pill with its label (filled with the accent when primary)
	tkListen                // the Listen and Record group's button (mediaisland_listen_windows.go)
)

// mw is the window-thread-only state.
var mw struct {
	hwnd uintptr
	pillCanvas
	measure    uintptr // a DC to measure text with
	dpi        uint32
	dark, anim bool
	sysDark    bool // the system's theme (dark follows the background's when it is always one: mediaApplyTheme)
	fonts      [mfCount]uintptr
	fontDPI    uint32
	mons       []islandMonitor
	item       *MediaIslandItem // what is drawn (kept while tucking away)
	pos        *IslandPos
	prefs      IslandPrefs
	share      int // the display affinity set on the window (-1 = none yet)
	phase      islandPhase
	next       time.Duration // the machine's next change
	artSrc     string
	artImg     image.Image
	artPx      []uint32
	artN       int
	tint       uint32 // the art's dominant colour (artTint)
	tintOK     bool
	shortcuts  []IslandShortcut // Home's shortcuts (SetIslandShortcuts)
	cards      []IslandCard     // the island's cards (SetIslandCards): the first shows above the media card
	mini       *IslandMini      // the timer pill's contents (SetIslandMini; nil = none)
	voice      *IslandCard      // the voice card (CardStyleVoice; kept after it went, for the morph away from it)
	ansKey     answerKey        // what ansLines were laid out for (answerLayout)
	ansLines   []string         // an answer card's lines as shown
	batts      []IslandBattery  // the battery ring (SetIslandBatteries)
	// the floating shortcuts (the slim layouts): their pill relative to the card's corner (empty = none), its
	// canvas and shadow, and the frame both go on (comp) with the card offX, offY device px in from its shadow
	sideR                rect
	sideC, sideOut, comp pillCanvas
	final                *pillCanvas // what goes on screen: &out, or &comp with the floating shortcuts
	offX, offY           int32
	row, more            []IslandShortcut // the rows' buttons and the ones behind ⋯ (islandRows)
	sc                   shortcutUI
	listen               IslandListen // the Listen and Record group (SetIslandListen)
	lc                   listenClicks // a click on Listen waiting to see whether a second makes it a double click
	out                  pillCanvas   // the frame on its shadow (what goes on screen), shM device px around the card
	shM                  int32
	targets              []miTarget
	hover                int // target under the mouse, -1 = none
	press                int
	inside               bool // the mouse is over the window
	tracking             bool
	title                string // the window title last set
	timerMs              uint32
	pollMs               uint32
	pending              pressModel // the pending presses on item (SPEC 3.3): shown at once, no spinner
	err                  string
	errAt                time.Time
	under                []uint32 // the frame before its content (the content fades over it)
	// geometry (device px): the pill animates from (fromW, fromH, fromA, fromPh) to (toW, toH, toA, toPh); prog is
	// the eased progress (a spring may overshoot 1)
	curW, curH, fromW, fromH, toW, toH int32
	alpha, fromA, toA, prog            float64
	fromPh, toPh                       islandPhase
	animAt                             time.Time
	frameAt                            time.Time // the last frame drawn (frameOverdue)
	animating, grow, shown, destroyAt  bool
	// springOn: the size follows springW / springH (the voice pill retargeted mid-motion) instead of the morph's
	// curve; the morph's clock still runs the opacity and the cross-fade
	springOn         bool
	springW, springH springAxis
	callHidden       bool
	x, y             int32
	// the edge and full screen
	dwell   edgeDwell
	zoneIn  bool // the mouse rested in the reveal zone and is still there
	near    bool // the mouse is near the zone: watch it closely
	quiet   bool
	quietAt time.Time
	// drag / swipe
	down, dragging, swiping bool
	downPt                  point
	grabX, grabY            int32
	swipe                   int32 // device px the card follows a swipe towards its edge (< 0: a spring-back overshoot)
	swipeDY                 int32
	swipeV                  float64   // the swipe's speed towards the edge, device px/s (smoothed)
	swipeT                  time.Time // the last swipe sample
	swipeAnim               int       // swipeBack: springs to its spot; swipeFly: flies off, then tucks away
	swipeFrom               int32
	swipeAt                 time.Time
}

const (
	mfTitle   = iota // 15 semibold
	mfSub            // 12
	mfIcon           // 14, icons
	mfIconBig        // 16, icons
	mfChip           // 12 semibold
	mfSmall          // 11
	mfIconArt        // 22, icons: the note on a tile without art
	mfBig            // 22 semibold: a card's countdown
	mfBody           // 14: an answer card's text
	mfCount
)

func runMediaIsland() {
	if err := registerMediaClass(); err != nil {
		log.Printf("media island: RegisterClassEx: %v", err)
		return
	}
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(wstr(mediaClass))), uintptr(unsafe.Pointer(wstr("Orbithread island"))), wsPopup,
		0, 0, 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("media island: CreateWindowEx: %v", e)
		return
	}
	mw.hwnd, mw.hover, mw.press, mw.tracking, mw.inside, mw.timerMs, mw.pollMs = hwnd, -1, -1, false, false, 0, 0
	mw.dpi, mw.sysDark, mw.anim = dpiForWindow(hwnd), !lightTheme(), animationsOn()
	mediaApplyTheme()
	mw.curW, mw.curH, mw.alpha, mw.toW, mw.toH, mw.toA, mw.prog, mw.springOn = 0, 0, 0, 0, 0, 0, 1, false
	mw.shown, mw.destroyAt, mw.animating, mw.callHidden, mw.down, mw.dragging, mw.swiping = false, false, false, false, false, false, false
	mw.pending, mw.err, mw.item, mw.swipe, mw.zoneIn, mw.quiet, mw.dwell = pressModel{}, "", nil, 0, false, false, edgeDwell{}
	mw.sc.disarm()
	mw.quietAt = time.Time{}
	mw.mons = islandMonitors()
	mw.share = -1
	mediaShare(currentIslandPrefs().InShare)
	mi.Lock()
	mi.hwnd = hwnd
	mi.Unlock()
	mediaPoll() // full screen and the edge, before the first frame
	mediaRefresh()
	messageLoop()
	mediaFree()
}

func mediaFree() {
	mw.free()
	mw.out.free()
	mw.sideC.free()
	mw.sideOut.free()
	mw.comp.free()
	mw.final, mw.sideR, mw.offX, mw.offY = nil, rect{}, 0, 0
	mediaStatusFree()
	for i, f := range mw.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
			mw.fonts[i] = 0
		}
	}
	if mw.measure != 0 {
		procDeleteDC.Call(mw.measure)
		mw.measure = 0
	}
	mw.hwnd, mw.targets, mw.fontDPI, mw.artPx, mw.artN, mw.under = 0, nil, 0, nil, 0, nil
}

// islandMonitors lists the displays with their device names, work areas and DPI.
func islandMonitors() []islandMonitor {
	islMonEnum.Lock()
	defer islMonEnum.Unlock()
	islMonEnum.list = nil
	procEnumDisplayMonitors.Call(0, 0, islMonProc(), 0)
	return islMonEnum.list
}

type monitorInfoEx struct {
	monitorInfo
	Device [32]uint16
}

var islMonEnum struct {
	sync.Mutex
	list []islandMonitor
}

var islMonProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(hmon, hdc uintptr, r *rect, lp uintptr) uintptr {
		info := monitorInfoEx{}
		info.Size = uint32(unsafe.Sizeof(info))
		if ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&info))); ok == 0 {
			return 1
		}
		dpi := uint32(96)
		if procGetDpiForMonitor.Find() == nil {
			var dx, dy uint32
			if hr, _, _ := procGetDpiForMonitor.Call(hmon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx != 0 {
				dpi = dx // MDT_EFFECTIVE_DPI
			}
		}
		islMonEnum.list = append(islMonEnum.list, islandMonitor{Name: windows.UTF16ToString(info.Device[:]),
			Bounds: toIRect(info.Monitor), Work: toIRect(info.Work), DPI: dpi, Primary: info.Flags&1 != 0})
		return 1
	})
})

func toIRect(r rect) iRect { return iRect{r.Left, r.Top, r.Right, r.Bottom} }

// mediaRefresh takes the latest item, position, settings and phase, then morphs the window to them.
func mediaRefresh() {
	now := time.Now()
	mi.Lock()
	item, pos := mi.item, mi.pos
	cards := currentIslandCards(now)
	mi.m.feedCards(now, cards)
	mini := currentIslandMini()
	mi.m.feedMini(mini != nil)
	mi.m.feedSteady(mini != nil && mini.Steady)
	phase := mi.m.phase(now)
	next := mi.m.next(now)
	want := mi.m.wantWindow(now) && !mi.quit
	prefs := plainPrefs(mi.m.prefs)
	if islandPlain() {
		item, mw.item = nil, nil
	}
	done, scs := mi.done, mi.scDone
	mi.done, mi.scDone = nil, nil
	mi.Unlock()
	for _, d := range scs {
		mw.sc.finished(now, d.id, d.err)
	}
	mw.shortcuts = currentIslandShortcuts()
	mw.batts = currentIslandBatteries()
	mw.row, mw.more = islandRows(mw.shortcuts, prefs.Shortcuts, islandRowsWin)
	mw.listen = currentIslandListen()
	voice, hasVoice, rest := splitVoice(cards)
	// with the status pill, the controls its icons open leave the list (islandstatus_windows.go)
	mw.cards = mediaStatusFeed(rest, voice, hasVoice, phase, prefs)
	if hasVoice { // the last one is kept: the pill fades out with its words
		mw.voice = &voice
	}
	if mini != nil { // the last one is kept: the pill fades out with its text when the timer ends
		mw.mini = mini
	}
	for _, d := range done {
		mediaSend(mi.host, mw.pending.done(now, d.id, d.err != "")) // the device's next command, which waited
		if d.err != "" {
			mw.err, mw.errAt = d.err, now
		}
	}
	if mw.err != "" && now.Sub(mw.errAt) >= mediaErrShow {
		mw.err = ""
	}
	mw.pending.feed(now, item)
	if pn := mw.pending.next(now); pn > 0 && (next == 0 || pn < next) {
		next = pn // a pending press running out shows the real state
	}
	switch {
	case item != nil:
		if mw.item == nil || mw.item.DeviceID != item.DeviceID || mw.item.Start != item.Start {
			mw.err = ""
		}
		if shown, _ := mw.pending.show(now); shown != nil {
			item = shown // the reading with the pending presses on top
		}
		mw.item = item
		if item.Art != mw.artSrc {
			mediaSetArt(item.Art)
		}
	case phase == phaseExpanded || phase == phaseSettings: // opened with nothing to show: the idle text (islandidle.go)
		mw.item = nil
	}
	if !mw.dragging {
		mw.pos = pos
	}
	mw.prefs, mw.phase, mw.next = prefs, phase, next
	mediaApplyTheme()
	mediaShare(prefs.InShare)
	mediaMorph(phase, want)
}

// mediaSlim: the slim pills and one-line cards of every player but Card (whose cards keep their own section).
func mediaSlim() bool { return mediaStyle().Player != PlayerCard }

// mediaRingOn: the battery ring shows (island.batteryRing on the island, a device with a battery).
func mediaRingOn() bool { return mw.prefs.Batteries && len(mw.batts) > 0 }

// mediaFloatOn: the shortcuts float in their own pill beside the open island instead of a row inside it.
func mediaFloatOn() bool { return mw.prefs.FloatSc && mediaRowOn() }

// mediaBarSize is the tucked-away bar's logical size in the look: the Pill with what plays or a waiting card (and
// the ring) is the slim bar; the time (island.showTime) makes it as wide as the time needs (and the ring); the
// ring alone is a small round pill; else the rest shape's plain bar.
func mediaBarSize() (int32, int32) {
	d := mediaStyle()
	ring := mediaRingOn()
	sign := signRoom() // the sign at its right end while one is on (islanddots_windows.go)
	switch {
	case d.BarText && (mw.item != nil || cardsWaiting(mw.cards)):
		return mSlimBarW + sign, d.TextH
	case mediaBarTime(mediaClock()) != "":
		w, h := d.textBar(mediaBarTextW())
		if ring {
			w += mediaRingRoom
		}
		return w + sign, h
	case ring:
		return mRingBarW + sign, d.TextH
	case sign > 0: // the line or the rest pill: a small round holding the sign
		return max(signAlone(), d.BarW), d.TextH
	}
	return d.textBar(0)
}

// mediaBarSlim: the bar is a small island of its own (with content: what plays, the time, the ring), not a plain
// bar.
func mediaBarSlim() bool {
	return mediaStyle().BarText && (mw.item != nil || cardsWaiting(mw.cards)) || mediaBarTime(mediaClock()) != "" ||
		mediaRingOn() || signRoom() > 0
}

// mediaBarPx is mediaBarSize in device px.
func mediaBarPx() (int32, int32) {
	w, h := mediaBarSize()
	return pxAt(w, mw.dpi), pxAt(h, mw.dpi)
}

// mediaOpenW is the open card's logical width: island.width's (wider for the Wide and Cover players), or wider
// under a wide card (an order's steps).
func mediaOpenW() int32 {
	w := mediaStyle().openW(mw.prefs.Width, false)
	if cardsWide(mw.cards) {
		w = max(w, mWideW)
	}
	if cardsAnswer(mw.cards) || len(mw.cards) > 0 && cardRoomy(mw.cards[0]) {
		w = max(w, mAnswerW)
	}
	return w
}

// mediaSizes is the pill's logical size in phase (hidden: the bar's, invisible); the card grows by the shortcut
// row when it has one.
func mediaSizes(phase islandPhase) (int32, int32) {
	switch phase {
	case phaseExpanded:
		h := int32(0)
		if len(mw.cards) > 0 {
			h += mediaCardH(mw.cards[0])
		}
		if mediaOn() {
			h += mediaPlayerH()
		}
		if mediaRowOn() && !mediaFloatOn() {
			h += mediaRowH()
		}
		return mediaOpenW(), h
	case phaseSettings: // never narrower than island.width: its chips need the room
		return max(mediaStyle().openW(mw.prefs.Width, false), islandWidthPx(mw.prefs.Width)), mSetH + mSetLayoutH
	case phaseCompact: // … and the sign at its right end while one is on (islanddots_windows.go)
		if mediaSlim() {
			return mSlimCmpW + signRoom(), mSlimCmpH
		}
		return mCmpW + signRoom(), mCmpH
	case phaseMini:
		w, _ := mediaMiniPx(time.Now())
		h := int32(mMiniH)
		if mediaSlim() {
			h = mSlimMiniH
		}
		return int32((int64(w)*96+int64(max(mw.dpi, 1))-1)/int64(max(mw.dpi, 1))) + signRoom(), h // rounded up: the words keep their room
	case phaseVoice:
		w, _ := mediaVoicePx()
		return int32(int64(w) * 96 / int64(max(mw.dpi, 1))), mVoiceH
	}
	return mediaBarSize()
}

// mediaMiniPx is the timer pill's width in device px at now (miniPillW): its words in the title font with the icon
// and the padding mediaMiniLayout gives them, at least mMiniW (mSlimMiniW), at most island.width's; words false:
// they don't fit and only the icon shows.
func mediaMiniPx(now time.Time) (w int32, words bool) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	minW := s(mMiniW)
	if mediaSlim() {
		minW = s(mSlimMiniW)
	}
	if mw.mini == nil {
		return minW, false
	}
	ensureMediaFonts()
	tw := mediaTextWidth(mfTitle, miniText(*mw.mini, now))
	return miniPillW(tw, s(mMiniIcon)+s(mMiniGap)+2*s(mMiniPad), minW, s(islandWidthPx(mw.prefs.Width)))
}

// mediaVoicePx is the voice pill's size in device px: the mic, the words and the padding, between mVoiceMinW and
// island.width's.
func mediaVoicePx() (int32, int32) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	tw := int32(0)
	if mw.voice != nil {
		tw = mediaTextWidth(mfTitle, voiceText(*mw.voice))
	}
	chrome := s(mVoicePadL) + s(mVoiceDot) + s(mVoiceGap) + s(mVoicePadR) // as mediaVoiceLayout adds them up
	return voicePillW(tw, chrome, s(mVoiceMinW), s(islandWidthPx(mw.prefs.Width))), s(mVoiceH)
}

// mediaMorph sets the window's target size, opacity and layout for phase and starts the animation; !want: fade
// out and close the window.
func mediaMorph(phase islandPhase, want bool) {
	if !mw.dragging {
		if mon := mediaMonitor(); mon.DPI != 0 && mon.DPI != mw.dpi {
			mediaSetDPI(mon.DPI)
		}
	}
	ensureMediaFonts()
	if !want { // shrink back into the bar it came out of, fading, then go
		mw.destroyAt = true
		bw, bh := mediaBarPx()
		mediaAnimate(bw, bh, 0, phaseBar)
		return
	}
	mw.destroyAt = false
	w, h := mediaSizes(phase)
	pw, ph := pxAt(w, mw.dpi), pxAt(h, mw.dpi)
	if phase == phaseVoice { // to the pixel: it follows its words
		pw, ph = mediaVoicePx()
	}
	a := 1.0
	if phase == phaseHidden {
		a = 0
	}
	mediaAnimate(pw, ph, a, phase)
	mediaTitle()
}

// mediaSetDPI switches to another monitor's DPI at once (no animation across monitors).
func mediaSetDPI(dpi uint32) {
	old := mw.dpi
	mw.dpi = dpi
	if mw.curW == 0 {
		return
	}
	sc := func(v int32) int32 { return int32(int64(v) * int64(dpi) / int64(max(old, 1))) }
	k := float64(dpi) / float64(max(old, 1))
	mw.springW.off, mw.springW.v, mw.springH.off, mw.springH.v = mw.springW.off*k, mw.springW.v*k, mw.springH.off*k, mw.springH.v*k
	mw.curW, mw.curH, mw.toW, mw.toH, mw.fromW, mw.fromH = sc(mw.curW), sc(mw.curH), sc(mw.toW), sc(mw.toH), sc(mw.fromW), sc(mw.fromH)
	mw.grabX, mw.grabY = sc(mw.grabX), sc(mw.grabY)
	mw.artPx, mw.artN = nil, 0
}

// mediaMonitor is the monitor the pill belongs on (its saved one, else the primary).
func mediaMonitor() islandMonitor {
	mon, _ := pillMonitor(mw.mons, mw.pos)
	return mon
}

// drawPhase is the layout on screen: the old one for the first half of a morph, then the new one.
func drawPhase() islandPhase {
	if mw.animating && mw.prog < 0.5 {
		return mw.fromPh
	}
	return mw.toPh
}

func mediaAnimate(w, h int32, a float64, ph islandPhase) {
	if w == mw.toW && h == mw.toH && a == mw.toA && ph == mw.toPh &&
		(mw.animating || mw.curW == w && mw.curH == h && mw.alpha == a) {
		mediaFrame()
		return
	}
	// the voice pill's words or a streaming answer's lines changed: the size glides on to them
	if (ph == phaseVoice || ph == phaseExpanded && cardsAnswer(mw.cards)) && mw.toPh == ph && a == mw.toA && mw.anim && mw.curW > 0 && mw.curH > 0 {
		mediaRetarget(w, h)
		mediaFrame()
		return
	}
	if mw.curW == 0 || mw.curH == 0 { // first show: out of an invisible bar
		bw, bh := mediaBarPx()
		mw.curW, mw.curH, mw.alpha, mw.toPh = bw, bh, 0, phaseHidden
	}
	mw.springOn = false
	mw.fromW, mw.fromH, mw.fromA, mw.fromPh = mw.curW, mw.curH, mw.alpha, drawPhase()
	mw.toW, mw.toH, mw.toA, mw.toPh = w, h, a, ph
	mw.grow = int64(w)*int64(h) > int64(mw.curW)*int64(mw.curH) || a > mw.alpha
	mw.animAt, mw.animating, mw.prog = time.Now(), mw.anim, 0
	if !mw.anim {
		mw.curW, mw.curH, mw.alpha, mw.prog = w, h, a, 1
	}
	mediaFrame()
}

// spring is a damped spring's position at t s (0 → 1, overshooting a little): damping ratio 0.75, response 0.38 s.
func spring(t float64) float64 {
	const zeta, omega = 0.75, 2 * math.Pi / 0.38
	wd := omega * math.Sqrt(1-zeta*zeta)
	return 1 - math.Exp(-zeta*omega*t)*(math.Cos(wd*t)+zeta*omega/wd*math.Sin(wd*t))
}

// mediaEase is the morph's curve and length in the opening style (island.opening): a spring growing, an ease-out
// shrinking.
func mediaEase() (func(float64) float64, time.Duration) {
	m := winMotionOf(mw.prefs.Opening)
	if mw.grow {
		return func(t float64) float64 { return springAt(t, m.Damp, m.Resp) }, mediaSpringDur
	}
	return func(t float64) float64 {
		t = min(t/m.Close.Seconds(), 1)
		return 1 - (1-t)*(1-t)*(1-t) // ease-out cubic
	}, m.Close + islandStretchLag
}

// mediaMorphAt is the morph's size el s in (device px, unrounded).
func mediaMorphAt(el float64) (w, h float64) {
	ease, _ := mediaEase()
	ew, eh := islandStretch(mw.grow, max(el, 0), ease)
	return float64(mw.fromW) + float64(mw.toW-mw.fromW)*ew, float64(mw.fromH) + float64(mw.toH-mw.fromH)*eh
}

// mediaRetarget moves the size's target to w×h without a jolt: each axis springs on from where it is, as fast as
// it was going (springAxis), while the morph's clock keeps running the opacity and the cross-fade. The voice pill
// gets new words several times a second; restarting the morph each time would stop it dead every time.
func mediaRetarget(w, h int32) {
	now := time.Now()
	pw, ph, vw, vh := float64(mw.curW), float64(mw.curH), 0.0, 0.0
	switch {
	case mw.springOn:
		ow, sw := mw.springW.state(now)
		oh, sh := mw.springH.state(now)
		pw, ph, vw, vh = float64(mw.toW)+ow, float64(mw.toH)+oh, sw, sh
	case mw.animating: // in the middle of a morph: its own speed, measured over a few ms
		el := now.Sub(mw.animAt).Seconds()
		const dt = 0.004
		w1, h1 := mediaMorphAt(el)
		w0, h0 := mediaMorphAt(el - dt)
		pw, ph, vw, vh = w1, h1, (w1-w0)/dt, (h1-h0)/dt
	default: // at rest: the morph's clock is done, only the size moves
		mw.fromPh, mw.fromA, mw.prog, mw.grow = mw.toPh, mw.toA, 1, true
		mw.animAt = now.Add(-mediaSpringDur)
	}
	mw.springW, mw.springH = springFrom(now, pw, vw, float64(w)), springFrom(now, ph, vh, float64(h))
	mw.toW, mw.toH, mw.springOn, mw.animating = w, h, true, true
}

func mediaStep() {
	if !mw.animating {
		return
	}
	now := time.Now()
	el := now.Sub(mw.animAt)
	ease, dur := mediaEase()
	e, end := ease(el.Seconds()), el >= dur
	if mw.springOn {
		ow, _ := mw.springW.state(now)
		oh, _ := mw.springH.state(now)
		mw.curW, mw.curH = max(mw.toW+int32(math.Round(ow)), 1), max(mw.toH+int32(math.Round(oh)), 1)
		if mw.springW.settled(now) && mw.springH.settled(now) {
			mw.springOn = !end // settled: the morph's clock may still have its fade to finish
		} else {
			end = false
		}
	} else {
		fw, fh := mediaMorphAt(el.Seconds())
		mw.curW, mw.curH = max(int32(math.Round(fw)), 1), max(int32(math.Round(fh)), 1)
	}
	mw.alpha = min(max(mw.fromA+(mw.toA-mw.fromA)*e, 0), 1)
	mw.prog = e
	if end {
		mw.curW, mw.curH, mw.alpha, mw.prog, mw.animating = mw.toW, mw.toH, mw.toA, 1, false
	}
}

// contentAlpha: the old layout fades out in the first half of a morph, the new one in during the second.
func contentAlpha() float64 {
	if !mw.animating || mw.fromPh == mw.toPh {
		return 1
	}
	return min(max((math.Abs(mw.prog-0.5)-0.1)/0.4, 0), 1)
}

// mediaFrame draws the current frame, then arms the timers for what changes next (or closes the window).
func mediaFrame() {
	mw.frameAt = time.Now()
	if mw.swipeAnim != 0 && mediaSwipeStep() {
		return // flown off its edge: mediaDismiss drew the next frame
	}
	mediaStep()
	if mw.destroyAt && (!mw.animating || mw.bmp == 0) {
		procDestroyWindow.Call(mw.hwnd)
		return
	}
	mediaRender()
	mediaPush()
	now := time.Now()
	ms := uint32(0)
	want := func(d time.Duration) {
		if d <= 0 {
			return
		}
		v := uint32(d/time.Millisecond) + 15
		if ms == 0 || v < ms {
			ms = v
		}
	}
	if mw.animating || mw.swipeAnim != 0 {
		mediaSync.run(mw.hwnd, wmMediaFrame) // frames on the display's beat
		// … and a slow timer beside them: frames that stop coming (a frame message lost with an earlier window,
		// the compositor away) used to freeze the morph where it stood (wmTimer draws only when one is overdue)
		ms = uint32(islandFrameBackstop / time.Millisecond)
	} else {
		mediaSync.halt()
		want(mw.next)
		if _, ok := mediaProgress(mw.item, now); ok && mw.item.Playing && mw.phase == phaseExpanded {
			want(time.Second)
		}
		if mw.err != "" {
			want(mediaErrShow - now.Sub(mw.errAt))
		}
		if mw.phase == phaseExpanded && len(mw.cards) > 0 {
			want(cardNextTick(mw.cards[0], now))
		}
		if mw.phase == phaseMini {
			want(miniNextTick(mw.mini, now))
		}
		// the status pill's time, a lively icon's ripple
		want(mediaStatusTick(now))
		if mw.phase == phaseBar && mediaBarTime(now) != "" { // the bar's time, on the minute
			want(clockNextTick(now))
		}
		if mw.phase == phaseVoice && mw.voice != nil && mw.voice.Accent == "live" { // the mic's ripple
			want(voiceTickMs - 15*time.Millisecond)
		}
		if mw.phase == phaseExpanded && cardsAnswer(mw.cards) && mw.cards[0].Accent == "live" { // listening: its ripple
			want(voiceTickMs - 15*time.Millisecond)
		}
		if mw.phase == phaseExpanded && mediaRowOn() {
			if mw.sc.busy() {
				want(mSpinEvery - 15*time.Millisecond)
			}
			want(mw.sc.next(now))
		}
	}
	setTimer(&mw.timerMs, idTick, ms)
	poll := uint32(0)
	if !mw.destroyAt {
		poll = pollEvery()
	}
	setTimer(&mw.pollMs, idPoll, poll)
}

// pollEvery is how often mediaPoll runs now, in ms (islandPollEvery; 0 = not at all). It keeps running, slowly,
// while the mouse is on the open card or holds it: mediaPoll then sees a mouse that left without a leave message.
func pollEvery() uint32 {
	tucked := mw.phase == phaseBar || mw.phase == phaseHidden || mw.phase == phaseCompact
	return uint32(islandPollEvery(mw.prefs.Reveal, tucked, mw.zoneIn, mw.near, mw.inside || mw.down) / time.Millisecond)
}

// setTimer (re)arms the window's timer id to ms (0 = off) unless it already runs at that.
func setTimer(cur *uint32, id uintptr, ms uint32) {
	if ms == *cur {
		return
	}
	if ms == 0 {
		procKillTimer.Call(mw.hwnd, id)
	} else {
		procSetTimer.Call(mw.hwnd, id, uintptr(ms), 0)
	}
	*cur = ms
}

// mediaPoll checks full screen (every islandPollQuiet) and whether the mouse is on the island or rests at its
// edge, and tells the machine. It does not trust what the mouse messages left behind: a leave message is not sent
// during a drag or a swipe, and is lost when the PC locks, a session reconnects or the window hides under the mouse;
// a button can come up on another desktop. So it reads the mouse itself.
func mediaPoll() {
	now := time.Now()
	changed := false
	if now.Sub(mw.quietAt) >= islandPollQuiet {
		mw.quietAt = now
		if q := fullScreenBusy(); q != mw.quiet {
			mw.quiet, changed = q, true
			mi.Lock()
			mi.m.setQuiet(q)
			mi.Unlock()
		}
	}
	was := mw.inside || mw.zoneIn || mw.down
	if mw.down && !mediaButtonHeld() { // the button came up and no message said so
		if g, _, _ := procGetCapture.Call(); g == mw.hwnd {
			procReleaseCapture.Call() // wmCaptureChanged ends the press
		}
		if mw.down {
			mediaPressLost()
		}
	}
	pt := cursorPos()
	if !mw.dragging && !mw.swiping {
		on := mw.shown && !mw.callHidden && mw.alpha > 0 && mediaOnCard(pt.X-mw.x, pt.Y-mw.y)
		if mw.inside && !on { // the leave message never came: what wmMouseLeave would have done
			mw.hover, mw.tracking = -1, false
			mw.sc.disarm()
		}
		mw.inside = on
	}
	in, near := false, false
	if mw.prefs.Reveal && !mw.quiet {
		mon, dragged := pillMonitor(mw.mons, mw.pos)
		z := revealZone(mon, mw.pos, dragged, pxAt(mediaOpenW(), mon.DPI))
		in = pt.X >= z.L && pt.X < z.R && pt.Y >= z.T && pt.Y < z.B
		g := pxAt(120, mon.DPI)
		near = pt.X >= z.L-g && pt.X < z.R+g && pt.Y >= z.T-g && pt.Y < z.B+g
	}
	mw.zoneIn = mw.dwell.sample(now, in)
	if near != mw.near {
		mw.near = near
		if mw.pollMs != 0 {
			setTimer(&mw.pollMs, idPoll, pollEvery())
		}
	}
	on := mw.inside || mw.zoneIn || mw.down
	mi.Lock()
	before := mi.m.phase(now)
	mi.m.pointer(now, on)
	after := mi.m.phase(now)
	mi.Unlock()
	// on != was: the timers follow the mouse (the leave delay, this poll). after != mw.phase: the machine moved on
	// without a refresh (its timer was lost): what is on screen catches up here.
	if changed || before != after || on != was || after != mw.phase {
		mediaRefresh()
	}
}

// mediaButtonHeld: the button that pressed the island is still down (the right one when the buttons are swapped).
func mediaButtonHeld() bool {
	vk := uintptr(vkLButton)
	if sysMetric(smSwapButton) != 0 {
		vk = vkRButton
	}
	r, _, _ := procGetAsyncKeyState.Call(vk)
	return r&0x8000 != 0
}

// mediaPressLost ends a press whose button-up never came (the capture went elsewhere, or mediaPoll found the button
// up): a drag drops where it is, a swipe springs back.
func mediaPressLost() {
	if mw.dragging {
		mediaDrop()
	}
	if mw.swiping {
		mw.swiping = false
		mediaSwipeEnd(false)
	}
	mw.down, mw.press = false, -1
}

// mediaMargin is how far from its edge the pill sits at its current height: the bar's margin, growing to the
// pill's as it grows out of the bar.
func mediaMargin(dpi uint32) int32 {
	d := mediaStyle()
	switch {
	case d.Hang: // it hangs from the edge, like a notch
		return 0
	case mediaBarSlim():
		return pxAt(d.Margin, dpi)
	}
	_, bar := mediaBarSize()
	bh, ch := pxAt(bar, dpi), pxAt(pillH(), dpi)
	t := min(max(float64(mw.curH-bh)/float64(max(ch-bh, 1)), 0), 1)
	bm, pm := pxAt(barMargin, dpi), pxAt(d.Margin, dpi)
	return bm + int32(float64(pm-bm)*t+0.5)
}

// mediaRect is where the window goes at its current size: the user's drag, else its spot (hanging from its
// edge), moved by a swipe, then made way for the call island. false = hidden for the call.
func mediaRect() (iRect, bool) {
	if mw.dragging {
		return iRect{mw.x, mw.y, mw.x + mw.curW, mw.y + mw.curH}, true
	}
	mon, dragged := pillMonitor(mw.mons, mw.pos)
	r := placeAt(mon, mw.pos, dragged, mw.curW, mw.curH, mediaMargin(mon.DPI))
	if mw.swipe != 0 {
		if islandTop(mw.pos, dragged) {
			r = r.offset(0, -mw.swipe)
		} else {
			r = r.offset(0, mw.swipe)
		}
	}
	callBox.Lock()
	call, up := callBox.r, callBox.up
	callBox.Unlock()
	if !up {
		return r, true
	}
	return withCall(r, toIRect(call), mon)
}

// mediaPush moves the window and puts the frame on screen (hides it while invisible).
func mediaPush() {
	out := mediaFinal()
	if mw.bmp == 0 || out.bmp == 0 || mw.curW <= 0 || mw.curH <= 0 {
		return
	}
	r, vis := mediaRect()
	if !vis || mw.alpha <= 0 && !mw.animating {
		if mw.shown && !mw.callHidden {
			procShowWindow.Call(mw.hwnd, swHide)
		}
		mw.callHidden = true
		return
	}
	alpha := mw.alpha
	if mw.swipe > 0 { // fades while it follows a swipe
		alpha *= swipeFade(mw.swipe, mw.curH)
	}
	mw.x, mw.y = r.L, r.T // the card; the window is shM larger on every side (its shadow), and holds the floating shortcuts
	out.push(mw.hwnd, mw.x-mw.shM-mw.offX, mw.y-mw.shM-mw.offY, alpha)
	if !mw.shown || mw.callHidden {
		mw.shown, mw.callHidden = true, false
		procShowWindow.Call(mw.hwnd, swShowNoActivate)
		procSetWindowPos.Call(mw.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

// mediaTitle names the window for screen readers.
func mediaTitle() {
	t := "Orbithread island"
	if mw.phase == phaseMini && mw.mini != nil {
		t = "Orbithread: Timer"
		if n := CleanDisplay(mw.mini.Title, 80); n != "" {
			t = "Orbithread: " + n
		}
	} else if mw.phase == phaseVoice {
		t = "Orbithread: Voice command" // not the words: they change several times a second
	} else if len(mw.cards) > 0 {
		t = "Orbithread: " + cardTitle(mw.cards[0])
	} else if it := mw.item; it != nil {
		t = "Now playing on " + CleanDisplay(it.Device, 32) + ": " + mediaName(it)
		if a := CleanDisplay(it.Artist, 64); a != "" {
			t += " by " + a
		}
	}
	if t == "Orbithread island" && mediaRingOn() {
		t += " · Batteries: " + batterySummary(mw.batts)
	}
	if t != mw.title { // only on a change, not every countdown tick
		mw.title = t
		islSetWindowText.Call(mw.hwnd, uintptr(unsafe.Pointer(wstr(t))))
	}
}

func mediaName(it *MediaIslandItem) string {
	for _, s := range []string{it.Title, it.App} {
		if s = CleanDisplay(s, 120); s != "" {
			return s
		}
	}
	return "Unknown"
}

// ---- drawing -------------------------------------------------------------------------------------------

// mediaIconFace is the icon font: Segoe Fluent Icons (Windows 11), else Segoe MDL2 Assets (Windows 10).
var mediaIconFace = sync.OnceValue(func() string {
	const fluent = "Segoe Fluent Icons"
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return "Segoe MDL2 Assets"
	}
	defer procDeleteDC.Call(dc)
	f, _, _ := procCreateFontW.Call(uintptr(16), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(wstr(fluent))))
	if f == 0 {
		return "Segoe MDL2 Assets"
	}
	defer procDeleteObject.Call(f)
	old, _, _ := procSelectObject.Call(dc, f)
	defer procSelectObject.Call(dc, old)
	var buf [64]uint16
	procGetTextFaceW.Call(dc, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if strings.EqualFold(windows.UTF16ToString(buf[:]), fluent) {
		return fluent
	}
	return "Segoe MDL2 Assets"
})

func ensureMediaFonts() {
	d := mw.dpi
	if mw.fontDPI == d {
		return
	}
	for i, f := range mw.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
		}
		mw.fonts[i] = 0
	}
	mk := func(px, weight int32, face string, quality uintptr) uintptr {
		f, _, _ := procCreateFontW.Call(uintptr(-pxAt(px, d)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, quality, 0,
			uintptr(unsafe.Pointer(wstr(face))))
		return f
	}
	icons := mediaIconFace()
	mw.fonts = [mfCount]uintptr{mk(15, 600, "Segoe UI", 5), mk(12, 400, "Segoe UI", 5), mk(14, 400, icons, 4),
		mk(16, 400, icons, 4), mk(12, 600, "Segoe UI", 5), mk(11, 400, "Segoe UI", 5),
		mk(22, 400, icons, 4), mk(22, 600, "Segoe UI", 5), mk(14, 400, "Segoe UI", 5)}
	mw.fontDPI = d
}

// mediaTextWidth measures s in font (device px).
func mediaTextWidth(font int, s string) int32 {
	if mw.measure == 0 {
		if mw.measure, _, _ = procCreateCompatibleDC.Call(0); mw.measure == 0 {
			return int32(len(s)) * pxAt(7, mw.dpi)
		}
	}
	procSelectObject.Call(mw.measure, mw.fonts[font])
	u := windows.StringToUTF16(s)
	var sz islSize
	islGetTextExtent.Call(mw.measure, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	return sz.CX
}

// rectDown is r moved down by dy.
func rectDown(r rect, dy int32) rect { return rect{r.Left, r.Top + dy, r.Right, r.Bottom + dy} }

// grow is r larger by dx, dy on each side.
func grow(r rect, dx, dy int32) rect {
	return rect{r.Left - dx, r.Top - dy, r.Right + dx, r.Bottom + dy}
}

// pillH is the logical height of the small pill the bar grows into (the shape's colour and its margin follow it):
// the timer pill's while it is one end of the morph, else the compact pill's.
func pillH() int32 {
	_, mini := mediaSizes(phaseMini)
	_, cmp := mediaSizes(phaseCompact)
	if mw.toPh == phaseMini || mw.animating && mw.fromPh == phaseMini {
		return mini
	}
	if mw.toPh == phaseVoice || mw.animating && mw.fromPh == phaseVoice {
		return mVoiceH
	}
	return cmp
}

// mediaMiniLayout draws the timer pill (docs/SYNC.md 2d): ( ◷ 12:34 ) — the icon in the accent's colour, the time
// left beside it, the two centred together. The pill is as wide as its words need (mediaMiniPx); words that can't
// fit don't show at all, only the icon. A meeting being recorded (Icon "record") has a solid dot in the accent's
// red instead of a glyph, so "Recording" and "Meeting" (a green mic) differ at a glance. The mouse on it opens the
// island (its timer card); nothing is a button.
func mediaMiniLayout(px []uint32, W, H int32, lk islandLook, now time.Time) []label {
	m := mw.mini
	if m == nil {
		return nil
	}
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	acc := cardAccent(miniCard(*m), mw.dark, lk.accent)
	text := miniText(*m, now)
	iw, gap := s(mMiniIcon), s(mMiniGap)
	tw := int32(0)
	if _, words := mediaMiniPx(now); words {
		tw = min(mediaTextWidth(mfTitle, text), W-iw-gap-2*s(mMiniPad)) // narrower only while it morphs
	} else {
		gap = 0
	}
	x := (W - iw - gap - tw) / 2
	dot := rect{x, (H - iw) / 2, x + iw, (H + iw) / 2}
	mid := mix(lk.body0, lk.body1, 0.5)
	mw.fillRound(px, grow(dot, s(3), s(3)), float64(iw)/2+float64(s(3)), mix(mid, acc, 0.24), false)
	var labels []label
	if m.Icon == "record" { // the record sign: a solid round, not a font glyph
		r := s(5)
		mw.fillRound(px, grow(dot, r-iw/2, r-iw/2), float64(r), acc, false)
	} else {
		labels = append(labels, label{mfIcon, legibleOn(acc, lk.fg, 3, mix(mid, acc, 0.24)), islandGlyph(cardIcon(miniCard(*m))), dot, dtText | dtCenter})
	}
	if tw > 0 {
		labels = append(labels, label{mfTitle, lk.fg, text, rect{dot.Right + gap, 0, dot.Right + gap + tw + s(2), H}, dtText})
	}
	return labels
}

// mediaVoiceLayout draws the voice pill (CardStyleVoice): ( (mic) what was said ) — the mic in a round tinted with
// the card's accent (a ripple goes out of it while Accent is "live"), the words at its right on one line. Words
// wider than the pill keep their end in view: they run out of sight under a fade at the left of their box. The
// words are drawn here (the fade needs them in the frame); the mic is a label like any other glyph.
func mediaVoiceLayout(px []uint32, W, H int32, lk islandLook, now time.Time) []label {
	c := mw.voice
	if c == nil {
		return nil
	}
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	acc := cardAccent(*c, mw.dark, lk.accent)
	mid := mix(lk.body0, lk.body1, 0.5)
	d := s(mVoiceDot)
	dot := rect{s(mVoicePadL), (H - d) / 2, s(mVoicePadL) + d, (H-d)/2 + d}
	cx, cy, r := float64(dot.Left+dot.Right)/2, float64(dot.Top+dot.Bottom)/2, float64(d)/2
	fill := 0.22
	if c.Accent == "live" { // a ripple leaves the round and fades as it spreads; the round breathes with it
		ph := float64(now.UnixNano()%int64(voicePulse)) / float64(voicePulse)
		mw.strokeArc(px, cx, cy, r+1+ph*float64(s(5)), float64(s(2)), 0, 2*math.Pi, acc, 0.55*(1-ph)*(1-ph))
		fill = 0.2 + 0.08*(0.5+0.5*math.Cos(2*math.Pi*ph))
	}
	mw.fillRound(px, dot, r, mix(mid, acc, fill), false)
	text, col := voiceText(*c), lk.fg
	if text == voiceListening {
		col = lk.sub
	}
	l, rr := dot.Right+s(mVoiceGap), W-s(mVoicePadR)
	tw := mediaTextWidth(mfTitle, text)
	x, over := voiceTextX(l, rr, tw)
	fade := s(mVoiceFade)
	keep := min(l+fade, W) // the columns the words may spill into (their left, the mic): kept to fade back to
	var under []uint32
	if over {
		under = make([]uint32, 0, int(keep)*int(H))
		for y := range H {
			under = append(under, px[int(y)*int(W):int(y)*int(W)+int(keep)]...)
		}
	}
	procSetBkMode.Call(mw.mem, 1)        // TRANSPARENT
	flags := uintptr(0x20 | 0x4 | 0x800) // DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX: no ellipsis, the fade does that
	drawText(mw.mem, mw.fonts[mfTitle], col, text, rect{x, 0, x + tw + s(4), H - s(1)}, flags)
	if over {
		procGdiFlush.Call()
		for y := range H {
			row := px[int(y)*int(W):]
			for xx := range keep {
				if k := voiceFade(xx, l, fade, true); k < 1 {
					u := under[int(y)*int(keep)+int(xx)]
					row[xx] = mix(u&0xFFFFFF, row[xx]&0xFFFFFF, k)
				}
			}
		}
	}
	return []label{{mfIcon, legibleOn(acc, lk.fg, 3, mix(mid, acc, fill)), islandGlyph(cardIcon(*c)), dot, dtText | dtCenter}}
}

// mediaCompactLayout: ( [art] Title  ⏯ ).
func mediaCompactLayout(W, H int32) (art rect, text rect) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	pad := s(6)
	a := H - 2*pad
	art = rect{pad, pad, pad + a, pad + a}
	mw.targets = append(mw.targets, miTarget{r: rect{W - pad - a, pad, W - pad, pad + a}, hit: rect{W - pad - a - s(2), 0, W, H},
		act: model.MediaPlayPause, icon: playGlyph(mw.item), kind: tkPlay})
	text = rect{art.Right + s(10), 0, W - pad - a - s(8), H}
	mw.targets = append(mw.targets, miTarget{r: rect{art.Left, 0, text.Right, H}, act: actOpen})
	return art, text
}

// mediaRowOn: the card has the shortcuts area (Home's shortcuts, the Listen and Record group, or both).
func mediaRowOn() bool { return len(mw.row) > 0 || len(mediaListenSlots()) > 0 }

// mediaOn: the open card has its media part — something to show, or no island card above it but a quiet one (the
// idle text).
func mediaOn() bool { return mw.item != nil || !cardsWaiting(mw.cards) }

// mediaRowLayout lays the shortcuts area out at y (mediaisland_listen_windows.go: two rows and the Listen and Record
// group at the right end) and returns its caption's rect, between the shortcuts and the group (empty: no area, or
// tiles, whose caption goes in the text column: mediaPlayerDraw).
func mediaRowLayout(W, y int32) (caption rect) {
	if !mediaRowOn() {
		return rect{}
	}
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	pad := s(12)
	sz, gap, gy, sep := s(mScBtn), s(mScGap), s(mScRowGap), s(mListenSep)
	tiles := mediaTilesOn()
	cols := int32(mediaScCols())
	g := int32(0) // the group's column
	if len(mediaListenSlots()) > 0 {
		g = 1
	}
	tw, th, ty := sz, sz, y
	if tiles { // as wide as names want, narrower when six (and the group) share the row
		gap, gy, sep = s(4), s(scTileRowGap), s(8)
		room := W - 2*pad - max(cols-1, 0)*gap - g*sep
		tw, th, ty = min(s(scTileW), room/max(cols+g, 1)), s(scTileH), y+s(2)
	}
	hy := s(4)
	if mediaScRows() > 1 {
		hy = gy / 2
	}
	gx0 := W - pad - tw
	mediaScGrid(pad, ty, tw, th, gap, gy, gx0, hy, false, tiles)
	if tiles {
		return rect{}
	}
	left, right := pad, W-pad
	if cols > 0 {
		left = pad + cols*(sz+gap) - gap + s(12)
	}
	if g > 0 {
		right = gx0 - s(12)
	}
	rows := int32(mediaScRows())
	return rect{left, y - s(2), right, y + rows*sz + (rows-1)*gy + s(2)}
}

// mediaCardH is an island card's section height (logical px): its lines, and its buttons when it has any.
func mediaCardH(c IslandCard) int32 {
	if cardAnswer(c) || cardRoomy(c) {
		return mediaAnswerH(c)
	}
	if cardSlim(c) {
		if _, inline := slimCardButtons(c, pxAt(mediaOpenW(), mw.dpi)); inline || len(c.Buttons) == 0 {
			return mSlimCardH
		}
		return mSlimCardH + mSlimCardBtnH
	}
	h := int32(mCardH)
	if cardWide(c) {
		h += mCardWideX
	}
	if _, ok := cardProgress(c); ok {
		h += mCardProgX
	}
	if len(c.Buttons) > 0 {
		h += mCardBtnH
	}
	return h
}

// mediaCardSection lays out and draws the first island card at the top of the open card (docs/SYNC.md 2c):
// a tinted round icon, the title and text (a Secret one masked until the mouse is on the island), the countdown
// to Ends at the right, × above "+N" (cards waiting), the buttons under the text, and a hairline under it all when
// the media part follows. It returns the labels to draw; its buttons and × are targets.
func mediaCardSection(px []uint32, W int32, lk islandLook, now time.Time) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	c := mw.cards[0]
	if cardAnswer(c) || cardRoomy(c) {
		return mediaAnswerSection(px, W, lk, now)
	}
	if cardSlim(c) {
		return mediaSlimCardSection(px, W, lk, now)
	}
	acc := cardAccent(c, mw.dark, lk.accent)
	mid := mix(lk.body0, lk.body1, 0.5)
	pad := s(14)
	var labels []label
	ic := rect{pad, s(14), pad + s(36), s(50)}
	if r, ok := mediaThumb(px, c, ic.Left, ic.Top, ic.Bottom-ic.Top); ok { // a picture instead (islandthumb.go)
		ic.Right = r
	} else {
		mw.fillRound(px, ic, float64(ic.Bottom-ic.Top)/2, mix(mid, acc, 0.24), false)
		labels = append(labels, label{mfIconBig, legibleOn(acc, lk.fg, 3, mix(mid, acc, 0.24)), islandGlyph(cardIcon(c)), ic, dtText | dtCenter})
	}
	cw := s(28)
	cx := W - s(8) - cw
	cls := rect{cx, s(8), cx + cw, s(8) + cw} // where × was: "+N" sits under it; a swipe dismisses the card
	right := cx - s(10)
	if cd := cardCountdown(c.Ends, now); cd != "" {
		w := mediaTextWidth(mfBig, cd)
		labels = append(labels, label{mfBig, acc, cd, rect{right - w, s(10), right, s(42)}, dtText | dtRight})
		right -= w + s(10)
	}
	if more := cardMore(mw.cards); more != "" {
		w := mediaTextWidth(mfSmall, more) + s(12)
		r := rect{W - s(8) - w, cls.Bottom + s(4), W - s(8), cls.Bottom + s(22)}
		r = rect{r.Left + (cls.Left+cls.Right)/2 - (r.Left+r.Right)/2, r.Top, r.Right + (cls.Left+cls.Right)/2 - (r.Left+r.Right)/2, r.Bottom}
		mw.fillRound(px, r, float64(r.Bottom-r.Top)/2, lk.btn, false)
		labels = append(labels, label{mfSmall, lk.sub, more, r, dtText | dtCenter})
	}
	tx := ic.Right + s(12)
	wide := cardWide(c)
	if note := CleanDisplay(c.Note, 32); wide && note != "" { // under the countdown; the text stops short of it
		w := mediaTextWidth(mfSmall, note)
		r0 := cx - s(10)
		labels = append(labels, label{mfSmall, lk.sub, note, rect{r0 - w, s(38), r0, s(54)}, dtText | dtRight})
		right = min(right, r0-w-s(10))
	}
	labels = append(labels, label{mfTitle, lk.fg, cardTitle(c), rect{tx, s(12), right, s(33)}, dtText})
	revealed := mw.inside
	if t := cardText(c, revealed); t != "" {
		font, col := mfSub, lk.sub
		if c.Secret { // a code reads better large (and keeps its size when it shows)
			font = mfTitle
			if revealed {
				col = lk.fg
			}
		}
		labels = append(labels, label{font, col, t, rect{tx, s(33), right, s(52)}, dtText})
	}
	labels = append(labels, mediaCardProgress(px, c, W, tx, cx, acc, lk)...)
	x, by := tx, s(60)
	if wide {
		by += s(mCardWideX)
	}
	want := make([]int32, len(c.Buttons))
	for i, b := range c.Buttons {
		want[i] = max(mediaTextWidth(mfChip, CleanDisplay(b.Label, 24))+2*s(16), s(64))
	}
	ws := fitButtons(want, W-pad-tx, s(8), s(56)) // long answers shrink (their labels end in …) instead of running off
	for i, b := range c.Buttons {
		w := ws[i]
		r := rect{x, by, x + w, by + s(mCardBtn)}
		mw.targets = append(mw.targets, miTarget{r: r, hit: grow(r, s(4), s(3)), act: actCardBtn + b.ID,
			text: CleanDisplay(b.Label, 24), sel: b.Primary, kind: tkCardBtn, card: c.ID})
		x += w + s(8)
	}
	if mediaOn() { // the media part follows: a hairline between the two
		y := float64(s(mediaCardH(c))) - 0.5
		mw.fillBar(px, float64(pad), float64(W-pad), y, 1, mix(mid, lk.fg, 0.12))
	}
	return labels
}

// mediaCardProgress draws a card's progress in its style (IslandCard.Style): a thin bar under the text, one
// segment per step, or (wide) a track across the card with a dot per step, the current one ringed, and the steps
// named under it. tx is the text column's left, cx the × column's.
func mediaCardProgress(px []uint32, c IslandCard, W, tx, cx int32, acc uint32, lk islandLook) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	p, ok := cardProgress(c)
	if !ok {
		return nil
	}
	th := float64(s(4))
	n, steps := cardSteps(c)
	switch {
	case steps && cardWide(c):
		pad := float64(s(14) + s(18))
		x0, x1, cy := pad, float64(W)-pad, float64(s(mCardH+4))
		k := len(c.Steps)
		gap := (x1 - x0) / float64(k-1)
		mw.fillBar(px, x0, x1, cy, th, lk.track)
		mw.fillBar(px, x0, x0+gap*float64(n), cy, th, acc)
		var labels []label
		for i, name := range c.Steps {
			x := int32(x0 + gap*float64(i))
			r, col := s(5), lk.track
			if i <= n {
				col = acc
			}
			if i == n && n < k-1 { // the current step: a ring round its dot
				mw.fillRound(px, rect{x - s(8), int32(cy) - s(8), x + s(8), int32(cy) + s(8)}, float64(s(8)), mix(lk.track, acc, 0.45), false)
			}
			mw.fillRound(px, rect{x - r, int32(cy) - r, x + r, int32(cy) + r}, float64(r), col, false)
			tc := lk.sub
			if i == n {
				tc = lk.fg
			}
			hw := int32(gap / 2)
			lr := rect{max(x-hw, s(6)), int32(cy) + s(9), min(x+hw, W-s(6)), int32(cy) + s(25)}
			labels = append(labels, label{mfSmall, tc, CleanDisplay(name, 16), lr, dtText | dtCenter})
		}
		return labels
	case steps:
		x0, x1, cy := float64(tx)+1, float64(cx-s(10)), float64(s(56))-th/2
		k := len(c.Steps)
		gap := float64(s(4))
		w := (x1 - x0 - gap*float64(k-1)) / float64(k)
		for i := range k {
			col := lk.track
			switch {
			case i < n || n == k-1:
				col = acc
			case i == n:
				col = mix(lk.track, acc, 0.55)
			}
			sx := x0 + float64(i)*(w+gap)
			mw.fillBar(px, sx, sx+w, cy, th, col)
		}
	default: // a thin bar under the text
		x0, x1, cy := float64(tx)+1, float64(cx-s(10)), float64(s(56))-th/2
		mw.fillBar(px, x0, x1, cy, th, lk.track)
		mw.fillBar(px, x0, x0+max((x1-x0)*p, th), cy, th, acc)
	}
	return nil
}

// chip is one choice in the settings view.
type chip struct {
	act, text string
	sel       bool
}

// mediaChips lays chips out from x (left to right, or right to left from x when right) on the row at y.
func mediaChips(cs []chip, x, y int32, right bool) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	h, gap, pad := s(24), s(4), s(10)
	add := func(c chip, l, w int32) {
		r := rect{l, y, l + w, y + h}
		mw.targets = append(mw.targets, miTarget{r: r, hit: grow(r, gap/2, s(4)), act: c.act, text: c.text, sel: c.sel, kind: tkChip})
	}
	if right {
		for i := len(cs) - 1; i >= 0; i-- {
			w := mediaTextWidth(mfChip, cs[i].text) + 2*pad
			add(cs[i], x-w, w)
			x -= w + gap
		}
		return
	}
	for _, c := range cs {
		w := mediaTextWidth(mfChip, c.text) + 2*pad
		add(c, x, w)
		x += w + gap
	}
}

// mediaSettingsLayout lays the settings view out (chips as targets) and returns its row titles.
func mediaSettingsLayout(W, H int32, lk islandLook) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	p := mw.prefs
	pad, rowH, chipH := s(18), s(30), s(24)
	var labels []label
	y := s(14)
	labels = append(labels, label{mfTitle, lk.fg, "Island", rect{pad, y, W / 2, y + chipH}, dtText})
	mediaChips([]chip{{actDone, "Done", true}}, W-pad, y, true)
	y += s(36)
	row := func(title string, cs []chip) {
		labels = append(labels, label{mfSub, lk.sub, title, rect{pad, y, W / 2, y + rowH}, dtText})
		mediaChips(cs, W-pad, y+(rowH-chipH)/2, true)
		y += rowH
	}
	onOff := func(act string, on bool) []chip {
		if on {
			return []chip{{act, "On", true}}
		}
		return []chip{{act, "Off", false}}
	}
	row("Layout", mediaPlayerChips(composeIsland(p.Look).Player))
	hide := int(p.HideAfter / time.Second)
	var hc []chip
	for _, v := range []int{5, 10, 15, 30} {
		hc = append(hc, chip{actHide + strconv.Itoa(v), strconv.Itoa(v) + " s", hide == v})
	}
	row("Hide after", append(hc, chip{actHide + "0", "Never", hide == 0}))
	fold := int(p.CallHideAfter / time.Second)
	foldTo := fold
	if fold == 0 {
		foldTo = 10
	}
	row("Calls", []chip{{actCalls + "0", "Keep showing", fold == 0}, {actCalls + strconv.Itoa(foldTo), "Fold after " + strconv.Itoa(foldTo) + " s", fold != 0}})
	row("Pop up on new songs", onOff(actPopUp, p.PopUp))
	row("Shortcuts", onOff(actRow, p.Shortcuts))
	row("Show the bar", onOff(actBar, p.Bar))
	row("Open from the screen edge", onOff(actReveal, p.Reveal))
	y = H - s(14) - chipH
	mediaChips([]chip{{actSnooze1h, "Snooze 1 h", false}, {actSnoozeTm, "Until tomorrow", false}, {actOff, "Turn off", false}}, pad, y, false)
	mediaChips([]chip{{actAll, "All settings…", false}}, W-pad, y, true)
	return labels
}

// mediaPlayerChips are the settings' Layout chips: the player layouts, cur selected (the dashboard has the rest of
// the look).
func mediaPlayerChips(cur string) []chip {
	var cs []chip
	for _, o := range islandPlayerNames {
		cs = append(cs, chip{actPlayer + o.id, o.name, cur == o.id})
	}
	return cs
}

func playGlyph(it *MediaIslandItem) string {
	if it != nil && it.Playing {
		return mglyphPause
	}
	return mglyphPlay
}

// islandLook is the card's colours: its body (a gradient tinted by the art), edge, text and controls.
type islandLook struct {
	body0, body1 uint32 // the body's gradient: art side (top left), far side (bottom right)
	edge0, edge1 uint32 // the hairline border: top (a soft highlight in the dark), bottom
	fg, sub      uint32
	track        uint32 // the progress line's rest
	accent       uint32 // progress, the playing bar, selected chips
	btn, btnHot  uint32 // a shortcut / chip, and under the mouse
	quiet        uint32 // ⚙ / × and quiet glyphs
	ok, bad      uint32 // a shortcut that worked; one that failed (or is armed)
}

// mediaLook is the island's colours now, in its background (islandStyle.islandBody): tinted by the art's dominant
// colour (or the device tile's) while there is an item (Follows the music, and Cover's tint), else the theme's
// neutral — dark or light like Windows' apps unless the background is always one. The accent is the user's own,
// else Settings → Appearance's, else the art's.
func mediaLook(pal popupPalette) islandLook {
	st := mediaStyle()
	lk := islandLook{fg: pal.fg}
	base := pal.bg
	if mw.dark {
		base = 0x17171A
	}
	tint, ok := mw.tint, mw.tintOK
	if mw.artImg == nil && mw.item != nil { // no art: the tile's colour (grey art: no tint)
		tint, ok = mediaTileColor(mw.item), true
	}
	b0, b1, acc := st.islandBody(mw.dark, base, pal.accent, tint, ok, mw.item != nil, themeAccent(0)) // PROTOCOL 34
	lk.body0, lk.body1, lk.accent = b0, b1, acc
	mid := mix(b0, b1, 0.5)
	if mw.dark {
		lk.edge0, lk.edge1 = mix(b0, 0xFFFFFF, 0.17), mix(b1, 0xFFFFFF, 0.07)
		lk.ok, lk.bad = 0x22C55E, 0xEF4444
	} else {
		lk.edge0, lk.edge1 = mix(b0, 0x000000, 0.07), mix(b1, 0x000000, 0.14)
		lk.ok, lk.bad = 0x16A34A, 0xDC2626
	}
	if st.Hang && !st.BarText && drawPhase() == phaseBar { // the notch stays its own colour with the time on it
		lk.body0, lk.body1, lk.fg = st.BarColor, st.BarColor, readableOn(st.BarColor)
		mid = st.BarColor
		lk.edge0, lk.edge1 = mix(mid, lk.fg, 0.12), mix(mid, lk.fg, 0.06)
	}
	lk.track = mix(lk.fg, mid, 0.84)
	lk.btn, lk.btnHot = mix(mid, lk.fg, 0.09), mix(mid, lk.fg, 0.17)
	lk.sub = legibleOn(mix(lk.fg, mid, 0.4), lk.fg, 4.5, lk.body0, lk.body1, lk.btn) // 4.5:1 on the body and on a button or tile
	lk.quiet = legibleOn(mix(lk.fg, mid, 0.45), lk.fg, 4.5, lk.body0, lk.body1, lk.btn)
	return lk
}

// mediaTileColor is the tile shown for an item without art: a colour picked by its device and app.
func mediaTileColor(it *MediaIslandItem) uint32 {
	hue := 0
	for _, ch := range it.DeviceID + it.App {
		hue = hue*31 + int(ch)
	}
	return avatarColors[(hue%len(avatarColors)+len(avatarColors))%len(avatarColors)]
}

// mediaSetArt takes an item's art: decoded once, with its dominant colour.
func mediaSetArt(src string) {
	mw.artSrc, mw.artImg, mw.artPx, mw.artN, mw.tint, mw.tintOK = src, decodeArt(src), nil, 0, 0, false
	if mw.artImg != nil {
		mw.tint, mw.tintOK = artTint(artPixels(mw.artImg, 24))
	}
}

// barColor is the tucked-away bar: the rest shape's colour (the Notch's black, else neutral), tinted with the
// accent while something plays.
func barColor(lk islandLook) uint32 {
	d := mediaStyle()
	c := uint32(0xA1A1AA)
	if mw.dark {
		c = 0x52525B
	}
	if d.BarColor != 0 {
		c = d.BarColor
	}
	if it := mw.item; it != nil && it.Playing {
		c = mix(c, lk.accent, 0.7)
	} else if cardsWaiting(mw.cards) { // a card waits
		c = mix(c, cardAccent(mw.cards[0], mw.dark, lk.accent), 0.7)
	}
	return c
}

// mediaRender draws the frame at the current size into the back buffer, then onto its shadow (mw.out).
func mediaRender() {
	if mw.curW <= 0 || mw.curH <= 0 {
		return
	}
	ensureMediaFonts()
	if !mw.ensure(mw.curW, mw.curH) {
		return
	}
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	pal := palette(mw.dark)
	lk := mediaLook(pal)
	px := mw.begin()
	it := mw.item
	now := mediaClock()
	W, H := mw.curW, mw.curH
	d := mediaStyle()
	rad := d.shapeRad(float64(H), float64(s(d.Rad))) // the look's corners; a small pill's ends
	// the shape: the bar's colour while small, the card's (a gradient inside its outline) as it grows out of it
	_, bar0 := mediaBarSize()
	bh, ch := s(bar0), s(pillH())
	k := min(max(float64(H-bh)/float64(max(ch-bh, 1)), 0), 1)
	if mediaBarSlim() { // the slim bar is a small island already
		k = 1
	}
	bar := barColor(lk)
	fw, fh := float64(W), float64(H)
	mediaShape(px, W, H, rad, k, bar, lk, func(x, y int32) uint32 {
		t := min(max(0.78*float64(x)/fw+0.22*float64(y)/fh, 0), 1)
		return mix(lk.body0, lk.body1, t*t*(3-2*t))
	})
	mw.targets, mw.sideR, sg.zone, sg.target = mw.targets[:0], rect{}, rect{}, -1
	ph := drawPhase()
	if ph == phaseHidden || ph == phaseBar && !mediaBarSlim() {
		mediaSeeThrough()
		mw.finish(px)
		mediaShadow(rad, k, lk)
		mediaSideRender(lk, now, 1)
		mediaStatusRender(lk, now, ph, 1)
		return
	}
	ca := contentAlpha()
	if ca < 1 { // keep the shape: the content fades over it
		mw.under = append(mw.under[:0], px...)
	}

	var labels []label
	var art, text, caption rect
	var geom playerGeom
	oy := int32(0) // the media part's top: under an island card
	showMedia := ph == phaseCompact
	cw := W - signPx(ph) // what the closed sign leaves at the right end (islanddots_windows.go)
	switch ph {
	case phaseBar:
		labels, art, showMedia = mediaBarLayout(px, cw, H, lk, now)
	case phaseMini:
		labels = mediaMiniLayout(px, cw, H, lk, now)
	case phaseVoice:
		labels = mediaVoiceLayout(px, W, H, lk, now)
	case phaseCompact:
		art, text = mediaCompactLayout(cw, H)
	case phaseExpanded:
		if len(mw.cards) > 0 {
			labels = mediaCardSection(px, W, lk, now)
			oy = s(mediaCardH(mw.cards[0]))
		}
		float := mediaFloatOn()
		switch showMedia = mediaOn(); {
		case showMedia:
			geom = mediaPlayerLayout(W, oy)
			if !float {
				caption = mediaRowLayout(W, oy+s(geom.H)-s(2))
			}
		case !float:
			caption = mediaRowLayout(W, oy-s(2))
		}
		if float {
			mediaFloatLayout(W, H)
		}
	case phaseSettings:
		labels = mediaSettingsLayout(W, H, lk)
	}
	labels = append(labels, mediaSignDraw(&mw.pillCanvas, px, W, H, ph, lk, now)...)
	if ph == phaseExpanded && !mediaSlim() { // the grab handle on the side away from the edge: swipe towards the edge to close
		hw, hh, hm := s(islandGripW), max(s(islandGripH), 2), s(5)
		hy := H - hm - hh
		if !mediaTop() {
			hy = hm
		}
		mw.fillRound(px, rect{(W - hw) / 2, hy, (W + hw) / 2, hy + hh}, float64(hh)/2, mix(lk.body1, lk.fg, 0.3), false)
	}
	if showMedia && ph != phaseExpanded { // the compact pill's and the bar's art (or a coloured tile with a note)
		artRad := float64(art.Bottom-art.Top) / 2
		n := int(art.Right - art.Left)
		if it != nil && mw.artImg != nil && n > 0 {
			if mw.artN != n || mw.artPx == nil {
				mw.artPx, mw.artN = artPixels(mw.artImg, n), n
			}
			mw.blitRound(px, mw.artPx, n, art, artRad)
		} else {
			col, fg := lk.btn, lk.quiet
			if it != nil {
				c := mediaTileColor(it)
				col = mix(c, 0x000000, 0.08)
				if !mw.dark {
					col = mix(c, 0xFFFFFF, 0.08)
				}
				fg = tileInk(col)
			}
			mw.fillRound(px, art, artRad, col, false)
			labels = append(labels, label{mfIcon, fg, mglyphMusic, art, dtText | dtCenter})
		}
	}
	hoverAct := ""
	if mw.hover >= 0 && mw.hover < len(mw.targets) {
		hoverAct = mw.targets[mw.hover].act
	}
	switch {
	case ph == phaseExpanded && showMedia:
		labels = append(labels, mediaPlayerDraw(px, W, oy, geom, hoverAct, lk, now)...)
	case ph == phaseCompact && it != nil:
		title, col := mediaName(it), lk.fg
		if mw.err != "" {
			title, col = mw.err, lk.bad
		}
		labels = append(labels, label{mfTitle, col, title, text, dtText})
	}
	cardAcc := lk.accent
	if len(mw.cards) > 0 {
		cardAcc = cardAccent(mw.cards[0], mw.dark, lk.accent)
	}
	for ti, t := range mw.targets {
		if t.kind == tkOpen || t.kind == tkStatus || t.side {
			continue
		}
		labels = append(labels, mediaTarget(&mw.pillCanvas, px, t, ti == mw.hover, lk, cardAcc, now, 0, 0)...)
	}
	if r, ok := mediaTargetRect(actBattery); ok { // the battery ring (its target draws nothing of its own)
		mediaRing(&mw.pillCanvas, px, r, lk)
	}
	if caption.Right > caption.Left {
		labels = append(labels, mediaCaption(now, caption, hoverAct, lk)...)
	}
	if labelSpy != nil {
		labelSpy(&mw.pillCanvas, px, labels)
	}
	procSetBkMode.Call(mw.mem, 1) // TRANSPARENT
	old, _, _ := procSelectObject.Call(mw.mem, mw.fonts[mfTitle])
	for _, l := range labels {
		drawText(mw.mem, mw.fonts[l.font], l.color, l.text, l.r, l.flags)
	}
	procSelectObject.Call(mw.mem, old)
	if ca < 1 && len(mw.under) == len(px) {
		procGdiFlush.Call()
		for i, u := range mw.under {
			if px[i] != u {
				px[i] = mix(u&0xFFFFFF, px[i]&0xFFFFFF, ca)
			}
		}
	}
	mediaSeeThrough()
	mw.finish(px)
	mediaShadow(rad, k, lk)
	mediaSideRender(lk, now, ca)
	mediaStatusRender(lk, now, ph, ca)
}

// mediaCaption is the shortcut row's text: the hovered shortcut's name and device, an armed one's "Click again to
// run", or how a run went (shortcutUI.caption).
func mediaCaption(now time.Time, r rect, hoverAct string, lk islandLook) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	hover := ""
	if id, ok := strings.CutPrefix(hoverAct, actSc); ok {
		hover = id
	}
	list := append(append([]IslandShortcut(nil), mw.row...), mw.more...)
	title, sub, look := mw.sc.caption(now, list, hover)
	if t, sb, ok := mediaListenHover(hoverAct); ok {
		title, sub, look = t, sb, scIdle
	}
	if title == "" {
		switch slots := mediaListenSlots(); {
		case hoverAct == actMore:
			title, sub = strconv.Itoa(len(mw.more))+" more", "Click to pick one"
		case len(mw.row) == 0 && len(slots) > 0: // the group alone: what its first button does
			title, sub = mw.listen.caption(slots[0])
		default:
			return []label{{mfSmall, lk.quiet, "Shortcuts", r, dtText}}
		}
	}
	subCol := lk.sub
	switch look {
	case scArmed, scFailed:
		subCol = lk.bad
	case scOK:
		subCol = lk.ok
	}
	if sub == "" {
		return []label{{mfChip, lk.fg, title, r, dtText}}
	}
	mid := (r.Top + r.Bottom) / 2
	return []label{{mfChip, lk.fg, title, rect{r.Left, mid - s(16), r.Right, mid}, dtText},
		{mfSmall, subCol, sub, rect{r.Left, mid, r.Right, mid + s(15)}, dtText}}
}

// mediaShadow puts the finished frame on its soft shadow (mw.out), stronger as the card grows out of the bar: the
// look's strength, or its glow (the accent's colour all round instead of a shadow under it).
func mediaShadow(rad, k float64, lk islandLook) {
	s := func(v int32) float64 { return float64(pxAt(v, mw.dpi)) }
	d := mediaStyle()
	mw.shM = pxAt(mShadow, mw.dpi)
	strength := 0.16
	if mw.dark {
		strength = 0.42
	}
	top, bot := d.Hang && mediaTop(), d.Hang && !mediaTop()
	if d.Glow > 0 {
		mw.shadowTint(&mw.out, mw.shM, rad, 0, s(6), d.Glow*k, lk.accent, top, bot)
		return
	}
	mw.shadowTint(&mw.out, mw.shM, rad, s(3), s(5), strength*k*d.Shadow, 0, top, bot)
}

// mediaSub is the card's second line: "Artist · on Pixel 8" (Paused when paused).
func mediaSub(it *MediaIslandItem) string {
	var parts []string
	if !it.Playing {
		parts = append(parts, "Paused")
	}
	if a := CleanDisplay(it.Artist, 80); a != "" {
		parts = append(parts, a)
	}
	if d := CleanDisplay(it.Device, 32); d != "" {
		parts = append(parts, "on "+d)
	}
	return strings.Join(parts, " · ")
}

// ---- input ---------------------------------------------------------------------------------------------

func mediaHit(x, y int32) int {
	for i, t := range mw.targets {
		r := t.hit
		if r.Right <= r.Left {
			r = t.r
		}
		if inRect(r, x, y) {
			return i
		}
	}
	return -1
}

// mediaOnCard: (x, y) in the window's client area (card px) is on the card, not on its shadow.
// mediaOnCard: (x, y), relative to the card's corner, is on the island — the card, or the strip between it and the
// edge it hangs from (toEdge), not the rest of the shadow around it.
func mediaOnCard(x, y int32) bool {
	if signOnZone(x, y) { // the closed bar's sign names itself instead (islanddots_windows.go)
		return false
	}
	mon, dragged := pillMonitor(mw.mons, mw.pos)
	r := toEdge(iRect{mw.x, mw.y, mw.x + mw.curW, mw.y + mw.curH}, mon, islandTop(mw.pos, dragged))
	if mw.sideR.Right > mw.sideR.Left && inRect(mw.sideR, x, y) || mediaOnStatusOpen(x, y) { // the floating shortcuts, the status pill
		return true
	}
	x, y = x+mw.x, y+mw.y
	return x >= r.L && y >= r.T && x < r.R && y < r.B
}

// mediaFinal is the frame that goes on screen: the card on its shadow, with the floating shortcuts when they show.
func mediaFinal() *pillCanvas {
	if mw.final == nil {
		return &mw.out
	}
	return mw.final
}

func cursorPos() point {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

// mediaHover tells the machine the mouse entered / left the pill and re-lays it out.
func mediaHover(on bool) {
	if mw.inside == on {
		return
	}
	mw.inside = on
	if !on {
		mw.sc.disarm()
	}
	mi.Lock()
	mi.m.pointer(time.Now(), on || mw.zoneIn)
	mi.Unlock()
	mediaRefresh()
}

// mediaClick runs a button: controls on their own goroutine (pending until they return), the island's own
// buttons here.
func mediaClick(t miTarget) {
	mi.Lock()
	host := mi.host
	mi.Unlock()
	it := mw.item
	now := time.Now()
	if !strings.HasPrefix(t.act, actSc) {
		mw.sc.disarm() // anything but the armed shortcut's second click
	}
	if mediaStatusClick(t) {
		return
	}
	switch {
	case strings.HasPrefix(t.act, actListen):
		mediaListenClick(host, strings.TrimPrefix(t.act, actListen))
		return
	case strings.HasPrefix(t.act, actSc):
		mediaShortcutClick(host, strings.TrimPrefix(t.act, actSc))
		return
	case t.act == actMore:
		mediaMoreMenu(host)
		return
	case t.act == actOpen:
		if host != nil && host.Open != nil && it != nil {
			go host.Open(it.DeviceID)
		}
		return
	case t.act == actSettings || t.act == actDone:
		mi.Lock()
		mi.m.openSettings(now, t.act == actSettings)
		mi.Unlock()
		mw.hover = -1
		mediaRefresh()
		return
	case t.act == actDismiss:
		mediaDismiss()
		return
	case t.act == actBattery: // only names the batteries (hover)
		return
	case t.act == actCardX || strings.HasPrefix(t.act, actCardBtn):
		btn := strings.TrimPrefix(t.act, actCardBtn)
		if t.act == actCardX {
			btn = "" // dismissed
		}
		if host != nil && host.Card != nil && t.card != "" {
			go host.Card(t.card, btn)
		}
		return
	case mediaSetting(t.act, host):
		return
	}
	if host == nil || host.Control == nil || it == nil {
		return
	}
	// ⏮ ⏯ ⏭ show at once as a pending press; the command goes out in order with the device's others (pressModel)
	// and its result comes back through mi.done. ⏯ sends what it shows: play or pause.
	cmds := mw.pending.press(now, t.act)
	mw.err = ""
	mediaSend(host, cmds)
	mediaRefresh()
}

// pressDone is a returned island command: its pending press's id and its error ("" = ok).
type pressDone struct {
	id  int
	err string
}

// mediaSend runs the commands, each on its own goroutine; mediaRefresh hands the result to the press model, which
// starts the device's next one.
func mediaSend(host *MediaIslandHost, cmds []pressCmd) {
	if host == nil || host.Control == nil {
		return
	}
	for _, c := range cmds {
		go func() {
			msg := ""
			if err := host.Control(c.dev, c.act); err != nil {
				msg = CleanDisplay(err.Error(), 120)
			}
			mi.Lock()
			mi.done = append(mi.done, pressDone{c.id, msg})
			if mi.hwnd != 0 {
				procPostMessageW.Call(mi.hwnd, wmMediaUpdate, 0, 0)
			}
			mi.Unlock()
		}()
	}
}

// mediaShortcutClick is a click on a shortcut's button: it runs (or a Hold shortcut arms, shortcutUI.click).
func mediaShortcutClick(host *MediaIslandHost, id string) {
	for _, sc := range mw.row {
		if sc.ID == id {
			if mw.sc.click(time.Now(), sc) {
				mediaRunShortcut(host, id)
			} else {
				mediaFrame()
			}
			return
		}
	}
}

// mediaRunShortcut runs a shortcut on its own goroutine (it can take seconds): a spinner on its button until it
// finished, then ✓ or ✕ with the error.
func mediaRunShortcut(host *MediaIslandHost, id string) {
	if host == nil || host.Shortcut == nil || mw.sc.look(time.Now(), id) == scRunning {
		return
	}
	mw.sc.started(id)
	mediaFrame()
	go func() {
		msg := ""
		if err := host.Shortcut(id); err != nil {
			msg = CleanDisplay(err.Error(), 120)
			if msg == "" {
				msg = "Didn't work"
			}
		}
		mi.Lock()
		mi.scDone = append(mi.scDone, scDone{id, msg})
		if mi.hwnd != 0 {
			procPostMessageW.Call(mi.hwnd, wmMediaUpdate, 0, 0)
		}
		mi.Unlock()
	}()
}

// mediaMoreMenu is ⋯: a menu of the shortcuts that don't fit in the row; picking one runs it (the menu is the
// confirmation a Hold shortcut asks for).
func mediaMoreMenu(host *MediaIslandHost) {
	if len(mw.more) == 0 {
		return
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	for i, sc := range mw.more {
		t := strings.ReplaceAll(scLabel(sc), "&", "&&")
		if sub := strings.ReplaceAll(CleanDisplay(sc.Sub, 48), "&", "&&"); sub != "" {
			t += "\t" + sub
		}
		procAppendMenuW.Call(menu, mfString, uintptr(menuMore+i), uintptr(unsafe.Pointer(wstr(t))))
	}
	more := mw.more
	cmd := mediaTrackMenu(menu)
	if i := int(cmd) - menuMore; i >= 0 && i < len(more) {
		mediaRunShortcut(host, more[i].ID)
	}
}

// mediaTrackMenu shows a popup menu at the mouse and returns the picked item's id (0 = none).
func mediaTrackMenu(menu uintptr) uintptr {
	pt := cursorPos()
	procSetForegroundWindow.Call(mw.hwnd) // only so the menu closes on a click elsewhere
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmNoNotify, uintptr(pt.X), uintptr(pt.Y), 0, mw.hwnd, 0)
	procPostMessageW.Call(mw.hwnd, wmNull, 0, 0)
	return cmd
}

// mediaSetting runs a settings chip (false: act is not one). The island follows at once; the agent saves it and
// sends the same settings back.
func mediaSetting(act string, host *MediaIslandHost) bool {
	p := currentIslandPrefs()
	now := time.Now()
	secs := func(prefix string) time.Duration {
		v, _ := strconv.Atoi(strings.TrimPrefix(act, prefix))
		return time.Duration(v) * time.Second
	}
	switch {
	case strings.HasPrefix(act, actHide):
		p.HideAfter = secs(actHide)
	case strings.HasPrefix(act, actCalls):
		p.CallHideAfter = secs(actCalls)
	case act == actPopUp:
		p.PopUp = !p.PopUp
	case act == actBar:
		p.Bar = !p.Bar
	case act == actReveal:
		p.Reveal = !p.Reveal
	case act == actRow:
		p.Shortcuts = !p.Shortcuts
	case strings.HasPrefix(act, actPlayer):
		p.Look.Player = pick(strings.TrimPrefix(act, actPlayer), IslandPlayers, p.Look.Player)
	case act == actSnooze1h || act == actSnoozeTm || act == actOff:
		if host != nil {
			switch {
			case act == actOff && host.Off != nil:
				go host.Off()
			case act == actSnooze1h && host.Snooze != nil:
				go host.Snooze(now.Add(time.Hour))
			case act == actSnoozeTm && host.Snooze != nil:
				go host.Snooze(snoozeTomorrow(now))
			}
		}
		p.On = false
		SetIslandPrefs(p)
		return true
	case act == actAll:
		if host != nil && host.Settings != nil {
			go host.Settings()
		}
		return true
	default:
		return false
	}
	SetIslandPrefs(p)
	if host != nil && host.Prefs != nil {
		go host.Prefs(p)
	}
	return true
}

// mediaDismiss is a swipe: tuck the island into its bar, dismissing the card on top of it (if one shows).
func mediaDismiss() {
	mi.Lock()
	host := mi.host
	mi.m.dismiss()
	mi.Unlock()
	if drawPhase() == phaseExpanded && len(mw.cards) > 0 && host != nil && host.Card != nil {
		go host.Card(mw.cards[0].ID, "")
	}
	mw.hover, mw.swipe, mw.swipeAnim, mw.swipeV, mw.swipeT = -1, 0, 0, 0, time.Time{}
	mediaRefresh()
}

const (
	swipeBack = 1 + iota
	swipeFly
)

// mediaSwipeEnd lets go of a swipe: far or fast enough flies the card off its edge (then the island tucks away),
// otherwise it springs back to its spot.
func mediaSwipeEnd(away bool) {
	mw.swipeFrom, mw.swipeAt, mw.swipeAnim = mw.swipe, time.Now(), swipeBack
	if away {
		mw.swipeAnim = swipeFly
	}
	if !mw.anim { // animations off: no flight, no spring
		mw.swipeAnim = 0
		if mw.swipe = 0; away {
			mediaDismiss()
			return
		}
	}
	mediaFrame()
}

// mediaSwipeStep moves a released swipe on; true once it has flown off and the island was tucked away.
func mediaSwipeStep() bool {
	t := time.Since(mw.swipeAt).Seconds()
	switch mw.swipeAnim {
	case swipeBack:
		if mw.swipe = swipeBackAt(mw.swipeFrom, t); t >= swipeBackDur.Seconds() {
			mw.swipe, mw.swipeAnim = 0, 0
		}
	case swipeFly:
		off, done := swipeFlyAt(mw.swipeFrom, mw.curH+mw.shM+pxAt(pillMargin, mw.dpi), t)
		mw.swipe = off
		if done { // gone off the edge: the bar fades in at its spot, out of nothing
			bw, bh := mediaBarPx()
			mw.curW, mw.curH, mw.alpha, mw.animating = bw, bh, 0, false
			mw.toPh = phaseHidden
			mediaDismiss()
			return true
		}
	}
	return false
}

// mediaDragTo moves the pill with the mouse (a drag), switching DPI when it crosses to another monitor.
func mediaDragTo(pt point) {
	mon := monitorAt(mw.mons, pt.X, pt.Y)
	if mon.DPI != 0 && mon.DPI != mw.dpi {
		mediaSetDPI(mon.DPI)
		ensureMediaFonts()
	}
	mw.x, mw.y = pt.X-mw.grabX, pt.Y-mw.grabY
	mediaRender()
	mediaPush()
}

// mediaDrop ends a drag: snap to the nearer edge, remember the position (the agent saves it to island.pos).
func mediaDrop() {
	mw.dragging, mw.down = false, false
	r := iRect{mw.x, mw.y, mw.x + mw.curW, mw.y + mw.curH}
	mon := monitorAt(mw.mons, r.cx(), r.cy())
	r = snapPill(r, mon)
	p := posOf(r, mon, mExpH)
	mw.pos = &p
	mi.Lock()
	mi.pos, mi.holdPos = &p, time.Now().Add(posHold)
	host := mi.host
	mi.Unlock()
	if host != nil && host.SavePos != nil {
		go host.SavePos(p)
	}
	mediaFrame()
}

// mediaTop: the island lives at the top edge of its monitor.
func mediaTop() bool {
	_, dragged := pillMonitor(mw.mons, mw.pos)
	return islandTop(mw.pos, dragged)
}

// mediaMenu is the right-click menu.
func mediaMenu() {
	mi.Lock()
	host := mi.host
	mi.Unlock()
	if host == nil {
		return
	}
	it := mw.item
	mw.sc.disarm()
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	add := func(id uintptr, s string) {
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(wstr(s))))
	}
	if it != nil && host.Handoff != nil {
		if h := strings.ReplaceAll(CleanDisplay(it.Handoff, 48), "&", "&&"); h != "" {
			add(menuHandoff, h)
			procAppendMenuW.Call(menu, mfSeparator, 0, 0)
		}
	}
	add(menuSnoozeHour, "Snooze 1 hour")
	add(menuSnoozeTomorrow, "Snooze until tomorrow")
	if it != nil {
		if dev := strings.ReplaceAll(CleanDisplay(it.Device, 32), "&", "&&"); dev != "" {
			add(menuHideFor, "Don't show for "+dev)
		}
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(menuSettings, "Island settings…")
	if len(mw.shortcuts) > 0 {
		if mw.prefs.Shortcuts {
			add(menuShortcuts, "Hide shortcuts")
		} else {
			add(menuShortcuts, "Show shortcuts")
		}
	}
	add(menuHide, "Tuck away")
	cmd := mediaTrackMenu(menu)
	now := time.Now()
	switch cmd {
	case menuHandoff:
		if it != nil && host.Handoff != nil {
			go host.Handoff(it.DeviceID)
		}
	case menuShortcuts:
		mediaSetting(actRow, host)
	case menuSnoozeHour, menuSnoozeTomorrow:
		act := actSnooze1h
		if cmd == menuSnoozeTomorrow {
			act = actSnoozeTm
		}
		mediaSetting(act, host)
	case menuHideFor:
		if host.HideFor != nil && it != nil {
			go host.HideFor(it.DeviceID)
		}
		mi.Lock() // at once; the agent's next update agrees
		mi.item = nil
		mi.m.feed(now, nil)
		mi.Unlock()
		mediaRefresh()
	case menuHide:
		mediaDismiss()
	case menuSettings:
		mi.Lock()
		mi.m.pointer(now, true) // as if the mouse were on it, so the view doesn't close before it gets there
		mi.m.openSettings(now, true)
		mi.m.pointer(now, mw.inside || mw.zoneIn)
		mi.Unlock()
		mediaRefresh()
	}
}

// mediaPressMove follows the mouse while the button is down: past the slop a press becomes a swipe (towards the
// island's edge, on the card or pill) or a drag (anything else).
func mediaPressMove() {
	pt := cursorPos()
	dx, dy := pt.X-mw.downPt.X, pt.Y-mw.downPt.Y
	slop := pxAt(mDragSlop, mw.dpi)
	top := mediaTop()
	if !mw.dragging && !mw.swiping && (abs32(dx) > slop || abs32(dy) > slop) {
		ph := drawPhase()
		if (ph == phaseExpanded || ph == phaseCompact) && abs32(dy) > abs32(dx) && swipeToward(dy, top) > 0 {
			mw.swiping = true
		} else {
			mw.dragging = true
		}
		mw.hover, mw.press = -1, -1
	}
	switch {
	case mw.swiping:
		now := time.Now()
		to := swipeToward(dy, top)
		if dt := now.Sub(mw.swipeT).Seconds(); !mw.swipeT.IsZero() && dt > 0 {
			mw.swipeV = 0.6*mw.swipeV + 0.4*float64(to-mw.swipe)/dt
		}
		mw.swipeDY, mw.swipe, mw.swipeT, mw.swipeAnim = dy, to, now, 0
		mediaFrame()
	case mw.dragging:
		mediaDragTo(pt)
	}
}

func mediaProc(hwnd, msg, wp, lp uintptr) uintptr {
	if hwnd != mw.hwnd && msg != wmDestroy {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	// card px (the window has a shadow margin, and the floating shortcuts may be left of the card)
	x, y := int32(int16(lp&0xFFFF))-mw.shM-mw.offX, int32(int16(lp>>16&0xFFFF))-mw.shM-mw.offY
	switch msg {
	case wmPaint: // a layered window is drawn by UpdateLayeredWindow; just validate
		var ps paintStruct
		procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate: // never takes the focus
		return maNoActivate
	case wmKeyDown, dfxChar: // only while a typed dictation is fixed in the dictation panel (islanddictfix_windows.go)
		if dictFixKey(msg, wp) {
			return 0
		}
	case wmActivate:
		dictFixActive(wp&0xFFFF != 0)
	case wmMouseMove:
		if !mw.tracking {
			tme := trackMouseEvent{Flags: tmeLeave, Track: hwnd}
			tme.Size = uint32(unsafe.Sizeof(tme))
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			mw.tracking = true
		}
		if mw.down {
			mediaPressMove()
			if mw.dragging || mw.swiping {
				return 0
			}
		}
		if on := mediaOnCard(x, y); on != mw.inside { // the shadow around the card is not the island
			if !on {
				mw.hover = -1
			}
			mediaHover(on)
		}
		if h := mediaHit(x, y); h != mw.hover {
			mw.hover = h
			mediaFrame()
		}
		return 0
	case wmMouseLeave:
		mw.tracking = false
		if mw.dragging || mw.swiping {
			return 0
		}
		mw.hover = -1
		mediaHover(false)
		return 0
	case wmSetCursor:
		if lp&0xFFFF == htClient && mw.hover >= 0 && !mw.dragging {
			hand, _, _ := procLoadCursorW.Call(0, 32649) // IDC_HAND
			procSetCursor.Call(hand)
			return 1
		}
	case wmLButtonDown:
		if !mediaOnCard(x, y) && !mediaOnStatus(x, y) {
			return 0
		}
		mw.press, mw.down, mw.downPt = mediaHit(x, y), true, cursorPos()
		mw.grabX, mw.grabY = mw.downPt.X-mw.x, mw.downPt.Y-mw.y
		procSetCapture.Call(hwnd)
		return 0
	case wmLButtonUp:
		wasDrag, wasSwipe, press := mw.dragging, mw.swiping, mw.press
		mw.down, mw.dragging, mw.swiping, mw.press = false, false, false, -1 // before ReleaseCapture: its wmCaptureChanged must not drop too
		if g, _, _ := procGetCapture.Call(); g == hwnd {
			procReleaseCapture.Call()
		}
		switch {
		case wasDrag:
			mediaDrop()
		case wasSwipe:
			if time.Since(mw.swipeT) > 80*time.Millisecond {
				mw.swipeV = 0 // held still before letting go: no fling
			}
			mediaSwipeEnd(swipeFling(mw.swipeDY, mw.swipeV, mediaTop(), mw.dpi))
		case press >= 0 && mediaHit(x, y) == press && press < len(mw.targets):
			mediaClick(mw.targets[press])
		}
		return 0
	case wmCaptureChanged:
		mediaPressLost()
		return 0
	case wmRButtonUp:
		if !mw.dragging && !mw.swiping && mediaOnCard(x, y) {
			mediaMenu()
		}
		return 0
	case wmMButtonDown:
		return 0
	case wmMButtonUp: // middle-click: play / pause
		if !mw.dragging && !mw.swiping && mediaOnCard(x, y) && mw.item != nil && drawPhase() != phaseSettings {
			mediaClick(miTarget{act: model.MediaPlayPause})
		}
		return 0
	case wmTimer:
		switch {
		case wp == idPoll:
			mediaPoll()
		case wp == idListen: // a click on Listen had no second one: dictation
			mediaListenDue()
		case mw.animating || mw.swipeAnim != 0: // the backstop (mediaFrame): only when the display's frames stopped
			if frameOverdue(time.Now(), mw.frameAt) {
				mediaSync.handled() // a frame message that will never arrive blocks every later one
				mediaFrame()
			}
		default:
			mediaRefresh()
		}
		return 0
	case wmMediaUpdate:
		mediaRefresh()
		return 0
	case wmMediaFrame:
		mediaSync.handled()
		if mw.animating || mw.swipeAnim != 0 {
			mediaFrame()
		}
		return 0
	case wmDpiChanged: // the suggested rect is ignored: the pill places itself per monitor
		mw.mons = islandMonitors()
		mediaRefresh()
		return 0
	case wmSettingChange, wmDisplayChange: // theme, animations, work areas, monitors
		mw.sysDark, mw.anim = !lightTheme(), animationsOn()
		mediaApplyTheme()
		mw.mons = islandMonitors()
		mediaRefresh()
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		mediaSync.halt()
		mediaSync.handled() // a frame message still queued for this window is never handled
		if mw.timerMs != 0 {
			procKillTimer.Call(hwnd, idTick)
			mw.timerMs = 0
		}
		if mw.pollMs != 0 {
			procKillTimer.Call(hwnd, idPoll)
			mw.pollMs = 0
		}
		procKillTimer.Call(hwnd, idListen)
		mw.lc = listenClicks{}
		mw.dragging, mw.swiping = false, false
		mi.Lock()
		if mi.hwnd == hwnd {
			mi.hwnd, mi.closing = 0, true
			// An update posted to this window after its last refresh went with it. When the machine wants a window
			// after all (a card or a song since), mediaThread opens the next one now, not at the agent's next call.
			if !mi.quit && mi.m.wantWindow(time.Now()) {
				mi.again = true
			}
		}
		mi.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func abs32(v int32) int32 { return max(v, -v) }

// ---- the answer card (CardStyleAnswer, PROTOCOL 49.7) ----------------------------------------------------------

// answerKey is what an answer's lines depend on.
type answerKey struct {
	text string
	tail bool
	w    int32
	dpi  uint32
}

// answerLayout is the lines an answer card shows in a card W device px wide, at the current DPI. Kept: measuring
// every word of it on each frame of a morph would add up.
func answerLayout(c IslandCard, W int32) []string {
	key := answerKey{c.Text, c.Tail, W, mw.dpi}
	if key == mw.ansKey && mw.ansLines != nil {
		return mw.ansLines
	}
	maxW := W - 2*pxAt(mAnswerPad, mw.dpi)
	measure := func(t string) int32 { return mediaTextWidth(mfBody, t) }
	lines := answerShown(wrapText(answerText(c), maxW, measure), answerLines, c.Tail, maxW, measure)
	if lines == nil {
		lines = []string{}
	}
	mw.ansKey, mw.ansLines = key, lines
	return lines
}

// mediaAnswerH is an answer card's height (logical px): the title row, a line per line of text (one at least), the
// buttons.
func mediaAnswerH(c IslandCard) int32 {
	n := max(int32(len(answerLayout(c, pxAt(mediaOpenW(), mw.dpi)))), 1)
	h := mAnswerTop + n*mAnswerLine + mAnswerBot
	if len(c.Buttons) > 0 {
		_, _, _, rows := answerButtons(c, pxAt(mediaOpenW(), mw.dpi))
		h += mAnswerBtnY + int32(rows)*mCardBtn + int32(rows-1)*mCardBtnGap
	}
	return h
}

// mCardBtnGap is between two rows of a card's buttons (logical px).
const mCardBtnGap = 8

// answerButtons lays an answer-style card's buttons out in a card W device px wide: x from the text's left,
// width, row, and the rows used (flowButtons: whole labels, a new row when one is full).
func answerButtons(c IslandCard, W int32) (xs, ws []int32, row []int, rows int) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	want := make([]int32, len(c.Buttons))
	for i, b := range c.Buttons {
		want[i] = max(mediaTextWidth(mfChip, cardBtnLabel(b))+2*s(16), s(64))
	}
	return flowButtons(want, W-2*s(mAnswerPad), s(8))
}

// cardRoomy: a card with buttons whose title, text or buttons don't fit its one-line layout (an agent's question
// with its answers, say). It shows like an answer instead: the text wrapped over as many lines as it needs (up to
// answerLines), the buttons whole, in rows. Cards with a countdown, progress, steps or a secret keep their layout.
func cardRoomy(c IslandCard) bool {
	if len(c.Buttons) == 0 || c.Thumb != "" || cardAnswer(c) || cardWide(c) || c.Secret || !c.Ends.IsZero() {
		return false
	}
	if _, prog := cardProgress(c); prog {
		return false
	}
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	W := pxAt(mediaStyle().openW(mw.prefs.Width, false), mw.dpi)
	gap, total := s(8), int32(0)
	for _, b := range c.Buttons {
		w := max(mediaTextWidth(mfChip, cardBtnLabel(b))+2*s(16), s(64))
		total += w + gap
		if mediaTextWidth(mfChip, cardBtnLabel(b)) > mediaTextWidth(mfChip, CleanDisplay(b.Label, 24)) {
			return true // a label the one-line layout cuts short
		}
	}
	total -= gap
	textW := W - s(108) // the card layout: icon column at the left, × column at the right
	if mediaSlim() {
		if ws, inline := slimCardButtons(c, W); inline {
			textW = W - s(56) - s(12) - s(12)
			for _, w := range ws {
				textW -= w + s(6)
			}
		} else {
			textW = W - s(68)
		}
	} else if total > W-s(62)-s(14) { // the buttons start under the text
		return true
	}
	return mediaTextWidth(mfTitle, cardTitle(c)) > textW || mediaTextWidth(mfSub, cardText(c, true)) > textW
}

// mediaAnswerSection draws an answer card: a small tinted round with the card's icon, the title, Note at the right
// of the title row (in the live colour with a mic and its ripple while Accent is "live": Orbit listens for a
// follow-up), the text's lines, and the buttons under them (left to right, like any card's).
func mediaAnswerSection(px []uint32, W int32, lk islandLook, now time.Time) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	c := mw.cards[0]
	mid := mix(lk.body0, lk.body1, 0.5)
	pad := s(mAnswerPad)
	var labels []label
	d := s(mAnswerDot)
	ty := s(10) // the title row's top
	th := s(28)
	ic := rect{pad - s(2), ty + (th-d)/2, pad - s(2) + d, ty + (th-d)/2 + d}
	icAcc := lk.accent
	if !cardAnswer(c) { // a roomy card keeps its own colour (an urgent question's)
		icAcc = cardAccent(c, mw.dark, lk.accent)
	}
	mw.fillRound(px, ic, float64(d)/2, mix(mid, icAcc, 0.24), false)
	labels = append(labels, label{mfIcon, legibleOn(icAcc, lk.fg, 3, mix(mid, icAcc, 0.24)), islandGlyph(cardIcon(c)), ic, dtText | dtCenter})
	right := W - pad
	if more := cardMore(mw.cards); more != "" {
		w := mediaTextWidth(mfSmall, more) + s(12)
		r := rect{right - w, ty + (th-s(18))/2, right, ty + (th-s(18))/2 + s(18)}
		mw.fillRound(px, r, float64(r.Bottom-r.Top)/2, lk.btn, false)
		labels = append(labels, label{mfSmall, lk.sub, more, r, dtText | dtCenter})
		right = r.Left - s(10)
	}
	if note := CleanDisplay(c.Note, 32); note != "" {
		col := lk.sub
		w := mediaTextWidth(mfSub, note)
		labels = append(labels, label{mfSub, col, note, rect{right - w, ty, right, ty + th}, dtText | dtRight})
		right -= w
		if c.Accent == "live" { // listening: a mic in the live colour, a ripple going out of it
			acc := cardAccent(c, mw.dark, lk.accent)
			labels[len(labels)-1].color = acc
			md := s(20)
			dot := rect{right - s(6) - md, ty + (th-md)/2, right - s(6), ty + (th-md)/2 + md}
			cx, cy, r := float64(dot.Left+dot.Right)/2, float64(dot.Top+dot.Bottom)/2, float64(md)/2
			ph := float64(now.UnixNano()%int64(voicePulse)) / float64(voicePulse)
			mw.strokeArc(px, cx, cy, r+1+ph*float64(s(4)), float64(s(2)), 0, 2*math.Pi, acc, 0.55*(1-ph)*(1-ph))
			mw.fillRound(px, dot, r, mix(mid, acc, 0.2+0.08*(0.5+0.5*math.Cos(2*math.Pi*ph))), false)
			labels = append(labels, label{mfIcon, acc, islandGlyph("mic"), dot, dtText | dtCenter})
			right = dot.Left
		}
		right -= s(10)
	}
	labels = append(labels, label{mfTitle, lk.fg, cardTitle(c), rect{ic.Right + s(10), ty, right, ty + th}, dtText})
	y := s(mAnswerTop)
	lh := s(mAnswerLine)
	lines := answerLayout(c, W)
	for _, l := range lines {
		labels = append(labels, label{mfBody, lk.fg, l, rect{pad, y, W - pad + s(2), y + lh}, dtText})
		y += lh
	}
	if len(lines) == 0 {
		y += lh
	}
	if c.Pin && !c.Tail { // a click on the text keeps the answer (its button "pin"; nothing drawn: the hand says so)
		mw.targets = append(mw.targets, miTarget{r: rect{pad, s(mAnswerTop), W - pad, y}, act: actCardBtn + "pin", kind: tkOpen, card: c.ID})
	}
	if len(c.Buttons) > 0 {
		by := y + s(mAnswerBtnY)
		xs, ws, row, _ := answerButtons(c, W)
		for i, b := range c.Buttons {
			ry := by + int32(row[i])*(s(mCardBtn)+s(mCardBtnGap))
			r := rect{pad + xs[i], ry, pad + xs[i] + ws[i], ry + s(mCardBtn)}
			mw.targets = append(mw.targets, miTarget{r: r, hit: grow(r, s(4), s(3)), act: actCardBtn + b.ID,
				text: cardBtnLabel(b), sel: b.Primary, kind: tkCardBtn, card: c.ID})
		}
	}
	if mediaOn() { // the media part follows: a hairline between the two
		hy := float64(s(mediaCardH(c))) - 0.5
		mw.fillBar(px, float64(pad), float64(W-pad), hy, 1, mix(mid, lk.fg, 0.12))
	}
	return labels
}
