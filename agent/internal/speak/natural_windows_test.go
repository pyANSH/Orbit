// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package speak

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/voice"
)

// The natural voice on this PC, with the real model (ORBIT_TTS_DIR: its folder; ORBIT_VOICE_RUNTIME: the runtime's
// DLLs), read back through the real speech model (ORBIT_VOICE_DIR: an installed voice folder). Skipped unless set.
// ORBIT_TTS_WAV_OUT: a folder to keep what was made, as WAV files. TestNaturalDevice also needs ORBIT_NATURAL_PLAY=1:
// it plays a few seconds on the default device.

func naturalPaths(t *testing.T) voice.Paths {
	tts, rt, dir := os.Getenv("ORBIT_TTS_DIR"), os.Getenv("ORBIT_VOICE_RUNTIME"), os.Getenv("ORBIT_VOICE_DIR")
	if tts == "" || rt == "" || dir == "" {
		t.Skip("ORBIT_TTS_DIR / ORBIT_VOICE_RUNTIME / ORBIT_VOICE_DIR not set")
	}
	p := voice.PathsIn(dir)
	p.Runtime, p.Natural = rt, tts
	return p
}

var loaded struct {
	once sync.Once
	tts  *voice.TTS
	asr  *voice.Engine
	err  error
	took time.Duration
}

// loadNatural loads both models once (they share the runtime).
func loadNatural(t *testing.T) (*voice.TTS, *voice.Engine) {
	p := naturalPaths(t)
	loaded.once.Do(func() {
		t0 := time.Now()
		if loaded.tts, loaded.err = voice.LoadTTS(p); loaded.err != nil {
			return
		}
		loaded.took = time.Since(t0)
		loaded.asr, loaded.err = voice.Load(p)
	})
	if loaded.err != nil {
		t.Fatal(loaded.err)
	}
	t.Logf("natural voice loaded in %v, %d Hz", loaded.took.Round(time.Millisecond), loaded.tts.SampleRate())
	return loaded.tts, loaded.asr
}

// to16k resamples to 16 kHz for the speech model (a 3-tap average against aliasing, then linear interpolation).
func to16k(in []float32, rate int) []float32 {
	sm := make([]float32, len(in))
	for i := range in {
		a, c := in[max(i-1, 0)], in[min(i+1, len(in)-1)]
		sm[i] = (a + 2*in[i] + c) / 4
	}
	step := float64(rate) / voice.Rate
	out := make([]float32, int(float64(len(in))/step))
	for i := range out {
		x := float64(i) * step
		j := int(x)
		f := float32(x - float64(j))
		out[i] = sm[j]*(1-f) + sm[min(j+1, len(sm)-1)]*f
	}
	return out
}

func rms(s []float32) float64 {
	var sum float64
	for _, v := range s {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(max(len(s), 1)))
}

func keepWAV(t *testing.T, name string, s []float32, rate int) {
	dir := os.Getenv("ORBIT_TTS_WAV_OUT")
	if dir == "" {
		return
	}
	b := make([]byte, 44+2*len(s))
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*len(s)))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*len(s)))
	for i, v := range s {
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(int16(max(-1, min(1, v))*math.MaxInt16)))
	}
	if err := os.WriteFile(filepath.Join(dir, name+".wav"), b, 0o644); err != nil {
		t.Error(err)
	}
}

// heard is how many of want's words the reading has, in order (0..1). The speech model writes numbers as words:
// want's numbers under 1000 are spelled out, larger ones (years: "eighteen thirty three") aren't counted.
func heard(want, got string) float64 {
	var w []string
	for _, x := range voice.Words(want) {
		if n, err := strconv.Atoi(x); err == nil {
			if n < 1000 {
				w = append(w, strings.Fields(numberWords(n))...)
			}
			continue
		}
		w = append(w, x)
	}
	g := voice.Words(strings.ReplaceAll(got, "-", " "))
	n, j := 0, 0
	for _, x := range w {
		if k := slices.Index(g[j:], x); k >= 0 {
			n++
			j += k + 1
		}
	}
	return float64(n) / float64(max(len(w), 1))
}

func numberWords(n int) string {
	ones := strings.Fields("zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen")
	tens := strings.Fields("_ _ twenty thirty forty fifty sixty seventy eighty ninety")
	switch {
	case n < 20:
		return ones[n]
	case n < 100 && n%10 == 0:
		return tens[n/10]
	case n < 100:
		return tens[n/10] + " " + ones[n%10]
	case n%100 == 0:
		return ones[n/100] + " hundred"
	}
	return ones[n/100] + " hundred " + numberWords(n%100)
}

