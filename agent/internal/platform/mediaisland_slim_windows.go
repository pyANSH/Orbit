// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"math"
	"strings"
	"time"
	"unsafe"
)

// The bar with content, the targets, the battery ring, the slim cards and the floating shortcuts of the Windows
// island (the open island's media part is mediaisland_player_windows.go's):
//
//	Pill's bar    ( ◉ Midnight City                    ◎ )      what plays or a waiting card; the ring
//	any bar       ( 14:05 ◎ )   ( ◎ )   ( ━ )                    the time (island.showTime), the ring, or the plain bar
//	open          (🔒 ☾ 🔔 ▢)  ( the player layout …          ◎ ⚙ )
//	+ a card                   ( (⏱) Focus 2/4      24:13 [Pause][Stop] )   buttons inline when they fit (not Card)
//
// The battery ring (◎, islandbattery.go) has an arc per device; the mouse on it names them in the text column.
// The shortcuts float in their own pill beside the island (left, or right when the screen's edge is too near):
// drawn into the same layered window (mw.comp), their targets relative to the card's corner like the rest, so
// hit-testing, hover and the leave delay work across both; the mouse on a shortcut names it in the text column.
// They are round icons, or tiles with their names (island.shortcutStyle).

// mediaTargetRect is the drawn rect of the first target with act.
func mediaTargetRect(act string) (rect, bool) {
	for _, t := range mw.targets {
		if t.act == act {
			return t.r, true
		}
	}
	return rect{}, false
}

// mediaTarget draws a target's background into c (moved by dx, dy) and returns its labels.
func mediaTarget(c *pillCanvas, px []uint32, t miTarget, hot bool, lk islandLook, cardAcc uint32, now time.Time, dx, dy int32) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	r := rect{t.r.Left + dx, t.r.Top + dy, t.r.Right + dx, t.r.Bottom + dy}
	bg, fg, font, glyph, spin := uint32(0), lk.fg, mfIcon, t.icon, false
	switch t.kind {
	case tkChip:
		font, glyph = mfChip, t.text
		bg = lk.btn
		if t.sel {
			bg = lk.accent
			fg = readableOn(bg)
		}
		if hot {
			bg = mix(bg, lk.fg, 0.1)
		}
	case tkCardBtn:
		font, glyph, bg = mfChip, t.text, lk.btn
		if t.sel {
			bg = cardAcc
			fg = readableOn(bg)
		}
		if hot {
			bg = mix(bg, lk.fg, 0.1)
		}
	case tkQuiet: // ⚙ / ×: only a glyph until hovered
		fg = lk.quiet
		if hot {
			bg, fg = lk.btnHot, lk.fg
		}
	case tkPlay:
		bg, fg = lk.fg, mix(lk.body0, lk.body1, 0.5)
		if hot {
			bg = mix(bg, lk.accent, 0.3)
		}
		if t.r.Bottom-t.r.Top >= s(36) {
			font = mfIconBig
		}
	case tkControl:
		if hot {
			bg = lk.btnHot
		}
	case tkShortcut:
		font, bg = mfIconBig, lk.btn
		if t.side && !t.tile { // the floating pill: only glyphs until hovered (tiles keep theirs)
			bg = 0
		}
		if hot {
			bg = lk.btnHot
		}
		look := mw.sc.lookOf(now, mw.more)
		if t.act != actMore {
			look = mw.sc.look(now, strings.TrimPrefix(t.act, actSc))
		}
		switch look {
		case scArmed:
			bg, fg = lk.bad, 0xFFFFFF
			if hot {
				bg = mix(bg, 0xFFFFFF, 0.12)
			}
		case scRunning:
			fg, spin = lk.quiet, true
		case scOK:
			bg, fg, glyph = lk.ok, 0xFFFFFF, mglyphCheck
		case scFailed:
			bg, fg, glyph = lk.bad, 0xFFFFFF, mglyphFail
		}
	case tkListen: // the Listen and Record group (mediaisland_listen_windows.go)
		font = mfIconBig
		bg, fg = listenColors(strings.TrimPrefix(t.act, actListen), t.side, t.tile, hot, lk)
	}
	if t.tile {
		return mediaTile(c, px, r, t, bg, fg, glyph, spin, hot, lk, now)
	}
	if bg != 0 {
		c.fillRound(px, r, float64(r.Bottom-r.Top)/2, bg, false)
	}
	if spin { // a running shortcut: an arc turning around its button
		cx, cy := float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2
		turn := float64(now.UnixMilli()%900) / 900 * 2 * math.Pi
		c.strokeArc(px, cx, cy, float64(r.Right-r.Left)/2-float64(s(2)), float64(s(2)), turn, 1.4*math.Pi, lk.accent, 1)
	}
	return []label{{font, fg, glyph, r, dtText | dtCenter}}
}

