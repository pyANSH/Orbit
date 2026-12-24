// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"slices"
	"testing"
	"time"
)

func TestMxShelfGeometry(t *testing.T) {
	for _, mon := range []islandMonitor{
		{Bounds: iRect{0, 0, 1200, 820}, Work: iRect{0, 28, 1200, 820}, Notch: iRect{522, 0, 678, 28}},
		{Bounds: iRect{-1440, -80, 0, 860}, Work: iRect{-1440, -56, 0, 860}},
		{Bounds: iRect{0, 900, 2560, 2340}, Work: iRect{0, 900, 2560, 2340}},
	} {
		for _, side := range []string{"", "left", "right"} {
			tuck := mxTuckOf(mon, side)
			compact := mxShelfCompactRect(tuck)
			open := mxShelfRect(tuck, mxShelfWidth, mxShelfHeight(false))
			for _, r := range []iRect{compact, open, tuck.hover(0), tuck.rest(false), tuck.rest(true)} {
				if r.T != mon.Bounds.T || r.L < mon.Bounds.L || r.R > mon.Bounds.R {
					t.Fatalf("shape %v on display %v at %q", r, mon.Bounds, side)
				}
			}
			if open.w() != 430 || open.h() != 243 || mxMediaSetH+mxHeaderH(tuck) != open.h() {
				t.Fatalf("inconsistent player or settings %v", open)
			}
			if tuck.Pill {
				if compact.w() != 224 || tuck.hover(0).h() < 20 || tuck.rest(true) != tuck.rest(false) {
					t.Fatalf("unexpected plain display geometry %v", tuck)
				}
			} else {
				header := mxShelfHeaderRoom(tuck, mon.Notch, open.w())
				l, r := header.end, header.limit
				if open.L+l >= mon.Notch.L || open.L+r <= mon.Notch.R || compact.L != mon.Notch.L-34 || compact.R != mon.Notch.R+34 {
					t.Fatalf("camera not clear, header %d %d, compact %v", l, r, compact)
				}
			}
		}
	}
}

func TestMxShelfSideHeaders(t *testing.T) {
	mon := islandMonitor{Bounds: iRect{0, 0, 1200, 820}, Work: iRect{0, 28, 1200, 820}, Notch: iRect{522, 0, 678, 28}}
	w := islandWidthPx("wider")
	for _, side := range []string{"left", "right"} {
		tuck := mxTuckOf(mon, side)
		panel := mxShelfRect(tuck, w, mxShelfHeight(false))
		for _, group := range []struct{ count, size, gap int32 }{{2, 27, 2}, {3, 25, 6}} {
			room := mxShelfHeaderRoom(tuck, mon.Notch, w)
			free := func(l, r int32) bool {
				return l >= 0 && r <= w && (panel.L+r <= mon.Notch.L-5 || panel.L+l >= mon.Notch.R+5)
			}
			next := w
			for range group.count {
				x := room.button(group.size, group.gap)
				if !free(x, x+group.size) || x+group.size > next {
					t.Fatalf("%s header button at %d overlaps the camera or another action", side, x)
				}
				next = x
			}
			if !free(room.start, room.end) || room.end-room.start < 120 || room.end > next {
				t.Fatalf("%s header has no clear space for the label: %+v", side, room)
			}
		}
	}
}

func TestMxShelfNavigation(t *testing.T) {
	n := mxShelfNav{files: []string{"Example.pdf"}}
	keys := mxShelfKeys(430, mxShelfHUD+mxShelfBody)
	if len(keys) != 5 {
		t.Fatal("missing tool")
	}
	for i, name := range []mxTool{"Dictate", "Record", "Send file", "Devices", "Shortcuts"} {
		if mxTools[i].tool != name {
			t.Fatalf("button %d = %q", i, mxTools[i].tool)
		}
		r := keys[i]
		if r.T != 181 || r.h() != 48 || r.w() != 76 || r.L != 17+80*int32(i) {
			t.Errorf("%s at %v", name, r)
		}
		n.selectTool(name)
		if n.tool != name || n.page != 0 {
			t.Fatalf("select %q: %+v", name, n)
		}
		n.page = 1
		n.selectTool(name)
		if n.tool != mxHome || n.page != 0 {
			t.Fatalf("reselect %q: %+v", name, n)
		}
	}
	n.selectTool(mxRecord)
	n.selectTool(mxSend)
	n.selectTool(mxDictate)
	if n.tool != mxDictate || !slices.Equal(n.files, []string{"Example.pdf"}) {
		t.Fatalf("direct switch discarded state %+v", n)
	}
	reply := IslandCard{ID: "reply", Style: CardStyleAnswer}
	if n.showsCard(reply) {
		t.Fatal("reply displaced active tool")
	}
	n.toggleCard(reply)
	if !n.showsCard(reply) {
		t.Fatal("reply unreachable")
	}
	n.toggleCard(reply)
	if n.showsCard(reply) || n.tool != mxHome {
		t.Fatal("return to player")
	}
	if !n.showsCard(IslandCard{ID: "new"}) {
		t.Fatal("new card should have priority")
	}
	if mxCardSecH(IslandCard{Style: CardStyleWide, Steps: []string{"queued", "sent"}, Progress: 0.5, Buttons: []IslandButton{{ID: "cancel"}}}) > mxShelfBody {
		t.Fatal("progress card pushes footer")
	}
}

