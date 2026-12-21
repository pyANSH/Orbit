// SPDX-License-Identifier: GPL-3.0-or-later

package voice

import (
	"slices"
	"strings"
)

// Listening to a meeting (PROTOCOL 49.8). Two sources are cut into stretches of speech, each by its own voice
// detector: the voice microphone (the owner: Me) and what the PC plays (everyone else: Them). A stretch ends where
// the detector turns quiet, or at meetMax while the talk goes on; one with less than about meetLeast of speech is
// dropped (a cough, "mm"), and so is one heard while Orbit speaks aloud. The server reads the stretches with the
// chosen model, in order, and puts them in a Transcript: the newest MeetKeep, in memory only. Lines said to Orbit
// (a command, a question for Claude) are left out, and so is a Me line that is the PC's own sound heard by the
// microphone (speakers instead of a headset). Excerpt is what is sent to Claude when the owner asks for an answer.
//
// Everything is counted in samples since the meeting started, on one clock for both sources (the server feeds silence
// for any gap in a source), so the same audio always gives the same transcript.

// Who said a line.
const (
	Me   = "Me"
	Them = "Them"
)

const (
	meetMax     = Rate * 15      // a stretch is cut here while the talk goes on
	meetLeast   = Rate * 6 / 10  // a stretch with less speech than this is dropped
	meetBehind  = Rate * 60      // the reader may fall this far behind; older stretches waiting for it are dropped
	meetSlack   = Rate * 3 / 2   // a Me line and a Them line this close count as said at the same time
	meetEcho    = 0.6            // … and Me is Them's sound heard by the microphone when this share of its words is in Them
	meetRecent  = Rate * 3 * 60  // what is sent to Claude: the last 3 minutes …
	meetContext = Rate * 7 * 60  // … and up to 7 before them as context
	MeetChars   = 8000           // … at most about this many characters, the oldest lines dropped first
	MeetKeep    = Rate * 30 * 60 // the transcript keeps the newest 30 minutes
)

// When a meeting stops by itself (variables for tests).
var (
	MeetQuiet   = Rate * 10 * 60     // no speech on either source for this long
	MeetLongest = Rate * 3 * 60 * 60 // a meeting is never longer
)

// Stopped reasons (MeetOver).
const (
	MeetQuietStop = "quiet"
	MeetLongStop  = "long"
)

// MeetOver says why a meeting stops by itself at now, heard being where speech was last heard on either source; ""
// while it goes on.
func MeetOver(now, heard int) string {
	switch {
	case now >= MeetLongest:
		return MeetLongStop
	case now-heard >= MeetQuiet:
		return MeetQuietStop
	}
	return ""
}

// Stretch is a piece of one source's speech, to be read.
type Stretch struct {
	Who      string
	From, To int // samples since the meeting started
	Samples  []float32
}

// Cutter cuts one source's audio into stretches of speech (the loop above). Set the fields, then Feed it; not safe
// for concurrent use.
type Cutter struct {
	VAD Detector
	Who string
	Out func(Stretch) // a finished stretch worth reading

	buf      []float32
	base     int // stream position of buf[0]
	now      int
	on       bool
	start    int // of the stretch in progress
	onAt     int // … where the detector heard it start
	echo     bool
	played   bool // Orbit spoke at playedAt
	playedAt int
	heard    int // where speech was last heard
}

// Pos is how much audio was fed.
func (c *Cutter) Pos() int { return c.now }

// Heard is where the detector last heard speech (0: never).
func (c *Cutter) Heard() int { return c.heard }

// Feed takes audio, any amount. playing: Orbit spoke aloud while it was captured.
func (c *Cutter) Feed(samples []float32, playing bool) {
	for len(samples) > 0 {
		n := min(len(samples), feedStep)
		c.step(samples[:n], playing)
		samples = samples[n:]
	}
}

// Skip moves n samples on without looking at them: nothing was captured then (the computer slept). Speech in progress
// ends here.
func (c *Cutter) Skip(n int) {
	if n <= 0 {
		return
	}
	if c.on {
		c.on = false
		c.end(c.now - c.onAt)
	}
	c.VAD.Reset()
	c.now += n
	c.buf, c.base = c.buf[:0], c.now
}

