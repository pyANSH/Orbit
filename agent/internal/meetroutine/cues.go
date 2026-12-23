// SPDX-License-Identifier: GPL-3.0-or-later

package meetroutine

import (
	"regexp"
	"strings"
)

// Issue cues of a test session (PROTOCOL 66.2): words that, said while testing an app, mean "something is wrong
// here, note it". English only; a finished transcript line with one of them marks an issue (the server keeps the
// screenshots of that moment). The whole list is here and nowhere else.
var Cues = []string{
	"issue", "bug", "problem", "broken",
	"doesn't work", "does not work", "isn't working", "is not working", "not working",
	"wrong", "error", "crash", "should be", "should have", "expected", "missing", "weird", "ugly",
	"fix this", "mark this", "note this", "screenshot",
}

// cueRe matches any cue as whole words (plurals and -ed / -es forms too: "bugs", "crashed", "issues", "errors").
var cueRe = func() *regexp.Regexp {
	parts := make([]string, 0, len(Cues))
	for _, c := range Cues {
		p := regexp.QuoteMeta(c)
		p = strings.ReplaceAll(p, "'", `['’]`) // the speech model may write a curly apostrophe
		p = strings.ReplaceAll(p, " ", `\s+`)
		parts = append(parts, p)
	}
	return regexp.MustCompile(`(?i)\b(?:` + strings.Join(parts, "|") + `)(?:s|es|ed|ing)?\b`)
}()

// Cue reports whether a line someone said while testing marks an issue, and the cue it has.
func Cue(line string) (string, bool) {
	m := cueRe.FindString(line)
	if m == "" {
		return "", false
	}
	return strings.ToLower(strings.Join(strings.Fields(m), " ")), true
}
