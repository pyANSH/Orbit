// SPDX-License-Identifier: GPL-3.0-or-later

package voice

import (
	"errors"
	"reflect"
	"testing"
)

func TestWhisperLanguage(t *testing.T) {
	if o := whisperLanguage(LangEnglish); o != nil {
		t.Errorf("English: %v, want none (the language it was loaded with)", o)
	}
	want := [][2]string{{"language", ""}, {"language_candidates", "en,hi"}}
	if o := whisperLanguage(LangHindiEnglish); !reflect.DeepEqual(o, want) {
		t.Errorf("Hindi and English: %v, want %v", o, want)
	}
	if o := whisperLanguage("de"); !reflect.DeepEqual(o, [][2]string{{"language", "de"}}) {
		t.Errorf("German alone: %v", o)
	}
	if o := whisperLanguage("en,de,fr"); !reflect.DeepEqual(o, [][2]string{{"language", ""}, {"language_candidates", "en,de,fr"}}) {
		t.Errorf("three: %v", o)
	}
	for _, m := range Models {
		if want := m.ID == "whisper-turbo" || m.ID == "whisper-large"; m.Hindi != want {
			t.Errorf("%s: Hindi %v", m.ID, m.Hindi)
		}
	}
}

func TestDevanagari(t *testing.T) {
	for text, want := range map[string][2]bool{ // Devanagari, HasWords
		"":             {false, false},
		"Orbit, pause": {false, true},
		"कल मौसम कैसा रहेगा?":         {true, true},
		"get mail आइकन पर click करें": {true, true},
		"…!": {false, false},
	} {
		if got := [2]bool{Devanagari(text), HasWords(text)}; got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

// fakeWords is the light model with word times (a WordReader): fakeEngine's readings, and for an utterance in words
// its words, each where it starts in the utterance (seconds), placed where the utterance starts in the clip.
type fakeWords struct {
	*fakeEngine
	words map[int][]WordAt
}

func (f *fakeWords) TranscribeWords(samples []float32) (string, []WordAt, error) {
	text, err := f.Transcribe(samples)
	lead, id := -1, 0
	for i, v := range samples {
		if v != 0 {
			if lead < 0 {
				lead = i
			}
			id = int(v*100 + 0.5)
		}
	}
	var out []WordAt
	for _, w := range f.words[id] {
		out = append(out, WordAt{Text: w.Text, At: lead + w.At})
	}
	return text, out, err
}

// fakeQuestion is the chosen model reading a question in Hindi and English: texts[id] (an error when err is set); it
// keeps how much of the utterance each reading had (samples).
type fakeQuestion struct {
	texts map[int]string
	err   error
	got   []int
}

func (f *fakeQuestion) Transcribe(samples []float32) (string, error) {
	n, id := 0, 0
	for _, v := range samples {
		if v != 0 {
			n, id = n+1, int(v*100+0.5)
		}
	}
	f.got = append(f.got, n)
	if f.err != nil {
		return "", f.err
	}
	return f.texts[id], nil
}

func secs(s float64) int { return int(s * Rate) }

// With Question set (Hindi and English), a question after "Orbit, ask Claude" is read by it from the question's first
// word as the light model times it, and its reading (Devanagari) is what's asked, not the light model's; commands stay
// Final's; a follow-up is read whole; when Question has nothing or fails, the light model's question stands.
func TestSessionQuestionHindi(t *testing.T) {
	us := map[int]*utter{
		1: {finals: []string{"Orbit, ask Claude, Kal mausam kaisa rahega"}, secs: 4},
		2: {finals: []string{"Orbit, pause."}, secs: 1},
		3: {finals: []string{"Aur Dilli mein"}, secs: 2},
		4: {finals: []string{"Orbit, ask Claude."}, secs: 3},
		5: {finals: []string{"Orbit, ask Claude, what time is it"}, secs: 3},
	}
	r := newAskRig(us)
	fw := &fakeWords{fakeEngine: r.e, words: map[int][]WordAt{
		1: {{"Orbit,", secs(0)}, {"ask", secs(0.5)}, {"Claude,", secs(0.8)}, {"Kal", secs(1.6)}, {"mausam", secs(2)}, {"kaisa", secs(2.6)}, {"rahega", secs(3.1)}},
		4: {{"Orbit,", secs(0)}, {"ask", secs(0.4)}, {"Claude.", secs(0.7)}},
		5: {{"Orbit,", secs(0)}, {"ask", secs(0.4)}, {"Claude,", secs(0.7)}, {"what", secs(1.5)}, {"time", secs(1.8)}, {"is", secs(2.2)}, {"it", secs(2.5)}},
	}}
	r.s.Engine = fw
	q := &fakeQuestion{texts: map[int]string{1: "कल मौसम कैसा रहेगा?", 3: "और दिल्ली में?", 4: "हाँ, बताओ आज क्या है"}}
	f := &fakeFinal{texts: map[int]string{2: "Orbit, pause.", 1: "ऑर्बिट, आस्क क्लॉड, कल मौसम कैसा रहेगा?"}}
	r.s.Question, r.s.Final = q, f

	r.play(1, 4)
	r.play(0, 2)
	if !reflect.DeepEqual(r.asked, []string{"कल मौसम कैसा रहेगा?"}) {
		t.Fatalf("asked %q", r.asked)
	}
	// from 0.2 s before "Kal" (1.6 s in): 2.6 s of the utterance's 4 s
	if len(q.got) != 1 || q.got[0] < secs(2.55) || q.got[0] > secs(2.65) {
		t.Errorf("Question read %v samples of the utterance, want about %d", q.got, secs(2.6))
	}
	if len(f.reads) != 0 {
		t.Errorf("the question was read by Final too: %v", f.reads)
	}

	r.play(2, 1) // a command: Final's, in English
	r.play(0, 1)
	if got := r.runs(); !reflect.DeepEqual(got, []string{"intent|pause"}) || len(q.got) != 1 {
		t.Fatalf("ran %v; Question read %d times", got, len(q.got))
	}

	r.followUp = true // a follow-up without "Orbit": all of it
	r.play(3, 2)
	r.play(0, 2)
	if r.asked[len(r.asked)-1] != "और दिल्ली में?" || q.got[len(q.got)-1] != secs(2) {
		t.Fatalf("follow-up: asked %q, Question read %d samples", r.asked, q.got[len(q.got)-1])
	}
	r.followUp = false

	// the light model wrote nothing after the prefix, but there was more: Question reads what followed "Claude"
	r.play(4, 3)
	r.play(0, 2)
	if r.asked[len(r.asked)-1] != "हाँ, बताओ आज क्या है" {
		t.Fatalf("after a bare prefix: asked %q", r.asked)
	}
	if n := q.got[len(q.got)-1]; n != secs(3)-secs(0.7)-questionGap {
		t.Errorf("after a bare prefix: Question read %d samples, want %d", n, secs(3)-secs(0.7)-questionGap)
	}

	// Question has no words, then fails: the light model's question stands
	r.play(5, 3)
	r.play(0, 2)
	q.err = errors.New("too slow")
	r.play(5, 3)
	r.play(0, 2)
	if got := r.asked[len(r.asked)-2:]; !reflect.DeepEqual(got, []string{"what time is it", "what time is it"}) {
		t.Fatalf("asked %q", got)
	}
}
