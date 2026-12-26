// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/cocoa"
)

func TestMxShelfRecordingStatus(t *testing.T) {
	for _, state := range []struct {
		listen IslandListen
		label  string
		dot    uint32
	}{
		{IslandListen{Meeting: true, Asking: true}, "Awaiting consent", 0xffcb66},
		{IslandListen{Meeting: true, Rec: true}, "Recording", 0xff8278},
		{IslandListen{Meeting: true, Rec: true, Paused: true}, "Paused", 0xffcb66},
	} {
		if label, dot := mxCaptureState(mxRecord, state.listen); label != state.label || dot != state.dot {
			t.Errorf("%s shows %q with #%06x", state.label, label, dot)
		}
	}
}

// Run the package's go test -c binary with --render-shelf <output directory> [state ...].
// Only synthetic inputs, hidden windows and production layout code. No app
// loop, orderFront, device access, playback, real files or user input.
func renderShelf(dir string, states []string) {
	wanted := func(name string) bool { return len(states) == 0 || slices.Contains(states, name) }
	cocoa.SetPolicy(1)
	mxw.prefs = DefaultIslandPrefs
	mxw.prefs.On, mxw.prefs.Listen, mxw.prefs.Shortcuts = true, true, true
	mxw.prefs.ShowTime = true // must still leave zero pixels on a plain screen
	islandPrefs.p, islandPrefs.set = mxw.prefs, true
	mxw.primaryH = 820
	now := time.Now()
	art := shelfTestArt()
	mxSetArt(art, prepArt(art))
	song := MediaIslandItem{DeviceID: "local", Device: "This Mac", Local: true, App: "Cider", Title: "Glasshouse", Artist: "Mira Vale", Album: "Atlas", Playing: true,
		PositionMs: 95000, DurationMs: 243000, CanPrev: true, CanNext: true, CanSeek: true, CanShuffle: true, CanRepeat: true, Art: art, Start: 1}
	mxw.item = &song
	fake := func(MediaIslandItem) error { panic("unexpected media action") }
	mxm.host = &MediaIslandHost{ToggleShuffle: fake, ToggleRepeat: fake, Seek: func(MediaIslandItem, int64) error { panic("unexpected seek") }}
	mxw.listen = IslandListen{On: true, CanDictate: true, CanRecord: true}
	mxw.targets = []IslandDevice{{ID: "p", Name: "Phone", Kind: "phone", Online: true}, {ID: "d", Name: "Studio Mac", Kind: "desktop", Online: true, Sound: "off"}, {ID: "w", Name: "Work laptop", Kind: "laptop", Online: true, Sound: "playing"}}
	mxw.devices = mxShelfDevices(mxw.targets, []IslandBattery{{ID: "p", Name: "Phone", Kind: "phone", Level: 78}})
	mxw.scList = []IslandShortcut{{ID: "home", Icon: "monitor", Label: "Dashboard"}, {ID: "share", Icon: "send", Label: "Send clipboard"}, {ID: "focus", Icon: "bell", Label: "Focus"}, {ID: "lock", Icon: "lock", Label: "Lock Mac", Hold: true}}
	display := func(notch iRect) *mxDisp {
		d := mxNewDisp()
		d.mon = islandMonitor{Name: "Synthetic", Primary: true, Bounds: iRect{0, 0, 1200, 820}, Work: iRect{0, 28, 1200, 820}, Notch: notch}
		d.tuck = mxTuckOf(d.mon, "")
		mxw.disps, mxw.at, mxw.p = []*mxDisp{d}, d, d.p
		mxw.lay, mxw.kept = mxLayout{}, mxLayout{}
		return d
	}
	d := display(iRect{522, 0, 678, 28})
	draw := func(name string, phase islandPhase, tool mxTool) {
		if !wanted(name) {
			return
		}
		mxw.phase, mxw.nav = phase, mxShelfNav{tool: tool}
		switch name {
		case "settings-layout":
			mxw.nav.page = 1
		case "settings-actions":
			mxw.nav.page = 2
		case "send-staged":
			mxw.nav.files = []string{"Field notes.pdf"}
		}
		peek := strings.HasSuffix(name, "-peek")
		mxMeasureNotice(now, peek)
		w, h := mxMediaSize(phase)
		d.cur, _ = mxMediaRect(d, phase, w, h)
		mxMediaBuild()
		d.p.set(mxGoalOn(d, phase, d.cur), true)
		mxMediaProgress(now)
		mxShelfTick(now)
		shelfTestBitmap(dir, name, d)
	}
	sides := func(prefix string, render func(string)) {
		tuck, width := d.tuck, mxw.prefs.Width
		for _, side := range []string{"left", "right"} {
			if name := prefix + "-" + side; wanted(name) {
				d.tuck = mxTuckOf(d.mon, side)
				mxw.prefs.Width, islandPrefs.p.Width = "wider", "wider"
				render(name)
			}
		}
		d.tuck, mxw.prefs.Width, islandPrefs.p.Width = tuck, width, width
	}
	draw("player", phaseExpanded, mxHome)
	draw("dictate-ready", phaseExpanded, mxDictate)
	mxw.listen.Dict, mxw.listen.DictSince = true, now.Add(-23*time.Second)
	mxw.dict = &IslandCard{ID: "dictate-controls", Text: "Let's move the design review to Thursday afternoon."}
	draw("dictate", phaseExpanded, mxDictate)
	mxw.listen.Dict, mxw.dict = false, nil
	mxw.listen.Meeting, mxw.listen.Rec, mxw.listen.MeetingSince = true, true, now.Add(-163*time.Second)
	since := mxw.listen.MeetingSince
	mxw.meeting = &IslandCard{ID: "voice-meeting-controls", MeetingSince: since, Quiet: true, Text: "Meeting audio and notes", Buttons: []IslandButton{{ID: "copy", Label: "Copy"}, {ID: "change", Label: "Change"}}}
	draw("meeting", phaseExpanded, mxRecord)
	draw("devices", phaseExpanded, mxDevices)
	alert := IslandCard{ID: "alert", Title: "File received"}
	ask := IslandCard{ID: "voice-record", MeetingSince: since, Title: "Record this meeting?", Icon: "mic", Accent: "warn", Shared: true, Style: CardStyleAnswer, Until: now.Add(time.Minute),
		Text: "“May I record this meeting so I can take notes?” Recording other people usually needs their consent.", Buttons: []IslandButton{{ID: "copy", Label: "Copy"}, {ID: "skip", Label: "Skip"}, {ID: "start", Label: "Start recording", Primary: true}}}
	picker := IslandCard{ID: mxCapturePicker, MeetingSince: since, Title: "What should the pictures show?", Text: "For this recording only", Icon: "video", Until: now.Add(45 * time.Second),
		Buttons: []IslandButton{{ID: "window", Label: "Window"}, {ID: "screen", Label: "Screen"}, {ID: "whole", Label: "Whole screen"}, {ID: "none", Label: "None"}}}
	windows := IslandCard{ID: mxCapturePicker, MeetingSince: since, Title: "Which window?", Text: "For the meeting's pictures", Icon: "video", Until: now.Add(46 * time.Second),
		Buttons: []IslandButton{{ID: "w0", Label: "Team project planning"}, {ID: "w1", Label: "Meeting room"}, {ID: "w2", Label: "Launch notes"}, {ID: "more", Label: "More"}}}
	prompt := func(cards ...IslandCard) {
		mxw.recordPrompt = mxRecordingPrompt(cards, mxw.listen, mxw.prefs.On, mxw.plain)
		mxw.cards, _, _ = mxShelfCards(cards)
		mxw.nav = mxShelfNav{tool: mxRecord}
		mxw.cards = mxw.nav.orderCards(mxw.cards, mxw.recordPrompt)
		mxw.promptLines = mxShelfReply(mxw.cards, false)
	}
	prompt(alert, picker)
	draw("record-picker", phaseExpanded, mxRecord)
	mxw.listen.Rec, mxw.listen.Asking = false, true
	mxw.meeting = &IslandCard{ID: "voice-meeting-controls", Quiet: true, MeetingSince: since, Text: "Not recorded yet", Buttons: []IslandButton{{ID: "record", Label: "Record"}}}
	prompt(alert, ask)
	draw("record-consent", phaseExpanded, mxRecord)
	sides("record-consent", func(name string) { draw(name, phaseExpanded, mxRecord) })
	prompt()
	draw("record-expired", phaseExpanded, mxRecord)
	mxw.listen.Meeting, mxw.listen.Asking, mxw.meeting = false, false, nil
	draw("shortcuts", phaseExpanded, mxShortcuts)
	draw("send", phaseExpanded, mxSend)
	draw("send-staged", phaseExpanded, mxSend)
	mxw.prefs.SendBlocked = "Files and sending is off in Settings"
	mxClearBlockedFiles(mxw.prefs, now)
	if len(mxw.nav.files) != 0 {
		panic("staged files survived disabled sending")
	}
	draw("send-disabled", phaseExpanded, mxSend)
	mxw.prefs.SendBlocked = ""
	draw("settings", phaseSettings, mxHome)
	draw("settings-layout", phaseSettings, mxHome)
	draw("settings-actions", phaseSettings, mxHome)
	status := IslandCard{ID: "sent", Kind: "job", Title: "Sent to Studio Mac", Text: "Field notes.pdf", Icon: "check"}
	mxw.cards = []IslandCard{status}
	draw("player-notice-peek", phaseExpanded, mxHome)
	draw("player-notice", phaseExpanded, mxHome)
	draw("notice-devices", phaseExpanded, mxDevices)
	mxw.cards = []IslandCard{{ID: "meeting", Kind: "meeting", Title: "Design review", Text: "Join the product team in the studio to review the first draft and decide which changes go into the next release.",
		Ends: now.Add(5 * time.Minute), Buttons: []IslandButton{{ID: "join", Label: "Join", Primary: true}, {ID: "later", Label: "Snooze 2 min"}}}, status}
	draw("notice-actions", phaseExpanded, mxHome)
	mxw.cards = []IslandCard{{ID: "delivery", Title: "Delivery", Text: "The courier has picked up your order and is on the way to the office.", Note: "Arrives by 2 PM", Style: CardStyleWide,
		Steps: []string{"Packed", "Picked up", "Delivered"}, Progress: 0.5, Step: 1, Buttons: []IslandButton{{ID: "track", Label: "Track delivery"}}}}
	draw("notice-progress", phaseExpanded, mxHome)
	mxw.cards = []IslandCard{{ID: "assistant", Title: "Reply", Style: CardStyleAnswer, Icon: "message", Text: "The review moved to Thursday at 2 PM.", Pin: true, Buttons: []IslandButton{{ID: "copy", Label: "Copy", Primary: true}}}}
	draw("reply", phaseExpanded, mxHome)
	mxw.cards[0].Text = strings.Repeat("A new paragraph in the draft gives the time and the location of the design review. ", 4)
	draw("reply-long", phaseExpanded, mxHome)
	mxw.cards, mxw.lines = nil, nil
	draw("compact", phaseCompact, mxHome)
	d = display(iRect{})
	mxw.item = nil
	mxw.cards = []IslandCard{status}
	draw("notice-peek", phaseExpanded, mxHome)
	draw("notice-open", phaseExpanded, mxHome)
	mxw.cards = []IslandCard{{ID: "code", Kind: "otp", Icon: "key", Title: "Code from Phone", Secret: true, Text: "123456", Buttons: []IslandButton{{ID: "copy", Label: "Copy", Primary: true}, {ID: "dismiss", Label: "Dismiss"}}}}
	draw("code-peek", phaseExpanded, mxHome)
	mxw.inside = true
	draw("code-open", phaseExpanded, mxHome)
	mxw.inside, mxw.cards, mxw.item = false, nil, &song
	draw("edge-open", phaseExpanded, mxHome)
	draw("edge-playing", phaseCompact, mxHome)
	draw("edge-closed", phaseHidden, mxHome)
	if wanted("edge-open") && wanted("edge-playing") && wanted("edge-closed") {
		shelfTestEdges(dir)
	}
	draw("edge-reopen", phaseExpanded, mxDevices)
	d = display(iRect{522, 0, 678, 28})
	d.callOn, d.call = true, mxCallShowsCard
	mxc.host, mxc.vis, mxc.heights = true, []int{0}, []int32{64}
	mxc.st.cards = []mxCard{{IslandCall: IslandCall{Caller: "Mira Vale", Phone: "Phone", State: "ringing", Incoming: true}, kind: mxRinging, key: "call"}}
	call := func(name string) {
		if !wanted(name) {
			return
		}
		d.cur = mxCallRect(d)
		mxCallBuild(d)
		d.p.set(mxCallGoal(d, d.cur), true)
		mxShelfTick(now)
		shelfTestBitmap(dir, name, d)
	}
	call("call")
	mxc.up = true
	mxc.st.cards[0].State, mxc.st.cards[0].kind = "active", mxOnPhone
	d.callNav = mxShelfNav{tool: mxSend, files: []string{"Field notes.pdf"}}
	mxw.prefs.SendBlocked = "Orbithread is paused"
	mxClearBlockedFiles(mxw.prefs, now)
	if len(d.callNav.files) != 0 {
		panic("call kept revoked file selection")
	}
	call("call-send-paused")
	mxw.prefs.SendBlocked = ""
	d.callNav.tool = mxRecord
	mxw.listen.Meeting, mxw.listen.Asking = true, true
	prompt(alert, ask)
	call("call-consent")
	sides("call-consent", call)
	mxw.listen.Asking, mxw.listen.Rec = false, true
	prompt(alert, windows)
	call("call-picker")
	if !wanted("call-picker-hidden") && !wanted("call-sharing") && !wanted("call-private") {
		return
	}
	// Enter privacy from a visible picker. No private text may fade through
	// or remain available in the accessibility tree, even between frames.
	if !wanted("call-picker") {
		d.cur = mxCallRect(d)
		mxCallBuild(d)
		d.p.set(mxCallGoal(d, d.cur), true)
	}
	islandPlainOn.Store(true)
	mxMediaPrivacy(true)
	for _, b := range d.p.boxes {
		if !cocoa.Get[bool](b.view, "isHidden") {
			panic("private call fading through")
		}
	}
	mxw.listen, mxw.item = IslandListen{}, nil
	prompt(windows)
	mxCallPlan(now)
	if d.callOn || len(d.callBtns) != 0 || len(d.callShelf.actions) != 0 || !mxc.up || len(mxc.st.cards) != 1 {
		panic("shared call still interactive or lost")
	}
	mxw.mini = plainMini(&IslandMini{Icon: "record", Title: "Meeting", Steady: true, Accent: "bad"})
	draw("call-picker-hidden", phaseMini, mxHome)
	mxw.mini = mxBareCall()
	draw("call-private", phaseMini, mxHome)
	prompt(ask)
	draw("call-sharing", phaseExpanded, mxHome)
}

