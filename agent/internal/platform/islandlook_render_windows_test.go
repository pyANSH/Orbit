// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The island's looks drawn with the real Windows renderer, offscreen: every rest shape and player layout at 96 and
// 144 dpi, light and dark, each background, outline and corner style, the shortcuts in each place and style, with a
// long title and artist, the longest date and the battery ring. TestIslandLookLegibility fails when a label is cut
// (by its box, the island's edge or its corners) or reads at too low a contrast; TestRenderIslandLooks writes the
// frames for the contact sheets (ORBIT_RENDER_LOOKS=<dir>, from WSL with WSLENV=ORBIT_RENDER_LOOKS/p).

var (
	lookLongTitle  = "The Long and Winding Road to Somewhere Beyond the Sea (2024 Remaster)"
	lookLongArtist = "Florence and the Machine, Kendrick Lamar & the London Symphony Orchestra"
	lookShortcuts  = []IslandShortcut{{ID: "lock", Label: "Lock all", Icon: "lock"}, {ID: "find", Label: "Find phone", Icon: "bell"},
		{ID: "clip", Label: "Send clipboard", Icon: "clipboard"}, {ID: "dnd", Label: "Do not disturb", Icon: "moon"}}
	lookBatts = []IslandBattery{{ID: "p", Name: "Pixel 8 Pro", Level: 80}, {ID: "s", Name: "This PC", Level: 18, Charging: true}}
)

// lookArt is a 128 px album cover as a data URI: "sunset" (a dark sky over a warm sun), "pale" (nearly white) or
// "yellow" (bright and saturated: the hardest tint for white text).
func lookArt(kind string) string {
	im := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			var c color.RGBA
			switch kind {
			case "pale":
				c = color.RGBA{uint8(240 - y/12), uint8(236 - x/16), 228, 255}
			case "yellow":
				c = color.RGBA{250, uint8(214 - y/6), uint8(20 + x/8), 255}
			default:
				t := float64(y) / 127
				c = color.RGBA{uint8(40 + 160*t), uint8(30 + 50*t), uint8(110 - 40*t), 255}
				if dx, dy := float64(x-64), float64(y-84); dx*dx+dy*dy < 26*26 {
					c = color.RGBA{255, 176, 72, 255}
				}
				if y > 96 {
					c = color.RGBA{24, 20, 40, 255}
				}
			}
			im.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, im)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// lookShot is one frame: a look, the scale and theme, and what the island shows.
type lookShot struct {
	look       IslandLook
	dpi        uint32
	dark       bool
	phase      islandPhase
	art        string // lookArt's kind; "" = no art (the coloured tile)
	song       bool
	ring, date bool
	sc         string // the shortcuts: "in", "beside" or "off"
	cards      []IslandCard
	mini       *IslandMini
	voice      *IslandCard
}

func (s lookShot) name() string {
	l := s.look
	n := fmt.Sprintf("%s-%s-%s-%s-%s-%d-%s", l.Rest, l.Player, l.Background, l.Outline, l.Corners, s.dpi,
		map[bool]string{true: "dark", false: "light"}[s.dark])
	if l.Tiles {
		n += "-tiles"
	}
	if l.Accent != 0 {
		n += fmt.Sprintf("-%06x", l.Accent)
	}
	return n + "-" + s.sc + "-" + s.art
}

