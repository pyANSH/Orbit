// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"errors"
	"strings"
	"time"

	"orbit/internal/glass/core"
)

// The pages (Wi-Fi, Bluetooth, sound) and the panel with other programs' icons. Their lists are read only while they are in sight and
// are gone when they close.

// pagePart is what is read for a page.
var pagePart = map[string]part{core.PageWifi: partWifi, core.PageBluetooth: partDevices, core.PageSound: partOutputs, core.PageTray: partTray}

const (
	scanEvery    = 15 * time.Second // Wi-Fi is scanned at the page's opening and then this often
	devicesEvery = 5 * time.Second  // Windows doesn't tell of every Bluetooth device that comes or goes
	trayEvery    = 5 * time.Second  // nor of icons
	outputsAgain = 5 * time.Second  // after a reading that failed
)

// showPage hears from the renderer that a page came into sight or left it. One of the three pages takes the place of another.
func (s *Sys) showPage(id string, on bool) error {
	if id != "" && pagePart[id] == 0 {
		return errors.New("there is no such page")
	}
	s.update(func(f *facts) bool {
		if s.pages == nil {
			return false
		}
		diff := false
		for p := range pagePart {
			gone := p == id && !on || id != core.PageTray && p != core.PageTray && p != id && (on || id == "")
			if s.pages[p] != 0 && gone {
				delete(s.pages, p)
				diff = f.forget(p) || diff
			}
		}
		if on && id != "" && s.pages[id] == 0 {
			s.pageNo++
			s.pages[id] = s.pageNo
			s.opened = time.Now()
			if id == core.PageWifi {
				f.wifiSeen = wifiSeen{scanning: true}
				diff = f.layWifi() || diff
			}
		}
		return diff
	})
	s.pc.watchWifi(s.showing(core.PageWifi) != 0)
	if on && id != "" {
		s.poke(pagePart[id])
	}
	if r := s.run.Load(); r != nil {
		select {
		case r.turn <- struct{}{}:
		default:
		}
	}
	return nil
}

// forget empties the list of a page that closed.
func (f *facts) forget(page string) bool {
	switch page {
	case core.PageWifi:
		f.wifiSeen = wifiSeen{}
		f.nets = nil
		return put(&f.wifiPage, core.WifiList{})
	case core.PageBluetooth:
		a, b := put(&f.devices, nil), put(&f.devicesTold, core.Told{})
		return a || b
	case core.PageSound:
		a, b := put(&f.outputs, nil), put(&f.outputsTold, core.Told{})
		return a || b
	}
	a, b := put(&f.tray, nil), put(&f.trayWhy, "")
	return a || b
}

// layWifi makes the Wi-Fi page out of what is known.
func (f *facts) layWifi() bool {
	page, nets := wifiPage(f.wifi, f.wifiSeen, f.joining)
	f.nets = nets
	return put(&f.wifiPage, page)
}

// showing is the number of the page's present opening; 0 while it is closed.
func (s *Sys) showing(page string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pages[page]
}

// readPage reads for a page that is in sight, and drops the result when that opening is over by then.
func (s *Sys) readPage(page string, read func() func(f *facts) bool) {
	no := s.showing(page)
	if no == 0 {
		return
	}
	do := read()
	s.update(func(f *facts) bool { return s.pages[page] == no && do(f) })
}

func (s *Sys) readWifi() {
	s.readPage(core.PageWifi, func() func(f *facts) bool {
		seen := s.pc.networks()
		return func(f *facts) bool { f.wifiSeen = seen; return f.layWifi() }
	})
}

func (s *Sys) readDevices() {
	s.readPage(core.PageBluetooth, func() func(f *facts) bool {
		list, err := s.pc.devices()
		return func(f *facts) bool { return take(&f.devices, &f.devicesTold, btDevices(list), err, btQuiet) }
	})
}

func (s *Sys) readOutputs() {
	s.readPage(core.PageSound, func() func(f *facts) bool {
		list, err := s.pc.outputs()
		if err != nil { // Windows only tells of changes
			s.pokeWhile(core.PageSound, outputsAgain)
		}
		return func(f *facts) bool { return take(&f.outputs, &f.outputsTold, outputList(list), err, soundQuiet) }
	})
}

// pokeWhile has the page read again after d, if it is still the same opening then.
func (s *Sys) pokeWhile(page string, d time.Duration) {
	r, no := s.run.Load(), s.showing(page)
	if r == nil || no == 0 {
		return
	}
	time.AfterFunc(d, func() {
		if s.showing(page) == no {
			r.poke(pagePart[page])
		}
	})
}

// Why the other two pages have no list. The words are for the page.
const (
	btQuiet    = "Windows doesn't answer about Bluetooth. Its own page may show the devices"
	soundQuiet = "Windows doesn't answer about sound. Its own page may show the outputs"
)

// take puts a list that was read into the facts. When that failed the one from before stays, and without one the page says why.
func take[T any](to *[]T, told *core.Told, list []T, err error, why string) bool {
	if err != nil {
		return len(*to) == 0 && put(told, core.Told{Why: why})
	}
	a, b := put(to, list), put(told, core.Told{OK: true})
	return a || b
}