func shelfTestBitmap(dir, name string, d *mxDisp) {
	p := d.p
	if p.shown || cocoa.Get[bool](p.panel, "isVisible") || d.cur.T != d.mon.Bounds.T || p.env.T != d.mon.Bounds.T {
		panic("expected a hidden panel at the top edge")
	}
	cocoa.Send(p.root, "layoutSubtreeIfNeeded")
	if !p.goal.Passive {
		shelfTestControls(name, d)
	} else if mxw.plain {
		if !cocoa.Get[bool](d.p.panel, "ignoresMouseEvents") || len(mxw.lay.shelf.actions) > 0 || mxw.lay.miniTime != 0 {
			panic("shared icon must be passive without words or controls")
		}
	}
	cocoa.Send(p.root, "displayIfNeeded")
	cocoa.Send(cocoa.Class("CATransaction"), "flush")
	const scale = 2
	w, h := max(540, int64(d.cur.w())+110), max(86, int64(d.cur.h())+38)
	rep := cocoa.Send(cocoa.Send(cocoa.Class("NSBitmapImageRep"), "alloc"),
		"initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bytesPerRow:bitsPerPixel:",
		uintptr(0), w*scale, h*scale, int64(8), int64(4), true, false, cocoa.String("NSDeviceRGBColorSpace"), int64(0), int64(0))
	defer cocoa.Release(rep)
	gc := cocoa.Send(cocoa.Class("NSGraphicsContext"), "graphicsContextWithBitmapImageRep:", rep)
	ctx := cocoa.Get[uintptr](gc, "CGContext")
	var scaleCTM, translate func(uintptr, float64, float64)
	if ctx == 0 || !cocoa.Func(&scaleCTM, "CoreGraphics", "CGContextScaleCTM") || !cocoa.Func(&translate, "CoreGraphics", "CGContextTranslateCTM") {
		panic("bitmap context unavailable")
	}
	// The production root is flipped. Match its y-down display coordinates.
	scaleCTM(ctx, scale, -scale)
	translate(ctx, float64(w-int64(d.cur.w()))/2-float64(d.cur.L-p.env.L), -float64(h))
	cocoa.Send(cocoa.Send(p.root, "layer"), "renderInContext:", ctx)
	data := cocoa.Bytes(cocoa.Send(rep, "representationUsingType:properties:", uint64(4), cocoa.Send(cocoa.Class("NSDictionary"), "dictionary")))
	if err := os.WriteFile(filepath.Join(dir, name+".png"), data, 0600); err != nil {
		panic(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	_, _, _, alpha := img.At(img.Bounds().Dx()/2, 0).RGBA()
	fmt.Printf("%s %dx%d at y=%d, top alpha %d, passive %t\n", name, d.cur.w(), d.cur.h(), d.cur.T, alpha>>8, p.goal.Passive)
	if name != "edge-closed" {
		// A rounded floating panel can also pass the centre-pixel check.
		// Both top corners must touch the very first row.
		for _, x := range []int{int(w-int64(d.cur.w())) + 2, int(w+int64(d.cur.w())) - 3} {
			if _, _, _, a := img.At(x, 0).RGBA(); a != 65535 {
				panic(fmt.Sprintf("%s has a top gap at x=%d", name, x))
			}
		}
	}
	if name != "edge-closed" && alpha < 65535 {
		panic("active notch does not meet screen edge")
	}
	if name == "edge-closed" {
		if !p.goal.Passive || p.shadOn || !cocoa.Get[bool](p.panel, "ignoresMouseEvents") {
			panic("closed panel intercepts input or casts a shadow")
		}
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
					panic(fmt.Sprintf("closed pixel %d,%d has alpha %d", x, y, a))
				}
			}
		}
	}
}

