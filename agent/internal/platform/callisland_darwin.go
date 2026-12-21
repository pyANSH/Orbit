// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/cocoa"
)

// The call island on macOS (docs/REDESIGN.md 6.1; pills and state in islandmac.go): the call shows in the media
// island's windows (SPEC 4), one per display (mxDisp), as the black card grown out of the notch or the invisible pill;
// there is no call window of its own. Its pills are rows in the card, one per call (up to three):
//
//	ringing   ( ◯ Mom · Incoming call · S24 )     [Decline] [Answer on phone] [×]
//	on phone  ( ◯ Mom · 02:14 · on S24 )          [hang up] [×]
//	ended     ( ◯ Mom · Call ended · 4:02 )       [Text] [Call back]          fades out after 2 s
//	dial      ( ☎ +1 555… · Call from S24 ▾ )     [Call] [×]                  a tel: link; never dials by itself
//
// While a call rings it shows on every display; once it is answered, declined or folded it stays on the display the
// pointer was on (mxCallStay), the one a button was pressed on if any. The media island yields every display the call
// is on (as it yielded to the call island). The card opens and closes on the opening style (mxGoal.Card), like the
// media card; it shows over full-screen apps.
//
// Calls keep their audio on the phone: they are answered there and the island shows them there. A failed action
// shows as one red line. Clicking
// the card's body makes it key (still without activating Orbit): Return presses the green button, Escape hides the
// call for these calls (they ring on on the phone). It is not in screenshots or recordings.
//
// With island.callHideAfter (docs/SYNC.md 2a) the card folds into wings (SPEC 4: the notch widened sideways, a black
// pill the menu bar's height without one; a pulsing green dot on the left, the call time on the right) that long
// after the calls last changed meaningfully (a call added or gone, its state or a failed action: mxFold); never the
// ended pill or a dial prompt. Resting on the wings for mxRest (the display's hover area, mxZone) unfolds it while the
// pointer stays; unfolded, the hover area is the notch (or the pill's area) at the card's top, and the card's own
// shape counts too. It refolds mxLeave after the pointer left both. The wings never take a click, move on Swell and
// hide over a full-screen app until it ends (mxCallShowOn).

// island is the call island's cross-goroutine state.
var island struct {
	sync.Mutex
	host   *IslandHost
	calls  []IslandCall
	dial   *mxDialing     // a tel: link waiting for its Call button
	hidden map[string]int // live call pills the user hid ("c|<phone>") → their kind then
	done   []mxDone       // finished button actions
	seq    int
}

// mxPress is a call button drawn in a display's card: the pill it belongs to.
type mxPress struct {
	key string
	btn mxBtn
}

// mxc is the call island's main-thread state; what each display draws of it is in mxDisp (call*).
var mxc struct {
	st       mxCalls
	vis      []int   // the visible pills at the last refresh (indexes into st.cards) …
	heights  []int32 // … their rows' heights
	host     bool    // an agent runs the buttons
	up       bool    // pills show
	inside   bool    // the pointer is on the call's shape on a display (ended pills stay)
	timerGen int
	fold     mxFold
	folded   bool       // the call shows as wings
	stay     mxCallStay // the display it stays on once it no longer rings everywhere
	every    bool       // it showed on every display at the last refresh
	pressed  string     // the display a button was last pressed on (it stays there)
}

// mxSub is a label the call's timer refreshes every second.
type mxSub struct {
	label ID
	key   string
	wings bool // the folded call's time (mxCallWingsText), not a pill's second line
}

// SetIslandHost connects the island to the agent (its buttons, the phones for tel: links).
func SetIslandHost(h *IslandHost) {
	island.Lock()
	island.host = h
	island.Unlock()
}

