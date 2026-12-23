// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"slices"
	"testing"
	"time"
)

// The frames of a sheet: those from 5 s before the moment to 2 s after, at most 15 spread evenly, always the nearest.
func TestSheetPick(t *testing.T) {
	var offs []time.Duration
	for ms := -10000; ms <= 5000; ms += 200 { // 5 frames a second
		offs = append(offs, time.Duration(ms)*time.Millisecond)
	}
	picked, m := sheetPick(offs)
	if len(picked) != sheetMost || !slices.IsSorted(picked) {
		t.Fatalf("picked %v", picked)
	}
	if offs[picked[0]] != -5*time.Second || offs[picked[len(picked)-1]] != 2*time.Second {
		t.Fatalf("span %v … %v", offs[picked[0]], offs[picked[len(picked)-1]])
	}
	if offs[picked[m]] != 0 {
		t.Fatalf("moment %v", offs[picked[m]])
	}
	// fewer than 15: all of them; the nearest is the moment even when none is at it
	picked, m = sheetPick([]time.Duration{-8 * time.Second, -3 * time.Second, -400 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second})
	if !slices.Equal(picked, []int{1, 2, 3}) || m != 1 {
		t.Fatalf("few: %v %d", picked, m)
	}
	if picked, m = sheetPick([]time.Duration{-9 * time.Second}); picked != nil || m != -1 {
		t.Fatalf("none: %v %d", picked, m)
	}
}

func TestSheetLabel(t *testing.T) {
	for off, want := range map[time.Duration]string{-1200 * time.Millisecond: "7  -1.2 s", 0: "7  0.0 s",
		1960 * time.Millisecond: "7  +2.0 s", -30 * time.Millisecond: "7  0.0 s"} {
		if got := sheetLabel(7, off); got != want {
			t.Errorf("%v: %q, want %q", off, got, want)
		}
	}
}

// A sheet is 5 tiles across, read left to right then top to bottom: each frame in its tile, its label under it, the
// moment's tile outlined.
func TestSheetCompose(t *testing.T) {
	var frames []sheetFrame
	for i := range 12 {
		frames = append(frames, sheetFrame{jpg: phoneJPEG(uint8(20 * i)), off: time.Duration(i-8) * 500 * time.Millisecond})
	}
	img := sheetCompose(frames, 8)
	if w, h := img.Rect.Dx(), img.Rect.Dy(); w != notesSheetGap+sheetCols*(notesTileW+notesSheetGap) ||
		h != notesSheetGap+3*(notesTileH+notesLabelH+notesSheetGap) {
		t.Fatalf("size %dx%d", w, h)
	}
	for i := range frames {
		at := sheetTileAt(i)
		if i < 5 && at.Y != notesSheetGap || i == 5 && at.X != notesSheetGap || i == 6 && at.X <= sheetTileAt(5).X {
			t.Fatalf("tile %d at %v", i, at)
		}
		c := img.RGBAAt(at.X+notesTileW/2, at.Y+notesTileH/2) // the frame's own shade
		if d := int(c.G) - 20*i; d > 6 || d < -6 {
			t.Errorf("tile %d shows %v", i, c)
		}
		lit := 0 // the label's letters
		for x := at.X; x < at.X+notesTileW; x++ {
			for y := at.Y + notesTileH; y < at.Y+notesTileH+notesLabelH; y++ {
				if img.RGBAAt(x, y) == notesLabelFg {
					lit++
				}
			}
		}
		if lit == 0 {
			t.Errorf("tile %d has no label", i)
		}
	}
	m := sheetTileAt(8)
	if img.RGBAAt(m.X-1, m.Y+50) != sheetMoment || img.RGBAAt(sheetTileAt(7).X-1, m.Y+50) == sheetMoment {
		t.Fatal("the moment's tile isn't (only) the one outlined")
	}
	// at most 15
	more := append(slices.Clone(frames), frames...)
	if img := sheetCompose(more, -1); img.Rect.Dy() != notesSheetGap+3*(notesTileH+notesLabelH+notesSheetGap) {
		t.Fatalf("height %d", img.Rect.Dy())
	}
	// a still screen: one frame makes a sheet one tile wide
	if img := sheetCompose(frames[:1], 0); img.Rect.Dx() != notesSheetGap+notesTileW+notesSheetGap {
		t.Fatalf("one frame's sheet is %d wide", img.Rect.Dx())
	}
}