// Inspect AppKit frames and accessibility labels, including the shared-call
// controls. All visible views are real production views. No input is posted.
func shelfTestControls(name string, d *mxDisp) {
	ui := &mxw.lay.shelf
	if d.callOn {
		ui = &d.callShelf
	}
	keys := mxShelfKeys(d.cur.w(), d.cur.h()-mxShelfFooter)
	peek := strings.HasSuffix(name, "-peek")
	if name == "devices" {
		// Check the real hit targets without posting events or changing a route.
		check := func(x, y int32, want string) {
			hit := cocoa.Send(mxw.lay.content, "hitTest:", cocoa.Point{X: float64(x), Y: float64(mxHeaderH(d.tuck) + y)})
			if !cocoa.Get[bool](hit, "isKindOfClass:", cocoa.Class("OrbitShelfButton")) || cocoa.GoString(cocoa.Send(hit, "accessibilityLabel")) != want {
				panic("missing device action: " + want)
			}
		}
		check(90, 23, "Open Phone, 78%")
		check(90, 63, "Open Studio Mac, Online")
		check(d.cur.w()-51, 63, "Route audio from Studio Mac to this Mac")
		check(90, 103, "Open Work laptop, Online")
		check(d.cur.w()-51, 103, "Stop routing audio from Work laptop to this Mac")
	}
	if !d.callOn && !mxw.plain && mxw.stack.notice > 0 {
		l := mxw.lay
		if mxw.item != nil && (l.track != mxw.item || l.slider == 0 || l.open[3] > float64(l.playerH) || l.progRect[1]+14 > float64(l.playerH)) {
			panic("player lost or overlaps notification in " + name)
		}
		if mxw.item == nil && (l.track != nil || l.playerH != 0) {
			panic("idle player in " + name)
		}
		if name == "notice-actions" && (len(l.btns) != 2 || l.cardID != "meeting" || l.cardCount == 0 || len(mxw.lines) < 2) {
			panic("missing notification actions, countdown or wrapped message")
		}
		if mxw.cards[0].Secret && (len(mxw.lines) != 1 || (mxw.lines[0] == cardSecretMask) != peek) {
			panic("incorrect secret visibility")
		}
		// AppKit hit testing on a hidden view posts no mouse events.
		hit := func(x, y int32) ID {
			return cocoa.Send(l.content, "hitTest:", cocoa.Point{X: float64(x), Y: float64(mxHeaderH(d.tuck) + y)})
		}
		if !cocoa.Get[bool](hit(90, l.playerH+38), "isKindOfClass:", cocoa.Class("OrbitIslandHit")) {
			panic("notification body cannot receive swipes in " + name)
		}
		if len(l.btns) > 0 && !cocoa.Get[bool](hit(90, l.playerH+mxw.stack.notice-22), "isKindOfClass:", cocoa.Class("OrbitIslandButton")) {
			panic("unreachable notification button in " + name)
		}
		if d.p.onScreen() != d.cur || cocoa.Get[cocoa.Rect](d.p.track, "rect").H != float64(d.cur.h()) ||
			cocoa.Get[cocoa.Rect](l.box, "bounds").H != float64(d.cur.h()) {
			panic("notification, panel and hover region differ in " + name)
		}
	}
	count := 0
	var consent []string
	choices := 0
	staged := 0
	showPlayer := false
	for _, action := range ui.actions {
		if mxw.prefs.SendBlocked != "" && (action.drop != nil || action.staged) {
			panic("transfer target while blocked")
		}
		if action.staged {
			if !cocoa.Get[bool](action.button, "isKindOfClass:", cocoa.Class("OrbitShelfFiles")) || len(ui.nav.files) == 0 {
				panic("unavailable staged file")
			}
			staged++
		}
		label := cocoa.GoString(cocoa.Send(action.button, "accessibilityLabel"))
		r := cocoa.Get[cocoa.Rect](action.button, "convertRect:toView:", cocoa.Get[cocoa.Rect](action.button, "bounds"), d.p.root)
		r.X -= float64(d.cur.L - d.p.env.L)
		if label == "Show player" {
			showPlayer = cocoa.GoString(cocoa.Send(action.button, "toolTip")) == label
		}
		if r.Y < float64(mxHeaderH(d.tuck)) && !d.mon.Notch.empty() {
			x := r.X + float64(d.cur.L)
			if x < float64(d.mon.Notch.R+5) && x+r.W > float64(d.mon.Notch.L-5) {
				panic("header button overlaps camera in " + name)
			}
		}
		if label == "" {
			panic("missing accessible button label in " + name)
		}
		for i, key := range mxTools {
			if label == string(key.tool) || strings.HasPrefix(label, string(key.tool)+", ") {
				want := keys[i]
				if r != mxFr(want.L, want.T, want.w(), want.h()) {
					panic(fmt.Sprintf("%s %s at %v want %v", name, label, r, want))
				}
				count++
			}
		}
		if label == "Cancel picture selection" || label == "Take no pictures" {
			choices++
		}
		if label == "Start recording" || label == "Skip" || label == "Copy" {
			consent = append(consent, label)
		}
	}
	if (strings.HasPrefix(name, "record-consent") || name == "record-picker") && !showPlayer {
		panic("missing player return action in " + name)
	}
	if name == "send-staged" && staged != 1 {
		panic("expected one draggable file row")
	}
	if mxw.plain && (len(d.callBtns) != 0 || len(ui.actions) != len(consent)) {
		panic("extra shared actions")
	}
	if (mxw.plain || peek) && count != 0 || !mxw.plain && !peek && count != 5 {
		panic(fmt.Sprintf("%s footer has %d actions", name, count))
	}
	if d.callOn && mxw.recordPrompt != nil && len(d.callBtns) < 2 {
		panic("missing call controls")
	}
	if mxw.recordPrompt != nil && mxw.recordPrompt.Shared && len(consent) != 3 {
		panic("missing consent controls")
	}
	if name == "record-expired" && !slices.Equal(consent, []string{"Start recording"}) {
		panic("explicit recording control unavailable")
	}
	if mxw.plain && choices != 0 {
		panic("private window picker on shared display")
	}
	if mxw.recordPrompt != nil && mxPictureChoice(*mxw.recordPrompt) {
		if choices != 1 {
			panic("missing picker")
		}
		for _, b := range mxw.recordPrompt.Buttons {
			found := false
			for _, a := range ui.actions {
				if cocoa.GoString(cocoa.Send(a.button, "accessibilityLabel")) == b.Label {
					found = true
					break
				}
			}
			if !found {
				panic("missing choice " + b.Label)
			}
		}
	}
}

