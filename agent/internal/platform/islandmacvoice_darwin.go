// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"orbit/internal/cocoa"
)

// The tool opens before the microphone does. Every capture control sends
// the actual session it was drawn for. A tab switch never calls ListenFor.
func (ui *mxShelfUI) voice(box ID, w int32) {
	seen := mxw.listen
	dictating := ui.nav.tool == mxDictate
	dispatch := func(act string) func(*MediaIslandHost) {
		return func(host *MediaIslandHost) {
			if host != nil && host.ListenFor != nil && !islandPlain() {
				go host.ListenFor(seen, act)
			}
		}
	}
	if dictating && seen.Dict {
		ui.clock(box, w, "Dictating", seen.DictSince)
		said := "Listening…"
		if c := mxw.dict; c != nil && !c.Secret {
			said = cmp.Or(CleanDisplay(c.Text, 500), said)
		}
		lines := mxShelfLines(said, w-2*mxShelfPad, 14, 3, true)
		for i, line := range lines {
			mxShelfText(box, mxFr(18, 32+18*int32(i), w-36, 19), line, 14, mxRegular, mxShelfWhite, 0)
		}
		ui.voiceButton(box, mxFr(w-193, 92, 82, 32), "Cancel", "Cancel dictation without typing", mxNeutral, dispatch(DictActCancel))
		ui.voiceButton(box, mxFr(w-103, 92, 83, 32), "Finish", "Finish dictation and type", mxBig, dispatch(ListenDictate))
		return
	}
	if !dictating && seen.Meeting {
		title := "Listening to meeting"
		text := ""
		if seen.Rec {
			title = "Recording meeting"
		}
		if seen.Paused {
			title = "Meeting paused"
		}
		if seen.Asking {
			title = "Waiting for consent"
		}
		if c := mxw.meeting; c != nil && !c.Secret {
			text = CleanDisplay(c.Text, 180)
			if c.Thumb != "" {
				if img := mxThumb(*c, 32); img != 0 {
					mxImageView(box, mxFr(20, 40, thumbW(32), 32), img, 5)
				}
			}
		}
		ui.clock(box, w, title, seen.MeetingSince)
		x := int32(18)
		if mxw.meeting != nil && mxw.meeting.Thumb != "" {
			x += thumbW(32) + 8
		}
		for i, line := range mxShelfLines(text, w-x-20, 13, 2, false) {
			mxShelfText(box, mxFr(x, 39+18*int32(i), w-x-18, 18), line, 13, mxRegular, mxShelfSub, 0)
		}
		pause, act := "Pause", ListenPause
		if seen.Paused {
			pause, act = "Resume", ListenResume
		}
		stop := "Stop listening"
		if seen.Rec {
			stop = "Stop recording"
		}
		ui.voiceButton(box, mxFr(20, 92, 78, 32), pause, pause+" meeting", mxNeutral, dispatch(act))
		ui.voiceButton(box, mxFr(w-144, 92, 124, 32), stop, stop, mxRed, dispatch(ListenStop))
		// These are the server's own meeting actions. Its "record" button
		// starts capture, so name it explicitly if the question timed out.
		if c := mxw.meeting; c != nil {
			x := int32(104)
			for _, b := range c.Buttons {
				label, action := mxMeetingExtra(seen, *c, b)
				if action == "" {
					continue
				}
				run := mxPressCard(*c, action)
				if action == ListenRecordStart {
					run = dispatch(action)
				}
				bw := min(max(mxTextWidth(label, 12, mxMedium)+20, 62), w-x-150)
				if bw <= 0 {
					break
				}
				ui.voiceButton(box, mxFr(x, 92, bw, 32), label, label, mxNeutral, run)
				x += bw + 6
			}
		}
		return
	}
	if seen.Meeting || seen.Dict {
		other, caption := mxRecord, "A meeting is in progress"
		if seen.Dict {
			other, caption = mxDictate, "Dictation is in progress"
		}
		ui.empty(box, w, caption, "Show "+string(other), func(host *MediaIslandHost) {
			ui.nav.selectTool(other)
			cocoa.Async(mxMediaRefresh)
		})
		return
	}
	act, ready, icon, title, button := ListenRecord, seen.CanRecord, "record.circle", "Record a meeting", "Start recording"
	detail := "Orbit uses your meeting and consent settings."
	if dictating {
		act, ready, icon, title, button = ListenDictate, seen.CanDictate, "mic", "Dictation", "Start dictation"
		detail = "Finish to type in the app you're using."
	}
	if !ready {
		if dictating {
			button = "Set up dictation"
		} else {
			button = "Set up recording"
		}
		detail = "Check your microphone and voice settings."
	}
	mxShelfIcon(box, mxFr(20, 13, 36, 46), icon, 26, mxMediaAccent(true))
	mxShelfText(box, mxFr(66, 12, w-86, 24), title, 18, mxSemibold, mxShelfWhite, 0)
	mxShelfText(box, mxFr(66, 39, w-84, 21), detail, 13, mxRegular, mxShelfSub, 0)
	run := dispatch(act)
	if !ready {
		run = func(host *MediaIslandHost) {
			if host != nil && host.ListenSetup != nil {
				go host.ListenSetup(act)
			}
		}
	}
	ui.voiceButton(box, mxFr(w-166, 85, 146, 34), button, button, mxBig, run)
}

