// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"strings"
	"time"

	"orbit/internal/cocoa"
)

const (
	mxShelfWhite = 0xf5f5f7
	mxShelfSub   = 0xb8bac1
	mxShelfRed   = 0xff8278
	mxShelfAmber = 0xffcb66
	mxShelfTile  = 0x19191b
)

// Each layout owns its exact button actions. AppKit can finish tracking a
// press after a call, a song change or a device update replaced the layout.
// Only the button that belongs to the current box may dispatch that action.
type mxShelfAction struct {
	button ID
	staged bool // selected file row can initiate a local drag
	run    func(*MediaIslandHost)
	drop   func(*MediaIslandHost, []string) bool
}

type mxShelfUI struct {
	d       *mxDisp
	nav     *mxShelfNav
	actions []mxShelfAction
	timer   ID
	since   time.Time
}

func initShelf(ui *mxShelfUI, d *mxDisp, nav *mxShelfNav) *mxShelfUI {
	*ui = mxShelfUI{d: d, nav: nav}
	return ui
}

func mxLiveShelf(view ID) *mxShelfUI {
	p := islandOf.Get(cocoa.Send(view, "window"))
	if p == nil || !p.shown || p.goal.Passive || islandPlain() && !mxw.plain {
		return nil
	}
	for _, d := range mxw.disps {
		if d.p != p {
			continue
		}
		if d.callOn {
			return &d.callShelf
		}
		if d == mxw.at {
			return &mxw.lay.shelf
		}
	}
	return nil
}

func mxActionFor(button ID) *mxShelfAction {
	ui := mxLiveShelf(button)
	if ui == nil {
		return nil
	}
	i := int(cocoa.Get[int64](button, "tag"))
	if i < 0 || i >= len(ui.actions) || ui.actions[i].button != button {
		return nil
	}
	return &ui.actions[i]
}

func mxShelfHost() *MediaIslandHost {
	mxm.Lock()
	defer mxm.Unlock()
	return mxm.host
}

// The borderless NSButton covers both icon and label. It accepts the first
// click without making the panel key. Its layer supplies the hover highlight.
func defineShelfClasses() {
	highlight := func(on bool) func(ID, cocoa.SEL, ID) {
		return func(self ID, _ cocoa.SEL, ev ID) {
			defer cocoa.Recover("island button hover")
			a := 0.0
			if on {
				a = 0.10
			}
			cocoa.Send(cocoa.Send(self, "layer"), "setBackgroundColor:", cocoa.Get[uintptr](mxColor(0xffffff, a), "CGColor"))
		}
	}
	cocoa.Define("OrbitShelfButton", "OrbitIslandButton", nil,
		cocoa.Method{Sel: "needsPanelToBecomeKey", Fn: func(self ID, _ cocoa.SEL) bool { return false }},
		cocoa.Method{Sel: "mouseEntered:", Fn: highlight(true)},
		cocoa.Method{Sel: "mouseExited:", Fn: highlight(false)},
		cocoa.Method{Sel: "shelfPress:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
			defer cocoa.Recover("island shelf action")
			if a := mxActionFor(self); a != nil && a.run != nil {
				a.run(mxShelfHost())
			}
		}},
	)
	defineShelfDrop()
	defineShelfSlider()
}

func (ui *mxShelfUI) button(box ID, f cocoa.Rect, label string, selected bool, run func(*MediaIslandHost)) ID {
	return ui.control(box, f, label, selected, mxShelfAction{run: run})
}