// batteryColor is an arc's colour: charging green, low amber, very low red, else the text's.
func batteryColor(b IslandBattery, lk islandLook) uint32 {
	switch batteryTone(b) {
	case 1:
		return lk.ok
	case 2:
		if mw.dark {
			return 0xF59E0B
		}
		return 0xD97706
	case 3:
		return lk.bad
	}
	return mix(lk.fg, mix(lk.body0, lk.body1, 0.5), 0.08)
}

// mediaRing draws the battery ring into r (a square): one arc per device, outer first, on a faint track.
func mediaRing(c *pillCanvas, px []uint32, r rect, lk islandLook) {
	list := mw.batts
	R := float64(r.Right-r.Left) / 2
	cx, cy := float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2
	radii, wd := batteryRadii(len(list), R)
	track := mix(mix(lk.body0, lk.body1, 0.5), lk.fg, 0.14)
	for i, b := range list {
		c.fillArc(px, cx, cy, radii[i], wd, 0, 2*math.Pi, track)
		c.fillArc(px, cx, cy, radii[i], wd, 0, batteryArc(b.Level), batteryColor(b, lk))
	}
}

// mediaBarLayout draws the bar while it holds something (mediaBarSlim) and returns its labels, and the art's rect
// when what plays shows (drawn by mediaRender): the Pill shows what plays or a waiting card; with island.showTime
// the time; the battery ring at the right (alone: centred).
func mediaBarLayout(px []uint32, W, H int32, lk islandLook, now time.Time) ([]label, rect, bool) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	right := W - s(12)
	t := mediaBarTime(now)
	content := t != "" || mediaStyle().BarText && (mw.item != nil || len(mw.cards) > 0)
	if mediaRingOn() {
		d := H - 2*s(4)
		r := rect{W - s(5) - d, (H - d) / 2, W - s(5), (H-d)/2 + d}
		if !content {
			r = rect{(W - d) / 2, (H - d) / 2, (W-d)/2 + d, (H-d)/2 + d}
		}
		mediaRing(&mw.pillCanvas, px, r, lk)
		right = r.Left - s(8)
	}
	if t != "" { // the time, centred in what the ring leaves
		return []label{{mfChip, lk.fg, t, rect{0, 0, right + s(12), H}, dtText | dtCenter}}, rect{}, false
	}
	if !mediaStyle().BarText {
		return nil, rect{}, false
	}
	it := mw.item
	switch {
	case len(mw.cards) > 0: // a card waits: its icon in its colour and its title
		c := mw.cards[0]
		ic := rect{s(7), (H - s(16)) / 2, s(23), (H + s(16)) / 2}
		return []label{{mfIcon, cardAccent(c, mw.dark, lk.accent), islandGlyph(cardIcon(c)), ic, dtText | dtCenter},
			{mfChip, lk.fg, cardTitle(c), rect{ic.Right + s(7), 0, right, H}, dtText}}, rect{}, false
	case it != nil:
		a := H - 2*s(5)
		art := rect{s(6), (H - a) / 2, s(6) + a, (H-a)/2 + a}
		col := lk.fg
		if !it.Playing {
			col = lk.sub
		}
		return []label{{mfChip, col, mediaName(it), rect{art.Right + s(8), 0, right, H}, dtText}}, art, true
	}
	return nil, rect{}, false
}

