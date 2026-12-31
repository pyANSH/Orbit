// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"sort"
	"strings"
	"unicode"

	"orbit/internal/glass/core"
)

const maxResults = 8

// entry is one app of the Start menu. low and words are made once, so a search only compares.
type entry struct {
	id, name string
	low      []rune
	starts   []int // where words begin in low
}

func newEntry(id, name string) entry {
	e := entry{id: id, name: name}
	prev := ' '
	for _, r := range name {
		l := unicode.ToLower(r)
		word := unicode.IsLetter(r) || unicode.IsDigit(r)
		// A word starts after a space or a sign, and at a capital inside a name (PowerPoint).
		if word && (!(unicode.IsLetter(prev) || unicode.IsDigit(prev)) || unicode.IsUpper(r) && unicode.IsLower(prev)) {
			e.starts = append(e.starts, len(e.low))
		}
		e.low = append(e.low, l)
		prev = r
	}
	return e
}

// score ranks a match, lower is better; ok false: none. The bands: the whole name, its start, a word's start, the
// words' first letters, inside a word, and last the letters in order with gaps.
func (e *entry) score(q []rune) (int, bool) {
	const band = 1000
	if len(q) > len(e.low) {
		return 0, false
	}
	if hasAt(e.low, q, 0) {
		if len(q) == len(e.low) {
			return 0, true
		}
		return band, true
	}
	for i, at := range e.starts {
		if hasAt(e.low, q, at) {
			return 2*band + i, true
		}
	}
	if len(q) >= 2 && len(q) <= len(e.starts) {
		hit := true
		for i, r := range q {
			hit = hit && e.low[e.starts[i]] == r
		}
		if hit {
			return 3 * band, true
		}
	}
	for at := 1; at+len(q) <= len(e.low); at++ {
		if hasAt(e.low, q, at) {
			return 4*band + at, true
		}
	}
	if len(q) < 2 {
		return 0, false
	}
	// Letters in order. It must begin at a word, and not spread over the whole name: else everything matches.
	best := -1
	for _, at := range e.starts {
		if e.low[at] != q[0] {
			continue
		}
		i, gaps := at, 0
		k := 1
		for i++; i < len(e.low) && k < len(q); i++ {
			if e.low[i] == q[k] {
				k++
			} else {
				gaps++
			}
		}
		if k == len(q) && gaps <= 2+2*len(q) && (best < 0 || gaps < best) {
			best = gaps
		}
	}
	return 5*band + best, best >= 0
}

func hasAt(s, q []rune, at int) bool {
	if at+len(q) > len(s) {
		return false
	}
	for i, r := range q {
		if s[at+i] != r {
			return false
		}
	}
	return true
}

// search finds the best apps for q. Among equals the ones on the dock come first, then the shorter name.
func search(index []entry, q string, onDock func(id string) bool) []core.Result {
	want := []rune(strings.ToLower(strings.TrimSpace(q)))
	if len(want) == 0 {
		return nil
	}
	type hit struct {
		e     *entry
		score int
		dock  bool
	}
	var hits []hit
	for i := range index {
		if s, ok := index[i].score(want); ok {
			hits = append(hits, hit{&index[i], s, onDock != nil && onDock(index[i].id)})
		}
	}
	if len(hits) == 0 {
		return nil
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		switch {
		case a.score != b.score:
			return a.score < b.score
		case a.dock != b.dock:
			return a.dock
		case len(a.e.low) != len(b.e.low):
			return len(a.e.low) < len(b.e.low)
		}
		return a.e.name < b.e.name
	})
	out := make([]core.Result, 0, maxResults)
	for _, h := range hits[:min(len(hits), maxResults)] {
		out = append(out, core.Result{ID: h.e.id, Icon: "expand", Title: h.e.name, Line: "App"})
	}
	return out
}

// startApp leaves out what a search for apps isn't for: web links and programs that remove others.
func startApp(name, id string) bool {
	n, i := strings.ToLower(name), strings.ToLower(id)
	return !strings.HasPrefix(i, "http") && !strings.HasPrefix(n, "uninstall") && !strings.HasSuffix(n, " uninstall") &&
		!strings.HasSuffix(n, " readme") && ext(i) != "txt" && ext(i) != "chm" && ext(i) != "pdf" && ext(i) != "url" && ext(i) != "html"
}