func (ui *mxShelfUI) clock(box ID, w int32, title string, since time.Time) {
	ui.since = since
	symbol := "waveform"
	_, ink := mxCaptureState(ui.nav.tool, mxw.listen)
	if ui.nav.tool == mxRecord && mxw.listen.Paused {
		symbol = "pause.fill"
	}
	mxShelfIcon(box, mxFr(20, 5, 20, 22), symbol, 15, ink)
	mxShelfText(box, mxFr(46, 5, w-178, 23), title, 17, mxSemibold, mxShelfWhite, 0)
	if !since.IsZero() {
		ui.timer = mxLabel(box, mxFr(w-124, 3, 106, 26), mxDuration(time.Since(since)), 19, mxMedium, mxColor(mxShelfWhite, 1), true, 1)
	}
}

// Consent and window choices are snapshots of a specific meeting and step.
// CardFor verifies that exact card under the server's card lock.
func mxPressCard(seen IslandCard, act string) func(*MediaIslandHost) {
	return func(host *MediaIslandHost) {
		if host == nil || !seen.Shared && islandPlain() {
			return
		}
		if seen.ID == "voice-meeting-controls" && (act == "record" || act == ListenRecordStart) {
			return
		}
		if seen.Shared || mxPictureChoice(seen) || seen.ID == "voice-meeting-controls" {
			if host.CardFor != nil && (seen.Until.IsZero() || time.Now().Before(seen.Until)) {
				go host.CardFor(seen, act)
			}
			return
		}
		if host.Card != nil {
			go host.Card(seen.ID, act)
		}
	}
}

// The server offers up to four choices, including More. Display the same
// choices on the main Shelf and under a live call, never on a shared screen.
func (ui *mxShelfUI) picturePicker(box ID, w int32, c IslandCard) {
	if mxw.plain || ui.d.quiet {
		return
	}
	mxShelfIcon(box, mxFr(20, 3, 20, 21), "video", 15, mxMediaAccent(true))
	mxShelfText(box, mxFr(47, 3, w-106, 21), cardTitle(c), 15, mxSemibold, mxShelfWhite, 0)
	mxShelfText(box, mxFr(19, 26, w-40, 19), cardText(c, false), 13, mxRegular, mxShelfSub, 0)
	f := mxFr(w-47, 3, 28, 28)
	mxShelfIcon(box, f, "xmark", 12, mxShelfSub)
	closeTitle := "Cancel picture selection"
	if c.ID == mxWindowPicker {
		closeTitle = "Take no pictures"
	}
	ui.button(box, f, closeTitle, false, mxPressCard(c, ""))
	bw := (w - 48) / 2
	for i, b := range c.Buttons {
		title := cardBtnLabel(b)
		f := mxFr(20+int32(i%2)*(bw+8), 51+int32(i/2)*39, bw, 32)
		ui.voiceButton(box, f, title, title, mxNeutral, mxPressCard(c, b.ID))
	}
}

