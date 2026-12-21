// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"orbit/internal/adb"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// The owner's report (10 Dec 2026): "Control from your PC" worked once, then after switching to Wireless debugging
// and back it never worked again, and the dashboard asked to turn it on while it was on. These run the whole way with
// a fake phone over a real HTTP server.

// wakes counts the "control {open}" messages waiting in the phone's inbox (and takes them out).
func (rg *appRig) wakes(t *testing.T) int {
	t.Helper()
	n := 0
	for _, m := range rg.e.inbox(t, "ph1") {
		var b model.ControlBody
		if m.Type == model.MsgControl && json.Unmarshal(m.Body, &b) == nil && b.Open {
			n++
		}
	}
	return n
}

// answerWake waits for the PC to wake the phone, then opens its stream as the Orbit app does.
func (rg *appRig) answerWake(t *testing.T) *fakePhone {
	t.Helper()
	waitUntil(t, func() bool { return rg.wakes(t) > 0 })
	return openPhone(t, rg.url, rg.tok, true)
}

// neverSetup fails when the dashboard says the phone needs setting up (or is off) while its report says on.
func (rg *appRig) neverSetup(t *testing.T, when string) {
	t.Helper()
	v := rg.e.srv.smView()
	if len(v.Devices) != 1 {
		t.Fatalf("%s: devices %+v", when, v.Devices)
	}
	if st := v.Devices[0]; st.Via == "app" && (st.State == "setup" || st.State == "offline" || st.Why != "") {
		t.Fatalf("%s: the dashboard says %+v while the report says on", when, st)
	}
	for _, p := range rg.e.srv.phoneControlView().Phones {
		if p.ID == "ph1" && p.App != "ready" {
			t.Fatalf("%s: phonecontrol says app %q", when, p.App)
		}
	}
}

func (rg *appRig) via(t *testing.T, via string) {
	t.Helper()
	if w := rg.e.req("PUT", "/api/phonecontrol", local, "s", `{"id":"ph1","via":"`+via+`"}`); w.Code != 200 {
		t.Fatalf("switch to %s: %d %s", via, w.Code, w.Body)
	}
}

// Via app → adb → app, with the Wireless debugging attempt still running when the person switches back (the evidence:
// adb at 08:56:15, the app at 08:56:18): the switch wakes the phone at once, the cancelled adb attempt leaves no
// "setup" behind, and the first push after the switch crosses.
func TestAppSwitchBackCrosses(t *testing.T) {
	rg := newAppRig(t)
	rg.via(t, "app") // stored, so the Wireless debugging endpoint below doesn't change the default
	oldFinder, oldOpen := adbFinder, phoneOpen
	adbFinder = func() adb.Finder {
		return adb.Finder{GOOS: "linux", LookPath: func(string) (string, error) { return "/fake/adb", nil }, IsFile: func(p string) bool { return p == "/fake/adb" }}
	}
	trying := make(chan struct{}, 8)
	phoneOpen = func(ctx context.Context, l *phoneLink) (*phoneSess, string, error) { // adb that never answers in time
		trying <- struct{}{}
		<-ctx.Done()
		return nil, "setup", errors.New("adb: " + ctx.Err().Error())
	}
	t.Cleanup(func() { adbFinder, phoneOpen = oldFinder, oldOpen })
	rg.e.cfg.Update(func(c *config.Config) error { c.Adb = map[string]string{"ph1": "100.64.1.9:5555"}; return nil })

	// It works the first time.
	rg.at(sharemouse.Point{X: 0, Y: 700})
	p := rg.answerWake(t)
	rg.cross(t)
	rg.leave(t)

	// Wireless debugging: the stream ends; near the edge the adb link starts trying (and hangs).
	rg.via(t, "adb")
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("switching didn't end the stream")
	}
	rg.at(sharemouse.Point{X: 300, Y: 600})
	time.Sleep(150 * time.Millisecond)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	select {
	case <-trying:
	case <-time.After(3 * time.Second):
		t.Fatal("the adb way never tried")
	}

	// Back to the Orbit app while that attempt runs: the phone is woken at once (no push needed, no throttle).
	rg.at(sharemouse.Point{X: 300, Y: 600})
	rg.via(t, "app")
	if n := rg.wakes(t); n == 0 {
		t.Fatal("switching to the Orbithread app didn't wake the phone")
	}
	time.Sleep(200 * time.Millisecond) // the cancelled adb attempt has ended by now
	rg.neverSetup(t, "after switching back")
	p2 := openPhone(t, rg.url, rg.tok, true)
	rg.cross(t)
	rg.neverSetup(t, "on the phone")
	rg.leave(t)

	// And once more, quickly (adb at 08:56:15, app at 08:56:18).
	rg.via(t, "adb")
	<-p2.done
	rg.via(t, "app")
	rg.wakes(t)
	openPhone(t, rg.url, rg.tok, true)
	time.Sleep(sharemouse.Cooldown)
	rg.cross(t)
	rg.neverSetup(t, "the third time")
	rg.leave(t)
}