// ShowIsland shows (or morphs) the island for calls and reports whether it shows (false: the caller notifies
// instead). It waits up to 2 s for the main thread.
func ShowIsland(calls []IslandCall) bool {
	list := slices.Clone(calls)
	island.Lock()
	island.calls = list
	if island.hidden == nil {
		island.hidden = map[string]int{}
	}
	show := mxWants(list, island.hidden, island.dial != nil)
	island.Unlock()
	return mxCallSync() && show
}

// ShowDial opens the island for a tel: link: the number, the phone that calls it (click to pick another) and a
// Call button. A link never places a call without that click.
func ShowDial(number string) error {
	island.Lock()
	h := island.host
	island.Unlock()
	if h == nil || h.Phones == nil || h.Act == nil {
		return ErrUnsupported
	}
	phones := h.Phones()
	if len(phones) == 0 {
		return errors.New("no phone paired with Orbithread can place calls")
	}
	island.Lock()
	island.seq++
	island.dial = &mxDialing{number: number, phones: phones, seq: island.seq}
	island.Unlock()
	if !mxCallSync() {
		return errors.New("couldn't open the call island")
	}
	return nil
}

// ShowCalls is the v2 popup API: the agent drives calls through SetIslandHost / ShowIsland; this only reports
// whether the island is up.
func ShowCalls(calls []PopupCall, act func(phoneID, action string) error) bool {
	island.Lock()
	host := island.host
	island.Unlock()
	if host == nil {
		return false
	}
	return mxCallSync()
}

// mxCallSync refreshes the island on the main thread and reports whether it shows (false after 2 s).
func mxCallSync() bool {
	if cocoa.IsMain() {
		mxCallRefresh()
		return mxc.up
	}
	ch := make(chan bool, 1)
	cocoa.Async(func() {
		mxCallRefresh()
		ch <- mxc.up
	})
	select {
	case up := <-ch:
		return up
	case <-time.After(2 * time.Second):
		return false
	}
}

// ---- main thread ------------------------------------------------------------------------------------------

// mxCallRefresh merges the latest calls, dial prompt and finished actions into the pills, has every display redrawn
// (mxMediaRefresh draws the call where it shows: mxCallPlan, mxCallDraw) and asks for the next refresh.
func mxCallRefresh() {
	now := time.Now()
	island.Lock()
	calls, dial, done, host := island.calls, island.dial, island.done, island.host != nil
	hidden := maps.Clone(island.hidden)
	island.done = nil
	island.Unlock()
	if placed := mxc.st.refresh(now, calls, dial, done, hidden, mxc.inside, host); placed != nil {
		island.Lock()
		if island.dial == placed {
			island.dial = nil
		}
		island.Unlock()
	}
	mxc.vis, mxc.host = mxc.st.visible(), host
	mxc.heights = mxc.heights[:0]
	for _, ci := range mxc.vis {
		_, h := mxPillSize(&mxc.st.cards[ci])
		mxc.heights = append(mxc.heights, h)
	}
	mxc.up = len(mxc.vis) > 0
	if !mxc.up {
		mxc.inside, mxc.fold, mxc.folded, mxc.stay, mxc.pressed, mxc.every = false, mxFold{}, false, mxCallStay{}, "", false
	}
	mxMediaRefresh()
	mxc.timerGen++
	if !mxc.up {
		return
	}
	after, can := callFoldAfter(currentIslandPrefs()), mxCanFold(mxc.st.cards, mxc.vis)
	d := mxc.st.next(now)
	if f := mxc.fold.next(now, after, can); f > 0 && (d == 0 || f+time.Millisecond < d) {
		d = f + time.Millisecond
	}
	if d > 0 {
		gen := mxc.timerGen
		cocoa.AfterExact(d, func() { // the stay is a delay the user feels (SPEC 3.1.6)
			if mxc.timerGen == gen {
				mxCallRefresh()
			}
		})
	}
}

