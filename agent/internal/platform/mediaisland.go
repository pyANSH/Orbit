// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"image"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/model"
)

// The media island (docs/SYNC.md 2): a second native pill, like the call island, that shows what is playing on
// any of the user's devices. The agent (server/media_island.go) picks the source and the settings; this file
// holds the pure logic — the expanded / compact / hidden timers, where the pill goes on which monitor, snapping
// and the call island's priority — so it is tested on every OS. mediaisland_windows.go draws it; mediaisland_other.go
// has no-op stubs.
//
//	SetMediaIslandHost(h *MediaIslandHost)              // the agent: controls, snooze, position (once)
//	ShowMediaIsland(item *MediaIslandItem, pos *IslandPos) // what to show (nil = hide now) and where
//	CloseMediaIsland()                                  // the app quits

// MediaIslandItem is what the island shows: one device's now playing.
type MediaIslandItem struct {
	DeviceID   string
	Device     string // its name ("this PC" for this PC)
	App        string
	Title      string
	Artist     string
	Album      string
	Playing    bool
	PositionMs int64 // as of At; extrapolated while Playing
	DurationMs int64 // 0 = unknown (no progress bar)
	At         time.Time
	CanPrev    bool
	CanNext    bool
	CanSeek    bool
	CanShuffle bool
	Shuffle    bool
	CanRepeat  bool
	RepeatMode int    // 0 off, 1 one track, 2 whole queue
	Art        string // data:image/jpeg|png;base64,… (the cover, or model.Media.Art until it is there); "" = none
	Start      int64  // changes on every play-start or new track: the island expands for a few seconds
	Handoff    string // right-click menu item that moves the sound ("Play on this PC", "Play on Pixel"); "" = none (PROTOCOL 29.3)
	Local      bool   // this PC's own players (a pending press waits pressQuietLocal for them, else pressQuietRemote)
}

// IslandPos is where the user dropped the island: a monitor's device name and the pill centre as a fraction of
// that monitor's work area (config.IslandPos).
type IslandPos struct {
	Monitor string
	X, Y    float64
}

// MediaIslandHost is the agent's side of the media island. Every callback runs on its own goroutine.
type MediaIslandHost struct {
	Control func(deviceID, action string) error // model.MediaPrevious / MediaNext, and MediaPlay / MediaPause (Mac) or MediaPlayPause (Windows)
	// The Shelf passes the item it displayed on mouse-down. A drag or click must not affect a different track.
	ControlFor    func(item MediaIslandItem, action string) error
	Seek          func(item MediaIslandItem, positionMs int64) error
	ToggleShuffle func(item MediaIslandItem) error
	ToggleRepeat  func(item MediaIslandItem) error
	Open          func(deviceID string)               // the title was clicked: that device in the dashboard
	Snooze        func(until time.Time)               // menu: Snooze 1 h / until tomorrow
	HideFor       func(deviceID string)               // menu: Don't show for <device>
	Hide          func()                              // menu: Hide (until the next play-start)
	Settings      func()                              // All settings… (the dashboard)
	SavePos       func(p IslandPos)                   // the pill was dropped here
	Prefs         func(p IslandPrefs)                 // the island's own settings changed one (On is ignored)
	Off           func()                              // settings: Turn off (island.media off)
	Shortcut      func(id string) error               // a shortcut on the island was clicked (runs it; blocks while it runs)
	Listen        func(act string)                    // the Listen and Record group (islandlisten.go): a Listen* act
	ListenFor     func(seen IslandListen, act string) // act on the session shown in the Shelf
	ListenSetup   func(act string)                    // open the relevant voice setup in Settings
	Card          func(cardID, buttonID string)       // a card's button was clicked; buttonID "" = the card was dismissed (×)
	CardFor       func(seen IslandCard, act string)   // Shelf: bind a recording action to the displayed card
	Handoff       func(deviceID string)               // menu: the item's Handoff (Play on this PC / Play on <phone>)
	// SetSound changes one PC's audio route in the Mac Shelf.
	SetSound func(deviceID string, on bool) error
	// SendFiles: files were dropped on a device's circle (Windows, islanddrop_windows.go): send them there (absolute
	// paths; the agent shows how it went as a card).
	SendFiles func(deviceID string, paths []string)
}

// Player modes local to the Shelf, never sent as media_control messages to peers.
const (
	IslandShuffle = "shuffle"
	IslandRepeat  = "repeat"
)

// IslandPrefs are the island settings both islands follow (config.Island, docs/SYNC.md 2a).
type IslandPrefs struct {
	On            bool          // island.media on and not snoozed: the media island exists at all
	HideAfter     time.Duration // a new song shows this long, then tucks into the bar; 0 = keep showing
	CallHideAfter time.Duration // the call island folds into a bar this long after a change; 0 = never
	Bar           bool          // the small bar while tucked away
	Reveal        bool          // resting the mouse at the screen edge opens the island
	PopUp         bool          // a new song opens it by itself (cards always do)
	Shortcuts     bool          // Home's shortcuts as a row on the island (SetIslandShortcuts)
	Meeting       bool          // a meeting is on (PROTOCOL 25.1): the call island folds after meetingFold at most
	Opening       string        // how it grows open and folds (island.opening: Openings; "" = swell), on both
	Side          string        // where on the top edge the Mac's island sits (island.side: Sides; "" = centre); Windows ignores it
	Width         string        // how wide the open island is (island.width: IslandWidths; "" = normal)
	InShare       bool          // both islands show in screen shares, recordings and screenshots (island.inShare; off = hidden)
	Mini          bool          // the timer pill: a small pill stays while a timer runs or focus is on (island.timerPill, SYNC 2d)
	Batteries     bool          // the battery ring (island.batteryRing): one ring per device's battery on the island's right
	FloatSc       bool          // the shortcuts float in their own pill left of the open island (island.floatShortcuts)
	FloatSt       bool          // what is on floats in a status pill right of the island (island.floatStatus; islandstatus.go)
	Listen        bool          // Listen / Record right of the shortcuts, with them on or off (island.listenButtons)
	SendBlocked   string        // Mac Shelf only: reason sending is unavailable, independent of the Devices list
	// Look is the island's look on both platforms (islanddesign.go; docs/SYNC.md 2f): its shape at rest, the
	// player's layout, the shortcuts' style, background, outline, corners and accent.
	Look IslandLook
	// ShowTime: the tucked-away bar shows the time (island.showTime), in every look; off, it is just the bar.
	ShowTime bool
	// ShowDate: with ShowTime, the date shows before the time (island.showDate), short and in the user's words.
	ShowDate bool
}

// DefaultIslandPrefs are config.Island's defaults (used until the agent sets them).
var DefaultIslandPrefs = IslandPrefs{On: true, HideAfter: 10 * time.Second, Bar: true, Reveal: true, PopUp: true, Shortcuts: true,
	Opening: DefaultOpening, Side: DefaultSide, Width: DefaultIslandWidth, Mini: true, Batteries: true, FloatSc: true,
	FloatSt: true, Listen: true, Look: DefaultIslandLook}

// Island layouts (island.layout, docs/SYNC.md 2e): how the Windows island was built before 5.0 — minimal, compact
// or classic. 5.0 reads a stored one as the nearest look (IslandLookOfDesign) and still writes it, for an older
// Orbit (LegacyLayoutOf).
var IslandLayouts = []string{LayoutMinimal, LayoutCompact, LayoutClassic}

const (
	LayoutMinimal       = "minimal"
	LayoutCompact       = "compact"
	LayoutClassic       = "classic"
	DefaultIslandLayout = LayoutMinimal
)

// IslandWidths are how wide the open island can be (island.width), in the order the settings show them; their
// logical widths are islandWidthPx's. DefaultIslandWidth is the one a missing or unknown name means.
var IslandWidths = []string{"normal", "wide", "wider"}

const DefaultIslandWidth = "normal"

// islandWidthPx is the open island's width (logical px / points) for an island.width name.
func islandWidthPx(name string) int32 {
	switch name {
	case "wide":
		return 500
	case "wider":
		return 580
	}
	return 420
}

// fitButtons are the widths of a card's buttons laid out in a row avail wide, gap apart: as wanted when they fit,
// else the widest shrink first (to one shared width) so the row never runs past avail. Short ones ("Open") keep
// their width; none goes under minW unless even that can't fit, when they share avail equally.
func fitButtons(want []int32, avail, gap, minW int32) []int32 {
	out := slices.Clone(want)
	n := int32(len(want))
	if n == 0 {
		return out
	}
	room := avail - gap*(n-1)
	total := int32(0)
	for _, w := range want {
		total += w
	}
	if total <= room {
		return out
	}
	if room/n <= minW { // too tight to keep any wider than the rest
		for i := range out {
			out[i] = max(room/n, 0)
		}
		return out
	}
	// water-fill: the largest cap c with sum(min(want, c)) <= room
	sorted := slices.Clone(want)
	slices.Sort(sorted)
	c, left := int32(0), room
	for i, w := range sorted {
		rest := n - int32(i)
		if w*rest > left {
			c = left / rest
			break
		}
		left -= w
		c = w
	}
	c = max(c, minW)
	for i := range out {
		out[i] = min(out[i], c)
	}
	return out
}

// fitLabel is text cut with "…" to fit maxW as measure measures it (unchanged when it fits; "" when not even "…" fits).
func fitLabel(text string, maxW int32, measure func(string) int32) string {
	if measure(text) <= maxW {
		return text
	}
	r := []rune(text)
	lo, hi := 0, len(r) // the longest prefix that fits with "…"
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measure(strings.TrimRight(string(r[:mid]), " ")+"…") <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 && measure("…") > maxW {
		return ""
	}
	return strings.TrimRight(string(r[:lo]), " ") + "…"
}

var islandPrefs struct {
	sync.Mutex
	p   IslandPrefs
	set bool
}

// SetIslandPrefs gives both islands their settings. Cheap when nothing changed (the agent calls it every few
// seconds).
func SetIslandPrefs(p IslandPrefs) {
	islandPrefs.Lock()
	same := islandPrefs.set && islandPrefs.p == p
	islandPrefs.p, islandPrefs.set = p, true
	islandPrefs.Unlock()
	if !same {
		islandPrefsChanged()
	}
}

// IslandShortcut is one of the dashboard's Home shortcuts on the island (docs/SYNC.md 2b).
type IslandShortcut struct {
	ID, Label, Icon, Sub string // Icon: a dashboard icon name (lucide-style: lock, bell, monitor, app_window …)
	Hold                 bool   // destructive: a second click confirms
}

var islandShortcuts struct {
	sync.Mutex
	list []IslandShortcut
}

// SetIslandShortcuts gives the islands Home's shortcuts, in order. Cheap when nothing changed.
func SetIslandShortcuts(list []IslandShortcut) {
	islandShortcuts.Lock()
	same := slices.Equal(islandShortcuts.list, list)
	islandShortcuts.list = slices.Clone(list)
	islandShortcuts.Unlock()
	if !same {
		islandPrefsChanged()
	}
}

