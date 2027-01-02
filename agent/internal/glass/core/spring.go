// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"math"
	"time"
)

// Spring is one damped spring in closed form: where the value is and how fast it moves at any time after it set
// off. The compositor runs the same spring on screen; this copy only tells the renderer, without asking, what a
// value and its speed are when it has to turn round half way, and when it has come to rest.
type Spring struct {
	From, To float64
	V0       float64       // speed at the start, units per second
	Period   time.Duration // of one swing without damping: shorter is stiffer
	Damping  float64       // 1 settles without overshoot, less swings past
}

// At gives the value and the speed t after the start.
func (s Spring) At(t time.Duration) (value, velocity float64) {
	if t <= 0 {
		return s.From, s.V0
	}
	if s.Period <= 0 {
		return s.To, 0
	}
	x, w, z := t.Seconds(), 2*math.Pi/s.Period.Seconds(), s.Damping
	a := s.From - s.To
	switch {
	case z < 1:
		wd := w * math.Sqrt(1-z*z)
		b := (s.V0 + z*w*a) / wd
		e, sin, cos := math.Exp(-z*w*x), math.Sin(wd*x), math.Cos(wd*x)
		return s.To + e*(a*cos+b*sin), e * ((b*wd-z*w*a)*cos - (a*wd+z*w*b)*sin)
	default: // more damping than critical isn't used: treat it as critical
		b := s.V0 + w*a
		e := math.Exp(-w * x)
		return s.To + e*(a+b*x), e * (b - w*(a+b*x))
	}
}

// Settle is the time after which the value stays within eps of To.
func (s Spring) Settle(eps float64) time.Duration {
	if s.Period <= 0 || eps <= 0 {
		return 0
	}
	w := 2 * math.Pi / s.Period.Seconds()
	z := math.Min(s.Damping, 1)
	// The swing's envelope is amp*exp(-z*w*t); a critical one also grows with t, which the margin covers.
	amp := math.Abs(s.From - s.To)
	if z < 1 {
		wd := w * math.Sqrt(1-z*z)
		amp = math.Hypot(amp, (math.Abs(s.V0)+z*w*amp)/wd)
	} else {
		amp += math.Abs(s.V0) / w
	}
	if amp <= eps {
		return 0
	}
	t := math.Log(amp/eps) / (z * w)
	if z >= 1 {
		for range 8 { // solve amp*(1+w*t)*exp(-w*t) = eps
			t = math.Log(amp*(1+w*t)/eps) / w
		}
	}
	return time.Duration(t * float64(time.Second))
}

// Stands is the same without Settle's margin: the value is further than eps from To until then, and never again. Settle goes by the swing's
// envelope, which a fast spring is well inside of for most of its last swing.
func (s Spring) Stands(eps float64) time.Duration {
	end := s.Settle(eps)
	if end == 0 {
		return 0
	}
	off := func(t time.Duration) bool {
		v, _ := s.At(t)
		return math.Abs(v-s.To) > eps
	}
	const step = 4 * time.Millisecond // far shorter than a swing
	for end > 0 && !off(end) {
		end -= step
	}
	if end <= 0 {
		if end = 0; !off(0) {
			return 0
		}
	}
	in := end + step
	for in-end > 50*time.Microsecond {
		if mid := (end + in) / 2; off(mid) {
			end = mid
		} else {
			in = mid
		}
	}
	return in
}

// Turn sends the spring somewhere else t after its start: the new one sets off with the place and the speed the
// old one had.
func (s Spring) Turn(t time.Duration, to float64) Spring {
	v, vel := s.At(t)
	return Spring{From: v, To: to, V0: vel, Period: s.Period, Damping: s.Damping}
}