// mxCallPlan decides, at the start of every media refresh, whether the call folds and which displays it is on
// (mxCallStay): it rings everywhere, else it stays on one. Each display's callOn and call are set from it.
func mxCallPlan(now time.Time) {
	var names []string
	if mxc.up {
		mxc.fold.see(now, mxFoldSig(mxc.st.cards, mxc.vis))
		mxc.folded = mxc.fold.folded(now, callFoldAfter(currentIslandPrefs()), mxCanFold(mxc.st.cards, mxc.vis))
		all := make([]string, len(mxw.disps))
		for i, d := range mxw.disps {
			all[i] = d.mon.Name
		}
		every := mxCallEverywhere(mxc.st.cards, mxc.vis, mxc.folded)
		if every && !mxc.every { // a call starts ringing: a button pressed before doesn't pick its display
			mxc.pressed = ""
		}
		mxc.every = every
		pointer := mxc.pressed
		if !slices.Contains(all, pointer) {
			x, y := mxMouseScreen(mxw.primaryH)
			pointer = monitorAt(mxw.mons, x, y).Name
		}
		names = mxc.stay.where(every, all, pointer)
	}
	for _, d := range mxw.disps {
		on := slices.Contains(names, d.mon.Name)
		switch {
		case on && !d.callOn:
			mxCallArrive(d)
		case !on && d.callOn:
			mxCallLeave(d)
		}
		d.callOn, d.call = on, mxCallShowOn(on, mxc.folded, d.quiet)
	}
}

// mxCallArrive: the call comes to d. Its hover area is the call's from now on (the media island's zone there counts no
// more), and the media card it may have drawn there yields.
func mxCallArrive(d *mxDisp) {
	d.callOn = true
	mxMediaZoneGone(d)
	d.callSig, d.p.key = "", true
	if d == mxw.at {
		mxMediaCardGone()
		mxMediaDropKept() // the call takes the window
		mxw.lay = mxLayout{}
	}
}

// mxCallLeave: the call went from d (it ended, or was answered on another display). d closes into its resting shape
// (the media island's refresh then puts there whatever it shows) and its hover area is the media island's again.
func mxCallLeave(d *mxDisp) {
	d.callSig, d.callBtns, d.callSubs, d.callOver, d.p.key = "", nil, nil, false, false
	was := d.zone.on()
	d.zone.reset()
	d.restGen++
	if d.hov != nil {
		d.hov.hide() // shown again (and seeded from the pointer) by the media island's hover areas
	}
	if was {
		mxCallPointer(time.Now())
	}
	if d == mxw.at {
		mxw.lay = mxLayout{}
	}
	if d.p.visible() {
		r := mxRestShape(d)
		mxRestBuild(d)
		d.p.motion(mxGoalOn(d, phaseHidden, r), mxMotionClose)
		d.cur = r
	}
}

// mxCallDraw puts the call on d: its card or its wings, growing out of the resting shape on the opening style, folding
// into the wings and back on Swell; nothing over a full-screen app while folded. A changed layout is rebuilt first and
// cross-fades with the old one.
func mxCallDraw(d *mxDisp, now time.Time) {
	p := d.p
	if d.call == mxCallShowsNone {
		p.hide()
		d.callSig = ""
		return
	}
	r := mxCallRect(d)
	g := mxCallGoal(d, r)
	if !p.visible() { // it appears from the resting shape (hidden: the media island is off, or full screen)
		rest := mxRestShape(d)
		mxRestBuild(d)
		p.place(mxGoalOn(d, phaseHidden, rest))
		d.cur = rest
	}
	switch {
	case r != d.cur:
		kind := mxMotionClose
		if int64(r.w())*int64(r.h()) > int64(d.cur.w())*int64(d.cur.h()) {
			kind = mxMotionOpen
		}
		mxCallBuild(d) // before the motion: the new layout fades in as the old one fades out
		p.motion(g, kind)
	case p.movingTo(r):
		if mxCallSig(d) != d.callSig {
			mxCallBuild(d) // takes the old layout's place in the motion
		}
	default:
		if mxCallSig(d) != d.callSig {
			mxCallBuild(d)
		}
		p.place(g)
	}
	d.cur = r
	for _, s := range d.callSubs { // the call timers
		if c := mxc.st.find(s.key); c != nil {
			line, _ := mxCallSub(c, now)
			if s.wings {
				line = mxCallWingsText(c, now)
			}
			cocoa.Send(s.label, "setStringValue:", cocoa.String(line))
		}
	}
}

