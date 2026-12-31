// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"fmt"
	"sort"
	"sync/atomic"
	"time"
)

// The budgets every style is measured against.
const (
	MaxIdleCPU     = 0.5  // % of one core, at rest
	MaxAnimCPU     = 10.0 // % of one core, while animating
	MaxPrivateMB   = 80.0 // of private memory
	MaxFrameP95    = 16700 * time.Microsecond
	MaxKeyDecision = time.Millisecond       // 99th percentile of the keyboard hook's decision
	MaxFirstFrame  = 50 * time.Millisecond  // from the input to the first frame that shows it, 95th percentile and the very first time
	MaxRest        = 450 * time.Millisecond // from the input until the panel stands still, 95th percentile
	MaxMissed      = 25.0                   // % of the display's frames left out while something moves
	MaxCloseMissed = 2.0                    // the same of closing panels, on a PC that isn't slowed down (cmd/orbit-shell's installed test, TestPace)
	MaxGap         = 25 * time.Millisecond  // between two frames of a movement (on a display under 100 Hz two and a half of its frames)
)

// Report is how the shell is doing. The measured fields are zero until something measured them
// (render.Shell.Measure); the rest is always current.
type Report struct {
	Style  Style
	Glass  string // "glass", "light" (no blur, this PC is slow), "plain" (no colour effect), "opaque" (transparency is off)
	Device string // what rasterises: "hardware" or "software"
	Hotkey string // "" works, else why it doesn't
	Keys   string // "" off or works, else why the key takeover doesn't
	Tray   string // "" fine, else why the Windows taskbar can't be hidden, or ErrNotBack's text: it didn't come back (also after Close)
	Hidden bool
	Error  string // why the shell closed by itself

	PrivateBytes uint64

	IdleFor  time.Duration // how long IdleCPU was measured
	IdleCPU  float64       // % of one core
	AnimFor  time.Duration
	AnimCPU  float64
	Frames   int // measured while animating; 0 with AnimFor set: the display was off, nothing to measure
	FrameP50 time.Duration
	FrameP95 time.Duration
	Missed   float64 // % of the display's frames that were left out meanwhile

	KeyCount int // keys the hook decided on
	KeyP99   time.Duration

	Opens     int           // openings that were watched on the screen (cmd/orbit-shell)
	OpenFirst time.Duration // from the input to the first frame that shows it: the slowest of the panels' first openings
	OpenP95   time.Duration // the same over all openings
	RestP95   time.Duration // from the input until it stands still
}

// Over lists what is over budget in r, one line each; fields nobody measured are skipped.
func Over(r Report) []string {
	var out []string
	add := func(over bool, format string, a ...any) {
		if over {
			out = append(out, fmt.Sprintf(format, a...))
		}
	}
	add(r.IdleFor > 0 && r.IdleCPU > MaxIdleCPU, "idle CPU %.2f %% of a core, at most %.1f %%", r.IdleCPU, MaxIdleCPU)
	add(float64(r.PrivateBytes)/(1<<20) > MaxPrivateMB, "private memory %.1f MB, at most %.0f MB", float64(r.PrivateBytes)/(1<<20), MaxPrivateMB)
	add(r.Frames > 0 && r.FrameP95 > MaxFrameP95, "frame interval %.1f ms at p95, at most %.1f ms", ms(r.FrameP95), ms(MaxFrameP95))
	add(r.Frames > 0 && r.Missed > MaxMissed, "%.0f %% of the frames are missing, at most %.0f %%", r.Missed, MaxMissed)
	add(r.AnimFor > 0 && r.AnimCPU > MaxAnimCPU, "CPU while animating %.1f %% of a core, at most %.0f %%", r.AnimCPU, MaxAnimCPU)
	add(r.KeyCount > 0 && r.KeyP99 > MaxKeyDecision, "keyboard decision %.2f ms at p99, at most %.0f ms", ms(r.KeyP99), ms(MaxKeyDecision))
	add(r.Opens > 0 && r.OpenFirst > MaxFirstFrame, "first opening shows after %.0f ms, at most %.0f ms", ms(r.OpenFirst), ms(MaxFirstFrame))
	add(r.Opens > 0 && r.OpenP95 > MaxFirstFrame, "an opening shows after %.0f ms at p95, at most %.0f ms", ms(r.OpenP95), ms(MaxFirstFrame))
	add(r.Opens > 0 && r.RestP95 > MaxRest, "an opening rests after %.0f ms at p95, at most %.0f ms", ms(r.RestP95), ms(MaxRest))
	return out
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// Percentile is the p-th percentile (0 to 100) of ds, which it sorts; 0 without any.
func Percentile(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	i := int(float64(len(ds))*p/100+0.999999) - 1
	return ds[max(0, min(i, len(ds)-1))]
}

// Timings counts durations in microsecond steps. Add neither locks nor allocates: the keyboard hook calls it.
type Timings struct {
	n    atomic.Uint64
	slot [2048]atomic.Uint32 // the last one: 2 ms and more
}

func (t *Timings) Add(d time.Duration) {
	i := max(0, min(int(d/time.Microsecond), len(t.slot)-1))
	t.slot[i].Add(1)
	t.n.Add(1)
}

// Percentile gives how many were counted and the p-th percentile, rounded up to a microsecond.
func (t *Timings) Percentile(p float64) (n int, d time.Duration) {
	total := t.n.Load()
	if total == 0 {
		return 0, 0
	}
	want := uint64(float64(total)*p/100 + 0.999999)
	var seen uint64
	for i := range t.slot {
		if seen += uint64(t.slot[i].Load()); seen >= want {
			return int(total), time.Duration(i+1) * time.Microsecond
		}
	}
	return int(total), time.Duration(len(t.slot)) * time.Microsecond
}

// MissedOf is how many % of the display's frames are missing in these intervals between frames, when it shows one every so often.
func MissedOf(frames []time.Duration, every time.Duration) float64 {
	if len(frames) == 0 || every <= 0 {
		return 0
	}
	missed := 0
	for _, d := range frames {
		missed += max(0, int((d+every/2)/every)-1)
	}
	return 100 * float64(missed) / float64(missed+len(frames))
}