// Compose the unmodified edge renders onto the same synthetic menu bar and
// desktop so a fully transparent frame can be distinguished from a dark one.
func shelfTestEdges(dir string) {
	frame := image.NewRGBA(image.Rect(0, 0, 1080, 938))
	y := 0
	for _, name := range []string{"edge-open", "edge-playing", "edge-closed"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".png"))
		if err != nil {
			panic(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			panic(err)
		}
		rect := img.Bounds().Add(image.Pt(0, y))
		draw.Draw(frame, rect, image.NewUniform(color.RGBA{88, 119, 148, 255}), image.Point{}, draw.Src)
		draw.Draw(frame, image.Rect(0, y, 1080, y+56), image.NewUniform(color.RGBA{157, 178, 198, 255}), image.Point{}, draw.Src)
		draw.Draw(frame, rect, img, image.Point{}, draw.Over)
		y = rect.Max.Y + 16
	}
	var b bytes.Buffer
	if err := png.Encode(&b, frame); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "edge-states.png"), b.Bytes(), 0600); err != nil {
		panic(err)
	}
}

// Synthetic art for exercising the production decoder, clipping and tint.
func shelfTestArt() string {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			c := color.RGBA{uint8(219 + min(y/2, 36)), uint8(52 + y/2), uint8(28 + y/3), 255}
			if (x-167)*(x-167)+(y-100)*(y-100) < 58*58 {
				c = color.RGBA{255, 226, 174, 255}
			}
			switch {
			case y > 250-x*2/5 || y > 209-x/3 && x%15 < 8 || y > 160-x/4 && y < 209-x/3 || x < 116 && y > 91+max(50-x, x-50)*2/3:
				c = color.RGBA{22, 27, 35, 255}
			case y > 205-x/3:
				c = color.RGBA{255, 176, 111, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}