// mxCallRect is the call's shape on d: its wings, or its card.
func mxCallRect(d *mxDisp) iRect {
	if d.call == mxCallShowsWings {
		return mxWingsRect(d.tuck, mxWingsW)
	}
	r, _ := mxCallCard(d.tuck, mxc.heights)
	return r
}

// mxCallGoal is where d's shape goes for the call at r: solid black, flush with the top, only its bottom corners
// round, in a window that also holds the media card. The card is a card (it moves on the opening style) and takes
// clicks on its shape; the wings have no shadow, take no click and move on Swell (SPEC 4 and 5).
func mxCallGoal(d *mxDisp, r iRect) mxGoal {
	card, _ := mxCallCard(d.tuck, mxc.heights)
	room := mxGoalOn(d, phaseHidden, r).Room
	room = iRect{min(room.L, card.L), room.T, max(room.R, card.R), max(room.B, card.B)}
	g := mxGoal{R: r, Rad: mxNotchCardRad, Flush: true, Mon: d.mon.Bounds, Room: room, PrimaryH: mxw.primaryH, Card: true,
		Fills: []mxFill{{View: d.black, Alpha: 1, Snap: true}, {View: d.glow}}}
	if d.call == mxCallShowsWings {
		g.Rad, g.NoShadow, g.Passive, g.Card = mxWingsRad, true, true, false
	}
	return g
}

// mxCallSig is what d's call layout depends on (it is rebuilt when this changes).
func mxCallSig(d *mxDisp) string {
	var sig strings.Builder
	fmt.Fprint(&sig, d.call, mxc.host, d.tuck)
	if d.call == mxCallShowsWings {
		fmt.Fprint(&sig, mxCallRinging())
		if len(mxc.vis) > 0 {
			fmt.Fprint(&sig, mxc.st.cards[mxc.vis[0]].key)
		}
		return sig.String()
	}
	for _, ci := range mxc.vis {
		c := &mxc.st.cards[ci]
		n := 0
		if c.dial != nil {
			n = len(c.dial.phones)
		}
		fmt.Fprintf(&sig, "|%s %d %s %s %q %q %q %d %d %v %v", c.key, c.kind, c.busy, c.err,
			c.Caller, c.Phone, c.Number, c.dialPhone, n, c.wasActive, c.declined)
	}
	return sig.String()
}

// mxCallBuild lays the call out on d: the card's rows, or the wings.
func mxCallBuild(d *mxDisp) {
	d.callSig = mxCallSig(d)
	d.callBtns, d.callSubs = d.callBtns[:0], d.callSubs[:0]
	if d.call == mxCallShowsWings {
		mxCallWingsLayout(d)
	} else {
		mxCallCardLayout(d)
	}
}

// mxCallRinging: a visible pill rings.
func mxCallRinging() bool {
	for _, ci := range mxc.vis {
		if mxc.st.cards[ci].kind == mxRinging {
			return true
		}
	}
	return false
}

