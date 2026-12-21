// SPDX-License-Identifier: GPL-3.0-or-later

package media

// A fragmented MP4 writer (ISO/IEC 14496-12 and -15) for one H.264 or H.265 video track: an init segment (ftyp +
// moov with avcC / hvcC and an mvex), then one moof + mdat per fragment of about a second, each starting at a key
// frame where it can. A recording cut short (Orbit stopped, the PC lost power) stays playable up to its last
// fragment. Time scale 90 kHz; pictures are in decoding order with no reordering (cameras send no B-frames).

import (
	"encoding/binary"
	"errors"
	"io"
	"time"
)

const timescale = 90000

// Writer writes a fragmented MP4.
type Writer struct {
	w       io.Writer
	codec   string
	seq     uint32
	pending []sample // the fragment being gathered
	held    *AU      // the newest picture: its duration is known once the next one comes
	start   time.Duration
	started bool
	decode  uint64 // the decode time of the next fragment's first sample (ticks)
	lastDur uint32
	written int64
}

type sample struct {
	data []byte
	dur  uint32
	key  bool
}

// NewWriter writes the init segment for the stream described by p (whose SPS must parse).
func NewWriter(w io.Writer, p Params) (*Writer, error) {
	if !p.Ready() {
		return nil, errors.New("the stream's parameter sets aren't known yet")
	}
	inf, err := ParseSPS(p.Codec, p.SPS)
	if err != nil {
		return nil, err
	}
	init := initSegment(p, inf)
	if _, err := w.Write(init); err != nil {
		return nil, err
	}
	return &Writer{w: w, codec: p.Codec, written: int64(len(init)), lastDur: timescale / 20}, nil
}

// Written is the bytes written so far.
func (m *Writer) Written() int64 { return m.written }

// Duration is the length written and gathered so far.
func (m *Writer) Duration() time.Duration {
	d := m.decode
	for _, s := range m.pending {
		d += uint64(s.dur)
	}
	return time.Duration(d) * time.Second / timescale
}

// Write adds one picture (parameter sets inside it are dropped: they are in the init segment). The first picture
// written should be a key frame.
func (m *Writer) Write(au AU) error {
	if !m.started {
		m.started, m.start = true, au.PTS
	}
	if m.held != nil {
		d := au.PTS - m.held.PTS
		dur := uint32(max(int64(d)*timescale/int64(time.Second), 1))
		if d <= 0 || d > 5*time.Second { // a jump in the camera's clock: keep the last frame's length
			dur = m.lastDur
		}
		m.lastDur = dur
		if m.held.Key && len(m.pending) > 0 && m.pendingDur() >= timescale || m.pendingDur() >= 3*timescale {
			if err := m.flush(); err != nil {
				return err
			}
		}
		m.pending = append(m.pending, sample{data: AVCC(Pictures(m.codec, m.held.NALUs)), dur: dur, key: m.held.Key})
	}
	a := au
	m.held = &a
	return nil
}

func (m *Writer) pendingDur() uint64 {
	var d uint64
	for _, s := range m.pending {
		d += uint64(s.dur)
	}
	return d
}

// Close writes what is left (the last picture lasts as long as the one before it).
func (m *Writer) Close() error {
	if m.held != nil {
		m.pending = append(m.pending, sample{data: AVCC(Pictures(m.codec, m.held.NALUs)), dur: m.lastDur, key: m.held.Key})
		m.held = nil
	}
	return m.flush()
}

func (m *Writer) flush() error {
	if len(m.pending) == 0 {
		return nil
	}
	m.seq++
	b := fragment(m.seq, m.decode, m.pending)
	m.decode += m.pendingDur()
	m.pending = m.pending[:0]
	n, err := m.w.Write(b)
	m.written += int64(n)
	return err
}

// ---- boxes ----

