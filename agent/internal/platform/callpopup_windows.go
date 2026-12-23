// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"log"
	"maps"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The call island (docs/REDESIGN.md 6.1, PROTOCOL 14): ONE floating pill, top-centre of the primary work area,
// topmost, that never takes the focus by itself. It morphs through a call instead of opening and closing cards:
//
//	ringing     ( ◯ Mom · S24 )               [Decline] [Answer on phone] [×]   avatar glow pulses
//	on phone    ( ◯ Mom  02:14 · on S24 )     [end] [×]                         compact
//	ended       ( Mom · Call ended 4:02 )     [Call back] [Text]                fades out after 2 s
//	dial        ( ☎ +1 555… · from S24 ▾ )    [Call] [×]                        a tel: link; never dials by itself
//	folded      ▬ (48 × 6, green)                                                pulses softly while a call rings
//
// Calls always keep their audio on the phone. A failed action shows as one line in red. Size and opacity
// changes animate (ease-out, ≤ 220 ms, ~60 fps) unless Windows "Show animations" is off. Clicking a button doesn't
// take the focus; clicking the body does, for the keyboard: Tab moves between buttons, Enter/Space presses the
// focused (else the green) one, Esc hides the island for these calls. It is a layered window (per-pixel alpha,
// anti-aliased pill drawn into a DIB, GDI text), follows the light/dark setting, and is hidden from screen
// capture like the share banner. Its thread and timer only exist while it shows.
//
// With island.callHideAfter it folds into a bar at its spot that long after the calls last changed (callFold in
// callisland.go, docs/SYNC.md 2a); the ended card and a dial prompt never fold. The mouse on the bar, or resting
// against the top edge (island.reveal), unfolds it while the mouse stays. Only while folded (or unfolded from the
// edge) a second timer reads the cursor (GetCursorPos, 20/s, with reveal) and checks for a full-screen app (2/s),
// under which the bar hides. Folded, it never takes the focus.

const (
	popupClass      = "OrbitCallIsland"
	islandMargin    = 10         // logical px below the top of the work area
	islandGap       = 6          // between pills when several calls show
	islandMax       = 3          // pills at once
	wmPopupUpdate   = 0x8000 + 4 // WM_APP+4: calls, dial prompt (or the flyout) changed
	wmPopupDone     = 0x8000 + 5 // WM_APP+5: a button's action finished
	wmEraseBkgnd    = 0x0014
	wmSettingChange = 0x001A
	wmDisplayChange = 0x007E
	wmKeyDown       = 0x0100
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmMouseLeave    = 0x02A3
	vkEscape        = 0x1B
	vkSpace         = 0x20
	vkShiftKey      = 0x10
	tmeLeave        = 0x2
	maActivate      = 1
	swpShowWindow   = 0x40
	dtText          = 0x20 | 0x4 | 0x8000 | 0x800 // DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | DT_NOPREFIX
	sndAliasAsync   = 0x10000 | 0x1 | 0x2         // SND_ALIAS | SND_ASYNC | SND_NODEFAULT
	qunsAccepts     = 5                           // QUNS_ACCEPTS_NOTIFICATIONS
	idTick          = 1
	idFold          = 2 // the fold timer: edge watch, full-screen check, the next fold
	ulwAlpha        = 2
	spiClientAnim   = 0x1042 // SPI_GETCLIENTAREAANIMATION ("Show animations in Windows")
	animDur         = 240 * time.Millisecond
	callSpringDur   = 700 * time.Millisecond // the grow spring has settled by then
	endedShow       = 2 * time.Second
)

var (
	procKillTimer                    = user32.NewProc("KillTimer")
	procTrackMouseEvent              = user32.NewProc("TrackMouseEvent")
	procSHQueryUserNotificationState = windows.NewLazySystemDLL("shell32.dll").NewProc("SHQueryUserNotificationState")
	islUpdateLayeredWindow           = user32.NewProc("UpdateLayeredWindow")
	islSystemParametersInfo          = user32.NewProc("SystemParametersInfoW")
	islSetWindowText                 = user32.NewProc("SetWindowTextW")
	islGetTextExtent                 = gdi32.NewProc("GetTextExtentPoint32W")
	islGetKeyState                   = user32.NewProc("GetKeyState")
)

type trackMouseEvent struct {
	Size, Flags uint32
	Track       uintptr
	HoverTime   uint32
}

type islSize struct{ CX, CY int32 }

// popup is the cross-goroutine state of the island.
var popup struct {
	sync.Mutex
	running bool    // window thread alive
	hwnd    uintptr // 0 while being created or after it was destroyed
	closing bool    // destroyed, thread still finishing
	again   bool    // a show arrived while closing: create a fresh window afterwards
	calls   []IslandCall
	dial    *islandDial // a tel: link waiting for its Call button
	host    *IslandHost
	legacy  func(phoneID, action string) error // ShowCalls' act (no host)
	hidden  map[string]int                     // live call pills the user hid ("c|<phone>") → the kind they had then
	waiters []chan bool                        // shows waiting for the window
	done    []popDone                          // finished button actions
}

type islandDial struct {
	number string
	phones []IslandPhone
	seq    int
}

type popDone struct {
	key, act, err string
}

// Card kinds.
const (
	kRinging = iota
	kOnPhone // answering or active: calls always keep their audio on the phone
	kEnded
	kDial
)

// islCard is one pill. Cards live on the window thread and persist across updates (matched by key), so a call's
// pill morphs in place and keeps what the user did to it (hidden, pending action, error).
type islCard struct {
	IslandCall
	key       string // "c|<phone>" live call, "e|<phone>|<n>" ended, "d|<n>" dial
	kind      int
	hidden    bool
	chimed    bool
	busy      string // action in flight
	err       string // last failed action
	wasActive bool   // ended: it was answered (else missed / declined)
	declined  bool
	endedAt   time.Time
	talk      time.Duration
	dialPhone int // dial: index into phones
	dial      *islandDial
	r         rect // device px, in the window, at the current size
}

const (
	btnNeutral = iota
	btnGreen
	btnRed
	btnClose
	btnIconRed // round red icon button
	btnLink    // text without a button face (dial phone picker)
)

type popTarget struct {
	r     rect
	card  int
	act   string // a Call* action, or close / call_back / next_phone / dial_cancel
	label string
	kind  int
}

// cp is the window-thread-only state.
var cp struct {
	hwnd     uintptr
	share    int // the display affinity set on the window (-1 = none yet)
	cards    []islCard
	targets  []popTarget
	hover    int
	press    int
	focus    int // keyboard focus (Tab), -1 = none
	tracking bool
	timerMs  uint32
	dpi      uint32
	dark     bool
	anim     bool // Windows "Show animations"
	seq      int
	fonts    [7]uintptr
	fontDPI  uint32
	measure  uintptr // DC for text measuring
	// back buffer + coverage (pill_windows.go)
	pillCanvas
	// geometry (device px): the window animates from (fromW, fromH, fromA) to (toW, toH, toA)
	curW, curH       int32
	fromW, fromH     int32
	toW, toH         int32
	alpha, fromA     float64
	toA              float64
	animAt           time.Time
	frameAt          time.Time // the last frame drawn (frameOverdue)
	animating        bool
	shown, destroyAt bool
	x, y             int32
	// folding into a bar: foldAmt animates from fromFold to toFold with the size (0 = the pills, 1 = the bar)
	fold              callFold
	view              foldView
	foldAmt, fromFold float64
	toFold            float64
	openW, openH      int32     // the pills' size (device px) while folded: the reveal zone's width
	glow              float64   // the bar's pulse (opacity factor)
	foldMs            uint32    // the fold timer's interval (0 = off)
	quietAt           time.Time // full screen last checked
	lastQuiet         bool      // the last full-screen check (applied once two agree)
	title             string    // the window title last set
	active            bool      // the window has the keyboard focus (clicked on its body)
}

