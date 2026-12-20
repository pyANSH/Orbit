// SPDX-License-Identifier: GPL-3.0-or-later

package voice

import (
	"strings"
	"unicode"
)

// The languages voice reads (config voice.language, PROTOCOL 49.15). English is the default and the only language of
// the light model, of Parakeet 0.6B and of distil-large-v3.5; the two multilingual Whispers (Model.Hindi) can also read
// Hindi, and Hindi mixed with English.
const (
	LangEnglish      = "en"
	LangHindiEnglish = "hi-en"
)

// whisperLanguage is the Whisper stream options for a reading (sherpa-onnx 2.0.3's per-stream "language" and
// "language_candidates"): none for English (the language it was loaded with, en); for Hindi and English, an empty
// language (detect it) among en and hi only, so a short clip never comes out in a third language (Whisper can take
// Hindi speech for Urdu, which sounds alike and is written in another script).
//
// Other languages are Whisper's codes with commas ("de", "en,de,fr"): one is the language every clip is read in, more
// are the candidates.
func whisperLanguage(lang string) [][2]string {
	switch {
	case lang == "" || lang == LangEnglish:
		return nil
	case lang == LangHindiEnglish:
		lang = "en,hi"
	case !strings.Contains(lang, ","):
		return [][2]string{{"language", lang}}
	}
	return [][2]string{{"language", ""}, {"language_candidates", lang}}
}

// Devanagari reports whether s has any letter in Devanagari, the script Hindi is written in.
func Devanagari(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Devanagari, r) }) >= 0
}

// WordAt is a word of a reading and where it starts in the clip (in samples).
type WordAt struct {
	Text string
	At   int
}

// WordReader is a Transcriber that also says where each word starts (the light model: Engine.TranscribeWords).
type WordReader interface {
	TranscribeWords(samples []float32) (string, []WordAt, error)
}

// HasWords reports whether a reading has words: in Latin letters or digits (Words), or in the letters of another
// script (Hindi's and the other languages Whisper reads).
func HasWords(text string) bool {
	return len(Words(text)) > 0 || strings.IndexFunc(text, unicode.IsLetter) >= 0
}
