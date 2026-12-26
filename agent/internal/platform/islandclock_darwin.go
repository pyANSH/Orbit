// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"math"
	"time"

	"orbit/internal/cocoa"
)

// The Mac island's clock (island.showTime; the shape and the style's parsing in islandclockmac.go). Each display's
// resting shape shows it while the island is on, nothing else is drawn there (a card, wings, a call) and no
// full-screen app covers it. The label's text changes on the minute without a rebuild (mxClockTick); so does the
// date's (island.showDate) at midnight.

// mxClock is the clock's main-thread state: the user's style (read at most once a minute, like the Windows bar's)
// and what each display's resting shape was built with.
var mxClock struct {
	at    time.Time
	style clockStyle
	built map[*mxDisp]mxClockBuilt
	// the date (island.showDate): its style and its widest width (points), read at most once a minute
	dateAt time.Time
	date   dateStyle
	dateW  int32
}

// mxClockBuilt is a display's resting content: what it was built for (mxClockSig, "" = no clock), its box, its
// time label (with the date on the pill) and the date's label in the left wing (retained; 0 = none).
type mxClockBuilt struct {
	sig   string
	box   ID
	label ID
	date  ID
}

// mxClockStyleNow is the user's time style (System Settings → General → Date & Time: the 24-hour switch, and the
// region's format): NSDateFormatter's short time style; unreadable = the 24-hour clock.
func mxClockStyleNow(now time.Time) clockStyle {
	if !mxClock.at.IsZero() && now.Sub(mxClock.at) < time.Minute && now.After(mxClock.at) {
		return mxClock.style
	}
	f := ""
	cocoa.Pool(func() {
		df := cocoa.New("NSDateFormatter")
		if df == 0 {
			return
		}
		cocoa.Send(df, "setLocale:", cocoa.Send(cocoa.Class("NSLocale"), "autoupdatingCurrentLocale"))
		cocoa.Send(df, "setDateStyle:", uint64(0)) // NSDateFormatterNoStyle
		cocoa.Send(df, "setTimeStyle:", uint64(1)) // NSDateFormatterShortStyle
		f = cocoa.GoString(cocoa.Send(df, "dateFormat"))
		cocoa.Release(df)
	})
	mxClock.at, mxClock.style = now, clockStyleICU(f)
	return mxClock.style
}

// mxDateNow is the user's date style (System Settings → General → Language & Region: the region's order and names,
// NSDateFormatter's for the template "EEEdMMM") and its widest date in the clock's font, points; dateW 0 = the date
// is off (island.showDate).
func mxDateNow(now time.Time) (s dateStyle, dateW int32) {
	if !mxw.prefs.ShowDate {
		return dateStyle{}, 0
	}
	if !mxClock.dateAt.IsZero() && now.Sub(mxClock.dateAt) < time.Minute && now.After(mxClock.dateAt) {
		return mxClock.date, mxClock.dateW
	}
	f := ""
	cocoa.Pool(func() {
		loc := cocoa.Send(cocoa.Class("NSLocale"), "autoupdatingCurrentLocale")
		f = cocoa.GoString(cocoa.Send(cocoa.Class("NSDateFormatter"), "dateFormatFromTemplate:options:locale:",
			cocoa.String("EEEdMMM"), uint64(0), loc))
		df := cocoa.New("NSDateFormatter")
		if df == 0 {
			return
		}
		cocoa.Send(df, "setLocale:", loc)
		for i, n := range cocoa.Items(cocoa.Send(df, "shortWeekdaySymbols")) { // Sunday first
			if i < len(s.days) {
				s.days[i] = cocoa.GoString(n)
			}
		}
		for i, n := range cocoa.Items(cocoa.Send(df, "shortMonthSymbols")) {
			if i < len(s.months) {
				s.months[i] = cocoa.GoString(n)
			}
		}
		cocoa.Release(df)
	})
	s.parts = dateParts(f, true)
	s = dateNamesOr(s)
	widest := dateWidest(s, mxClockTextWidth)
	mxClock.dateAt, mxClock.date, mxClock.dateW = now, s, mxClockTextWidth(widest)
	return s, mxClock.dateW
}

// mxClockTextWidth is how wide text is in the clock's font (mxWingsText-point semibold, digits all one width;
// points, rounded up).
func mxClockTextWidth(text string) int32 {
	font := cocoa.Send(cocoa.Class("NSFont"), "monospacedDigitSystemFontOfSize:weight:", float64(mxWingsText), mxSemibold)
	attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObject:forKey:", font,
		mxAttr("NSFontAttributeName", "NSFont"))
	return int32(math.Ceil(cocoa.Get[cocoa.Size](cocoa.String(text), "sizeWithAttributes:", attrs).W))
}