const (
	fName = iota
	fSub
	fBtn
	fAvatar
	fGlyph
	fIcon
	fSmall
)

// SetIslandHost connects the island to the agent (its buttons, the phones for tel: links).
func SetIslandHost(h *IslandHost) {
	popup.Lock()
	popup.host = h
	popup.Unlock()
}

// ShowIsland shows (or morphs) the island for calls. It waits up to 2 s for a new window and reports whether the
// island shows; false means the caller should fall back to a toast.
func ShowIsland(calls []IslandCall) bool {
	popup.Lock()
	popup.calls = slices.Clone(calls)
	if popup.hidden == nil {
		popup.hidden = map[string]int{}
	}
	show, live := popup.dial != nil, map[string]bool{}
	for _, c := range calls {
		key := "c|" + c.PhoneID
		live[key] = true
		if _, ok := popup.hidden[key]; !ok {
			show = true
		}
	}
	for key := range popup.hidden {
		if !live[key] {
			delete(popup.hidden, key)
		}
	}
	return islandEnsure(show)
}

// islandEnsure posts an update to the window, or creates it when show and none is up. Called with popup held;
// releases it.
func islandEnsure(show bool) bool {
	if !show || (popup.hwnd != 0 && !popup.closing) {
		up := popup.hwnd != 0 && !popup.closing
		if popup.hwnd != 0 {
			procPostMessageW.Call(popup.hwnd, wmPopupUpdate, 0, 0) // closes itself when nothing is left
		}
		popup.Unlock()
		return show && up
	}
	ch := make(chan bool, 1)
	popup.waiters = append(popup.waiters, ch)
	switch {
	case !popup.running:
		popup.running, popup.closing, popup.again = true, false, false
		go popupThread()
	case popup.closing:
		popup.again = true
	}
	popup.Unlock()
	select {
	case ok := <-ch:
		return ok
	case <-time.After(2 * time.Second):
		return false
	}
}

// ShowDial opens the island for a tel: link: the number and a Call button (it never dials by itself).
func ShowDial(number string) error {
	popup.Lock()
	h := popup.host
	popup.Unlock()
	if h == nil || h.Phones == nil {
		return ErrUnsupported
	}
	phones := h.Phones()
	if len(phones) == 0 {
		return fmt.Errorf("no phone paired with Orbithread can place calls")
	}
	popup.Lock()
	seq := 1
	if popup.dial != nil {
		seq = popup.dial.seq + 1
	}
	popup.dial = &islandDial{number: number, phones: phones, seq: seq}
	if !islandEnsure(true) {
		return fmt.Errorf("couldn't open the call island")
	}
	return nil
}

// ShowCalls is the v2 popup API: without an agent host (SetIslandHost) it shows calls in the island with the v2
// buttons (ringing calls only); with one the agent drives the island itself and this only reports whether it is up.
func ShowCalls(calls []PopupCall, act func(phoneID, action string) error) bool {
	popup.Lock()
	if popup.host != nil {
		up := popup.hwnd != 0 && !popup.closing
		popup.Unlock()
		return up
	}
	popup.legacy = act
	popup.Unlock()
	var list []IslandCall
	for _, c := range calls {
		if c.Ringing {
			list = append(list, IslandCall{PhoneID: c.PhoneID, Phone: c.Phone, Caller: c.Caller, Incoming: true, State: "ringing"})
		}
	}
	return ShowIsland(list)
}

// popupSignal answers the waiting shows. Caller holds popup.
func popupSignal(ok bool) {
	for _, ch := range popup.waiters {
		ch <- ok
	}
	popup.waiters = nil
}

// popupNudge re-lays the island out (the tray flyout opened or closed; the island stays top-centre).
func popupNudge() {
	popup.Lock()
	if popup.hwnd != 0 {
		procPostMessageW.Call(popup.hwnd, wmPopupUpdate, 0, 0)
	}
	popup.Unlock()
}

var registerPopupClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{WndProc: windows.NewCallback(popupProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
		ClassName: wstr(popupClass)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func popupThread() {
	runtime.LockOSThread() // never unlocked: the window lives on this thread
	for {
		runPopup()
		popup.Lock()
		if !popup.again {
			popupSignal(false) // the window couldn't be created
			popup.running, popup.hwnd, popup.closing = false, 0, false
			popup.Unlock()
			return
		}
		popup.again, popup.closing = false, false
		popup.Unlock()
	}
}

func runPopup() {
	if err := registerPopupClass(); err != nil {
		log.Printf("call island: %v", err)
		return
	}
	work, _ := primaryWork()
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExLayered,
		uintptr(unsafe.Pointer(wstr(popupClass))), uintptr(unsafe.Pointer(wstr("Orbithread call"))), wsPopup,
		uintptr((work.Left+work.Right)/2), uintptr(work.Top), 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("call island: CreateWindowEx: %v", e)
		return
	}
	cp.hwnd, cp.hover, cp.press, cp.focus, cp.tracking, cp.timerMs = hwnd, -1, -1, -1, false, 0
	cp.dpi, cp.dark, cp.anim = dpiForWindow(hwnd), !lightTheme(), animationsOn()
	cp.curW, cp.curH, cp.alpha, cp.shown, cp.destroyAt, cp.animating = 0, 0, 0, false, false, false
	cp.toW, cp.toH, cp.toA = 0, 0, 0
	cp.fold, cp.view, cp.foldAmt, cp.fromFold, cp.toFold, cp.glow, cp.foldMs, cp.active = callFold{}, foldOpen, 0, 0, 0, 1, 0, false
	cp.share = -1
	popup.Lock()
	popup.hwnd = hwnd
	popup.Unlock()
	popupRefresh()
	popup.Lock()
	popupSignal(islandVisible())
	popup.Unlock()
	messageLoop()
	popupFree()
}

// popupFree releases the back buffer and fonts (window thread, after the window is gone).
func popupFree() {
	cp.free()
	if cp.measure != 0 {
		procDeleteDC.Call(cp.measure)
		cp.measure = 0
	}
	for i, f := range cp.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
			cp.fonts[i] = 0
		}
	}
	cp.hwnd, cp.targets, cp.fontDPI, cp.mask = 0, nil, 0, nil // cards stay: what the user hid stays hidden
}

// primaryWork returns the primary monitor's work area and its monitor rect.
func primaryWork() (work, mon rect) {
	work, mon = rect{0, 0, 1280, 800}, rect{0, 0, 1280, 800}
	h, _, _ := procMonitorFromPoint.Call(0, 1) // (0,0), MONITOR_DEFAULTTOPRIMARY
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		work, mon = mi.Work, mi.Monitor
	}
	return work, mon
}