func (ui *mxShelfUI) control(box ID, f cocoa.Rect, label string, selected bool, action mxShelfAction) ID {
	class := "OrbitShelfButton"
	if action.staged {
		class = "OrbitShelfFiles"
	} else if action.drop != nil {
		class = "OrbitShelfDrop"
	}
	btn := cocoa.Send(cocoa.Send(cocoa.Class(class), "alloc"), "initWithFrame:", f)
	cocoa.Send(btn, "setTitle:", cocoa.String(""))
	cocoa.Send(btn, "setBordered:", false)
	cocoa.Send(btn, "setTarget:", btn)
	cocoa.Send(btn, "setAction:", cocoa.Sel("shelfPress:"))
	cocoa.Send(btn, "setTag:", int64(len(ui.actions)))
	cocoa.Send(btn, "setToolTip:", cocoa.String(label))
	cocoa.Send(btn, "setAccessibilityLabel:", cocoa.String(label))
	if selected {
		cocoa.Send(btn, "setAccessibilityValue:", cocoa.String("Selected"))
	}
	cocoa.Send(btn, "setWantsLayer:", true)
	cocoa.Send(cocoa.Send(btn, "layer"), "setCornerRadius:", min(f.H/2, 10.0))
	if action.drop != nil {
		types := []ID{cocoa.String("public.file-url")}
		if !action.staged {
			types = append(types, cocoa.String(mxShelfDragType))
		}
		cocoa.Send(btn, "registerForDraggedTypes:", cocoa.Array(types...))
	}
	area := cocoa.Send(cocoa.Send(cocoa.Class("NSTrackingArea"), "alloc"), "initWithRect:options:owner:userInfo:", cocoa.Rect{}, uint64(0x01|0x80|0x200), btn, ID(0))
	cocoa.Send(btn, "addTrackingArea:", area)
	cocoa.Release(area)
	action.button = btn
	ui.actions = append(ui.actions, action)
	return mxAdd(box, btn, f)
}

func mxShelfIcon(box ID, f cocoa.Rect, name string, size float64, color uint32) ID {
	img := mxSymbol(name, "", size, mxMedium)
	if img == 0 {
		img = mxSymbol(islandSymbolDefault, "", size, mxMedium)
	}
	v := mxImageView(box, f, img, 0)
	cocoa.Send(v, "setImageScaling:", uint64(0))
	cocoa.Send(v, "setContentTintColor:", mxColor(color, 1))
	cocoa.Send(v, "setAccessibilityElement:", false)
	return v
}

func mxShelfText(box ID, f cocoa.Rect, text string, size, weight float64, color uint32, align int64) ID {
	return mxLabel(box, f, text, size, weight, mxColor(color, 1), false, align)
}

// Text under a named control must not become a second VoiceOver stop.
func mxShelfButtonText(box ID, f cocoa.Rect, text string, size, weight float64, color uint32, align int64) {
	cocoa.Send(mxShelfText(box, f, text, size, weight, color, align), "setAccessibilityElement:", false)
}

func (ui *mxShelfUI) pill(box ID, f cocoa.Rect, title, tip string, style int, run func(*MediaIslandHost)) ID {
	bg, fg := uint32(0x252527), uint32(mxShelfWhite)
	switch style {
	case mxBig:
		bg, fg = mxShelfWhite, 0x111113
	case mxRed:
		fg = mxShelfRed
	case mxOn:
		fg = mxMediaAccent(true)
	}
	mxChip(box, f, bg, 1, f.H/2)
	mxShelfButtonText(box, cocoa.Rect{X: f.X + 2, Y: f.Y + (f.H-16)/2, W: f.W - 4, H: 17}, title, 12, mxMedium, fg, 2)
	return ui.button(box, f, tip, style == mxOn, run)
}

