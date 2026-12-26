// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

func (ui *mxShelfUI) empty(box ID, w int32, message, action string, run func(*MediaIslandHost)) {
	y := int32(53)
	if run != nil {
		y = 27
	}
	mxShelfText(box, mxFr(18, y, w-36, 25), message, 16, mxSemibold, mxShelfWhite, 2)
	if run != nil {
		bw := mxTextWidth(action, 12, mxMedium) + 32
		ui.pill(box, mxFr((w-bw)/2, 70, bw, 33), action, action, mxNeutral, run)
	}
}

func (ui *mxShelfUI) page(box ID, w int32, n, per int) (int, int) {
	if n <= per {
		return 0, n
	}
	pages := (n + per - 1) / per
	page := min(ui.nav.page, pages-1)
	start := page * per
	ui.pill(box, mxFr(w/2-64, 101, 128, 27), fmt.Sprintf("Next  %d / %d", page+1, pages), "Next page", mxNeutral, func(host *MediaIslandHost) {
		mxw.sc.disarm()
		ui.nav.page = (page + 1) % pages
		cocoa.Async(mxMediaRefresh)
	})
	return start, min(n, start+per)
}

func (ui *mxShelfUI) devices(box ID, w int32) {
	list := mxw.devices
	if len(list) == 0 {
		ui.empty(box, w, "No devices connected", "", nil)
		return
	}
	start, end := ui.page(box, w, len(list), 3)
	rh := int32(40)
	if len(list) > 3 {
		rh = 32
	}
	right := w
	if slices.ContainsFunc(list[start:end], func(d mxShelfDevice) bool { return d.Sound != "" }) {
		right -= 76 // align the status column and leave the speaker outside the Open button
	}
	for i, d := range list[start:end] {
		y := 3 + int32(i)*rh
		icon := islandSymbol(deviceIcon(d.Kind))
		if d.Kind == "accessory" {
			icon = "headphones"
		}
		mxShelfIcon(box, mxFr(22, y, 23, rh), icon, 17, mxShelfWhite)
		name := CleanDisplay(d.Name, 90)
		if name == "" {
			name = "Device"
		}
		mxShelfButtonText(box, mxFr(53, y+(rh-18)/2, right-180, 19), name, 14, mxMedium, mxShelfWhite, 0)
		status := d.status()
		icon = "wifi"
		if !d.Online {
			icon = "wifi.slash"
		}
		if b := d.battery; b != nil {
			icon = fmt.Sprintf("battery.%d", 25*((b.Level+12)/25))
			if b.Charging {
				icon = "battery.100.bolt"
			}
		}
		ink := uint32(mxShelfSub)
		if d.Sound != "" && ui.nav.soundFailed == d.ID {
			status, icon, ink = "Not saved", "exclamationmark.triangle", mxShelfRed
		}
		mxShelfButtonText(box, mxFr(right-122, y+(rh-16)/2, 68, 17), status, 12, mxRegular, ink, 1)
		mxShelfIcon(box, mxFr(right-45, y, 24, rh), icon, 13, ink)
		ui.button(box, mxFr(17, y, right-34, rh), "Open "+name+", "+status, false, func(host *MediaIslandHost) {
			if host != nil && host.Open != nil && !islandPlain() {
				go host.Open(d.ID)
			}
		})
		if d.Sound != "" {
			ui.sound(box, w-85, y+(rh-28)/2, d, name)
		}
	}
}

func (ui *mxShelfUI) sound(box ID, x, y int32, d mxShelfDevice, name string) {
	b := d.soundButton(name)
	on := b.Style == mxOn
	ink := uint32(mxShelfSub)
	if on {
		ink = mxMediaAccent(true)
		if d.Sound != "playing" {
			ink = mxShelfAmber
			b.Tip += ". Audio is unavailable."
		}
	}
	f := mxFr(x, y, 68, 28)
	mxChip(box, f, 0x252527, 1, 14)
	mxShelfIcon(box, mxFr(x+9, y, 21, 28), b.Symbol, 13, ink)
	mxShelfButtonText(box, mxFr(x+32, y+6, 28, 17), b.Title, 12, mxMedium, ink, 2)
	nav := ui.nav
	ui.button(box, f, b.Tip, on, func(host *MediaIslandHost) {
		if host == nil || host.SetSound == nil || islandPlain() || !currentIslandPrefs().On || nav.tool != mxDevices {
			return
		}
		go func() {
			err := host.SetSound(d.ID, !on)
			cocoa.Async(func() {
				if nav.tool != mxDevices {
					return
				}
				if err != nil {
					nav.soundFailed = d.ID
				} else if nav.soundFailed == d.ID {
					nav.soundFailed = ""
				}
				mxMediaRefresh()
			})
		}()
	})
}