func lightTheme() bool { return themeLight(systemLightTheme) }

// systemLightTheme is Windows' "Choose your app mode": Light.
func systemLightTheme() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 1
}

// animationsOn reads Windows "Show animations in Windows" (Accessibility → Visual effects).
func animationsOn() bool {
	var on int32 = 1
	if r, _, _ := islSystemParametersInfo.Call(spiClientAnim, 0, uintptr(unsafe.Pointer(&on)), 0); r == 0 {
		return true
	}
	return on != 0
}

// ---- state ---------------------------------------------------------------------------------------------

// kindOf maps a call's v3 state to its pill.
func kindOf(c IslandCall) int {
	switch c.State {
	case "ringing":
		return kRinging
	case "ended":
		return kEnded
	}
	return kOnPhone
}

// islandVisible: some pill shows (window thread).
func islandVisible() bool {
	return slices.ContainsFunc(cp.cards, func(c islCard) bool { return !c.hidden })
}

// popupRefresh merges the latest calls, dial prompt and finished actions into the pills, then morphs the window
// to them (or fades it out when nothing is left).
func popupRefresh() {
	if a := int(captureAffinity(currentIslandPrefs().InShare)); cp.hwnd != 0 && cp.share != a { // island.inShare
		procSetWindowDisplayAffinity.Call(cp.hwnd, uintptr(a)) // Windows 10 2004+; best effort
		cp.share = a
	}
	popup.Lock()
	calls, dial, done, legacy := popup.calls, popup.dial, popup.done, popup.host == nil
	hidden := maps.Clone(popup.hidden)
	popup.done = nil
	popup.Unlock()
	now := time.Now()
	for _, d := range done {
		i := slices.IndexFunc(cp.cards, func(c islCard) bool { return c.key == d.key })
		if i < 0 {
			continue
		}
		c := &cp.cards[i]
		c.busy = ""
		switch {
		case d.err != "":
			c.err = d.err
		case c.kind == kDial || d.act == "call_back":
			c.hidden = true // the call it placed shows as its own pill
			if c.kind == kDial {
				popup.Lock()
				if popup.dial == c.dial {
					popup.dial = nil
				}
				popup.Unlock()
			}
		case d.act == CallDecline:
			c.declined = true
		}
	}
	live := map[string]bool{}
	var next []islCard
	for _, call := range calls {
		key := "c|" + call.PhoneID
		live[key] = true
		k := kindOf(call)
		i := slices.IndexFunc(cp.cards, func(c islCard) bool { return c.key == key })
		if i < 0 {
			c := islCard{IslandCall: call, key: key, kind: k, wasActive: k != kRinging}
			// a new call from the same phone replaces its ended pill
			cp.cards = slices.DeleteFunc(cp.cards, func(o islCard) bool { return o.kind == kEnded && o.PhoneID == call.PhoneID })
			next = append(next, c)
			continue
		}
		c := cp.cards[i]
		if c.kind != k {
			c.err = ""
		}
		c.IslandCall, c.kind = call, k
		c.wasActive = c.wasActive || k != kRinging
		next = append(next, c)
	}
	for _, c := range cp.cards {
		switch {
		case c.kind == kEnded:
			if now.Sub(c.endedAt) < endedShow || cp.hover >= 0 && hoverCard() == c.key {
				next = append(next, c)
			}
		case c.kind == kDial:
			if dial != nil && c.dial == dial && !c.hidden {
				next = append(next, c)
			}
		case !live[c.key] && !c.hidden: // the call ended: show it ended for a moment
			cp.seq++
			c.wasActive = c.wasActive || c.kind != kRinging
			c.talk = max(now.Sub(c.Since), 0)
			c.key, c.kind, c.endedAt, c.busy, c.err = fmt.Sprintf("e|%s|%d", c.PhoneID, cp.seq), kEnded, now, "", ""
			if legacy {
				c.Number = "" // no agent to call back through
			}
			next = append(next, c)
		}
	}
	if dial != nil && !slices.ContainsFunc(next, func(c islCard) bool { return c.dial == dial }) &&
		!slices.ContainsFunc(cp.cards, func(c islCard) bool { return c.dial == dial }) {
		next = append([]islCard{{key: fmt.Sprintf("d|%d", dial.seq), kind: kDial, dial: dial,
			IslandCall: IslandCall{Number: dial.number, Caller: dial.number}}}, next...)
	}
	cp.cards = next
	for i := range cp.cards {
		c := &cp.cards[i]
		if _, ok := hidden[c.key]; ok {
			c.hidden = true
		} else if strings.HasPrefix(c.key, "c|") {
			c.hidden = false
		}
		if c.kind == kRinging && !c.chimed && !c.hidden {
			c.chimed = true
			popupChime()
		}
	}
	cp.fold.setPrefs(currentIslandPrefs())
	cp.fold.feed(now, calls)
	islandMorph()
}

// hidePill hides pill i for its call (live calls: until the call ends).
func hidePill(i int) {
	c := &cp.cards[i]
	c.hidden = true
	if strings.HasPrefix(c.key, "c|") {
		popup.Lock()
		if popup.hidden == nil {
			popup.hidden = map[string]int{}
		}
		popup.hidden[c.key] = c.kind
		popup.Unlock()
	}
}

// hoverCard is the key of the pill under the mouse ("" = none).
func hoverCard() string {
	if cp.hover < 0 || cp.hover >= len(cp.targets) {
		return ""
	}
	t := cp.targets[cp.hover]
	if t.card < len(cp.cards) {
		return cp.cards[t.card].key
	}
	return ""
}

// popupChime plays the notification sound once for a new ringing call (the toast it replaces would have), unless
// Windows says not to disturb (presentation, full screen, quiet hours) or Find my PC is ringing.
func popupChime() {
	var st uint32
	if procSHQueryUserNotificationState.Find() == nil {
		if hr, _, _ := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&st))); hr == 0 && st != qunsAccepts {
			return
		}
	}
	ringing.Lock()
	busy := ringing.t != nil
	ringing.Unlock()
	if !busy {
		procPlaySoundW.Call(uintptr(unsafe.Pointer(wstr("Notification.Default"))), 0, sndAliasAsync)
	}
}

// ---- geometry and animation ----------------------------------------------------------------------------

// pillSize is a pill's size (logical px) for its kind.
func pillSize(c *islCard) (w, h int32) {
	switch c.kind {
	case kRinging:
		return 468, 64
	case kOnPhone:
		if c.err != "" {
			return 468, 56
		}
		return 372, 48
	case kEnded:
		return 380, 48
	}
	return 452, 56 // dial
}