// lookRender sets the island up for s and draws it at the longest date's time; it returns the frame that goes on
// screen (nil: Hidden at rest shows nothing).
func lookRender(s lookShot) *pillCanvas {
	if s.phase == phaseBar && s.look.Rest == RestHidden {
		return nil
	}
	mediaClock = func() time.Time { return testLongAt }
	p := DefaultIslandPrefs
	p.Look, p.Batteries, p.FloatSc, p.ShowTime, p.ShowDate = s.look, s.ring, s.sc == "beside", s.date, s.date
	p.Bar = s.look.Rest != RestHidden
	mw.dpi, mw.sysDark, mw.anim, mw.fontDPI, mw.prefs = s.dpi, s.dark, true, 0, p
	mediaApplyTheme()
	mw.item, mw.hover, mw.pending, mw.err, mw.cards, mw.mini, mw.voice, mw.batts = nil, -1, pressModel{}, "", s.cards, s.mini, s.voice, nil
	if s.song {
		mw.item = &MediaIslandItem{DeviceID: "ph1", Device: "Pixel 8 Pro", App: "Spotify", Title: lookLongTitle, Artist: lookLongArtist,
			Playing: true, PositionMs: 3_735_000, DurationMs: 4_812_000, At: testLongAt, CanPrev: true, CanNext: true, Start: 1}
		if s.art != "" {
			mw.item.Art = lookArt(s.art)
		}
	}
	if s.ring {
		mw.batts = lookBatts
	}
	mw.shortcuts, mw.row, mw.more, mw.sc, mw.inside = nil, nil, nil, shortcutUI{}, false
	if s.sc != "off" && s.sc != "" {
		mw.shortcuts = lookShortcuts
		mw.row, mw.more = islandRow(lookShortcuts, true)
	}
	if mw.item != nil {
		mediaSetArt(mw.item.Art)
	} else {
		mediaSetArt("")
	}
	ensureMediaFonts()
	datePin(testLongAt)
	var w, h int32
	switch s.phase {
	case phaseVoice:
		w, h = mediaVoicePx()
	default:
		w, h = mediaSizes(s.phase)
	}
	mw.curW, mw.curH, mw.alpha, mw.prog = pxAt(w, s.dpi), pxAt(h, s.dpi), 1, 1
	mw.fromPh, mw.toPh, mw.phase, mw.animating = s.phase, s.phase, s.phase, false
	mediaRender()
	return mediaFinal()
}

func lookCleanup() {
	labelSpy, mediaClock = nil, time.Now
	mw.voice = nil
	dateCleanup()
}

