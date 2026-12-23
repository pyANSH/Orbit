// SPDX-License-Identifier: GPL-3.0-or-later

package music

import (
	"math"
	"sort"
)

// The analyzer: 48 kHz mono in, a Frame every 1600 samples (30 a second) out, over a 2048-sample Hann window. Each
// frame has NumBands log-spaced bands from 40 Hz to 16 kHz scaled for drawing (an automatic gain that follows the
// loudest band, so quiet music still moves), the loudness, and the beat (spectral flux over an adaptive threshold).
// The last 8 s of flux, loudness, brightness and bass are kept as numbers (never the audio) for Features.

const (
	Rate       = 48000 // the analyzer's input rate (what audio.StartLoopback delivers)
	FPS        = 30    // frames a second
	NumBands   = 16    // spectrum bands in a frame
	frameSize  = 2048
	hop        = Rate / FPS
	history    = 8 * FPS // frames of features kept
	silentDB   = -70.0   // below this RMS the music counts as silent
	minBeatGap = 9       // frames between beats at most 200 BPM
)

// Frame is one step of the visualizer.
type Frame struct {
	Bands [NumBands]uint8 // 0..255, low to high
	Level float64         // loudness 0..1 (RMS on a -60..0 dBFS scale)
	Beat  bool            // a beat starts in this frame
	Pulse float64         // 1 on a beat, decaying to 0 (what the art bounces with)
}

// Features describes the last few seconds of music.
type Features struct {
	Seconds      float64 `json:"seconds"`      // music heard (not silence) in the window, up to 8
	Tempo        float64 `json:"tempo"`        // beats per minute, 0 when there's no steady beat
	BeatStrength float64 `json:"beatStrength"` // 0..1: how periodic the onsets are
	Energy       float64 `json:"energy"`       // 0..1: mean loudness
	Dynamics     float64 `json:"dynamics"`     // 0..1: how much the loudness moves
	Brightness   float64 `json:"brightness"`   // 0..1: spectral centroid, 0 Hz..6 kHz
	Bass         float64 `json:"bass"`         // 0..1: share of energy below 150 Hz
	Onsets       float64 `json:"onsets"`       // onsets a second
}

// Analyzer is not safe for concurrent use.
type Analyzer struct {
	spec     *spectrum
	edges    []int
	buf      []float32 // samples not yet a full window
	since    int       // samples since the last frame
	levels   [NumBands]float64
	shown    [NumBands]float64
	ref      float64 // the gain's reference (dBFS of the loudest band lately)
	prevLog  []float64
	flux     ring
	level    ring
	bright   ring
	bass     ring
	beat     ring // 1 where a beat was
	lastBeat int
	frames   int
	pulse    float64
	// stereo PCM16 → mono
	scratch []float32
}

// NewAnalyzer is a fresh analyzer.
func NewAnalyzer() *Analyzer {
	a := &Analyzer{spec: newSpectrum(frameSize), edges: bandEdges(NumBands, 40, 16000, Rate, frameSize), ref: -30,
		prevLog: make([]float64, frameSize/2), lastBeat: -minBeatGap}
	for _, r := range []*ring{&a.flux, &a.level, &a.bright, &a.bass, &a.beat} {
		r.v = make([]float64, history)
	}
	return a
}

// Reset forgets everything heard (a new track, or the music stopped).
func (a *Analyzer) Reset() { *a = *NewAnalyzer() }

// PushPCM16 feeds 48 kHz stereo PCM16LE (audio.StartLoopback's packets); emit gets each frame due.
func (a *Analyzer) PushPCM16(pcm []byte, emit func(Frame)) {
	a.scratch = a.scratch[:0]
	for i := 0; i+3 < len(pcm); i += 4 {
		l := int16(uint16(pcm[i]) | uint16(pcm[i+1])<<8)
		r := int16(uint16(pcm[i+2]) | uint16(pcm[i+3])<<8)
		a.scratch = append(a.scratch, (float32(l)+float32(r))/65536)
	}
	a.Push(a.scratch, emit)
}

// Push feeds 48 kHz mono samples (-1..1); emit gets each frame due.
func (a *Analyzer) Push(samples []float32, emit func(Frame)) {
	for len(samples) > 0 {
		n := min(len(samples), hop-a.since)
		a.buf = append(a.buf, samples[:n]...)
		if len(a.buf) > frameSize {
			a.buf = append(a.buf[:0], a.buf[len(a.buf)-frameSize:]...)
		}
		samples = samples[n:]
		if a.since += n; a.since == hop {
			a.since = 0
			if len(a.buf) == frameSize {
				f := a.step(a.buf)
				if emit != nil {
					emit(f)
				}
			}
		}
	}
}

