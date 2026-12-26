// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"cmp"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"orbit/internal/model"
)

// The pure logic of the macOS islands (pill_darwin.go draws them, mediaisland_darwin.go and callisland_darwin.go
// drive them): screen geometry in Cocoa's coordinates, which buttons show for which state, the call pills' state
// over time, the quiet island's pieces (docs/SYNC.md 2a: the settings chips, edge reveal, full screen, the call
// island's fold, the motion's plan) and the images the panels need. Untagged so its tests run on every OS; the
// names start with mx so they never clash with the Windows islands'.
//
// Geometry: AppKit puts the origin at the bottom-left of the primary screen with y going up; the shared island
// logic (mediaisland.go: placeOn, snapPill, posOf, withCall) works top-down in px. On the Mac 1 px there is 1 point
// (every islandMonitor has DPI 96) and y is flipped against the primary screen's height.

// mxFlip turns a Cocoa rect (x, y bottom-left, w, h) into a top-down iRect against the primary screen's height.
func mxFlip(x, y, w, h, primaryH float64) iRect {
	r := func(v float64) int32 { return int32(math.Round(v)) }
	return iRect{r(x), r(primaryH - (y + h)), r(x + w), r(primaryH - y)}
}

// mxUnflip is mxFlip's inverse: the Cocoa x, y, w, h of r.
func mxUnflip(r iRect, primaryH float64) (x, y, w, h float64) {
	return float64(r.L), primaryH - float64(r.B), float64(r.w()), float64(r.h())
}

// mxScreenNames names displays for IslandPos: the display's own name (NSScreen.localizedName), with its display id
// when two have the same name (two identical monitors), or "Display <id>" when it has none.
func mxScreenNames(names []string, ids []uint64) []string {
	out := make([]string, len(names))
	count := map[string]int{}
	for _, n := range names {
		count[strings.ToLower(n)]++
	}
	for i, n := range names {
		var id uint64
		if i < len(ids) {
			id = ids[i]
		}
		switch {
		case n == "":
			out[i] = fmt.Sprintf("Display %d", id)
		case count[strings.ToLower(n)] > 1:
			out[i] = fmt.Sprintf("%s (%d)", n, id)
		default:
			out[i] = n
		}
	}
	return out
}

// ---- buttons ------------------------------------------------------------------------------------------------

// Button styles.
const (
	mxNeutral = iota // round (or capsule with a title) neutral chip
	mxGreen
	mxRed
	mxClose // small round ×
	mxOn    // a toggled / selected neutral chip
	mxBig   // the media island's emphasised play / pause
)

// mxBtn is one button of a pill: Act is what it does (a Call* / model.Media* action or a local one), Symbol its SF
// Symbol, Title its text ("" = icon only), Tip its tooltip and accessibility label.
type mxBtn struct {
	Act, Symbol, Title, Tip string
	Style                   int
}

// Media island sizes (points), like the Windows island's; the card is as wide as the settings card so the two
// morph by height only.
const (
	mxMediaExpW, mxMediaExpH = mxShelfWidth, mxShelfBody
	mxMediaCmpW, mxMediaCmpH = 248, 40
	mxMediaSetW, mxMediaSetH = mxShelfWidth, mxShelfBody + mxShelfFooter
)

// The player, tools, settings and calls share one width.
func mxOpenW() int32 {
	return max(mxShelfWidth, islandWidthPx(currentIslandPrefs().Width))
}

// mxStyle is the island's look now (islanddesign.go), composed from the user's choices.
func mxStyle() islandStyle { return composeIsland(currentIslandPrefs().Look) }

// mxCardRad is the open island's bottom corners in style st (its Rad; between the resting shape's and the card's
// old corners).
func mxCardRad(st islandStyle) float64 {
	if st.Corners == CornersRound {
		return mxShelfCorner
	}
	return float64(max(st.Rad, mxNotchRad))
}

// Cards share the player and tool area (docs/SYNC.md 2c), in points.
const (
	mxCardH      = 58 // icon, title, text (and the countdown at the right)
	mxCardBtnH   = 34 // … plus its button row
	mxCardBtnY   = 56 // the buttons' top
	mxCardBtnTop = 26 // their height
	mxCardWideX  = 30 // a wide card's step track and names under its text
)

// mxCardSecH is an island card's section height: taller by its buttons when it has any.
func mxCardSecH(c IslandCard) int32 {
	h := int32(mxCardH)
	if cardWide(c) {
		h += mxCardWideX
	}
	if _, ok := cardProgress(c); ok {
		h += 6 // room under its bar
	}
	if len(c.Buttons) > 0 {
		h += mxCardBtnH
	}
	return h
}

// mxCardButtons are a card's buttons, left to right (Primary ones selected: filled with the accent). No ×: a swipe
// toward the island's edge dismisses the card.
func mxCardButtons(c IslandCard) []mxBtn {
	var out []mxBtn
	for _, b := range c.Buttons {
		l := CleanDisplay(b.Label, 24)
		btn := mxBtn{Act: "cardbtn:" + b.ID, Title: l, Tip: l}
		if b.Primary {
			btn.Style = mxOn
		}
		out = append(out, btn)
	}
	return out
}

// mxCardAct is the card button an act presses: its id ("" = dismissed); false = not a card's.
func mxCardAct(act string) (string, bool) {
	if act == "cardx" {
		return "", true
	}
	return strings.CutPrefix(act, "cardbtn:")
}

// mxScButton is a shortcut's round button in the row as it looks: its icon (armed: red; worked: a green ✓;
// failed: a red ✕; running: the island dims it under a spinner).
func mxScButton(sc IslandShortcut, look scLook) mxBtn {
	b := mxBtn{Act: "sc:" + sc.ID, Symbol: islandSymbol(sc.Icon), Tip: mxScTitle(sc)}
	if sc.Hold {
		b.Tip += " (click twice to run)"
	}
	return mxScLook(b, look)
}

// mxScMoreButton is the row's ⋯ (the shortcuts that don't fit, in a menu); it looks like the busiest of them.
func mxScMoreButton(look scLook) mxBtn {
	return mxScLook(mxBtn{Act: "sc_more", Symbol: "ellipsis", Tip: "More shortcuts"}, look)
}

func mxScLook(b mxBtn, look scLook) mxBtn {
	switch look {
	case scArmed:
		b.Style, b.Tip = mxRed, "Click again to run"
	case scOK:
		b.Style, b.Symbol = mxGreen, "checkmark"
	case scFailed:
		b.Style, b.Symbol = mxRed, "xmark"
	}
	return b
}

// mxScTitle is a shortcut in a tooltip or the ⋯ menu: "Label — Sub".
func mxScTitle(sc IslandShortcut) string {
	if s := CleanDisplay(sc.Sub, 48); s != "" {
		return scLabel(sc) + " — " + s
	}
	return scLabel(sc)
}

// mxScID is the shortcut a row button's act runs ("" = not a shortcut button).
func mxScID(act string) string {
	if id, ok := strings.CutPrefix(act, "sc:"); ok {
		return id
	}
	return ""
}

// mxMediaButtons are the media island's buttons, left to right: expanded ⏮ ⏯ ⏭ (previous / next only when the
// source supports them), compact ⏯.
func mxMediaButtons(it *MediaIslandItem, expanded bool) []mxBtn {
	play := mxBtn{Act: model.MediaPlayPause, Symbol: "play.fill", Tip: "Play", Style: mxBig}
	if it != nil && it.Playing {
		play.Symbol, play.Tip = "pause.fill", "Pause"
	}
	if !expanded {
		play.Style = mxNeutral
		return []mxBtn{play}
	}
	var out []mxBtn
	if it == nil || it.CanPrev {
		out = append(out, mxBtn{Act: model.MediaPrevious, Symbol: "backward.fill", Tip: "Previous"})
	}
	out = append(out, play)
	if it == nil || it.CanNext {
		out = append(out, mxBtn{Act: model.MediaNext, Symbol: "forward.fill", Tip: "Next"})
	}
	return out
}

// mxMediaName is what plays: the title, else the app.
func mxMediaName(it *MediaIslandItem) string {
	for _, s := range []string{it.Title, it.App} {
		if s = CleanDisplay(s, 120); s != "" {
			return s
		}
	}
	return "Unknown"
}

