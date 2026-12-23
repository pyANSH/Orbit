// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"slices"
	"strconv"
	"sync"
	"time"
)

// Status on the right (island.floatStatus, docs/SYNC.md 2a, PROTOCOL 49.19): what is on — voice listening, a meeting
// listened to or recorded, Claude thinking or writing, a dictation — shows on the island's right: closed, as one sign
// of four dots at the bar's right end (islanddots.go); open, as icons in a small pill beside it, the mirror of the
// floating shortcuts on its left. Things that stay true for as long as they last are no
// longer cards pinned on top of the open island's list; the island itself keeps the content (the words being said,
// "Did you mean…?", Claude's answer, a finished meeting's card).
//
//	SetIslandStatus(list []IslandStatus) // what is on now (nil = nothing: no pill)
//
// Windows draws it (islandstatus_windows.go; IslandStatusSupported). The Mac keeps the timer pill and the quiet
// controls cards as before: the agent only sends a status where IslandStatusSupported is true.

// IslandStatus is one thing that is on: an icon in the status pill.
type IslandStatus struct {
	ID     string    // stable: "voice", "meeting", "claude", "dictate"
	Icon   string    // a dashboard icon name: "mic", "record" (a solid dot), "pause", "message"
	Accent string    // "" | live | warn | bad (as a card's)
	Since  time.Time // the time since then shows after the icon (m:ss); zero = the icon alone
	Live   bool      // lively: it hears you, Claude writes (a ripple goes out of the icon)
	Words  string    // what pointing at it says ("Recording the meeting"); the time since is added
	Card   string    // the controls a click opens: a Quiet card's ID ("" = it opens the island)
	Panel  bool      // a click opens the dictation panel beside the pill instead (islanddict.go)
	Pop    bool      // a click opens Card in a small panel under the pill instead of at the top of the island
	Sign   string    // the closed island's sign inside its bar (SignHear …; islanddots.go); "" = none while closed
}

// IslandStatusSupported: this OS draws the status pill (set by the Windows island). Where it is false the agent
// keeps the timer pill's steady sign and the quiet controls cards as before.
var IslandStatusSupported bool

var islandStatus struct {
	sync.Mutex
	list []IslandStatus
}

// SetIslandStatus gives the island what is on (nil = nothing). Cheap when nothing changed; the time ticks on the
// island itself.
func SetIslandStatus(list []IslandStatus) {
	islandStatus.Lock()
	same := slices.Equal(list, islandStatus.list)
	islandStatus.list = slices.Clone(list)
	islandStatus.Unlock()
	if !same {
		islandPrefsChanged()
	}
}

// currentIslandStatus is what is on now.
func currentIslandStatus() []IslandStatus {
	islandStatus.Lock()
	defer islandStatus.Unlock()
	return plainStatus(slices.Clone(islandStatus.list))
}

// statusBeside: status shows on the island's right (island.floatStatus with the bar: the Hidden rest keeps today's
// timer pill): the pill beside the open island, the sign inside the closed bar (islanddots.go).
func statusBeside(p IslandPrefs) bool { return p.FloatSt && p.Bar && IslandStatusSupported }

// The voice card's ID and its words while hearing (server voiceCardID / voiceListening): the status pill's mic is
// lively while words come through the island's live-words path (commands, dictation, a question for Claude).
const statusVoiceID = "voice"

// statusWith is list with what the island's own cards say: a voice card (CardStyleVoice) in the live colour means
// Orbit hears someone now (a command after “Orbit”, or the shortcut), so voice commands' mic is lively and the closed
// bar's dots bounce (SignHear); one is added when voice commands show none.
func statusWith(list []IslandStatus, voice *IslandCard) []IslandStatus {
	if voice == nil || !cardVoice(*voice) || voice.Accent != "live" {
		return list
	}
	out := slices.Clone(list)
	hear := IslandStatus{ID: statusVoiceID, Icon: "mic", Accent: "live", Live: true, Words: "Hearing you", Sign: SignHear}
	if i := slices.IndexFunc(out, func(s IslandStatus) bool { return s.ID == statusVoiceID }); i >= 0 {
		hear.Card, hear.Pop = out[i].Card, out[i].Pop // its controls stay where they were
		out[i] = hear
		return out
	}
	return append(out, hear)
}

