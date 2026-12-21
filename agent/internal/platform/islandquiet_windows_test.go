// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The pause controls (PROTOCOL 49.12) with the real renderer, offscreen: the paused pills' words are never cut off,
// and the hovered pill opens to the controls card with its buttons as click targets, above the idle text (a quiet
// card doesn't hide it). ORBIT_RENDER_PILLS=<dir> also writes them as PNGs for a look.
var (
	testHeldPill      = IslandMini{Icon: "pause", Title: "Orbithread paused listening to the meeting", Text: "Paused", Accent: "warn", Steady: true}
	testVoiceHeldPill = IslandMini{Icon: "pause", Title: "Voice commands are paused", Text: "Voice paused", Accent: "warn", Steady: true}
	testRecControls   = IslandCard{ID: "voice-meeting-controls", Kind: "info", Icon: "record", Title: "Recording this meeting",
		Text: "Copy the consent message to share it", Accent: "bad", Quiet: true,
		Buttons: []IslandButton{{ID: "pause", Label: "Pause"}, {ID: "stop", Label: "Stop"}, {ID: "copy", Label: "Copy"}}}
	testHeldControls = IslandCard{ID: "voice-meeting-controls", Kind: "info", Icon: "pause", Title: "Recording paused",
		Text: "Nothing is heard or recorded until you resume", Accent: "warn", Quiet: true,
		Buttons: []IslandButton{{ID: "resume", Label: "Resume", Primary: true}, {ID: "stop", Label: "Stop"}, {ID: "copy", Label: "Copied"}}}
)

func TestPauseControlsRender(t *testing.T) {
	noIslandWindow(t)
	defer miniCleanup()
	dir := os.Getenv("ORBIT_RENDER_PILLS")
	for _, d := range namedLooks() {
		for _, dpi := range []uint32{96, 144} {
			for _, dark := range []bool{true, false} {
				theme := map[bool]string{true: "dark", false: "light"}[dark]
				for _, m := range []IslandMini{testHeldPill, testVoiceHeldPill} {
					name := d.ID + " " + strconv.Itoa(int(dpi)) + " " + m.Text
					miniSetup(d, dpi, dark, m)
					if _, words := mediaMiniPx(time.Now()); !words {
						t.Errorf("%s: the words don't fit", name)
					}
					mediaRender()
					if o := mediaFinal(); o == nil || o.bits == nil {
						t.Fatalf("%s: no frame", name)
					}
					if dir != "" {
						writeOver(t, filepath.Join(dir, "pause-"+d.ID+"-"+strconv.Itoa(int(dpi))+"-"+theme+"-"+strings.ReplaceAll(m.Text, " ", "_")+".png"), mediaFinal(), dark)
					}
				}
				for i, c := range []IslandCard{testRecControls, testHeldControls} {
					name := d.ID + " " + strconv.Itoa(int(dpi)) + " " + c.Title
					miniSetup(d, dpi, dark, testRecPill)
					mw.cards = []IslandCard{c}
					if !mediaOn() {
						t.Fatalf("%s: the quiet card hides the idle text", name)
					}
					w, h := mediaSizes(phaseExpanded)
					mw.curW, mw.curH = pxAt(w, dpi), pxAt(h, dpi)
					mw.fromPh, mw.toPh, mw.phase = phaseExpanded, phaseExpanded, phaseExpanded
					mw.targets = nil
					mediaRender()
					if o := mediaFinal(); o == nil || o.bits == nil {
						t.Fatalf("%s: no frame", name)
					}
					var got []string
					for _, tg := range mw.targets {
						if tg.kind == tkCardBtn && tg.card == c.ID {
							got = append(got, strings.TrimPrefix(tg.act, actCardBtn))
							if tg.r.Right > mw.curW || tg.r.Left < 0 {
								t.Errorf("%s: button %q runs off the island: %v (%d wide)", name, tg.text, tg.r, mw.curW)
							}
						}
					}
					var want []string
					for _, b := range c.Buttons {
						want = append(want, b.ID)
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s: buttons %q, want %q", name, got, want)
					}
					if dir != "" && dpi == 96 {
						writeOver(t, filepath.Join(dir, "controls-"+d.ID+"-"+theme+"-"+strconv.Itoa(i)+".png"), mediaFinal(), dark)
					}
					mw.cards = nil
				}
			}
		}
	}
}