// step analyses one window.
func (a *Analyzer) step(win []float32) Frame {
	a.frames++
	var sum float64
	for _, v := range win {
		sum += float64(v) * float64(v)
	}
	rmsDB := 10 * math.Log10(sum/float64(len(win))+1e-12)
	level := clamp01((rmsDB + 60) / 60)
	mag := a.spec.of(win)

	// flux, centroid, bass share
	var flux, total, weighted, low float64
	binHz := float64(Rate) / frameSize
	for i, m := range mag {
		lg := math.Log1p(100 * m)
		if d := lg - a.prevLog[i]; d > 0 && float64(i)*binHz < 8000 {
			flux += d
		}
		a.prevLog[i] = lg
		p := m * m
		total += p
		weighted += p * float64(i) * binHz
		if float64(i)*binHz < 150 {
			low += p
		}
	}
	silent := rmsDB < silentDB
	centroid, bassShare := 0.0, 0.0
	if total > 0 && !silent {
		centroid = clamp01(weighted / total / 6000)
		bassShare = clamp01(low / total)
	}

	// beat: flux above mean + 1.5 sd of the last second
	mean, sd := a.flux.stats(FPS)
	beat := !silent && a.frames > FPS/2 && flux > mean+1.5*sd && flux > 0.5 && a.frames-a.lastBeat >= minBeatGap
	if beat {
		a.lastBeat = a.frames
		a.pulse = 1
	} else {
		a.pulse *= 0.82
	}
	if silent {
		flux = 0
	}
	a.flux.push(flux)
	a.level.push(map[bool]float64{true: -1, false: level}[silent]) // -1 marks silence
	a.bright.push(centroid)
	a.bass.push(bassShare)
	a.beat.push(map[bool]float64{true: 1, false: 0}[beat])

	// bands, with a gain that follows the loudest band (falls 6 dB a second, rises at once)
	bandLevels(mag, a.edges, a.levels[:])
	top := -90.0
	for _, l := range a.levels {
		top = max(top, l)
	}
	a.ref = max(a.ref-6.0/FPS, top, -40)
	f := Frame{Level: level, Beat: beat, Pulse: a.pulse}
	for i, l := range a.levels {
		v := 0.0
		if !silent {
			v = clamp01((l - (a.ref - 45)) / 45)
		}
		if v > a.shown[i] {
			a.shown[i] += (v - a.shown[i]) * 0.7
		} else {
			a.shown[i] += (v - a.shown[i]) * 0.2
		}
		f.Bands[i] = uint8(math.Round(a.shown[i] * 255))
	}
	return f
}

// Features is what the last 8 s sounded like.
func (a *Analyzer) Features() Features {
	n := a.level.n
	var heard, lsum int
	var levels []float64
	var bright, bass float64
	for i := 0; i < n; i++ {
		l := a.level.at(i)
		if l < 0 {
			continue
		}
		heard++
		lsum++
		levels = append(levels, l)
		bright += a.bright.at(i)
		bass += a.bass.at(i)
	}
	f := Features{Seconds: float64(heard) / FPS}
	if heard == 0 {
		return f
	}
	var e float64
	for _, l := range levels {
		e += l
	}
	f.Energy = e / float64(lsum)
	sort.Float64s(levels)
	f.Dynamics = clamp01((levels[len(levels)*9/10] - levels[len(levels)/10]) * 4)
	f.Brightness = bright / float64(heard)
	f.Bass = bass / float64(heard)
	var beats float64
	for i := 0; i < a.beat.n; i++ {
		beats += a.beat.at(i)
	}
	f.Onsets = beats / (float64(a.beat.n) / FPS)
	f.Tempo, f.BeatStrength = a.tempo()
	return f
}

// tempo estimates BPM from the autocorrelation of the flux over lags for 60..180 BPM; strength is the peak's
// correlation against lag 0.
func (a *Analyzer) tempo() (bpm, strength float64) {
	n := a.flux.n
	if n < 4*FPS {
		return 0, 0
	}
	x := make([]float64, n)
	var mean float64
	for i := range x {
		x[i] = a.flux.at(i)
		mean += x[i]
	}
	mean /= float64(n)
	for i := range x {
		x[i] -= mean
	}
	ac := func(lag int) float64 {
		var s float64
		for i := lag; i < n; i++ {
			s += x[i] * x[i-lag]
		}
		return s / float64(n-lag)
	}
	zero := ac(0)
	if zero <= 1e-9 {
		return 0, 0
	}
	lo, hi := FPS*60/180, FPS*60/60 // lag 10..30
	corr := make([]float64, hi+2)
	best := lo
	for lag := lo - 1; lag <= hi+1; lag++ {
		corr[lag] = ac(lag)
	}
	for lag := lo; lag <= hi; lag++ {
		if corr[lag] > corr[best] {
			best = lag
		}
	}
	if corr[best] <= 0 {
		return 0, 0
	}
	// parabolic interpolation around the peak
	l := float64(best)
	if d := corr[best-1] - 2*corr[best] + corr[best+1]; d < 0 {
		l += 0.5 * (corr[best-1] - corr[best+1]) / d
	}
	bpm = 60 * FPS / l
	strength = clamp01(corr[best] / zero)
	// a slow peak whose double is nearly as strong is half the tempo
	if bpm < 80 {
		half := int(math.Round(l / 2))
		if half >= lo && corr[half] > 0.6*corr[best] {
			bpm *= 2
		}
	}
	if strength < 0.12 {
		return 0, strength
	}
	return math.Round(bpm), strength
}

func clamp01(v float64) float64 { return max(0, min(1, v)) }

// ring is a fixed window of the latest values.
type ring struct {
	v    []float64
	next int
	n    int
}

func (r *ring) push(x float64) {
	r.v[r.next] = x
	r.next = (r.next + 1) % len(r.v)
	r.n = min(r.n+1, len(r.v))
}

// at is the i-th oldest value kept.
func (r *ring) at(i int) float64 {
	start := (r.next - r.n + len(r.v)) % len(r.v)
	return r.v[(start+i)%len(r.v)]
}

// stats is the mean and standard deviation of the last k values.
func (r *ring) stats(k int) (mean, sd float64) {
	k = min(k, r.n)
	if k == 0 {
		return 0, 0
	}
	for i := r.n - k; i < r.n; i++ {
		mean += r.at(i)
	}
	mean /= float64(k)
	for i := r.n - k; i < r.n; i++ {
		d := r.at(i) - mean
		sd += d * d
	}
	return mean, math.Sqrt(sd / float64(k))
}
