// SPDX-License-Identifier: GPL-3.0-or-later

package audio

import (
	"bytes"
	"testing"
)

func TestMacEndpoint(t *testing.T) {
	for _, c := range []struct{ id, flow, uid string }{
		{"out:BuiltInSpeakerDevice", "render", "BuiltInSpeakerDevice"},
		{"in:AC-12-34-56-78-9A:input", "capture", "AC-12-34-56-78-9A:input"},
		{"out:", "", ""},
		{"BuiltInSpeakerDevice", "", ""},
		{"{0.0.0.00000000}.{guid}", "", ""},
	} {
		flow, uid, ok := macEndpoint(c.id)
		if flow != c.flow || uid != c.uid || ok != (c.flow != "") {
			t.Errorf("%q: %q %q %v", c.id, flow, uid, ok)
		}
	}
}

func TestMacBTAddr(t *testing.T) {
	for uid, want := range map[string]string{
		"AC-12-34-56-78-9A:output": "AC123456789A",
		"ac:12:34:56:78:9a:input":  "AC123456789A",
		"AC-12-34-56-78-9A":        "AC123456789A",
		"BuiltInSpeakerDevice":     "",
		"AC-12-34-56-78-9X:output": "",
		"AC-12-34-56-78-9AB":       "",
	} {
		if got := macBTAddr(uid); got != want {
			t.Errorf("%q: %q, want %q", uid, got, want)
		}
	}
}

func TestMacVirtualMic(t *testing.T) {
	devs := []macDev{
		{uid: "BuiltInMicrophoneDevice", name: "MacBook Pro Microphone", in: true, builtIn: true},
		{uid: "Loopback1", name: "Loopback Audio", in: true, out: true, virtual: true},
		{uid: "BlackHole16ch_UID", name: "BlackHole 16ch", in: true, out: true, virtual: true},
		{uid: "BlackHole2ch_UID", name: "BlackHole 2ch", in: true, out: true, virtual: true},
		{uid: "Agg", name: "BlackHole aggregate", in: true, out: true, virtual: true, aggregate: true},
	}
	if d, ok := macVirtualMic(devs); !ok || d.uid != "BlackHole2ch_UID" {
		t.Errorf("picked %+v, want BlackHole 2ch", d)
	}
	if d, ok := macVirtualMic(devs[:2]); !ok || d.uid != "Loopback1" {
		t.Errorf("picked %+v, want Loopback", d)
	}
	odd := []macDev{{uid: "x", name: "Some Driver", in: true, out: true, virtual: true}}
	if d, ok := macVirtualMic(odd); !ok || d.uid != "x" {
		t.Errorf("any virtual device with both sides: %+v", d)
	}
	none := []macDev{devs[0], {uid: "v", name: "Output only", out: true, virtual: true}}
	if _, ok := macVirtualMic(none); ok {
		t.Error("a device without an input is no microphone")
	}
}

func TestMacGroups(t *testing.T) {
	devs := []macDev{
		{uid: "BuiltInSpeakerDevice", name: "MacBook Pro Speakers", out: true, builtIn: true, defOut: true},
		{uid: "BuiltInMicrophoneDevice", name: "MacBook Pro Microphone", in: true, builtIn: true, defIn: true},
		{uid: "AC-12-34-56-78-9A:output", name: "Buds Air", out: true, bt: true},
		{uid: "AC-12-34-56-78-9A:input", name: "Buds Air Hands-Free", in: true, bt: true},
		{uid: "BlackHole2ch_UID", name: "BlackHole 2ch", in: true, out: true, virtual: true},
		{uid: "Hidden", name: "Hidden", out: true, hidden: true},
	}
	g := macGroups(devs)
	if len(g) != 3 {
		t.Fatalf("%d groups, want 3: %+v", len(g), g)
	}
	if g[0].Name != "This Mac" || len(g[0].Devices) != 2 || !g[0].Devices[0].Default || g[0].Devices[1].Flow != "capture" {
		t.Errorf("this Mac: %+v", g[0])
	}
	if g[1].ID != "bt:AC123456789A" || g[1].Name != "Buds Air" || len(g[1].Devices) != 2 {
		t.Errorf("the headset: %+v", g[1])
	}
	if b := g[2]; len(b.Devices) != 2 || b.Devices[0].ID != "out:BlackHole2ch_UID" || b.Devices[1].ID != "in:BlackHole2ch_UID" {
		t.Errorf("the cable: %+v", b)
	}
}

func TestPCMQueue(t *testing.T) {
	q := newPCMQueue(8, 4)
	out := make([]byte, 4)
	if n := q.pull(out); n != 0 || !bytes.Equal(out, []byte{0, 0, 0, 0}) {
		t.Fatalf("empty: %d %v", n, out)
	}
	q.push([]byte{1, 2})
	if n := q.pull(out); n != 0 {
		t.Fatalf("not primed yet, played %d", n)
	}
	q.push([]byte{3, 4})
	if !q.push([]byte{5, 6, 7, 8}) || q.push([]byte{9}) {
		t.Fatal("the queue holds 8 bytes, no more")
	}
	if n := q.pull(out); n != 4 || !bytes.Equal(out, []byte{1, 2, 3, 4}) {
		t.Fatalf("%d %v", n, out)
	}
	out = make([]byte, 6)
	if n := q.pull(out); n != 4 || !bytes.Equal(out, []byte{5, 6, 7, 8, 0, 0}) {
		t.Fatalf("the rest and silence: %d %v", n, out)
	}
	q.push([]byte{1, 1})
	if n := q.pull(out); n != 0 {
		t.Fatal("ran dry: waits for the prime again")
	}
}