// mxCallWingsLayout is the folded call on d (SPEC 4): wings with a pulsing green dot left of the notch and the call
// time right of it.
func mxCallWingsLayout(d *mxDisp) {
	p := d.p
	r := mxWingsRect(d.tuck, mxWingsW)
	w, h := r.w(), r.h()
	box := p.newContent(w, h)
	green := mxCallGreen(true) // on black
	mxPulse(mxChip(box, mxFr(mxWingsPad, (h-8)/2, 8, 8), green, 1, 4))
	title := "Orbithread call"
	if len(mxc.vis) > 0 {
		c := &mxc.st.cards[mxc.vis[0]]
		title = mxCallA11y(c)
		room := mxWingRoom(d.tuck, w) // what shows of the right wing
		l := mxLabel(box, mxFr(w-room+2, (h-16)/2, room-2-mxWingsPad, 16), mxCallWingsText(c, time.Now()), mxWingsText,
			mxSemibold, mxColor(green, 1), true, 1)
		d.callSubs = append(d.callSubs, mxSub{label: l, key: c.key, wings: true})
	}
	cocoa.Send(p.panel, "setTitle:", cocoa.String(title+" (folded)"))
}

// mxCallCardLayout builds the visible pills on d as rows of the black card, under the notch (or the pill's menu bar
// strip), one under another (mxCallCard).
func mxCallCardLayout(d *mxDisp) {
	p := d.p
	r, rows := mxCallCard(d.tuck, mxc.heights)
	nh := d.tuck.Area.h()
	content := p.newContent(r.w(), r.h())
	content = mxBox(content, mxFr(0, nh, r.w(), r.h()-nh), 0)
	dark := p.dark()
	label := mxSystemColor("labelColor", cocoa.RGB(255, 255, 255))
	secondary := mxSystemColor("secondaryLabelColor", cocoa.RGB(0xA1, 0xA1, 0xAA))
	red := mxSystemColor("systemRedColor", cocoa.RGB(0xFF, 0x45, 0x3A))
	white := cocoa.RGB(255, 255, 255)
	title := "Orbithread call"
	now := time.Now()
	for i, ci := range mxc.vis {
		c := &mxc.st.cards[ci]
		row := rows[i]
		pw, ph := row.w(), row.h()
		box := mxBox(content, mxFr(row.L, row.T, pw, ph), 0)
		pad := max(ph/6, 6)
		av := ph - 2*pad
		avatar := mxFr(pad, pad, av, av)
		switch {
		case c.kind == mxDial:
			mxChip(box, avatar, 0x30D158, 1, float64(av)/2)
			mxSymbolView(box, avatar, "phone.fill", "✆", float64(av)*0.42, white)
		default:
			alpha := 1.0
			if c.kind == mxEnded {
				alpha = 0.55
			}
			mxChip(box, avatar, mxColorFor(mxCallTitle(c)), alpha, float64(av)/2)
			if ini := mxInitial(c.Caller); ini != "" {
				fs := float64(av) * 0.42
				lh := int32(fs*1.25) + 2
				mxLabel(box, mxFr(pad, pad+(av-lh)/2, av, lh), ini, fs, mxSemibold, white, false, 2)
			} else {
				mxSymbolView(box, avatar, "person.fill", "?", float64(av)*0.45, white)
			}
		}
		// buttons, right-aligned
		btns := mxCallButtons(c, mxc.host)
		bh := ph - 2*pad
		x := pw - 2
		frames := make([]cocoa.Rect, len(btns))
		for j := len(btns) - 1; j >= 0; j-- {
			bw := mxButtonWidth(btns[j], bh)
			if btns[j].Style == mxClose {
				frames[j] = mxFr(x-bw, pad+(bh-bw)/2, bw, bw)
				x -= bw + 6
				continue
			}
			frames[j] = mxFr(x-bw, pad, bw, bh)
			x -= bw + 8
		}
		textL := pad + av + 10
		textR := max(x-4, textL+40)
		mxLabel(box, mxFr(textL, ph/2-18, textR-textL, 18), mxCallTitle(c), 13, mxSemibold, label, false, 0)
		line, isErr := mxCallSub(c, now)
		col := secondary
		if isErr {
			col = red
		}
		var link bool
		if c.kind == mxDial && c.dial != nil && len(c.dial.phones) > 1 && c.busy == "" && c.err == "" {
			link = true // the "Call from <phone> ▾" line picks the phone (a button, over the hit view)
		} else {
			d.callSubs = append(d.callSubs, mxSub{label: mxLabel(box, mxFr(textL, ph/2+1, textR-textL, 16), line, 11, mxRegular,
				col, c.kind == mxOnPhone, 0), key: c.key})
		}
		mxHit(box, mxFr(0, 0, pw, ph))
		if link {
			d.callBtns = append(d.callBtns, mxPress{c.key, mxBtn{Act: "next_phone"}})
			p.mxLink(box, mxFr(textL-2, ph/2, min(textR-textL, 200), 17), line, "Call from another phone", len(d.callBtns)-1)
		}
		for j, b := range btns {
			d.callBtns = append(d.callBtns, mxPress{c.key, b})
			btn := p.mxButton(box, frames[j], b, len(d.callBtns)-1, dark)
			if c.busy != "" && b.Style != mxClose && b.Act != "dial_cancel" {
				cocoa.Send(btn, "setEnabled:", false)
				if c.busy == b.Act {
					cocoa.Send(btn, "setAlphaValue:", float64(0.5))
				}
			}
		}
		if i == 0 {
			title = mxCallA11y(c)
		}
	}
	cocoa.Send(p.panel, "setTitle:", cocoa.String(title))
}

