// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// An AVI with JPEG frames and repeats: a valid RIFF with its header's counts, the frames in movi and an idx1 entry
// for each pointing at its chunk; before closing (a crash) the header already counts the frames patched in.
func TestAviWriter(t *testing.T) {
	p := filepath.Join(t.TempDir(), testScreenFile)
	a, err := aviCreate(p, 2, 64, 36)
	if err != nil {
		t.Fatal(err)
	}
	jpgs := [][]byte{phoneJPEG(10), nil, phoneJPEG(200)[:301], nil, nil} // a repeat is empty; an odd size is padded
	for range 2 {
		for _, j := range jpgs {
			if err := a.frame(j); err != nil {
				t.Fatal(err)
			}
		}
	}
	b, _ := os.ReadFile(p)
	le := binary.LittleEndian
	if le.Uint32(b[aviTotalFrames:]) != 10 { // patched after 10 frames
		t.Fatalf("frames before closing %d", le.Uint32(b[aviTotalFrames:]))
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if string(b[:4]) != "RIFF" || string(b[8:12]) != "AVI " || int(le.Uint32(b[4:]))+8 != len(b) {
		t.Fatalf("riff %q %d of %d", b[:12], le.Uint32(b[4:]), len(b))
	}
	if string(b[24:28]) != "avih" || le.Uint32(b[32:]) != 500000 || le.Uint32(b[aviTotalFrames:]) != 10 ||
		le.Uint32(b[aviStrhLength:]) != 10 || string(b[112:116]) != "MJPG" || le.Uint32(b[64:]) != 64 || le.Uint32(b[68:]) != 36 {
		t.Fatal("header")
	}
	if string(b[212:216]) != "LIST" || string(b[aviMoviFourCC:aviMoviFourCC+4]) != "movi" {
		t.Fatal("movi")
	}
	movi := int(le.Uint32(b[aviMoviSize:]))
	idx := aviMoviFourCC + movi
	if string(b[idx:idx+4]) != "idx1" || int(le.Uint32(b[idx+4:])) != 16*10 || idx+8+160 != len(b) {
		t.Fatalf("idx1 at %d: %q", idx, b[idx:idx+4])
	}
	for i := range 10 {
		e := b[idx+8+16*i:]
		off, size := int(le.Uint32(e[8:])), int(le.Uint32(e[12:]))
		chunk := b[aviMoviFourCC+off:]
		if string(e[:4]) != "00dc" || string(chunk[:4]) != "00dc" || int(le.Uint32(chunk[4:])) != size || size != len(jpgs[i%5]) {
			t.Fatalf("entry %d: off %d size %d", i, off, size)
		}
		if size > 0 && string(chunk[8:10]) != "\xff\xd8" {
			t.Fatalf("frame %d isn't a JPEG", i)
		}
	}
}

func TestAviFitKeepsTheVideoSize(t *testing.T) {
	enc := func(w, h int) []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	same := enc(64, 40)
	if got := aviFit(same, 64, 40); !bytes.Equal(got, same) {
		t.Fatal("a frame of the video's size is kept as it is")
	}
	for _, sz := range [][2]int{{100, 40}, {30, 90}} {
		c, err := jpeg.DecodeConfig(bytes.NewReader(aviFit(enc(sz[0], sz[1]), 64, 40)))
		if err != nil || c.Width != 64 || c.Height != 40 {
			t.Fatalf("%v: %v %dx%d", sz, err, c.Width, c.Height)
		}
	}
	if aviFit([]byte("not a jpeg"), 64, 40) != nil {
		t.Fatal("not a JPEG: nil")
	}
}