// slimCardButtons are a slim card's button widths, and whether they fit inline at its right (else they get a row
// under its text).
func slimCardButtons(c IslandCard, W int32) ([]int32, bool) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	want := make([]int32, len(c.Buttons))
	total := int32(0)
	for i, b := range c.Buttons {
		want[i] = max(mediaTextWidth(mfChip, CleanDisplay(b.Label, 24))+2*s(14), s(56))
		total += want[i] + s(6)
	}
	if len(want) > 0 && total-s(6) <= W*42/100 {
		return want, true
	}
	tx := s(12) + s(32) + s(12)
	if c.Thumb != "" {
		tx = s(12) + thumbW(s(32)) + s(12)
	}
	return fitButtons(want, W-s(12)-tx, s(8), s(56)), false
}

// cardSlim: the card shows in the slim layout's one-line section (cards with progress keep their own).
func cardSlim(c IslandCard) bool {
	_, prog := cardProgress(c)
	return mediaSlim() && !prog && !cardWide(c) && !cardAnswer(c) && !cardRoomy(c)
}

// mediaSlimCardSection lays out and draws the first island card in a slim layout: a round icon, the title and
// text, the countdown, the buttons (inline at the right when they fit) and "+N" (cards waiting); a hairline under
// it when the media part follows.
func mediaSlimCardSection(px []uint32, W int32, lk islandLook, now time.Time) []label {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	c := mw.cards[0]
	acc := cardAccent(c, mw.dark, lk.accent)
	mid := mix(lk.body0, lk.body1, 0.5)
	pad, T, d := s(12), s(mSlimCardH), s(32)
	var labels []label
	ic := rect{pad, (T - d) / 2, pad + d, (T-d)/2 + d}
	if r, ok := mediaThumb(px, c, ic.Left, ic.Top, d); ok { // a picture instead (islandthumb.go)
		ic.Right = r
	} else {
		mw.fillRound(px, ic, float64(d)/2, mix(mid, acc, 0.24), false)
		labels = append(labels, label{mfIcon, legibleOn(acc, lk.fg, 3, mix(mid, acc, 0.24)), islandGlyph(cardIcon(c)), ic, dtText | dtCenter})
	}
	right := W - pad
	if more := cardMore(mw.cards); more != "" {
		w := mediaTextWidth(mfSmall, more) + s(12)
		r := rect{right - w, (T - s(18)) / 2, right, (T-s(18))/2 + s(18)}
		mw.fillRound(px, r, float64(r.Bottom-r.Top)/2, lk.btn, false)
		labels = append(labels, label{mfSmall, lk.sub, more, r, dtText | dtCenter})
		right = r.Left - s(8)
	}
	ws, inline := slimCardButtons(c, W)
	bh := s(mSlimCardBtn)
	addBtn := func(b IslandButton, r rect) {
		mw.targets = append(mw.targets, miTarget{r: r, hit: grow(r, s(3), s(4)), act: actCardBtn + b.ID,
			text: CleanDisplay(b.Label, 24), sel: b.Primary, kind: tkCardBtn, card: c.ID})
	}
	if inline {
		x := right
		for _, w := range ws {
			x -= w + s(6)
		}
		x += s(6)
		right = x - s(12)
		for i, b := range c.Buttons {
			addBtn(b, rect{x, (T - bh) / 2, x + ws[i], (T-bh)/2 + bh})
			x += ws[i] + s(6)
		}
	}
	if cd := cardCountdown(c.Ends, now); cd != "" {
		w := mediaTextWidth(mfBig, cd)
		labels = append(labels, label{mfBig, acc, cd, rect{right - w, 0, right, T}, dtText | dtRight})
		right -= w + s(12)
	}
	tx := ic.Right + s(12)
	revealed := mw.inside
	if t := cardText(c, revealed); t != "" {
		font, col := mfSub, lk.sub
		if c.Secret { // a code reads better large (and keeps its size when it shows)
			font = mfTitle
			if revealed {
				col = lk.fg
			}
		}
		labels = append(labels, label{mfTitle, lk.fg, cardTitle(c), rect{tx, T/2 - s(19), right, T/2 + s(1)}, dtText},
			label{font, col, t, rect{tx, T/2 + s(1), right, T/2 + s(18)}, dtText})
	} else {
		labels = append(labels, label{mfTitle, lk.fg, cardTitle(c), rect{tx, 0, right, T}, dtText})
	}
	if !inline {
		x, by := tx, T-s(4)
		for i, b := range c.Buttons {
			addBtn(b, rect{x, by, x + ws[i], by + bh})
			x += ws[i] + s(8)
		}
	}
	if mediaOn() { // the media part follows: a hairline between the two
		y := float64(s(mediaCardH(c))) - 0.5
		mw.fillBar(px, float64(pad), float64(W-pad), y, 1, mix(mid, lk.fg, 0.1))
	}
	return labels
}