// mxClockText is what the label in the time's place shows at now: the time, with the date before it on the pill.
func mxClockText(now time.Time, pill bool) string {
	c := mxClockStyleNow(now)
	if s, w := mxDateNow(now); w > 0 && pill {
		return islandDateTime(now, c, s)
	}
	return islandClock(now, c)
}

// mxClockShows: d's resting shape shows the time (the setting is on, and neither a call nor a full-screen app is
// there).
func mxClockShows(d *mxDisp) bool {
	return !d.tuck.Pill && mxw.prefs.On && mxw.prefs.ShowTime && !d.callOn && !d.quiet && !islandPlain()
}

// mxRestShape is d's resting shape: the clock's while it shows there, else behind the notch (swelling while the
// pointer rests there) or the invisible pill.
func mxRestShape(d *mxDisp) iRect {
	if mxClockShows(d) {
		now := time.Now()
		_, dw := mxDateNow(now)
		return mxClockRect(d.tuck, mxClockStyleNow(now), dw)
	}
	return d.tuck.rest(d.zone.resting())
}

// mxClockSig is what d's clock is built from ("" = no clock there): its style and shape.
func mxClockSig(d *mxDisp) string {
	if !mxClockShows(d) {
		return ""
	}
	now := time.Now()
	c := mxClockStyleNow(now)
	ds, dw := mxDateNow(now)
	return fmt.Sprintf("%+v %v %v %v %d", c, mxClockRect(d.tuck, c, dw), d.tuck.Pill, ds.parts, dw)
}

// mxClockStale: d's resting content isn't what it should show now (the clock came, went or changed style, or other
// content replaced it).
func mxClockStale(d *mxDisp) bool {
	b := mxClock.built[d]
	want := mxClockSig(d)
	if b.sig != want {
		return true
	}
	if want == "" {
		return false
	}
	i := d.p.boxes.current()
	return i < 0 || d.p.boxes[i].view != b.box
}

// mxClockFill puts the time in box, d's new resting content (from mxRestBuild), when the clock shows there, and
// remembers what it was built with.
func mxClockFill(d *mxDisp, box ID) {
	if mxClock.built == nil {
		mxClock.built = map[*mxDisp]mxClockBuilt{}
	}
	if old := mxClock.built[d]; old.label != 0 {
		cocoa.Release(old.label)
	}
	if old := mxClock.built[d]; old.date != 0 {
		cocoa.Release(old.date)
	}
	b := mxClockBuilt{sig: mxClockSig(d), box: box}
	if b.sig != "" {
		now := time.Now()
		c := mxClockStyleNow(now)
		ds, dw := mxDateNow(now)
		r := mxClockRect(d.tuck, c, dw)
		x, w, centred := mxClockLabel(d.tuck, r.w())
		align := int64(1) // right (NSTextAlignment on macOS: 1 right, 2 centre)
		if centred {
			align = 2
		}
		b.label = cocoa.Retain(mxLabel(box, mxFr(x, (r.h()-16)/2, w, 16), mxClockText(now, d.tuck.Pill), mxWingsText,
			mxSemibold, cocoa.RGB(0xF5, 0xF5, 0xF7), true, align))
		if dw > 0 && !d.tuck.Pill { // the date in the left wing
			x, w := mxDateLabel(d.tuck, r.w())
			b.date = cocoa.Retain(mxLabel(box, mxFr(x, (r.h()-16)/2, w, 16), islandDate(now, ds), mxWingsText, mxSemibold,
				cocoa.RGB(0xF5, 0xF5, 0xF7), true, 0))
		}
	}
	mxClock.built[d] = b
}

// mxClockTick shows the time (and the date, which changes at midnight) at now in every clock built (a label
// replaced since keeps its own copy, unseen).
func mxClockTick(now time.Time) {
	for d, b := range mxClock.built {
		if b.label != 0 {
			cocoa.Send(b.label, "setStringValue:", cocoa.String(mxClockText(now, d.tuck.Pill)))
		}
		if b.date != 0 {
			s, _ := mxDateNow(now)
			cocoa.Send(b.date, "setStringValue:", cocoa.String(islandDate(now, s)))
		}
	}
}

// mxClockNext is when the clock next changes (0 = no clock shows).
func mxClockNext(now time.Time) time.Duration {
	for d, b := range mxClock.built {
		if b.label != 0 && mxClockShows(d) {
			return clockNextTick(now)
		}
	}
	return 0
}
