// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"cmp"
	"time"

	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// Player and controls follow the active source, including capability changes
// on the same track. The media host validates the captured item again.
func (ui *mxShelfUI) player(box ID, w, offset int32) {
	const pad, size = mxShelfPad, mxShelfArt
	it := mxw.item
	if it == nil {
		mxShelfIcon(box, mxFr(pad, 26, 48, 70), "calendar", 31, mxMediaAccent(true))
		mxShelfText(box, mxFr(pad+62, 35, w-2*pad-62, 26), mxw.idle.Title, 19, mxSemibold, mxShelfWhite, 0)
		mxShelfText(box, mxFr(pad+62, 64, w-2*pad-62, 24), mxw.idle.Sub, 14, mxRegular, mxShelfSub, 0)
		mxHit(box, mxFr(0, 0, w, mxw.lay.playerH))
		return
	}
	mxw.lay.track = it
	dim := func(v ID) {
		if mxw.skipping {
			cocoa.Send(v, "setAlphaValue:", float64(mxSkipDim))
		}
	}
	art := mxFr(pad, 7, size, size)
	if mxw.art != 0 {
		v := mxImageView(box, art, mxw.art, 10)
		layer := cocoa.Send(v, "layer")
		cocoa.Send(layer, "setBorderWidth:", 0.5)
		cocoa.Send(layer, "setBorderColor:", cocoa.Get[uintptr](mxColor(0xffffff, 0.14), "CGColor"))
		dim(v)
	} else {
		dim(mxChip(box, art, 0x222226, 1, 10))
		dim(mxShelfIcon(box, art, "music.note", 36, mxMediaAccent(true)))
	}
	const tx = pad + size + 18
	name := mxMediaName(it)
	sub := cmp.Or(CleanDisplay(it.Artist, 100), CleanDisplay(it.Album, 100), CleanDisplay(it.Device, 64))
	if sub == name {
		sub = ""
	}
	dim(mxShelfText(box, mxFr(tx-2, 6, w-pad-tx+4, 25), name, 19, mxSemibold, mxShelfWhite, 0))
	if mxw.err != "" {
		v := mxShelfText(box, mxFr(tx-2, 32, w-pad-tx+4, 20), mxw.err, 13, mxMedium, mxShelfRed, 0)
		cocoa.Send(v, "setToolTip:", cocoa.String(mxw.err))
	} else {
		dim(mxShelfText(box, mxFr(tx-2, 32, w-pad-tx+4, 20), sub, 14, mxRegular, mxShelfSub, 0))
	}
	mxHit(box, mxFr(0, 0, w, mxw.lay.playerH))
	mxw.lay.open = [4]float64{pad, float64(offset), float64(w - pad), float64(offset + 96)}
	ui.transport(box, tx, w-pad, *it)
	if it.DurationMs > 0 {
		ui.progress(box, w, offset, *it)
	}
}

func (ui *mxShelfUI) transport(box ID, left, right int32, it MediaIslandItem) {
	host := mxShelfHost()
	buttons := mxMediaButtons(&it, true)
	if it.CanShuffle && host != nil && host.ToggleShuffle != nil {
		buttons = append([]mxBtn{{Act: "shuffle", Symbol: "shuffle", Tip: "Shuffle"}}, buttons...)
	}
	if it.CanRepeat && host != nil && host.ToggleRepeat != nil {
		b := mxBtn{Act: "repeat", Symbol: "repeat", Tip: "Repeat"}
		switch it.RepeatMode {
		case 1:
			b.Symbol, b.Tip = "repeat.1", "Repeat one"
		case 2:
			b.Tip = "Repeat all"
		}
		buttons = append(buttons, b)
	}
	// Keep play in the middle when only one mode is supported.
	const btn = 35
	center := (left + right) / 2
	gap := (right - left + 10 - btn) / 4
	for _, b := range buttons {
		x := center - btn/2
		ic, size, on := uint32(mxShelfWhite), 17.0, false
		switch b.Act {
		case "shuffle":
			x -= 2 * gap
			ic, size, on = 0xaaaab0, 15, it.Shuffle
		case "repeat":
			x += 2 * gap
			ic, size, on = 0xaaaab0, 15, it.RepeatMode != 0
		case model.MediaPrevious:
			x -= gap
			b.Tip = "Previous track"
		case model.MediaNext:
			x += gap
			b.Tip = "Next track"
		case model.MediaPlayPause:
			ic, size = 0x080808, 15
			b.Tip += " music"
		}
		if on {
			ic = mxMediaAccent(true)
		}
		f := mxFr(x, 59, btn, btn)
		if b.Style == mxBig {
			mxChip(box, f, mxShelfWhite, 1, float64(btn)/2)
		}
		mxShelfIcon(box, f, b.Symbol, size, ic)
		ui.button(box, f, b.Tip, on, func(host *MediaIslandHost) {
			if host == nil || !mxSameTrack(&it, mxw.item) {
				return
			}
			switch b.Act {
			case "shuffle":
				if host.ToggleShuffle != nil {
					mxShelfMediaAction(it, func() error { return host.ToggleShuffle(it) })
				}
			case "repeat":
				if host.ToggleRepeat != nil {
					mxShelfMediaAction(it, func() error { return host.ToggleRepeat(it) })
				}
			default:
				mxMediaControl(host, b.Act)
			}
		})
	}
}