func (s *Sys) readTray() {
	s.readPage(core.PageTray, func() func(f *facts) bool {
		list, why := s.pc.tray()
		return func(f *facts) bool {
			a, b := put(&f.tray, list), put(&f.trayWhy, why)
			return a || b
		}
	})
}

// turnPages reads again what Windows doesn't tell of, while a page is in sight. Else it waits and costs nothing.
func (s *Sys) turnPages(r *run) {
	var scanned time.Time
	last := map[string]time.Time{}
	for {
		s.mu.Lock()
		opened, next := s.opened, time.Time{}
		due := map[string]time.Time{}
		for p, every := range map[string]time.Duration{core.PageBluetooth: devicesEvery, core.PageTray: trayEvery} {
			if s.pages[p] != 0 {
				at := last[p]
				if at.Before(opened) { // the opening has read it
					at = opened
				}
				due[p] = at.Add(every)
			}
		}
		if s.pages[core.PageWifi] != 0 {
			due[core.PageWifi] = scanned.Add(scanEvery)
		}
		s.mu.Unlock()
		for _, at := range due {
			if next.IsZero() || at.Before(next) {
				next = at
			}
		}
		var t *time.Timer
		var ring <-chan time.Time
		if len(due) > 0 {
			t = time.NewTimer(time.Until(next))
			ring = t.C
		}
		select {
		case <-r.stop:
			if t != nil {
				t.Stop()
			}
			return
		case <-r.turn:
			if t != nil {
				t.Stop()
			}
			continue
		case <-ring:
		}
		now := time.Now()
		for p, at := range due {
			if at.After(now) {
				continue
			}
			last[p] = now
			if p == core.PageWifi {
				scanned = now
				s.pc.scanWifi()
			}
			r.poke(pagePart[p])
		}
	}
}

// ---- what the pages do -----------------------------------------------------------------------------------

const (
	wifiPicker = "ms-availablenetworks:" // Windows' own list, which also asks for passwords
	btSettings = "ms-settings:bluetooth"
	soundPage  = "ms-settings:sound"
)

// wifiClick connects a network that Windows has a profile of, or leaves the connected one. Anything else is up to Windows' own list: no password
// ever comes here.
func (s *Sys) wifiClick(id, arg string) error {
	s.mu.Lock()
	n, ok := s.f.nets[id]
	busy := s.f.joining
	s.mu.Unlock()
	switch {
	case arg != "connect" && arg != "disconnect":
		return errors.New("a network can only be connected or left")
	case !ok:
		return errors.New("that network is out of range")
	case busy == id:
		return nil // it says that it is busy
	case busy != "":
		return errors.New("one moment: another network is still being connected")
	case arg == "connect" && n.connected || arg == "disconnect" && !n.connected:
		return nil
	case arg == "connect" && n.profile == "":
		return s.pc.launch(wifiPicker)
	}
	mine := false
	s.update(func(f *facts) bool {
		if mine = f.joining == ""; !mine {
			return false
		}
		f.joining = id
		return f.layWifi()
	})
	if !mine {
		return nil
	}
	var err error
	if arg == "connect" {
		err = s.pc.joinWifi(n)
	} else {
		err = s.pc.leaveWifi(n.iface)
	}
	s.update(func(f *facts) bool {
		f.joining = ""
		if s.pages[core.PageWifi] == 0 {
			return false
		}
		if err == nil { // as it is now, until it is read again
			nets := make([]wnet, len(f.wifiSeen.nets))
			copy(nets, f.wifiSeen.nets)
			for i := range nets {
				if nets[i].iface == n.iface {
					nets[i].connected = arg == "connect" && nets[i].ssid == n.ssid
				}
			}
			f.wifiSeen.nets = nets
		}
		return f.layWifi()
	})
	s.poke(partWifi)
	s.poke(partNet)
	return err
}

func (s *Sys) pickOutput(id string) error {
	known := false
	s.mu.Lock()
	for _, o := range s.f.outputs {
		known = known || o.ID == id
	}
	s.mu.Unlock()
	if !known {
		return errors.New("that device is gone")
	}
	err := s.pc.setOutput(id)
	if err == nil {
		s.update(func(f *facts) bool {
			list := append([]core.Output(nil), f.outputs...)
			for i := range list {
				list[i].Default = list[i].ID == id
			}
			return put(&f.outputs, list)
		})
	}
	s.poke(partOutputs)
	s.poke(partAudio)
	if err != nil { // its own words name the device
		return errors.New("Windows didn't switch the sound. Its own sound page can")
	}
	return nil
}

// clickTray clicks another program's icon or opens its menu. When that can't be done from here Windows' own taskbar has to do.
func (s *Sys) clickTray(id string, menu bool) error {
	s.mu.Lock()
	found, live := false, false
	for _, t := range s.f.tray {
		if t.ID == id {
			found, live = true, t.live
		}
	}
	s.mu.Unlock()
	switch {
	case !found:
		return errors.New("that icon is gone")
	case !live || s.pc.clickTray(strings.TrimPrefix(id, "tray:"), menu) != nil:
		return core.ErrTaskbar
	}
	return nil
}