// mxCallHoverArea keeps d's hover area while the call is on it (Reveal on, no full-screen app there): the wings while
// folded, else the notch (or the pill's area) at the card's top.
func mxCallHoverArea(d *mxDisp) {
	if !mxw.prefs.Reveal || d.quiet || d.call == mxCallShowsNone {
		mxCallZoneGone(d)
		return
	}
	if d.hov == nil {
		d.hov = newHoverArea("Orbithread hover area", func(in bool) { mxMediaZone(d, in) })
	}
	wings := int32(0)
	if d.call == mxCallShowsWings {
		wings = mxWingsW
	}
	d.hov.show(d.tuck.hover(wings), mxw.primaryH)
}

// mxCallZoneOn: the pointer is in a hover area of the call's that counts.
func mxCallZoneOn() bool {
	for _, d := range mxw.disps {
		if d.callOn && d.zone.on() {
			return true
		}
	}
	return false
}

// mxCallPointer tells the fold whether the pointer is on the call: on its card (folded, only the hover area counts:
// the wings open after its rest), or in a hover area that counts.
func mxCallPointer(now time.Time) {
	mxc.fold.pointer(now, mxc.inside && !mxc.folded || mxCallZoneOn())
}

// mxCallZone: the pointer entered or left d's hover area while the call is there. Folded (and no motion running) it
// has to rest there before the call unfolds; unfolded it counts at once and keeps it open.
func mxCallZone(d *mxDisp, in bool) {
	now := time.Now()
	was := mxCallZoneOn()
	d.zone.at(now, in, mxc.folded && !d.p.moving)
	if left := d.zone.restLeft(now); left > 0 {
		mxCallRest(d, left)
	}
	if mxCallZoneOn() != was {
		mxCallPointer(now)
		mxCallRefresh()
	}
}

// mxCallRest runs d's rest timer: when it ends with the pointer still in the hover area, the call unfolds.
func mxCallRest(d *mxDisp, left time.Duration) {
	d.restGen++
	gen := d.restGen
	cocoa.AfterExact(left, func() {
		if d.restGen != gen || !d.callOn {
			return
		}
		now := time.Now()
		if d.zone.rested(now, d.hov != nil && d.hov.still()) {
			mxCallPointer(now)
			mxCallRefresh()
		} else if left := d.zone.restLeft(now); left > 0 { // the timer came early
			mxCallRest(d, left)
		}
	})
}

// mxCallZoneGone takes d's hover area away while the call is there; if it counted, the fold is told.
func mxCallZoneGone(d *mxDisp) {
	if d.hov != nil {
		d.hov.hide()
	}
	was := d.zone.on()
	d.zone.reset()
	d.restGen++
	if was {
		mxCallPointer(time.Now())
		cocoa.Async(mxCallRefresh)
	}
}