func (c *Cutter) step(chunk []float32, playing bool) {
	c.buf = append(c.buf, chunk...)
	c.now += len(chunk)
	c.VAD.Accept(chunk)
	if playing {
		c.played, c.playedAt = true, c.now
	}
	on := c.VAD.Speaking()
	if on {
		c.heard = c.now
	}
	echoing := c.played && c.now-c.playedAt <= echoTail
	switch {
	case on && !c.on:
		c.on = true
		c.start, c.onAt, c.echo = max(c.now-preRoll, c.base), c.now, echoing
	case c.on && echoing:
		c.echo = true
	}
	switch {
	case c.on && !on:
		c.on = false
		c.end(c.now - c.onAt - vadQuiet) // the detector turns quiet vadQuiet after the speech
	case c.on && c.now-c.start >= meetMax: // the talk goes on: what follows is the next stretch
		c.end(c.now - c.onAt)
		c.start, c.onAt, c.echo = c.now, c.now, echoing
	}
	if !c.on && len(c.buf) > 2*idleKeep {
		n := copy(c.buf, c.buf[len(c.buf)-idleKeep:])
		c.base += len(c.buf) - n
		c.buf = c.buf[:n]
	}
}

// end hands the stretch in progress over, unless it's too little speech or Orbit's own voice.
func (c *Cutter) end(speech int) {
	from := c.start
	c.buf, c.base = c.buf[from-c.base:], from // what came before isn't needed any more
	if c.echo || speech < meetLeast || c.Out == nil {
		return
	}
	c.Out(Stretch{Who: c.Who, From: from, To: c.now, Samples: slices.Clone(c.buf[:c.now-from])})
}

// Backlog holds the stretches waiting to be read, oldest first: at most meetBehind of audio, older ones are dropped.
// With Keep (a recorded meeting, read again after it ends) a dropped stretch's place is kept in Skipped, never its
// samples.
type Backlog struct {
	list    []Stretch
	n       int // samples waiting
	Dropped int // stretches dropped in all
	DropN   int // their samples
	Keep    bool
	Skipped []Place // the places of the stretches dropped, oldest first (with Keep)
}

