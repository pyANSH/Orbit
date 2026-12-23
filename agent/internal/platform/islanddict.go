// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"slices"
	"sync"
)

// The dictation panel (PROTOCOL 49.18, 49.19): while dictations are spoken or not typed yet, the status pill shows a
// sign for them (IslandStatus.Panel); a click on it opens a small panel hanging from the pill, on the island's right,
// with everything said: the texts still waiting to be typed (dimmer, in order), then the dictation being spoken, all
// of it as it grows; Stop and Cancel in hands-free; and a chip with the language dictations are read in. The island
// itself never opens or changes for it, and it never takes the keyboard (the words go to the app in front).
//
//	SetIslandDictPanel(p *IslandDictPanel, on func(act string)) // nil = no dictation: the panel goes
//
// Windows draws it (islanddict_windows.go), where the status pill is; elsewhere the agent doesn't send it.

// IslandDictPanel is what the dictation panel shows.
type IslandDictPanel struct {
	Waiting   []string // the texts of earlier dictations not typed yet, in order ("" = not read yet)
	Text      string   // the words of the dictation being spoken, so far
	Listening bool     // a dictation is being spoken (Text is its words)
	Buttons   bool     // … hands-free: Stop and Cancel
	Lang      string   // the language chip's words ("English", "Hindi + English"; "" = no chip: one choice only)
	// Fixing what was typed (islanddictfix.go): the dictations typed in the last minutes, oldest first, each with Fix;
	// what the last fix or spoken correction taught ("Learned: ignite → Ignyte"; "" none) and whether Undo takes it back
	Typed   []IslandDictTyped
	Learned string
	Undo    bool
}

// The panel's buttons and chip (the act on() gets).
const (
	DictActStop   = "stop"
	DictActCancel = "cancel"
	DictActLang   = "lang"
)

const (
	dictPanelMax  = 8      // lines shown at most: then the newest
	dictPanelKeep = 20_000 // runes of a text considered for them (the newest)
)

var islandDict struct {
	sync.Mutex
	p  *IslandDictPanel
	on func(act string)
}

// SetIslandDictPanel gives the island what the dictation panel shows (nil: no dictation, and the panel goes if it
// was open) and what its buttons do (called on a goroutine of its own). Cheap when nothing changed.
func SetIslandDictPanel(p *IslandDictPanel, on func(act string)) {
	islandDict.Lock()
	same := dictPanelEqual(p, islandDict.p)
	if p != nil {
		c := *p
		c.Waiting, c.Typed = slices.Clone(p.Waiting), slices.Clone(p.Typed)
		p = &c
	}
	islandDict.p, islandDict.on = p, on
	islandDict.Unlock()
	if !same {
		islandCardsChanged() // as a voice card's words: several times a second
	}
}

// currentIslandDict is the panel's contents now (nil: none) and its handler.
func currentIslandDict() (*IslandDictPanel, func(string)) {
	islandDict.Lock()
	defer islandDict.Unlock()
	if islandPlain() {
		return nil, nil
	}
	return islandDict.p, islandDict.on
}

func dictPanelEqual(a, b *IslandDictPanel) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(a.Waiting, b.Waiting) && a.Text == b.Text && a.Listening == b.Listening &&
		a.Buttons == b.Buttons && a.Lang == b.Lang && slices.Equal(a.Typed, b.Typed) && a.Learned == b.Learned &&
		a.Undo == b.Undo
}

// dictLine is a line of the panel's text: dim for a text waiting to be typed.
type dictLine struct {
	text string
	dim  bool
}

// dictPanelText is the panel's lines in a width of maxW (measure: a string's width): each waiting text, dim, then the
// words being spoken ("Listening…" before the first; "Writing what you said…" when none is spoken and no waiting
// text is read yet; nothing when none is spoken or waits: only typed ones are shown); the newest dictPanelMax lines
// when there are more.
func dictPanelText(p IslandDictPanel, maxW int32, measure func(string) int32) []dictLine {
	var out []dictLine
	add := func(text string, dim bool) {
		for _, l := range wrapText(dictNewest(text), maxW, measure) {
			out = append(out, dictLine{l, dim})
		}
	}
	read := false
	for _, w := range p.Waiting {
		if w == "" {
			w = "…"
		} else {
			read = true
		}
		add(w, true)
	}
	switch {
	case p.Listening && CleanDisplay(p.Text, 1) == "":
		add("Listening…", true)
	case p.Listening:
		add(p.Text, false)
	case !read && len(p.Waiting) > 0:
		out = nil
		add("Writing what you said…", true)
	}
	if len(out) > dictPanelMax {
		out = out[len(out)-dictPanelMax:]
	}
	return out
}

// dictNewest is text on one line, its newest dictPanelKeep runes when it's longer (only the newest lines show).
func dictNewest(text string) string {
	r := []rune(text)
	if len(r) > dictPanelKeep {
		text = string(r[len(r)-dictPanelKeep:])
	}
	return CleanDisplay(text, 0)
}
