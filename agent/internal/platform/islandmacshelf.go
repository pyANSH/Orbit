// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// Shelf geometry is in screen points. Only the header can overlap the camera
// row. Every tool, including the idle player, gets the same body and footer.
const (
	mxShelfWidth   = 430
	mxShelfHUD     = 35
	mxShelfBody    = 136
	mxShelfFooter  = 72
	mxShelfPad     = 20
	mxShelfArt     = 88
	mxShelfCorner  = 28
	mxShelfCompact = 224
)

type mxTool string

const (
	mxHome      mxTool = ""
	mxDictate   mxTool = "Dictate"
	mxRecord    mxTool = "Record"
	mxSend      mxTool = "Send file"
	mxDevices   mxTool = "Devices"
	mxShortcuts mxTool = "Shortcuts"
)

var mxTools = [...]struct {
	tool mxTool
	icon string
}{
	{mxDictate, "mic"},
	{mxRecord, "record.circle"},
	{mxSend, "paperplane"},
	{mxDevices, "macbook.and.iphone"},
	{mxShortcuts, "square.grid.2x2"},
}

// A tab is navigation only. Capture belongs to the host. Leaving the Send
// tab keeps a selection until the island closes, but never sends it.
type mxShelfNav struct {
	tool        mxTool
	front       string // first card in Home's order, before Record brings a question forward
	parked      string // card available from the header while the player is showing
	page        int
	files       []string
	picker      *mxFilePicker
	soundFailed string // device whose routing change could not be saved
}

// A pending open panel belongs to the selection that opened it. Revoking
// file access also invalidates a completion already queued by AppKit.
type mxFilePicker struct{ cancel func() }

func (n *mxShelfNav) clearFiles() bool {
	n.files = nil
	if n.picker == nil {
		return false
	}
	panel := n.picker
	n.picker = nil
	panel.cancel()
	return true
}

func mxSendAllowed(p IslandPrefs, plain bool) bool {
	return p.On && !plain && p.SendBlocked == ""
}

func (n *mxShelfNav) setFront(id string) {
	n.front = id
	if n.parked != id {
		n.parked = ""
	}
}

func (n *mxShelfNav) selectTool(tool mxTool) {
	if n.tool == tool {
		n.parked = n.front
		tool = mxHome
	}
	n.tool, n.page, n.soundFailed = tool, 0, ""
}

// Revalidate the recipient at release. A cancelled drag, a stale target
// or a closed pane leaves the selection alone.
func (n *mxShelfNav) delivery(id string, targets []IslandDevice, paths []string) []string {
	if n.tool != mxSend || n.picker != nil || id == "" || len(paths) == 0 || !slices.ContainsFunc(targets, func(d IslandDevice) bool { return d.ID == id }) {
		return nil
	}
	n.files = nil
	return slices.Clone(paths)
}

func mxHeaderH(t mxTuck) int32 { return max(mxShelfHUD, t.Area.h()) }

func mxShelfRect(t mxTuck, w, h int32) iRect {
	return t.grown(w, h+mxHeaderH(t)-t.Area.h())
}

// Header coordinates are local to the fitted panel. On a side-aligned
// Shelf the camera can cover the start or end of the row.
type mxShelfHeader struct {
	start, end int32 // space for the label and its hit target
	x, limit   int32 // buttons pack towards the camera from the right
}

func mxShelfHeaderRoom(t mxTuck, notch iRect, w int32) mxShelfHeader {
	h := mxShelfHeader{end: w/2 - 4, x: w - 16}
	r := mxShelfRect(t, w, 0)
	if !notch.empty() && notch.R > r.L && notch.L < r.R {
		left, right := notch.L-r.L-5, notch.R-r.L+5
		switch {
		case t.Pill && notch.cx() < t.Area.cx():
			h.start, h.end = right, (right+w)/2-4
		case t.Pill:
			h.x, h.end = min(h.x, left), left/2-4
		default:
			h.end, h.limit = min(h.end, left), right
		}
	}
	return h
}

// If the right wing fills up, place the next button beside the label.
func (h *mxShelfHeader) button(size, gap int32) int32 {
	if h.x-size < h.limit {
		h.x, h.limit = h.end, 0
	}
	x := h.x - size
	h.x, h.end = x-gap, min(h.end, x-4)
	return x
}

