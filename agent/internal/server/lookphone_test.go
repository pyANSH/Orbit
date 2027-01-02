// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

func TestSameScreen(t *testing.T) {
	screen := func(c color.RGBA, badge int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 368, 800))
		for i := range 368 * 800 {
			img.SetRGBA(i%368, i/368, c)
		}
		for i := range badge * badge {
			img.SetRGBA(40+i%badge, 60+i/badge, color.RGBA{255, 0, 0, 255})
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		out, err := lookImage(b.Bytes(), false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	green, blue := color.RGBA{30, 90, 40, 255}, color.RGBA{30, 60, 160, 255}
	if !sameScreen(screen(green, 0), screen(green, 90)) {
		t.Error("a new widget counts as a new wallpaper")
	}
	if sameScreen(screen(green, 0), screen(blue, 0)) {
		t.Error("another wallpaper isn't noticed")
	}
}

func TestPhoneWallpaperYieldsToChoice(t *testing.T) {
	for _, c := range []struct {
		l    config.DeviceLook
		want bool
	}{
		{config.DeviceLook{}, true},
		{config.DeviceLook{Wallpaper: "ab", WallpaperFrom: "phone"}, true},
		{config.DeviceLook{Wallpaper: "ab"}, false},
		{config.DeviceLook{WallpaperFrom: "off"}, false},
	} {
		if followsPhone(c.l) != c.want {
			t.Errorf("%+v", c.l)
		}
	}
	if from := wallpaperFrom(config.DeviceLook{WallpaperFrom: "phone"}, ""); from != "off" {
		t.Errorf("removing a found one: %q", from)
	}
	if from := wallpaperFrom(config.DeviceLook{WallpaperFrom: "off"}, "cd") + wallpaperFrom(config.DeviceLook{Wallpaper: "cd"}, ""); from != "" {
		t.Errorf("choosing, then removing, starts it again: %q", from)
	}
}

// A PC goes on reading a wallpaper another one read from the phone, and stops when it was removed there.
func TestPhoneWallpaperBetweenPCs(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	look := func(m int, id, from string) model.Look {
		return model.Look{Wallpaper: id, WallpaperAt: model.LookTime(at(m)), WallpaperFrom: from, At: model.LookTime(at(m))}
	}
	var c config.Config
	take := func(l model.Look) config.DeviceLook {
		t.Helper()
		next, ok := takenLook(c, "ios-1", l, at(9))
		if !ok {
			t.Fatalf("%+v isn't taken", l)
		}
		c.SetLook("ios-1", next)
		return next
	}
	if !followsPhone(take(look(1, "aa", "phone"))) {
		t.Error("another PC's find is never updated here")
	}
	if followsPhone(take(look(2, "", "off"))) {
		t.Error("removed there, read again here")
	}
	if followsPhone(take(look(3, "bb", ""))) {
		t.Error("chosen there, replaced here")
	}
	if !followsPhone(take(look(3, "bb", "phone"))) {
		t.Error("the same one, now known to be the phone's, isn't followed")
	}
	if _, ok := takenLook(c, "ios-1", look(3, "bb", "phone"), at(9)); ok {
		t.Error("the same look is taken again and again")
	}
}