// mediaFloatLayout lays the floating shortcuts out: a pill beside the open island (mw.sideR, relative to the card's
// corner), level with its first row, with Home's shortcuts and ⋯ in up to two rows and the Listen and Record group
// as a column at its right end (round icons, or tiles; mediaisland_listen_windows.go).
func mediaFloatLayout(W, H int32) {
	s := func(v int32) int32 { return pxAt(v, mw.dpi) }
	cols, rows := int32(mediaScCols()), int32(mediaScRows())
	tiles := mediaTilesOn()
	btn, bh, pad, gap := s(mFloatBtn), s(mFloatBtn), s(mFloatPad), s(mFloatGap)
	if tiles {
		btn, bh, pad = s(scFloatTileW), s(scFloatTileH), s(6)
	}
	cw := cols*btn + max(cols-1, 0)*gap // the shortcuts' columns
	switch {                            // … and the group's column after them
	case len(mediaListenSlots()) == 0:
	case cols > 0:
		cw += s(mListenSep) + btn
	default:
		cw = btn
	}
	sw, sh := 2*pad+cw, 2*pad+rows*bh+(rows-1)*gap
	band := min(H, max(s(min(mediaPlayerH(), 64)), sh))
	top := (band - sh) / 2
	if !mediaTop() {
		top = H - band + (band-sh)/2
	}
	left := -s(mFloatSep) - sw
	if !mediaSideLeft(sw + s(mFloatSep)) {
		left = W + s(mFloatSep)
	}
	mw.sideR = rect{left, top, left + sw, top + sh}
	hy := pad
	if rows > 1 {
		hy = gap / 2
	}
	mediaScGrid(left+pad, top+pad, btn, bh, gap, gap, left+sw-pad-btn, hy, true, tiles)
}

// mediaSideLeft: the floating shortcuts go left of the island (need device px), unless its monitor's edge is too
// near there and not on the right.
func mediaSideLeft(need int32) bool {
	r, _ := mediaRect()
	mon := monitorAt(mw.mons, r.cx(), r.cy())
	need += pxAt(mShadow, mw.dpi)
	return r.L-need >= mon.Work.L || r.R+need > mon.Work.R
}