// mxMediaSub is the expanded pill's second line: "Artist · on Pixel 8" (Paused when paused).
func mxMediaSub(it *MediaIslandItem) string {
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

// mxAvatarColors are the avatar / art tile colours (0xRRGGBB), picked by a hash of seed.
var mxAvatarColors = []uint32{0x6366F1, 0x0EA5E9, 0x14B8A6, 0xF59E0B, 0xF43F5E, 0x8B5CF6, 0x10B981}

func mxColorFor(seed string) uint32 {
	h := 0
	for _, ch := range seed {
		h = h*31 + int(ch)
	}
	n := len(mxAvatarColors)
	return mxAvatarColors[(h%n+n)%n]
}

// mxInitial is a caller's avatar letter ("" = none: a number or an unknown caller shows a person symbol).
func mxInitial(name string) string {
	for _, r := range CleanDisplay(name, 48) {
		if unicode.IsLetter(r) {
			return string(unicode.ToUpper(r))
		}
		return ""
	}
	return ""
}

// ---- call pills ---------------------------------------------------------------------------------------------

// Call pill kinds (the Windows island's, callpopup_windows.go).
const (
	mxRinging = iota
	mxOnPhone // answering or active: calls always keep their audio on the phone
	mxEnded
	mxDial
)

const (
	mxEndedShow  = 2 * time.Second // an ended pill stays this long (longer while the mouse is on the island)
	mxCallMax    = 3               // pills at once
	mxCallGap    = 6               // points between pills
	mxCallInset  = 12              // points: the card's rows are this far in from its sides …
	mxCallBottom = 8               // … and the last one this far up from its bottom
)

// mxKind maps a call's v3 state to its pill.
func mxKind(c IslandCall) int {
	switch c.State {
	case "ringing":
		return mxRinging
	case "ended":
		return mxEnded
	}
	return mxOnPhone
}

// mxDialing is a tel: link waiting for its Call button.
type mxDialing struct {
	number string
	phones []IslandPhone
	seq    int
}

// mxDone is a finished button action ("" err = it worked).
type mxDone struct{ key, act, err string }

// mxCard is one pill; cards persist across updates (matched by key) so a call's pill keeps what the user did to it.
type mxCard struct {
	IslandCall
	key       string // "c|<phone>" live call, "e|<phone>|<n>" ended, "d|<n>" dial
	kind      int
	hidden    bool
	busy      string // action in flight
	err       string // last failed action
	wasActive bool
	declined  bool
	endedAt   time.Time
	talk      time.Duration
	dial      *mxDialing
	dialPhone int // dial: index into dial.phones
}

// mxCalls is the call island's pills over time (main thread only on the Mac).
type mxCalls struct {
	cards []mxCard
	seq   int
}

// mxWants is ShowIsland's bookkeeping: forget hidden pills whose call is gone and report whether anything should
// show (a dial prompt or a call the user didn't hide).
func mxWants(calls []IslandCall, hidden map[string]int, dialing bool) bool {
	show, live := dialing, map[string]bool{}
	for _, c := range calls {
		key := "c|" + c.PhoneID
		live[key] = true
		if _, ok := hidden[key]; !ok {
			show = true
		}
	}
	for key := range hidden {
		if !live[key] {
			delete(hidden, key)
		}
	}
	return show
}

// refresh merges the latest calls, dial prompt and finished actions into the pills. hovering keeps ended pills;
// host: an agent runs the buttons (else ended pills get no Call back). It returns the dial prompt whose call was
// placed (the caller forgets it).
func (s *mxCalls) refresh(now time.Time, calls []IslandCall, dial *mxDialing, done []mxDone, hidden map[string]int,
	hovering, host bool) (placed *mxDialing) {
	for _, d := range done {
		i := slices.IndexFunc(s.cards, func(c mxCard) bool { return c.key == d.key })
		if i < 0 {
			continue
		}
		c := &s.cards[i]
		c.busy = ""
		switch {
		case d.err != "":
			c.err = d.err
		case c.kind == mxDial || d.act == "call_back":
			c.hidden = true // the call it placed shows as its own pill
			if c.kind == mxDial {
				placed = c.dial
			}
		case d.act == CallDecline:
			c.declined = true
		}
	}
	live := map[string]bool{}
	var next []mxCard
	for _, call := range calls {
		key := "c|" + call.PhoneID
		live[key] = true
		k := mxKind(call)
		i := slices.IndexFunc(s.cards, func(c mxCard) bool { return c.key == key })
		if i < 0 {
			// a new call from the same phone replaces its ended pill
			s.cards = slices.DeleteFunc(s.cards, func(o mxCard) bool { return o.kind == mxEnded && o.PhoneID == call.PhoneID })
			next = append(next, mxCard{IslandCall: call, key: key, kind: k, wasActive: k != mxRinging})
			continue
		}
		c := s.cards[i]
		if c.kind != k {
			c.err = ""
		}
		c.IslandCall, c.kind = call, k
		c.wasActive = c.wasActive || k != mxRinging
		next = append(next, c)
	}
	for _, c := range s.cards {
		switch {
		case c.kind == mxEnded:
			if now.Sub(c.endedAt) < mxEndedShow || hovering {
				next = append(next, c)
			}
		case c.kind == mxDial:
			if dial != nil && c.dial == dial && !c.hidden {
				next = append(next, c)
			}
		case !live[c.key] && !c.hidden: // the call ended: show it ended for a moment
			s.seq++
			c.wasActive = c.wasActive || c.kind != mxRinging
			c.talk = max(now.Sub(c.Since), 0)
			c.key, c.kind, c.endedAt, c.busy, c.err = fmt.Sprintf("e|%s|%d", c.PhoneID, s.seq), mxEnded, now, "", ""
			if !host {
				c.Number = ""
			}
			next = append(next, c)
		}
	}
	if dial != nil && dial != placed && !slices.ContainsFunc(next, func(c mxCard) bool { return c.dial == dial }) &&
		!slices.ContainsFunc(s.cards, func(c mxCard) bool { return c.dial == dial }) {
		next = append([]mxCard{{key: fmt.Sprintf("d|%d", dial.seq), kind: mxDial, dial: dial,
			IslandCall: IslandCall{Number: dial.number, Caller: dial.number}}}, next...)
	}
	s.cards = next
	for i := range s.cards {
		c := &s.cards[i]
		if _, ok := hidden[c.key]; ok {
			c.hidden = true
		} else if strings.HasPrefix(c.key, "c|") {
			c.hidden = false
		}
	}
	return placed
}

// visible is the pills that show (at most mxCallMax), as indexes into cards.
func (s *mxCalls) visible() []int {
	var out []int
	for i, c := range s.cards {
		if !c.hidden && len(out) < mxCallMax {
			out = append(out, i)
		}
	}
	return out
}

// find is the card with key (nil = gone).
func (s *mxCalls) find(key string) *mxCard {
	if i := slices.IndexFunc(s.cards, func(c mxCard) bool { return c.key == key }); i >= 0 {
		return &s.cards[i]
	}
	return nil
}

// next is how long until the pills change by themselves (an ended pill expires; the call timer ticks every
// second); 0 = not by itself.
func (s *mxCalls) next(now time.Time) time.Duration {
	var d time.Duration
	want := func(w time.Duration) {
		if w > 0 && (d == 0 || w < d) {
			d = w
		}
	}
	for _, i := range s.visible() {
		c := s.cards[i]
		switch c.kind {
		case mxEnded:
			want(max(c.endedAt.Add(mxEndedShow).Sub(now), 50*time.Millisecond))
		case mxOnPhone:
			want(time.Second - time.Duration(now.Sub(c.Since).Nanoseconds()%int64(time.Second)) + 20*time.Millisecond)
		}
	}
	return d
}

// mxDialPhone is the phone a dial pill calls from.
func mxDialPhone(c *mxCard) (IslandPhone, bool) {
	if c.dial == nil || len(c.dial.phones) == 0 {
		return IslandPhone{}, false
	}
	return c.dial.phones[c.dialPhone%len(c.dial.phones)], true
}

// mxCallButtons are a pill's buttons, left to right. Calls keep their audio on the phone, so a ringing call is
// answered there. host: an agent runs the buttons (ended pills: Text, Call back).
func mxCallButtons(c *mxCard, host bool) []mxBtn {
	phone := orPhone(CleanDisplay(c.Phone, 32))
	hide := mxBtn{Act: "close", Symbol: "xmark", Tip: "Hide (the phone keeps the call)", Style: mxClose}
	hangup := mxBtn{Act: CallHangup, Symbol: "phone.down.fill", Tip: "Hang up", Style: mxRed}
	switch c.kind {
	case mxRinging:
		return []mxBtn{
			{Act: CallDecline, Symbol: "phone.down.fill", Title: "Decline", Tip: "Decline", Style: mxRed},
			{Act: CallAnswerPhone, Symbol: "phone.fill", Title: "Answer on phone", Tip: "Answer on " + phone, Style: mxGreen},
			hide,
		}
	case mxOnPhone:
		return []mxBtn{hangup, hide}
	case mxEnded:
		if host && c.Number != "" {
			return []mxBtn{
				{Act: CallText, Symbol: "message.fill", Title: "Text", Tip: "Messages on " + phone},
				{Act: "call_back", Symbol: "phone.fill", Title: "Call back", Tip: "Call back on " + phone},
			}
		}
		return nil
	case mxDial:
		call := mxBtn{Act: CallDialPhone, Symbol: "phone.fill", Title: "Call", Style: mxGreen, Tip: "Call"}
		if ph, ok := mxDialPhone(c); ok {
			call.Tip = "Call on " + orPhone(CleanDisplay(ph.Name, 32))
		}
		return []mxBtn{call, {Act: "dial_cancel", Symbol: "xmark", Tip: "Cancel", Style: mxClose}}
	}
	return nil
}

func orPhone(s string) string { return cmp.Or(s, "the phone") }

// mxBusyText is a pill's second line while an action runs (%s: the phone).
var mxBusyText = map[string]string{CallAnswerPhone: "Answering on %s…", CallDecline: "Declining…", CallHangup: "Hanging up…",
	CallDialPhone: "Calling on %s…", "call_back": "Calling…", CallText: "Opening messages…"}

// mxCallTitle is a pill's first line.
func mxCallTitle(c *mxCard) string {
	if c.kind == mxDial {
		return CleanDisplay(c.Number, 64)
	}
	if s := CleanDisplay(c.Caller, 48); s != "" {
		return s
	}
	return "Unknown caller"
}

// mxCallSub is a pill's second line at now and whether it is an error.
func mxCallSub(c *mxCard, now time.Time) (string, bool) {
	phone := orPhone(CleanDisplay(c.Phone, 32))
	if f := mxBusyText[c.busy]; c.busy != "" && f != "" {
		if strings.Contains(f, "%s") {
			return fmt.Sprintf(f, phone), false
		}
		return f, false
	}
	if c.err != "" {
		return c.err, true
	}
	timer := mxDuration(now.Sub(c.Since))
	switch c.kind {
	case mxRinging:
		return "Incoming call · " + phone, false
	case mxOnPhone:
		if c.State == "answering" {
			return "Answering on " + phone + "…", false
		}
		return timer + " · on " + phone, false
	case mxEnded:
		switch {
		case c.wasActive:
			return "Call ended · " + mxDuration(c.talk), false
		case c.declined:
			return "Declined", false
		case c.Incoming:
			return "Missed call · " + phone, false
		}
		return "Call ended", false
	case mxDial:
		if ph, ok := mxDialPhone(c); ok {
			more := ""
			if len(c.dial.phones) > 1 {
				more = " ▾"
			}
			return "Call from " + orPhone(CleanDisplay(ph.Name, 32)) + more, false
		}
	}
	return "", false
}

// mxDuration is a call timer: 02:14, 1:02:14.
func mxDuration(d time.Duration) string {
	d = max(d, 0) / time.Second
	if d >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", d/3600, d/60%60, d%60)
	}
	return fmt.Sprintf("%02d:%02d", d/60, d%60)
}

