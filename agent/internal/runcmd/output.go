// SPDX-License-Identifier: GPL-3.0-or-later

package runcmd

import (
	"bytes"
	"strings"
	"sync"
	"unicode/utf8"
)

// MaxOutput is how much of a run's output is kept: the first 64 KB. What comes after is read and dropped, so the
// command never blocks on a full pipe.
const MaxOutput = 64 << 10

// CutMark is the last line of an output that was cut.
const CutMark = "[Orbithread: the output was cut here, at 64 KB]"

// TailOutput is how much of the end is kept besides, for a command agents may run (Output.Tail): a build says at the end
// what went wrong. TailMark stands between the two parts.
const (
	TailOutput = 32 << 10
	TailMark   = "[Orbithread: the middle of the output was left out here]"
)

// Output keeps a run's standard output and error together, as plain text: terminal colour and cursor codes are
// taken out, line ends are "\n", other control characters go.
type Output struct {
	mu    sync.Mutex
	clean cleaner
	buf   []byte
	cut   bool

	// Tail also keeps the last TailOutput bytes of an output that is too long. Set before the first write.
	Tail bool
	end  []byte
}

func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cut {
		if o.Tail {
			o.end = o.clean.feed(o.end, p)
			o.trimEnd()
		}
		return len(p), nil
	}
	o.buf = o.clean.feed(o.buf, p)
	if len(o.buf) > MaxOutput {
		if o.Tail {
			o.end = append(o.end, o.buf[MaxOutput:]...)
			o.trimEnd()
		}
		o.buf, o.cut = o.buf[:MaxOutput], true
		for i := 0; i < utf8.UTFMax-1 && len(o.buf) > 0; i++ { // not half a character at the cut
			if r, n := utf8.DecodeLastRune(o.buf); r != utf8.RuneError || n != 1 {
				break
			}
			o.buf = o.buf[:len(o.buf)-1]
		}
	}
	return len(p), nil
}

// trimEnd keeps the last TailOutput bytes of end (now and then, not at each write), from the start of a line on (mu held).
func (o *Output) trimEnd() {
	if len(o.end) > 2*TailOutput {
		o.end = append(o.end[:0], o.end[len(o.end)-TailOutput:]...)
	}
}

// Text is the output so far, valid UTF-8, with CutMark as its last line when it was cut (Tail: with TailMark
// and the last lines after the first ones).
func (o *Output) Text() (text string, cut bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	text = strings.ToValidUTF8(string(o.buf), "�")
	if o.cut {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if !o.Tail {
			return text + CutMark, true
		}
		end := o.end
		if len(end) > TailOutput {
			end = end[len(end)-TailOutput:]
			if i := bytes.IndexByte(end, '\n'); i >= 0 && i < len(end)-1 {
				end = end[i+1:]
			}
		}
		text += TailMark + "\n" + strings.ToValidUTF8(string(end), "")
	}
	return text, o.cut
}

// cleaner takes terminal escape sequences and control characters out of a stream, whatever way it is cut into
// writes.
type cleaner struct {
	state int
	cr    bool // a carriage return is waiting: with a line feed next it is one line end
}

const (
	inText = iota
	inEsc  // after ESC
	inCSI  // ESC [ … up to a final byte @–~
	inStr  // ESC ] (and P, X, ^, _) … up to BEL or ESC \
	inStrEsc
	inSkip1 // ESC ( B and the like: one more byte
)

func (c *cleaner) feed(dst, p []byte) []byte {
	for _, b := range p {
		switch c.state {
		case inEsc:
			switch {
			case b == '[':
				c.state = inCSI
			case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
				c.state = inStr
			case b == '(' || b == ')' || b == '*' || b == '+' || b == '#' || b == '%' || b == ' ':
				c.state = inSkip1
			default:
				c.state = inText
			}
			continue
		case inCSI:
			if b >= 0x40 && b <= 0x7e {
				c.state = inText
			}
			continue
		case inStr:
			switch b {
			case 0x07:
				c.state = inText
			case 0x1b:
				c.state = inStrEsc
			}
			continue
		case inStrEsc:
			if b == '\\' {
				c.state = inText
			} else if b != 0x1b {
				c.state = inStr
			}
			continue
		case inSkip1:
			c.state = inText
			continue
		}
		if c.cr {
			c.cr = false
			dst = append(dst, '\n')
			if b == '\n' {
				continue
			}
		}
		switch {
		case b == 0x1b:
			c.state = inEsc
		case b == '\r':
			c.cr = true
		case b == '\n' || b == '\t' || b >= 0x20 && b != 0x7f:
			dst = append(dst, b)
		}
	}
	return dst
}