func (ui *mxShelfUI) header(box ID, w int32, source, symbol string, settings bool) {
	d := ui.d
	h := mxHeaderH(d.tuck)
	room := mxShelfHeaderRoom(d.tuck, d.mon.Notch, w)
	accent := mxMediaAccent(true)
	if ui.nav.tool == mxRecord && mxw.listen.Meeting && !settings {
		_, accent = mxCaptureState(mxRecord, mxw.listen)
	}
	mxHit(box, mxFr(0, 0, w, h))
	for _, b := range []mxBtn{{Act: "close", Symbol: "chevron.up", Tip: "Collapse Island"}, {Act: "settings", Symbol: "slider.horizontal.3", Tip: "Island settings"}} {
		if settings && b.Act == "settings" {
			continue
		}
		x := room.button(27, 2)
		f := mxFr(x, (h-27)/2, 27, 27)
		mxShelfIcon(box, f, b.Symbol, 13, mxShelfSub)
		ui.button(box, f, b.Tip, false, func(host *MediaIslandHost) { mxMediaLocal(host, b.Act) })
	}
	left := room.end - room.start
	if left > mxShelfPad+16 {
		mxShelfIcon(box, mxFr(room.start+mxShelfPad, (h-18)/2, 17, 18), symbol, 13, accent)
		if left > mxShelfPad+40 {
			mxShelfText(box, mxFr(room.start+mxShelfPad+21, (h-16)/2, left-mxShelfPad-21, 17), source, 12, mxMedium, mxShelfSub, 0)
		}
	}
	if !settings && len(mxw.cards) > 0 && left > mxShelfPad+16 {
		card := mxw.cards[0]
		label := source
		if ui.nav.showsCard(card) {
			label = "Show player"
			if mxw.stack.notice > 0 {
				label = "Hide notification"
			}
		}
		ui.button(box, mxFr(room.start+13, 2, left-13, h-4), label, false, func(host *MediaIslandHost) {
			mxw.sc.disarm()
			ui.nav.toggleCard(card)
			cocoa.Async(mxMediaRefresh)
		})
	}
}

func (ui *mxShelfUI) footer(box ID, w, y int32) {
	mxChip(box, mxFr(17, y, w-34, 1), 0x29292b, 1, 0)
	for i, r := range mxShelfKeys(w, y) {
		key := mxTools[i]
		active := ui.nav.tool == key.tool
		ic, fg := uint32(0xf1f1f3), uint32(0xd7d7dc)
		label := string(key.tool)
		f := mxFr(r.L, r.T, r.w(), r.h())
		if active {
			ic, fg = mxMediaAccent(true), mxMediaAccent(true)
			mxChip(box, f, ic, 0.16, 10)
		}
		if live, status := mxCaptureState(key.tool, mxw.listen); live != "" {
			mxChip(box, mxFr(r.cx()+13, r.T+4, 6, 6), status, 1, 3)
			label += ", " + live
		}
		mxShelfIcon(box, mxFr(r.L, r.T+3, r.w(), 22), key.icon, 17, ic)
		mxShelfButtonText(box, mxFr(r.L, r.T+29, r.w(), 16), string(key.tool), 11.5, mxMedium, fg, 2)
		ui.button(box, f, label, active, func(host *MediaIslandHost) {
			mxw.sc.disarm()
			ui.nav.selectTool(key.tool)
			if ui.d.callOn {
				cocoa.Async(mxCallRefresh)
			} else {
				mxm.Lock()
				mxm.m.openSettings(time.Now(), false)
				mxm.Unlock()
				cocoa.Async(mxMediaRefresh)
			}
		})
	}
}

func mxCaptureState(tool mxTool, l IslandListen) (string, uint32) {
	switch {
	case tool == mxDictate && l.Dict:
		return "Dictating", mxShelfRed
	case tool == mxRecord && l.Meeting:
		switch {
		case l.Paused:
			return "Paused", mxShelfAmber
		case l.Rec:
			return "Recording", mxShelfRed
		case l.Asking:
			return "Awaiting consent", mxShelfAmber
		default:
			return "Listening", mxShelfAmber
		}
	}
	return "", 0
}

func mxShelfSig(n mxShelfNav) string {
	var b strings.Builder
	fmt.Fprintf(&b, "|%s %d %v %v %v %v %v %v", n.tool, n.page, mxw.listen, mxw.plain, mxw.prefs.Width, mxw.prefs.Look, mxw.prefs.Listen, mxw.prefs.Shortcuts)
	fmt.Fprintf(&b, "|%q", n.parked)
	switch n.tool {
	case mxDictate:
		fmt.Fprintf(&b, "|%v", mxw.dict)
	case mxRecord:
		fmt.Fprintf(&b, "|%v", mxw.meeting)
	case mxSend:
		fmt.Fprintf(&b, "|%v %q %v %q", mxw.targets, n.files, n.picker != nil, mxw.prefs.SendBlocked)
	case mxDevices:
		fmt.Fprintf(&b, "|%q", n.soundFailed)
		for _, d := range mxw.devices {
			fmt.Fprintf(&b, "|%v %v", d.IslandDevice, d.battery)
		}
	case mxShortcuts:
		now := time.Now()
		for _, sc := range mxw.scList {
			fmt.Fprintf(&b, "|%v %d", sc, mxw.sc.look(now, sc.ID))
		}
	}
	return b.String()
}