// Sentences are made at a plausible length, not silent, and read back as said; the text rules make versions and money
// come out right. The rules' sentences are made both raw and spelled out, to see what the rules fix.
func TestNaturalReadBack(t *testing.T) {
	tts, asr := loadNatural(t)
	for i, c := range []struct {
		text string
		min  float64 // of the words read back
	}{
		{"The weather in Paris is sunny today, with a light breeze in the afternoon.", 0.8},
		{"Ada Lovelace met Charles Babbage in London in 1833, at about 7:30 in the evening.", 0.6},
		{"Sales went up by 25 percent, and Microsoft said so on Tuesday.", 0.7},
		{"Orbithread 4.9.2 is out, and the update costs $12.50.", 0.8},
		{"Update to v2.0.3 first; the plan is €8.99 a month, or £3.", 0.8},
		{"The build took 3.5 seconds, e.g. 2x faster than at 21°C.", 0.8},
		{"Go vs. Rust, i.e. a choice; C++ is older.", 0.7},
	} {
		spoken := Spoken(c.text)
		t0 := time.Now()
		s, err := tts.Generate(spoken, 0, 1)
		took := time.Since(t0)
		if err != nil {
			t.Fatal(err)
		}
		secs := float64(len(s)) / float64(tts.SampleRate())
		words := len(voice.Words(spoken))
		if r := rms(s); r < 0.01 || secs < 0.15*float64(words) || secs > 0.8*float64(words)+1 {
			t.Errorf("%q: %.2f s for %d words, rms %.3f", spoken, secs, words, r)
		}
		keepWAV(t, "readback-"+string(rune('a'+i)), s, tts.SampleRate())
		got, err := asr.Transcribe(to16k(s, tts.SampleRate()))
		if err != nil {
			t.Fatal(err)
		}
		score := heard(spoken, got)
		t.Logf("%.1f s made in %v (%.2f of real time)\n  said:  %q\n  heard: %q (%.0f%%)", secs, took.Round(time.Millisecond),
			took.Seconds()/secs, spoken, got, 100*score)
		if score < c.min {
			t.Errorf("read back %.0f%% of %q", 100*score, spoken)
		}
		if spoken != c.text { // as written: what the rule is for
			raw, _ := tts.Generate(c.text, 0, 1)
			got, _ := asr.Transcribe(to16k(raw, tts.SampleRate()))
			t.Logf("  without the rules: %q → %q", c.text, got)
		}
	}
	// the speed: -5 and +5 steps against normal
	base, _ := tts.Generate("This sentence is read at three speeds.", 0, 1)
	for _, r := range []int{MinRate, MaxRate} {
		s, _ := tts.Generate("This sentence is read at three speeds.", 0, NaturalSpeed(r))
		ratio := float64(len(s)) / float64(len(base))
		t.Logf("rate %+d (speed %.2f): %.2f of the normal length", r, NaturalSpeed(r), ratio)
		if r < 0 && ratio < 1.1 || r > 0 && ratio > 0.9 {
			t.Errorf("rate %d: %.2f of the normal length", r, ratio)
		}
	}
}

// pitch is the median fundamental of the voiced 40 ms frames of s (autocorrelation, 70–400 Hz).
func pitch(s []float32, rate int) float64 {
	frame, lo, hi := rate*40/1000, rate/400, rate/70
	var f0 []float64
	for i := 0; i+frame+hi < len(s); i += frame / 2 {
		x := s[i : i+frame+hi]
		if rms(x[:frame]) < 0.02 {
			continue
		}
		var e0 float64
		for k := 0; k < frame; k++ {
			e0 += float64(x[k]) * float64(x[k])
		}
		best, lag := 0.0, 0
		for l := lo; l <= hi; l++ {
			var c, e1 float64
			for k := 0; k < frame; k++ {
				c += float64(x[k]) * float64(x[k+l])
				e1 += float64(x[k+l]) * float64(x[k+l])
			}
			if n := c / math.Sqrt(e0*e1+1e-12); n > best {
				best, lag = n, l
			}
		}
		if best > 0.6 {
			f0 = append(f0, float64(rate)/float64(lag))
		}
	}
	if len(f0) == 0 {
		return 0
	}
	slices.Sort(f0)
	return f0[len(f0)/2]
}

// All ten voices speak, and the first five (F1–F5) are pitched above the last five (M1–M5).
func TestNaturalVoices(t *testing.T) {
	tts, asr := loadNatural(t)
	var female, male []float64
	for sid, v := range NaturalVoices {
		s, err := tts.Generate("Hello, this is one of the natural voices.", sid, 1)
		if err != nil || rms(s) < 0.01 {
			t.Fatalf("%s: %v, rms %.3f", v.ID, err, rms(s))
		}
		keepWAV(t, "voice-"+v.ID, s, tts.SampleRate())
		f := pitch(s, tts.SampleRate())
		got, _ := asr.Transcribe(to16k(s, tts.SampleRate()))
		t.Logf("%s (%s): median pitch %.0f Hz, heard %q", v.ID, v.Name, f, got)
		if strings.HasPrefix(v.ID, "F") {
			female = append(female, f)
		} else {
			male = append(male, f)
		}
	}
	slices.Sort(female)
	slices.Sort(male)
	if female[2] <= male[2] {
		t.Fatalf("female voices %v aren't above male %v", female, male)
	}
}

