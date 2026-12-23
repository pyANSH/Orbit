// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

func testPic(w, h int, at func(x, y int) color.Color) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, at(x, y))
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

// A card's picture keeps its shape: a wide one shows its middle, a tall one its top.
func TestThumbCover(t *testing.T) {
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	wide := testPic(400, 90, func(x, _ int) color.Color {
		if x >= 120 && x < 280 {
			return red
		}
		return blue
	})
	px := coverPixels(decodeArt(wide), 64, 36)
	if len(px) != 64*36 || px[0] != 0xFF0000 || px[len(px)-1] != 0xFF0000 {
		t.Fatalf("wide: %d %x %x", len(px), px[0], px[len(px)-1])
	}
	tall := testPic(160, 400, func(_, y int) color.Color {
		if y < 90 {
			return red
		}
		return blue
	})
	if px = coverPixels(decodeArt(tall), 64, 36); px[0] != 0xFF0000 || px[len(px)-1] != 0xFF0000 {
		t.Fatalf("tall: %x %x", px[0], px[len(px)-1])
	}
	if coverPixels(decodeArt("data:image/png;base64,AAAA"), 64, 36) != nil || thumbPNG("", 64, 36) != nil {
		t.Fatal("a picture from nothing")
	}
	if b := thumbPNG(wide, 64, 36); len(b) == 0 {
		t.Fatal("no PNG")
	}
	a, b := IslandCard{ID: "x", Thumb: "a"}, IslandCard{ID: "x", Thumb: "b"}
	if cardsEqual([]IslandCard{a}, []IslandCard{b}) {
		t.Fatal("a new picture isn't drawn")
	}
}

// While the screen is shared and the island may be seen: only the consent card and the bare icon of what is on, no
// words, times, media or panels, and hovering opens nothing. Everything is back when the sharing ends.
func TestIslandPlain(t *testing.T) {
	oldCards, oldMini, oldStatus, oldDict := islandCards.list, islandMini.m, islandStatus.list, islandDict.p
	t.Cleanup(func() {
		islandPlainOn.Store(false)
		islandCards.list, islandMini.m, islandStatus.list, islandDict.p = oldCards, oldMini, oldStatus, oldDict
	})
	now := time.Now()
	SetIslandCards([]IslandCard{{ID: "claude", Style: CardStyleAnswer, Text: "the answer"}, {ID: "consent", Shared: true, Text: "Is it OK?"}})
	SetIslandMini(&IslandMini{Icon: "record", Title: "Recording the meeting", Text: "Recording", Accent: "bad", Steady: true})
	SetIslandStatus([]IslandStatus{{ID: "meeting", Icon: "record", Words: "Recording the meeting", Since: now, Card: "c", Sign: SignRec},
		{ID: "claude", Icon: "message", Words: "Claude is writing"}})
	SetIslandDictPanel(&IslandDictPanel{Text: "secret words"}, nil)
	SetIslandPlain(true)
	if c := currentIslandCards(now); len(c) != 1 || c[0].ID != "consent" {
		t.Fatalf("cards %+v", c)
	}
	m := currentIslandMini()
	if m == nil || m.Icon != "record" || miniText(*m, now) != "" || m.Title != "Orbithread" {
		t.Fatalf("mini %+v", m)
	}
	if s := currentIslandStatus(); len(s) != 1 || s[0].Sign != SignRec || s[0].Words != "" || !s[0].Since.IsZero() || s[0].Card != "" {
		t.Fatalf("status %+v", s)
	}
	if p, _ := currentIslandDict(); p != nil {
		t.Fatal("the dictation panel shows")
	}
	if v := currentIslandIdle(now); v != (IslandIdle{}) {
		t.Fatalf("idle %+v", v)
	}
	if p := plainPrefs(DefaultIslandPrefs); p.Shortcuts || p.Listen || p.ShowTime || p.Batteries {
		t.Fatalf("prefs %+v", p)
	}
	mm := &mediaMachine{prefs: DefaultIslandPrefs, hover: true, answer: true, voice: true, mini: true, has: true, playing: true}
	if got := mm.phase(now); got != phaseMini {
		t.Fatalf("phase %v", got)
	}
	mm.card = true
	if got := mm.phase(now); got != phaseExpanded {
		t.Fatalf("phase with the consent card %v", got)
	}
	SetIslandMini(&IslandMini{Icon: "timer", Title: "Tea", Ends: now.Add(time.Minute)})
	if currentIslandMini() != nil {
		t.Fatal("a timer shows")
	}
	SetIslandPlain(false)
	if len(currentIslandCards(now)) != 2 || len(currentIslandStatus()) != 2 || currentIslandMini() == nil {
		t.Fatal("not everything came back")
	}
	if p, _ := currentIslandDict(); p == nil {
		t.Fatal("the dictation panel is lost")
	}
}