// IslandCard is a short-lived card on the island (docs/SYNC.md 2c): a one-time code, a meeting about to start, a
// timer, an alert, a finished job. It opens the island (like a new song) and folds back to the bar after the
// island's hide time (a Sticky one after islandStickyPeek) and waits there; Until removes it by itself.
type IslandCard struct {
	// Visible is an optional receipt for a scheduled invitation. The Mac
	// sets it after presenting the card, never just for joining the queue.
	Visible *atomic.Bool `json:"-"`
	ID      string       // stable: sending it again updates it
	Kind    string       // otp | meeting | timer | alert | job | info
	Icon    string       // a dashboard icon name (as shortcuts)
	Title   string
	Text    string
	Accent  string         // "" | live | warn | bad
	Until   time.Time      // gone after this (zero = until replaced or dismissed)
	Ends    time.Time      // counts down to this (mm:ss at the card's right; a timer, a meeting's start)
	Buttons []IslandButton // at most 4, left to right
	Sticky  bool           // matters more: shows by itself for islandStickyPeek, not just the island's hide time
	Secret  bool           // Text is hidden until the mouse is on the card (one-time codes)
	// Progress draws a bar under the text, filled to Progress (0..1); 0 = no bar (an order on its way: placed,
	// picked up, arriving…).
	Progress float64
	// Style is how a card with Progress shows it: "" a thin bar, "steps" one segment per step (Steps, Step the
	// current one), "wide" a wider island with the steps named under a dotted track and Note under the countdown.
	Style string
	Steps []string // the steps' names, in order (at most 6)
	Step  int      // the current step (index into Steps)
	Note  string   // a short extra line at the right of a wide card ("ETA 8:42 PM"), or an answer card's title row
	// Tail: the text is still coming (an answer card, streaming): its newest lines show rather than its first.
	Tail bool
	// Quiet: controls, not news (pause or stop a meeting, voice commands): it never opens the island, waits on it
	// or tints its bar; it shows only when the island is opened, after the other cards. A click on it never takes
	// it away (its handler updates it).
	Quiet bool
	// Pin: a click on an answer card's text (Windows) is its button "pin" (Claude's answer stays until it's closed).
	// Fixed for a card's ID, so cardsEqual needn't compare it.
	Pin bool
	// Thumb is a small picture in place of the icon (a data: URI, JPEG or PNG at most 64 KB; the window a recorded
	// meeting's screenshots are of). "" = the icon.
	Thumb string
	// Shared: it shows even while the island is plain because the screen is shared (islandplain.go).
	Shared bool
	// Recording cards reuse their IDs across meetings. Keep the original session identity local.
	MeetingSince time.Time `json:"-"`
}

// Card styles (IslandCard.Style).
const (
	CardStyleBar   = ""
	CardStyleSteps = "steps"
	CardStyleWide  = "wide"
	// CardStyleVoice is a voice command's live transcript (Windows): while the card is there the island is a small
	// pill — a mic in the accent's colour (it breathes while Accent is "live") and the words at its right, as wide as
	// they need — in front of everything else. No title, buttons or progress. The Mac shows it as an ordinary card.
	CardStyleVoice = "voice"
	// CardStyleAnswer is Claude's answer to a question asked by voice (PROTOCOL 49.7; Windows): a wider island with a
	// small icon, the title, Note at the title's right ("Listening…") and the text wrapped on up to answerLines lines
	// — the newest of them while Tail, else the first with an ellipsis. It stays open while it is the first card,
	// even over full screen (the user asked for it); the server takes it away. The Mac shows it as an ordinary card.
	CardStyleAnswer = "answer"
)

// cardAnswer: the card is an answer (CardStyleAnswer).
func cardAnswer(c IslandCard) bool { return c.Style == CardStyleAnswer }

// cardsAnswer: the island's first card is an answer.
func cardsAnswer(cards []IslandCard) bool { return len(cards) > 0 && cardAnswer(cards[0]) }

const (
	answerLines = 6    // an answer card shows at most this many lines
	answerKeep  = 2000 // runes of an answer considered for them
)

// cardBtnLabel is a card button's label as shown: whole up to cardBtnRunes, so an answer can be read on the button.
func cardBtnLabel(b IslandButton) string { return CleanDisplay(b.Label, cardBtnRunes) }

// cardBtnRunes is the most of a button's label shown (a row of its own holds about this many).
const cardBtnRunes = 60

// flowButtons lays a card's buttons out left to right in rows avail wide, gap apart, each as wide as it wants
// (one wider than a row takes the row): each button's x (from the row's left), width and row, and the rows used.
// Nothing shrinks, so every label stays readable; a long answer takes a row of its own.
func flowButtons(want []int32, avail, gap int32) (xs, ws []int32, row []int, rows int) {
	xs, ws, row = make([]int32, len(want)), make([]int32, len(want)), make([]int, len(want))
	x := int32(0)
	for i, w := range want {
		w = min(w, max(avail, 0))
		if x > 0 && x+w > avail {
			rows++
			x = 0
		}
		xs[i], ws[i], row[i] = x, w, rows
		x += w + gap
	}
	if len(want) > 0 {
		rows++
	}
	return xs, ws, row, rows
}

// answerText is an answer card's text on one line (paragraphs run on).
func answerText(c IslandCard) string { return CleanDisplay(c.Text, answerKeep) }