// islandMorph sets the window's target size (and opacity) from the visible pills — or the bar, folded — and
// starts the animation.
func islandMorph() {
	s := func(v int32) int32 { return scaleDPI(v, cp.dpi) }
	var w, h int32
	n := 0
	for i := range cp.cards {
		c := &cp.cards[i]
		if c.hidden || n == islandMax {
			continue
		}
		pw, ph := pillSize(c)
		w = max(w, s(pw))
		if n > 0 {
			h += s(islandGap)
		}
		h += s(ph)
		n++
	}
	ensureFonts()
	if n == 0 { // fade out at the size it has, then go
		islandAnimate(cp.curW, cp.curH, 0)
		cp.destroyAt = true
		return
	}
	cp.destroyAt = false
	cp.openW, cp.openH = w, h
	now := time.Now()
	cp.fold.hold(now, islandHeld())
	v := cp.fold.view(now)
	if v != foldOpen && cp.view == foldOpen { // folding: is a full-screen app up (it isn't checked while open)?
		cp.fold.setQuiet(fullScreenBusy())
		cp.quietAt, v = now, cp.fold.view(now)
	}
	cp.view = v
	switch v {
	case foldBar, foldGone:
		cp.toFold = 1
		if v == foldBar {
			islandAnimate(s(barW), s(barH), 1)
		} else {
			islandAnimate(s(barW), s(barH), 0)
		}
	default:
		cp.toFold = 0
		islandAnimate(w, h, 1)
	}
	islandTitle()
	foldArm(now)
}

// islandHeld: the island must not fold — the ended card or a dial prompt shows, or the keyboard is in it.
func islandHeld() bool {
	return cp.active || slices.ContainsFunc(cp.cards, func(c islCard) bool { return !c.hidden && (c.kind == kEnded || c.kind == kDial) })
}

// foldSync re-reads the fold machine after the mouse, a hold or the clock moved: morphs between the pills and the
// bar when that changed, else just re-arms the fold timer.
func foldSync() {
	now := time.Now()
	cp.fold.hold(now, islandHeld())
	if cp.fold.view(now) != cp.view {
		islandMorph()
		return
	}
	foldArm(now)
}

// foldArm sets the fold timer: islandPollFast while the cursor is watched, islandPollQuiet while folded (the
// full-screen check), else the next fold; off when nothing is due.
func foldArm(now time.Time) {
	var d time.Duration
	switch {
	case cp.fold.watch(now):
		d = islandPollFast
	case cp.view != foldOpen:
		d = islandPollQuiet
	}
	if n := cp.fold.next(now); n > 0 && (d == 0 || n < d) {
		d = n
	}
	ms := uint32(0)
	if d > 0 {
		ms = uint32(max(d.Milliseconds()+1, 10)) // not before it is due
	}
	switch {
	case ms == 0 && cp.foldMs != 0:
		procKillTimer.Call(cp.hwnd, idFold)
	case ms != 0 && ms != cp.foldMs:
		procSetTimer.Call(cp.hwnd, idFold, uintptr(ms), 0)
	}
	cp.foldMs = ms
}

// foldTick is the fold timer: the full-screen check (folded, every islandPollQuiet), the cursor (when watched),
// then whatever is due.
func foldTick() {
	now := time.Now()
	if cp.view != foldOpen && now.Sub(cp.quietAt) >= islandPollQuiet-islandPollFast/2 {
		cp.quietAt = now
		if q := fullScreenBusy(); q == cp.lastQuiet { // twice the same: a flapping check doesn't blink the bar
			cp.fold.setQuiet(q)
		} else {
			cp.lastQuiet = q
		}
	}
	if cp.fold.watch(now) {
		foldPointer()
		return
	}
	foldSync()
}

// foldPointer tells the fold machine where the mouse is: on the island (between its WM_MOUSEMOVE and
// WM_MOUSELEAVE — not the window rect, whose transparent corners and gaps get no mouse messages), and / or in the
// reveal zone at the top of the primary display (the unfolded island's width).
func foldPointer() {
	pt, on := cursorPos(), cp.tracking && cp.shown
	work, mon := primaryWork()
	z := revealZone(islandMonitor{Bounds: toIRect(mon), Work: toIRect(work), DPI: cp.dpi, Primary: true}, nil, false, cp.openW)
	zone := pt.X >= z.L && pt.X < z.R && pt.Y >= z.T && pt.Y < z.B
	cp.fold.pointer(time.Now(), on, zone)
	foldSync()
}

// islandAnimate starts a transition from the current size / opacity to (w, h, a); instant without animations.
func islandAnimate(w, h int32, a float64) {
	if w == cp.toW && h == cp.toH && a == cp.toA && (cp.animating || cp.curW == w && cp.curH == h && cp.alpha == a && cp.foldAmt == cp.toFold) {
		islandFrame()
		return
	}
	if cp.curW == 0 || cp.curH == 0 { // first show: grow from a smaller pill
		cp.curW, cp.curH = w*3/4, h
	}
	cp.fromW, cp.fromH, cp.fromA, cp.fromFold = cp.curW, cp.curH, cp.alpha, cp.foldAmt
	cp.toW, cp.toH, cp.toA = w, h, a
	cp.animAt, cp.animating = time.Now(), cp.anim
	if !cp.anim {
		cp.curW, cp.curH, cp.alpha, cp.foldAmt = w, h, a, cp.toFold
	}
	islandFrame()
}

// islandStep advances the animation; false when it has finished.
func islandStep() bool {
	if !cp.animating {
		return false
	}
	el := time.Since(cp.animAt)
	t := min(float64(el)/float64(animDur), 1)
	e := 1 - math.Pow(1-t, 3)                                                       // ease-out cubic: shrinking, fading out, folding
	if cp.toW*cp.toH >= cp.fromW*cp.fromH && cp.toA >= cp.fromA && cp.toFold == 0 { // growing: a soft spring
		t = min(el.Seconds()/callSpringDur.Seconds(), 1)
		e = spring(el.Seconds())
	}
	lerp := func(a, b int32) int32 { return a + int32(math.Round(float64(b-a)*e)) }
	cp.curW, cp.curH = lerp(cp.fromW, cp.toW), lerp(cp.fromH, cp.toH)
	cp.alpha = min(max(cp.fromA+(cp.toA-cp.fromA)*e, 0), 1)
	cp.foldAmt = min(max(cp.fromFold+(cp.toFold-cp.fromFold)*e, 0), 1)
	if t >= 1 {
		cp.curW, cp.curH, cp.alpha, cp.foldAmt, cp.animating = cp.toW, cp.toH, cp.toA, cp.toFold, false
	}
	return cp.animating
}

// islandFrame draws the current frame, then arms the timer for what moves next (or closes the window).
func islandFrame() {
	cp.frameAt = time.Now()
	islandStep()
	if cp.destroyAt {
		if !cp.animating || cp.bmp == 0 || cp.curW != cp.bw || cp.curH != cp.bh {
			procDestroyWindow.Call(cp.hwnd)
			return
		}
		islandPush() // fade the last frame out
	} else {
		islandRender()
	}
	ms := uint32(0)
	pulse := slices.ContainsFunc(cp.cards, func(c islCard) bool {
		return !c.hidden && c.kind == kRinging && c.busy == ""
	})
	clock := slices.ContainsFunc(cp.cards, func(c islCard) bool {
		return !c.hidden && (c.kind == kOnPhone || c.kind == kEnded)
	})
	if cp.animating {
		callSync.run(cp.hwnd, wmCallFrame) // frames on the display's beat
	} else {
		callSync.halt()
	}
	switch {
	case cp.animating: // a slow timer beside the display's frames: it draws when they stop coming (wmTimer)
		ms = uint32(islandFrameBackstop / time.Millisecond)
	case cp.view != foldOpen: // the bar: only its pulse moves, while a call rings
		if cp.view == foldBar && cp.anim && foldRinging() {
			ms = 40
		}
	case pulse && cp.anim:
		ms = 33
	case slices.ContainsFunc(cp.cards, func(c islCard) bool { return c.kind == kEnded }):
		ms = 250
	case clock || pulse:
		ms = 1000
	}
	if ms != cp.timerMs {
		if ms == 0 {
			procKillTimer.Call(cp.hwnd, idTick)
		} else {
			procSetTimer.Call(cp.hwnd, idTick, uintptr(ms), 0)
		}
		cp.timerMs = ms
	}
}