// Five contiguous, equally spaced targets. Rounding the boundaries instead
// of the width keeps both outside margins equal at every supported width.
func mxShelfKeys(w, y int32) (frames [len(mxTools)]iRect) {
	const inset, gap, count = mxShelfPad - 3, 4, int32(len(mxTools))
	step := w - 2*inset + gap
	for i := range frames {
		x := int32(i)
		frames[i] = iRect{inset + x*step/count, y + 10, inset + (x+1)*step/count - gap, y + 58}
	}
	return
}

// The screen edge is a passive tracking area, independent of the old bar
// design. A timed peek folds to the playing indicators. Explicit collapse
// suppresses those for this play-start, even on a fresh device reading.
func mxShelfPhase(m *mediaMachine, now time.Time, closed bool) islandPhase {
	phase := m.phase(now)
	if !m.prefs.On || m.quiet || islandPlain() {
		return phase
	}
	if closed && !m.steady && (phase == phaseWaiting || phase == phaseMini) {
		return phaseHidden
	}
	if phase == phaseHidden && m.has && m.playing && m.start != m.dismissed {
		return phaseCompact
	}
	return phase
}

// Meeting and dictation controls live in their own tools. Keep the server's
// ordering and priority for everything else, including consent and replies.
func mxShelfCards(cards []IslandCard) (shown []IslandCard, dict, meeting *IslandCard) {
	for i := range cards {
		c := &cards[i]
		if c.Quiet {
			switch c.ID {
			case "dictate-controls":
				dict = c
				continue
			case "voice-meeting-controls":
				meeting = c
				continue
			}
		}
		shown = append(shown, *c)
	}
	return
}

// A call can own the only display. Keep its consent question reachable
// even if a private card precedes it. Shared is the server's explicit
// authorization to show this card during screen sharing.
func mxCallConsent(cards []IslandCard, enabled bool) *IslandCard {
	if enabled {
		for i, c := range cards {
			if c.ID == "voice-record" && c.Shared && cardAnswer(c) {
				return &cards[i]
			}
		}
	}
	return nil
}

const (
	mxCapturePicker = "voice-record-shots"  // Change, then window or screen
	mxWindowPicker  = "voice-record-window" // automatic source is ambiguous
)

func mxPictureChoice(c IslandCard) bool {
	return c.ID == mxCapturePicker || c.ID == mxWindowPicker
}

// The server may place an alert ahead of either recording question. A request
// to change the pictured window is private, even if a call owns the display.
func mxRecordingPrompt(cards []IslandCard, seen IslandListen, enabled, plain bool) *IslandCard {
	if !enabled {
		return nil
	}
	if c := mxCallConsent(cards, true); c != nil {
		return c
	}
	if !plain && seen.Meeting && seen.Rec && !seen.MeetingSince.IsZero() {
		for _, id := range []string{mxCapturePicker, mxWindowPicker} {
			for i, c := range cards {
				if c.ID == id && !c.Shared && c.MeetingSince == seen.MeetingSince {
					return &cards[i]
				}
			}
		}
	}
	return nil
}

// Only the Record tab changes the order of this private display snapshot.
// Home keeps its priority order. A stale picker is never a generic card.
func (n *mxShelfNav) orderCards(cards []IslandCard, prompt *IslandCard) []IslandCard {
	id := ""
	if prompt != nil {
		id = prompt.ID
	}
	cards = slices.DeleteFunc(cards, func(c IslandCard) bool { return mxPictureChoice(c) && id != c.ID })
	if len(cards) > 0 {
		n.setFront(cards[0].ID)
	} else {
		n.setFront("")
	}
	if id != "" && n.tool == mxRecord {
		for i, c := range cards {
			if c.ID == id {
				cards[0], cards[i] = cards[i], cards[0]
				break
			}
		}
	}
	return cards
}

// The meeting's post-expiry Record button starts capture. Dispatch it through
// the guarded session callback, never through a reused quiet-card ID.
func mxMeetingExtra(l IslandListen, c IslandCard, b IslandButton) (label, action string) {
	if !l.Meeting || l.MeetingSince.IsZero() || l.MeetingSince != c.MeetingSince {
		return "", ""
	}
	switch b.ID {
	case "copy", "change":
		return b.Label, b.ID
	case "record":
		if l.Asking && !l.Rec {
			return "Start recording", ListenRecordStart
		}
	}
	return "", ""
}