// Place is where a stretch was: who, and from..to on the meeting's clock. Numbers only: no sound, no words.
type Place struct {
	Who  string `json:"who"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// Push adds a stretch.
func (b *Backlog) Push(s Stretch) {
	b.list = append(b.list, s)
	b.n += len(s.Samples)
	for b.n > meetBehind && len(b.list) > 1 {
		if b.Keep {
			b.Skipped = append(b.Skipped, Place{Who: b.list[0].Who, From: b.list[0].From, To: b.list[0].To})
		}
		b.n -= len(b.list[0].Samples)
		b.DropN += len(b.list[0].Samples)
		b.list = b.list[1:]
		b.Dropped++
	}
}

// Back puts a stretch whose reading didn't finish back in front.
func (b *Backlog) Back(s Stretch) {
	b.list = append([]Stretch{s}, b.list...)
	b.n += len(s.Samples)
}

// Rest takes the places of the stretches still waiting, oldest first, and empties it.
func (b *Backlog) Rest() []Place {
	var out []Place
	for _, s := range b.list {
		out = append(out, Place{Who: s.Who, From: s.From, To: s.To})
	}
	b.list, b.n = nil, 0
	return out
}

// Pop takes the oldest stretch.
func (b *Backlog) Pop() (Stretch, bool) {
	if len(b.list) == 0 {
		return Stretch{}, false
	}
	s := b.list[0]
	b.list = b.list[1:]
	b.n -= len(s.Samples)
	return s, true
}

// Line is one line of the transcript.
type Line struct {
	Who      string
	From, To int // samples since the meeting started
	Text     string
	Seq      int // the order lines were added in (Excerpt's after)
}

// Transcript is a meeting's lines, ordered by when they were said. Not safe for concurrent use.
type Transcript struct {
	lines  []Line
	said   [][2]int // audio said to Orbit (ForOrbit)
	seq    int
	Echoes int  // Me lines dropped as the PC's sound heard by the microphone
	All    bool // keep every line, not just the newest MeetKeep (a recorded meeting: its transcript is saved)
}

// Add puts a stretch's reading into the transcript (unless it's empty, was said to Orbit, or is an echo); a Them line
// takes away the Me lines that were its echo. It reports whether the line went in.
func (t *Transcript) Add(who string, from, to int, text string) bool {
	text = strings.Join(strings.Fields(text), " ")
	if len(Words(text)) == 0 {
		return false
	}
	l := Line{Who: who, From: from, To: to, Text: text}
	switch {
	case who == Me && t.toOrbit(l):
		return false
	case who == Me && t.echo(l):
		t.Echoes++
		return false
	}
	t.seq++
	l.Seq = t.seq
	i, _ := slices.BinarySearchFunc(t.lines, l, func(a, b Line) int { return a.From - b.From })
	for i < len(t.lines) && t.lines[i].From == l.From {
		i++
	}
	t.lines = slices.Insert(t.lines, i, l)
	if who == Them { // the Me lines said at the same time may be its echo (only those can change)
		var echoes []int
		for _, m := range t.lines {
			if m.Who == Me && overlap(m.From-meetSlack, m.To+meetSlack, from, to) && t.echo(m) {
				echoes = append(echoes, m.Seq)
			}
		}
		t.lines = slices.DeleteFunc(t.lines, func(m Line) bool { return slices.Contains(echoes, m.Seq) })
		t.Echoes += len(echoes)
	}
	t.Trim(to)
	return true
}

// Clone is a copy that shares nothing with t.
func (t *Transcript) Clone() Transcript {
	c := *t
	c.lines, c.said = slices.Clone(t.lines), slices.Clone(t.said)
	return c
}

// ForOrbit leaves from..to out: it was said to Orbit (Session.ForOrbit, on the meeting's clock). Me lines already
// added that overlap it go.
func (t *Transcript) ForOrbit(from, to int) {
	t.said = append(t.said, [2]int{from, to})
	t.lines = slices.DeleteFunc(t.lines, func(l Line) bool { return l.Who == Me && overlap(l.From, l.To, from, to) })
}

// Trim drops what is older than MeetKeep at now (nothing with All).
func (t *Transcript) Trim(now int) {
	if t.All {
		return
	}
	t.lines = slices.DeleteFunc(t.lines, func(l Line) bool { return l.To < now-MeetKeep })
	t.said = slices.DeleteFunc(t.said, func(s [2]int) bool { return s[1] < now-MeetKeep })
}

// Lines are the lines, oldest first.
func (t *Transcript) Lines() []Line { return slices.Clone(t.lines) }

func overlap(a0, a1, b0, b1 int) bool { return a0 < b1 && b0 < a1 }

func (t *Transcript) toOrbit(l Line) bool {
	return slices.ContainsFunc(t.said, func(s [2]int) bool { return overlap(l.From, l.To, s[0], s[1]) })
}

// echo reports whether a Me line is the PC's sound heard by the microphone: most of its words are in the Them lines
// said at about the same time.
func (t *Transcript) echo(me Line) bool {
	var them []string
	for _, l := range t.lines {
		if l.Who == Them && overlap(me.From-meetSlack, me.To+meetSlack, l.From, l.To) {
			them = append(them, Words(l.Text)...)
		}
	}
	return len(them) > 0 && echoShare(Words(me.Text), them) >= meetEcho
}

// echoShare is how much of me is in them: each word matched at most once, as close as the commands match (wordSim).
func echoShare(me, them []string) float64 {
	if len(me) == 0 {
		return 0
	}
	used := make([]bool, len(them))
	got := 0.0
	for _, w := range me {
		bi, bs := -1, 0.0
		for i, x := range them {
			if v := wordSim(w, x); !used[i] && v > bs {
				bi, bs = i, v
			}
		}
		if bi >= 0 && bs >= 0.7 {
			used[bi] = true
			got += bs
		}
	}
	return got / float64(len(me))
}

// Excerpt is the transcript for Claude at now: the lines of the last meetRecent and up to meetContext before them, one
// "Me: …" / "Them: …" a line, the oldest dropped first past MeetChars; only lines added after the one numbered after
// (0: all). last is the newest line's number in it (after when there is none).
func (t *Transcript) Excerpt(now, after int) (text string, last int) {
	var keep []string
	n := 0
	last = after
	for _, l := range slices.Backward(t.lines) {
		if l.To < now-meetRecent-meetContext {
			break
		}
		if l.Seq <= after {
			continue
		}
		s := l.Who + ": " + l.Text
		if n+len(s)+1 > MeetChars && len(keep) > 0 {
			break
		}
		keep, n = append(keep, s), n+len(s)+1
		last = max(last, l.Seq)
	}
	slices.Reverse(keep)
	return strings.Join(keep, "\n"), last
}