// islandTitle names the window for screen readers (the island has no child controls).
func islandTitle() {
	t := "Orbithread call"
	for _, c := range cp.cards {
		if c.hidden {
			continue
		}
		name, phone := orUnknown(CleanDisplay(c.Caller, 48)), CleanDisplay(c.Phone, 32)
		switch c.kind {
		case kRinging:
			t = "Incoming call from " + name + " on " + phone + ". Enter answers, Escape hides."
		case kOnPhone:
			t = "Call with " + name + " on " + phone
		case kEnded:
			t = "Call with " + name + " ended"
		case kDial:
			t = "Call " + name + "? Enter calls, Escape cancels."
		}
		break
	}
	if t != cp.title { // only on a change: a SetWindowText per tick wakes screen readers and the shell for nothing
		cp.title = t
		islSetWindowText.Call(cp.hwnd, uintptr(unsafe.Pointer(wstr(t))))
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "Unknown caller"
	}
	return s
}

// ---- drawing -------------------------------------------------------------------------------------------

func ensureFonts() {
	d := cp.dpi
	if cp.fontDPI == d {
		return
	}
	for i, f := range cp.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
		}
		cp.fonts[i] = 0
	}
	mk := func(px, weight int32, face string) uintptr {
		quality := uintptr(5) // CLEARTYPE_QUALITY; glyphs use ANTIALIASED_QUALITY (no colour fringes)
		if face != "Segoe UI" {
			quality = 4
		}
		f, _, _ := procCreateFontW.Call(uintptr(-scaleDPI(px, d)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, quality, 0,
			uintptr(unsafe.Pointer(wstr(face))))
		return f
	}
	cp.fonts = [7]uintptr{mk(14, 600, "Segoe UI"), mk(12, 400, "Segoe UI"), mk(13, 600, "Segoe UI"),
		mk(16, 600, "Segoe UI"), mk(16, 400, "Segoe MDL2 Assets"), mk(15, 400, "Segoe MDL2 Assets"),
		mk(10, 400, "Segoe MDL2 Assets")}
	cp.fontDPI = d
}

// textWidth measures s in font (device px).
func textWidth(font int, s string) int32 {
	if cp.measure == 0 {
		cp.measure, _, _ = procCreateCompatibleDC.Call(0)
		if cp.measure == 0 {
			return int32(len(s)) * scaleDPI(8, cp.dpi)
		}
	}
	procSelectObject.Call(cp.measure, cp.fonts[font])
	u := windows.StringToUTF16(s)
	var sz islSize
	islGetTextExtent.Call(cp.measure, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	return sz.CX
}

// popupPalette: colours as 0xRRGGBB.
type popupPalette struct{ bg, line, fg, sub, err, btn, btnHover, btnFg, green, red, accent, focus uint32 }

func palette(dark bool) popupPalette {
	p := popupPalette{bg: 0xFFFFFF, line: 0xE4E4E7, fg: 0x09090B, sub: 0x52525B, err: 0xDC2626, btn: 0xF4F4F5,
		btnHover: 0xE4E4E7, btnFg: 0x09090B, green: 0x16A34A, red: 0xDC2626, accent: 0x6366F1, focus: 0x09090B}
	if dark {
		p = popupPalette{bg: 0x18181B, line: 0x3F3F46, fg: 0xFAFAFA, sub: 0xA1A1AA, err: 0xF87171, btn: 0x27272A,
			btnHover: 0x3F3F46, btnFg: 0xFAFAFA, green: 0x16A34A, red: 0xDC2626, accent: 0x818CF8, focus: 0xFAFAFA}
	}
	// the dashboard's palette (PROTOCOL 34): its accent, and a faint tint of it on the pill and its buttons
	if a := themeAccent(0); a != 0 {
		p.accent, p.focus = a, a
		p.line, p.btn, p.btnHover = mix(p.line, a, 0.35), mix(p.btn, a, 0.10), mix(p.btnHover, a, 0.18)
	}
	return p
}

var avatarColors = []uint32{0x6366F1, 0x0EA5E9, 0x14B8A6, 0xF59E0B, 0xF43F5E, 0x8B5CF6, 0x10B981}

// colorRef converts 0xRRGGBB to a GDI COLORREF (0x00BBGGRR).
func colorRef(c uint32) uintptr { return uintptr(c&0xFF<<16 | c&0xFF00 | c>>16&0xFF) }

// ensureBuffer (re)creates the back buffer at w×h.
func ensureBuffer(w, h int32) bool { return cp.ensure(w, h) }

// fillRound blends an anti-aliased rounded rectangle into the call island's frame (pillCanvas.fillRound).
func fillRound(px []uint32, r rect, rad float64, c uint32, shape bool) {
	cp.fillRound(px, r, rad, c, shape)
}

// strokeArc blends an anti-aliased ring into the call island's frame (pillCanvas.strokeArc).
func strokeArc(px []uint32, cx, cy, rad, wd, a0, span float64, c uint32, alpha float64) {
	cp.pillCanvas.strokeArc(px, cx, cy, rad, wd, a0, span, c, alpha)
}

func drawText(dc uintptr, font uintptr, color uint32, s string, r rect, flags uintptr) {
	if s == "" {
		return
	}
	procSelectObject.Call(dc, font)
	procSetTextColor.Call(dc, colorRef(color))
	u := windows.StringToUTF16(s)
	procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&r)), flags)
}

func callTimer(since time.Time) string { return callDuration(time.Since(since)) }

func callDuration(d time.Duration) string {
	d = max(d, 0) / time.Second
	if d >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", d/3600, d/60%60, d%60)
	}
	return fmt.Sprintf("%02d:%02d", d/60, d%60)
}

var busyText = map[string]string{CallAnswerPhone: "Answering on %s…", CallDecline: "Declining…", CallHangup: "Hanging up…",
	CallDialPhone: "Calling on %s…", "call_back": "Calling…"}

type label struct {
	font  int
	color uint32
	text  string
	r     rect
	flags uintptr
}

