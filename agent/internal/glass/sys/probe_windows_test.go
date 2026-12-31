// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/platform"
)

// These ask this PC what it has and change nothing: nothing is scanned, connected, switched or clicked, and only counts and types are
// printed.

func probe(t *testing.T) *windowsPC {
	t.Helper()
	free, err := holdMTA()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(free)
	return &windowsPC{radio: &radios{}, wlan: &wlan{}}
}

func TestProbeWifi(t *testing.T) {
	p := probe(t)
	defer p.radio.close()
	at := time.Now()
	err := p.radio.refresh()
	listed := time.Since(at)
	wifi, bt := p.radio.read()
	w, ok := wlanRadio()
	t.Logf("Windows lists %d radios in %v (error %v); Wi-Fi %+v, Bluetooth %+v; the Wi-Fi service says %+v %v", len(p.radio.list),
		listed.Round(time.Millisecond), err != nil, wifi, bt, w, ok)
	if err == nil && ok && wifi.present != w.present {
		t.Error("the two ways don't agree whether there is Wi-Fi")
	}
	if !wifi.present {
		t.Log("none here")
		return
	}
	p.wlan.follow(true)
	at = time.Now()
	seen := p.networks()
	took := time.Since(at)
	p.wlan.end()
	if p.wlan.h != 0 || p.wlan.users != 0 {
		t.Error("the connection to the Wi-Fi service stays open")
	}
	if p.wlan.follow(true); p.wlan.h != 0 {
		t.Error("it opens again after its end")
	}
	page, by := wifiPage(wifi, seen, "")
	known, on := 0, 0
	for _, n := range page.Nets {
		if n.Known != (by[n.ID].profile != "") {
			t.Error("a click would not work with the profile")
		}
		if n.Bars < 1 || n.Bars > 4 {
			t.Errorf("%d bars", n.Bars)
		}
		if n.Known {
			known++
		}
		if n.Connected {
			on++
		}
	}
	t.Logf("%d reports, %d networks (%d known, %d connected) in %v, ok %v, why %q", len(seen.nets), len(page.Nets), known, on, took.Round(time.Millisecond), page.OK, page.Why)
}

func TestProbeBluetooth(t *testing.T) {
	at := time.Now()
	list, err := probe(t).devices()
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(at)
	kinds, on, charge := map[string]int{}, 0, 0
	for _, d := range list {
		kinds[d.Kind]++
		if d.Connected {
			on++
		}
		if d.Battery >= 0 {
			charge++
		}
		if d.ID == "" || d.Name == "" || d.Battery > 100 {
			t.Error("a device without a name or an ID")
		}
	}
	if len(list) == 0 {
		t.Log("none here")
	}
	t.Logf("%d devices in %v, %d connected, %d say their battery, kinds %v", len(list), took.Round(time.Millisecond), on, charge, kinds)
}

func TestProbeOutputs(t *testing.T) {
	at := time.Now()
	list, err := probe(t).outputs()
	took := time.Since(at)
	if err != nil || len(list) == 0 {
		t.Logf("none here (error %v)", err != nil)
		return
	}
	def, icons := 0, map[string]int{}
	for _, o := range outputList(list) {
		icons[o.Icon]++
		if o.Default {
			def++
		}
	}
	if def > 1 {
		t.Errorf("%d defaults", def)
	}
	t.Logf("%d devices in %v, %d default, icons %v", len(list), took.Round(time.Millisecond), def, icons)
}

// TestProbeTray also shows that Explorer tells of its icons while its taskbar is hidden, and that those on the taskbar offer a click.
func TestProbeTray(t *testing.T) {
	p := probe(t)
	if trayWindow() == 0 {
		t.Log("none here")
		return
	}
	at := time.Now()
	items, why := p.tray()
	took := time.Since(at)
	seen, invokes, matched := 0, 0, 0
	var there, running, guesses int
	err := withLiveIcons(func(live []liveIcon) error {
		seen = len(live)
		for _, l := range live {
			if p, err := l.invoke(); err == nil {
				invokes++
				release(p)
			}
		}
		entries, order, err := trayEntries(live)
		if err != nil {
			return err
		}
		ranked := trayRanks(order)
		for _, e := range entries {
			running++
			if e.there {
				there++
			}
			if e.live {
				matched++
			}
			if ranked[e.id] == 0 {
				guesses++
			}
		}
		return nil
	})
	if err != nil {
		t.Logf("none here: no list of icons (%v)", err != nil)
		return
	}
	pictures, unnamed, live := 0, 0, 0
	for _, i := range items {
		if i.Icon != nil {
			pictures++
		}
		if i.Name == "" {
			unnamed++
		}
		if i.live {
			live++
		}
	}
	t.Logf("locked %v, taskbar shown %v: %d icons in %v, %d with a picture, %d without a name, %d can be clicked (%s)", platform.ScreenLocked(),
		faceOf(trayWindow()).visible, len(items), took.Round(time.Millisecond), pictures, unnamed, live, why)
	t.Logf("%d icons on the taskbar, %d offer a click, %d found again among %d remembered of running programs, %d of those are there now, %d without a place in the order",
		seen, invokes, matched, running, there, guesses)
	if invokes != seen || live > seen {
		t.Error("an icon on the taskbar that can't be clicked")
	}
	if took > 3*time.Second {
		t.Errorf("it takes %v", took)
	}
	if strings.HasPrefix(ownExe(), "{") {
		t.Error("our own program has no path")
	}
	st := time.Now()
	h := readHotspot()
	on, page := p.saver()
	t.Logf("hotspot %+v in %v, energy saver %v, its page is known %v", h, time.Since(st).Round(time.Millisecond), on, page != "")
}

// actions-6: nothing but a listing waits for a listing. Removing a notification used to.
func TestListingHoldsUpNobody(t *testing.T) {
	probe(t)
	noticeMu.Lock() // a listing is under way
	defer noticeMu.Unlock()
	done := make(chan struct{})
	go func() { listenerStatus(); close(done) }() // goes the way of a removal, and changes nothing
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("it waits for the listing")
	}
}

// Pages that open and close leave no handle, window or goroutine behind.
func TestPagesLeaveNothing(t *testing.T) {
	s := live(t)
	const rounds, blocks = 20, 6
	round := func() {
		s.Start(func() {})
		defer s.Stop()
		for _, page := range []string{"bluetooth", "sound", "tray"} { // not Wi-Fi: its opening scans
			_ = s.showPage(page, true)
			time.Sleep(30 * time.Millisecond)
		}
	}
	round()
	before := used()
	for block := 1; ; block++ {
		for range rounds {
			round()
		}
		after := used()
		t.Logf("block %d: before %+v, after %+v", block, before, after)
		if after.goroutines > before.goroutines {
			t.Fatalf("%d goroutines, was %d", after.goroutines, before.goroutines)
		}
		if after.handles-before.handles < rounds/2 && after.user-before.user < 3 && after.gdi-before.gdi < 3 {
			return
		}
		if block == blocks {
			t.Fatal("it grows with every block")
		}
		before = after
	}
}
