// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/audio"
	"orbit/internal/glass/core"
	"orbit/internal/model"
	"orbit/internal/platform"
)

var procGetSystemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")

// New is this PC, not followed yet: see Start.
func New() (*Sys, error) { return newSys(&windowsPC{}, platform.AppUserModelID()), nil }

// windowsPC is the real computer. Its fields live from start to stop.
type windowsPC struct {
	free  func() // gives the apartment back
	watch *watch
	ids   *resolver
	list  *winList
	sound *sound
	radio *radios
	wlan  *wlan
	halt  <-chan struct{} // closed when it is being stopped
	lists atomic.Int32    // listings of the notifications so far, for a test
}

func (w *windowsPC) start(to told) error {
	free, err := holdMTA()
	w.free, w.halt = free, to.stop
	w.ids, w.list, w.sound, w.radio, w.watch = newResolver(), &winList{}, &sound{}, &radios{}, &watch{}
	w.wlan = &wlan{halt: to.stop}
	return errors.Join(err, w.watch.start(to))
}

func (w *windowsPC) stop() {
	w.watch.stop()
	w.sound.close()
	w.radio.close()
	w.wlan.end()
	w.ids.free()
	w.free()
}

func (w *windowsPC) windows() ([]win, uintptr)                     { return w.list.list(w.ids) }
func (w *windowsPC) pins() []pin                                   { return readPins(w.ids) }
func (w *windowsPC) app(id, exe string) (string, *core.Image)      { return appOf(id, exe) }
func (w *windowsPC) index() []entry                                { return readIndex() }
func (w *windowsPC) recent() []recentFile                          { return readRecent() }
func (w *windowsPC) audio() (volume core.Level, muted, micOK bool) { return w.sound.read() }

func (w *windowsPC) notices() ([]note, string, error) {
	if platform.Packaged() {
		return nil, Unavailable, nil
	}
	w.lists.Add(1)
	if w.watch.notes != 0 { // Windows says when one comes or goes
		return listNotices(w.halt)
	}
	e := &w.watch.echo
	e.begin()
	list, status, err := listNotices(w.halt)
	e.settle(w.halt) // its last writes are reported long after it
	if e.end(len(list)) {
		w.watch.to.changed(partNotices)
	}
	return list, status, err
}

func (w *windowsPC) noticeStatus() string {
	if platform.Packaged() {
		return Unavailable
	}
	free, _ := holdMTA() // it may be asked while the shell is off
	defer free()
	return listenerStatus()
}

func (w *windowsPC) askNotices(halt <-chan struct{}) (string, error) {
	if platform.Packaged() {
		return Unavailable, nil
	}
	free, _ := holdMTA()
	defer free()
	return askListener(halt)
}

func (w *windowsPC) radios() (wifi, bt radio, btNames []string, plane bool) {
	wifi, bt = w.radio.read()
	if bt.on {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if all, err := platform.PairedBluetooth(ctx); err == nil {
			for _, d := range all {
				if d.Connected && d.Name != "" {
					btNames = append(btNames, d.Name)
				}
			}
		}
	}
	return wifi, bt, btNames, airplane()
}

func (w *windowsPC) focus() (on, ok bool) {
	on, _ = platform.DNDState()
	return on, platform.DNDSettable()
}

func (w *windowsPC) bright(ask bool) core.Level {
	if p, err := readPanel(); err == nil {
		return core.Level{Value: p.level(), OK: true}
	}
	v, ok := platform.ScreenBright(ask)
	return core.Level{Value: v, OK: ok}
}

func (w *windowsPC) net() core.Net {
	switch n := platform.NetworkNow(); n.Type {
	case "wifi":
		return core.Net{Kind: "wifi", Name: n.SSID, Bars: bars(n.Signal)}
	case "ethernet":
		return core.Net{Kind: "ethernet", Name: "Ethernet"}
	case "", "none":
		return core.Net{}
	default:
		return core.Net{Kind: "ethernet", Name: "Connected"}
	}
}

