// SPDX-License-Identifier: GPL-3.0-or-later

package music

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

func TestFFTFindsSine(t *testing.T) {
	const n = 1024
	x := make([]complex128, n)
	for i := range x {
		x[i] = complex(math.Sin(2*math.Pi*37*float64(i)/n), 0)
	}
	fft(x)
	best := 0
	for k := 1; k < n/2; k++ {
		if cmplx.Abs(x[k]) > cmplx.Abs(x[best]) {
			best = k
		}
	}
	if best != 37 {
		t.Fatalf("peak at bin %d, want 37", best)
	}
	if got := cmplx.Abs(x[37]); math.Abs(got-n/2) > 1e-6 {
		t.Fatalf("|X[37]| = %v, want %v", got, n/2)
	}
}

func TestBandEdges(t *testing.T) {
	e := bandEdges(NumBands, 40, 16000, Rate, frameSize)
	if len(e) != NumBands+1 {
		t.Fatalf("%d edges", len(e))
	}
	for i := 1; i < len(e); i++ {
		if e[i] <= e[i-1] {
			t.Fatalf("edges not increasing: %v", e)
		}
	}
	if e[len(e)-1] > frameSize/2 {
		t.Fatalf("last edge %d past Nyquist", e[len(e)-1])
	}
}

// feed runs seconds of gen(t) through a fresh analyzer and returns it with its frames.
func feed(seconds float64, gen func(t float64) float64) (*Analyzer, []Frame) {
	a := NewAnalyzer()
	var frames []Frame
	n := int(seconds * Rate)
	buf := make([]float32, 0, 480)
	for i := 0; i < n; i++ {
		buf = append(buf, float32(gen(float64(i)/Rate)))
		if len(buf) == cap(buf) {
			a.Push(buf, func(f Frame) { frames = append(frames, f) })
			buf = buf[:0]
		}
	}
	return a, frames
}

func TestFramesAt30fps(t *testing.T) {
	_, frames := feed(2, func(t float64) float64 { return 0.3 * math.Sin(2*math.Pi*440*t) })
	// the first frame needs a full window (2048 samples)
	if len(frames) < 2*FPS-2 || len(frames) > 2*FPS {
		t.Fatalf("%d frames in 2 s", len(frames))
	}
}

func TestBandOfSine(t *testing.T) {
	_, frames := feed(1, func(t float64) float64 { return 0.5 * math.Sin(2*math.Pi*1000*t) })
	f := frames[len(frames)-1]
	edges := bandEdges(NumBands, 40, 16000, Rate, frameSize)
	want := -1
	bin := int(math.Round(1000 / (float64(Rate) / frameSize)))
	for i := 0; i < NumBands; i++ {
		if bin >= edges[i] && bin < edges[i+1] {
			want = i
		}
	}
	best := 0
	for i, v := range f.Bands {
		if v > f.Bands[best] {
			best = i
		}
	}
	if best != want || f.Bands[best] < 200 {
		t.Fatalf("bands %v: loudest %d (%d), want band %d", f.Bands, best, f.Bands[best], want)
	}
	if f.Bands[0] > 60 || f.Bands[NumBands-1] > 60 {
		t.Fatalf("far bands lit: %v", f.Bands)
	}
}

func TestSilenceIsDark(t *testing.T) {
	a, frames := feed(2, func(float64) float64 { return 0 })
	for _, f := range frames {
		if f.Beat || f.Level > 0 {
			t.Fatalf("silent frame %+v", f)
		}
		for _, b := range f.Bands {
			if b != 0 {
				t.Fatalf("silent bands %v", f.Bands)
			}
		}
	}
	if s := a.Features().Seconds; s != 0 {
		t.Fatalf("heard %v s of silence", s)
	}
}

// track is synthetic music: a kick on every beat at bpm (freq kickHz), noise hats between beats, and a pad.
type track struct {
	bpm, kick, kickHz, hat, pad, padHz float64
}

func (k track) gen() func(float64) float64 {
	rng := rand.New(rand.NewSource(1))
	return func(t float64) float64 {
		v := k.pad * math.Sin(2*math.Pi*k.padHz*t) * (0.8 + 0.2*math.Sin(2*math.Pi*0.3*t))
		if k.bpm > 0 {
			beat := 60 / k.bpm
			ph := math.Mod(t, beat)
			v += k.kick * math.Exp(-ph*25) * math.Sin(2*math.Pi*k.kickHz*ph)
			hp := math.Mod(t+beat/2, beat)
			v += k.hat * math.Exp(-hp*60) * (rng.Float64()*2 - 1)
		}
		return v
	}
}

func TestTempo(t *testing.T) {
	for _, bpm := range []float64{90, 120, 128, 140} {
		a, _ := feed(8, track{bpm: bpm, kick: 0.7, kickHz: 60, hat: 0.2}.gen())
		f := a.Features()
		if math.Abs(f.Tempo-bpm) > 4 {
			t.Errorf("%v BPM: estimated %v (strength %.2f)", bpm, f.Tempo, f.BeatStrength)
		}
		if f.BeatStrength < 0.3 {
			t.Errorf("%v BPM: strength %.2f", bpm, f.BeatStrength)
		}
		if f.Onsets < bpm/60*0.7 {
			t.Errorf("%v BPM: %.2f onsets/s", bpm, f.Onsets)
		}
	}
}

func TestNoTempoInPad(t *testing.T) {
	a, _ := feed(8, track{pad: 0.2, padHz: 220}.gen())
	if f := a.Features(); f.Tempo != 0 {
		t.Fatalf("a pad has tempo %v (strength %.2f)", f.Tempo, f.BeatStrength)
	}
}

func TestBeatsMarked(t *testing.T) {
	_, frames := feed(6, track{bpm: 120, kick: 0.7, kickHz: 60}.gen())
	beats := 0
	for _, f := range frames {
		if f.Beat {
			beats++
		}
	}
	if beats < 9 || beats > 13 { // 12 beats in 6 s, the first half second skipped
		t.Fatalf("%d beats in 6 s at 120 BPM", beats)
	}
}