func (ui *mxShelfUI) shortcuts(box ID, w int32) {
	if !mxw.prefs.Shortcuts {
		ui.empty(box, w, "Shortcuts are hidden", "Show shortcuts", func(host *MediaIslandHost) {
			mxMediaLocal(host, "shortcuts:1")
		})
		return
	}
	list := mxw.scList
	if len(list) == 0 {
		ui.empty(box, w, "No Home shortcuts", "", nil)
		return
	}
	const count = 6
	start, end := ui.page(box, w, len(list), count)
	th := int32(56)
	if len(list) > count {
		th = 44
	}
	tw := (w - 2*17 - 2*6) / 3
	now := time.Now()
	for i, sc := range list[start:end] {
		x, y := int32(17+i%3*int(tw+6)), int32(3+i/3*int(th+6))
		f := mxFr(x, y, tw, th)
		look := mxw.sc.look(now, sc.ID)
		b := mxScButton(sc, look)
		ink := uint32(mxShelfWhite)
		label := scLabel(sc)
		switch look {
		case scArmed:
			ink, label = mxShelfRed, "Click again"
		case scOK:
			ink = 0x73e49a
		case scFailed:
			ink = mxShelfRed
			_, msg, _ := mxw.sc.caption(now, list, sc.ID)
			b.Tip = msg
			label = msg
		}
		mxChip(box, f, mxShelfTile, 1, 11)
		if look == scRunning {
			mxSpinner(box, mxFr(x+tw/2-10, y+4, 20, 20))
		} else {
			mxShelfIcon(box, mxFr(x, y+3, tw, th-23), b.Symbol, 15, ink)
		}
		mxShelfButtonText(box, mxFr(x+4, y+th-21, tw-8, 17), label, 12, mxMedium, ink, 2)
		bn := ui.button(box, f, b.Tip, look == scArmed, func(host *MediaIslandHost) {
			if !islandPlain() && currentIslandPrefs().Shortcuts {
				mxMediaShortcutClick(host, sc.ID)
			}
		})
		if look == scRunning {
			cocoa.Send(bn, "setEnabled:", false)
		}
	}
}

// A transfer can outlive a prefs refresh or another step of the drag.
func mxCanSendFiles() bool { return mxSendAllowed(currentIslandPrefs(), islandPlain()) }

func mxClearBlockedFiles(p IslandPrefs, now time.Time) {
	if mxSendAllowed(p, mxw.plain) {
		return
	}
	if mxw.nav.clearFiles() {
		mxMediaPointer(now)
	}
	for _, d := range mxw.disps {
		if d.callNav.clearFiles() {
			mxCallPointer(now)
		}
	}
}

