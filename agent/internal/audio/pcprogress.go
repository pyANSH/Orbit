// SPDX-License-Identifier: GPL-3.0-or-later

package audio

import "encoding/binary"

// pcProgress belongs to one WASAPI capture thread. Count 48 kHz stereo
// frames before the network pacer adds silence. Quiet frames count as progress.
type pcProgress struct {
	frames, silent, emptyPolls                        uint64
	previous, previousSilent                          uint64
	unknown, quiet, peakEmpty, peakSilent, peakSignal uint64
	waiting, delivering                               int
	stable                                            bool
}

func (p *pcProgress) packet(pcm []byte) {
	p.frames += uint64(len(pcm) / 4)
	for len(pcm) >= 4 {
		if binary.LittleEndian.Uint32(pcm) == 0 {
			p.silent++
		}
		pcm = pcm[4:]
	}
}

// meter classifies the last second of capture alongside one sample of
// the same output's peak. A sample covers only the previous device period.
func (p *pcProgress) meter(known, peak bool) {
	switch {
	case !known:
		p.unknown++
	case !peak:
		p.quiet++
	case p.frames == p.previous:
		p.peakEmpty++
	case p.frames-p.previous == p.silent-p.previousSilent:
		p.peakSilent++
	default:
		p.peakSignal++
	}
	p.previousSilent = p.silent
}

// check runs once a second. A new packet can arrive between the last
// empty poll and GetCurrentPadding. Require three consecutive observations
// of pending capture data with no intervening delivery.
func (p *pcProgress) check(pending uint32) bool {
	if p.frames != p.previous {
		p.delivering++
		p.stable = p.stable || p.delivering >= 5
		p.waiting = 0
	} else {
		p.delivering = 0
		if pending > 0 {
			p.waiting++
		} else {
			p.waiting = 0
		}
	}
	p.previous = p.frames
	return p.waiting >= 3
}