// statusClock is the time since a status started, as the pill shows it: "0:42", "12:04", "1:02:03".
func statusClock(d time.Duration) string {
	s := max(int64(d/time.Second), 0)
	h, m, sec := s/3600, s/60%60, s%60
	two := func(v int64) string {
		if v < 10 {
			return "0" + strconv.FormatInt(v, 10)
		}
		return strconv.FormatInt(v, 10)
	}
	if h > 0 {
		return strconv.FormatInt(h, 10) + ":" + two(m) + ":" + two(sec)
	}
	return strconv.FormatInt(m, 10) + ":" + two(sec)
}

// statusText is the time an icon shows after it ("" = none).
func statusText(s IslandStatus, now time.Time) string {
	if s.Since.IsZero() {
		return ""
	}
	return statusClock(now.Sub(s.Since))
}

// statusWords is what pointing at an icon says: its words, and the time since ("Recording the meeting, 12:04").
func statusWords(s IslandStatus, now time.Time) string {
	w := CleanDisplay(s.Words, 48)
	if t := statusText(s, now); t != "" {
		if w == "" {
			return t
		}
		return w + ", " + t
	}
	return w
}

// statusNextTick is how long until the pill's time changes (0 = it doesn't by itself).
func statusNextTick(list []IslandStatus, now time.Time) time.Duration {
	var d time.Duration
	for _, s := range list {
		if s.Since.IsZero() {
			continue
		}
		el := now.Sub(s.Since)
		w := time.Second - el%time.Second
		if el < 0 {
			w = -el
		}
		if d == 0 || w < d {
			d = w
		}
	}
	return d
}

// statusShape is the time's characters as the pill lays them out: each digit in a cell as wide as the widest digit,
// so the pill neither grows nor its digits shift as the seconds go by. cells are the characters' widths.
func statusShape(text string, digitW, colonW int32) (cells []int32, w int32) {
	for _, r := range text {
		cw := colonW
		if r >= '0' && r <= '9' {
			cw = digitW
		}
		cells = append(cells, cw)
		w += cw
	}
	return cells, w
}

// statusCards are the cards the open island lists with the status pill on: a quiet controls card that an icon opens
// is left out (its icon is its place now) unless that icon was clicked (open, its ID) and shows it at the top of the
// island; one shown in a panel of its own (Pop: voice commands') never comes back into the list.
func statusCards(cards []IslandCard, list []IslandStatus, open string) []IslandCard {
	if len(list) == 0 {
		return cards
	}
	owned := func(c IslandCard) bool {
		return c.Quiet && slices.ContainsFunc(list, func(s IslandStatus) bool { return s.Card == c.ID && (s.Pop || c.ID != open) })
	}
	if !slices.ContainsFunc(cards, owned) {
		return cards
	}
	return slices.DeleteFunc(slices.Clone(cards), owned)
}

// statusFirst puts the card with ID open first (a click on its icon: its controls show at the top), keeping the
// others in their order. The island shows only its first card, so a question that came after that click (Sticky, not
// in had) goes before the controls: what one of their buttons asks (Change: what the recording's pictures show) is
// seen, and the controls are back once it's answered. News that comes and goes stays behind them.
func statusFirst(cards []IslandCard, open string, had []string) []IslandCard {
	i := slices.IndexFunc(cards, func(c IslandCard) bool { return c.ID == open })
	if open == "" || i <= 0 {
		return cards
	}
	var newer, rest []IslandCard
	for j, c := range cards {
		switch {
		case j == i:
		case c.Sticky && !c.Quiet && !slices.Contains(had, statusKey(c)):
			newer = append(newer, c)
		default:
			rest = append(rest, c)
		}
	}
	return slices.Concat(newer, cards[i:i+1], rest)
}

// statusKey tells a card asked again (a later Until) from the one that was there.
func statusKey(c IslandCard) string { return c.ID + "\x00" + c.Title + "\x00" + c.Until.String() }

// statusHad are the cards there when an icon is clicked.
func statusHad(cards []IslandCard) []string {
	had := make([]string, len(cards))
	for i, c := range cards {
		had[i] = statusKey(c)
	}
	return had
}

// statusRight: the status pill goes right of the island (need device px beside it in [l, r) of a monitor's work area
// [wl, wr)), unless that edge is too near and the left one isn't: the floating shortcuts' rule (mediaSideLeft),
// mirrored.
func statusRight(l, r, need, wl, wr int32) bool {
	return r+need <= wr || l-need < wl
}

// statusPeekFor is how long a click on a status icon opens the tucked-away island with its controls.
const statusPeekFor = 6 * time.Second

// peekStatus opens the island for a status icon's controls (a click on it while the island was tucked away): like
// a card's peek, until the mouse comes and goes.
func (m *mediaMachine) peekStatus(now time.Time) { m.statusPeek = now.Add(statusPeekFor) }
