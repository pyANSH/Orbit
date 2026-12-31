// SPDX-License-Identifier: GPL-3.0-or-later

package core

import "time"

// How the shell moves. All of its springs and fades are here, and motion_test.go holds them to the limits below: quick,
// one small bounce when something opens, none when it goes.

// Feel is how a spring moves.
type Feel struct {
	Period  time.Duration // see Spring
	Damping float64
}

// Spring is the spring of this feel from one value to another.
func (f Feel) Spring(from, to float64) Spring {
	return Spring{From: from, To: to, Period: f.Period, Damping: f.Damping}
}

var (
	FeelOpen   = Feel{220 * time.Millisecond, 0.70} // a panel opens, the style comes in from its notch
	FeelClose  = Feel{180 * time.Millisecond, 1}    // and goes
	FeelMove   = Feel{200 * time.Millisecond, 0.72} // small things: a lifted icon, a switch, a row that finds its place
	FeelPress  = Feel{140 * time.Millisecond, 0.70} // under the finger
	FeelScroll = Feel{180 * time.Millisecond, 1}    // a list
)

const (
	FadeOpen  = 110 * time.Millisecond // a panel while it grows
	FadeClose = 130 * time.Millisecond
	FadeIn    = 130 * time.Millisecond // one part of a panel
	FadeOut   = 110 * time.Millisecond
	FadeStill = 120 * time.Millisecond // without movement (Windows' animation effects are off) a fade is all there is
	FadeThumb = 45 * time.Millisecond  // a window's preview, once its panel rests: three steps
)

// FadeHead is the opacity a panel's fade starts with. From 0 the first frame would show nothing, and the answer to the input would
// come a frame later than it can.
const FadeHead = 0.25

// MaxHub is from the pointer's arrival at style D's bead until the hub stands with the pictures of the windows in it.
const MaxHub = 500 * time.Millisecond

// The limits. Settled is within 1 % of the way.
const (
	MaxOpenSettle  = 400 * time.Millisecond
	MaxSmallSettle = 300 * time.Millisecond
	MaxCloseSettle = 250 * time.Millisecond
	MinOvershoot   = 0.03 // of the way, when something opens
	MaxOvershoot   = 0.08
)
