// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDictKeysLive drives a real virtual keyboard (ORBIT_EVDEV_LIVE=1: needs /dev/uinput and read access to
// /dev/input/event*, e.g. as root in a privileged container): Ctrl+Super held and let go, a key joining it, and
// TypeText through Orbit's uinput keyboard, read back from that keyboard's own event node.
func TestDictKeysLive(t *testing.T) {
	if os.Getenv("ORBIT_EVDEV_LIVE") == "" {
		t.Skip("ORBIT_EVDEV_LIVE not set")
	}
	keys := make([]int, 0, 248)
	for c := 1; c < 249; c++ {
		keys = append(keys, c)
	}
	kbd, err := newUinputDev("Test keyboard", map[uint][]int{uiSetEvBit: {evSyn, evKey}, uiSetKeyBit: keys}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer kbd.close()
	press := func(code int32, down bool) {
		v := int32(0)
		if down {
			v = 1
		}
		if err := kbd.emit([3]int32{evKey, code, v}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	evs := make(chan string, 16)
	stop, errs := WatchDictKeys(map[string]string{"hold": "ctrl+win", "toggle": "ctrl+space"},
		func(role string, ev DictEvent) { evs <- role + ":" + [...]string{"", "down", "up", "other"}[ev] })
	defer stop()
	if errs["hold"] != nil || errs["toggle"] != ErrUnsupported {
		t.Fatalf("errs %v", errs)
	}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-evs:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %s", want)
		}
	}
	none := func() {
		t.Helper()
		select {
		case got := <-evs:
			t.Fatalf("unexpected %s", got)
		case <-time.After(300 * time.Millisecond):
		}
	}
	press(evKeyLeftCtrl, true)
	none()
	press(evKeyLeftMeta, true)
	expect("hold:down")
	if !ModifiersDown() {
		t.Error("ModifiersDown false while Ctrl is down")
	}
	press(32, true) // D joins
	expect("hold:other")
	press(32, false)
	press(evKeyLeftMeta, false)
	expect("hold:up")
	press(evKeyLeftCtrl, false)
	none()
	if ModifiersDown() {
		t.Error("ModifiersDown true with no key down")
	}
	// Shift+Ctrl+Super is not exactly Ctrl+Super: nothing starts.
	press(evKeyLeftShift, true)
	press(evKeyLeftCtrl, true)
	press(evKeyLeftMeta, true)
	none()
	press(evKeyLeftMeta, false)
	press(evKeyLeftCtrl, false)
	press(evKeyLeftShift, false)
	none()

	// TypeText through uinput (no X11 or Wayland here), read back from Orbit's keyboard.
	os.Unsetenv("DISPLAY")
	os.Unsetenv("WAYLAND_DISPLAY")
	if err := TypeText("Hi\n"); err != nil { // creates Orbit's keyboard
		t.Fatal(err)
	}
	var node string
	paths, _ := filepath.Glob("/sys/class/input/event*/device/name")
	for _, p := range paths {
		if b, _ := os.ReadFile(p); strings.TrimSpace(string(b)) == "Orbit remote keyboard" {
			node = "/dev/input/" + filepath.Base(filepath.Dir(filepath.Dir(p)))
		}
	}
	if node == "" {
		t.Fatal("Orbithread's keyboard has no event node")
	}
	f, err := os.Open(node)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	go func() {
		time.Sleep(200 * time.Millisecond)
		if err := TypeText("ok"); err != nil {
			t.Error(err)
		}
	}()
	var got []uint16
	buf := make([]byte, inputEventSize)
	f.SetReadDeadline(time.Now().Add(3 * time.Second))
	for len(got) < 4 {
		if _, err := f.Read(buf); err != nil {
			break
		}
		o := inputEventSize - 8
		if binary.NativeEndian.Uint16(buf[o:]) == evKey {
			got = append(got, binary.NativeEndian.Uint16(buf[o+2:])) // O down, O up, K down, K up
		}
	}
	if len(got) != 4 || got[0] != 24 || got[2] != 37 {
		t.Errorf("typed keys %v, want O (24) and K (37) down and up", got)
	}
}