// mxPillSize is a pill's size in points (the Windows island's sizes).
func mxPillSize(c *mxCard) (w, h int32) {
	switch c.kind {
	case mxRinging:
		return 500, 64 // wider than Windows': its buttons have titles
	case mxOnPhone:
		if c.err != "" {
			return 468, 56
		}
		return 372, 48
	case mxEnded:
		return 380, 48
	}
	return 452, 56 // dial
}

// The first call shares the player or tool slot. Further calls keep their
// compact rows, and the footer never moves when a tool is selected.
func mxCallCard(t mxTuck, w int32, heights []int32, shelf bool) (r iRect, rows []iRect) {
	y := int32(0)
	for i, h := range heights {
		if i == 0 {
			h = mxShelfBody
		} else {
			y += mxCallGap
		}
		rows = append(rows, iRect{mxCallInset, y, w - mxCallInset, y + h})
		y += h
	}
	if shelf {
		y += mxShelfFooter
	} else {
		y += mxCallBottom
	}
	return mxShelfRect(t, w, y), rows
}

// ---- the quiet island (docs/SYNC.md 2a) ---------------------------------------------------------------------

// mxPrefRow is one row of the media island's settings card: its label and chips (Style mxOn = the selected one).
type mxPrefRow struct {
	Label string
	Chips []mxBtn
}

// mxSettingsRows are the settings card's chip rows for p; a chip's Act is what mxApplyPref takes. The Mac has no bar
// (SPEC 4), so no "Show the bar" chip.
func mxSettingsRows(p IslandPrefs) []mxPrefRow {
	chip := func(title, act string, on bool) mxBtn {
		b := mxBtn{Act: act, Title: title, Tip: title}
		if on {
			b.Style = mxOn
		}
		return b
	}
	onOff := func(key string, v bool) []mxBtn { return []mxBtn{chip("On", key+":1", v), chip("Off", key+":0", !v)} }
	var hide []mxBtn
	for _, n := range []int{5, 10, 15, 30} {
		hide = append(hide, chip(fmt.Sprintf("%d s", n), fmt.Sprintf("hide_after:%d", n), p.HideAfter == time.Duration(n)*time.Second))
	}
	hide = append(hide, chip("Never", "hide_after:0", p.HideAfter == 0))
	style := mxOpeningOf(p.Opening)
	var opening []mxBtn
	for _, name := range Openings {
		opening = append(opening, chip(strings.ToUpper(name[:1])+name[1:], "opening:"+name, mxOpenings[name] == style))
	}
	side := mxSideOf(p.Side)
	var position []mxBtn
	for _, name := range Sides {
		position = append(position, chip(mxSideTitles[name], "side:"+name, name == side))
	}
	return []mxPrefRow{
		{"Hide after", hide},
		{"Calls", []mxBtn{chip("Keep showing", "call_hide_after:0", p.CallHideAfter == 0),
			chip("Fold after 10 s", "call_hide_after:10", p.CallHideAfter == 10*time.Second)}},
		{"Pop up on new songs", onOff("pop_up", p.PopUp)},
		{"Open from the screen edge", onOff("reveal", p.Reveal)},
		{"Opening", opening},
		{"Position", position},
		{"Shortcuts", onOff("shortcuts", p.Shortcuts)},
	}
}

// mxApplyPref is p with a settings chip's act applied (false: act isn't a settings chip).
func mxApplyPref(p IslandPrefs, act string) (IslandPrefs, bool) {
	key, val, ok := strings.Cut(act, ":")
	if key == "side" {
		if mxSideOf(val) != val {
			return p, false
		}
		p.Side = val
		return p, true
	}
	if key == "opening" {
		if _, known := mxOpenings[val]; !known {
			return p, false
		}
		p.Opening = val
		return p, true
	}
	n, err := strconv.Atoi(val)
	if !ok || err != nil || n < 0 || n > 3600 {
		return p, false
	}
	switch key {
	case "hide_after":
		p.HideAfter = time.Duration(n) * time.Second
	case "call_hide_after":
		p.CallHideAfter = time.Duration(n) * time.Second
	case "pop_up":
		p.PopUp = n != 0
	case "reveal":
		p.Reveal = n != 0
	case "shortcuts":
		p.Shortcuts = n != 0
	default:
		return p, false
	}
	return p, true
}

// mxCallGreen is the call island's green (its folded bar, the Answer button).
func mxCallGreen(dark bool) uint32 {
	if dark {
		return 0x30D158
	}
	return 0x28C840
}

