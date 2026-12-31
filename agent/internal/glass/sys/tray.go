// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	"image/png"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/glass/core"
)

// Other programs' icons in the notification area. Explorer remembers in the registry every icon it ever showed; which of them are there now,
// it says itself. Nothing of this is kept.

// trayEntry is one icon Explorer remembers, with what it is now.
type trayEntry struct {
	id      string // Explorer's own number for it
	exe     string // whose it is, resolved
	tip     string // what it said when Explorer first saw it
	png     []byte
	running bool   // its program runs
	there   bool   // Explorer has the icon now
	live    bool   // it stands on the taskbar, so that it can be clicked through UI Automation
	liveTip string // what it says now
}

// trayIcon is what the page shows of one, and whether a click gets through.
type trayIcon struct {
	core.TrayItem
	live bool
}

const (
	traySome    = "Some of these open in Windows' own taskbar"
	trayOnly    = "These open in Windows' own taskbar"
	trayNone    = "No other program has an icon there"
	trayUnknown = "This Windows doesn't say which icons there are. They are in its own taskbar"
)

// knownPath resolves the folder that Explorer writes as a GUID at the start of a path.
func knownPath(p string, folder func(guid string) string) string {
	if !strings.HasPrefix(p, "{") {
		return p
	}
	end := strings.IndexByte(p, '}')
	if end < 0 {
		return p
	}
	dir := folder(p[:end+1])
	if dir == "" {
		return ""
	}
	return strings.TrimRight(dir, `\`) + p[end+1:]
}

// trayRanks is the order in which Explorer shows the icons: their numbers, eight bytes each.
func trayRanks(blob []byte) map[string]int {
	at := map[string]int{}
	for ; len(blob) >= 8; blob = blob[8:] {
		at[strconv.FormatUint(binary.LittleEndian.Uint64(blob), 10)] = len(at) + 1
	}
	return at
}

// trayItems are the icons to show: those of programs that run and have theirs there now, without our own (self is our exe), the ones
// that a click reaches first, else in Explorer's order. name names a program.
func trayItems(in []trayEntry, order map[string]int, self string, name func(exe string) string) (out []trayIcon, why string) {
	explorer := func(e trayEntry) bool { return strings.EqualFold(base(e.exe), "explorer.exe") }
	shown := func(e trayEntry) bool { return e.there }
	if !slices.ContainsFunc(in, shown) { // Explorer doesn't say: whose program runs may have one. Explorer itself always runs
		shown = func(e trayEntry) bool { return e.running && !explorer(e) }
	}
	list := make([]trayEntry, 0, 16)
	for _, e := range in {
		if shown(e) && e.exe != "" && !strings.EqualFold(e.exe, self) {
			list = append(list, e)
		}
	}
	rank := func(e trayEntry) int {
		n := order[e.id]
		if n == 0 {
			n = 1 << 20
		}
		if !e.live {
			n += 1 << 21
		}
		return n
	}
	slices.SortStableFunc(list, func(a, b trayEntry) int { return rank(a) - rank(b) })
	live := 0
	for _, e := range list {
		n := firstLine(e.liveTip)
		if n == "" && explorer(e) { // its icons are Windows' own, each for something else
			n = firstLine(e.tip)
		}
		if n == "" {
			n = name(e.exe)
		}
		if e.live {
			live++
		}
		out = append(out, trayIcon{core.TrayItem{ID: "tray:" + e.id, Name: clip(n, 80), Icon: pngImage(e.png), CanMenu: e.live}, e.live})
	}
	switch {
	case len(out) == 0:
		why = trayNone
	case live == 0:
		why = trayOnly
	case live < len(out):
		why = traySome
	}
	return out, why
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}

const mostTrayPx = 256

// pngImage is a picture Explorer kept of an icon; nil when it can't be read.
func pngImage(b []byte) *core.Image {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > mostTrayPx || c.Height > mostTrayPx {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	m := image.NewRGBA(image.Rect(0, 0, c.Width, c.Height)) // premultiplied, as the shell wants it
	draw.Draw(m, m.Bounds(), src, src.Bounds().Min, draw.Src)
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+2] = m.Pix[i+2], m.Pix[i]
	}
	sum := fnv.New64a()
	sum.Write(m.Pix)
	return &core.Image{Key: fmt.Sprintf("tray:%dx%d:%x", c.Width, c.Height, sum.Sum64()), W: c.Width, H: c.Height, Pix: m.Pix}
}
