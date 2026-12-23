// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"time"
)

// An issue's sheet (PROTOCOL 66.2, 66.7): what was on the screen (or before the phone's camera) around the moment an
// issue was said or marked, as ONE picture, so a coding agent sees a glitch, an animation or a transition that went
// wrong without making it happen again. Up to sheetMost frames from sheetBefore before the moment to sheetAfter after
// it, spread evenly, on a sheetCols × sheetRows grid read left to right, top to bottom; each tile is labelled with its
// number and its time from the moment ("7  -1.2 s"), and the moment's own tile is outlined. The moment's frame is also
// kept full size (issue-NN-moment.jpg) beside the sheet (issue-NN-sheet.jpg).

const (
	sheetCols    = 5
	sheetRows    = 3
	sheetMost    = sheetCols * sheetRows
	sheetBefore  = 5 * time.Second
	sheetAfter   = 2 * time.Second
	sheetOutline = 6 // the moment's tile's outline, in pixels
)

var sheetMoment = color.RGBA{0xe5, 0x39, 0x35, 0xff}

// sheetHow tells a reader (Claude, a coding agent) how to read a sheet.
const sheetHow = `An issue's sheet (issue-NN-sheet.jpg) is one picture of up to 15 frames over time, read left to right, ` +
	`top to bottom, from 5 s before the issue to 2 s after it; each frame is labelled with its number and its time ` +
	`from the moment ("7  -1.2 s"), and the outlined one is when the issue was said or marked. Look at the frames in ` +
	`order to see what moved, flickered, jumped or changed: an animation or a transition that went wrong shows ` +
	`there. issue-NN-moment.jpg is the outlined frame at full size.`

// sheetFrame is one frame for a sheet: a JPEG and its time from the moment.
type sheetFrame struct {
	jpg []byte
	off time.Duration
}

// sheetNames are issue n's sheet and moment files in shots/.
func sheetNames(n int) (sheet, moment string) {
	return fmt.Sprintf("issue-%02d-sheet.jpg", n), fmt.Sprintf("issue-%02d-moment.jpg", n)
}

// sheetPick chooses the frames of a sheet among frames at offs (from the moment, in order): those within
// -sheetBefore … +sheetAfter, at most sheetMost spread evenly, always with the one nearest the moment. It answers
// their indexes in offs, in order, and which of them is the moment (-1: none in the window).
func sheetPick(offs []time.Duration) (picked []int, moment int) {
	var in []int
	for i, o := range offs {
		if o >= -sheetBefore && o <= sheetAfter {
			in = append(in, i)
		}
	}
	if len(in) == 0 {
		return nil, -1
	}
	near := in[0]
	for _, i := range in {
		if abs64(offs[i]) < abs64(offs[near]) {
			near = i
		}
	}
	if len(in) > sheetMost {
		sel := make([]int, 0, sheetMost)
		for k := range sheetMost {
			sel = append(sel, in[k*(len(in)-1)/(sheetMost-1)])
		}
		// the moment's frame takes the place of the chosen one nearest it
		best := 0
		for k, i := range sel {
			if abs64(offs[i]-offs[near]) < abs64(offs[sel[best]]-offs[near]) {
				best = k
			}
		}
		sel[best] = near
		in = sel
	}
	for k, i := range in {
		if i == near {
			moment = k
		}
	}
	return in, moment
}