func mxShelfMediaAction(item MediaIslandItem, run func() error) {
	mxw.err = ""
	go func() {
		err := run()
		cocoa.Async(func() {
			if !mxSameTrack(&item, mxw.item) {
				return
			}
			if err != nil {
				mxw.err, mxw.errAt = CleanDisplay(err.Error(), 120), time.Now()
				mxw.seek = mxShelfSeek{}
			}
			mxMediaRefresh()
		})
	}()
}

func (ui *mxShelfUI) progress(box ID, w, offset int32, it MediaIslandItem) {
	const y = 112
	x, bw := mxShelfTrackRoom(w, it.DurationMs)
	tint := mxMediaAccent(true)
	l := &mxw.lay
	l.elapsed = mxLabel(box, mxFr(18, y-6, x-23, 16), "", 11, mxRegular, mxColor(mxShelfSub, 1), true, 0)
	l.remaining = mxLabel(box, mxFr(x+bw+5, y-6, w-x-bw-23, 16), "", 11, mxRegular, mxColor(mxShelfSub, 1), true, 1)
	track := mxFr(x, y, bw, 4)
	mxChip(box, track, 0x414143, 1, 2)
	l.fill = mxBarFill(box, track, tint, 1)
	l.progRect, l.progW = [3]float64{track.X, track.Y + float64(offset), track.H}, track.W
	host := mxShelfHost()
	if !it.CanSeek || host == nil || host.Seek == nil || mxw.skipping {
		return
	}
	// The thumb shares the fill's keyframes, so no per-frame timer or
	// stretch transform is necessary.
	caBegin(nil)
	l.thumb = cocoa.Send(cocoa.Class("CALayer"), "layer")
	cocoa.Send(l.thumb, "setBounds:", cocoa.Rect{W: 9, H: 9})
	cocoa.Send(l.thumb, "setPosition:", cocoa.Point{X: 2, Y: 2})
	cocoa.Send(l.thumb, "setCornerRadius:", 4.5)
	cocoa.Send(l.thumb, "setBackgroundColor:", cocoa.Get[uintptr](mxColor(tint, 1), "CGColor"))
	cocoa.Send(cocoa.Send(l.fill, "superlayer"), "setMasksToBounds:", false)
	cocoa.Send(cocoa.Send(l.fill, "superlayer"), "addSublayer:", l.thumb)
	caCommit()

	f := mxFr(x-5, y-10, bw+10, 24)
	slider := cocoa.Send(cocoa.Send(cocoa.Class("OrbitShelfSlider"), "alloc"), "initWithFrame:", f)
	cocoa.Send(slider, "setAccessibilityElement:", true)
	cocoa.Send(slider, "setAccessibilityRole:", cocoa.String("AXSlider"))
	cocoa.Send(slider, "setAccessibilityLabel:", cocoa.String("Track position"))
	cocoa.Send(slider, "setAccessibilityMinValue:", caNum(0))
	cocoa.Send(slider, "setAccessibilityMaxValue:", caNum(float64(it.DurationMs)/1000))
	l.slider = mxAdd(box, slider, f)
}

func defineShelfSlider() {
	step := func(delta int64) func(ID, cocoa.SEL) bool {
		return func(self ID, _ cocoa.SEL) bool {
			defer cocoa.Recover("island seek")
			if self != mxw.lay.slider || mxLiveShelf(self) == nil || !mxCanSeek() {
				return false
			}
			now := time.Now()
			item := *mxw.item
			pos := mediaPos(mxw.seek.shown(&item, now), now)
			mxCommitSeek(item, max(0, min(item.DurationMs, pos+delta)))
			return true
		}
	}
	cocoa.Define("OrbitShelfSlider", "OrbitIslandHit", nil,
		cocoa.Method{Sel: "accessibilityPerformIncrement", Fn: step(5000)},
		cocoa.Method{Sel: "accessibilityPerformDecrement", Fn: step(-5000)},
	)
}