func TestMxShelfHideAndReveal(t *testing.T) {
	now := time.Unix(10, 0)
	m := mediaMachine{mac: true}
	m.setPrefs(IslandPrefs{On: true, Reveal: true, PopUp: true, HideAfter: 5 * time.Second})
	it := MediaIslandItem{Playing: true, Title: "Glasshouse", Start: 1}
	m.feed(now, &it)
	assert := func(phase islandPhase, closed bool) {
		t.Helper()
		if got := mxShelfPhase(&m, now, closed); got != phase {
			t.Fatalf("got phase %v want %v", got, phase)
		}
	}
	assert(phaseExpanded, false)
	now = now.Add(7 * time.Second)
	assert(phaseCompact, false)
	m.dismiss()
	assert(phaseHidden, true)
	it.PositionMs = 2200
	m.feed(now, &it)
	assert(phaseHidden, true)
	m.pointer(now, true)
	assert(phaseHidden, true)
	m.pointer(now, false)
	var z mxZone
	z.at(now, true, true)
	if z.rested(now.Add(mxRest), false) || z.on() {
		t.Fatal("missing exit reopened island")
	}
	z.at(now, true, true)
	if !z.rested(now.Add(mxRest), true) {
		t.Fatal("no edge reveal")
	}
	m.pointer(now.Add(mxRest), z.on())
	assert(phaseExpanded, true)
	m.dismiss()
	m.pointer(now, false)
	it.Start++
	m.feed(now, &it)
	assert(phaseExpanded, false)
	m.setQuiet(true)
	assert(phaseHidden, false)
	m.setQuiet(false)
	m.setPrefs(IslandPrefs{})
	assert(phaseHidden, false)
}

func TestMxShelfCaptureAndConsent(t *testing.T) {
	cards := []IslandCard{
		{ID: "private", Style: CardStyleAnswer, Secret: true},
		{ID: "dictate-controls", Quiet: true},
		{ID: "voice-meeting-controls", Quiet: true},
		{ID: "voice-record", Style: CardStyleAnswer, Shared: true, Buttons: []IslandButton{{ID: "skip"}, {ID: "start"}}},
	}
	shown, dict, meeting := mxShelfCards(cards)
	if len(shown) != 2 || shown[0].ID != "private" || dict != &cards[1] || meeting != &cards[2] {
		t.Fatal("lost priority or capture controls")
	}
	ask := mxCallConsent(shown, true)
	if ask == nil || ask.ID != "voice-record" || len(ask.Buttons) != 2 || ask.Buttons[1].ID != "start" {
		t.Fatal("consent actions lost to call")
	}
	if mxCallConsent(shown, false) != nil || mxCallConsent(shown[:1], true) != nil {
		t.Fatal("call surfaced hidden content")
	}
	n := mxShelfNav{tool: mxRecord}
	if !n.showsCard(*ask) {
		t.Fatal("record tab cannot answer consent")
	}
	for _, k := range []uint64{1, 2} {
		if !mxCaptureClick(k, 1) || mxCaptureClick(k, 2) || mxCaptureClick(k, 3) {
			t.Fatal("mouse multi-click can reverse or authorize capture")
		}
	}
	if !mxCaptureClick(10, 2) || !mxCaptureClick(0, 0) {
		t.Fatal("keyboard or accessibility activation blocked")
	}
	l := IslandListen{On: true, Meeting: true, Rec: true}
	n.selectTool(mxDevices)
	mini := mxShelfMini(l, &IslandMini{Text: "Timer"})
	if mini == nil || !mini.Steady || mini.Text != "Recording" {
		t.Fatal("recording indicator hidden by timer or navigation")
	}
	l.Paused = true
	if m := mxShelfMini(l, nil); m == nil || m.Text != "Paused" || !m.Steady {
		t.Fatal("paused meeting lost")
	}
}