// islandLayout places the pills at the current window size and collects their buttons.
func islandLayout() {
	s := func(v int32) int32 { return scaleDPI(v, cp.dpi) }
	cp.targets = cp.targets[:0]
	var tw, th int32 // target total size
	n := 0
	for i := range cp.cards {
		if cp.cards[i].hidden || n == islandMax {
			continue
		}
		_, ph := pillSize(&cp.cards[i])
		if n > 0 {
			th += s(islandGap)
		}
		th += s(ph)
		n++
	}
	tw = max(cp.toW, 1)
	th = max(th, 1)
	y := int32(0)
	n = 0
	for i := range cp.cards {
		c := &cp.cards[i]
		if c.hidden || n == islandMax {
			c.r = rect{}
			continue
		}
		pw, ph := pillSize(c)
		h := s(ph) * cp.curH / th // pills scale with the window while it morphs
		w := min(s(pw)*cp.curW/tw, cp.curW)
		if n > 0 {
			y += s(islandGap) * cp.curH / th
		}
		x := (cp.curW - w) / 2
		c.r = rect{x, y, x + w, y + h}
		y += h
		n++
		pillButtons(i)
	}
}

// pillButtons lays out pill i's buttons, right-aligned.
func pillButtons(i int) {
	c := &cp.cards[i]
	s := func(v int32) int32 { return scaleDPI(v, cp.dpi) }
	h := c.r.Bottom - c.r.Top
	pad := max(h/6, s(6))
	bh := h - 2*pad
	x := c.r.Right - pad - s(2)
	y := c.r.Top + pad
	add := func(act, lbl string, kind int) {
		w := bh
		if kind == btnGreen || kind == btnRed || kind == btnNeutral {
			w = textWidth(fBtn, lbl) + s(28)
		}
		if kind == btnClose {
			w = bh * 2 / 3
			cp.targets = append(cp.targets, popTarget{r: rect{x - w, y + (bh-w)/2, x, y + (bh+w)/2}, card: i, act: act, label: lbl, kind: kind})
			x -= w + s(6)
			return
		}
		cp.targets = append(cp.targets, popTarget{r: rect{x - w, y, x, y + bh}, card: i, act: act, label: lbl, kind: kind})
		x -= w + s(8)
	}
	switch c.kind {
	case kRinging:
		add("close", "", btnClose) // ChromeClose: hide, let it ring on
		add(CallAnswerPhone, "Answer on phone", btnGreen)
		add(CallDecline, "Decline", btnRed)
	case kOnPhone:
		add("close", "", btnClose)
		add(CallHangup, "", btnIconRed) // HangUp
	case kEnded:
		popup.Lock()
		host := popup.host != nil
		popup.Unlock()
		if host && c.Number != "" {
			add(CallText, "Text", btnNeutral)
			add("call_back", "Call back", btnNeutral)
		}
	case kDial:
		add("dial_cancel", "", btnClose)
		add(CallDialPhone, "Call", btnGreen)
		if c.dial != nil && len(c.dial.phones) > 1 { // the "from <phone>" line picks the phone
			tx := c.r.Left + h + s(4)
			cp.targets = append(cp.targets, popTarget{r: rect{tx, c.r.Top + h/2, min(x, tx+s(180)), c.r.Bottom - pad/2}, card: i,
				act: "next_phone", label: "", kind: btnLink})
		}
	}
}

// dialPhone is the phone a dial pill calls from.
func dialPhone(c *islCard) (IslandPhone, bool) {
	if c.dial == nil || len(c.dial.phones) == 0 {
		return IslandPhone{}, false
	}
	return c.dial.phones[c.dialPhone%len(c.dial.phones)], true
}

// subLine is a pill's second line and its colour.
func subLine(c *islCard, pal popupPalette) (string, uint32) {
	phone := CleanDisplay(c.Phone, 32)
	if c.busy != "" {
		if f := busyText[c.busy]; f != "" {
			if strings.Contains(f, "%s") {
				return fmt.Sprintf(f, phone), pal.sub
			}
			return f, pal.sub
		}
	}
	if c.err != "" {
		return c.err, pal.err
	}
	switch c.kind {
	case kRinging:
		return "Incoming call · " + phone, pal.sub
	case kOnPhone:
		if c.State == "answering" {
			return "Answering on " + phone + "…", pal.sub
		}
		return callTimer(c.Since) + " · on " + phone, pal.sub
	case kEnded:
		switch {
		case c.wasActive:
			return "Call ended · " + callDuration(c.talk), pal.sub
		case c.declined:
			return "Declined", pal.sub
		case c.Incoming:
			return "Missed call · " + phone, pal.sub
		}
		return "Call ended", pal.sub
	case kDial:
		if ph, ok := dialPhone(c); ok {
			more := ""
			if len(c.dial.phones) > 1 {
				more = "  ▾"
			}
			return "Call from " + CleanDisplay(ph.Name, 32) + more, pal.sub
		}
	}
	return "", pal.sub
}

// foldRinging: a call rings (the folded bar pulses).
func foldRinging() bool {
	return slices.ContainsFunc(cp.cards, func(c islCard) bool { return !c.hidden && c.kind == kRinging })
}

// islandRenderBar draws the folded island (or the first half of folding / the last half of unfolding): one
// capsule at the window's size, from the pill's background to green as foldAmt goes to 1. Folded, it pulses
// softly (opacity 0.55 ↔ 1 over 1.6 s) while a call rings.
func islandRenderBar(pal popupPalette) {
	cp.targets, cp.hover, cp.press = cp.targets[:0], -1, -1 // no buttons on the bar
	px := cp.begin()
	fillRound(px, rect{0, 0, cp.curW, cp.curH}, float64(cp.curH)/2, mix(pal.bg, pal.green, cp.foldAmt), true)
	cp.finish(px)
	cp.glow = 1
	if cp.view == foldBar && !cp.animating && cp.anim && foldRinging() {
		t := float64(time.Now().UnixMilli()%1600) / 1600
		cp.glow = 0.775 + 0.225*math.Cos(2*math.Pi*t)
	}
	islandPush()
}

