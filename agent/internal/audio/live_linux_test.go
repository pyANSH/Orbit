// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package audio

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLinuxLive runs against a real sound server (ORBIT_AUDIO_LIVE=1) with two sinks named "speakers" and "headset"
// and a source "usbmic" (null sinks and a remap source, as packaging's container test makes them): the device list,
// the defaults, Orbit's virtual mic carrying a tone from StartPlayback to StartCapture, the default-mic switch, and the
// find tone and StartRender heard through StartLoopback.
func TestLinuxLive(t *testing.T) {
	if os.Getenv("ORBIT_AUDIO_LIVE") == "" {
		t.Skip("ORBIT_AUDIO_LIVE not set")
	}
	t.Logf("pw-cat: %v", usePwCat())
	groups, err := Groups()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, g := range groups {
		for _, d := range g.Devices {
			ids[d.ID] = true
			t.Logf("group %s %q: %s %q default=%v", g.ID, g.Name, d.ID, d.Name, d.Default)
		}
	}
	for _, want := range []string{"out:speakers", "out:headset", "in:usbmic"} {
		if !ids[want] {
			t.Fatalf("Groups has no %s", want)
		}
	}
	for _, def := range []string{"out:headset", "out:speakers", "in:usbmic"} {
		if err := SetDefault(def); err != nil {
			t.Fatalf("SetDefault(%s): %v", def, err)
		}
		time.Sleep(300 * time.Millisecond)
		n, err := node(def)
		if err != nil || !n.Default {
			t.Fatalf("%s isn't the default after SetDefault: %+v %v", def, n, err)
		}
	}
	if err := SetDefault("out:nothing"); err != ErrUnknownEndpoint {
		t.Errorf("SetDefault(unknown) = %v", err)
	}
	if MicName() == "" || !HasOutput() || !LoopbackAvailable() {
		t.Errorf("MicName %q HasOutput %v LoopbackAvailable %v", MicName(), HasOutput(), LoopbackAvailable())
	}
	rs := Renders()
	t.Logf("renders: %+v", rs)

	// The virtual mic: made once, hidden from Groups, a tone played in comes out of its source.
	id, name := VirtualMic()
	if id != "out:"+orbitMicSink || name != orbitMicName {
		t.Fatalf("VirtualMic = %q %q", id, name)
	}
	if id2, _ := VirtualMic(); id2 != id {
		t.Fatal("second VirtualMic differs")
	}
	if out, _ := run("pactl", "list", "short", "modules"); strings.Count(out, "sink_name="+orbitMicSink) != 1 {
		t.Errorf("null sink loaded %d times", strings.Count(out, "sink_name="+orbitMicSink))
	}
	groups, _ = Groups()
	for _, g := range groups {
		for _, d := range g.Devices {
			if strings.Contains(d.ID, "orbit_mic") {
				t.Errorf("Groups lists Orbithread's mic: %s", d.ID)
			}
		}
	}
	p, err := StartPlayback(id)
	if err != nil {
		t.Fatal(err)
	}
	stopTone := tone(p, 16000, 1, 1000)
	peak := listen(t, func(on func([]byte)) (Stream, error) { return StartCapture("in:"+orbitMicSource, on) })
	stopTone()
	p.Stop()
	t.Logf("virtual mic: peak %.2f", peak)
	if peak < 0.5 {
		t.Errorf("the tone played into the virtual mic didn't come out of it (peak %.2f)", peak)
	}

	// The default-mic switch and its restore.
	release := UseCableMic(id)
	if defaultInputUID() != orbitMicSource {
		t.Errorf("UseCableMic: default source is %q", defaultInputUID())
	}
	release()
	FlushCableMic()
	if defaultInputUID() != "usbmic" {
		t.Errorf("after release: default source is %q, want usbmic", defaultInputUID())
	}

	// Ring on the headset while the speakers are the default: the speakers' loopback hears nothing, the headset's does.
	if err := SetDefault("out:speakers"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := Ring("k", "out:headset", 20*time.Second); err != nil {
		t.Fatal(err)
	}
	quiet := listen(t, StartLoopback, true)
	if err := SetDefault("out:headset"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	loud := listen(t, StartLoopback)
	if !StopRing("k") || StopRing("k") {
		t.Error("StopRing")
	}
	t.Logf("ring: loopback of the default output %.2f, of the ringing headset %.2f", quiet, loud)
	if quiet > 0.05 || loud < 0.3 {
		t.Errorf("the ring isn't on the headset only (default %.2f, headset %.2f)", quiet, loud)
	}

	// StartRender on the default output (48 kHz stereo), heard by the loopback.
	r, err := StartRender("", 48000, 2)
	if err != nil {
		t.Fatal(err)
	}
	stopTone = tone(r, 48000, 2, 440)
	peak = listen(t, StartLoopback)
	stopTone()
	r.Stop()
	select {
	case <-r.Done():
	case <-time.After(3 * time.Second):
		t.Error("the player didn't end after Stop")
	}
	t.Logf("render: loopback peak %.2f", peak)
	if peak < 0.5 {
		t.Errorf("StartRender wasn't heard by the loopback (peak %.2f)", peak)
	}
}

// tone writes a sine of freq Hz in 20 ms packets, in real time, until the returned stop.
func tone(p Player, rate, channels int, freq float64) (stop func()) {
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		n := 0
		tk := time.NewTicker(20 * time.Millisecond)
		defer tk.Stop()
		for {
			buf := make([]byte, rate/50*channels*2)
			for i := 0; i < rate/50; i++ {
				v := int16(0.8 * 32767 * math.Sin(2*math.Pi*freq*float64(n)/float64(rate)))
				n++
				for c := 0; c < channels; c++ {
					binary.LittleEndian.PutUint16(buf[(i*channels+c)*2:], uint16(v))
				}
			}
			p.Write(buf)
			select {
			case <-quit:
				return
			case <-tk.C:
			}
		}
	}()
	return func() { close(quit); wg.Wait() }
}

// listen records 2.5 s with start and returns the loudest packet's level after the first second (PulseAudio's null
// sinks take most of a second to start delivering their monitor). quiet: no packets is fine (PulseAudio sends none
// from an idle sink's monitor, like Windows' loopback).
func listen(t *testing.T, start func(func([]byte)) (Stream, error), quiet ...bool) float64 {
	t.Helper()
	var mu sync.Mutex
	var peak float64
	t0 := time.Now()
	packets := 0
	s, err := start(func(pcm []byte) {
		mu.Lock()
		defer mu.Unlock()
		packets++
		if time.Since(t0) > time.Second {
			peak = max(peak, PeakLevel(pcm))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	s.Stop()
	<-s.Done()
	mu.Lock()
	defer mu.Unlock()
	if packets < 30 && len(quiet) == 0 {
		t.Errorf("only %d packets in 2.5 s", packets)
	}
	return peak
}