// File selection is local to this open Shelf. Only pressing a named
// destination or dropping on it can send, never accepting an open panel.
func (ui *mxShelfUI) send(box ID, w int32) {
	nav := ui.nav
	if why := mxw.prefs.SendBlocked; why != "" {
		ui.empty(box, w, why, "", nil)
		return
	}
	if len(mxw.targets) == 0 {
		ui.empty(box, w, "No paired devices can receive files", "", nil)
		return
	}
	name := "Choose files or drop them here"
	switch {
	case nav.picker != nil:
		name = "Choosing files…"
	case len(nav.files) == 1:
		name = CleanDisplay(filepath.Base(nav.files[0]), 96)
	case len(nav.files) > 1:
		name = fmt.Sprintf("%d files selected", len(nav.files))
	}
	f := mxFr(20, 2, w-40, 40)
	mxChip(box, f, 0x1d1d20, 1, 11)
	mxShelfIcon(box, mxFr(30, 2, 20, 40), "doc", 15, mxShelfWhite)
	mxShelfButtonText(box, mxFr(56, 13, w-128, 19), name, 13, mxMedium, mxShelfWhite, 0)
	icon, tip := "folder", name
	if len(nav.files) > 0 {
		icon, tip = "line.3.horizontal", name+". Drag to a device or click to choose files."
	}
	mxShelfIcon(box, mxFr(w-52, 2, 20, 40), icon, 14, mxShelfSub)
	ui.control(box, f, tip, false, mxShelfAction{
		staged: len(nav.files) > 0 && nav.picker == nil,
		run:    func(host *MediaIslandHost) { ui.chooseFiles() },
		drop: func(host *MediaIslandHost, paths []string) bool {
			if !mxCanSendFiles() || nav.picker != nil || nav.tool != mxSend {
				return false
			}
			nav.files = paths
			cocoa.Async(mxMediaRefresh)
			return true
		},
	})
	start, end := ui.page(box, w, len(mxw.targets), 2)
	tw := (w - 40 - 8) / 2
	if end-start == 1 {
		tw = w - 40
	}
	for i, device := range mxw.targets[start:end] {
		x := 20 + int32(i)*(tw+8)
		f := mxFr(x, 50, tw, 44)
		label := CleanDisplay(device.Name, 64)
		tip := "Send to " + label
		if len(nav.files) == 0 {
			tip = "Choose files for " + label
		}
		if !device.Online {
			label += " (offline)"
		}
		mxChip(box, f, mxShelfTile, 1, 11)
		mxShelfIcon(box, mxFr(x+10, 50, 22, 44), islandSymbol(deviceIcon(device.Kind)), 16, mxShelfWhite)
		mxShelfButtonText(box, mxFr(x+37, 63, tw-43, 18), label, 13, mxMedium, mxShelfWhite, 0)
		send := func(host *MediaIslandHost, files []string) bool {
			if host == nil || host.SendFiles == nil || len(files) == 0 || !mxCanSendFiles() {
				return false
			}
			paths := nav.delivery(device.ID, allIslandDevices(), files)
			if len(paths) == 0 {
				return false
			}
			go host.SendFiles(device.ID, paths)
			cocoa.Async(mxMediaRefresh)
			return true
		}
		ui.control(box, f, tip, false, mxShelfAction{run: func(host *MediaIslandHost) {
			if len(nav.files) == 0 {
				ui.chooseFiles()
				return
			}
			send(host, nav.files)
		}, drop: send})
	}
	if len(mxw.targets) <= 2 {
		hint := "Choose files, then select a device to send."
		if len(nav.files) > 0 {
			hint = "Drag onto a device or select one to send."
		}
		mxShelfText(box, mxFr(18, 105, w-36, 18), hint, 12, mxRegular, mxShelfSub, 0)
	}
}

func (ui *mxShelfUI) chooseFiles() {
	n := ui.nav
	if n.picker != nil || n.tool != mxSend || !mxCanSendFiles() {
		return
	}
	pointer := mxMediaPointer
	if ui.d.callOn {
		pointer = mxCallPointer
	}
	panel := cocoa.Send(cocoa.Class("NSOpenPanel"), "openPanel")
	picker := &mxFilePicker{cancel: func() { cocoa.Send(panel, "cancel:", ID(0)) }}
	n.picker = picker
	pointer(time.Now())
	cocoa.Send(panel, "setCanChooseFiles:", true)
	cocoa.Send(panel, "setCanChooseDirectories:", false)
	cocoa.Send(panel, "setAllowsMultipleSelection:", true)
	cocoa.Send(panel, "setPrompt:", cocoa.String("Choose"))
	done := cocoa.Block(func(_ objc.Block, response int64) {
		defer cocoa.Recover("island file selection")
		if n.picker != picker {
			return
		} // suspended or closed while the picker was up
		n.picker = nil
		now := time.Now()
		if response == 1 && n.tool == mxSend && mxCanSendFiles() {
			var paths []string
			for _, url := range cocoa.Items(cocoa.Send(panel, "URLs")) {
				if cocoa.Get[bool](url, "isFileURL") {
					paths = append(paths, cocoa.GoString(cocoa.Send(url, "path")))
				}
			}
			n.files = paths
			if n == &mxw.nav {
				mxm.Lock()
				mxm.m.statusPeek = now.Add(islandPeekKeep)
				mxm.Unlock()
			}
		}
		pointer(now)
		cocoa.Async(mxMediaRefresh)
	})
	cocoa.Send(panel, "beginWithCompletionHandler:", done)
	done.Release()
	cocoa.Async(mxMediaRefresh)
}