// The notch layout (SPEC 3.1, 3.2 and 4): on a display with a notch, the tucked-away island is the notch. Orbit's
// resting black shape hides behind it; first contact swells it; the card grows out of it in solid black, flush with
// the display's top, its content below the notch and only its bottom corners round.
const (
	mxNotchIn      = 2             // points: the resting shape is this far in from the notch's sides and bottom
	mxNotchRad     = 8             // the resting shape's bottom corners
	mxNotchCardRad = mxShelfCorner // the call card's bottom corners (and the most a design gives the media card: mxCardRad)
	mxSwellW       = 16            // points first contact adds to the resting shape's width …
	mxSwellH       = 4             // … and to its height
)

// mxNotchAt is the notch of a display with bounds b (top-down points), from NSScreen: the widths of
// auxiliaryTopLeftArea and auxiliaryTopRightArea (the menu bar beside the notch) and safeAreaInsets.top (its
// height). Zero: the display has no notch.
func mxNotchAt(b iRect, leftW, rightW, top float64) iRect {
	l, r, h := b.L+int32(math.Round(leftW)), b.R-int32(math.Round(rightW)), int32(math.Round(top))
	if h <= 0 || r <= l {
		return iRect{}
	}
	return iRect{l, b.T, r, b.T + h}
}

// mxNotchRest is the resting shape behind notch n, or (swell) the first-contact reaction's: wider and taller, still
// flush with the top and centred on the notch.
func mxNotchRest(n iRect, swell bool) iRect {
	r := iRect{n.L + mxNotchIn, n.T, n.R - mxNotchIn, n.B - mxNotchIn}
	if swell {
		r = iRect{r.L - mxSwellW/2, r.T, r.R + mxSwellW/2, r.B + mxSwellH}
	}
	return r
}

// mxNotchRect is the shape of a w×h layout on a display with notch n: centred on the notch, flush with the top,
// and h points below the notch (the content sits under it).
func mxNotchRect(n iRect, w, h int32) iRect {
	x := n.cx() - w/2
	return iRect{x, n.T, x + w, n.B + h}
}

// The invisible pill (SPEC 4): a display without a notch gets a notch-sized hover area at its top centre and a
// see-through resting shape under it, never zero-sized (decision 11: resting at zero size lost the open's first
// frames on the external display).
const (
	mxPillAreaW = 180 // points: the hover area's width (its height is the menu bar's)
	mxMenuBarH  = 24  // points: the menu bar's height when the display's work area doesn't show it
	mxPillW     = 120 // the resting shape's width …
	mxPillH     = 1   // … and height
)

// Sides are where on the top edge the Mac Island can sit (island.side, docs/SYNC.md 2a), in the order the settings
// show them. DefaultSide is the one a missing or unknown name means: the top centre (the notch, where there is one).
var Sides = []string{"center", "left", "right"}

const DefaultSide = "center"

// mxSideTitles are the settings card's chip titles for Sides.
var mxSideTitles = map[string]string{"center": "Centre", "left": "Left", "right": "Right"}

// mxSideOf is the side called name; a missing or unknown name is the centre.
func mxSideOf(name string) string {
	if name == "left" || name == "right" {
		return name
	}
	return DefaultSide
}

// Off-centre sides (island.side left / right): the virtual pill's centre is this far across the display (per cent of
// its width), and its hover area keeps at least mxSideNotchGap points clear of a real notch.
const (
	mxSideLeftPct  = 22
	mxSideRightPct = 78
	mxSideNotchGap = 8
)

// mxTuck is how a display holds the tucked-away Island: Area is its hover area and the notch the card grows out of
// (the real notch, or a virtual one for the invisible pill); Pill: the island doesn't sit in a real notch (the display
// has none, or the island sits off centre). Bounds is the display's (zero: unknown); whatever grows out of the notch
// stays inside it.
type mxTuck struct {
	Area   iRect
	Pill   bool
	Bounds iRect
}

// mxTuckOf is mon's tucked style for island.side side: at the centre its notch, else the invisible pill at its top
// centre, the menu bar's height. Left or right it is always the invisible pill (a notch display's too), centred at
// mxSideLeftPct / mxSideRightPct of the display's width, moved outward to clear a notch and kept inside the display.
func mxTuckOf(mon islandMonitor, side string) mxTuck {
	b := mon.Bounds
	side = mxSideOf(side)
	if side == DefaultSide && mon.Notch != (iRect{}) {
		return mxTuck{Area: mon.Notch, Bounds: b}
	}
	h := mon.Work.T - b.T
	if h <= 0 {
		h = mxMenuBarH
	}
	if side == DefaultSide {
		x := b.cx() - mxPillAreaW/2
		return mxTuck{Area: iRect{x, b.T, x + mxPillAreaW, b.T + h}, Pill: true, Bounds: b}
	}
	w := min(int32(mxPillAreaW), b.w())
	pct := int32(mxSideLeftPct)
	if side == "right" {
		pct = mxSideRightPct
	}
	x := b.L + int32(int64(b.w())*int64(pct)/100) - w/2
	if n := mon.Notch; n != (iRect{}) {
		if side == "left" && x+w > n.L-mxSideNotchGap {
			x = n.L - mxSideNotchGap - w
		}
		if side == "right" && x < n.R+mxSideNotchGap {
			x = n.R + mxSideNotchGap
		}
	}
	x = max(min(x, b.R-w), b.L)
	return mxTuck{Area: iRect{x, b.T, x + w, b.T + h}, Pill: true, Bounds: b}
}

// fit is r moved sideways inside t's display (its top kept flush), for a layout grown out of an off-centre pill near
// the display's edge; r wider than the display sticks to its left.
func (t mxTuck) fit(r iRect) iRect {
	if t.Bounds.empty() {
		return r
	}
	return r.clampTo(iRect{t.Bounds.L, r.T, t.Bounds.R, r.B})
}

// grown is a w×h layout grown out of t's notch (mxNotchRect), kept inside the display.
func (t mxTuck) grown(w, h int32) iRect { return t.fit(mxNotchRect(t.Area, w, h)) }

// rest is the resting shape (swell: first contact's; the invisible pill never swells).
func (t mxTuck) rest(swell bool) iRect {
	if !t.Pill {
		return mxNotchRest(t.Area, swell)
	}
	x := t.Area.cx() - mxPillW/2
	return iRect{x, t.Area.T, x + mxPillW, t.Area.T + mxPillH}
}

// The wings (SPEC 4, shapes): the compact pill, a waiting card and a folded call widen the notch sideways at its own
// height, with something on either side of it. Nothing hangs below the menu bar until the card opens. A display
// without a notch shows them as a small pill the menu bar's height in the design's Ink: a virtual notch with its
// wings. The media island's wings are as wide as their content needs beside the notch the display reports (the
// design's Wings at least): never a fixed bar.
const (
	mxWingsW    = 250 // points: a folded call's wings
	mxWingsSide = 40  // a wider notch still gets at least this much wing either side
	mxWingsRad  = 12  // their bottom corners
	mxWingsPad  = 12  // their content's inset from either end
	mxWingsArt  = 20  // the compact pill's album art (and the other wings' icon)
	mxWingsGap  = 20  // on a virtual notch, a wing's content stops this far short of the middle
	mxWingsText = 11  // the right wing's word or time, points
)

// What each of the media island's wings needs (points, from the notch's side or the virtual notch's gap): the art
// or an icon and the playing indicator; a waiting card's icon and its word; a timer's icon and a time like 1:02:03.
const (
	mxWingArtRoom  = 2*mxWingsPad + mxWingsArt
	mxWingWordRoom = 52
	mxWingTimeRoom = 64
	mxWingsMax     = 120 // the most a timer pill's wing grows for its words (mxMiniRoom)
)

// mxMiniRoom is what the timer pill's wings need either side (points) for its words textW wide in the right wing
// (mxMediaWingsLayout: they start 2 points into the wing and stop mxWingsPad short of its end): a time like 1:02:03
// at least, more for longer words ("Recording"). words false: even mxWingsMax isn't enough, the right wing stays
// empty and the left wing's icon alone tells what it is (never cut-off words).
func mxMiniRoom(textW int32) (room int32, words bool) {
	need := textW + 2 + mxWingsPad + 2 // 2 more: the label's own inset
	if need > mxWingsMax {
		return mxWingTimeRoom, false
	}
	return max(need, mxWingTimeRoom), true
}

