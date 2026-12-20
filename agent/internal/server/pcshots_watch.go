// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	"strings"
	"sync"
	"time"
)

// The pure parts of PC screenshots (PROTOCOL 31.1): following a screenshots folder from one listing to the next,
// the 10-minute dedupe and the clipboard debounce. pcshots.go runs them.

// shotEntry is one file of a listing (regular files only; the caller leaves out folders and links).
type shotEntry struct {
	Name string
	Size int64
	Mod  time.Time
}

// shotScan follows one screenshots folder.
type shotScan struct {
	started bool
	known   map[string]bool      // names there at the first listing, or already handled
	pending map[string]shotEntry // new names waiting for their size and time to settle
}

// step takes the folder's files now and returns the names of new screenshots that are complete: not there at the
// first listing, the same size and time as at the previous step (written out), not empty, and modified at most
// maxAge before now (a file copied or restored into the folder isn't a new screenshot).
func (sc *shotScan) step(files []shotEntry, now time.Time, maxAge time.Duration) []string {
	if !sc.started {
		sc.started = true
		sc.known, sc.pending = map[string]bool{}, map[string]shotEntry{}
		for _, f := range files {
			sc.known[f.Name] = true
		}
		return nil
	}
	here := make(map[string]bool, len(files))
	var out []string
	for _, f := range files {
		here[f.Name] = true
		if sc.known[f.Name] {
			continue
		}
		p, waiting := sc.pending[f.Name]
		if !waiting || p.Size != f.Size || !p.Mod.Equal(f.Mod) || f.Size == 0 {
			sc.pending[f.Name] = f
			continue
		}
		delete(sc.pending, f.Name)
		sc.known[f.Name] = true
		if age := now.Sub(f.Mod); age <= maxAge && age >= -maxAge {
			out = append(out, f.Name)
		}
	}
	for n := range sc.known {
		if !here[n] {
			delete(sc.known, n) // deleted: the same name later is a new screenshot
		}
	}
	for n := range sc.pending {
		if !here[n] {
			delete(sc.pending, n)
		}
	}
	return out
}

// shotDedupe remembers what was sent for a while (a snip both saved and copied goes once).
type shotDedupe struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

const maxDedupe = 2048 // screenshots × targets

// first records key and reports whether it wasn't seen within ttl before now.
func (d *shotDedupe) first(key string, now time.Time, ttl time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen == nil {
		d.seen = map[string]time.Time{}
	}
	for k, t := range d.seen {
		if now.Sub(t) >= ttl {
			delete(d.seen, k)
		}
	}
	if t, ok := d.seen[key]; ok && now.Sub(t) < ttl {
		return false
	}
	if len(d.seen) >= maxDedupe {
		d.seen = map[string]time.Time{}
	}
	d.seen[key] = now
	return true
}

// pixelKey is the dedupe key of an image: SHA-256 of its size and RGB pixels (alpha left out), so the PNG the
// Snipping Tool saves and the bitmap it copies match although their bytes differ.
func pixelKey(img image.Image) string {
	b := img.Bounds()
	h := sha256.New()
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:], uint32(b.Dx()))
	binary.BigEndian.PutUint32(hdr[4:], uint32(b.Dy()))
	h.Write(hdr[:])
	row := make([]byte, 0, b.Dx()*3)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row = row[:0]
		switch m := img.(type) {
		case *image.RGBA:
			p := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < b.Dx(); x++ {
				row = append(row, p[x*4], p[x*4+1], p[x*4+2])
			}
		case *image.NRGBA:
			p := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < b.Dx(); x++ {
				row = append(row, p[x*4], p[x*4+1], p[x*4+2])
			}
		default:
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				row = append(row, byte(r>>8), byte(g>>8), byte(bl>>8))
			}
		}
		h.Write(row)
	}
	return "px:" + hex.EncodeToString(h.Sum(nil))
}

// shotExt: the extensions a PC screenshot file may have (PNG; JPEG on macOS when the user changed the format).
func shotExt(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".png") || strings.HasSuffix(n, ".jpg") || strings.HasSuffix(n, ".jpeg")
}

// pcShotName is the name a clipboard screenshot gets: "Screenshot 2026-11-05 013210.png".
func pcShotName(now time.Time) string {
	return "Screenshot " + now.Local().Format("2006-01-02 150405") + ".png"
}