// islandRender draws the frame at the current size and opacity and pushes it to the layered window. While it
// folds or unfolds the pills' content fades into the bar's colour, then the bar takes over (islandRenderBar).
func islandRender() {
	if cp.curW <= 0 || cp.curH <= 0 {
		return
	}
	ensureFonts()
	if !ensureBuffer(cp.curW, cp.curH) {
		return
	}
	pal := palette(cp.dark)
	if cp.foldAmt >= 0.5 {
		islandRenderBar(pal)
		return
	}
	cp.glow = 1
	islandLayout()
	s := func(v int32) int32 { return scaleDPI(v, cp.dpi) }
	px := cp.begin()
	var labels []label
	now := time.Now()
	for i := range cp.cards {
		c := &cp.cards[i]
		if c.hidden || c.r.Right <= c.r.Left {
			continue
		}
		r := c.r
		h := r.Bottom - r.Top
		rad := float64(h) / 2
		fillRound(px, r, rad, pal.line, true) // hairline border
		fillRound(px, rect{r.Left + 1, r.Top + 1, r.Right - 1, r.Bottom - 1}, rad-1, pal.bg, false)

		// avatar
		pad := max(h/6, s(6))
		size := h - 2*pad
		av := rect{r.Left + pad, r.Top + pad, r.Left + pad + size, r.Top + pad + size}
		acx, acy := float64(av.Left+av.Right)/2, float64(av.Top+av.Bottom)/2
		caller := CleanDisplay(c.Caller, 48)
		hue := 0
		for _, ch := range caller {
			hue = hue*31 + int(ch)
		}
		col := avatarColors[(hue%len(avatarColors)+len(avatarColors))%len(avatarColors)]
		if c.kind == kEnded {
			col = mix(col, pal.bg, 0.45)
		}
		phase := float64(now.UnixMilli()%1200) / 1200
		if c.kind == kRinging && cp.anim && c.busy == "" { // glow pulse
			strokeArc(px, acx, acy, float64(size)/2+float64(s(1))+phase*float64(s(5)), float64(s(2)), 0, 7, col, 1-phase)
		}
		fillRound(px, av, float64(size)/2, col, false)
		initial, font := "", fGlyph // Phone glyph for numbers and the dial pill
		if c.kind != kDial {
			for _, ch := range caller {
				if unicode.IsLetter(ch) {
					initial, font = string(unicode.ToUpper(ch)), fAvatar
				}
				break
			}
		}
		labels = append(labels, label{font, 0xFFFFFF, initial, av, dtText | dtCenter})

		// text
		tx := av.Right + s(10)
		right := r.Right - pad
		for _, t := range cp.targets {
			if t.card == i && t.kind != btnLink {
				right = min(right, t.r.Left-s(8))
			}
		}
		name := orUnknown(caller)
		if c.kind == kDial {
			name = CleanDisplay(c.Number, 40)
		}
		sub, subColor := subLine(c, pal)
		mid := r.Top + h/2
		labels = append(labels, label{fName, pal.fg, name, rect{tx, mid - s(19), right, mid + s(1)}, dtText})
		labels = append(labels, label{fSub, subColor, sub, rect{tx, mid, right, mid + s(17)}, dtText})
	}
	for ti, t := range cp.targets {
		c := cp.cards[t.card]
		hot := ti == cp.hover
		busy := c.busy != "" && t.kind != btnClose
		bg, fg := pal.btn, pal.btnFg
		font := fBtn
		switch t.kind {
		case btnGreen:
			bg, fg = pal.green, 0xFFFFFF
		case btnRed:
			bg, fg = pal.red, 0xFFFFFF
		case btnIconRed:
			bg, fg, font = pal.red, 0xFFFFFF, fIcon
		case btnClose:
			bg, fg, font = pal.bg, pal.sub, fSmall
			if hot {
				bg, fg = pal.btn, pal.fg
			}
		case btnLink:
			if ti == cp.focus {
				strokeFocus(px, t.r, float64(s(4)), pal.focus)
			}
			continue
		}
		if hot && !busy && t.kind != btnClose {
			if t.kind == btnNeutral {
				bg = pal.btnHover
			} else {
				bg = mix(bg, 0xFFFFFF, 0.12)
			}
		}
		if busy {
			bg, fg = mix(bg, pal.bg, 0.55), mix(fg, pal.bg, 0.45)
		}
		rad := float64(t.r.Bottom-t.r.Top) / 2
		fillRound(px, t.r, rad, bg, false)
		if ti == cp.focus {
			strokeFocus(px, t.r, rad, pal.focus)
		}
		labels = append(labels, label{font, fg, t.label, t.r, dtText | dtCenter})
	}
	procSetBkMode.Call(cp.mem, 1) // TRANSPARENT
	old, _, _ := procSelectObject.Call(cp.mem, cp.fonts[fName])
	for _, l := range labels {
		drawText(cp.mem, cp.fonts[l.font], l.color, l.text, l.r, l.flags)
	}
	procSelectObject.Call(cp.mem, old)
	if cp.foldAmt > 0 { // half-way into the bar: the content has faded into its colour
		procGdiFlush.Call()
		bar, k := mix(pal.bg, pal.green, cp.foldAmt), cp.foldAmt*2
		for i, a := range cp.mask {
			if a != 0 {
				px[i] = mix(px[i]&0xFFFFFF, bar, k)
			}
		}
	}
	// GDI leaves alpha 0: the pill coverage is the alpha; the layered window wants premultiplied BGRA.
	cp.finish(px)
	islandPush()
}

// strokeFocus draws the keyboard focus ring around r.
func strokeFocus(px []uint32, r rect, rad float64, c uint32) {
	cp.pillCanvas.strokeFocus(px, r, rad, float64(scaleDPI(2, cp.dpi)), c)
}