// mxWingsWidth is the width of wings that show room points either side on a display tucked as t: beside a real
// notch the notch and room either side; a virtual notch (nothing hides behind it) only the room and the gap.
func mxWingsWidth(t mxTuck, room int32) int32 {
	if t.Pill {
		return 2 * (room + mxWingsGap)
	}
	return t.Area.w() + 2*room
}

// mxInkOn is the island's colour on a display tucked as t: the notch's black beside a real notch (it has to look
// like the notch), else the look's Ink — with Follows the music (or Cover) a deep shade of the art's colour while
// art shows (art: its dominant colour; 0 = none), always dark enough for the light content.
func mxInkOn(t mxTuck, st islandStyle, art uint32) uint32 {
	if !t.Pill {
		return 0x000000
	}
	if st.Tint && art != 0 {
		return mxDeepInk(art)
	}
	return st.Ink
}

// Preserve the chosen music tint on a nearly black, high contrast notch.
func mxDeepInk(c uint32) uint32 {
	body, _ := islandTint(c, true)
	return mix(body, 0x000000, 0.82)
}

// mxWingsRect is wings w wide on a display tucked as t: its notch widened sideways, centred on it, flush with the
// top, at the notch's own height. A real notch keeps mxWingsSide either side; nothing hides behind a virtual one.
func mxWingsRect(t mxTuck, w int32) iRect {
	if !t.Pill {
		w = max(w, t.Area.w()+2*mxWingsSide)
	}
	return t.grown(w, 0)
}

// mxWingRoom is how much of each side of wings w wide shows: beside a real notch the part outside it; beside a
// virtual one (nothing hides there) up to mxWingsGap short of the middle.
func mxWingRoom(t mxTuck, w int32) int32 {
	if t.Pill {
		return w/2 - mxWingsGap
	}
	return (w - t.Area.w()) / 2
}

// hover is t's hover area: the notch (or the pill's area), or while wings w wide show (w > 0) the wings (SPEC 3.1.1:
// they are part of it).
func (t mxTuck) hover(wings int32) iRect {
	if wings > 0 {
		return mxWingsRect(t, wings)
	}
	return t.Area
}

// The Mac's own timings (SPEC 6; Windows keeps islandDwell and islandLeave). Every opening style keeps them.
const (
	mxRest  = 100 * time.Millisecond // the pointer rests in the hover area this long to open the island
	mxLeave = 550 * time.Millisecond // the card (and the unfolded call island) stays this long after the pointer left
)

// mxOpening is one of the Mac's opening styles (island.opening, SPEC addendum; Windows keeps islandStretchLag and
// the design's own spring, winMotions): how the card grows open and folds closed. First contact (the swell and glow), the rest, the stay and the wings' motion are the same in
// every style.
type mxOpening struct {
	Resp  float64       // s: the open spring's response (the undamped period)
	Damp  float64       // the open spring's damping ratio
	Lag   time.Duration // an open's height trails its width (a close's width its height) by this
	Close time.Duration // the close's ease-out (plus Lag in all)
}

// Openings are the Mac Island's opening styles (island.opening, docs/SYNC.md 2a), in the order the settings show
// them. DefaultOpening is the one a missing or unknown name means, including the retired "glow" and "instant".
var Openings = []string{"classic", "swell", "bouncy", "snappy"}

const DefaultOpening = "swell"

// mxOpenings are the styles' values by name (SPEC addendum). Swell's are the spec's. Bouncy passes its end by about
// 12.6 %; Snappy is critically damped and never passes it.
var mxOpenings = map[string]mxOpening{
	"classic": {Resp: 0.38, Damp: 0.80, Lag: 60 * time.Millisecond, Close: 180 * time.Millisecond},
	"swell":   {Resp: 0.22, Damp: 0.70, Lag: 60 * time.Millisecond, Close: 170 * time.Millisecond},
	"bouncy":  {Resp: 0.32, Damp: 0.55, Lag: 60 * time.Millisecond, Close: 200 * time.Millisecond},
	"snappy":  {Resp: 0.18, Damp: 1.0, Lag: 20 * time.Millisecond, Close: 120 * time.Millisecond},
}

// mxOpeningOf is the style called name; a missing or unknown name is Swell.
func mxOpeningOf(name string) mxOpening {
	if o, ok := mxOpenings[name]; ok {
		return o
	}
	return mxOpenings[DefaultOpening]
}

// mxStyleOf is the style a motion of the island's shape moves on: o when the card is at either end (it grows open,
// or folds closed, from or into the resting shape or the wings), else Swell's (the wings appearing, going or
// changing width; the call island until it moves into the card).
func mxStyleOf(o mxOpening, fromCard, toCard bool) mxOpening {
	if fromCard || toCard {
		return o
	}
	return mxOpenings[DefaultOpening]
}

// mxInZone: (x, y) is in z.
func mxInZone(z iRect, x, y int32) bool { return x >= z.L && x < z.R && y >= z.T && y < z.B }

// mxZone is the pointer in an island's hover area (SPEC 3.1, 4), from the hover-area window's enter and exit
// events. Tucked away, the pointer has to rest there for mxRest before it counts (a timer for restLeft, then
// rested); while the card shows (a peek, the open card, a close running) it counts at once. It counts until the
// pointer leaves. The island tells its machine the pointer is on it while it is on the shape or the zone counts.
type mxZone struct {
	in     bool      // the pointer is in the hover area
	restAt time.Time // a rest runs since then (zero = none)
	open   bool      // it counts
}

// at: the pointer entered (in) or left the hover area; rest = the island is tucked away.
func (z *mxZone) at(now time.Time, in, rest bool) {
	if in == z.in {
		return
	}
	z.in = in
	switch {
	case !in:
		z.restAt, z.open = time.Time{}, false
	case rest:
		z.restAt = now
	default:
		z.open = true
	}
}

// restLeft is how long until the running rest ends (0 = none runs).
func (z *mxZone) restLeft(now time.Time) time.Duration {
	if z.restAt.IsZero() {
		return 0
	}
	return max(z.restAt.Add(mxRest).Sub(now), time.Millisecond)
}

// rested is the rest's timer: once it has run its time, still (one read of the pointer) says whether the pointer
// is still in the hover area. true: it counts now.
func (z *mxZone) rested(now time.Time, still bool) bool {
	if z.restAt.IsZero() || now.Before(z.restAt.Add(mxRest)) {
		return false
	}
	z.restAt = time.Time{}
	if !still { // it left without an exit
		z.in = false
		return false
	}
	z.open = true
	return true
}

// resting: the pointer is in the hover area and its rest runs (the notch shows its first-contact swell).
func (z *mxZone) resting() bool { return z.in && !z.restAt.IsZero() }

// on: the hover area counts as pointing at the island.
func (z *mxZone) on() bool { return z.in && z.open }

// reset forgets the pointer (the hover area went: Reveal off, full screen, the island gone).
func (z *mxZone) reset() { *z = mxZone{} }

// NSApplicationPresentationOptions that mean another app is full screen or presenting.
const (
	mxPresHideMenuBar = 1 << 3
	mxPresFullScreen  = 1 << 10
)

// mxQuiet: a full-screen app, game or presentation covers mon (docs/SYNC.md 2a: no peek, no bar, no edge). opts is
// NSApp.currentSystemPresentationOptions (the active app's), wins the on-screen normal-level windows of other apps
// (top-down points; listed = the list could be read). A window covering the whole display counts by itself; while
// the active app is full screen, one spanning the display's width and height below a notch / menu bar strip does.
func mxQuiet(opts uint64, wins []iRect, listed bool, mon islandMonitor) bool {
	full := opts&(mxPresFullScreen|mxPresHideMenuBar) != 0
	b := mon.Bounds
	for _, w := range wins {
		if w.L > b.L || w.R < b.R || w.B < b.B {
			continue
		}
		if w.T <= b.T || full && w.T <= b.T+b.h()/8 {
			return true
		}
	}
	return full && !listed // no window list: trust the options
}

// mxSwipeOffset is how far a card follows a swipe of d points toward its edge: right under the mouse.
func mxSwipeOffset(d int32) int32 { return d }