// textBox is the size label l's text takes in its font.
func textBox(l label) (int32, int32) {
	if mw.measure == 0 {
		mw.measure, _, _ = procCreateCompatibleDC.Call(0)
	}
	procSelectObject.Call(mw.measure, mw.fonts[l.font])
	u := windows.StringToUTF16(l.text)
	var sz islSize
	islGetTextExtent.Call(mw.measure, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	return sz.CX, sz.CY
}

// lookFontPx is each font's size (logical px), as ensureMediaFonts makes them.
var lookFontPx = [mfCount]int32{15, 12, 14, 16, 12, 11, 22, 22, 14}

// lookIcon: the font draws icons (3:1 is enough, as for other graphics); text needs 4.5:1.
func lookIcon(font int) bool { return font == mfIcon || font == mfIconBig || font == mfIconArt }

// lookLong: a text the island may end with "…" (the song, its device, the long names); anything else must fit.
func lookLong(text string) bool {
	for _, s := range []string{"The Long", "Florence", "Pixel 8 Pro", "Send clip", "Do not dis", "Orbithread is listening",
		"orbit-agent", "Earth"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// lookCheck returns what is wrong with the labels drawn onto c (px: the pixels under them, the text not on yet):
// a text cut by its box, or by the island's edge or corners (c.mask), or one that reads below 4.5:1 (icons 3:1)
// against what is under it.
func lookCheck(c *pillCanvas, px []uint32, labels []label, minRatio map[string]float64) []string {
	var bad []string
	W, H := c.bw, c.bh
	for _, l := range labels {
		if strings.TrimSpace(l.text) == "" {
			continue
		}
		tw, _ := textBox(l)
		rw, rh := l.r.Right-l.r.Left, l.r.Bottom-l.r.Top
		if tw > rw+1 && !lookLong(l.text) {
			bad = append(bad, fmt.Sprintf("%q is cut: %d px wide in %d", l.text, tw, rw))
		}
		if em := pxAt(lookFontPx[l.font], mw.dpi); rh < em {
			bad = append(bad, fmt.Sprintf("%q is cut: its box is %d px high for a %d px font", l.text, rh, em))
		}
		// the ink's box: as wide as the text (or its box), centred or aligned as drawn, an em high round the middle
		iw := min(tw, rw)
		x0 := l.r.Left
		switch {
		case l.flags&0x1 != 0: // DT_CENTER
			x0 = l.r.Left + (rw-iw)/2
		case l.flags&0x2 != 0: // DT_RIGHT
			x0 = l.r.Right - iw
		}
		em := pxAt(lookFontPx[l.font], mw.dpi)
		cy := (l.r.Top + l.r.Bottom) / 2
		ink := rect{x0 + 1, cy - em*2/5, x0 + iw - 1, cy + em*2/5}
		if lookIcon(l.font) { // a glyph's ink sits inside its cell
			ink = rect{x0 + iw/4, cy - em/4, x0 + iw*3/4, cy + em/4}
		}
		if ink.Left < 0 || ink.Top < 0 || ink.Right > W || ink.Bottom > H {
			bad = append(bad, fmt.Sprintf("%q is outside the island: %v in %dx%d", l.text, ink, W, H))
			continue
		}
		for _, p := range [][2]int32{{ink.Left, ink.Top}, {ink.Right - 1, ink.Top}, {ink.Left, ink.Bottom - 1}, {ink.Right - 1, ink.Bottom - 1}} {
			if c.mask[p[1]*W+p[0]] < 128 {
				bad = append(bad, fmt.Sprintf("%q is cut by the island's edge or corners at %d,%d", l.text, p[0], p[1]))
				break
			}
		}
		// what is under the text: the median of its box's pixels by lightness
		var under []uint32
		for y := ink.Top; y < ink.Bottom; y++ {
			for x := ink.Left; x < ink.Right; x++ {
				if c.mask[y*W+x] > 0 {
					under = append(under, px[y*W+x]&0xFFFFFF)
				}
			}
		}
		if len(under) == 0 {
			continue
		}
		slices.SortFunc(under, func(a, b uint32) int { return int(1e6 * (relLum(a) - relLum(b))) })
		bg := under[len(under)/2]
		r := contrastRatio(l.color&0xFFFFFF, bg)
		key := "text"
		need := 4.5
		if lookIcon(l.font) {
			key, need = "icon", 3
		}
		if r < minRatio[key] {
			minRatio[key] = r
		}
		if r < need {
			bad = append(bad, fmt.Sprintf("%q reads at %.2f:1 (%06x on %06x), want %.1f", l.text, r, l.color&0xFFFFFF, bg, need))
		}
	}
	return bad
}

// relLum is a colour's relative luminance (WCAG).
func relLum(c uint32) float64 {
	ch := func(v uint32) float64 {
		f := float64(v&0xFF) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c>>16) + 0.7152*ch(c>>8) + 0.0722*ch(c)
}

// lookShots are the frames both tests draw: name → shot, by sheet.
func lookShots() map[string][]lookShot {
	base := DefaultIslandLook
	with := func(f func(l *IslandLook)) IslandLook { l := base; f(&l); return l }
	out := map[string][]lookShot{}
	scales := []struct {
		dpi  uint32
		dark bool
	}{{96, true}, {96, false}, {144, true}, {144, false}}
	// rest: each shape plain, with the longest date and the time, with the ring too, and the pill while a song plays
	for _, r := range IslandRests {
		for _, sc := range scales {
			l := with(func(l *IslandLook) { l.Rest = r })
			out["rest"] = append(out["rest"], lookShot{look: l, dpi: sc.dpi, dark: sc.dark, phase: phaseBar},
				lookShot{look: l, dpi: sc.dpi, dark: sc.dark, phase: phaseBar, date: true},
				lookShot{look: l, dpi: sc.dpi, dark: sc.dark, phase: phaseBar, date: true, ring: true},
				lookShot{look: l, dpi: sc.dpi, dark: sc.dark, phase: phaseBar, song: true, art: "sunset"})
		}
	}
	// player: each layout with the ring, the shortcuts beside it (so the media part is all there is)
	for _, pl := range IslandPlayers {
		for _, sc := range scales {
			l := with(func(l *IslandLook) { l.Player = pl })
			out["player"] = append(out["player"], lookShot{look: l, dpi: sc.dpi, dark: sc.dark, phase: phaseExpanded, song: true,
				art: "sunset", ring: true, sc: "off"})
		}
	}
	// shortcuts: in the island, beside it and off, as icons and as tiles, in the Card and Compact layouts
	for _, at := range []string{"in", "beside", "off"} {
		for _, tiles := range []bool{false, true} {
			for _, pl := range []string{PlayerCard, PlayerCompact} {
				for _, dark := range []bool{true, false} {
					l := with(func(l *IslandLook) { l.Player, l.Tiles = pl, tiles })
					out["shortcuts"] = append(out["shortcuts"], lookShot{look: l, dpi: 96, dark: dark, phase: phaseExpanded,
						song: true, art: "sunset", ring: true, sc: at})
				}
			}
		}
	}
	// outline: each outline with each corner style, on a dark and a light background
	for _, o := range IslandOutlines {
		for _, c := range IslandCornerStyles {
			for _, dark := range []bool{true, false} {
				l := with(func(l *IslandLook) { l.Outline, l.Corners, l.Background = o, c, BgSystem })
				out["outline"] = append(out["outline"], lookShot{look: l, dpi: 96, dark: dark, phase: phaseExpanded, song: true,
					art: "sunset", ring: true, sc: "in"})
			}
		}
	}
	// colour: each background with three album covers, and custom accents
	for _, bg := range IslandBackgrounds {
		for _, art := range []string{"sunset", "pale", "yellow"} {
			for _, dark := range []bool{true, false} {
				l := with(func(l *IslandLook) { l.Background = bg })
				out["colour"] = append(out["colour"], lookShot{look: l, dpi: 96, dark: dark, phase: phaseExpanded, song: true,
					art: art, ring: true, sc: "in"})
			}
		}
	}
	for _, acc := range []uint32{0xFFD60A, 0x1E3A8A, 0x22C55E, 0xEC4899} {
		for _, bg := range []string{BgDark, BgLight, BgArt} {
			l := with(func(l *IslandLook) { l.Accent, l.Background = acc, bg })
			out["colour"] = append(out["colour"], lookShot{look: l, dpi: 96, dark: true, phase: phaseExpanded, song: true,
				art: "sunset", ring: true, sc: "in"})
		}
	}
	// cards: a card, an answer, the recording pill and the voice pill take the look's shape, colours and outline
	job := IslandCard{ID: "job", Kind: "job", Icon: "check", Title: "Build finished", Text: "orbit-agent · 2 min 14 s",
		Buttons: []IslandButton{{ID: "open", Label: "Open", Primary: true}, {ID: "logs", Label: "Logs"}}}
	looks := []IslandLook{base,
		{Rest: RestPill, Player: PlayerWide, Background: BgDark, Outline: OutlineAccent, Corners: CornersSoft, Accent: 0x22C55E},
		{Rest: RestLine, Player: PlayerCompact, Background: BgLight, Outline: OutlineGlow, Corners: CornersSquare},
		{Rest: RestPill, Player: PlayerCover, Background: BgGlass, Outline: OutlineNone, Corners: CornersRound, Tiles: true}}
	for _, l := range looks {
		for _, dark := range []bool{true, false} {
			rec := testRecPill
			voice := &IslandCard{ID: "voice", Style: CardStyleVoice, Accent: "live", Text: "hey orbit play something calm"}
			out["cards"] = append(out["cards"],
				lookShot{look: l, dpi: 96, dark: dark, phase: phaseExpanded, cards: []IslandCard{job}, sc: "off"},
				lookShot{look: l, dpi: 96, dark: dark, phase: phaseExpanded, cards: []IslandCard{answerCard(answerShort, false, "", "")}, sc: "off"},
				lookShot{look: l, dpi: 96, dark: dark, phase: phaseMini, mini: &rec},
				lookShot{look: l, dpi: 96, dark: dark, phase: phaseVoice, voice: voice})
		}
	}
	return out
}

// lastBar is the texts of the last frame drawn.
var lastBar []string

// TestIslandLookLegibility draws every combination of player, background and corners (with each outline, shortcut
// place and style, accent and album cover in turn), each rest shape with the longest date and the ring, and the
// frames of the contact sheets, at 96 and 144 dpi in both themes, and fails on a cut or hard-to-read label.
func TestIslandLookLegibility(t *testing.T) {
	noIslandWindow(t)
	defer lookCleanup()
	minRatio := map[string]float64{"text": 99, "icon": 99}
	var shots []lookShot
	i := 0
	for _, dpi := range []uint32{96, 144} {
		for _, dark := range []bool{true, false} {
			for _, pl := range IslandPlayers {
				for _, bg := range IslandBackgrounds {
					for _, co := range IslandCornerStyles {
						i++
						l := IslandLook{Rest: IslandRests[i%len(IslandRests)], Player: pl, Background: bg, Corners: co,
							Outline: IslandOutlines[i%len(IslandOutlines)], Tiles: i%2 == 0,
							Accent: []uint32{0, 0xFFD60A, 0x1E3A8A, 0, 0xEC4899}[i%5]}
						shots = append(shots, lookShot{look: l, dpi: dpi, dark: dark, phase: phaseExpanded, song: true,
							art: []string{"sunset", "pale", "yellow", ""}[i%4], ring: i%3 != 0, sc: []string{"in", "beside", "off"}[i%3]})
					}
				}
			}
		}
	}
	for _, sheet := range lookShots() {
		shots = append(shots, sheet...)
	}
	for _, s := range shots {
		var bad []string
		labelSpy = func(c *pillCanvas, px []uint32, labels []label) {
			bad = append(bad, lookCheck(c, px, labels, minRatio)...)
			if c == &mw.pillCanvas {
				lastBar = lastBar[:0]
				for _, l := range labels {
					lastBar = append(lastBar, l.text)
				}
			}
		}
		if o := lookRender(s); o == nil || o.bits == nil {
			if s.phase == phaseBar && s.look.Rest == RestHidden {
				continue
			}
			t.Fatalf("%s: no frame", s.name())
		}
		if s.date && s.phase == phaseBar && !strings.Contains(fmt.Sprint(lastBar), "mer. 28 sept.") {
			t.Errorf("%s: the bar shows %v, not the longest date", s.name(), lastBar)
		}
		for _, b := range bad {
			t.Errorf("%s: %s", s.name(), b)
		}
	}
	t.Logf("%d frames; the lowest contrast: text %.2f:1, icons %.2f:1", len(shots), minRatio["text"], minRatio["icon"])
}

// TestRenderIslandLooks writes the contact sheets' frames, <sheet>/<n>-<shot>.png, to ORBIT_RENDER_LOOKS.
func TestRenderIslandLooks(t *testing.T) {
	dir := os.Getenv("ORBIT_RENDER_LOOKS")
	if dir == "" {
		t.Skip("ORBIT_RENDER_LOOKS not set")
	}
	noIslandWindow(t)
	defer lookCleanup()
	for sheet, shots := range lookShots() {
		os.MkdirAll(filepath.Join(dir, sheet), 0o755)
		for n, s := range shots {
			o := lookRender(s)
			path := filepath.Join(dir, sheet, fmt.Sprintf("%03d-%s.png", n, s.name()))
			if o == nil || o.bits == nil { // Hidden at rest: nothing on screen
				writeEmpty(t, path, s.dark)
				continue
			}
			top := 20
			if composeIsland(s.look).Hang { // the notch hangs from the screen's top edge
				top = -int(mw.shM + mw.offY) // the shadow's margin above the card is off screen
			}
			writeOverAt(t, path, o, s.dark, top)
		}
	}
	// the incoming call: the call island (callpopup_windows.go), which the looks don't restyle
	for _, dark := range []bool{true, false} {
		cp.dpi, cp.dark, cp.foldAmt, cp.fontDPI = 96, dark, 0, 0
		cp.cards = []islCard{{IslandCall: IslandCall{PhoneID: "ph1", Phone: "Pixel 8", Caller: "Alex Morgan", Incoming: true,
			State: "ringing", Since: time.Now()}, key: "c|ph1", kind: kRinging}}
		pw, ph := pillSize(&cp.cards[0])
		cp.curW, cp.curH = pw, ph
		islandRender()
		writeOver(t, filepath.Join(dir, "cards", "999-call-"+map[bool]string{true: "dark", false: "light"}[dark]+".png"), &cp.pillCanvas, dark)
	}
	cp.cards = nil
	cp.pillCanvas.free()
}

// writeEmpty writes the backdrop alone (a look that shows nothing).
func writeEmpty(t *testing.T, path string, dark bool) {
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	png.Encode(out, backdrop(120, 48, dark))
}

// writeOver writes frame c over the backdrop (20 px around it) to path.
func writeOver(t *testing.T, path string, c *pillCanvas, dark bool) {
	writeOverAt(t, path, c, dark, 20)
}

// writeOverAt is writeOver with top px of backdrop above the frame (below 0: the frame's top rows are off screen).
func writeOverAt(t *testing.T, path string, c *pillCanvas, dark bool, top int) {
	img := backdrop(int(c.bw)+40, int(c.bh)+20+top, dark)
	px := unsafe.Slice((*uint32)(c.bits), int(c.bw)*int(c.bh))
	for y := range int(c.bh) {
		for x := range int(c.bw) {
			p := px[y*int(c.bw)+x]
			a := p >> 24
			if a == 0 || y+top < 0 {
				continue
			}
			u := img.RGBAAt(x+20, y+top)
			ch := func(sh uint, under uint8) uint8 { // premultiplied over
				return uint8(min((p>>sh&0xFF)+uint32(under)*(255-a)/255, 255))
			}
			img.SetRGBA(x+20, y+top, color.RGBA{ch(16, u.R), ch(8, u.G), ch(0, u.B), 255})
		}
	}
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := png.Encode(out, image.Image(img)); err != nil {
		t.Fatal(err)
	}
}
