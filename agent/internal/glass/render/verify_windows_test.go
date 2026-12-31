// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

type quietLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *quietLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *quietLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// Everything of the user's that has a name or a text is open once in every style, and every click on it fails with its name in the
// error: the log and the files of the shell know none of it.
func TestNothingPersonalIsKept(t *testing.T) {
	const secret = "Zq7secret"
	ownPointer(t, -9000, -9000)
	out := &quietLog{}
	was := log.Writer()
	log.SetOutput(out)
	defer log.SetOutput(was)

	st := quietDemo()
	for i := range st.Apps {
		st.Apps[i].Name = secret + "-app"
	}
	for i := range st.Windows {
		st.Windows[i].Title = secret + "-title"
	}
	for i := range st.Notices {
		st.Notices[i].Title, st.Notices[i].Text = secret+"-notice", secret+"-text"
	}
	for i := range st.Wifi.Nets {
		st.Wifi.Nets[i].Name = secret + "-net"
	}
	for i := range st.Bluetooth {
		st.Bluetooth[i].Name = secret + "-device"
	}
	for i := range st.Outputs {
		st.Outputs[i].Name = secret + "-output"
	}
	for i := range st.Tray {
		st.Tray[i].Name = secret + "-tip"
	}
	dir := t.TempDir()
	for _, style := range core.Styles()[1:] {
		h := &failingHost{&fakeHost{st: st}, errors.New("no way to " + secret)}
		s, err := Open(Options{Settings: core.Settings{Style: style, Dir: dir}, Scene: scene.Build, Host: h})
		if err != nil {
			t.Fatal(err)
		}
		s.wait(func() { s.measuring++; s.full = false; s.update() })
		for _, panel := range []string{core.PanelActions, core.KeyPanel(style, core.KeyNotices), core.PanelTray, core.PanelLauncher, core.PanelHub} {
			for _, page := range []string{"", core.PageWifi, core.PageBluetooth, core.PageSound} {
				if page != "" && panel != core.PanelActions {
					continue
				}
				s.wait(func() {
					s.desk.closeAll()
					s.toggle(panel)
					s.act(core.Action{Kind: "page", ID: page})
				})
			}
		}
		acts := []core.Action{{Kind: "app", ID: st.Apps[0].ID}, {Kind: "window", ID: fmt.Sprint(st.Windows[0].HWND)}, {Kind: "notice", ID: st.Notices[0].ID},
			{Kind: "wifi", ID: st.Wifi.Nets[0].ID, Arg: "connect"}, {Kind: "btDevice", ID: st.Bluetooth[0].ID}, {Kind: "output", ID: st.Outputs[0].ID}, {Kind: "tray", ID: st.Tray[0].ID}}
		for _, a := range acts {
			s.wait(func() { s.act(a) })
			eventually(t, a.Kind+" is tried", h.did(a))
			eventually(t, a.Kind+" says why, on the screen only", func() (ok bool) {
				s.wait(func() { ok = strings.Contains(s.desk.Say, secret); s.desk.Say = "" })
				return ok
			})
		}
		s.Close()
	}
	if n := strings.Count(out.String(), "glass: "); n < 7*4 {
		t.Errorf("only %d lines: the failures aren't logged", n)
	}
	if strings.Contains(out.String(), secret) {
		t.Error("the log holds a name")
	}
	files := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(p)
		if bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds a name", d.Name())
		}
		return err
	})
	if err != nil || files == 0 {
		t.Errorf("%d files: %v", files, err)
	}
}

// Style B's tabs go on to their whole size and place when they are sent back in the middle of coming and called again, at every scale and rest, and when
// the scale changes at that very moment.
func TestBarWholeAfterInterruption(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for _, rest := range core.Rests() {
		s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, quietDemo())
		var env screenEnv
		s.wait(func() {
			env = s.env
			s.readGeo = func() geometry { return env.geometry() }
			s.readEnv = func(bool) screenEnv { return env }
		})
		first := env.dpi
		for _, dpi := range []uint32{120, 144, 96, first} {
			s.wait(func() { s.callIn(false) })
			time.Sleep(40 * time.Millisecond)
			s.wait(func() { s.desk.Called = false; s.update() })
			time.Sleep(30 * time.Millisecond)
			s.wait(func() {
				s.callIn(false)
				env.dpi = dpi // while it grows
				procSendMessageW.Call(s.ctl, wmDpiChanged, 0, 0)
			})
			for _, open := range []string{"", core.PanelActions, core.PanelLauncher, core.PanelIsland, core.PanelTray} {
				if open != "" {
					s.wait(func() { s.desk.closeAll(); s.toggle(open) })
				}
				what := fmt.Sprintf("rest %s, %d dpi, open %q", rest, dpi, open)
				var left, right, want float64
				eventually(t, what+": the whole bar", func() (ok bool) {
					s.wait(func() {
						f := s.surfaces["bar"]
						if s.astray || s.env.dpi != dpi || f == nil || f.gone != 0 || open != "" && !s.shown(open) {
							return
						}
						k := float64(dpi) / 96
						want = 14 * k
						if w := float64(env.mon.r-env.mon.l) / k; (rest == core.RestSmall || rest == core.RestAlways) && w >= 1200 {
							want = 150 * k // free for the buttons of a maximised window
						}
						left, right = tabEnds(s)
						_, y := f.st.top.pos.goal()
						_, high := f.st.top.size.goal()
						ok = math.Abs(left-14*k) <= 1 && math.Abs(right-want) <= 2 && y == 0 && high == math.Round(40*k) && s.shown("island") && s.allStand()
					})
					return ok
				})
				if t.Failed() {
					t.Fatalf("%s: %v px from the left, %v from the right, want %v", what, left, right, want)
				}
			}
			s.wait(func() { s.desk.closeAll(); s.desk.Called = false; s.update() })
		}
		s.Close()
	}
}