// mediaSideRender draws the floating shortcuts' pill on its shadow and puts it and the card (mw.out) together into
// mw.comp, the frame that goes on screen (mediaFinal); ca fades the pill with the content. Without the pill the card
// alone goes on screen.
func mediaSideRender(lk islandLook, now time.Time, ca float64) {
	sr := mw.sideR
	mw.final, mw.offX, mw.offY = nil, 0, 0
	if sr.Right <= sr.Left || mw.out.bmp == 0 {
		return
	}
	s := func(v int32) float64 { return float64(pxAt(v, mw.dpi)) }
	sw, sh := sr.Right-sr.Left, sr.Bottom-sr.Top
	c := &mw.sideC
	if !c.ensure(sw, sh) {
		return
	}
	px := c.begin()
	rad := float64(min(sh, 2*pxAt(mFloatPad, mw.dpi)+pxAt(mFloatBtn, mw.dpi))) / 2 // a row's capsule ends, two rows or one
	if mediaTilesOn() {                                                            // tiles sit in a rounded box, not a capsule
		rad = s(scTileRad + 6)
	}
	fw, fh := float64(sw), float64(sh)
	c.fillRoundShade(px, rect{0, 0, sw, sh}, rad, func(x, y int32) uint32 {
		return mix(lk.edge0, lk.edge1, float64(y)/fh)
	}, 0, true)
	c.fillRoundShade(px, rect{1, 1, sw - 1, sh - 1}, rad-1, func(x, y int32) uint32 {
		t := min(max(0.78*float64(x)/fw+0.22*float64(y)/fh, 0), 1)
		return mix(lk.body0, lk.body1, t*t*(3-2*t))
	}, 0, false)
	var labels []label
	for ti, t := range mw.targets {
		if t.side {
			labels = append(labels, mediaTarget(c, px, t, ti == mw.hover, lk, lk.accent, now, -sr.Left, -sr.Top)...)
		}
	}
	if labelSpy != nil {
		labelSpy(c, px, labels)
	}
	procSetBkMode.Call(c.mem, 1) // TRANSPARENT
	old, _, _ := procSelectObject.Call(c.mem, mw.fonts[mfTitle])
	for _, l := range labels {
		drawText(c.mem, mw.fonts[l.font], l.color, l.text, l.r, l.flags)
	}
	procSelectObject.Call(c.mem, old)
	c.finish(px)
	strength := 0.16
	if mw.dark {
		strength = 0.42
	}
	m := mw.shM
	if !c.shadowInto(&mw.sideOut, m, rad, s(3), s(5), strength) {
		return
	}
	W, H := mw.curW, mw.curH
	ox, oy := min(-m, sr.Left-m), min(-m, sr.Top-m)
	ex, ey := max(W+m, sr.Right+m), max(H+m, sr.Bottom+m)
	if !mw.comp.ensure(ex-ox, ey-oy) {
		return
	}
	procGdiFlush.Call()
	dst := unsafe.Slice((*uint32)(mw.comp.bits), int(mw.comp.bw)*int(mw.comp.bh))
	clear(dst)
	over := func(src *pillCanvas, x0, y0 int32, k float64) {
		sp := unsafe.Slice((*uint32)(src.bits), int(src.bw)*int(src.bh))
		for y := range src.bh {
			row := (y+y0)*mw.comp.bw + x0
			for x := range src.bw {
				p := sp[y*src.bw+x]
				if p == 0 {
					continue
				}
				if k < 1 { // premultiplied: every channel scales
					p = scalePM(p, k)
				}
				a := p >> 24
				i := row + x
				if a == 0xFF || dst[i] == 0 {
					dst[i] = p
					continue
				}
				dst[i] = addPM(p, scalePM(dst[i], float64(255-a)/255))
			}
		}
	}
	over(&mw.out, -m-ox, -m-oy, 1)
	over(&mw.sideOut, sr.Left-m-ox, sr.Top-m-oy, ca)
	mw.offX, mw.offY = -m-ox, -m-oy
	mw.final = &mw.comp
}

// scalePM scales a premultiplied BGRA pixel by k (0..1).
func scalePM(p uint32, k float64) uint32 {
	ch := func(sh uint) uint32 { return uint32(float64(p>>sh&0xFF)*k + 0.5) }
	return ch(24)<<24 | ch(16)<<16 | ch(8)<<8 | ch(0)
}

// addPM adds two premultiplied pixels (saturating).
func addPM(a, b uint32) uint32 {
	ch := func(sh uint) uint32 { return min(a>>sh&0xFF+b>>sh&0xFF, 0xFF) }
	return ch(24)<<24 | ch(16)<<16 | ch(8)<<8 | ch(0)
}
