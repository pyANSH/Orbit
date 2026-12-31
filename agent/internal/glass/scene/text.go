// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The scene has to know how wide a text will be (a capsule is as wide as what it says) but it has no font. These
// are the advances of Segoe UI Variable Text in thousandths of the font size, from the space to the tilde.
var (
	regular = [95]uint16{274, 284, 392, 591, 539, 818, 800, 230, 302, 302, 417, 684, 217, 400, 217, 390, 539, 379, 539,
		539, 539, 539, 539, 539, 539, 539, 217, 217, 684, 684, 684, 448, 955, 645, 573, 619, 701, 506, 488, 686, 710, 266,
		357, 580, 471, 898, 748, 754, 560, 754, 598, 531, 524, 687, 621, 934, 590, 553, 570, 302, 379, 302, 684, 415, 268,
		509, 588, 462, 589, 523, 313, 589, 566, 242, 242, 497, 242, 861, 566, 586, 588, 589, 348, 424, 339, 566, 479, 723,
		459, 484, 452, 302, 239, 302, 684}
	semibold = [95]uint16{275, 304, 438, 591, 555, 840, 715, 258, 332, 332, 434, 694, 241, 402, 241, 414, 555, 404, 555,
		555, 576, 555, 558, 536, 555, 558, 241, 241, 694, 694, 694, 444, 955, 671, 604, 621, 717, 518, 502, 697, 735, 292,
		396, 611, 489, 924, 767, 756, 584, 756, 623, 544, 552, 703, 642, 966, 619, 577, 587, 332, 405, 332, 694, 415, 289,
		522, 603, 470, 603, 531, 345, 603, 582, 261, 261, 525, 261, 886, 583, 597, 603, 603, 370, 431, 361, 583, 507, 756,
		501, 508, 464, 332, 278, 332, 694}
)

// advance is a character's width in thousandths of the font size. Outside ASCII it is a guess on the wide side.
func advance(r rune, bold bool) int {
	switch {
	case r >= ' ' && r <= '~':
		if bold {
			return int(semibold[r-' '])
		}
		return int(regular[r-' '])
	case r == 0x200D || r >= 0xFE00 && r <= 0xFE0F || unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case r == '·' || r == '’' || r == '‘':
		return 260
	case r >= 0x1100 && r <= 0x115F || r >= 0x2E80 && r <= 0xD7A3 || r >= 0xF900 && r <= 0xFAFF || r >= 0xFE30 && r <= 0xFE6F || r >= 0xFF00 && r <= 0xFF60:
		return 1000 // the full-width scripts
	case r >= 0x1F000:
		return 1360 // emoji
	case r >= 0x2000 && r <= 0x2BFF:
		return 900
	}
	return 660
}

// textW is about how wide s is, with a hair of room so that the real font doesn't cut it.
func textW(s string, size float64, bold bool) float64 {
	sum := 0
	for _, r := range s {
		sum += advance(r, bold)
	}
	if sum == 0 {
		return 0
	}
	return float64(sum)*size*1.02/1000 + 1.5
}

// linesOf is how many lines s takes in a box w wide, at most limit: words wrap, a word too long for a line is cut.
func linesOf(s string, size, w float64, limit int) int {
	room := int((w - 2) * 1000 / size)
	if room < 1000 {
		return limit
	}
	lines, x, word := 1, 0, 0
	for _, r := range s {
		a := advance(r, false)
		if r == ' ' {
			x += word + a
			word = 0
			continue
		}
		word += a
		if a == 1000 { // these scripts break anywhere
			x += word
			word = 0
			if x > room {
				lines, x = lines+1, a
			}
		} else if x+word > room {
			lines++
			x = 0
			if word > room {
				word = a
			}
		}
		if lines >= limit {
			return limit
		}
	}
	return lines
}

// tail is the end of s that fits into w: of what is being typed the last letters matter.
func tail(s string, size, w float64) string {
	if textW(s, size, false) <= w {
		return s
	}
	room := w - textW("…", size, false)
	at := len(s)
	for at > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:at])
		if room -= float64(advance(r, false)) * size / 1000; room < 0 {
			break
		}
		at -= n
	}
	return "…" + s[at:]
}

// clean makes one line of any text: no control characters, single spaces, at most limit characters.
func clean(s string, limit int) string {
	fine := len(s) <= limit
	for i := 0; fine && i < len(s); i++ {
		c := s[i]
		fine = c > ' ' && c < 0x7F || c == ' ' && i > 0 && i < len(s)-1 && s[i-1] != ' '
	}
	if fine {
		return s
	}
	var b strings.Builder
	n, gap := 0, false
	for _, r := range s {
		if unicode.IsSpace(r) {
			gap = n > 0
			continue
		}
		// Marks that turn the direction of writing could make one app's text look like another's.
		if unicode.IsControl(r) || r == 0x200E || r == 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 {
			continue
		}
		if n >= limit {
			b.WriteRune('…')
			break
		}
		if gap {
			b.WriteByte(' ')
			n++
			gap = false
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