func mxShelfLines(text string, width int32, size float64, count int, tail bool) []string {
	measure := func(s string) int32 { return mxTextWidth(s, size, mxRegular) }
	return answerShown(wrapText(text, width, measure), count, tail, width, measure)
}

func mxShelfReply(cards []IslandCard, inside bool) []string {
	if !cardsAnswer(cards) {
		return nil
	}
	c := cards[0]
	text := answerText(c)
	if c.Secret {
		text = cardText(c, inside)
	}
	return wrapText(text, mxOpenW()-2*mxShelfPad, func(s string) int32 { return mxTextWidth(s, 14, mxRegular) })
}

func (ui *mxShelfUI) voiceButton(box ID, f cocoa.Rect, title, tip string, style int, run func(*MediaIslandHost)) {
	ui.pill(box, f, title, tip, style, func(host *MediaIslandHost) {
		ev := cocoa.Send(cocoa.App(), "currentEvent")
		if ev != 0 {
			kind := cocoa.Get[uint64](ev, "type")
			if (kind == 1 || kind == 2) && !mxCaptureClick(kind, cocoa.Get[int64](ev, "clickCount")) {
				return
			}
		}
		run(host)
	})
}

func (ui *mxShelfUI) reply(box ID, w int32, c IslandCard, lines []string) {
	h := mxReplyHeight(c, len(lines))
	acc := cardAccent(c, true, mxMediaAccent(true))
	mxShelfIcon(box, mxFr(20, 5, 18, 21), islandSymbol(cardIcon(c)), 14, acc)
	const per = mxReplyPage
	right := w - 18
	if len(lines) > per {
		if c.Tail {
			lines = lines[len(lines)-per:]
		} else {
			pages := (len(lines) + per - 1) / per
			page := min(ui.nav.page, pages-1)
			lines = lines[page*per : min(len(lines), (page+1)*per)]
			right -= 88
			ui.pill(box, mxFr(right, 5, 88, 25), fmt.Sprintf("Next %d/%d", page+1, pages), "Next page", mxNeutral, func(*MediaIslandHost) {
				ui.nav.page = (page + 1) % pages
				cocoa.Async(mxMediaRefresh)
			})
			right -= 7
		}
	}
	if note := CleanDisplay(c.Note, 32); note != "" {
		nw := min(mxTextWidth(note, 12, mxMedium)+8, 134)
		mxShelfText(box, mxFr(right-nw, 7, nw, 18), note, 12, mxMedium, mxShelfSub, 1)
		right -= nw + 6
	}
	mxShelfText(box, mxFr(43, 6, right-43, 21), cardTitle(c), 14, mxSemibold, mxShelfWhite, 0)
	for i, line := range lines {
		mxShelfText(box, mxFr(18, 31+int32(i)*18, w-36, 19), line, 14, mxRegular, mxShelfWhite, 0)
	}
	if !c.Shared {
		// Keep the page control above the swipe region.
		mxHit(box, mxFr(0, 30, w, h-30))
	}
	buttons := slices.Clone(c.Buttons)
	if mxCanPinReply(c) {
		buttons = append([]IslandButton{{ID: "pin", Label: "Pin reply"}}, buttons...)
	}
	var widths []int32
	for _, b := range buttons {
		widths = append(widths, mxTextWidth(cardBtnLabel(b), 12, mxMedium)+28)
	}
	widths = fitButtons(widths, w-2*mxShelfPad, 7, 54)
	x := w - mxShelfPad
	for i := len(buttons) - 1; i >= 0; i-- {
		b := buttons[i]
		style := mxNeutral
		if b.Primary {
			style = mxBig
		}
		x -= widths[i]
		ui.voiceButton(box, mxFr(x, h-41, widths[i], 31), cardBtnLabel(b), cardBtnLabel(b), style, mxPressCard(c, b.ID))
		x -= 7
	}
}