func TestMxShelfSeek(t *testing.T) {
	left, width := mxShelfTrackRoom(430, 243000)
	for x, want := range map[float64]int64{-1: 0, float64(left) + float64(width)/2: 121500, 430: 243000} {
		if got := mxSeekPosition(x, float64(left), float64(width), 243000); got != want {
			t.Errorf("seek %.1f = %d, want %d", x, got, want)
		}
	}
	if elapsed, left := mxTrackTimes(95000, 243000); elapsed != "1:35" || left != "−2:28" {
		t.Fatal(elapsed, left)
	}
	if elapsed, left := mxTrackTimes(5425000, 9000000); elapsed != "1:30:25" || left != "−59:35" {
		t.Fatal(elapsed, left)
	}
	now := time.Unix(42, 0)
	song := MediaIslandItem{DeviceID: "p", App: "Cider", Title: "Glasshouse", CanSeek: true, DurationMs: 243000, Playing: true, At: now}
	scrub := mxShelfSeek{item: song, dragging: true, pos: 95000}
	if v := scrub.shown(&song, now); v.Playing || v.PositionMs != 95000 || !song.Playing || song.PositionMs != 0 {
		t.Fatal("preview must not change live item")
	}
	for _, key := range []string{"track", "device", "album", "capability", "duration"} {
		next := song
		switch key {
		case "track":
			next.Start++
		case "device":
			next.DeviceID = "other"
		case "album":
			next.Album = "other"
		case "capability":
			next.CanSeek = false
		case "duration":
			next.DurationMs++
		}
		s := scrub
		if s.shown(&next, now) != &next || s.dragging {
			t.Fatalf("%s did not invalidate seek", key)
		}
	}
	scrub.dragging, scrub.until = false, now.Add(time.Second)
	if scrub.shown(&song, now.Add(time.Second)) != &song {
		t.Fatal("stale preview")
	}
}

func TestMxShelfDevices(t *testing.T) {
	targets := []IslandDevice{{ID: "online", Online: true}, {ID: "offline"}}
	batteries := []IslandBattery{{ID: "online", Level: 78}, {ID: "offline", Level: 58}, {ID: "buds", Name: "Earbuds", Kind: "accessory", Level: 61}}
	got := mxShelfDevices(targets, batteries)
	if len(got) != 3 || got[0].status() != "78%" || got[1].status() != "Offline" || got[2].status() != "61%" || len(targets) != 2 {
		t.Fatalf("incorrect device projection %+v", got)
	}
}

func TestMxShelfDeviceSound(t *testing.T) {
	d := mxShelfDevice{IslandDevice: IslandDevice{ID: "work", Name: "Work laptop"}}
	if b := d.soundButton(d.Name); b != (mxBtn{}) {
		t.Fatalf("unexpected audio control on an unsupported device: %+v", b)
	}
	d.Sound = "off"
	if b := d.soundButton(d.Name); b.Style == mxOn || b.Title != "Off" || b.Tip != "Route audio from Work laptop to this Mac" {
		t.Fatalf("cannot enable sound: %+v", b)
	}
	for _, state := range []string{"playing", "waiting", "refused", "offline", "cant", "update", "nooutput"} {
		d.Sound = state
		if b := d.soundButton(d.Name); b.Style != mxOn || b.Title != "On" || b.Tip != "Stop routing audio from Work laptop to this Mac" {
			t.Errorf("cannot disable %s route: %+v", state, b)
		}
	}
}

func TestMxShelfStagedDelivery(t *testing.T) {
	targets := []IslandDevice{{ID: "phone", Online: true}}
	n := mxShelfNav{tool: mxSend, files: []string{"Field notes.pdf"}}
	if n.delivery("", targets, n.files) != nil || n.delivery("other", targets, n.files) != nil || n.delivery("phone", nil, n.files) != nil {
		t.Fatal("released outside a current named destination")
	}
	n.selectTool(mxDevices)
	if n.delivery("phone", targets, n.files) != nil || len(n.files) != 1 {
		t.Fatal("tool switch sent or discarded staged files")
	}
	n.selectTool(mxSend)
	n.picker = &mxFilePicker{}
	if n.delivery("phone", targets, n.files) != nil {
		t.Fatal("selection still in progress")
	}
	n.picker = nil
	input := n.files
	sent := n.delivery("phone", targets, n.files)
	input[0] = "unrelated"
	if !slices.Equal(sent, []string{"Field notes.pdf"}) || len(n.files) != 0 || n.delivery("phone", targets, n.files) != nil {
		t.Fatalf("send must consume the staged selection exactly once: %q", sent)
	}
}