// Register only the Send file pane's explicit drop targets. Never inspect
// the general pasteboard, or the drag pasteboard before a user drops.
func defineShelfDrop() {
	highlight := func(self ID, on bool) {
		layer := cocoa.Send(self, "layer")
		width := 0.0
		if on {
			width = 1.5
		}
		cocoa.Send(layer, "setBorderWidth:", width)
		cocoa.Send(layer, "setBorderColor:", cocoa.Get[uintptr](mxColor(mxMediaAccent(true), 1), "CGColor"))
	}
	cocoa.Define("OrbitShelfDrop", "OrbitShelfButton", nil,
		cocoa.Method{Sel: "draggingEntered:", Fn: func(self ID, _ cocoa.SEL, info ID) uint64 {
			defer cocoa.Recover("island drag")
			if mxActionFor(self) == nil || !mxCanSendFiles() || cocoa.Get[uint64](info, "draggingSourceOperationMask")&1 == 0 {
				return 0
			}
			highlight(self, true)
			return 1 // NSDragOperationCopy
		}},
		cocoa.Method{Sel: "draggingExited:", Fn: func(self ID, _ cocoa.SEL, info ID) {
			defer cocoa.Recover("island drag exit")
			highlight(self, false)
		}},
		cocoa.Method{Sel: "prepareForDragOperation:", Fn: func(self ID, _ cocoa.SEL, info ID) bool {
			return mxCanSendFiles() && mxActionFor(self) != nil
		}},
		cocoa.Method{Sel: "performDragOperation:", Fn: func(self ID, _ cocoa.SEL, info ID) bool {
			defer cocoa.Recover("island file drop")
			highlight(self, false)
			a := mxActionFor(self)
			if a == nil || a.drop == nil || !mxCanSendFiles() {
				return false
			}
			var paths []string
			source := cocoa.Send(info, "draggingSource")
			if source != 0 && cocoa.Get[bool](source, "isKindOfClass:", cocoa.Class("OrbitShelfFiles")) {
				ui := mxLiveShelf(self)
				if ui == nil || mxLiveShelf(source) != ui || mxActionFor(source) == nil || source == self {
					return false
				}
				paths = ui.nav.files
			} else {
				paths = pasteboardFiles(cocoa.Send(info, "draggingPasteboard"))
			}
			if len(paths) == 0 {
				return false
			}
			return a.drop(mxShelfHost(), paths)
		}},
	)
	defineShelfFiles()
}

// The private pasteboard item is just a marker. No file names or URLs are
// exposed to another app. The receiving button uses the live row's selection
// only if source and recipient still belong to this exact Shelf.
const mxShelfDragType = "com.orbithread.island-selection"

func defineShelfFiles() {
	var down ID
	var start cocoa.Point
	cocoa.Define("OrbitShelfFiles", "OrbitShelfDrop", []string{"NSDraggingSource"},
		cocoa.Method{Sel: "draggingSession:sourceOperationMaskForDraggingContext:", Fn: func(self ID, _ cocoa.SEL, session ID, context int) uint64 {
			if context == 1 && mxCanSendFiles() && mxActionFor(self) != nil {
				return 1
			} // within this application, copy
			return 0
		}},
		cocoa.Method{Sel: "mouseDown:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
			if !mxCanSendFiles() {
				down = 0
				return
			}
			down, start = self, cocoa.Get[cocoa.Point](ev, "locationInWindow")
		}},
		cocoa.Method{Sel: "mouseUp:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
			defer cocoa.Recover("island selected file")
			if down != self {
				return
			}
			down = 0
			if a := mxActionFor(self); a != nil && a.run != nil {
				a.run(mxShelfHost())
			}
		}},
		cocoa.Method{Sel: "mouseDragged:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
			defer cocoa.Recover("island file drag")
			if down != self || mxActionFor(self) == nil || !mxCanSendFiles() {
				return
			}
			point := cocoa.Get[cocoa.Point](ev, "locationInWindow")
			if dx, dy := point.X-start.X, point.Y-start.Y; dx*dx+dy*dy < 16 {
				return
			}
			down = 0
			writer := cocoa.New("NSPasteboardItem")
			defer cocoa.Release(writer)
			cocoa.Send(writer, "setString:forType:", cocoa.String("selection"), cocoa.String(mxShelfDragType))
			item := cocoa.Send(cocoa.Send(cocoa.Class("NSDraggingItem"), "alloc"), "initWithPasteboardWriter:", writer)
			defer cocoa.Release(item)
			p := cocoa.Get[cocoa.Point](self, "convertPoint:fromView:", point, ID(0))
			cocoa.Send(item, "setDraggingFrame:contents:", cocoa.Rect{X: p.X - 14, Y: p.Y - 16, W: 28, H: 32}, mxSymbol("doc.fill", "", 24, mxRegular))
			cocoa.Send(self, "beginDraggingSessionWithItems:event:source:", cocoa.Array(item), ev, self)
		}},
	)
}
