// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLook(t *testing.T) {
	for _, c := range []struct {
		name  string
		marks string // x: it stuttered
		light bool
	}{
		{"smooth", "....................", false},
		{"one busy moment", ".xx..", false},
		{"too few", "xx", false},
		{"slow from the start", "xxx", true},
		{"slow now and then", ".x..x..x..x..x", false},
		{"fast for long, then the graphics card is busy", "..................................................xxx", true},
	} {
		l := newLook("a")
		told := 0
		for _, m := range c.marks {
			if l.Judge(m == 'x', noon) {
				told++
			}
		}
		if l.Light != c.light || (told == 1) != c.light || told > 1 {
			t.Errorf("%s: %+v, told %d times", c.name, l, told)
		}
	}
}

// Light glass is for a while: then the blur is tried again, later each time it is no better, and soon again after it was good.
func TestLookComesBack(t *testing.T) {
	now := noon
	l := newLook("a")
	busy := func() {
		t.Helper()
		for range lookSlow {
			l.Judge(true, now)
		}
		if !l.Light {
			t.Fatal("not light")
		}
	}
	for i, wait := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute} {
		busy()
		if l.Retry(now.Add(wait - time.Second)) {
			t.Errorf("spell %d is over before %v", i, wait)
		}
		if now = now.Add(wait); !l.Retry(now) || l.Light || l.Seen != 0 || l.Slow() != 0 {
			t.Errorf("after spell %d: %+v", i, l)
		}
	}
	for range lookLast {
		l.Judge(false, now)
	}
	busy()
	if l.Until != now.Add(lookFirst*time.Minute).Unix() {
		t.Errorf("good for a while, and then light for %v", time.Unix(l.Until, 0).Sub(now))
	}
	for range 30 {
		now = now.Add(48 * time.Hour)
		l.Retry(now)
		busy()
	}
	if d := time.Unix(l.Until, 0).Sub(now); d != 24*time.Hour {
		t.Errorf("at most a day, not %v", d)
	}
}

func TestLookIsRemembered(t *testing.T) {
	dir := t.TempDir()
	l := ReadLook(dir, "1920x1080@120")
	if l.Light || l.Seen != 0 || l.Screen != "1920x1080@120" {
		t.Fatalf("new: %+v", l)
	}
	for range 3 {
		l.Judge(true, noon)
	}
	if err := l.Write(dir); err != nil {
		t.Fatal(err)
	}
	if got := ReadLook(dir, "1920x1080@120"); got != l || !got.Light {
		t.Errorf("read back %+v", got)
	}
	if got := ReadLook(dir, "3840x2160@144"); got.Light || got.Seen != 0 {
		t.Errorf("another screen: %+v", got)
	}
	for what, file := range map[string]string{"broken": "{", "judged by the old rule, for good": `{"screen":"1920x1080@120","light":true,"seen":5,"slow":3}`} {
		if err := os.WriteFile(filepath.Join(dir, lookFile), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ReadLook(dir, "1920x1080@120"); got != newLook("1920x1080@120") {
			t.Errorf("%s: %+v", what, got)
		}
	}
	if (Look{Light: true}).Write("") != nil || ReadLook("", "").Light {
		t.Error("without a folder")
	}
}