// islandPush puts the frame on screen, top-centre of the primary work area (the bar barMargin from its top, the
// pills islandMargin).
func islandPush() {
	work, _ := primaryWork()
	x := work.Left + (work.Right-work.Left-cp.curW)/2
	mg := float64(scaleDPI(islandMargin, cp.dpi)) + float64(scaleDPI(barMargin, cp.dpi)-scaleDPI(islandMargin, cp.dpi))*cp.foldAmt
	y := work.Top + int32(math.Round(mg))
	if !cp.destroyAt && cp.fromA < 1 && cp.anim { // slide in a little while fading in
		y -= int32(float64(scaleDPI(8, cp.dpi)) * (1 - cp.alpha))
	}
	cp.x, cp.y = x, y
	if cp.view == foldGone && !cp.animating { // folded under a full-screen app: no bar
		callIslandAt(rect{}, false)
		if cp.shown {
			cp.shown = false
			procShowWindow.Call(cp.hwnd, swHide)
		}
		return
	}
	// the media island makes way for where the call island is going, not for each frame on the way: a growing or
	// folding island would otherwise flip the overlap test frame by frame and make the media island blink
	tx := work.Left + (work.Right-work.Left-cp.toW)/2
	tmg := float64(scaleDPI(islandMargin, cp.dpi)) + float64(scaleDPI(barMargin, cp.dpi)-scaleDPI(islandMargin, cp.dpi))*cp.toFold
	ty := work.Top + int32(math.Round(tmg))
	callIslandAt(rect{tx, ty, tx + cp.toW, ty + cp.toH}, !cp.destroyAt && (cp.toA > 0 || cp.animating))
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	pt, src := point{x, y}, point{}
	sz := islSize{cp.curW, cp.curH}
	blend := [4]byte{0, 0, byte(min(max(cp.alpha*cp.glow, 0), 1)*255 + 0.5), 1} // AC_SRC_OVER, SourceConstantAlpha, AC_SRC_ALPHA
	islUpdateLayeredWindow.Call(cp.hwnd, screen, uintptr(unsafe.Pointer(&pt)), uintptr(unsafe.Pointer(&sz)), cp.mem,
		uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	if !cp.shown {
		cp.shown = true
		procShowWindow.Call(cp.hwnd, swShowNoActivate)
		procSetWindowPos.Call(cp.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

func popupHit(x, y int32) int {
	for i, t := range cp.targets {
		if inRect(t.r, x, y) {
			return i
		}
	}
	return -1
}

// popupClick runs a button: × hides its pill, a few act locally, the others run the agent's action on their own
// goroutine (the pill shows it as pending until it returns, and its error if it fails).
func popupClick(t popTarget) {
	if t.card >= len(cp.cards) {
		return
	}
	c := &cp.cards[t.card]
	switch t.act {
	case "close":
		hidePill(t.card)
		islandMorph()
		return
	case "dial_cancel":
		c.hidden = true
		popup.Lock()
		if popup.dial == c.dial {
			popup.dial = nil
		}
		popup.Unlock()
		islandMorph()
		return
	case "next_phone":
		c.dialPhone++
		c.err = ""
		islandMorph()
		return
	}
	if c.busy != "" {
		log.Printf("call island: %s ignored: %s still running", t.act, c.busy)
		return
	}
	popup.Lock()
	host, legacy := popup.host, popup.legacy
	popup.Unlock()
	id, act, number := c.PhoneID, t.act, c.Number
	if c.kind == kDial {
		ph, ok := dialPhone(c)
		if !ok {
			return
		}
		id = ph.ID
	}
	if act == "call_back" {
		act = CallDialPhone
	}
	var f func() error
	switch {
	case host != nil && host.Act != nil:
		f = func() error { return host.Act(id, act, number) }
	case legacy != nil:
		f = func() error { return legacy(id, act) }
	default:
		log.Printf("call island: %s ignored: no agent to run it", t.act)
		return
	}
	if isCallAct(t.act) { // calls only (never the number): the press is in the log even if the agent never answers
		log.Printf("call island: %s pressed (%s)", act, c.Phone)
	}
	c.busy = t.act
	c.err = ""
	islandFrame()
	key, done := c.key, t.act
	go func() {
		d := popDone{key: key, act: done}
		if err := f(); err != nil {
			d.err = CleanDisplay(err.Error(), 120)
		}
		popup.Lock()
		popup.done = append(popup.done, d)
		if popup.hwnd != 0 {
			procPostMessageW.Call(popup.hwnd, wmPopupDone, 0, 0)
		}
		popup.Unlock()
	}()
}

// isCallAct: act is one of the call buttons the agent runs (answer, decline, hang up).
func isCallAct(act string) bool {
	switch act {
	case CallAnswerPhone, CallDecline, CallHangup:
		return true
	}
	return false
}

// mainTarget is the button Enter presses without a focused one: the green one, else none.
func mainTarget() int {
	return slices.IndexFunc(cp.targets, func(t popTarget) bool { return t.kind == btnGreen })
}

func popupProc(hwnd, msg, wp, lp uintptr) uintptr {
	if hwnd != cp.hwnd && msg != wmDestroy {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	x, y := int32(int16(lp&0xFFFF)), int32(int16(lp>>16&0xFFFF))
	switch msg {
	case wmPaint: // a layered window is drawn by UpdateLayeredWindow; just validate
		var ps paintStruct
		procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate: // buttons work without taking the focus; the body takes it (keyboard) — not the bar
		var pt point
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		if cp.view != foldOpen || cp.foldAmt > 0 || popupHit(pt.X-cp.x, pt.Y-cp.y) >= 0 {
			return maNoActivate
		}
		return maActivate
	case wmActivate: // the keyboard is in the island (Tab / Enter / Esc): it doesn't fold meanwhile
		cp.active = wp&0xFFFF != 0
		foldSync()
	case wmMouseMove:
		if !cp.tracking {
			tme := trackMouseEvent{Flags: tmeLeave, Track: hwnd}
			tme.Size = uint32(unsafe.Sizeof(tme))
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			cp.tracking = true
		}
		if !cp.fold.hover {
			foldPointer() // the mouse on the bar unfolds it; on the pills it keeps them open
		}
		if h := popupHit(x, y); h != cp.hover {
			cp.hover = h
			islandFrame()
		}
		return 0
	case wmMouseLeave:
		cp.tracking = false
		foldPointer()
		if cp.hover >= 0 {
			cp.hover = -1
			islandFrame()
		}
		return 0
	case wmSetCursor:
		if lp&0xFFFF == htClient && cp.hover >= 0 {
			hand, _, _ := procLoadCursorW.Call(0, 32649) // IDC_HAND
			procSetCursor.Call(hand)
			return 1
		}
	case wmLButtonDown:
		cp.press = popupHit(x, y)
		return 0
	case wmLButtonUp:
		h := popupHit(x, y)
		if h >= 0 && h == cp.press {
			cp.press = -1
			popupClick(cp.targets[h])
		} else if cp.press >= 0 && cp.press < len(cp.targets) && isCallAct(cp.targets[cp.press].act) {
			// pressed on a call button but let go elsewhere (or the buttons moved under the mouse): nothing ran
			log.Printf("call island: %s not run: the button came up off it", cp.targets[cp.press].act)
		}
		cp.press = -1
		return 0
	case wmKeyDown:
		switch wp {
		case vkEscape:
			for i := range cp.cards {
				hidePill(i)
			}
			popup.Lock()
			popup.dial = nil
			popup.Unlock()
			cp.focus = -1
			islandMorph()
		case uintptr(vkTab):
			if n := len(cp.targets); n > 0 {
				back, _, _ := islGetKeyState.Call(vkShiftKey)
				if int16(back) < 0 {
					cp.focus = (max(cp.focus, 0) - 1 + n) % n
				} else {
					cp.focus = (cp.focus + 1) % n
				}
				islandFrame()
			}
		case uintptr(vkReturn), vkSpace:
			i := cp.focus
			if i < 0 || i >= len(cp.targets) {
				i = mainTarget()
			}
			if i >= 0 {
				popupClick(cp.targets[i])
			}
		}
		return 0
	case wmTimer:
		if wp == idFold {
			foldTick()
			return 0
		}
		if cp.animating { // the backstop (islandFrame): only when the display's frames stopped
			if frameOverdue(time.Now(), cp.frameAt) {
				callSync.handled() // a frame message that will never arrive blocks every later one
				islandFrame()
			}
			return 0
		}
		if slices.ContainsFunc(cp.cards, func(c islCard) bool { return c.kind == kEnded }) {
			popupRefresh() // ended pills expire
			return 0
		}
		islandFrame()
		return 0
	case wmPopupUpdate, wmPopupDone:
		popupRefresh()
		return 0
	case wmCallFrame:
		callSync.handled()
		if cp.animating {
			islandFrame()
		}
		return 0
	case wmDpiChanged:
		cp.dpi = uint32(wp & 0xFFFF)
		islandMorph()
		return 0
	case wmSettingChange, wmDisplayChange: // theme, animations, work area (taskbar moved) or resolution
		cp.dark, cp.anim = !lightTheme(), animationsOn()
		islandMorph()
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		callSync.halt()
		callSync.handled() // a frame message still queued for this window is never handled
		if cp.timerMs != 0 {
			procKillTimer.Call(hwnd, idTick)
			cp.timerMs = 0
		}
		if cp.foldMs != 0 {
			procKillTimer.Call(hwnd, idFold)
			cp.foldMs = 0
		}
		callIslandAt(rect{}, false)
		popup.Lock()
		if popup.hwnd == hwnd {
			popup.hwnd, popup.closing = 0, true
		}
		popup.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// callIslandPrefsChanged: the island settings changed (fold after, edge reveal): the window re-reads them.
func callIslandPrefsChanged() {
	popup.Lock()
	if popup.hwnd != 0 && !popup.closing {
		procPostMessageW.Call(popup.hwnd, wmPopupUpdate, 0, 0)
	}
	popup.Unlock()
}