func TestMxShelfRecordRoutes(t *testing.T) {
	now := time.Unix(123, 0)
	l := IslandListen{Meeting: true, Asking: true, MeetingSince: now}
	alert := IslandCard{ID: "private", Secret: true}
	ask := IslandCard{ID: "voice-record", Style: CardStyleAnswer, Shared: true, MeetingSince: now}
	pick := IslandCard{ID: mxCapturePicker, MeetingSince: now}
	guess := IslandCard{ID: mxWindowPicker, MeetingSince: now}
	cards := []IslandCard{alert, pick, ask}
	prompt := mxRecordingPrompt(cards, l, true, false)
	if prompt != &cards[2] || mxRecordingPrompt(cards, IslandListen{}, true, true) != prompt {
		t.Fatal("shared recording question lost behind private content")
	}
	if mxRecordingPrompt(cards, l, false, false) != nil {
		t.Fatal("hidden prompt")
	}
	if got := (&mxShelfNav{tool: mxRecord}).orderCards(slices.Clone(cards), prompt); len(got) != 2 || got[0].ID != ask.ID || got[1].ID != alert.ID {
		t.Fatalf("Record missed active consent: %v", got)
	}
	if got := (&mxShelfNav{}).orderCards(slices.Clone(cards), prompt); len(got) != 2 || got[0].ID != alert.ID {
		t.Fatal("Home priority changed")
	}
	if mxRecordingPrompt(cards[:2], l, true, false) != nil {
		t.Fatal("picker shown without recording")
	}
	l.Rec, l.Asking = true, false
	cards = []IslandCard{alert, guess, pick}
	prompt = mxRecordingPrompt(cards, l, true, false)
	if prompt != &cards[2] || mxRecordingPrompt(cards[:2], l, true, false) != &cards[1] {
		t.Fatal("wrong window step")
	}
	n := mxShelfNav{tool: mxRecord}
	got := n.orderCards(slices.Clone(cards), prompt)
	if len(got) != 2 || got[0].ID != pick.ID || !n.showsCard(got[0]) || !n.showsCard(guess) {
		t.Fatal("cannot change recording source from Record")
	}
	n.selectTool(mxDictate)
	if n.showsCard(got[0]) {
		t.Fatal("private picker covered another tool")
	}
	if mxRecordingPrompt(cards, l, true, true) != nil || mxRecordingPrompt(cards, l, false, false) != nil {
		t.Fatal("private window titles exposed while sharing or hidden")
	}
	l.MeetingSince = now.Add(time.Second)
	if mxRecordingPrompt(cards, l, true, false) != nil || len((&mxShelfNav{}).orderCards(cards, nil)) != 1 {
		t.Fatal("stale meeting picker")
	}
}

func TestMxShelfRecordSession(t *testing.T) {
	now := time.Unix(123, 0)
	l := IslandListen{Meeting: true, Asking: true, MeetingSince: now}
	quiet := IslandCard{ID: "voice-meeting-controls", Quiet: true, MeetingSince: now}
	record := IslandButton{ID: "record", Label: "Record"}
	if label, act := mxMeetingExtra(l, quiet, record); label != "Start recording" || act != ListenRecordStart || act == record.ID {
		t.Fatalf("post-expiry action %q %q", label, act)
	}
	active := l
	active.Rec, active.Asking = true, false
	for _, id := range []string{"copy", "change"} {
		if _, act := mxMeetingExtra(active, quiet, IslandButton{ID: id, Label: id}); act != id {
			t.Fatal(id)
		}
	}
	for _, stale := range []IslandListen{active, {Meeting: true, MeetingSince: now}, {Meeting: true, Asking: true, MeetingSince: now.Add(time.Second)}, {Asking: true, MeetingSince: now}, {Meeting: true, Asking: true}} {
		if _, act := mxMeetingExtra(stale, quiet, record); act != "" {
			t.Fatal("offered capture on a different or already recording meeting")
		}
	}
}

func TestMxShelfSendAccess(t *testing.T) {
	now := IslandPrefs{On: true}
	if !mxSendAllowed(now, false) || mxSendAllowed(now, true) || mxSendAllowed(IslandPrefs{}, false) {
		t.Fatal("send availability")
	}
	n := mxShelfNav{tool: mxSend, files: []string{"Draft.pdf"}}
	cancelled := 0
	n.picker = &mxFilePicker{cancel: func() {
		cancelled++
		if n.picker != nil {
			t.Fatal("completion could still stage files")
		}
	}}
	for _, reason := range []string{"Orbithread is paused", "Files and sending is off in Settings", "Sending is unavailable in privacy mode"} {
		now.SendBlocked = reason
		if mxSendAllowed(now, false) {
			t.Fatalf("allowed while %s", reason)
		}
		n.clearFiles()
	}
	if cancelled != 1 || len(n.files) != 0 || n.tool != mxSend || n.picker != nil {
		t.Fatal("old chooser or selection survived a block")
	}
}