// The same top row, tools and footer render for idle and playing media.
func mxMediaCardLayout(box ID, w, h int32, dark bool) {
	ui := initShelf(&mxw.lay.shelf, mxw.at, &mxw.nav)
	mxHit(box, mxFr(0, 0, w, h))
	var card *IslandCard
	if len(mxw.cards) > 0 {
		card = &mxw.cards[0]
	}
	show := card != nil && (mxw.plain || mxw.nav.showsCard(*card))
	if mxw.plain {
		if show && cardAnswer(*card) {
			ui.reply(box, w, *card, mxw.lines)
		}
		cocoa.Send(mxw.p.panel, "setTitle:", cocoa.String("Recording consent"))
		return
	}
	l := mxw.stack
	src, icon := "Orbit", "music.note"
	title := "Orbit"
	if mxw.nav.tool != mxHome {
		src, icon = mxToolHeader(mxw.nav.tool)
		title = src
	} else if it := mxw.item; it != nil {
		src, icon = CleanDisplay(it.App, 64), "waveform"
		if src == "" {
			src = CleanDisplay(it.Device, 64)
		}
		if !it.Local && it.Device != "" {
			src = CleanDisplay(it.Device, 64)
		}
		title = "Now playing on " + CleanDisplay(it.Device, 64) + ". " + mxMediaName(it)
	}
	if card != nil {
		if show {
			if l.notice != 0 && mxw.item == nil {
				src, icon = "Orbit", "bell"
			} else if l.notice == 0 && mxw.nav.tool == mxHome {
				src, icon = "Player", "music.note"
			}
		} else {
			src, icon = "View card", islandSymbol(cardIcon(*card))
			if card.Shared {
				src = "Consent"
			} else if cardAnswer(*card) {
				src = "View reply"
			}
		}
	}
	ui.header(mxw.lay.box, w, src, icon, false)
	if !show {
		body := mxBox(box, mxFr(0, 0, w, mxShelfBody), 0)
		if mxw.nav.tool == mxHome {
			mxw.lay.playerH = mxShelfBody
			ui.player(body, w, 0)
		} else {
			ui.tool(body, w)
		}
	} else {
		if l.player > 0 {
			mxw.lay.playerH = l.player
			ui.player(mxBox(box, mxFr(0, 0, w, l.player), 0), w, 0)
			mxChip(box, mxFr(17, l.player, w-34, 1), 0x29292b, 1, 0)
		}
		height := l.notice
		if height == 0 { // recording controls
			height = mxShelfBody
		}
		body := mxBox(box, mxFr(0, l.player, w, height), 0)
		if mxPictureChoice(*card) {
			ui.picturePicker(body, w, *card)
		} else if cardAnswer(*card) {
			ui.reply(body, w, *card, mxw.lines)
		} else {
			mxCardSection(body, w, dark)
		}
	}
	if l.notice == 0 || l.footer > 0 {
		ui.footer(box, w, h-mxShelfFooter)
	}
	if len(mxw.cards) > 0 {
		title = cardTitle(mxw.cards[0]) + ". " + title
	}
	cocoa.Send(mxw.p.panel, "setTitle:", cocoa.String(title))
}

func mxToolHeader(tool mxTool) (string, string) {
	for _, k := range mxTools {
		if tool == k.tool {
			return string(tool), k.icon
		}
	}
	return "Orbit", "waveform"
}

func (ui *mxShelfUI) tool(box ID, w int32) {
	switch ui.nav.tool {
	case mxDictate, mxRecord:
		ui.voice(box, w)
	case mxSend:
		ui.send(box, w)
	case mxDevices:
		ui.devices(box, w)
	case mxShortcuts:
		ui.shortcuts(box, w)
	}
}