// mxSwipeAlpha is the card's opacity a swipe of d points toward its edge leaves it (h = its height, swipeFade).
func mxSwipeAlpha(d, h int32) float64 { return swipeFade(d, h) }

// ---- the call island's fold ------------------------------------------------------------------------------------

// mxFold is when the call island folds into its green bar (docs/SYNC.md 2a): callHideAfter after the calls last
// changed meaningfully, unless the mouse is on it (or rests at its edge); it refolds mxLeave after the mouse
// left.
type mxFold struct {
	sig    string    // the calls at the last meaningful change (mxFoldSig)
	since  time.Time // when they changed
	hover  bool
	leftAt time.Time
}

// see records the calls' signature (a new one restarts the countdown).
func (f *mxFold) see(now time.Time, sig string) {
	if sig != f.sig {
		f.sig, f.since = sig, now
	}
}

// pointer: the mouse is on the island or rests at its edge (on), or neither.
func (f *mxFold) pointer(now time.Time, on bool) {
	if on == f.hover {
		return
	}
	f.hover = on
	if !on {
		f.leftAt = now
	}
}

// folded: the island shows as its bar at now. can = the pills may fold (mxCanFold); after = callHideAfter.
func (f *mxFold) folded(now time.Time, after time.Duration, can bool) bool {
	if !can || after <= 0 || f.hover || now.Before(f.since.Add(after)) {
		return false
	}
	return f.leftAt.IsZero() || !now.Before(f.leftAt.Add(mxLeave))
}

// next is how long until folded may change by itself (0 = not by itself).
func (f *mxFold) next(now time.Time, after time.Duration, can bool) time.Duration {
	if !can || after <= 0 || f.hover {
		return 0
	}
	var d time.Duration
	for _, t := range []time.Time{f.since.Add(after), f.leftAt.Add(mxLeave)} {
		if w := t.Sub(now); w > 0 && w > d {
			d = w // both must have passed
		}
	}
	return d
}

// mxFoldSig is what a meaningful change of the visible pills is: a call added or gone, its state or a failed action.
func mxFoldSig(cards []mxCard, vis []int) string {
	var b strings.Builder
	for _, i := range vis {
		c := &cards[i]
		fmt.Fprintf(&b, "%s|%d|%s|%q;", c.key, c.kind, c.State, c.err)
	}
	return b.String()
}

// mxCanFold: the visible pills may fold — never an ended pill or a dial prompt.
func mxCanFold(cards []mxCard, vis []int) bool {
	for _, i := range vis {
		if k := cards[i].kind; k == mxEnded || k == mxDial {
			return false
		}
	}
	return len(vis) > 0
}

// mxCallStay is which displays the call shows on (SPEC 4): every display while it rings, then only the one the
// pointer was on when it was answered, declined or folded, which it stays on (another when that display goes).
type mxCallStay struct{ name string }

// where is the names of the displays the call shows on: all of names while it shows everywhere (all), else the one it
// stays on, picked from pointer (the pointer's display) when it has none yet.
func (s *mxCallStay) where(all bool, names []string, pointer string) []string {
	if all {
		s.name = ""
		return names
	}
	if s.name == "" || !slices.Contains(names, s.name) {
		s.name = pointer
	}
	return []string{s.name}
}

// mxCallEverywhere: the call shows on every display, because a visible pill rings and the island isn't folded.
func mxCallEverywhere(cards []mxCard, vis []int, folded bool) bool {
	return !folded && slices.ContainsFunc(vis, func(i int) bool { return cards[i].kind == mxRinging })
}

// mxCallShow is what of the call a display shows.
type mxCallShow int

const (
	mxCallShowsNone  mxCallShow = iota // nothing: the media island has the display
	mxCallShowsCard                    // the call's card
	mxCallShowsWings                   // the folded call's wings
)

// mxCallShowOn is what a display shows of the call: on = the call is on it (mxCallStay); quiet = a full-screen app
// covers it, where the card still shows (ringing or answered, SPEC 4) but the wings hide until full screen ends.
func mxCallShowOn(on, folded, quiet bool) mxCallShow {
	switch {
	case !on || folded && quiet:
		return mxCallShowsNone
	case folded:
		return mxCallShowsWings
	}
	return mxCallShowsCard
}

// mxCallWingsText is the folded call's right wing: the call time, or "Call" while it still rings.
func mxCallWingsText(c *mxCard, now time.Time) string {
	if c.kind == mxRinging || c.Since.IsZero() {
		return "Call" // a short word: the wing beside the notch has room for about 35 points
	}
	return mxDuration(now.Sub(c.Since))
}

// ---- the motion ----------------------------------------------------------------------------------------------

// The islands' motion (docs/wayfinder/island-smoothness/SPEC.md 3.2 and 6). Core Animation runs it inside a window
// that keeps its size (pill_darwin.go); this is its plan in plain numbers, so the curves are tested on every OS and
// the window code only hands them to CASpringAnimation and CABasicAnimation. A motion takes the island's clip from
// one mxShape to another: the width and x follow one curve, the height, y and corner radius another, so one side can
// trail the other by the opening style's Lag. An open (mxMotionOpen) is the style's spring, the width first; a close
// (mxMotionClose) is its short ease-out, the height first, and keeps the old size on screen until it ends
// (pill_darwin.go).
const (
	mxSwellDamp   = 0.55 // the first-contact swell's damping ratio, in every opening style
	mxSwellResp   = 0.22 // … and its response (the undamped period), seconds
	mxGlowFor     = 0.09 // s: the swell's glow comes and goes this fast
	mxGlowAlpha   = 0.12 // … to white at this opacity
	mxSettle      = 0.5  // points: a spring has settled once it stays this close to its end
	mxFadeInAt    = 0.06 // s: an open's new content fades in from here (the old is gone by then)
	mxFadeInTo    = 0.22 // … to here
	mxFadeOutPart = 0.6  // a close's content fades out over this part of it
	mxEnvShadow   = 24   // points of window around the shapes for their shadow (plus mxEnvOver)
	mxPulseAlpha  = 0.45 // a ringing folded call's bar pulses down to this
	mxPulsePeriod = 0.9  // seconds each way
)

// mxEnvOver is the part of a shape's size its window leaves around it for the bounciest open's overshoot (Bouncy's,
// about 12.6 %), so no style's spring is clipped.
var mxEnvOver = func() float64 {
	o := mxOvershoot(mxSwellDamp)
	for _, s := range mxOpenings {
		o = max(o, mxOvershoot(s.Damp))
	}
	return o
}()

// mxOvershoot is how far a spring of damping ratio zeta passes its end, as a part of its distance (none from 1 on).
func mxOvershoot(zeta float64) float64 {
	if zeta >= 1 {
		return 0
	}
	return math.Exp(-math.Pi * zeta / math.Sqrt(1-zeta*zeta))
}

// mxCloseEase is the close's cubic ease-out, as CAMediaTimingFunction control points.
var mxCloseEase = [4]float64{0.215, 0.61, 0.355, 1}

// mxMotion is the kind of a motion.
type mxMotion int

const (
	mxMotionOpen  mxMotion = iota // the spring: growing, or moving
	mxMotionClose                 // the ease-out: shrinking
	mxMotionSwell                 // the notch's first-contact reaction and its spring back: a bouncier spring, no lag
)

// mxShape is a shape of the island's clip: its rectangle (top-down points) and corner radius.
type mxShape struct{ X, Y, W, H, Rad float64 }

// mxShapeOf is r with corner radius rad.
func mxShapeOf(r iRect, rad float64) mxShape {
	return mxShape{float64(r.L), float64(r.T), float64(r.w()), float64(r.h()), rad}
}

// rect is s rounded out to whole points.
func (s mxShape) rect() iRect {
	return iRect{int32(math.Floor(s.X)), int32(math.Floor(s.Y)), int32(math.Ceil(s.X + s.W)), int32(math.Ceil(s.Y + s.H))}
}

// mxInShape: (x, y) is on s, outside its rounded corners. flush: only its bottom corners round (the notch layout).
func mxInShape(s mxShape, flush bool, x, y float64) bool {
	if x < s.X || x >= s.X+s.W || y < s.Y || y >= s.Y+s.H {
		return false
	}
	r := min(s.Rad, s.W/2, s.H/2)
	top := s.Y + r
	if flush {
		top = s.Y
	}
	cx, cy := min(max(x, s.X+r), s.X+s.W-r), min(max(y, top), s.Y+s.H-r)
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
}

