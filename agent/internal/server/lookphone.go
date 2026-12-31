// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"image"
	"os"
	"path/filepath"
	"time"

	"orbit/internal/config"
	"orbit/internal/iphone"
)

// An iPhone's app can't read its wallpaper, so this computer asks the phone itself, when the phone trusts it (package
// iphone). What it finds is kept as if it had been chosen (PROTOCOL 69.1), so the other PCs and the phone show it too. One
// chosen by hand stays; "Remove wallpaper" on one found here turns this off for that phone (config.DeviceLook.WallpaperFrom).

// phoneWallEvery: the Home Screen is a few MB over Wi-Fi each time.
const phoneWallEvery = 15 * time.Minute

type phoneSource struct {
	tablet bool
	read   func(ctx context.Context) ([]byte, error)
}

// lookPhones lists the reachable phones that trust this computer (a variable for tests).
var lookPhones = func(ctx context.Context) (out []phoneSource) {
	for _, p := range iphone.Phones(ctx) {
		out = append(out, phoneSource{p.Tablet, p.HomeScreen})
	}
	return out
}

func (s *Server) watchPhoneWallpaper(ctx context.Context) {
	if s.opt.Demo {
		return
	}
	wait := 20 * time.Second // the phones have reported by then
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = phoneWallEvery
		if !s.paused() {
			s.checkPhoneWallpapers(ctx)
		}
	}
}

// followsPhone: the wallpaper kept was read from the phone, by this or another PC, or there is none yet. So every PC the phone
// trusts keeps it up to date, whichever is on; sameScreen keeps two of them from taking turns.
func followsPhone(l config.DeviceLook) bool {
	return l.WallpaperFrom == "phone" || l.WallpaperFrom == "" && l.Wallpaper == ""
}

func (s *Server) checkPhoneWallpapers(ctx context.Context) {
	c := s.cfg.Get()
	for _, kind := range []string{"phone", "tablet"} {
		// Nothing tells which phone in Orbithread is which one in Finder. With one of each kind there is no doubt.
		var ids []string
		for _, d := range s.reg.Snapshot(false) {
			if d.OS == "ios" && d.Kind == kind && d.Source == "report" {
				ids = append(ids, d.ID)
			}
		}
		if len(ids) != 1 || !followsPhone(c.Looks[ids[0]]) {
			continue
		}
		var found []phoneSource
		for _, p := range lookPhones(ctx) {
			if p.tablet == (kind == "tablet") {
				found = append(found, p)
			}
		}
		if len(found) != 1 {
			continue
		}
		data, err := found[0].read(ctx)
		if err == nil {
			err = s.keepPhoneWallpaper(ids[0], data)
		}
		if err != nil {
			logf("look: the iPhone's wallpaper: %v", withoutPath(err))
		}
	}
}

func (s *Server) keepPhoneWallpaper(device string, data []byte) error {
	st := s.lookSt()
	st.work.Lock()
	defer st.work.Unlock()
	img, err := lookImage(data, false)
	if err != nil {
		return err
	}
	if own := s.cfg.Get().Looks[device].Wallpaper; config.ValidLookPicture(own) {
		// A badge or the weather changes the picture all day. Only another wallpaper is worth sending to every device.
		if old, err := os.ReadFile(filepath.Join(s.lookDir(), own)); err == nil && sameScreen(old, img) {
			return nil
		}
	}
	id, err := s.saveLookPicture(img, false)
	if err != nil {
		return err
	}
	defer s.cleanLookPictures()
	_, err = s.cfg.Update(func(c *config.Config) error {
		if l := c.Looks[device]; followsPhone(l) { // chosen by hand meanwhile: that one stays
			l = l.Changed(s.opt.Now())
			l.Wallpaper, l.WallpaperAt, l.WallpaperFrom = id, l.At, "phone"
			c.SetLook(device, l)
		}
		return nil
	})
	if err == nil {
		s.devicesChanged()
		logf("look: the iPhone's wallpaper is new")
	}
	return err
}

// sameScreen compares two Home Screens in coarse blocks: an icon or a widget is a few of them, a wallpaper most.
func sameScreen(a, b []byte) bool {
	const cols, rows = 12, 26
	blocks := func(data []byte) (out [cols * rows][3]int, ok bool) {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return out, false
		}
		r := img.Bounds()
		for i := range out {
			const n = 4 // samples each way
			for j := range n * n {
				x := r.Min.X + (i%cols*n+j%n)*r.Dx()/(cols*n)
				y := r.Min.Y + (i/cols*n+j/n)*r.Dy()/(rows*n)
				cr, cg, cb, _ := img.At(x, y).RGBA()
				out[i][0] += int(cr >> 8)
				out[i][1] += int(cg >> 8)
				out[i][2] += int(cb >> 8)
			}
			for k := range out[i] {
				out[i][k] /= n * n
			}
		}
		return out, true
	}
	x, okX := blocks(a)
	y, okY := blocks(b)
	if !okX || !okY {
		return false
	}
	changed := 0
	for i := range x {
		for k := range x[i] {
			if d := x[i][k] - y[i][k]; d > 24 || d < -24 {
				changed++
				break
			}
		}
	}
	return changed*3 < len(x)
}
