// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
)

// The user's style while a test has others set. A test that is ended from outside, or runs out of time, puts nothing back; the next one does,
// by this note. It is written before anything changes, and goes only when the user's style is seen in the file again, or another one that no test
// has set: then the user has chosen since.
type keptStyle struct {
	Was  *string  `json:"was"`
	Sets []string `json:"sets"`          // all that the tests have set
	Set  string   `json:"set,omitempty"` // of notes from before there was sets: the last one
}

// keptPath is away from the folder of the exe under test, which is cleaned now and then.
func keptPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "orbit-shell-test", "glass-style-before.json")
}

func readNote(path string) (k keptStyle, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return k, err
	}
	if err = json.Unmarshal(b, &k); err == nil && (k.Was == nil || !core.ValidStyle(*k.Was) && *k.Was != "") {
		err = errors.New("it names no style")
	}
	if err != nil {
		return k, fmt.Errorf("the note of the user's glass style, %s, can't be read: %w. Set the style by hand and delete the note", path, err)
	}
	if k.Set != "" && k.Set != *k.Was {
		k.Sets = append(k.Sets, k.Set)
	}
	k.Set = ""
	return k, nil
}

// note writes down that s is about to be set. A note that has another style of the user's than this test knows of stays as it is.
func (p *product) note(s string) error {
	k, err := readNote(p.kept)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		k = keptStyle{Was: &p.was}
	case err != nil:
		return err
	case *k.Was != p.was:
		return fmt.Errorf("another test's note is there: the user's glass style is %q, not %q", *k.Was, p.was)
	}
	if s != p.was && !slices.Contains(k.Sets, s) {
		k.Sets = append(k.Sets, s)
	}
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.kept), 0o755); err != nil {
		return err
	}
	tmp := p.kept + ".new" // a note that is cut off in the middle would be none
	if err := writeSynced(tmp, b); err != nil {
		return err
	}
	return os.Rename(tmp, p.kept)
}