// A busy from the phone (its service between instances, Stop) is a moment: the phone's next good answer clears it,
// the idle pings that keep the stream open don't keep it alive, and the dashboard keeps saying what the report says.
func TestAppBusyIsAMoment(t *testing.T) {
	rg := newAppRig(t)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	p := rg.answerWake(t)
	rg.cross(t)
	rg.leave(t)
	c := rg.e.srv.ctrl().conn("ph1")
	if c == nil {
		t.Fatal("no stream")
	}

	// Busy while idle; the phone answers the next idle ping (every 2 s): cleared, without any crossing.
	if code := p.reply(map[string]any{"t": "busy", "why": "Control from your PC is off on the phone"}); code != 200 {
		t.Fatalf("busy: %d", code)
	}
	if c.busyWhy() == "" {
		t.Fatal("busy not taken")
	}
	rg.neverSetup(t, "busy")
	cleared := false
	for deadline := time.Now().Add(ctrlPingIdle + 2*time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		rg.neverSetup(t, "while busy")
		if c.busyWhy() == "" {
			cleared = true
			break
		}
	}
	if !cleared {
		t.Fatal("an answered idle ping didn't clear the busy")
	}

	// Busy, and the phone doesn't answer at all: it still lasts no longer than ctrlBusyFor, though idle pings go on.
	p.pong.Store(false)
	p.reply(map[string]any{"t": "busy", "why": "Stopped on the phone"})
	time.Sleep(ctrlBusyFor + 100*time.Millisecond)
	if why := c.busyWhy(); why != "" {
		t.Fatalf("busy kept alive: %q", why)
	}
	rg.neverSetup(t, "after the busy ran out")
	p.pong.Store(true)

	// Busy, then a push: refused once, asked again (a ping), the phone answers, the next push crosses.
	p.reply(map[string]any{"t": "busy", "why": "The phone is locked. Unlock it to use your mouse there."})
	rg.at(sharemouse.Point{X: 300, Y: 600})
	time.Sleep(150 * time.Millisecond)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	waitUntil(t, func() bool { return c.busyWhy() == "" })
	rg.cross(t)
	rg.leave(t)
}

// Stop on the phone: the phone answers busy and closes its stream, then refuses the PC's wakes for a minute (busy
// replies with no stream). Nothing of it sticks on the PC: when the phone opens again, the push crosses.
func TestAppStopThenLater(t *testing.T) {
	rg := newAppRig(t)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	p := rg.answerWake(t)
	rg.cross(t)
	p.reply(map[string]any{"t": "busy", "why": "Stopped on the phone"})
	p.close()
	rg.back(t)
	rg.neverSetup(t, "after Stop")

	// The pointer stays at the edge: the PC wakes the phone again (at most every 3 s); the phone refuses.
	waitUntil(t, func() bool { return rg.wakes(t) > 0 })
	refuse := &fakePhone{url: rg.url, tok: rg.tok}
	if code := refuse.reply(map[string]any{"t": "busy", "why": "Stopped on the phone a moment ago. Try again in a minute."}); code != 409 {
		t.Fatalf("a busy with no stream: %d", code)
	}
	rg.neverSetup(t, "refused")
	if ph, _ := rg.where(); ph == sharemouse.Away {
		t.Fatal("crossed with no stream")
	}

	// "A minute later" the phone takes the next wake and opens its stream: the push crosses.
	deadline := time.Now().Add(ctrlWakeAgain + 3*time.Second)
	for rg.wakes(t) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the PC stopped waking the phone")
		}
		time.Sleep(50 * time.Millisecond)
	}
	openPhone(t, rg.url, rg.tok, true)
	time.Sleep(sharemouse.Cooldown)
	rg.cross(t)
	rg.neverSetup(t, "after Stop ran out")
	rg.leave(t)
}

// A stream the phone no longer answers on (it changed networks and lost it, while the PC's side still looks open):
// the next visit wakes the phone again instead of trusting it, and the new stream replaces it.
func TestAppStaleStreamRewakes(t *testing.T) {
	rg := newAppRig(t)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	p := rg.answerWake(t)
	rg.cross(t)
	rg.leave(t)
	rg.wakes(t)
	p.pong.Store(false) // the phone's side is gone; the PC's writes still succeed
	c := rg.e.srv.ctrl().conn("ph1")
	deadline := time.Now().Add(ctrlStale + 3*time.Second)
	for c.fresh(rg.e.srv.now()) {
		if time.Now().After(deadline) {
			t.Fatal("still fresh")
		}
		time.Sleep(50 * time.Millisecond)
	}
	rg.at(sharemouse.Point{X: 300, Y: 600})
	time.Sleep(150 * time.Millisecond)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	waitUntil(t, func() bool { return rg.wakes(t) > 0 })
	openPhone(t, rg.url, rg.tok, true)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the new stream didn't replace the stale one")
	}
	time.Sleep(sharemouse.Cooldown)
	rg.cross(t)
	rg.leave(t)
}

// A link that was closed (the way to control the phone changed) can't leave a state behind, and the Orbit app way
// never reads one: only its report decides.
func TestShareClosedLinkLeavesNoState(t *testing.T) {
	rg := newAppRig(t)
	st := rg.st
	old := newPhoneLink(rg.e.srv, model.Device{ID: "ph1", Name: "Pixel 9"})
	old.close()
	old.setState("setup")
	st.mu.Lock()
	_, left := st.states["ph1"]
	st.mu.Unlock()
	if left {
		t.Fatal("a closed link wrote a state")
	}
	// Even a state that is there (an older Orbit, a probe) doesn't make the Orbit app way say "setup".
	st.mu.Lock()
	st.states["ph1"] = "setup"
	st.mu.Unlock()
	rg.neverSetup(t, "a state left behind")
}