func mxCanSeek() bool {
	l := mxw.lay
	return l.slider != 0 && mxSameTrack(l.track, mxw.item) && mxw.item.CanSeek && !mxw.skipping &&
		mxw.item.DurationMs > 0 && mxw.item.DurationMs == l.track.DurationMs && !islandPlain()
}

// A horizontal scrub takes the entire gesture, including mouse-up outside
// the bar. One request is issued at release, never one per movement.
func mxScrub(kind int, ev ID) bool {
	if kind != mxMouseDown && !mxw.seek.dragging {
		return false
	}
	if !mxCanSeek() {
		was := mxw.seek.dragging
		mxw.seek = mxShelfSeek{}
		return was
	}
	l := mxw.lay
	x, y := mxw.p.boxPoint(ev, l.content)
	left, top := l.progRect[0], l.progRect[1]
	if kind == mxMouseDown {
		if x < left-5 || x > left+l.progW+5 || y < top-10 || y > top+14 {
			return false
		}
		mxw.seek = mxShelfSeek{item: *mxw.item, dragging: true}
		mxw.down, mxw.slid = false, false
	}
	s := &mxw.seek
	if !mxSameTrack(&s.item, mxw.item) {
		*s = mxShelfSeek{}
		return true
	}
	s.pos = mxSeekPosition(x, left, l.progW, s.item.DurationMs)
	if kind == mxMouseUp {
		mxCommitSeek(s.item, s.pos)
	} else {
		now := time.Now()
		mxMediaProgress(now)
		mxShelfTime(now)
	}
	return true
}

func mxCommitSeek(item MediaIslandItem, pos int64) {
	host := mxShelfHost()
	if host == nil || host.Seek == nil || !mxCanSeek() || !mxSameTrack(&item, mxw.item) {
		mxw.seek = mxShelfSeek{}
		return
	}
	now := time.Now()
	mxw.seek = mxShelfSeek{item: *mxw.item, pos: pos, until: now.Add(pressQuietLocal)}
	mxMediaProgress(now)
	mxShelfTime(now)
	mxShelfMediaAction(item, func() error { return host.Seek(item, pos) })
}

func mxShelfTime(now time.Time) bool {
	l := &mxw.lay
	if l.elapsed == 0 || !mxSameTrack(l.track, mxw.item) {
		return false
	}
	it := mxw.seek.shown(mxw.item, now)
	pos := mediaPos(it, now)
	if mxw.skipping {
		pos = 0
	}
	elapsed, remaining := mxTrackTimes(pos, it.DurationMs)
	cocoa.Send(l.elapsed, "setStringValue:", cocoa.String(elapsed))
	cocoa.Send(l.remaining, "setStringValue:", cocoa.String(remaining))
	if l.slider != 0 {
		cocoa.Send(l.slider, "setAccessibilityValue:", caNum(float64(pos)/1000))
		cocoa.Send(l.slider, "setAccessibilityValueDescription:", cocoa.String(elapsed+" elapsed"))
	}
	return it.Playing && !it.At.IsZero() && pos < it.DurationMs && !mxw.skipping
}

// The display server animates the track. Only its text and any active
// capture clock update each second, without rebuilding the panel.
func mxShelfTick(now time.Time) {
	next := false
	update := func(ui *mxShelfUI) {
		if ui.timer != 0 && !ui.since.IsZero() {
			cocoa.Send(ui.timer, "setStringValue:", cocoa.String(mxDuration(now.Sub(ui.since))))
			next = true
		}
	}
	if mxw.phase == phaseExpanded && mxw.at != nil && !mxw.at.callOn {
		next = mxShelfTime(now)
		update(&mxw.lay.shelf)
	}
	for _, d := range mxw.disps {
		if d.callOn && d.call == mxCallShowsCard {
			update(&d.callShelf)
		}
	}
	if next && !mxw.tickPending {
		mxw.tickPending = true
		cocoa.AfterExact(time.Second, func() {
			mxw.tickPending = false
			mxShelfTick(time.Now())
		})
	}
}
