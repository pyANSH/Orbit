// SPDX-License-Identifier: GPL-3.0-or-later

package meetroutine

import (
	"regexp"
	"strings"
)

// Issue cues of a test session (PROTOCOL 66.2): words and phrases that, said while testing an app, mean "something is
// wrong here, note it", in English and in Hindi / Hinglish (romanised and in Devanagari). A finished transcript line
// with one of them marks an issue (the server keeps the screenshots of that moment); after the session the report
// finds the problems said in other words too (meet_report.go). The whole list is here and nowhere else.
var Cues = []string{
	// English
	"issue", "bug", "buggy", "problem", "broken", "broke", "glitch", "glitchy", "crash", "error", "fail", "freeze",
	"frozen", "stuck", "laggy", "flicker",
	"doesn't work", "does not work", "isn't working", "is not working", "not working", "stopped working",
	"doesn't load", "not loading", "isn't right", "is not right", "not right", "doesn't look right",
	"wrong", "should be", "should have", "supposed to", "expected", "missing", "weird", "strange", "ugly", "confusing",
	"why is", "why does", "why doesn't", "why isn't", "why can't",
	"fix this", "mark this", "note this", "screenshot",
	// Hinglish, romanised ("nahi" and "raha" match their other spellings: nahin, nhi, nai; rahi, rahe)
	"galat", "gadbad", "garbar", "gadbadi", "kharab", "dikkat", "dikat", "samasya", "pareshani",
	"kaam nahi kar raha", "kaam nahi karta", "nahi chal raha", "chal nahi raha", "nahi ho raha", "ho nahi raha",
	"theek nahi", "thik nahi", "sahi nahi", "hona chahiye", "hona chahie", "aisa kyun", "kyun ho raha",
	"ye kya hai", "yeh kya hai",
	// Hindi, Devanagari (written without the nukta: the line loses it too before it is matched)
	"गलत", "गडबड", "खराब", "दिक्कत", "समस्या", "परेशानी", "काम नहीं कर रहा", "नहीं चल रहा", "चल नहीं रहा",
	"नहीं हो रहा", "ठीक नहीं", "सही नहीं", "होना चाहिए", "ऐसा क्यों", "क्यों हो रहा", "ये क्या है", "यह क्या है",
}

// cueNot are the words that, just before a cue, say there is no problem ("no issue", "not a bug", "never crashed",
// "I don't see any errors"); cueNotAfter just after it ("koi dikkat nahi", "galat nahi hai"). cueFill are the words
// that may stand between such a word and the cue.
var (
	cueNot = map[string]bool{"no": true, "not": true, "nothing": true, "never": true, "without": true, "none": true,
		"zero": true, "don't": true, "dont": true, "didn't": true, "didnt": true, "doesn't": true, "doesnt": true,
		"isn't": true, "isnt": true, "wasn't": true, "wasnt": true, "aren't": true, "arent": true, "haven't": true,
		"havent": true, "hasn't": true, "hasnt": true, "won't": true, "wont": true, "can't": true, "cant": true}
	cueNotAfter = map[string]bool{"nahi": true, "nahin": true, "nhi": true, "nai": true, "नहीं": true, "नही": true}
	cueFill     = map[string]bool{"a": true, "an": true, "any": true, "the": true, "real": true, "really": true,
		"big": true, "major": true, "more": true, "such": true, "see": true, "seeing": true, "find": true,
		"found": true, "notice": true, "noticed": true, "have": true, "get": true, "getting": true, "koi": true,
		"कोई": true, "is": true, "was": true, "are": true, "seems": true, "looks": true, "went": true}
)

// cueWord is a letter, mark or digit: what a cue may not run into (Go's \b knows ASCII words only, not Devanagari).
const cueWord = `\p{L}\p{M}\p{N}_`

// cueSpellings are the other ways a word of a Hinglish or Hindi cue is written.
var cueSpellings = map[string]string{"nahi": "(?:nahi|nahin|nhi|nai)", "raha": "(?:raha|rahi|rahe)",
	"kyun": "(?:kyun|kyu|kyon)", "नहीं": "(?:नहीं|नही)", "रहा": "(?:रहा|रही|रहे)"}

// cueRe matches any cue as whole words (plurals and -ed / -es / -ing forms too: "bugs", "crashed", "issues").
var cueRe = func() *regexp.Regexp {
	parts := make([]string, 0, len(Cues))
	for _, c := range Cues {
		words := strings.Fields(c)
		for i, w := range words {
			if alt, ok := cueSpellings[w]; ok {
				words[i] = alt
				continue
			}
			words[i] = strings.ReplaceAll(regexp.QuoteMeta(w), "'", `['’]`) // the speech model may write a curly apostrophe
		}
		parts = append(parts, strings.Join(words, `\s+`))
	}
	return regexp.MustCompile(`(?i)(?:^|[^` + cueWord + `])((?:` + strings.Join(parts, "|") + `)(?:s|es|ed|ing)?)(?:$|[^` + cueWord + `])`)
}()

// cueNukta takes the nukta off Devanagari letters (ग़ → ग, ड़ → ड), as one character or two.
var cueNukta = strings.NewReplacer("\u093c", "", "\u0958", "\u0915", "\u0959", "\u0916", "\u095a", "\u0917",
	"\u095b", "\u091c", "\u095c", "\u0921", "\u095d", "\u0922", "\u095e", "\u092b", "\u095f", "\u092f")

// cueWordsRe splits a stretch of a line into words ("don't" one word).
var cueWordsRe = regexp.MustCompile(`[` + cueWord + `'’]+|[.,;:!?।]`)

// cueNegated reports whether the cue at line[from:to] is said not to be a problem.
func cueNegated(line string, from, to int) bool {
	before := cueWordsRe.FindAllString(strings.ToLower(line[:from]), -1)
	for i := len(before) - 1; i >= 0; i-- {
		w := strings.ReplaceAll(before[i], "’", "'")
		if cueNot[w] {
			return true
		}
		if !cueFill[w] {
			break
		}
	}
	after := cueWordsRe.FindAllString(strings.ToLower(line[to:]), 3)
	for _, w := range after {
		if cueNotAfter[w] {
			return true
		}
		if !cueFill[w] && w != "hai" && w != "है" && w != "to" && w != "तो" {
			break
		}
	}
	return false
}

// Cue reports whether a line someone said while testing marks an issue, and the cue it has. A cue said not to be a
// problem ("no issues", "nothing is wrong", "koi dikkat nahi") doesn't count; another one in the line still does.
func Cue(line string) (string, bool) {
	line = cueNukta.Replace(line)
	for pos := 0; pos < len(line); {
		m := cueRe.FindStringSubmatchIndex(line[pos:])
		if m == nil {
			break
		}
		from, to := pos+m[2], pos+m[3]
		if !cueNegated(line, from, to) {
			return strings.ToLower(strings.Join(strings.Fields(line[from:to]), " ")), true
		}
		pos = to
	}
	return "", false
}