// recDevice is the real device, with when each sentence was handed over and how far playback was then.
type recDevice struct {
	*waveOut
	mu    sync.Mutex
	plays []recPlay
}

type recPlay struct {
	at      time.Time
	samples int
	pos     int // the device's position when it was handed over
}

func (d *recDevice) Play(pcm []int16) error {
	pos := d.position()
	d.mu.Lock()
	d.plays = append(d.plays, recPlay{time.Now(), len(pcm), pos})
	d.mu.Unlock()
	return d.waveOut.Play(pcm)
}

// On the default device (audible, a few seconds): Say returns at once, Speaking holds through making and playing,
// Done closes once it has been heard, two sentences play back to back, and Stop cuts the sound at once.
func TestNaturalDevice(t *testing.T) {
	if os.Getenv("ORBIT_NATURAL_PLAY") != "1" {
		t.Skip("ORBIT_NATURAL_PLAY=1 not set (plays sound)")
	}
	tts, _ := loadNatural(t)
	var mu sync.Mutex
	var devs []*recDevice
	old := openPlayer
	openPlayer = func(rate int) (player, error) {
		p, err := openDevice(rate)
		if err != nil {
			return nil, err
		}
		d := &recDevice{waveOut: p.(*waveOut)}
		mu.Lock()
		devs = append(devs, d)
		mu.Unlock()
		return d, nil
	}
	defer func() { openPlayer = old }()
	e := NewNatural(nopClose{tts}).(*natural)
	defer e.Close()
	e.SetVoice("F2")

	// two sentences, back to back
	t0 := time.Now()
	e.Say("Two short sentences.")
	e.Say("Back to back.")
	if d := time.Since(t0); d > 5*time.Millisecond {
		t.Errorf("Say took %v", d)
	}
	done := e.Done()
	var speakingGaps int
	for !closed(done) {
		if !e.Speaking() {
			speakingGaps++
		}
		time.Sleep(time.Millisecond)
		if time.Since(t0) > 15*time.Second {
			t.Fatal("never done")
		}
	}
	total := time.Since(t0)
	mu.Lock()
	d := devs[0]
	mu.Unlock()
	d.mu.Lock()
	plays := slices.Clone(d.plays)
	d.mu.Unlock()
	if len(plays) != 2 || speakingGaps > 0 {
		t.Fatalf("%d sentences played, Speaking false %d times before Done", len(plays), speakingGaps)
	}
	rate := float64(tts.SampleRate())
	first, second := float64(plays[0].samples)/rate, float64(plays[1].samples)/rate
	ahead := first - float64(plays[1].pos)/rate // how much of the first was still to play when the second came
	t.Logf("first made in %v, %.2f s; second handed over with %.2f s of the first to go, %.2f s; done after %v",
		plays[0].at.Sub(t0).Round(time.Millisecond), first, ahead, second, total.Round(time.Millisecond))
	if ahead <= 0 {
		t.Error("the second sentence came after the first had finished: a gap")
	}
	if want := plays[0].at.Sub(t0) + time.Duration((first+second)*float64(time.Second)); total < want-50*time.Millisecond {
		t.Errorf("done after %v, before the audio could have played (%v)", total, want)
	}

	// Stop: a longer sentence, cut half a second in
	cur := func() *recDevice {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.out == nil {
			return nil
		}
		return e.out.(*recDevice)
	}
	e.Say("This one is longer, so that it is still playing when it is stopped half a second in.")
	for d = cur(); d == nil || d.position() < int(rate/2); d = cur() {
		time.Sleep(5 * time.Millisecond)
		if !e.Speaking() {
			t.Fatal("finished before it could be stopped")
		}
	}
	before := d.position()
	t1 := time.Now()
	e.Stop()
	took := time.Since(t1)
	after, busy := d.position(), d.Busy() // waveOutReset returned: the position is back to 0, every buffer is done
	time.Sleep(150 * time.Millisecond)
	later := d.position()
	t.Logf("Stop at %.2f s in returned in %v; then position %d, busy %v; 150 ms later position %d", float64(before)/rate,
		took.Round(time.Microsecond), after, busy, later)
	if took > 200*time.Millisecond || after != 0 || later != 0 || busy || e.Speaking() {
		t.Errorf("not cut: took %v, position %d then %d, busy %v, speaking %v", took, after, later, busy, e.Speaking())
	}
}

// nopClose keeps the shared model loaded when an engine closes.
type nopClose struct{ *voice.TTS }

func (nopClose) Close() {}