func TestMxShelfSharedIcon(t *testing.T) {
	mini := mxBareCall()
	if !mini.Bare || !mini.Steady || mini.Icon == "" || mini.Text != "" || !mini.Ends.IsZero() || mini.Title != "Orbit" {
		t.Fatal("shared call carries more than a status icon")
	}
}

func TestMxShelfReroutedRecordToggle(t *testing.T) {
	ask := IslandCard{ID: "voice-record", Shared: true, Style: CardStyleAnswer}
	alert := IslandCard{ID: "alert"}
	n := mxShelfNav{tool: mxRecord}
	for _, header := range []bool{false, true} {
		front := n.orderCards([]IslandCard{alert, ask}, &ask)[0]
		if front.ID != ask.ID || !n.showsCard(front) {
			t.Fatal("missing recording question")
		}
		if header {
			n.toggleCard(front)
		} else {
			n.selectTool(mxRecord)
		}
		front = n.orderCards([]IslandCard{alert, ask}, &ask)[0]
		if n.tool != mxHome || n.showsCard(front) {
			t.Fatal("returning to player exposed the preceding alert")
		}
		n.selectTool(mxRecord)
	}
	n.setFront(ask.ID)
	if n.showsPrompt(&ask, true) || n.showsPrompt(nil, false) || !n.showsPrompt(&ask, false) {
		t.Fatal("call unfolded for an unavailable question")
	}
	n.selectTool(mxRecord)
	if n.showsPrompt(&ask, false) {
		t.Fatal("Record reselect did not return to the call")
	}
	n.selectTool(mxRecord)
	if !n.showsCard(ask) {
		t.Fatal("parked question unreachable")
	}
	n.selectTool(mxRecord)
	arrival := IslandCard{ID: "new"}
	n.setFront(arrival.ID)
	if !n.showsCard(arrival) {
		t.Fatal("new arrival kept parked")
	}
}

func TestMxShelfNotification(t *testing.T) {
	now := time.Unix(20, 0)
	cards := []IslandCard{{ID: "sent", Kind: "job", Title: "Sent", Text: "Field notes.pdf"}}
	m := mediaMachine{mac: true}
	m.setPrefs(IslandPrefs{On: true, Reveal: true})
	m.feedCards(now, cards)
	if mxShelfPhase(&m, now, false) != phaseExpanded || !mxNoticePeek(&m, now) {
		t.Fatal("new status should peek")
	}
	var n mxShelfNav
	song := &MediaIslandItem{DurationMs: 240000}
	check := func(item *MediaIslandItem, lines int, want mxNoticeLayout) {
		t.Helper()
		if got := n.noticeLayout(cards, item, lines, mxNoticePeek(&m, now), false); got != want {
			t.Fatalf("layout %+v, want %+v", got, want)
		}
	}
	check(nil, 1, mxNoticeLayout{notice: 58})
	check(song, 1, mxNoticeLayout{player: 136, notice: 58})
	check(&MediaIslandItem{}, 1, mxNoticeLayout{player: 108, notice: 58})
	m.pointer(now, true)
	defer m.pointer(now, false)
	check(nil, 1, mxNoticeLayout{notice: 58, footer: 72})
	check(song, 1, mxNoticeLayout{player: 136, notice: 58, footer: 72})
	cards[0].Buttons = []IslandButton{{ID: "open"}}
	check(song, 3, mxNoticeLayout{player: 136, notice: 124, footer: 72})
	cards[0].Style = CardStyleAnswer
	check(song, 1, mxNoticeLayout{player: 136, notice: 100, footer: 72})
	check(nil, 5, mxNoticeLayout{notice: 136, footer: 72})
	n.page = 1
	check(nil, 5, mxNoticeLayout{notice: 136, footer: 72})
	cards[0].Buttons = nil
	check(nil, 1, mxNoticeLayout{notice: 59, footer: 72})
	n.selectTool(mxDevices)
	check(song, 1, mxNoticeLayout{})
	n.selectTool(mxDevices)
	n.parked = cards[0].ID
	check(song, 1, mxNoticeLayout{})
	n.toggleCard(cards[0])
	if got := n.noticeLayout(cards, song, 1, false, true); got != (mxNoticeLayout{}) {
		t.Fatal("private stack in plain mode")
	}
	cards[0].Shared = true
	check(song, 1, mxNoticeLayout{})
}