// An AppKit multi-click can land on a new Start, Finish, Stop or consent
// button after the first click changed the layout. Keyboard and AX actions
// have no left mouse event. The footer intentionally allows re-selection.
func mxCaptureClick(event uint64, count int64) bool {
	return event != 1 && event != 2 || count <= 1
}

// A phone call may be the only activity left during sharing. Its passive
// icon carries neither the call count nor any interactive call actions.
func mxBareCall() *IslandMini {
	return &IslandMini{Icon: "phone", Title: "Orbit", Accent: "live", Bare: true, Steady: true}
}

// Active capture keeps a visible route back to its controls. It is not a
// timer and does not depend on the timer pill preference.
func mxShelfMini(l IslandListen, mini *IslandMini) *IslandMini {
	if islandPlain() || mini != nil && mini.Steady {
		return mini
	}
	switch {
	case l.Meeting && l.Paused:
		return &IslandMini{Icon: "pause", Text: "Paused", Title: "Meeting paused", Accent: "warn", Steady: true}
	case l.Meeting && l.Rec:
		return &IslandMini{Icon: "record", Text: "Recording", Title: "Recording meeting", Accent: "bad", Steady: true}
	case l.Meeting:
		return &IslandMini{Icon: "mic", Text: "Meeting", Title: "Listening to meeting", Accent: "live", Steady: true}
	case l.Dict:
		return &IslandMini{Icon: "mic", Text: "Dictating", Title: "Dictation", Accent: "live", Steady: true}
	}
	return mini
}

type mxShelfDevice struct {
	IslandDevice
	battery *IslandBattery
}

func mxShelfDevices(devices []IslandDevice, batteries []IslandBattery) []mxShelfDevice {
	out := make([]mxShelfDevice, len(devices))
	for i, d := range devices {
		out[i].IslandDevice = d
	}
	for i := range batteries {
		b := &batteries[i]
		j := slices.IndexFunc(out, func(d mxShelfDevice) bool { return d.ID == b.ID })
		if j < 0 {
			out = append(out, mxShelfDevice{IslandDevice{ID: b.ID, Name: b.Name, Kind: b.Kind, Online: true}, b})
		} else if out[j].Online {
			out[j].battery = b
		}
	}
	return out
}

// A failed or reconnecting route is still enabled. Its button must stop
// future retries even when nothing is currently audible.
func (d mxShelfDevice) soundButton(name string) mxBtn {
	switch d.Sound {
	case "":
		return mxBtn{}
	case "off":
		return mxBtn{Title: "Off", Symbol: "speaker.slash.fill", Tip: "Route audio from " + name + " to this Mac"}
	default:
		return mxBtn{Title: "On", Symbol: "speaker.wave.2.fill", Tip: "Stop routing audio from " + name + " to this Mac", Style: mxOn}
	}
}

func (d mxShelfDevice) status() string {
	switch {
	case !d.Online:
		return "Offline"
	case d.battery != nil:
		return fmt.Sprintf("%d%%", d.battery.Level)
	default:
		return "Online"
	}
}

// Track changes invalidate a press, even while the mouse is dragging. A
// seek's target is derived from the exact range shown when it started.
func mxSameTrack(a, b *MediaIslandItem) bool {
	return a != nil && b != nil && a.Start == b.Start && a.Album == b.Album && pressTrack(a) == pressTrack(b)
}

func mxSeekPosition(x, left, width float64, dur int64) int64 {
	if width <= 0 || dur <= 0 {
		return 0
	}
	return int64(math.Round(min(max((x-left)/width, 0), 1) * float64(dur)))
}