func (w *windowsPC) battery() *core.Battery {
	b := platform.Battery()
	if b == nil {
		return nil
	}
	return &core.Battery{Percent: b.Level, Charging: b.Charging || b.Plugged}
}

// saver reads energy saver (once "battery saver"). A PC without a battery has it from Windows 11 24H2 on.
func (w *windowsPC) saver() (on bool, page string) {
	var st struct {
		ac, flag, percent, saver byte
		left, full               uint32
	}
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&st))); r == 0 {
		return false, ""
	}
	const noBattery, build24H2 = 128, 26100
	switch {
	case st.flag&noBattery == 0:
		return st.saver == 1, "ms-settings:batterysaver"
	case windows.RtlGetVersion().BuildNumber >= build24H2:
		return st.saver == 1, "ms-settings:powersleep"
	}
	return false, ""
}

func (w *windowsPC) hotspot() hotspot            { return readHotspot() }
func (w *windowsPC) setHotspot(on bool) error    { return setHotspot(on, w.halt) }
func (w *windowsPC) watchWifi(on bool)           { w.wlan.follow(on) }
func (w *windowsPC) scanWifi()                   { w.wlan.scan() }
func (w *windowsPC) networks() wifiSeen          { return w.wlan.see() }
func (w *windowsPC) joinWifi(n wnet) error       { return w.wlan.join(n) }
func (w *windowsPC) leaveWifi(card string) error { return w.wlan.leave(card) }
func (w *windowsPC) setOutput(id string) error   { return audio.SetOutput(id) }

func (w *windowsPC) devices() ([]core.BTDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	all, err := platform.ListAccessories(ctx)
	if err != nil {
		return nil, err
	}
	var out []core.BTDevice
	for _, a := range all {
		d := core.BTDevice{ID: a.ID, Name: a.Name, Kind: a.Kind, Connected: a.Connected, Battery: -1}
		if a.Battery != nil {
			d.Battery = a.Battery.Level
		}
		out = append(out, d)
	}
	return out, nil
}

func (w *windowsPC) outputs() ([]core.Output, error) {
	list, err := audio.Outputs()
	var out []core.Output
	for _, o := range list {
		out = append(out, core.Output{ID: o.ID, Name: o.Name, Default: o.Default})
	}
	return out, err
}

func (w *windowsPC) launch(target string) error {
	if platform.OpenPath(target) != nil { // its own words may name the file
		return errors.New("Windows couldn't open that")
	}
	return nil
}

// project opens the menu of Win+P: Windows shows it when this program is started without a word.
func (w *windowsPC) project() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return w.launch(dir + `\DisplaySwitch.exe`)
}

func (w *windowsPC) launchApp(id string) error {
	if isPath(id) {
		return w.launch(id)
	}
	return w.launch(appsFolder + id)
}

func (w *windowsPC) activate(h uintptr) error    { return activate(h) }
func (w *windowsPC) minimize(h uintptr) error    { return minimize(h) }
func (w *windowsPC) closeWindow(h uintptr) error { return closeWindow(h) }

func (w *windowsPC) setRadio(id string, on bool) error {
	if id == "wifi" {
		return w.radio.set(radioWifi, on)
	}
	return w.radio.set(radioBluetooth, on)
}

func (w *windowsPC) setFocus(on bool) error       { return platform.SetDND(on) }
func (w *windowsPC) muteMic(on bool) error        { return w.sound.muteMic(on) }
func (w *windowsPC) setVolume(v float64) error    { return setVolume(v) }
func (w *windowsPC) lock() error                  { return platform.Do(model.ActLock, 0) }
func (w *windowsPC) removeNotice(id uint32) error { return dropNotice(id) }
func (w *windowsPC) clearNotices() error          { return dropNotices() }

func (w *windowsPC) setBright(v float64) error {
	if p, err := readPanel(); err == nil {
		return p.set(v)
	}
	return platform.SetScreenBright(v)
}