func box(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 8, n)
	binary.BigEndian.PutUint32(out, uint32(n))
	copy(out[4:], typ)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func full(typ string, version byte, flags uint32, parts ...[]byte) []byte {
	vf := []byte{version, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return box(typ, append([][]byte{vf}, parts...)...)
}

func u16(v int) []byte    { return binary.BigEndian.AppendUint16(nil, uint16(v)) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }
func zeros(n int) []byte  { return make([]byte, n) }

var matrix = func() []byte {
	b := make([]byte, 36)
	binary.BigEndian.PutUint32(b[0:], 0x00010000)
	binary.BigEndian.PutUint32(b[16:], 0x00010000)
	binary.BigEndian.PutUint32(b[32:], 0x40000000)
	return b
}()

func initSegment(p Params, inf Info) []byte {
	brand := "avc1"
	if p.Codec == H265 {
		brand = "hvc1"
	}
	ftyp := box("ftyp", []byte("isom"), u32(0x200), []byte("isom"), []byte("iso6"), []byte("mp41"), []byte(brand))
	mvhd := full("mvhd", 0, 0, zeros(8), u32(1000), u32(0), u32(0x00010000), u16(0x0100), zeros(10), matrix, zeros(24), u32(2))
	tkhd := full("tkhd", 0, 3, zeros(8), u32(1), zeros(4), u32(0), zeros(8), u16(0), u16(0), u16(0), zeros(2), matrix,
		u32(uint32(inf.Width)<<16), u32(uint32(inf.Height)<<16))
	mdhd := full("mdhd", 0, 0, zeros(8), u32(timescale), u32(0), u16(0x55c4), u16(0))
	hdlr := full("hdlr", 0, 0, u32(0), []byte("vide"), zeros(12), []byte("Orbithread camera\x00"))
	vmhd := full("vmhd", 0, 1, zeros(8))
	dinf := box("dinf", full("dref", 0, 0, u32(1), full("url ", 0, 1)))
	stbl := box("stbl", full("stsd", 0, 0, u32(1), sampleEntry(p, inf)),
		full("stts", 0, 0, u32(0)), full("stsc", 0, 0, u32(0)), full("stsz", 0, 0, u32(0), u32(0)), full("stco", 0, 0, u32(0)))
	trak := box("trak", tkhd, box("mdia", mdhd, hdlr, box("minf", vmhd, dinf, stbl)))
	mvex := box("mvex", full("trex", 0, 0, u32(1), u32(1), u32(0), u32(0), u32(0)))
	return append(ftyp, box("moov", mvhd, trak, mvex)...)
}

func sampleEntry(p Params, inf Info) []byte {
	name := make([]byte, 32)
	head := [][]byte{zeros(6), u16(1), zeros(16), u16(inf.Width), u16(inf.Height), u32(0x00480000), u32(0x00480000),
		zeros(4), u16(1), name, u16(0x18), u16(0xffff)}
	if p.Codec == H265 {
		return box("hvc1", append(head, hvcC(p, inf))...)
	}
	sps, pps := p.SPS, p.PPS
	avcC := box("avcC", []byte{1, sps[1], sps[2], sps[3], 0xff, 0xe1}, u16(len(sps)), sps, []byte{1}, u16(len(pps)), pps)
	return box("avc1", append(head, avcC)...)
}

func hvcC(p Params, inf Info) []byte {
	ptl := inf.PTL
	if len(ptl) != 12 {
		ptl = make([]byte, 12)
	}
	b := []byte{1}
	b = append(b, ptl...)
	b = append(b, 0xf0, 0x00, 0xfc, 0xfc|byte(inf.ChromaFormat&3), 0xf8|byte((inf.BitDepth-8)&7), 0xf8|byte((inf.BitDepth-8)&7),
		0, 0, 0x0f, 3)
	for _, n := range [][]byte{p.VPS, p.SPS, p.PPS} {
		b = append(b, 0x80|byte(NALType(H265, n)))
		b = append(b, u16(1)...)
		b = append(b, u16(len(n))...)
		b = append(b, n...)
	}
	return box("hvcC", b)
}

func fragment(seq uint32, decode uint64, samples []sample) []byte {
	mfhd := full("mfhd", 0, 0, u32(seq))
	tfhd := full("tfhd", 0, 0x020000, u32(1))
	tfdt := full("tfdt", 1, 0, u64(decode))
	entries := make([]byte, 0, len(samples)*12)
	total := 0
	for _, s := range samples {
		flags := uint32(0x01010000) // depends on others, not a sync sample
		if s.key {
			flags = 0x02000000
		}
		entries = append(entries, u32(s.dur)...)
		entries = append(entries, u32(uint32(len(s.data)))...)
		entries = append(entries, u32(flags)...)
		total += len(s.data)
	}
	// data_offset: from the moof's start to the first sample, patched once the moof's size is known
	trun := full("trun", 0, 0x000701, u32(uint32(len(samples))), u32(0), entries)
	moof := box("moof", mfhd, box("traf", tfhd, tfdt, trun))
	off := len(moof) + 8
	pos := len(moof) - len(trun) + 16 // the data_offset field: trun header 12 + sample_count 4
	binary.BigEndian.PutUint32(moof[pos:], uint32(off))
	out := make([]byte, 0, len(moof)+8+total)
	out = append(out, moof...)
	out = append(out, u32(uint32(8+total))...)
	out = append(out, "mdat"...)
	for _, s := range samples {
		out = append(out, s.data...)
	}
	return out
}