// mxCASpring is CASpringAnimation's stiffness and damping (mass 1) for a spring of damping ratio zeta and response
// (seconds).
func mxCASpring(zeta, response float64) (stiffness, damping float64) {
	w := 2 * math.Pi / response
	return w * w, 2 * zeta * w
}

// mxCurve is one side's timing in a motion, Delay seconds after the motion starts.
type mxCurve struct {
	Kind  mxMotion
	Delay float64
	V0    float64 // a spring's speed at its start: the part of its distance per second (initialVelocity)
	Zeta  float64 // a spring's damping ratio …
	Resp  float64 // … and response (seconds)
	Ease  float64 // a close's ease-out, seconds
}

// spring is the curve's damping ratio and response (seconds), for mxCASpring.
func (c mxCurve) spring() (zeta, response float64) { return c.Zeta, c.Resp }

// at is how far along the curve is (0 → 1; a spring passes 1) t seconds into the motion, and its speed (per second).
func (c mxCurve) at(t float64) (p, v float64) {
	t -= c.Delay
	if t <= 0 {
		return 0, c.V0
	}
	if c.Kind == mxMotionClose {
		d := c.Ease
		if t >= d {
			return 1, 0
		}
		y, dy := mxBezier(mxCloseEase, t/d)
		return y, dy / d
	}
	return mxSpringAt(t, c.Zeta, c.Resp, c.V0)
}

// mxSpringAt is a damped spring (zeta ≤ 1, response seconds) t seconds after it left 0 for 1 at speed v0: where it
// is and how fast it goes. It is the curve CASpringAnimation draws for mxCASpring's values. At zeta = 1 (critically
// damped) it is 1 - (1 + (ω - v0)·t)·e^(-ωt).
func mxSpringAt(t, zeta, response, v0 float64) (p, v float64) {
	w := 2 * math.Pi / response
	if zeta == 1 {
		b, e := w-v0, math.Exp(-w*t)
		return 1 - (1+b*t)*e, e * (v0 + w*b*t)
	}
	a, wd := zeta*w, w*math.Sqrt(1-zeta*zeta)
	b := (v0 - a) / wd
	e, cs, sn := math.Exp(-a*t), math.Cos(wd*t), math.Sin(wd*t)
	return 1 - e*(cs-b*sn), e * (v0*cs + (wd-a*b)*sn)
}

// mxBezier is a CSS-style cubic Bézier timing curve (control points c, from (0, 0) to (1, 1)) at time x: its value
// and slope.
func mxBezier(c [4]float64, x float64) (y, dy float64) {
	x = min(max(x, 0), 1)
	f := func(s, p1, p2 float64) float64 { return 3*(1-s)*(1-s)*s*p1 + 3*(1-s)*s*s*p2 + s*s*s }
	df := func(s, p1, p2 float64) float64 { return 3*(1-s)*(1-s)*p1 + 6*(1-s)*s*(p2-p1) + 3*s*s*(1-p2) }
	lo, hi, s := 0.0, 1.0, x
	for range 40 { // bisection on x(s), which only rises
		if f(s, c[0], c[2]) < x {
			lo = s
		} else {
			hi = s
		}
		s = (lo + hi) / 2
	}
	dx := df(s, c[0], c[2])
	if dx <= 0 {
		return f(s, c[1], c[3]), 0
	}
	return f(s, c[1], c[3]), df(s, c[1], c[3]) / dx
}

// mxPlan is one motion of the clip: X and W follow W, Y, H and Rad follow H.
type mxPlan struct {
	Kind     mxMotion
	From, To mxShape
	W, H     mxCurve
}

// mxPlanFor plans a motion of kind from from (the shape on screen now), moving at vel (points per second for each
// field: the motion it interrupts, zero at rest), to to, in opening style o: its spring, ease-out and lag (the
// swell's spring is the same in every style). An open's height (a close's width) trails the other side by o.Lag,
// unless it is already moving or the other side has nowhere to go. A spring keeps the speed it interrupts; a close
// starts from rest.
func mxPlanFor(kind mxMotion, from, to, vel mxShape, o mxOpening) mxPlan {
	c := mxCurve{Kind: kind, Zeta: o.Damp, Resp: o.Resp, Ease: o.Close.Seconds()}
	if kind == mxMotionSwell {
		c.Zeta, c.Resp = mxSwellDamp, mxSwellResp
	}
	pl := mxPlan{Kind: kind, From: from, To: to, W: c, H: c}
	v0 := func(v1, d1, v2, d2 float64) float64 {
		switch {
		case math.Abs(d1) >= mxSettle:
			return v1 / d1
		case math.Abs(d2) >= mxSettle:
			return v2 / d2
		}
		return 0
	}
	if kind != mxMotionClose {
		pl.W.V0 = v0(vel.W, to.W-from.W, vel.X, to.X-from.X)
		pl.H.V0 = v0(vel.H, to.H-from.H, vel.Y, to.Y-from.Y)
	}
	moving := func(a, b float64) bool { return math.Abs(a) > 1 || math.Abs(b) > 1 }
	goes := func(a, b float64) bool { return math.Abs(a) >= mxSettle || math.Abs(b) >= mxSettle }
	lag := o.Lag.Seconds()
	switch {
	case kind == mxMotionOpen && goes(to.W-from.W, to.X-from.X) && !moving(vel.H, vel.Y):
		pl.H.Delay = lag
	case kind == mxMotionClose && goes(to.H-from.H, to.Y-from.Y) && !moving(vel.W, vel.X):
		pl.W.Delay = lag
	}
	return pl
}

// At is the shape t seconds into the motion (its end once it is over).
func (pl mxPlan) At(t float64) mxShape {
	if t >= pl.Dur() {
		return pl.To
	}
	pw, _ := pl.W.at(t)
	ph, _ := pl.H.at(t)
	f, o := pl.From, pl.To
	return mxShape{mxLerp(f.X, o.X, pw), mxLerp(f.Y, o.Y, ph), mxLerp(f.W, o.W, pw), mxLerp(f.H, o.H, ph),
		max(mxLerp(f.Rad, o.Rad, ph), 0)}
}

// Velocity is how fast each field of the shape changes t seconds into the motion (points per second).
func (pl mxPlan) Velocity(t float64) mxShape {
	if t >= pl.Dur() {
		return mxShape{}
	}
	_, vw := pl.W.at(t)
	_, vh := pl.H.at(t)
	f, o := pl.From, pl.To
	return mxShape{(o.X - f.X) * vw, (o.Y - f.Y) * vh, (o.W - f.W) * vw, (o.H - f.H) * vh, (o.Rad - f.Rad) * vh}
}

// Dur is how long the motion runs: a close its ease-out after its delay, a spring until every side stays within
// mxSettle of its end.
func (pl mxPlan) Dur() float64 {
	f, o := pl.From, pl.To
	if pl.Kind == mxMotionClose {
		return max(pl.W.Delay, pl.H.Delay) + pl.W.Ease
	}
	settle := func(c mxCurve, dists ...float64) float64 {
		d := 0.0
		for _, x := range dists {
			d = max(d, math.Abs(x))
		}
		last := 0.0
		for ms := 0; ms <= 3000; ms++ {
			t := float64(ms) / 1000
			if p, _ := c.at(c.Delay + t); math.Abs(1-p)*d > mxSettle {
				last = t
			}
		}
		return c.Delay + last + 0.001
	}
	return max(settle(pl.W, o.X-f.X, o.W-f.W), settle(pl.H, o.Y-f.Y, o.H-f.H, o.Rad-f.Rad))
}

// Fades is when the content fades during the motion (seconds from its start): the old layout out, the new one in.
// An open brings the new content in from 60 to 220 ms; a close takes the old out over its first 60 %; a swell
// changes no content, and its glow (a fill) takes mxGlowFor. The fills fade from the start to inAt + inFor.
func (pl mxPlan) Fades() (outAt, outFor, inAt, inFor float64) {
	if pl.Kind == mxMotionSwell {
		return 0, mxGlowFor, 0, mxGlowFor
	}
	if pl.Kind == mxMotionClose {
		d := pl.Dur()
		return 0, d * mxFadeOutPart, d * mxFadeOutPart, d * (1 - mxFadeOutPart)
	}
	return 0, mxFadeInAt, mxFadeInAt, mxFadeInTo - mxFadeInAt
}