func abs64(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// sheetLabel is a tile's label: its number and its time from the moment, "7  -1.2 s".
func sheetLabel(n int, off time.Duration) string {
	sign := "+"
	if off < 0 {
		sign = "-"
	}
	t := abs64(off).Round(100 * time.Millisecond)
	if t == 0 {
		sign = ""
	}
	return fmt.Sprintf("%d  %s%d.%d s", n, sign, int(t/time.Second), int(t%time.Second/(100*time.Millisecond)))
}

// sheetTileAt is the top left corner of tile i on a sheet.
func sheetTileAt(i int) image.Point {
	tw, th := notesTileW+notesSheetGap, notesTileH+notesLabelH+notesSheetGap
	return image.Pt(notesSheetGap+i%sheetCols*tw, notesSheetGap+i/sheetCols*th)
}

// sheetCompose makes the sheet of frames (at most sheetMost; moment: the index of the moment's, -1 none). A frame that
// can't be read is a dark tile with its label.
func sheetCompose(frames []sheetFrame, moment int) *image.RGBA {
	frames = frames[:min(len(frames), sheetMost)]
	rows := max(1, (len(frames)+sheetCols-1)/sheetCols)
	// as wide as its frames: a still screen leaves one or two, not a row of empty space
	cols := max(1, min(len(frames), sheetCols))
	tw, th := notesTileW+notesSheetGap, notesTileH+notesLabelH+notesSheetGap
	sheet := image.NewRGBA(image.Rect(0, 0, notesSheetGap+cols*tw, notesSheetGap+rows*th))
	draw.Draw(sheet, sheet.Rect, &image.Uniform{notesSheetBg}, image.Point{}, draw.Src)
	for i, f := range frames {
		img, err := sheetDecode(f.jpg)
		if err != nil {
			img = image.NewRGBA(image.Rect(0, 0, 16, 9))
		}
		label := sheetLabel(i+1, f.off)
		if len(frames) == 1 {
			// alike frames are dropped, so one frame means the screen didn't change in the whole window
			label = fmt.Sprintf("1  still -%d s to +%d s", int(sheetBefore/time.Second), int(sheetAfter/time.Second))
		}
		t := notesTile(img, label)
		at := sheetTileAt(i)
		draw.Draw(sheet, t.Rect.Add(at), t, image.Point{}, draw.Src)
		if i == moment {
			r := t.Rect.Add(at).Inset(-sheetOutline / 2)
			for k := range sheetOutline {
				o := r.Inset(k - sheetOutline/2)
				draw.Draw(sheet, image.Rect(o.Min.X, o.Min.Y, o.Max.X, o.Min.Y+1), &image.Uniform{sheetMoment}, image.Point{}, draw.Src)
				draw.Draw(sheet, image.Rect(o.Min.X, o.Max.Y-1, o.Max.X, o.Max.Y), &image.Uniform{sheetMoment}, image.Point{}, draw.Src)
				draw.Draw(sheet, image.Rect(o.Min.X, o.Min.Y, o.Min.X+1, o.Max.Y), &image.Uniform{sheetMoment}, image.Point{}, draw.Src)
				draw.Draw(sheet, image.Rect(o.Max.X-1, o.Min.Y, o.Max.X, o.Max.Y), &image.Uniform{sheetMoment}, image.Point{}, draw.Src)
			}
		}
	}
	return sheet
}

func sheetDecode(b []byte) (*image.RGBA, error) {
	src, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	bd := src.Bounds()
	if bd.Dx() < 1 || bd.Dy() < 1 {
		return nil, fmt.Errorf("an empty picture")
	}
	img := image.NewRGBA(image.Rect(0, 0, bd.Dx(), bd.Dy()))
	draw.Draw(img, img.Rect, src, bd.Min, draw.Src)
	return img, nil
}

// sheetWrite composes the sheet of frames and writes it as a JPEG at p (through a hidden file).
func sheetWrite(p string, frames []sheetFrame, moment int) error {
	var b bytes.Buffer
	w := bufio.NewWriter(&b)
	if err := jpeg.Encode(w, sheetCompose(frames, moment), &jpeg.Options{Quality: 85}); err != nil {
		return err
	}
	w.Flush()
	return writeFileAtomic(p, b.Bytes())
}

// sheetSave writes issue n's sheet and moment frame into shots/ of dir: their names ("" for what wasn't written).
func sheetSave(dir string, n int, frames []sheetFrame, moment int) (sheet, momentName string) {
	if len(frames) == 0 {
		return "", ""
	}
	sn, mn := sheetNames(n)
	shots := dir + string(os.PathSeparator) + recShotsDir
	if err := os.MkdirAll(shots, 0o700); err != nil {
		return "", ""
	}
	if err := sheetWrite(shots+string(os.PathSeparator)+sn, frames, moment); err != nil {
		logf("voice: couldn't save an issue's sheet: %v", recErr(err))
	} else {
		sheet = sn
	}
	if moment >= 0 && moment < len(frames) {
		if err := writeFileAtomic(shots+string(os.PathSeparator)+mn, frames[moment].jpg); err != nil {
			logf("voice: couldn't save an issue's moment: %v", recErr(err))
		} else {
			momentName = mn
		}
	}
	return sheet, momentName
}
