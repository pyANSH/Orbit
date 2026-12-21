// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The meeting pills (PROTOCOL 49.8, 49.9) in every design and both DPI scales the render tests use: "Recording" and
// "Meeting" are never cut off (the pill is as wide as the words need), the recording pill is red with a solid record
// dot and no glyph, and the listening pill is never red and never the record sign.
var (
	testRecPill  = IslandMini{Icon: "record", Title: "Orbithread is recording the meeting", Text: "Recording", Accent: "bad", Steady: true}
	testMeetPill = IslandMini{Icon: "mic", Title: "Orbithread is listening to the meeting", Text: "Meeting", Accent: "live", Steady: true}
)

// miniSetup puts the island in design d at dpi with pill m as the timer pill, at the pill's full size.
func miniSetup(d testLook, dpi uint32, dark bool, m IslandMini) (W, H int32) {
	p := DefaultIslandPrefs
	p.Look = d.Look
	mw.dpi, mw.sysDark, mw.anim, mw.fontDPI, mw.prefs = dpi, dark, true, 0, p
	mediaApplyTheme()
	mw.item, mw.hover, mw.pending, mw.err, mw.cards, mw.batts = nil, -1, pressModel{}, "", nil, nil
	mw.shortcuts, mw.row, mw.more, mw.sc, mw.inside = nil, nil, nil, shortcutUI{}, false
	mw.mini = &m
	mediaSetArt("")
	ensureMediaFonts()
	w, h := mediaSizes(phaseMini)
	mw.curW, mw.curH, mw.alpha, mw.prog = pxAt(w, dpi), pxAt(h, dpi), 1, 1
	mw.fromPh, mw.toPh, mw.phase, mw.animating = phaseMini, phaseMini, phaseMini, false
	return mw.curW, mw.curH
}

func miniCleanup() {
	mw.cards, mw.item, mw.batts, mw.mons, mw.pos, mw.mini = nil, nil, nil, nil, nil, nil
	mw.free()
	mw.out.free()
	mw.sideC.free()
	mw.sideOut.free()
	mw.comp.free()
	mw.final = nil
}

func TestMeetingPillsFit(t *testing.T) {
	noIslandWindow(t)
	defer miniCleanup()
	for _, d := range namedLooks() {
		for _, dpi := range []uint32{96, 144} {
			for _, m := range []IslandMini{testRecPill, testMeetPill} {
				name := d.ID + " " + strconv.Itoa(int(dpi)) + " " + m.Text
				W, H := miniSetup(d, dpi, true, m)
				mediaRender()
				if o := mediaFinal(); o == nil || o.bits == nil {
					t.Fatalf("%s: no frame", name)
				}
				px := make([]uint32, int(W)*int(H))
				labels := mediaMiniLayout(px, W, H, mediaLook(palette(mw.dark)), time.Now())
				var words *label
				glyph := false
				for i := range labels {
					switch labels[i].font {
					case mfTitle:
						words = &labels[i]
					case mfIcon:
						glyph = true
						if labels[i].text == islandGlyph("record") {
							t.Errorf("%s: a record glyph", name)
						}
					}
				}
				if words == nil || words.text != m.Text {
					t.Fatalf("%s: the words don't show (%v)", name, labels)
				}
				tw := mediaTextWidth(mfTitle, m.Text)
				if words.r.Right-words.r.Left < tw || words.r.Left < 0 || words.r.Right > W-pxAt(mMiniPad, dpi)+pxAt(2, dpi) {
					t.Errorf("%s: %q is cut off: %d px of %d in a pill %d wide (%v)", name, m.Text, words.r.Right-words.r.Left, tw, W, words.r)
				}
				acc := cardAccent(miniCard(m), mw.dark, 0)
				red := cardAccent(IslandCard{Accent: "bad"}, mw.dark, 0)
				if m.Icon == "record" {
					if glyph || acc != red {
						t.Errorf("%s: recording is a red dot, not a glyph (glyph %v)", name, glyph)
					}
					if c := px[int(H/2)*int(W)+int(words.r.Left-pxAt(mMiniGap, dpi)-pxAt(mMiniIcon, dpi)/2)]; c&0xFFFFFF != red {
						t.Errorf("%s: the dot's middle is %06X, not red %06X", name, c&0xFFFFFF, red)
					}
				} else if !glyph || acc == red {
					t.Errorf("%s: listening is a mic in its own colour", name)
				}
			}
		}
	}
}

// TestRenderMeetingPills draws the meeting pills with the real renderer into <design>-<dpi>-<theme>-<pill>.png for a
// look: ORBIT_RENDER_PILLS=<dir> island.test.exe -test.run RenderMeetingPills. Skipped otherwise.
func TestRenderMeetingPills(t *testing.T) {
	dir := os.Getenv("ORBIT_RENDER_PILLS")
	if dir == "" {
		t.Skip("ORBIT_RENDER_PILLS not set")
	}
	noIslandWindow(t)
	defer miniCleanup()
	for _, d := range namedLooks() {
		for _, dpi := range []uint32{96, 144} {
			for _, dark := range []bool{true, false} {
				for _, m := range []IslandMini{testRecPill, testMeetPill} {
					miniSetup(d, dpi, dark, m)
					mediaRender()
					o := mediaFinal()
					if o == nil || o.bits == nil {
						t.Fatalf("%s: no frame", d.ID)
					}
					theme := map[bool]string{true: "dark", false: "light"}[dark]
					writeOver(t, filepath.Join(dir, d.ID+"-"+strconv.Itoa(int(dpi))+"-"+theme+"-"+m.Text+".png"), o, dark)
				}
				if dpi != 96 {
					continue
				}
				// the card while recording: its record icon
				miniSetup(d, dpi, dark, testRecPill)
				mw.cards = []IslandCard{{ID: "voice-record", Kind: "info", Icon: "record", Title: "Recording this meeting",
					Text: "“Orbithread is recording this meeting.”", Accent: "bad", Style: CardStyleAnswer,
					Buttons: []IslandButton{{ID: "copy", Label: "Copy"}, {ID: "skip", Label: "Skip"}}}}
				w, h := mediaSizes(phaseExpanded)
				mw.curW, mw.curH = pxAt(w, dpi), pxAt(h, dpi)
				mw.fromPh, mw.toPh, mw.phase = phaseExpanded, phaseExpanded, phaseExpanded
				mediaRender()
				writeOver(t, filepath.Join(dir, d.ID+"-card-"+map[bool]string{true: "dark", false: "light"}[dark]+".png"), mediaFinal(), dark)
				mw.cards = nil
			}
		}
	}
}
