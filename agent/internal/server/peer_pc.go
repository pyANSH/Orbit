// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync/atomic"

	"orbit/internal/compat"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// What differs with the peer's system when this PC's mouse and keyboard go onto another device: which keys it
// sends (compat.ShareMouse; a Mac's capture turns Command into Ctrl for a peer that isn't a Mac). Everything else in
// the shared mouse (brightness, sound, wake, dragged files) goes by the peer's Orbit version, not its system.

// osSink tells this PC's capture how its keys go to the device the mouse just went onto (platform.ShareTargetKeys,
// from the pair's compat.ShareMouse), so a Mac sends Command as Command to another Mac and as Ctrl everywhere else.
// A comparable value: the machine finds the current target again by comparing sinks.
type osSink struct {
	sharemouse.Sink
	keys   compat.ShareMouse
	scroll *atomic.Int32 // how far scrolling goes there, in percent (shareState.scroll)
}

// shareKeys is how this PC's capture sends keys onto dev: its pair's compat.ShareMouse (CtrlForCommand,
// WindowsShortcuts). dev is another PC or an Android phone (shareDevices).
func shareKeys(dev model.Device) compat.ShareMouse { return peerProfile(dev.Kind, dev.OS).ShareMouse }

// enterKeys says o's keys to this PC's capture.
func (o osSink) enterKeys() { platform.ShareTargetKeys(o.keys.CtrlForCommand, o.keys.WindowsShortcuts) }

// Resume says o's keys again: the mouse stays on o although it was going on to another device (sharemouse.Resumer).
func (o osSink) Resume() { o.enterKeys() }

// Gesture hands a trackpad gesture to a sink that takes them.
func (o osSink) Gesture(g string, v float64) {
	if gs, ok := o.Sink.(sharemouse.Gesturer); ok {
		gs.Gesture(g, v)
	}
}

// scrollBy is how far scrolling goes there (1: as it comes).
func (o osSink) scrollBy() float64 { return float64(o.scroll.Load()) / 100 }

// Wheel hands the wheel on at the chosen speed; the device adds up parts of a notch.
func (o osSink) Wheel(dx, dy float64) {
	k := o.scrollBy()
	o.Sink.Wheel(dx*k, dy*k)
}

// WheelFine hands smooth scrolling to a sink that takes it, and as plain wheel movement to one that doesn't.
func (o osSink) WheelFine(dx, dy float64) {
	if fw, ok := o.Sink.(sharemouse.FineWheeler); ok {
		k := o.scrollBy()
		fw.WheelFine(dx*k, dy*k)
		return
	}
	o.Wheel(dx, dy)
}

// EnterDrag is Enter with files under the held button, for a sink that takes them (sharemouse.DragTaker); any other
// refuses, and the mouse stays here as it does with any held button.
func (o osSink) EnterDrag(pos sharemouse.FPoint) bool {
	dt, ok := o.Sink.(sharemouse.DragTaker)
	if !ok {
		return false
	}
	o.enterKeys()
	if !dt.EnterDrag(pos) {
		platform.ShareTargetUnknown()
		return false
	}
	return true
}

// LeaveDrag is Leave with the left button coming home held on files it drags there, for a sink that sends them
// after the mouse (sharemouse.DragBacker); any other is left with the button released there.
func (o osSink) LeaveDrag(held []sharemouse.Key) {
	if db, ok := o.Sink.(sharemouse.DragBacker); ok {
		db.LeaveDrag(held)
		return
	}
	o.Sink.Leave(held, 1)
}

// The machine asks a target's sink for these by type: a wrapper that lacks one hides it from the machine, and the
// mouse then stays at the side with the files (as it did on the way home).
var (
	_ sharemouse.DragTaker   = osSink{}
	_ sharemouse.DragBacker  = osSink{}
	_ sharemouse.Gesturer    = osSink{}
	_ sharemouse.Resumer     = osSink{}
	_ sharemouse.FineWheeler = osSink{}
)

func (o osSink) Enter(pos sharemouse.FPoint) bool {
	o.enterKeys()
	if !o.Sink.Enter(pos) {
		platform.ShareTargetUnknown()
		return false
	}
	return true
}