// ---- content follows its edge -----------------------------------------------------------------------------------

// mxEdge is the side of the shape an element of a layout rides during a motion (SPEC addendum): content
// stays pinned to the shape's top, and each element moves with the edge it sits by, so a card growing out of the
// notch carries its controls out to the right and its art out to the left. At rest everything is where the layout
// put it.
type mxEdge int

const (
	mxEdgeLeft    mxEdge = iota // the left half: it keeps its distance to the left edge
	mxEdgeRight                 // the right half: … to the right edge
	mxEdgeStretch               // a plain view across most of the width: both edges, so it gets wider or narrower
	mxEdgeCentre                // centred on the middle: it stays centred
)

// mxEdgeOf is the edge an element at x, w wide, rides in a parent laid out in points wide. plain: it draws nothing
// that a new width would distort (a box, a colour, the hit view), so it may stretch; text and images never do.
func mxEdgeOf(x, w, in float64, plain bool) mxEdge {
	mid := in / 2
	if x < mid && x+w > mid { // across the middle
		if plain && w >= mid {
			return mxEdgeStretch
		}
		if math.Abs(x-(in-x-w)) <= 1 {
			return mxEdgeCentre
		}
	}
	if x+w/2 < mid {
		return mxEdgeLeft
	}
	return mxEdgeRight
}

// mxEdgeAt is where an element laid out at x, w wide, on edge e, is in a parent dw points wider than its layout
// (narrower when dw < 0): its x and width. It is linear in dw, so an animation between two widths' values on the
// shape's width curve keeps it on its edge all the way.
func mxEdgeAt(e mxEdge, x, w, dw float64) (float64, float64) {
	switch e {
	case mxEdgeRight:
		return x + dw, w
	case mxEdgeCentre:
		return x + dw/2, w
	case mxEdgeStretch:
		return x, max(w+dw, 0)
	}
	return x, w
}

// mxEnvelope is the frame (top-down points) of an island's window that holds shapes with room for their shadow and
// the spring's overshoot: inside the display mon, and reaching its nearer top or bottom edge, so a card swiped off
// that edge leaves through it.
func mxEnvelope(mon iRect, shapes ...iRect) iRect {
	if len(shapes) == 0 {
		return iRect{}
	}
	u := shapes[0]
	for _, s := range shapes[1:] {
		u = iRect{min(u.L, s.L), min(u.T, s.T), max(u.R, s.R), max(u.B, s.B)}
	}
	px := int32(mxEnvShadow + math.Ceil(mxEnvOver*float64(u.w())))
	py := int32(mxEnvShadow + math.Ceil(mxEnvOver*float64(u.h())))
	e := iRect{u.L - px, u.T - py, u.R + px, u.B + py}
	if u.T-mon.T <= mon.B-u.B {
		e.T = mon.T
	} else {
		e.B = mon.B
	}
	return iRect{max(e.L, mon.L), max(e.T, mon.T), min(e.R, mon.R), min(e.B, mon.B)}
}

// mxHolds: an island's window at env, on display mon, already holds shapes (mxEnvelope's room around them): it
// needn't move or change size for them.
func mxHolds(env, mon iRect, shapes ...iRect) bool {
	in := func(o, i iRect) bool { return i.L >= o.L && i.T >= o.T && i.R <= o.R && i.B <= o.B }
	return in(mon, env) && in(env, mxEnvelope(mon, shapes...))
}

// mxLerp is a + (b-a)·s.
func mxLerp(a, b, s float64) float64 { return a + (b-a)*s }

// ---- the progress bar ----------------------------------------------------------------------------------------

// The card's progress bar is one linear Core Animation run to the end of the track (docs/wayfinder/island-smoothness/
// SPEC.md 3.5). mxBarRun plans it on each new reading; pill_darwin.go's caBar runs it.
const (
	mxBarSnap  = time.Second            // a correction this far off or more jumps; under it the bar glides
	mxBarGlide = 250 * time.Millisecond // how long a glide takes to reach the new spot
)

// mxBarKey is a point of the bar's run: the fill at F (0..1 of the track) T after now.
type mxBarKey struct {
	T time.Duration
	F float64
}

// mxBar is where the bar goes from now: straight lines between its keys, then it holds at the last one. One key =
// it stands still there. Glide: it moves from where it is to a new spot (a small correction).
type mxBar struct {
	Keys  []mxBarKey
	Glide bool
}

// mxBarRun plans the bar from now. shown is the fill on screen now as a part of the track (< 0 = a new bar, nothing
// shown yet), it the reading the island shows (the pending presses on top) and skipping a pending ⏮ or ⏭, which
// holds it at 0. No reading or no duration: no bar (nil keys).
func mxBarRun(shown float64, it *MediaIslandItem, skipping bool, now time.Time) mxBar {
	if it == nil || it.DurationMs <= 0 {
		return mxBar{}
	}
	if skipping {
		return mxBar{Keys: []mxBarKey{{0, 0}}}
	}
	dur := time.Duration(it.DurationMs) * time.Millisecond
	f, _ := mediaProgress(it, now)
	at := func(d time.Duration) float64 { return min(f+float64(d)/float64(dur), 1) }
	rem := time.Duration(0) // the play time left (0 = it stands still)
	if it.Playing && !it.At.IsZero() {
		rem = time.Duration(it.DurationMs-mediaPos(it, now)) * time.Millisecond
	}
	off := time.Duration(math.Abs(shown-f) * float64(dur))
	if shown < 0 || off >= mxBarSnap || off == 0 { // jump (or it is there already)
		if rem <= 0 {
			return mxBar{Keys: []mxBarKey{{0, f}}}
		}
		return mxBar{Keys: []mxBarKey{{0, f}, {rem, 1}}}
	}
	switch { // glide
	case rem <= 0:
		return mxBar{Keys: []mxBarKey{{0, shown}, {mxBarGlide, f}}, Glide: true}
	case rem <= mxBarGlide:
		return mxBar{Keys: []mxBarKey{{0, shown}, {rem, 1}}, Glide: true}
	}
	return mxBar{Keys: []mxBarKey{{0, shown}, {mxBarGlide, at(mxBarGlide)}, {rem, 1}}, Glide: true}
}

// mxBarWidth is the fill's width at part f of a track w points long and h tall: from the round dot (h) at 0 to the
// whole track at 1, so its ends stay round.
func mxBarWidth(f, w, h float64) float64 { return h + (w-h)*min(max(f, 0), 1) }

// mxBarPart is the part of the track a fill width points wide shows (mxBarWidth's inverse).
func mxBarPart(width, w, h float64) float64 {
	if w <= h {
		return 0
	}
	return min(max((width-h)/(w-h), 0), 1)
}

// ---- images ----------------------------------------------------------------------------------------------

// mxArtPNG re-encodes decoded album art (decodeArt: size-capped JPEG / PNG) as an n×n PNG, so AppKit's image
// decoders never see the bytes a device sent.
func mxArtPNG(img image.Image, n int) []byte {
	px := artPixels(img, n)
	if px == nil {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, n, n))
	for i, p := range px {
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	var b bytes.Buffer
	if png.Encode(&b, out) != nil {
		return nil
	}
	return b.Bytes()
}

// A press on the card that moves (SPEC 4: no dragging on the Mac, only the swipe up that tucks it away).
type mxMove int

const (
	mxMoveNone  mxMove = iota // within mxDragSlop: still a click
	mxMoveSwipe               // mostly up: the card follows and tucks away when let go far or fast enough
	mxMoveStray               // any other way: nothing happens, and letting go is no click
)

const mxDragSlop = 4 // points the pointer moves before a press is no longer a click

// mxPressMove is what a press that has moved dx, dy points (y down) from where it went down is.
func mxPressMove(dx, dy int32) mxMove {
	ax, ay := max(dx, -dx), max(dy, -dy)
	switch {
	case ax <= mxDragSlop && ay <= mxDragSlop:
		return mxMoveNone
	case ay >= ax && swipeToward(dy, true) > 0:
		return mxMoveSwipe
	}
	return mxMoveStray
}