func TestInterleave(t *testing.T) {
	got := interleave([][]byte{{1, 1, 2, 2}, {3, 3, 4, 4, 5, 5}}, 2)
	if want := []byte{1, 1, 3, 3, 2, 2, 4, 4}; !bytes.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if interleave(nil, 2) != nil {
		t.Error("no planes")
	}
}

func TestToneBytes(t *testing.T) {
	a, b := &findTone{rate: 48000}, &findTone{rate: 48000}
	s := make([]int16, 480)
	a.fill(s)
	p := b.bytes(480)
	for i, v := range s {
		if int16(uint16(p[2*i])|uint16(p[2*i+1])<<8) != v {
			t.Fatalf("sample %d: %d", i, v)
		}
	}
}

func TestMacRenderProgress(t *testing.T) {
	var progress macRenderProgress
	progress.enqueued(0)
	progress.enqueued(-42)
	progress.enqueued(0)
	progress.enqueued(-43)
	if n, st := progress.RenderProgress(); n != 2 || st != -42 {
		t.Fatalf("successful requeues %d, first error %d", n, st)
	}
	if !progress.enter() {
		t.Fatal("live callback rejected")
	}
	progress.retired.Store(true)
	if progress.enter() || progress.active.Load() != 1 {
		t.Fatal("retired queue admitted a new callback or lost an active one")
	}
	progress.leave()
	if progress.active.Load() != 0 {
		t.Fatal("callback did not drain")
	}
}

func TestMacPCQueueBusy(t *testing.T) {
	q := newPCMQueue(8, 4)
	q.monitored.Store(true)
	q.push([]byte{1, 2, 3, 4})
	dst := []byte{5, 5, 5, 5}
	q.mu.Lock()
	n := q.pull(dst)
	q.mu.Unlock()
	if n != 0 || !bytes.Equal(dst, []byte{0, 0, 0, 0}) {
		t.Fatal("busy writer must yield silence")
	}
	if q.pull(dst) != 4 || !bytes.Equal(dst, []byte{1, 2, 3, 4}) {
		t.Fatal("lost queued data")
	}
}

func TestMacRouteStartupMismatch(t *testing.T) {
	var route macOutputRoute
	var progress macRenderProgress
	// One route poll per second, with 20 ms buffers returning past the
	// five seconds needed to reset the listener's retry delay.
	for second := 1; second <= 10; second++ {
		for range 50 {
			progress.enqueued(0)
		}
		if route.observe("speakers", "queue") {
			n, st := progress.RenderProgress()
			t.Fatalf("repair at %ds with %d buffers returned and status %d", second, n, st)
		}
	}

	// The default switched but the old queue stayed put.
	for poll := 1; poll <= 3; poll++ {
		if route.observe("headset", "queue") != (poll == 3) {
			t.Fatalf("expected repair on the third observation of the stale queue, failed at poll %d", poll)
		}
	}
	var replacement macOutputRoute
	for range 10 {
		if replacement.observe("headset", "queue") {
			t.Fatal("replacement inherited the old queue's route change")
		}
	}
}

func TestMacRouteUnknownAndTransient(t *testing.T) {
	var r macOutputRoute
	for i, pair := range [][2]string{
		{"x", "q"}, {"x", "q"}, {"", ""},
		{"a", "q"}, {"a", "q"}, {"a", "q"},
		{"b", "q"}, {"b", "q"}, {"a", "q"},
		{"b", "q"}, {"b", "q"}, {"", "q"},
		{"b", "q"}, {"b", "q"}, {"b", ""},
		{"b", "q"}, {"b", "q"}, {"", ""},
		{"b", "q"}, {"b", "q"},
	} {
		if r.observe(pair[0], pair[1]) {
			t.Fatalf("premature repair on sample %d: %v", i+1, pair)
		}
	}
	if !r.observe("b", "q") {
		t.Fatal("unknown reading lost the established route")
	}
}

func TestMacRouteDivergence(t *testing.T) {
	var r macOutputRoute
	for _, pair := range [][2]string{{"a", "b"}, {"a", "b"}, {"", "b"}, {"a", "b"}, {"a", "b"}, {"a", "a"}, {"a", "b"}, {"a", "b"}, {"a", "c"}, {"a", "c"}, {"b", "c"}, {"b", "c"}} {
		if r.observe(pair[0], pair[1]) {
			t.Fatal("transient or unknown output triggered repair")
		}
	}
	if !r.observe("b", "c") {
		t.Fatal("stable mismatch missed")
	}
}