// stillKept is the user's style, if a test left its own in the file. A note that isn't needed any more goes.
func (p *product) stillKept() (was string, ok bool, err error) {
	k, err := readNote(p.kept)
	if errors.Is(err, fs.ErrNotExist) && p.keptOnce != "" { // where it was at first
		if k, err = readNote(p.keptOnce); err == nil {
			if err = os.MkdirAll(filepath.Dir(p.kept), 0o755); err == nil {
				b, _ := json.Marshal(k)
				if err = writeSynced(p.kept, b); err == nil {
					err = os.Remove(p.keptOnce)
				}
			}
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	now, err := p.styleNow()
	if err != nil {
		return "", false, err
	}
	if now != *k.Was && slices.Contains(k.Sets, now) {
		return *k.Was, true, nil
	}
	return "", false, os.Remove(p.kept)
}

func (p *product) left() (was string, ok bool) {
	p.t.Helper()
	was, ok, err := p.stillKept()
	if err != nil {
		p.t.Fatal(err)
	}
	return was, ok
}

// putBack sets the user's style, and forgets it when the file has it. No Orbithread may run meanwhile: it could write its own over it.
func (p *product) putBack() error {
	if err := p.trySetStyle(p.was); err != nil {
		return err
	}
	if now, err := p.styleNow(); err != nil {
		return err
	} else if now != p.was {
		return fmt.Errorf("the glass style is %q, not the user's %q again: the next test puts it right", now, p.was)
	}
	return os.Remove(p.kept)
}

// The user's style comes back also after a test that was ended in the middle, and never over a choice of the user's.
func TestStyleIsKept(t *testing.T) {
	dir := t.TempDir()
	p := &product{t: t, config: filepath.Join(dir, "config.json"), kept: filepath.Join(dir, "before.json")}
	write := func(style string) {
		if err := os.WriteFile(p.config, []byte(`{"name": "x", "glassShell": {"style": "`+style+`", "rest": "notch"}, "last": 1}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("rail")
	p.was = p.style()
	p.setStyle("off")
	p.setStyle("bar") // and here the time is up
	next := &product{t: t, config: p.config, kept: p.kept}
	if was, ok := next.left(); !ok || was != "rail" {
		t.Fatalf("the next test finds %q, %v", was, ok)
	}
	next.was = "rail"
	next.giveBack()
	if _, ok := next.left(); ok || next.style() != "rail" {
		t.Errorf("given back it is %q, and still to be put right: %v", next.style(), ok)
	}
	if _, err := os.Stat(p.kept); err == nil {
		t.Error("the note stays")
	}
	p.setStyle("bar")
	write("hub") // the user chose another one since
	if was, ok := next.left(); ok {
		t.Errorf("%q would come over the user's own choice", was)
	}
	if _, err := os.Stat(p.kept); err == nil {
		t.Error("the note stays, though the user has chosen")
	}
	p.setStyle("float")
	write("rail") // put right by hand
	if _, ok := next.left(); ok {
		t.Error("it is as it was, and would be set again")
	}
	write("float") // and later the user takes the very style that the test had set
	if was, ok := next.left(); ok {
		t.Errorf("a stale note brings %q back over the user's choice", was)
	}
}

// The note itself: written first, never cut off, never overwritten by another test, and said when it can't be read.
func TestKeptNote(t *testing.T) {
	type place struct {
		*product
		write func(style string)
	}
	begin := func(t *testing.T, style string) place {
		dir := t.TempDir()
		p := place{product: &product{t: t, config: filepath.Join(dir, "config.json"), kept: filepath.Join(dir, "notes", "before.json"), keptOnce: filepath.Join(dir, "exe", "before.json")}}
		p.write = func(style string) {
			if err := os.WriteFile(p.config, []byte(`{"glassShell": {"style": "`+style+`"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		p.write(style)
		return p
	}
	there := func(p place) bool { _, err := os.Stat(p.kept); return err == nil }
	finds := func(t *testing.T, p place, want string) { // what the next test finds; "" nothing to put right
		t.Helper()
		next := &product{t: t, config: p.config, kept: p.kept, keptOnce: p.keptOnce}
		was, ok, err := next.stillKept()
		if err != nil || ok != (want != "") || was != want {
			t.Errorf("the next test finds %q, %v, %v, want %q", was, ok, err, want)
		}
		if there(p) != ok {
			t.Errorf("the note is there: %v", there(p))
		}
	}
	t.Run("noted before anything changes", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		if k, err := readNote(p.kept); err != nil || *k.Was != "rail" || len(k.Sets) != 0 {
			t.Errorf("%+v, %v", k, err)
		}
		finds(t, p, "")
	})
	t.Run("ended between the note and the change", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		if err := p.note("bar"); err != nil {
			t.Fatal(err)
		}
		finds(t, p, "") // the file was never changed
	})
	t.Run("ended between the second note and its change", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		p.setStyle("off")
		if err := p.note("bar"); err != nil {
			t.Fatal(err)
		}
		finds(t, p, "rail") // the file has the style before
	})
	t.Run("given back, and something wrote the test's style again", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		p.setStyle("bar")
		p.setStyle(p.was)
		p.write("bar")
		finds(t, p, "rail")
	})
	t.Run("can't be read", func(t *testing.T) {
		for _, what := range []string{"", "{", `{"set": "bar"}`, `{"was": "neon", "sets": ["bar"]}`} {
			p := begin(t, "bar")
			p.was = "bar"
			if err := os.MkdirAll(filepath.Dir(p.kept), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.kept, []byte(what), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := p.stillKept(); ok || err == nil || !strings.Contains(err.Error(), p.kept) {
				t.Errorf("%q: %v, %v", what, ok, err)
			}
			if err := p.trySetStyle("hub"); err == nil || p.style() != "bar" {
				t.Errorf("%q: over such a note the style is %q, %v", what, p.style(), err)
			}
			if b, _ := os.ReadFile(p.kept); string(b) != what {
				t.Errorf("%q became %q", what, b)
			}
		}
	})
	t.Run("another test's stays", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		p.setStyle("bar")
		second := &product{t: t, config: p.config, kept: p.kept, was: p.style()}
		if err := second.trySetStyle("hub"); err == nil || p.style() != "bar" {
			t.Errorf("a second test sets %q, %v", p.style(), err)
		}
		finds(t, p, "rail")
	})
	t.Run("can't be written", func(t *testing.T) {
		p := begin(t, "rail")
		p.was, p.kept = "rail", filepath.Join(p.config, "before.json") // a file is no folder
		if err := p.trySetStyle("bar"); err == nil || p.style() != "rail" {
			t.Errorf("without a note the style is %q, %v", p.style(), err)
		}
	})
	t.Run("one of an older test, beside its exe", func(t *testing.T) {
		p := begin(t, "bar")
		if err := os.MkdirAll(filepath.Dir(p.keptOnce), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.keptOnce, []byte(`{"was":"rail","set":"bar"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		finds(t, p, "rail")
		if err := os.RemoveAll(filepath.Dir(p.keptOnce)); err != nil { // that folder is cleaned
			t.Fatal(err)
		}
		finds(t, p, "rail")
	})
	t.Run("the user's style given back", func(t *testing.T) {
		p := begin(t, "rail")
		p.keepStyle()
		p.setStyle("bar")
		p.giveBack()
		if there(p) || p.style() != "rail" {
			t.Errorf("the style is %q, the note is there: %v", p.style(), there(p))
		}
	})
}

// Whatever hangs or fails at the end of a test, the user's style is in the file again and Orbithread is started.
func TestAllBackWhenQuitFails(t *testing.T) {
	hangs := errors.New("it hangs")
	fails := func() error { return hangs }
	works := func() error { return nil }
	for name, c := range map[string]struct {
		quit, end func() error
		before    bool // it has failed to quit once
		known     bool // the test knows the user's style
		did       string
		err, note bool
	}{
		"it quits":                    {works, fails, false, true, "quit start", false, false},
		"it doesn't quit":             {fails, works, false, true, "quit end start", true, false},
		"it didn't quit before":       {fails, works, true, true, "end start", true, false},
		"it can't be ended either":    {fails, fails, false, true, "quit end start", true, true},
		"the style isn't known yet":   {fails, works, false, false, "quit end start", true, false},
		"no style, and it can't quit": {fails, fails, false, false, "quit end start", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := &product{t: t, config: filepath.Join(dir, "config.json"), kept: filepath.Join(dir, "before.json")}
			if err := os.WriteFile(p.config, []byte(`{"glassShell": {"style": "off"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			var did []string
			p.by = ways{
				func() error { did = append(did, "quit"); return c.quit() },
				func() error { did = append(did, "end"); return c.end() },
				func() (uint32, error) {
					if s, err := p.styleNow(); err != nil || s != "off" {
						t.Errorf("it is started with the style %q, %v", s, err)
					}
					did = append(did, "start")
					return 7, nil
				},
			}
			p.keepStyle()
			p.setStyle("bar")
			if p.hung.Store(c.before); !c.known {
				p.was = ""
			}
			pid, err := p.allBack()
			if strings.Join(did, " ") != c.did || pid != 7 || (err != nil) != c.err || c.err && !c.before && !errors.Is(err, hangs) {
				t.Errorf("did %v, started %d, %v", did, pid, err)
			}
			if s := p.style(); s != "off" {
				t.Errorf("the user is left with %q", s)
			}
			if _, err := os.Stat(p.kept); (err == nil) != c.note {
				t.Errorf("the note is there: %v", err == nil)
			}
		})
	}

	// A test that ends because it doesn't quit, as t.Fatal in quit does: the cleanup asks no second time, and all of it comes.
	dir := t.TempDir()
	p := &product{t: t, config: filepath.Join(dir, "config.json"), kept: filepath.Join(dir, "before.json")}
	if err := os.WriteFile(p.config, []byte(`{"glassShell": {"style": "off"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	quits, starts := 0, 0
	p.by = ways{func() error { quits++; return hangs }, works, func() (uint32, error) { starts++; return 7, nil }}
	p.keepStyle()
	p.setStyle("bar")
	over := make(chan struct{})
	go func() {
		defer close(over)
		defer p.allBack()
		if p.tryQuit() != nil {
			runtime.Goexit()
		}
	}()
	<-over
	if p.style() != "off" || quits != 1 || starts != 1 {
		t.Errorf("the user is left with %q, asked to quit %d times, started %d times", p.style(), quits, starts)
	}

	// Stuck before anything was changed: there is nothing to put back, and the file stays.
	q := &product{t: t, config: filepath.Join(dir, "config.json"), kept: filepath.Join(dir, "none.json"), by: p.by}
	was, _ := os.ReadFile(q.config)
	q.allBack()
	if now, _ := os.ReadFile(q.config); string(now) != string(was) {
		t.Errorf("%s became %s", was, now)
	}
}

// Only the installed Orbithread is ended, never another program that has its number by then.
func TestEndProcess(t *testing.T) {
	c, ended := sleeper(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pid := uint32(c.Process.Pid)
	if err := endProcess(pid, filepath.Join(filepath.Dir(exe), "Orbit.exe")); err == nil || closes(ended, 200*time.Millisecond) {
		t.Errorf("another program is ended (%v)", err)
	}
	if err := endProcess(pid, strings.ToUpper(exe)); err != nil || !closes(ended, 5*time.Second) {
		t.Errorf("it isn't ended: %v", err)
	}
}