// mxCallPrefsChanged re-reads the settings (callHideAfter, reveal) while the call shows.
func mxCallPrefsChanged() {
	if mxc.up {
		mxCallRefresh()
	}
}

// mxCallA11y names the island for VoiceOver by its first pill.
func mxCallA11y(c *mxCard) string {
	name, phone := mxCallTitle(c), orPhone(CleanDisplay(c.Phone, 32))
	switch c.kind {
	case mxRinging:
		return "Incoming call from " + name + " on " + phone
	case mxOnPhone:
		return "Call with " + name + " on " + phone
	case mxEnded:
		return "Call with " + name + " ended"
	case mxDial:
		return "Call " + name + "?"
	}
	return "Orbithread call"
}

// mxCallPress runs a button of the card on d: × hides its pill, a few act here, the rest run the agent's action on their own
// goroutine (the pill shows it pending until it returns, and its error if it fails).
func mxCallPress(d *mxDisp, tag int) {
	if tag < 0 || tag >= len(d.callBtns) {
		return
	}
	t := d.callBtns[tag]
	mxc.pressed = d.mon.Name // answered or declined here: the call stays on this display
	c := mxc.st.find(t.key)
	if c == nil {
		return
	}
	defer cocoa.Async(mxCallRefresh) // not inside the button's own action
	switch t.btn.Act {
	case "close":
		mxHidePill(c)
		return
	case "dial_cancel":
		c.hidden = true
		island.Lock()
		if island.dial == c.dial {
			island.dial = nil
		}
		island.Unlock()
		return
	case "next_phone":
		c.dialPhone++
		c.err = ""
		return
	}
	if c.busy != "" {
		return
	}
	island.Lock()
	host := island.host
	island.Unlock()
	if host == nil || host.Act == nil {
		return
	}
	id, act, number := c.PhoneID, t.btn.Act, c.Number
	if c.kind == mxDial {
		ph, ok := mxDialPhone(c)
		if !ok {
			return
		}
		id = ph.ID
	}
	if act == "call_back" {
		act = CallDialPhone
	}
	c.busy = t.btn.Act
	c.err = ""
	key, done := c.key, t.btn.Act
	go func() {
		d := mxDone{key: key, act: done}
		if err := host.Act(id, act, number); err != nil {
			d.err = CleanDisplay(err.Error(), 120)
		}
		island.Lock()
		island.done = append(island.done, d)
		island.Unlock()
		cocoa.Async(mxCallRefresh)
	}()
}

// mxHidePill hides a pill (a live call's: until the call ends).
func mxHidePill(c *mxCard) {
	c.hidden = true
	if strings.HasPrefix(c.key, "c|") {
		island.Lock()
		if island.hidden == nil {
			island.hidden = map[string]int{}
		}
		island.hidden[c.key] = c.kind
		island.Unlock()
	}
}

// mxCallEsc (Escape while the island is key) hides every pill and drops a dial prompt.
func mxCallEsc() {
	for i := range mxc.st.cards {
		mxHidePill(&mxc.st.cards[i])
	}
	island.Lock()
	island.dial = nil
	island.Unlock()
	mxCallRefresh()
}

// mxCallMouse: the pointer came onto or left the call's shape on d. Ended pills stay while it is on one, and an
// unfolded card stays open.
func mxCallMouse(d *mxDisp, kind int) {
	if kind != mxMouseEnter && kind != mxMouseExit {
		return
	}
	d.callOver = kind == mxMouseEnter
	on := false
	for _, o := range mxw.disps {
		on = on || o.callOn && o.callOver
	}
	if on == mxc.inside {
		return
	}
	mxc.inside = on
	mxCallPointer(time.Now())
	if !on || mxc.folded {
		mxCallRefresh()
	}
}