// wrapText breaks text into lines at most maxW wide (measure: a string's width), at spaces; a word wider than a
// line is broken where it must be.
func wrapText(text string, maxW int32, measure func(string) int32) []string {
	var lines []string
	cur := ""
	for _, w := range strings.Fields(text) {
		try := w
		if cur != "" {
			try = cur + " " + w
		}
		if measure(try) <= maxW {
			cur = try
			continue
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		cur = w
		for measure(cur) > maxW { // one word wider than a line
			r := []rune(cur)
			n := len(r) - 1
			for n > 1 && measure(string(r[:n])) > maxW {
				n--
			}
			lines = append(lines, string(r[:n]))
			cur = string(r[n:])
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// answerShown are the lines an answer card shows: all when they fit in n, else the newest n while the text is
// still coming (tail), else the first n, the last ending in an ellipsis (shortened to fit maxW with it).
func answerShown(lines []string, n int, tail bool, maxW int32, measure func(string) int32) []string {
	if len(lines) <= n {
		return lines
	}
	if tail {
		return lines[len(lines)-n:]
	}
	out := slices.Clone(lines[:n])
	last := out[n-1] + "…"
	for f := strings.Fields(out[n-1]); measure(last) > maxW && len(f) > 1; {
		f = f[:len(f)-1]
		last = strings.Join(f, " ") + "…"
	}
	out[n-1] = last
	return out
}

// cardVoice: the card is a voice command's transcript (CardStyleVoice).
func cardVoice(c IslandCard) bool { return c.Style == CardStyleVoice }

// splitVoice takes the first voice card out of cards: it shows on its own (phaseVoice), the others wait behind it
// untouched, so the island goes back to just what it showed once the voice card is gone.
func splitVoice(cards []IslandCard) (voice IslandCard, ok bool, rest []IslandCard) {
	i := slices.IndexFunc(cards, cardVoice)
	if i < 0 {
		return IslandCard{}, false, cards
	}
	rest = make([]IslandCard, 0, len(cards)-1)
	for j, c := range cards {
		if j != i && !cardVoice(c) {
			rest = append(rest, c)
		}
	}
	return cards[i], true, rest
}

// cardsUntil is the earliest Until among cards (zero = none): the island wakes then to drop the card.
func cardsUntil(cards []IslandCard) time.Time {
	var at time.Time
	for _, c := range cards {
		if !c.Until.IsZero() && (at.IsZero() || c.Until.Before(at)) {
			at = c.Until
		}
	}
	return at
}

const (
	voiceListening = "Listening…" // a voice card without words yet
	voiceKeep      = 160          // runes of a transcript kept (its end: the newest words)
)

// voiceText is what a voice card says: its words (the newest voiceKeep runes of them), or voiceListening.
func voiceText(c IslandCard) string {
	t := CleanDisplay(c.Text, 0)
	if r := []rune(t); len(r) > voiceKeep {
		t = string(r[len(r)-voiceKeep:])
	}
	if t == "" {
		return voiceListening
	}
	return t
}

// voicePillW is the voice pill's width (device px) for text textW wide with chrome px of icon and padding around
// it: as wide as the words need, between minW and maxW.
func voicePillW(textW, chrome, minW, maxW int32) int32 {
	return min(max(textW+chrome, minW), max(maxW, minW))
}

// voiceTextX is where a voice card's text starts in its box [l, r): at l when it fits, else so that its end sits at
// r (the newest words stay in view; the start runs under the fade at l). over: it doesn't fit.
func voiceTextX(l, r, textW int32) (x int32, over bool) {
	if textW <= r-l {
		return l, false
	}
	return r - textW, true
}

// voiceFade is how much of the text shows at x when it runs past the box's left l (over): none left of l, rising
// over fade px, all of it after. A text that fits shows all of it.
func voiceFade(x, l, fade int32, over bool) float64 {
	switch {
	case !over || x >= l+fade:
		return 1
	case x < l:
		return 0
	}
	t := float64(x-l) / float64(max(fade, 1))
	return t * t * (3 - 2*t)
}

// Springs that keep their speed when their target moves (the voice pill follows its words several times a
// second): each axis is critically damped from where it was, as fast as it was going, towards the new target.
const voiceOmega = 21.0 // rad/s: settles (within 1%) in about 0.3 s

// springAxis is one axis (the width or the height) of the voice pill's spring: off px from its target and going v
// px/s at at.
type springAxis struct {
	off, v float64
	at     time.Time
}

// springFrom starts an axis at pos px going v px/s at now towards target: what retargeting does, so the motion
// carries on without a jolt when the target moves.
func springFrom(now time.Time, pos, v, target float64) springAxis {
	return springAxis{off: pos - target, v: v, at: now}
}

// state is the axis' offset from its target and its speed at now.
func (s springAxis) state(now time.Time) (off, v float64) {
	return critSpring(s.off, s.v, voiceOmega, max(now.Sub(s.at).Seconds(), 0))
}

// settled: within half a pixel of its target and nearly still at now.
func (s springAxis) settled(now time.Time) bool {
	off, v := s.state(now)
	return math.Abs(off) < 0.5 && math.Abs(v) < 20
}

// critSpring is a critically damped spring's offset from its target and its speed, t s after it was x0 off the
// target going v0 (px, px/s).
func critSpring(x0, v0, omega, t float64) (x, v float64) {
	e := math.Exp(-omega * t)
	b := v0 + omega*x0
	return (x0 + b*t) * e, (v0 - omega*b*t) * e
}

// cardWide: the card opens the island wide (a wide card with its steps).
func cardWide(c IslandCard) bool {
	return c.Style == CardStyleWide && len(c.Steps) > 1 && len(c.Steps) <= 6
}

// cardsWide: the island's first card is a wide one (the open island is wider).
func cardsWide(cards []IslandCard) bool { return len(cards) > 0 && cardWide(cards[0]) }

// cardSteps: the card draws segments (steps style with 2..6 steps); its current step, clamped.
func cardSteps(c IslandCard) (int, bool) {
	if c.Style != CardStyleSteps && c.Style != CardStyleWide || len(c.Steps) < 2 || len(c.Steps) > 6 {
		return 0, false
	}
	return min(max(c.Step, 0), len(c.Steps)-1), true
}

// IslandButton is one button on a card.
type IslandButton struct {
	ID, Label string
	Primary   bool
}

var islandCards struct {
	sync.Mutex
	list []IslandCard
}

// SetIslandCards gives the islands their cards, most important first (the island shows the first; the rest wait).
func SetIslandCards(list []IslandCard) {
	list = slices.Clone(list)
	// quiet ones last
	slices.SortStableFunc(list, func(a, b IslandCard) int { return cmpQuiet(a.Quiet, b.Quiet) })
	for i := range list { // Until and Ends are times of day: see wallClock
		list[i].Until, list[i].Ends = wallClock(list[i].Until), wallClock(list[i].Ends)
	}
	islandCards.Lock()
	same := cardsEqual(islandCards.list, list)
	islandCards.list = list
	islandCards.Unlock()
	if !same {
		islandCardsChanged()
	}
}

// wallClock is t without its monotonic reading. Go compares two times by that reading when both have one, and it
// stands still while the PC sleeps: a card made with time.Now().Add(ttl) would outlive its Until by the length of the
// sleep, and its countdown would pick up where it stopped. Without the reading the comparison is by the clock.
func wallClock(t time.Time) time.Time { return t.Round(0) }

// stillAhead: t has not come yet, by either clock (see wallClock). A peek that ran out while the PC slept is over
// when it wakes; the monotonic reading keeps a clock set back from stretching one.
func stillAhead(now, t time.Time) bool {
	return now.Before(t) && wallClock(now).Before(wallClock(t))
}

func cardsEqual(a, b []IslandCard) bool {
	return slices.EqualFunc(a, b, func(x, y IslandCard) bool {
		return x.ID == y.ID && x.Kind == y.Kind && x.Icon == y.Icon && x.Title == y.Title && x.Text == y.Text &&
			x.Accent == y.Accent && x.Until.Equal(y.Until) && x.Ends.Equal(y.Ends) && x.Sticky == y.Sticky &&
			x.Secret == y.Secret && x.Progress == y.Progress && x.Style == y.Style && x.Step == y.Step && x.Note == y.Note &&
			x.Tail == y.Tail && x.Quiet == y.Quiet && x.Thumb == y.Thumb && x.Shared == y.Shared &&
			x.MeetingSince == y.MeetingSince && slices.Equal(x.Steps, y.Steps) && slices.Equal(x.Buttons, y.Buttons)
	})
}

// cmpQuiet orders a card that isn't Quiet before one that is.
func cmpQuiet(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// cardsLoud are the cards that aren't Quiet: those that open the island, wait on it and tint its bar.
func cardsLoud(cards []IslandCard) []IslandCard {
	if !slices.ContainsFunc(cards, func(c IslandCard) bool { return c.Quiet }) {
		return cards
	}
	return slices.DeleteFunc(slices.Clone(cards), func(c IslandCard) bool { return c.Quiet })
}

// cardsWaiting: a card that isn't Quiet is there.
func cardsWaiting(cards []IslandCard) bool { return len(cardsLoud(cards)) > 0 }

// currentIslandCards are the cards to show now (those past Until dropped).
func currentIslandCards(now time.Time) []IslandCard {
	islandCards.Lock()
	defer islandCards.Unlock()
	out := make([]IslandCard, 0, len(islandCards.list))
	for _, c := range islandCards.list {
		if c.Until.IsZero() || now.Before(c.Until) {
			out = append(out, c)
		}
	}
	return plainCards(out)
}

// ---- the timer pill (docs/SYNC.md 2d) ----------------------------------------------------------------------

// IslandMini is the timer pill: while a timer runs (or is paused) or focus is on, the tucked-away island stays a
// small pill with an icon and the time left, on top of everything, until the timer or focus ends (island.timerPill).
type IslandMini struct {
	Icon   string    // a dashboard icon name: "mic", "record", "pause"
	Title  string    // what it counts down ("Tea", "Focus 2/4"): the window's title
	Ends   time.Time // counts down to this (zero = no countdown: Text shows)
	Text   string    // without a countdown, or once Ends passed: "12:00" (paused), "Focus"
	Accent string    // "" | live | warn | bad (as a card's)
	// Steady: it shows even with island.timerPill off (Windows): Orbit is listening to a meeting (PROTOCOL 49.8), which
	// the owner must always be able to see
	Steady bool
	Bare   bool // the icon alone, no words (the plain island: islandplain.go)
}

var islandMini struct {
	sync.Mutex
	m *IslandMini
}

// SetIslandMini gives the islands the timer pill's contents (nil = no timer and no focus: no pill). Cheap when
// nothing changed; the countdown ticks on the island itself.
func SetIslandMini(m *IslandMini) {
	islandMini.Lock()
	same := m == nil && islandMini.m == nil || m != nil && islandMini.m != nil && *m == *islandMini.m
	if m != nil {
		c := *m
		m = &c
	}
	islandMini.m = m
	islandMini.Unlock()
	if !same {
		islandPrefsChanged()
	}
}

// currentIslandMini is the timer pill's contents (nil = none).
func currentIslandMini() *IslandMini {
	islandMini.Lock()
	defer islandMini.Unlock()
	if islandMini.m == nil {
		return nil
	}
	c := *islandMini.m
	return plainMini(&c)
}

// miniText is what the pill says at now: the countdown to Ends, else Text ("12:00" paused, "Focus").
func miniText(m IslandMini, now time.Time) string {
	if m.Bare {
		return ""
	}
	if cd := cardCountdown(m.Ends, now); cd != "" {
		return cd
	}
	if t := CleanDisplay(m.Text, 16); t != "" {
		return t
	}
	return "0:00"
}

// miniNextTick is how long until the pill's text changes (0 = it doesn't by itself).
func miniNextTick(m *IslandMini, now time.Time) time.Duration {
	if m == nil {
		return 0
	}
	return cardNextTick(IslandCard{Ends: m.Ends}, now)
}

// miniPillW is the timer pill's width (device px) for words textW wide: what the icon, the words and the padding
// (chrome) need, at least minW. Where even that is wider than maxW the words don't show at all (words false): the
// pill keeps minW with only its icon, never cut-off words ("Recording" is told by its red record dot alone).
func miniPillW(textW, chrome, minW, maxW int32) (w int32, words bool) {
	if textW+chrome > max(maxW, minW) {
		return minW, false
	}
	return max(textW+chrome, minW), true
}

// miniCard is the pill as a card, for its accent and icon (cardAccent, cardIcon).
func miniCard(m IslandMini) IslandCard {
	return IslandCard{Kind: "timer", Icon: m.Icon, Accent: m.Accent}
}

// ---- cards on the island (docs/SYNC.md 2c) ----------------------------------------------------------------

const (
	cardSecretMask = "••••••"
	cardTick       = time.Second // a card's countdown is redrawn this often
)

// cardCountdown is the countdown to ends at now: "4:59", "12:00", "1:02:03"; "" when there is none (zero or past).
// Seconds round up, so it shows 0:01 until the very end and never 0:00 before it.
func cardCountdown(ends, now time.Time) string {
	if ends.IsZero() || !now.Before(ends) {
		return ""
	}
	left := int64((ends.Sub(now) + time.Second - 1) / time.Second)
	h, m, sec := left/3600, left/60%60, left%60
	two := func(v int64) string { return string(rune('0'+v/10)) + string(rune('0'+v%10)) }
	if h > 0 {
		return strconv.FormatInt(h, 10) + ":" + two(m) + ":" + two(sec)
	}
	return strconv.FormatInt(m, 10) + ":" + two(sec)
}

// cardNextTick is how long until c's countdown changes (0 = it has none): just past the next whole second left.
func cardNextTick(c IslandCard, now time.Time) time.Duration {
	if c.Ends.IsZero() || !now.Before(c.Ends) {
		return 0
	}
	d := c.Ends.Sub(now) % cardTick
	if d <= 0 {
		d = cardTick
	}
	return d + 5*time.Millisecond
}

// cardText is the card's second line: a Secret one masked until the mouse is on the card (revealed).
func cardText(c IslandCard, revealed bool) string {
	t := CleanDisplay(c.Text, 120)
	if c.Secret && !revealed && t != "" {
		return cardSecretMask
	}
	return t
}

// cardProgress is the card's bar fill (0..1); false = no bar.
func cardProgress(c IslandCard) (float64, bool) {
	if !(c.Progress > 0) { // also NaN
		return 0, false
	}
	return min(c.Progress, 1), true
}

// cardTitle is the card's first line.
func cardTitle(c IslandCard) string {
	if t := CleanDisplay(c.Title, 80); t != "" {
		return t
	}
	return "Orbithread"
}

// cardMore is the chip for the cards waiting behind the first ("+2"; "" for none).
func cardMore(cards []IslandCard) string {
	if len(cards) < 2 {
		return ""
	}
	return "+" + strconv.Itoa(len(cards)-1)
}

// cardIcon is the card's icon name: its own, else one for its kind.
func cardIcon(c IslandCard) string {
	if c.Icon != "" {
		return c.Icon
	}
	switch c.Kind {
	case "otp":
		return "key"
	case "meeting":
		return "calendar"
	case "timer":
		return "timer"
	case "alert":
		return "bell"
	case "job":
		return "check"
	}
	return "info"
}

// cardWord is the short word a waiting card's wings show beside its icon (the Mac, SPEC 4): short enough for the
// 35 points a wing beside the M4's notch has for it.
func cardWord(c IslandCard) string {
	switch c.Kind {
	case "otp":
		return "Code"
	case "meeting":
		return "Event"
	case "timer":
		return "Timer"
	case "alert":
		return "Alert"
	case "job":
		return "Job"
	case "info":
		return "Info"
	}
	return "Card"
}

// cardAccent is a card's accent colour: live green, warn amber, bad red, else the island's own accent.
func cardAccent(c IslandCard, dark bool, island uint32) uint32 {
	switch c.Accent {
	case "live":
		if dark {
			return 0x22C55E
		}
		return 0x16A34A
	case "warn":
		if dark {
			return 0xF59E0B
		}
		return 0xD97706
	case "bad":
		if dark {
			return 0xEF4444
		}
		return 0xDC2626
	}
	return island
}

// currentIslandShortcuts are the latest shortcuts (nil before SetIslandShortcuts).
func currentIslandShortcuts() []IslandShortcut {
	islandShortcuts.Lock()
	defer islandShortcuts.Unlock()
	return slices.Clone(islandShortcuts.list)
}

// ---- shortcuts on the island (docs/SYNC.md 2b) ------------------------------------------------------------

const (
	islandRowMax   = 6                       // round buttons in the shortcut row; more → the last one is ⋯ (a menu)
	islandHoldArm  = 3 * time.Second         // a Hold shortcut runs on a second click within this
	islandScOK     = 1200 * time.Millisecond // ✓ shows this long after a shortcut worked
	islandScFailed = 4 * time.Second         // ✕ and the error this long after it didn't
)

// islandRow splits Home's shortcuts into the row's buttons and the rest behind ⋯ (nil when they all fit). on:
// prefs.Shortcuts; off or no shortcuts → no row. One row of islandRowMax (the Mac's island).
func islandRow(list []IslandShortcut, on bool) (row, more []IslandShortcut) {
	return islandRows(list, on, 1)
}

// islandRows is islandRow over rows rows of islandRowMax buttons each (the Windows island has two): the buttons in
// order, the first islandRowMax in the first row; ⋯ only once every row is full, as the last row's last button.
func islandRows(list []IslandShortcut, on bool, rows int) (row, more []IslandShortcut) {
	n := islandRowMax * max(rows, 1)
	switch {
	case !on || len(list) == 0:
		return nil, nil
	case len(list) <= n:
		return list, nil
	}
	return list[:n-1], list[n-1:]
}

// islandRowXs are the left edges of n round buttons of size sz, gap apart, from x0.
func islandRowXs(n int, x0, sz, gap int32) []int32 {
	xs := make([]int32, n)
	for i := range xs {
		xs[i] = x0 + int32(i)*(sz+gap)
	}
	return xs
}

// scLook is how a shortcut's button looks.
type scLook int

const (
	scIdle    scLook = iota
	scArmed          // a Hold shortcut after its first click: red, "Click again to run"
	scRunning        // a spinner
	scOK             // a green ✓ for a moment
	scFailed         // a red ✕ and the error for a moment
)

// scRun is one shortcut's last run.
type scRun struct {
	running bool
	at      time.Time // it finished
	err     string    // "" = it worked
}

// shortcutUI is the shortcut row's state on the island's thread: the armed Hold shortcut and each run's feedback.
type shortcutUI struct {
	armed   string // the Hold shortcut waiting for its second click ("" = none)
	armedAt time.Time
	runs    map[string]*scRun
	last    string // the shortcut that finished last (the caption shows it for a moment)
}

// click is a click on sc's button: true = run it now. A Hold shortcut's first click only arms it (a second within
// islandHoldArm runs it); a running one ignores clicks; any click disarms another shortcut.
func (u *shortcutUI) click(now time.Time, sc IslandShortcut) bool {
	if r := u.runs[sc.ID]; r != nil && r.running {
		return false
	}
	if sc.Hold && (u.armed != sc.ID || now.Sub(u.armedAt) >= islandHoldArm) {
		u.armed, u.armedAt = sc.ID, now
		return false
	}
	u.armed = ""
	return true
}

// disarm: anything but a second click on the armed shortcut (another click, the mouse leaving the island).
func (u *shortcutUI) disarm() { u.armed = "" }

// started: id runs (from its button or the ⋯ menu).
func (u *shortcutUI) started(id string) {
	if u.runs == nil {
		u.runs = map[string]*scRun{}
	}
	u.runs[id] = &scRun{running: true}
}

// finished: id's run ended at now with err ("" = it worked).
func (u *shortcutUI) finished(now time.Time, id, err string) {
	if u.runs == nil {
		u.runs = map[string]*scRun{}
	}
	u.runs[id] = &scRun{at: now, err: err}
	u.last = id
}

// look is how id's button looks at now.
func (u *shortcutUI) look(now time.Time, id string) scLook {
	if u.armed == id && now.Sub(u.armedAt) < islandHoldArm {
		return scArmed
	}
	r := u.runs[id]
	switch {
	case r == nil:
	case r.running:
		return scRunning
	case r.err != "" && now.Sub(r.at) < islandScFailed:
		return scFailed
	case r.err == "" && now.Sub(r.at) < islandScOK:
		return scOK
	}
	return scIdle
}

// lookOf is how the ⋯ button looks for the shortcuts behind it: running wins over failed over worked.
func (u *shortcutUI) lookOf(now time.Time, list []IslandShortcut) scLook {
	best := scIdle
	rank := map[scLook]int{scIdle: 0, scOK: 1, scFailed: 2, scArmed: 3, scRunning: 4}
	for _, sc := range list {
		if l := u.look(now, sc.ID); rank[l] > rank[best] {
			best = l
		}
	}
	return best
}

// busy: some shortcut runs (the island animates its spinner).
func (u *shortcutUI) busy() bool {
	for _, r := range u.runs {
		if r.running {
			return true
		}
	}
	return false
}

// next is how long until a button's look changes by itself (an arm or a flash runs out); 0 = not by itself.
func (u *shortcutUI) next(now time.Time) time.Duration {
	var d time.Duration
	at := func(t time.Time) {
		if w := t.Sub(now); w > 0 && (d == 0 || w < d) {
			d = w
		}
	}
	if u.armed != "" {
		at(u.armedAt.Add(islandHoldArm))
	}
	for _, r := range u.runs {
		if !r.running && r.err != "" {
			at(r.at.Add(islandScFailed))
		} else if !r.running {
			at(r.at.Add(islandScOK))
		}
	}
	return d
}

// caption is the row's text next to its buttons (title, second line and its look): an armed shortcut's "Click
// again to run"; else the hovered one's label and device (or how its run went); else, for a moment, how the last
// run went. "" title = nothing to say.
func (u *shortcutUI) caption(now time.Time, list []IslandShortcut, hover string) (string, string, scLook) {
	find := func(id string) (IslandShortcut, bool) {
		for _, sc := range list {
			if sc.ID == id {
				return sc, true
			}
		}
		return IslandShortcut{}, false
	}
	about := func(sc IslandShortcut, quiet bool) (string, string, scLook) {
		title := scLabel(sc)
		switch l := u.look(now, sc.ID); l {
		case scArmed:
			return title, "Click again to run", l
		case scRunning:
			return title, "Running…", l
		case scFailed:
			return title, CleanDisplay(u.runs[sc.ID].err, 120), l
		case scOK:
			return title, "Done", l
		}
		if quiet {
			return "", "", scIdle
		}
		return title, CleanDisplay(sc.Sub, 48), scIdle
	}
	if sc, ok := find(u.armed); ok && u.look(now, sc.ID) == scArmed {
		return about(sc, false)
	}
	if sc, ok := find(hover); ok {
		return about(sc, false)
	}
	for _, sc := range list {
		if r := u.runs[sc.ID]; r != nil && r.running {
			return about(sc, true)
		}
	}
	if sc, ok := find(u.last); ok {
		return about(sc, true)
	}
	return "", "", scIdle
}

// scLabel is a shortcut's name on the island.
func scLabel(sc IslandShortcut) string {
	if l := CleanDisplay(sc.Label, 48); l != "" {
		return l
	}
	return "Shortcut"
}

// islandGlyphs map the dashboard's icon names (web/ui/src/lib/icons.ts) to Segoe Fluent Icons / Segoe MDL2 Assets
// code points (the same in both fonts).
var islandGlyphs = map[string]rune{
	"bell": 0xEA8F, "lock": 0xE72E, "clipboard": 0xF0E3, "monitor": 0xE7F4, "screen_off": 0xE7F4, "pc": 0xE7F4,
	"app_window": 0xE737, "sleep": 0xE708, "moon": 0xE708, "hibernate": 0xE9CA, "sun": 0xE706, "wake": 0xE706,
	"power": 0xE7E8, "restart": 0xE777, "refresh": 0xE72C, "logout": 0xF3B1, "play": 0xE768, "pause": 0xE769,
	"stop": 0xE71A, "previous": 0xE892, "next": 0xE893, "music": 0xEC4F, "film": 0xE8B2, "gamepad": 0xE7FC,
	"briefcase": 0xE821, "home": 0xE80F, "coffee": 0xEC32, "volume": 0xE767, "volume_up": 0xE767,
	"volume_down": 0xE767, "mute": 0xE74F, "speaker": 0xE7F5, "headphones": 0xE7F6, "phone": 0xE8EA,
	"tablet": 0xE70A, "laptop": 0xE7F8, "server": 0xE968, "watch": 0xE916, "timer": 0xE916, "wifi": 0xE701,
	"wifi_off": 0xE701, "bluetooth": 0xE702, "ethernet": 0xE839, "cellular": 0xEC3B, "globe": 0xE774,
	"search": 0xE721, "keyboard": 0xE765, "mouse": 0xE962, "pointer": 0xE7C9, "terminal": 0xE756, "copy": 0xE8C8,
	"trash": 0xE74D, "delete": 0xE74D, "send": 0xE724, "upload": 0xE898, "message": 0xE8BD, "call": 0xE717,
	"call_end": 0xE778, "mic": 0xE720, "mic_off": 0xEC54, "pin": 0xE718, "pin_off": 0xE77A, "map_pin": 0xE707,
	"edit": 0xE70F, "pen": 0xE70F, "settings": 0xE713, "shield": 0xEA18, "key": 0xE8D7, "link": 0xE71B,
	"show": 0xE890, "hide": 0xED1A, "qr": 0xED14, "expand": 0xE740, "shrink": 0xE73F, "help": 0xE897,
	"gauge": 0xEC4A, "radar": 0xEB44, "list_checks": 0xE9D5, "users": 0xE716, "undo": 0xE7A7, "check": 0xE73E,
	"battery": 0xE83F, "battery_low": 0xE83F, "battery_medium": 0xE83F, "battery_full": 0xE83F,
	"battery_charging": 0xE83E, "plug": 0xE83E, "ellipsis": 0xE712, "tag": 0xE8EC,
	"calendar": 0xE787, "video": 0xE714, "info": 0xE946, "alert": 0xE7BA, "focus": 0xE708,
	"puzzle":  0xEA86, // integrations
	"package": 0xE7B8,
	"record":  0xE7C8, // a meeting being recorded (the timer pill draws its own solid dot)
	"eco":     0xE83F, // Orbit power saver (Segoe has no sprout: its battery)
}

const islandGlyphDefault = 0xE945 // a lightning bolt: an icon the island doesn't know

// islandGlyph is the Segoe icon font glyph for a dashboard icon name (a lightning bolt for unknown ones).
func islandGlyph(icon string) string {
	if g, ok := islandGlyphs[icon]; ok {
		return string(g)
	}
	return string(rune(islandGlyphDefault))
}

// islandSymbols map the dashboard's icon names to SF Symbols (macOS 11+ names).
var islandSymbols = map[string]string{
	"bell": "bell.fill", "lock": "lock.fill", "clipboard": "doc.on.clipboard", "monitor": "display",
	"screen_off": "display", "pc": "desktopcomputer", "app_window": "macwindow", "sleep": "moon.fill",
	"moon": "moon.fill", "hibernate": "snowflake", "sun": "sun.max.fill", "wake": "sun.max.fill", "power": "power",
	"restart": "arrow.clockwise", "refresh": "arrow.clockwise", "logout": "rectangle.portrait.and.arrow.right",
	"play": "play.fill", "pause": "pause.fill", "stop": "stop.fill", "previous": "backward.fill",
	"next": "forward.fill", "music": "music.note", "film": "film", "gamepad": "gamecontroller.fill",
	"briefcase": "briefcase.fill", "home": "house.fill", "coffee": "cup.and.saucer.fill",
	"volume": "speaker.wave.2.fill", "volume_up": "speaker.wave.3.fill", "volume_down": "speaker.wave.1.fill",
	"mute": "speaker.slash.fill", "speaker": "hifispeaker.fill", "headphones": "headphones", "phone": "iphone",
	"tablet": "ipad", "laptop": "laptopcomputer", "server": "server.rack", "watch": "applewatch", "timer": "timer",
	"wifi": "wifi", "wifi_off": "wifi.slash", "globe": "globe", "search": "magnifyingglass", "keyboard": "keyboard",
	"mouse": "computermouse", "pointer": "cursorarrow", "terminal": "terminal", "copy": "doc.on.doc",
	"trash": "trash", "delete": "trash", "send": "paperplane.fill", "upload": "square.and.arrow.up",
	"message": "message.fill", "call": "phone.fill", "call_end": "phone.down.fill", "mic": "mic.fill",
	"mic_off": "mic.slash.fill", "pin": "pin.fill", "pin_off": "pin.slash", "map_pin": "mappin", "edit": "pencil",
	"pen": "pencil", "settings": "gearshape", "shield": "shield.fill", "key": "key.fill", "link": "link",
	"show": "eye", "hide": "eye.slash", "qr": "qrcode", "expand": "arrow.up.left.and.arrow.down.right",
	"shrink": "arrow.down.right.and.arrow.up.left", "help": "questionmark.circle", "gauge": "gauge",
	"users": "person.2.fill", "undo": "arrow.uturn.backward", "check": "checkmark", "battery": "battery.100",
	"battery_charging": "battery.100.bolt", "plug": "powerplug", "ellipsis": "ellipsis", "tag": "tag.fill",
	"leaf": "leaf.fill", "sparkles": "sparkles", "list_checks": "checklist", "bluetooth": "dot.radiowaves.left.and.right",
	"ethernet": "network", "cellular": "antenna.radiowaves.left.and.right", "radar": "dot.radiowaves.left.and.right",
	"calendar": "calendar", "video": "video.fill", "info": "info.circle.fill", "alert": "exclamationmark.triangle.fill",
	"focus": "moon.circle.fill", "puzzle": "puzzlepiece.fill", "package": "shippingbox.fill",
	"record": "record.circle.fill", "eco": "leaf.arrow.triangle.circlepath",
}

const islandSymbolDefault = "bolt.fill"

// islandSymbol is the SF Symbol for a dashboard icon name (a bolt for unknown ones).
func islandSymbol(icon string) string {
	if s, ok := islandSymbols[icon]; ok {
		return s
	}
	return islandSymbolDefault
}

// ---- colour ------------------------------------------------------------------------------------------------

// artTint is a picture's dominant colour (0xRRGGBB, from artPixels): the most colourful hue, averaged; false = the
// picture is (nearly) grey and has no colour to tint with.
func artTint(px []uint32) (uint32, bool) {
	const buckets = 12
	var w [buckets]float64
	var r, g, b [buckets]float64
	for _, p := range px {
		h, s, l := toHSL(p)
		chroma := s * (1 - math.Abs(2*l-1)) // how colourful it looks
		if chroma < 0.08 || l < 0.08 || l > 0.95 {
			continue
		}
		i := int(h*buckets) % buckets
		wt := chroma * chroma
		w[i] += wt
		r[i] += wt * float64(p>>16&0xFF)
		g[i] += wt * float64(p>>8&0xFF)
		b[i] += wt * float64(p&0xFF)
	}
	best, total := 0, 0.0
	for i := range w {
		total += w[i]
		if w[i] > w[best] {
			best = i
		}
	}
	if len(px) == 0 || total/float64(len(px)) < 0.004 {
		return 0, false
	}
	ch := func(v float64) uint32 { return uint32(min(max(v/w[best]+0.5, 0), 255)) }
	return ch(r[best])<<16 | ch(g[best])<<8 | ch(b[best]), true
}

// islandTint is what the island makes of a dominant colour c: the card's tinted body (dark: deep, light: pale, so
// its text stays readable) and an accent for the progress, the bar and selected chips.
func islandTint(c uint32, dark bool) (body, accent uint32) {
	h, s, _ := toHSL(c)
	if dark {
		return fromHSL(h, min(s, 0.45), 0.17), fromHSL(h, min(max(s, 0.55), 0.85), 0.68)
	}
	return fromHSL(h, min(s, 0.55), 0.93), fromHSL(h, min(max(s, 0.5), 0.8), 0.42)
}

// readableOn is near-black or white, whichever reads better on bg.
func readableOn(bg uint32) uint32 {
	if l := luminance(bg); (l+0.05)/(0.0003+0.05) > 1.05/(l+0.05) {
		return 0x09090B
	}
	return 0xFFFFFF
}

// luminance is c's relative luminance (0..1, WCAG).
func luminance(c uint32) float64 {
	lin := func(v uint32) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c>>16&0xFF) + 0.7152*lin(c>>8&0xFF) + 0.0722*lin(c&0xFF)
}

// toHSL: 0xRRGGBB → hue (0..1), saturation, lightness.
func toHSL(c uint32) (h, s, l float64) {
	r, g, b := float64(c>>16&0xFF)/255, float64(c>>8&0xFF)/255, float64(c&0xFF)/255
	mx, mn := max(r, g, b), min(r, g, b)
	l = (mx + mn) / 2
	d := mx - mn
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch mx {
	case r:
		h = math.Mod((g-b)/d+6, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h / 6, min(s, 1), l
}

// fromHSL is toHSL's inverse.
func fromHSL(h, s, l float64) uint32 {
	c := (1 - math.Abs(2*l-1)) * s
	hp := math.Mod(h, 1) * 6
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch int(hp) {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := l - c/2
	ch := func(v float64) uint32 { return uint32(min(max((v+m)*255+0.5, 0), 255)) }
	return ch(r)<<16 | ch(g)<<8 | ch(b)
}

// currentIslandPrefs are the latest settings (the defaults before the first SetIslandPrefs).
func currentIslandPrefs() IslandPrefs {
	islandPrefs.Lock()
	defer islandPrefs.Unlock()
	if !islandPrefs.set {
		return DefaultIslandPrefs
	}
	return islandPrefs.p
}

// ---- bar / compact / card / settings ---------------------------------------------------------------------

type islandPhase int

const (
	phaseHidden   islandPhase = iota // nothing on screen (the window may still watch the edge)
	phaseBar                         // the small bar
	phaseCompact                     // the compact pill (hideAfter 0, while playing)
	phaseExpanded                    // the card
	phaseSettings                    // the card's settings
	phaseWaiting                     // the Mac: an island card waits after its peek (its wings; Windows tints its bar)
	phaseMini                        // the timer pill: a timer runs or focus is on (island.timerPill, SYNC 2d)
	phaseVoice                       // Windows: a voice card (CardStyleVoice), the mic and the words, before all else
)

const (
	islandPeekKeep  = 6 * time.Second        // hideAfter 0: the card this long, then the compact pill
	islandLeave     = 700 * time.Millisecond // Windows: the card stays this long after the mouse left (the Mac: mxLeave)
	islandSetLeave  = 1500 * time.Millisecond
	islandIdleHide  = 30 * time.Second       // the compact pill hides this long after the media stopped
	islandDwell     = 200 * time.Millisecond // Windows: the mouse rests at the edge this long to open it (the Mac: mxRest)
	islandPollFast  = 50 * time.Millisecond  // Windows: the edge is watched this often (the Mac uses events, mxZone)
	islandPollQuiet = 500 * time.Millisecond // Windows: full screen is checked this often (the Mac: mxQuietWatch)
	// A Sticky card (a question, an alarm) shows by itself this long (hideAfter when that is longer), then waits tucked
	// away like any other card: open until dismissed, one forgotten question kept the island open for hours.
	islandStickyPeek = 20 * time.Second
	// Windows: a morph's frames come on the display's beat (vsync_windows.go). A timer this slow runs beside them and
	// draws a frame when none came for islandFrameLate (longer than a 30 Hz display's beat, shorter than the timer's
	// own, which may come a little early), so a morph whose frames stopped coming still ends.
	islandFrameBackstop = 50 * time.Millisecond
	islandFrameLate     = 35 * time.Millisecond
)

// frameOverdue: the last animation frame was drawn too long ago for the display's beat to be alive.
func frameOverdue(now, last time.Time) bool { return now.Sub(last) >= islandFrameLate }

// islandPollEvery is how often Windows looks at the mouse and at full screen (0 = not at all). Tucked away with the
// edge reveal on it watches the edge: closely while the mouse is near it (or rests there), three times slower
// elsewhere; without the reveal only full screen matters. Open, it looks only while the mouse is on the island or
// holds it (held), slowly: a leave message that never came (a lock, a drag that ended elsewhere, the window hidden
// under the mouse) would otherwise keep the card open for good. Open with the mouse away, nothing runs.
func islandPollEvery(reveal, tucked, zoneIn, near, held bool) time.Duration {
	switch {
	case reveal && (tucked || zoneIn):
		if near || zoneIn {
			return islandPollFast
		}
		return 3 * islandPollFast
	case tucked, held, zoneIn:
		return islandPollQuiet
	}
	return 0
}

// mediaMachine is the island's state over time. feed it every item (nil = nothing to show), tell it where the
// mouse is (pointer), and ask phase(now) what to show and next(now) when to ask again.
type mediaMachine struct {
	mac       bool // the Mac's island (SPEC 6): no bar (island.bar is ignored), and the card stays mxLeave
	prefs     IslandPrefs
	has       bool  // an item to show
	start     int64 // the item's Start last seen
	playing   bool
	peekTill  time.Time // the card shows by itself until then
	hover     bool      // the mouse is on the island (or rests at its edge)
	leftAt    time.Time // the mouse left (zero = not recently)
	idleSince time.Time // not playing since (zero = playing)
	gone      bool      // the compact pill hid after islandIdleHide, until it plays again
	dismissed int64     // the Start tucked away with × or a swipe (0 = none)
	muted     bool      // tucked away under the mouse: hovering doesn't reopen until the mouse left
	settings  bool      // the settings view is open
	quiet     bool      // a full-screen app: no peek, no bar, no edge (the Mac: on the display a peek would use)
	card      bool      // a card waits on the island (SetIslandCards)
	cardSig   string    // the first card's ID, kind and title: a new one opens the island
	cardStick bool      // the first card is Sticky: it peeks for islandStickyPeek
	cardPeek  time.Time // the card shows by itself until then
	cardDue   bool      // the first card has not had its peek yet (it came over a full-screen app)
	cardUrgnt bool      // the first card is urgent (a code, a meeting, an alert): on the Mac its wings beat the timer pill
	mini      bool      // a timer runs or focus is on (SetIslandMini): the timer pill instead of the bar
	steady    bool      // … and it shows even with island.timerPill off (IslandMini.Steady)
	voice     bool      // Windows: a voice card is there (phaseVoice); the other cards wait behind it untouched
	answer    bool      // Windows: the first card is an answer (CardStyleAnswer): the island stays open while it's there
	until     time.Time // the earliest card's Until (zero = none): it is dropped then
	// statusPeek: a status icon was clicked while tucked away (islandstatus.go): open with its controls until then
	statusPeek time.Time
}

// feedMini: a timer runs or focus is on (the timer pill shows while tucked away, with island.timerPill).
func (m *mediaMachine) feedMini(on bool) { m.mini = on }

// feedSteady: the pill shows even with island.timerPill off (IslandMini.Steady).
func (m *mediaMachine) feedSteady(on bool) { m.steady = on }

// cardUrgent: a card that matters more than the timer pill while it waits.
func cardUrgent(c IslandCard) bool {
	return c.Kind == "otp" || c.Kind == "meeting" || c.Kind == "alert"
}

// islandHover: the mouse is on the island (IslandPointerOn).
var islandHover atomic.Bool

// IslandPointerOn reports whether the mouse is on the island now (a card that should go waits while it's read).
func IslandPointerOn() bool { return islandHover.Load() }

// cardSig is what counts as a new card: another card first, or the first one changing its kind or title (a meeting
// turning into "now") — not its countdown or buttons.
func cardSig(cards []IslandCard) string {
	if len(cards) == 0 {
		return ""
	}
	c := cards[0]
	return c.ID + "\x00" + c.Kind + "\x00" + c.Title
}

// feedCards takes the island's cards (most important first): a new first card opens the island like a new song
// (with popUp, not over a full-screen app) for cardPeekFor, then waits tucked away until it goes or is dismissed.
// A card that came over a full-screen app has its peek when that ends: setQuiet has no clock, so the peek starts
// here, and every refresh comes here right after setQuiet. On the Mac a new card's peek starts over full screen too
// (quiet is the last refresh's; the next one drops the peek again if the pointer's display is still busy).
func (m *mediaMachine) feedCards(now time.Time, cards []IslandCard) {
	m.until = cardsUntil(cards)
	if !m.mac { // a voice card is not one of the cards: it shows while it is there, in front of them
		_, m.voice, cards = splitVoice(cards)
	}
	cards = cardsLoud(cards) // a quiet card (controls) only shows when the island is opened
	sig := cardSig(cards)
	m.card = len(cards) > 0
	m.cardStick = m.card && cards[0].Sticky
	m.cardUrgnt = m.card && cardUrgent(cards[0])
	m.answer = !m.mac && m.card && cardAnswer(cards[0])
	if !m.card {
		m.cardPeek, m.cardDue = time.Time{}, false
	}
	fresh := sig != m.cardSig
	if fresh {
		m.cardSig = sig
		m.cardDue = m.card && m.prefs.On // popUp is for songs only: questions, meetings, deliveries always come out
	}
	if m.cardDue && (fresh && m.mac || !m.quiet && (fresh || m.cardPeek.IsZero())) {
		m.cardPeek = now.Add(m.cardPeekFor())
		m.muted = false
	}
}

func (m *mediaMachine) setPrefs(p IslandPrefs) {
	if !p.PopUp || !p.On {
		m.peekTill = time.Time{}
	}
	if !p.On {
		m.cardPeek, m.cardDue = time.Time{}, false
		m.hover = false
		islandHover.Store(false) // nothing shows: no mouse is on it (an answer waiting for the mouse to leave would wait for good)
	}
	m.prefs = p
}

// cardPeekFor is how long the first card shows by itself: as long as a new song, a Sticky one for islandStickyPeek
// (never shorter than the others).
func (m *mediaMachine) cardPeekFor() time.Duration {
	if m.cardStick {
		return max(m.peekFor(), islandStickyPeek)
	}
	return m.peekFor()
}

func (m *mediaMachine) peekFor() time.Duration {
	if m.prefs.HideAfter > 0 {
		return m.prefs.HideAfter
	}
	return islandPeekKeep
}

func (m *mediaMachine) feed(now time.Time, it *MediaIslandItem) {
	if it == nil {
		m.has, m.peekTill = false, time.Time{}
		return
	}
	if it.Start != m.start && it.Playing && m.prefs.PopUp && (!m.quiet || m.mac) {
		m.peekTill = now.Add(m.peekFor())
	}
	m.start, m.has, m.playing = it.Start, true, it.Playing
	if it.Playing {
		m.idleSince, m.gone = time.Time{}, false
	} else if m.idleSince.IsZero() {
		m.idleSince = now
	}
}

// pointer: the mouse is on the island or rests at its edge (on), or neither. Hovering pauses a peek; leaving
// gives the card a moment before it goes, restarts a paused pill's idle countdown and ends a tuck-away's mute.
func (m *mediaMachine) pointer(now time.Time, on bool) {
	if !on {
		m.muted = false
	}
	if on && m.muted || on == m.hover {
		return
	}
	m.hover = on
	islandHover.Store(on)
	if on { // the card is seen: once the mouse leaves it goes like any other, a Sticky one too
		m.leftAt, m.peekTill, m.cardPeek, m.cardDue = time.Time{}, time.Time{}, time.Time{}, false
		m.statusPeek = time.Time{}
		return
	}
	m.leftAt = now
	if !m.playing && m.has {
		m.idleSince = now
	}
}

// dismiss is × or a swipe: back to the bar, no peek for this track, and the mouse has to leave first.
func (m *mediaMachine) dismiss() {
	islandHover.Store(false)
	m.dismissed, m.peekTill, m.leftAt, m.settings, m.hover, m.muted = m.start, time.Time{}, time.Time{}, false, false, true
	m.cardPeek, m.cardDue = time.Time{}, false
}

// openSettings shows (or closes) the settings view.
func (m *mediaMachine) openSettings(now time.Time, on bool) {
	m.settings = on
	if !on && !m.hover {
		m.leftAt = now // close like the card does
	}
}

// setQuiet: a full-screen app started (no peek, no bar, no edge) or ended. On the Mac every refresh calls it for the
// display a peek would use, so a peek due there is dropped. A card that never showed stays due (cardDue): feedCards
// gives it its peek once full screen has ended. A song's lost peek stays lost.
func (m *mediaMachine) setQuiet(q bool) {
	if q {
		m.peekTill, m.cardPeek = time.Time{}, time.Time{}
	}
	m.quiet = q
}

func (m *mediaMachine) leaveFor() time.Duration {
	switch {
	case m.settings:
		return islandSetLeave
	case m.mac:
		return mxLeave
	}
	return islandLeave
}

// bar: the island tucks away into the bar (never on the Mac).
func (m *mediaMachine) bar() bool { return m.prefs.Bar && !m.mac }

func (m *mediaMachine) phase(now time.Time) islandPhase {
	if !m.prefs.On {
		return phaseHidden
	}
	if islandPlain() {
		return m.plainPhase(now)
	}
	if m.voice { // someone talks to Orbit: what they say, for as long as the card is there (even over full screen)
		return phaseVoice
	}
	left := !m.leftAt.IsZero() && now.Before(m.leftAt.Add(m.leaveFor()))
	if m.settings && !m.hover && !left && !m.leftAt.IsZero() {
		m.settings = false
	}
	if m.has && !m.playing && !m.hover && !m.idleSince.IsZero() && now.Sub(m.idleSince) >= islandIdleHide {
		m.gone = true
	}
	open := m.hover || left
	fresh := m.has && m.start != m.dismissed
	switch {
	case m.settings:
		return phaseSettings
	case open, m.answer: // an answer the user asked for: open while it's there, even over full screen
		return phaseExpanded
	case m.quiet:
		return phaseHidden
	case m.card && stillAhead(now, m.cardPeek):
		m.cardDue = false // it has its peek
		return phaseExpanded
	case stillAhead(now, m.statusPeek): // a status icon was clicked: its controls
		return phaseExpanded
	case fresh && stillAhead(now, m.peekTill):
		return phaseExpanded
	case m.mac && m.card && m.cardUrgnt: // a sign-in code matters more than the timer
		return phaseWaiting
	case m.mini && (m.prefs.Mini || m.steady): // the timer pill stays (SYNC 2d): before what plays, a waiting timer card or the bar
		return phaseMini
	case m.mac && m.card: // before the compact pill: a sign-in code matters more than what plays
		return phaseWaiting
	case fresh && m.prefs.HideAfter == 0 && !m.gone:
		return phaseCompact
	case m.bar():
		return phaseBar
	}
	return phaseHidden
}

// cardAppears: going from phase from to to puts the card on screen (it opens or peeks); the settings view is the
// card too. The Mac reads this PC's position then (MediaCardShown).
func cardAppears(from, to islandPhase) bool {
	return to == phaseExpanded && from != phaseExpanded && from != phaseSettings
}

// wantWindow: the island needs its window — to show something, or to watch the edge / full screen.
func (m *mediaMachine) wantWindow(now time.Time) bool {
	return m.prefs.On && (m.bar() || m.prefs.Reveal || m.phase(now) != phaseHidden)
}

// next is how long until phase may change by itself (0 = not by itself).
func (m *mediaMachine) next(now time.Time) time.Duration {
	var d time.Duration
	at := func(t time.Time) {
		if w := t.Sub(now); w > 0 && (d == 0 || w < d) {
			d = w
		}
	}
	if !m.prefs.On {
		return 0
	}
	at(m.peekTill)
	at(m.until) // a card's Until: it goes on time, not at the next unrelated wake
	at(m.statusPeek)
	if m.card {
		at(m.cardPeek)
	}
	if !m.leftAt.IsZero() {
		at(m.leftAt.Add(m.leaveFor()))
	}
	if m.has && !m.playing && !m.hover && !m.idleSince.IsZero() && !m.gone {
		at(m.idleSince.Add(islandIdleHide))
	}
	return d
}

// edgeDwell turns "the mouse is in the reveal zone" samples into "it rested there for islandDwell".
type edgeDwell struct{ since time.Time }

func (e *edgeDwell) sample(now time.Time, in bool) bool {
	if !in {
		e.since = time.Time{}
		return false
	}
	if e.since.IsZero() {
		e.since = now
	}
	return now.Sub(e.since) >= islandDwell
}

// swipeAway: a drag of dy device px (positive = down) towards the edge the island lives on, far enough to tuck
// it away on release.
func swipeAway(dy int32, top bool, dpi uint32) bool {
	if top {
		dy = -dy
	}
	return dy >= pxAt(islandSwipe, dpi)
}

// swipeToward: how far a drag of dy goes towards the island's edge (≥ 0, device px).
func swipeToward(dy int32, top bool) int32 {
	if top {
		dy = -dy
	}
	return max(dy, 0)
}

const islandSwipe = 24 // logical px

// The grab handle (logical px): a short bar on the side away from the edge, the hint that a swipe closes it.
const islandGripW, islandGripH = 32, 4

// swipeFling: let go of a swipe dy device px (positive = down) moving v device px/s towards the island's edge. Far
// enough, or a flick (fast, past a few px), flies it off; anything else springs back.
func swipeFling(dy int32, v float64, top bool, dpi uint32) bool {
	if swipeAway(dy, top, dpi) {
		return true
	}
	return swipeToward(dy, top) >= pxAt(6, dpi) && v >= float64(pxAt(islandFlick, dpi))
}

const islandFlick = 500 // logical px/s

// swipeBackDur: the spring back has settled by then.
const swipeBackDur = 500 * time.Millisecond

// swipeBackAt is the offset t s after letting go of a short swipe at from: a stiff spring that overshoots its
// spot a touch (a negative offset), like the card snapping home.
func swipeBackAt(from int32, t float64) int32 {
	if t >= swipeBackDur.Seconds() {
		return 0
	}
	const zeta, omega = 0.6, 2 * math.Pi / 0.32
	wd := omega * math.Sqrt(1-zeta*zeta)
	k := math.Exp(-zeta*omega*t) * (math.Cos(wd*t) + zeta*omega/wd*math.Sin(wd*t)) // 1 → 0, dipping below
	return int32(math.Round(float64(from) * k))
}

// swipeFlyDur: a flung card is off its edge by then.
const swipeFlyDur = 220 * time.Millisecond

// swipeFlyAt is the offset t s after a fling from from: it accelerates off the edge until it has gone dist
// (the card's height and margin). done: it is out of sight.
func swipeFlyAt(from, dist int32, t float64) (off int32, done bool) {
	k := min(t/swipeFlyDur.Seconds(), 1)
	k = k * (1 + k) / 2 // already moving as it leaves the hand, speeding up off the screen
	off = from + int32(float64(max(dist-from, 0))*k+0.5)
	return off, k >= 1
}

const islandStretchLag = 60 * time.Millisecond

// islandStretch splits a morph's progress e (t s in) between width and height, like Apple's island: growing, the
// width leads and the height follows a beat later, so it swells sideways out of the bar and then drops open;
// shrinking, the height folds up first and the width follows it in.
func islandStretch(grow bool, t float64, ease func(float64) float64) (ew, eh float64) {
	lag := islandStretchLag.Seconds()
	if grow {
		return ease(t), ease(max(t-lag, 0))
	}
	return ease(max(t-lag, 0)), ease(t)
}

// swipeFade is how opaque the card is offset px towards its edge (h = its height): gone by the time it is off.
func swipeFade(off, h int32) float64 {
	if off <= 0 || h <= 0 {
		return 1
	}
	return 1 - min(float64(off)/float64(h), 0.9)
}

// snoozeTomorrow is "Snooze until tomorrow": 07:00 local the next morning (before 05:00 that is today's 07:00 —
// the night still counts as "today" for the user).
func snoozeTomorrow(now time.Time) time.Time {
	day := now.Day() + 1
	if now.Hour() < 5 {
		day = now.Day()
	}
	return time.Date(now.Year(), now.Month(), day, 7, 0, 0, 0, now.Location())
}

// ---- geometry ---------------------------------------------------------------------------------------------

// iRect is a rectangle in device (physical) px, right/bottom exclusive.
type iRect struct{ L, T, R, B int32 }

func (r iRect) w() int32    { return r.R - r.L }
func (r iRect) h() int32    { return r.B - r.T }
func (r iRect) cx() int32   { return (r.L + r.R) / 2 }
func (r iRect) cy() int32   { return (r.T + r.B) / 2 }
func (r iRect) empty() bool { return r.R <= r.L || r.B <= r.T }

func (r iRect) overlaps(o iRect) bool {
	return !r.empty() && !o.empty() && r.L < o.R && o.L < r.R && r.T < o.B && o.T < r.B
}

func (r iRect) offset(dx, dy int32) iRect { return iRect{r.L + dx, r.T + dy, r.R + dx, r.B + dy} }

// clampTo moves r inside area (keeping its size; a pill larger than area sticks to its left / top).
func (r iRect) clampTo(area iRect) iRect {
	dx, dy := int32(0), int32(0)
	if r.R > area.R {
		dx = area.R - r.R
	}
	if r.L+dx < area.L {
		dx = area.L - r.L
	}
	if r.B > area.B {
		dy = area.B - r.B
	}
	if r.T+dy < area.T {
		dy = area.T - r.T
	}
	return r.offset(dx, dy)
}

// islandMonitor is one display: its device name (\\.\DISPLAY1), bounds and work area in device px, and DPI.
type islandMonitor struct {
	Name         string
	Bounds, Work iRect
	DPI          uint32
	Primary      bool
	Notch        iRect // the Mac: the display's notch (mxNotchAt; zero = none)
}

const (
	barW, barH = 48, 6 // logical px: the tucked-away bar (docs/SYNC.md 2a), both islands
	barMargin  = 4     // logical px from the work area's edge
	pillMargin = 10    // logical px from the work area's edge (the call island's margin)
	pillSnap   = 24    // logical px: closer than this to an edge or the centre snaps to it
	pillClear  = 8     // logical px: a media pill this close to the call island steps aside for it
)

// pxAt scales logical px to device px at dpi (like scaleDPI).
func pxAt(v int32, dpi uint32) int32 {
	if dpi == 0 {
		dpi = 96
	}
	return int32((int64(v)*int64(dpi) + 48) / 96)
}

// primaryMonitor is the primary display (else the first; a 1280×800 stand-in when there is none).
func primaryMonitor(mons []islandMonitor) islandMonitor {
	for _, m := range mons {
		if m.Primary {
			return m
		}
	}
	if len(mons) > 0 {
		return mons[0]
	}
	r := iRect{0, 0, 1280, 800}
	return islandMonitor{Bounds: r, Work: r, DPI: 96, Primary: true}
}

// monitorNamed finds a display by its device name.
func monitorNamed(mons []islandMonitor, name string) (islandMonitor, bool) {
	if name == "" {
		return islandMonitor{}, false
	}
	for _, m := range mons {
		if strings.EqualFold(m.Name, name) {
			return m, true
		}
	}
	return islandMonitor{}, false
}

// monitorAt is the display containing (x, y), else the nearest one.
func monitorAt(mons []islandMonitor, x, y int32) islandMonitor {
	best, bestD := primaryMonitor(mons), math.Inf(1)
	for _, m := range mons {
		b := m.Bounds
		dx := float64(max(b.L-x, 0, x-(b.R-1)))
		dy := float64(max(b.T-y, 0, y-(b.B-1)))
		if d := math.Hypot(dx, dy); d < bestD {
			best, bestD = m, d
		}
	}
	return best
}

// placePill is where a w×h logical-px pill goes for pos: centred on pos's x on its monitor, hanging from the top
// edge (pos.y ≤ 0.5) or standing on the bottom edge of the work area, pillMargin in. No pos, or its monitor is gone
// → the primary monitor, top-centre (where the call island shows). dragged: pos was used.
func placePill(mons []islandMonitor, pos *IslandPos, w, h, anchorH int32) (r iRect, mon islandMonitor, dragged bool) {
	mon, dragged = pillMonitor(mons, pos)
	return placeOn(mon, pos, dragged, pxAt(w, mon.DPI), pxAt(h, mon.DPI), pxAt(anchorH, mon.DPI)), mon, dragged
}

// pillMonitor is the monitor pos names, else the primary (dragged = false: the default place).
func pillMonitor(mons []islandMonitor, pos *IslandPos) (islandMonitor, bool) {
	if pos != nil {
		if mon, ok := monitorNamed(mons, pos.Monitor); ok {
			return mon, true
		}
	}
	return primaryMonitor(mons), false
}

// placeOn is placePill on a known monitor with sizes in device px (pw×ph now; ah, the expanded height, is not
// needed any more: the island always hangs from its edge).
func placeOn(mon islandMonitor, pos *IslandPos, dragged bool, pw, ph, ah int32) iRect {
	return placeAt(mon, pos, dragged, pw, ph, pxAt(pillMargin, mon.DPI))
}

// placeAt puts a pw×ph pill mg device px from the edge the island lives on (islandTop), centred on its spot.
func placeAt(mon islandMonitor, pos *IslandPos, dragged bool, pw, ph, mg int32) iRect {
	x := islandAnchorX(mon, pos, dragged) - pw/2
	y := mon.Work.T + mg
	if !islandTop(pos, dragged) {
		y = mon.Work.B - mg - ph
	}
	return iRect{x, y, x + pw, y + ph}.clampTo(mon.Work)
}

// islandTop: the island lives at the top edge of its display (the default), else at the bottom.
func islandTop(pos *IslandPos, dragged bool) bool {
	return !dragged || pos == nil || clamp01(pos.Y) <= 0.5
}

// islandAnchorX is the x of the island's centre on mon (device px).
func islandAnchorX(mon islandMonitor, pos *IslandPos, dragged bool) int32 {
	if !dragged || pos == nil {
		return mon.Work.cx()
	}
	return mon.Work.L + int32(math.Round(clamp01(pos.X)*float64(mon.Work.w())))
}

// toEdge stretches the pill r to the edge of mon it hangs from (top: the display's top; bottom: the work area's
// bottom), so the gap between that edge and the pill counts as the pill. The gap shrinks as the pill folds into its
// bar (mediaMargin), so without this a mouse resting in it was outside the open pill but inside the folding one,
// and the island opened and closed over and over.
func toEdge(r iRect, mon islandMonitor, top bool) iRect {
	if top {
		r.T = min(r.T, mon.Bounds.T)
	} else {
		r.B = max(r.B, mon.Work.B)
	}
	return r
}

const revealBand = 3 // device px: the strip at the edge where the mouse opens the island

// revealZone is where resting the mouse opens the island: a revealBand-deep strip zoneW device px wide around
// its spot — at the very top of the display (the mouse can be pushed against it), or at the bottom of the work
// area (just above a taskbar / Dock).
func revealZone(mon islandMonitor, pos *IslandPos, dragged bool, zoneW int32) iRect {
	cx := islandAnchorX(mon, pos, dragged)
	l, r := max(cx-zoneW/2, mon.Bounds.L), min(cx+zoneW-zoneW/2, mon.Bounds.R)
	if islandTop(pos, dragged) {
		return iRect{l, mon.Bounds.T, r, mon.Bounds.T + revealBand}
	}
	return iRect{l, mon.Work.B - revealBand, r, mon.Work.B}
}

// posOf is the IslandPos of a pill at r on mon — placePill's inverse: its centre's x as a fraction of the work
// area, y 0 (top edge) or 1 (bottom edge).
func posOf(r iRect, mon islandMonitor, anchorH int32) IslandPos {
	y := 0.0
	if r.cy() > mon.Work.cy() {
		y = 1
	}
	x := 0.5
	if n := mon.Work.w(); n > 0 {
		x = clamp01(float64(r.cx()-mon.Work.L) / float64(n))
	}
	return IslandPos{Monitor: mon.Name, X: x, Y: y}
}

// snapPill snaps a dropped pill (device px) to its monitor: to the nearer of the top and bottom edges (pillMargin
// in) and, within pillSnap of it, to the work area's horizontal centre; it always ends inside the work area.
func snapPill(r iRect, mon islandMonitor) iRect {
	d, mg, wk := pxAt(pillSnap, mon.DPI), pxAt(pillMargin, mon.DPI), mon.Work
	abs := func(v int32) int32 { return max(v, -v) }
	if c := wk.cx() - r.w()/2; abs(r.L-c) <= d {
		r = r.offset(c-r.L, 0)
	}
	if r.cy() <= wk.cy() {
		r = r.offset(0, wk.T+mg-r.T)
	} else {
		r = r.offset(0, wk.B-mg-r.B)
	}
	return r.clampTo(wk)
}

// withCall gives the call island priority: while it shows at call, a media pill in its way (within pillClear)
// hides and comes back at its own spot when the call ends. It never moves down out of the way: the island lives
// on its edge, and a pill pushed under the call left a bar in the middle of the screen that a drop to the top
// could not move (it was pushed straight back).
func withCall(r, call iRect, mon islandMonitor) (iRect, bool) {
	if call.empty() {
		return r, true
	}
	g := pxAt(pillClear, mon.DPI)
	if (iRect{r.L - g, r.T - g, r.R + g, r.B + g}).overlaps(call) {
		return iRect{}, false
	}
	return r, true
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0.5
	}
	return min(max(v, 0), 1)
}

// ---- album art --------------------------------------------------------------------------------------------

const (
	maxIslandArt    = 384 << 10 // data URI bytes: a cover of CoverBytes (model.MaxMediaArt is 32 KB; this is the island's own cap)
	maxIslandArtDim = 1024      // px per side
)

// decodeArt decodes a now-playing data URI (JPEG or PNG only) — size-capped before and after decoding, so a
// hostile report can't make the island allocate much. nil = no usable art.
func decodeArt(uri string) image.Image {
	var b64 string
	for _, p := range []string{"data:image/jpeg;base64,", "data:image/png;base64,"} {
		if s, ok := strings.CutPrefix(uri, p); ok {
			b64 = s
		}
	}
	if b64 == "" || len(uri) > maxIslandArt {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxIslandArtDim || cfg.Height > maxIslandArtDim {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return img
}

// artPixels scales img (centre-cropped to a square) to n×n opaque 0xRRGGBB pixels by area averaging.
func artPixels(img image.Image, n int) []uint32 {
	if img == nil || n <= 0 || n > 512 {
		return nil
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	if side <= 0 {
		return nil
	}
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	out := make([]uint32, n*n)
	for y := range n {
		sy0, sy1 := y0+y*side/n, y0+max((y+1)*side/n, y*side/n+1)
		for x := range n {
			sx0, sx1 := x0+x*side/n, x0+max((x+1)*side/n, x*side/n+1)
			var r, g, bl, cnt uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					cr, cg, cb, _ := img.At(sx, sy).RGBA()
					r, g, bl, cnt = r+uint64(cr>>8), g+uint64(cg>>8), bl+uint64(cb>>8), cnt+1
				}
			}
			out[y*n+x] = uint32(r/cnt)<<16 | uint32(g/cnt)<<8 | uint32(bl/cnt)
		}
	}
	return out
}

// mediaProgress is the playback position at now (extrapolated while playing) as 0..1; false = unknown duration.
func mediaProgress(it *MediaIslandItem, now time.Time) (float64, bool) {
	if it == nil || it.DurationMs <= 0 {
		return 0, false
	}
	return min(max(float64(mediaPos(it, now))/float64(it.DurationMs), 0), 1), true
}

// mediaPos is the playback position at now in ms (extrapolated while playing).
func mediaPos(it *MediaIslandItem, now time.Time) int64 {
	pos := it.PositionMs
	if it.Playing && !it.At.IsZero() {
		pos += max(now.Sub(it.At).Milliseconds(), 0)
	}
	return pos
}

// ---- the pending press -------------------------------------------------------------------------------------

// A pending press (GLOSSARY.md) is a press of ⏮, ⏯ or ⏭ that the island already shows but the device hasn't
// confirmed yet (docs/wayfinder/island-smoothness/SPEC.md 3.3). pressModel is its pure state; the Mac and Windows
// islands both use it (Windows since its parity port: no more spinner and toggle):
//
//	feed(now, item)        // every reading of what plays
//	press(now, button)     // a click on ⏮ ⏯ ⏭ (or a middle click: ⏯); returns the commands to start now
//	done(now, id, failed)  // a command returned; returns the device's next command to start
//	show(now)              // what the island shows: the reading with the pending presses on top
//	next(now)              // when a pending press runs out by itself
const (
	pressQuietLocal  = 2 * time.Second // this PC's players: nothing confirmed this long after the command returned → the real state
	pressQuietRemote = 6 * time.Second // a phone or another PC
	pressBackNear    = 3 * time.Second // ⏮ that restarts the track: the same track with its position back under this
)

// pressCmd is a command to send: host.Control(dev, act). id comes back in done.
type pressCmd struct {
	id       int
	dev, act string
	seen     MediaIslandItem // item originally pressed, including for a queued command
}

type pendingPress struct {
	id       int
	act      string    // model.MediaPlay / MediaPause / MediaPrevious / MediaNext
	at       time.Time // the click
	posMs    int64     // ⏯: the position shown at the click (the progress bar freezes there, or resumes from there)
	track    string    // the track shown at the click (pressTrack)
	returned time.Time // the command returned without an error (zero = it still runs)
}

type pressModel struct {
	real    *MediaIslandItem      // the last reading (nil = nothing)
	track   string                // its track
	pending []pendingPress        // the shown device's presses, oldest first
	queue   map[string][]pressCmd // per device: [0] runs, the rest wait for it to return
	seq     int
}

// pressTrack is a reading's track: a different one is a new track.
func pressTrack(it *MediaIslandItem) string {
	track := it.DeviceID + "\x00" + it.App + "\x00" + it.Title + "\x00" + it.Artist
	if runtime.GOOS == "darwin" { // Only the Shelf binds presses to the album. Late album metadata must not cancel a Windows press.
		track += "\x00" + it.Album
	}
	return track
}

func pressSkip(act string) bool { return act == model.MediaPrevious || act == model.MediaNext }

// feed takes a reading. It confirms or cancels the pending presses it answers; another device (or nothing) drops
// them from view (their commands still go through).
func (m *pressModel) feed(now time.Time, it *MediaIslandItem) {
	if it == nil || m.real == nil || it.DeviceID != m.real.DeviceID {
		m.pending = nil
	}
	if it == nil {
		m.real, m.track = nil, ""
		return
	}
	c := *it
	newTrack := m.real != nil && pressTrack(it) != m.track
	m.real, m.track = &c, pressTrack(it)
	// ⏮ ⏭: each new track confirms one, oldest first; ⏮ also by the same track back near 0 (players often restart
	// it instead of going back), read after the click.
	if i := slices.IndexFunc(m.pending, func(p pendingPress) bool { return pressSkip(p.act) }); i >= 0 {
		p := m.pending[i]
		if newTrack || p.act == model.MediaPrevious && p.track == m.track && !it.At.Before(p.at) &&
			it.PositionMs < pressBackNear.Milliseconds() {
			m.pending = slices.Delete(m.pending, i, i+1)
		}
	}
	// ⏯: a different track cancels it; the same track in a press's state confirms it and every ⏯ before it (a
	// stale reading of the old state confirms nothing).
	upto := 0 // the id of the last ⏯ this reading confirms
	for _, p := range m.pending {
		if !pressSkip(p.act) && p.track == m.track && it.Playing == (p.act == model.MediaPlay) {
			upto = p.id
		}
	}
	m.pending = slices.DeleteFunc(m.pending, func(p pendingPress) bool {
		return !pressSkip(p.act) && (p.track != m.track || p.id <= upto)
	})
}

// press is a click on button (model.MediaPrevious / MediaPlayPause / MediaNext). ⏯ sends what it shows: pause when
// it shows playing, play when paused. The command starts at once unless the device still runs an earlier one.
func (m *pressModel) press(now time.Time, button string) []pressCmd {
	shown, _ := m.show(now)
	if shown == nil {
		return nil
	}
	act := button
	if button == model.MediaPlayPause {
		act = model.MediaPlay
		if shown.Playing {
			act = model.MediaPause
		}
	}
	m.seq++
	p := pendingPress{id: m.seq, act: act, at: now, track: m.track}
	if !pressSkip(act) {
		p.posMs = mediaPos(shown, now)
	}
	m.pending = append(m.pending, p)
	if m.queue == nil {
		m.queue = map[string][]pressCmd{}
	}
	cmd := pressCmd{id: p.id, dev: shown.DeviceID, act: act, seen: *shown}
	q := m.queue[cmd.dev]
	m.queue[cmd.dev] = append(q, cmd)
	if len(q) > 0 {
		return nil
	}
	return []pressCmd{cmd}
}

// done: command id returned (failed: with an error, which snaps its press back at once). It returns the device's
// next command, which waited for this one.
func (m *pressModel) done(now time.Time, id int, failed bool) []pressCmd {
	for i, p := range m.pending {
		if p.id == id {
			if failed {
				m.pending = append(m.pending[:i], m.pending[i+1:]...)
			} else {
				m.pending[i].returned = now
			}
			break
		}
	}
	for dev, q := range m.queue {
		if len(q) == 0 || q[0].id != id {
			continue
		}
		if q = q[1:]; len(q) == 0 {
			delete(m.queue, dev)
			return nil
		}
		m.queue[dev] = q
		return q[:1:1]
	}
	return nil
}

// show is what the island shows at now: the reading with the pending presses on top, and skipping (a ⏮ or ⏭
// waits: the title, artist and art dim and the progress bar holds at 0). nil = nothing.
func (m *pressModel) show(now time.Time) (*MediaIslandItem, bool) {
	m.expire(now)
	if m.real == nil {
		return nil, false
	}
	it, skipping := *m.real, false
	for _, p := range m.pending {
		if pressSkip(p.act) {
			skipping = true
			continue
		}
		it.Playing, it.PositionMs, it.At = p.act == model.MediaPlay, p.posMs, p.at
	}
	if skipping {
		it.PositionMs, it.At = 0, time.Time{}
	}
	return &it, skipping
}

// expire drops the presses nothing confirmed within the quiet time after their command returned.
func (m *pressModel) expire(now time.Time) {
	quiet := m.quiet()
	m.pending = slices.DeleteFunc(m.pending, func(p pendingPress) bool {
		return !p.returned.IsZero() && !now.Before(p.returned.Add(quiet))
	})
}

func (m *pressModel) quiet() time.Duration {
	if m.real != nil && m.real.Local {
		return pressQuietLocal
	}
	return pressQuietRemote
}

// next is how long until a pending press runs out by itself (0 = none will).
func (m *pressModel) next(now time.Time) time.Duration {
	var d time.Duration
	for _, p := range m.pending {
		if p.returned.IsZero() {
			continue
		}
		if left := p.returned.Add(m.quiet()).Sub(now); left > 0 && (d == 0 || left < d) {
			d = left
		}
	}
	return d
}