func mxTrackTimes(pos, dur int64) (elapsed, remaining string) {
	clock := func(s int64) string {
		if s >= 3600 {
			return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
		}
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	pos = max(0, min(pos, dur)) / 1000
	return clock(pos), "−" + clock(max(0, dur/1000-pos))
}

// Standard player and tool panels. Shared consent excludes all tools.
// A notification has its own measured height below.
func mxShelfHeight(plain bool) int32 {
	if plain {
		return mxShelfBody
	}
	return mxShelfBody + mxShelfFooter
}

// A peek opens for news alone. Entering the Shelf ends the peek and adds
// the tools below it. Keep them through the normal pointer leave delay.
func mxNoticePeek(m *mediaMachine, now time.Time) bool {
	return m.card && stillAhead(now, m.cardPeek) && !m.hover &&
		(m.leftAt.IsZero() || !now.Before(m.leftAt.Add(m.leaveFor()))) && !stillAhead(now, m.statusPeek)
}

const (
	mxReplyPage  = 3
	mxNoticeLine = 16
)

func mxCanPinReply(c IslandCard) bool { return c.Pin && !c.Tail && c.Note != "Pinned" }

// Keep the same height across pages, including a short final page.
func mxReplyHeight(c IslandCard, lines int) int32 {
	if c.Shared { // recording consent also appears in the call's fixed tool area
		return mxShelfBody
	}
	h := int32(41 + 18*min(lines, mxReplyPage))
	if len(c.Buttons) > 0 || mxCanPinReply(c) {
		h += 41
	}
	return h
}

type mxNoticeLayout struct {
	player, notice, footer int32
}

// Consent and window selection retain their dedicated tool area, including
// during a call or a share. An ordinary alert never reserves the idle player.
func (n mxShelfNav) noticeLayout(cards []IslandCard, item *MediaIslandItem, lines int, peek, plain bool) mxNoticeLayout {
	if plain || len(cards) == 0 || !n.showsCard(cards[0]) || cards[0].Shared || mxPictureChoice(cards[0]) {
		return mxNoticeLayout{}
	}
	c := cards[0]
	l := mxNoticeLayout{notice: mxCardSecH(c) + int32(max(0, lines-1))*mxNoticeLine}
	if cardAnswer(c) {
		l.notice = mxReplyHeight(c, lines)
	}
	if item != nil {
		l.player = mxShelfBody
		if item.DurationMs <= 0 {
			l.player = 108 // no seek bar below the artwork and transport
		}
	}
	if !peek || c.Quiet {
		l.footer = mxShelfFooter
	}
	return l
}

// Selecting a tool keeps its controls available. Select it again for the
// player, with the card in the HUD.
func (n mxShelfNav) showsCard(c IslandCard) bool {
	return n.tool == mxHome && n.parked != c.ID || n.tool == mxRecord && (c.Shared || mxPictureChoice(c))
}

func (n mxShelfNav) showsPrompt(c *IslandCard, quiet bool) bool {
	return !quiet && c != nil && n.showsCard(*c)
}

func (n *mxShelfNav) toggleCard(c IslandCard) {
	show := n.showsCard(c)
	n.tool, n.page, n.parked = mxHome, 0, ""
	if show {
		n.parked = c.ID
		if n.front != "" {
			n.parked = n.front
		}
	}
}

func mxShelfCompactWidth(t mxTuck) int32 {
	if t.Pill {
		return mxShelfCompact
	}
	return t.Area.w() + 2*34
}

func mxShelfCompactRect(t mxTuck) iRect { return t.grown(mxShelfCompactWidth(t), 0) }

func mxShelfTrackRoom(w int32, duration int64) (left, width int32) {
	timeW := int32(30)
	if duration >= 600000 {
		timeW += 7
	}
	if duration >= 3600000 {
		timeW += 14
	}
	return mxShelfPad + timeW + 8, w - 2*(mxShelfPad+timeW+8) - 6
}

// Keep a short-lived preview through the seek command and until the next
// reading. Never apply it to a new track or to an unrelated device.
type mxShelfSeek struct {
	item     MediaIslandItem
	pos      int64
	dragging bool
	until    time.Time
}

func (s *mxShelfSeek) shown(it *MediaIslandItem, now time.Time) *MediaIslandItem {
	if !s.dragging && s.until.IsZero() {
		return it
	}
	if !mxSameTrack(it, &s.item) || !it.CanSeek || it.DurationMs != s.item.DurationMs ||
		!s.dragging && (!now.Before(s.until) || it.At.After(s.item.At)) {
		*s = mxShelfSeek{}
		return it
	}
	preview := *it
	preview.PositionMs = s.pos
	preview.Playing, preview.At = false, time.Time{}
	return &preview
}
