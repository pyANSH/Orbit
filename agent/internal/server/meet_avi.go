// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"encoding/binary"
	"errors"
	"os"
)

// A test session's screen as a video (PROTOCOL 66.2), with no ffmpeg: Motion JPEG in an AVI file (screen.avi in the
// meeting's folder), written as the frames come. Each frame is a JPEG in a "00dc" chunk; a frame the same as the one
// before is an empty chunk (players show the last frame again), so a still screen costs nothing. The header's sizes
// and frame counts are brought up to date every aviPatchEvery frames, so a crash leaves a file players read (without
// its index, which they rebuild); closing writes the index (idx1) and the final sizes. The file stops growing at
// aviMost (AVI 1.0 is read up to about 2 GB by everything).

const (
	testScreenFile = "screen.avi"
	aviPatchEvery  = 10
	aviMost        = 1900 << 20

	// where the header's fields are (the layout aviCreate writes)
	aviRiffSize    = 4
	aviTotalFrames = 48
	aviBufSize     = 60
	aviStrhLength  = 140
	aviStrhBuf     = 144
	aviMoviSize    = 216
	aviMoviFourCC  = 220
	aviHeaderLen   = 224
)

// aviWriter writes one AVI file.
type aviWriter struct {
	f       *os.File
	w       *bufio.Writer
	pos     int64 // bytes in the file
	index   []aviEntry
	biggest uint32
	full    bool
}

type aviEntry struct {
	off, size uint32 // from the "movi" fourcc
}

var errAviFull = errors.New("the screen video is as long as it can be")

// aviCreate starts an AVI of fps frames a second, w × h.
func aviCreate(p string, fps, w, h int) (*aviWriter, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, aviHeaderLen)
	le := binary.LittleEndian
	u32 := func(v uint32) { b = le.AppendUint32(b, v) }
	u16 := func(v uint16) { b = le.AppendUint16(b, v) }
	cc := func(s string) { b = append(b, s...) }
	cc("RIFF")
	u32(0)
	cc("AVI ")
	cc("LIST")
	u32(192)
	cc("hdrl")
	cc("avih")
	u32(56)
	u32(uint32(1000000 / fps)) // microseconds a frame
	u32(0)                     // max bytes a second
	u32(0)                     // padding
	u32(0x10)                  // AVIF_HASINDEX
	u32(0)                     // total frames
	u32(0)                     // initial frames
	u32(1)                     // streams
	u32(0)                     // suggested buffer
	u32(uint32(w))
	u32(uint32(h))
	u32(0)
	u32(0)
	u32(0)
	u32(0)
	cc("LIST")
	u32(116)
	cc("strl")
	cc("strh")
	u32(56)
	cc("vids")
	cc("MJPG")
	u32(0) // flags
	u16(0) // priority
	u16(0) // language
	u32(0) // initial frames
	u32(1) // scale
	u32(uint32(fps))
	u32(0) // start
	u32(0) // length
	u32(0) // suggested buffer
	u32(0xFFFFFFFF)
	u32(0) // sample size
	u16(0)
	u16(0)
	u16(uint16(w))
	u16(uint16(h))
	cc("strf")
	u32(40)
	u32(40)
	u32(uint32(w))
	u32(uint32(h))
	u16(1)
	u16(24)
	cc("MJPG")
	u32(uint32(w * h * 3))
	u32(0)
	u32(0)
	u32(0)
	u32(0)
	cc("LIST")
	u32(4)
	cc("movi")
	if len(b) != aviHeaderLen {
		f.Close()
		return nil, errors.New("avi header")
	}
	a := &aviWriter{f: f, w: bufio.NewWriterSize(f, 256<<10), pos: aviHeaderLen}
	if _, err := a.w.Write(b); err != nil {
		f.Close()
		return nil, err
	}
	return a, nil
}

// frame adds a frame: a JPEG, or nil for the last frame again.
func (a *aviWriter) frame(jpg []byte) error {
	if a.full {
		return errAviFull
	}
	if a.pos+8+int64(len(jpg))+1+int64(len(a.index)+1)*16 > aviMost {
		a.full = true
		return errAviFull
	}
	var h [8]byte
	copy(h[:], "00dc")
	binary.LittleEndian.PutUint32(h[4:], uint32(len(jpg)))
	off := uint32(a.pos - aviMoviFourCC)
	if _, err := a.w.Write(h[:]); err != nil {
		return err
	}
	if _, err := a.w.Write(jpg); err != nil {
		return err
	}
	n := int64(8 + len(jpg))
	if len(jpg)%2 == 1 {
		if err := a.w.WriteByte(0); err != nil {
			return err
		}
		n++
	}
	a.pos += n
	a.index = append(a.index, aviEntry{off, uint32(len(jpg))})
	a.biggest = max(a.biggest, uint32(len(jpg)))
	if len(a.index)%aviPatchEvery == 0 {
		return a.patch(a.pos)
	}
	return nil
}

// frames is how many frames are written.
func (a *aviWriter) frames() int { return len(a.index) }

// patch writes what has come and brings the header's sizes up to date (end: the file's length).
func (a *aviWriter) patch(end int64) error {
	if err := a.w.Flush(); err != nil {
		return err
	}
	put := func(at int64, v uint32) error {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		_, err := a.f.WriteAt(b[:], at)
		return err
	}
	n := uint32(len(a.index))
	for _, p := range []struct {
		at int64
		v  uint32
	}{{aviRiffSize, uint32(end - 8)}, {aviTotalFrames, n}, {aviBufSize, a.biggest + 8}, {aviStrhLength, n},
		{aviStrhBuf, a.biggest + 8}, {aviMoviSize, uint32(a.pos - aviMoviFourCC)}} {
		if err := put(p.at, p.v); err != nil {
			return err
		}
	}
	return nil
}

// close writes the index and the final sizes.
func (a *aviWriter) close() error {
	b := make([]byte, 0, 8+16*len(a.index))
	b = append(b, "idx1"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(16*len(a.index)))
	for _, e := range a.index {
		b = append(b, "00dc"...)
		b = binary.LittleEndian.AppendUint32(b, 0x10) // a key frame
		b = binary.LittleEndian.AppendUint32(b, e.off)
		b = binary.LittleEndian.AppendUint32(b, e.size)
	}
	_, err := a.w.Write(b)
	if err == nil {
		err = a.patch(a.pos + int64(len(b)))
	}
	if cerr := a.f.Close(); err == nil {
		err = cerr
	}
	return err
}
