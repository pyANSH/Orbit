// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// The Wi-Fi's streaming mode is on while a mouse is shared, asked for again each minute (Windows drops it when the
// Wi-Fi reconnects), kept over short trips home, and given back afterwards.
func TestShareWiFi(t *testing.T) {
	var got []bool
	w := shareWiFi{set: func(on bool) error { got = append(got, on); return nil }, every: time.Minute, keep: time.Minute}
	at := time.Unix(1000, 0)
	for _, c := range []struct {
		sec    int
		shared bool
		want   []bool
	}{
		{0, false, nil},
		{1, true, []bool{true}},
		{2, true, []bool{true}},
		{30, false, []bool{true}}, // home for a moment
		{40, true, []bool{true}},
		{61, true, []bool{true, true}},
		{120, false, []bool{true, true}},
		{121, false, []bool{true, true, false}},
		{300, false, []bool{true, true, false}},
	} {
		w.tick(true, c.shared, at.Add(time.Duration(c.sec)*time.Second))
		if !slices.Equal(got, c.want) {
			t.Fatalf("after %d s: asked %v, want %v", c.sec, got, c.want)
		}
	}
	w.tick(true, true, at.Add(400*time.Second))
	w.end() // Orbit quits
	w.end()
	if n := len(got); n != 5 || got[4] {
		t.Fatalf("quitting: asked %v", got)
	}
}

// Turned off while a mouse is shared, the Wi-Fi is given back at once.
func TestShareWiFiTurnedOff(t *testing.T) {
	var got []bool
	w := shareWiFi{set: func(on bool) error { got = append(got, on); return nil }, every: 2 * time.Second, keep: 5 * time.Minute}
	at := time.Unix(1000, 0)
	w.tick(false, true, at)
	w.tick(true, true, at.Add(time.Second))
	w.tick(false, true, at.Add(2*time.Second))
	if !slices.Equal(got, []bool{true, false}) {
		t.Fatalf("asked %v", got)
	}
}

// A Mac's switch: off until the person allows it, kept off when they don't, never from another device.
func TestShareWiFiSwitch(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	asks, allow := shareWiFiAsks, shareWiFiAllow
	t.Cleanup(func() { shareWiFiAsks, shareWiFiAllow = asks, allow })
	asked, no := 0, errors.New("You didn't allow it, so nothing changed.")
	shareWiFiAsks, shareWiFiAllow = true, func() error { asked++; return no }
	e := newEnv(t, nil)
	if v := e.srv.smView(); v.WiFi != "off" || e.srv.shareWiFiMay() {
		t.Fatalf("at first: %q", v.WiFi)
	}
	post := func(remote, key, body string) (int, string) {
		w := e.req("POST", "/api/sharemouse/wifi", remote, key, body)
		return w.Code, w.Body.String()
	}
	if c, _ := post(tsPeer, testKey, `{"on":true}`); c != 403 || asked != 0 {
		t.Fatalf("another PC: %d, asked %d", c, asked)
	}
	if c, b := post(local, "s", `{"on":true}`); c != 400 || !strings.Contains(b, "didn't allow") || e.srv.shareWiFiMay() {
		t.Fatalf("not allowed: %d %s", c, b)
	}
	no = nil
	if c, b := post(local, "s", `{"on":true}`); c != 200 || !strings.Contains(b, `"wifi":"on"`) || !e.srv.shareWiFiMay() {
		t.Fatalf("allowed: %d %s", c, b)
	}
	if c, b := post(local, "s", `{"on":false}`); c != 200 || !strings.Contains(b, `"wifi":"off"`) || asked != 2 {
		t.Fatalf("off: %d %s, asked %d", c, b, asked)
	}
}
