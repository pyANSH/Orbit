// SPDX-License-Identifier: GPL-3.0-or-later

package audio

// Pure parts of the macOS audio streams (devices_darwin.go, queue_darwin.go, loopback_darwin.go), so the tests run on
// any OS: endpoint ids, which device is a virtual cable, the playback queue and the capture's format.

import (
	"encoding/binary"
	"strings"
	"sync"
	"sync/atomic"
)

// A Mac endpoint id is the flow and the Core Audio device's UID: "out:<uid>" (playback) or "in:<uid>" (capture).
// One Core Audio device can have both (BlackHole, a headset), while Orbit's endpoints have one flow each.
const (
	macOut = "out:"
	macIn  = "in:"
)

// macEndpoint splits an endpoint id into its flow ("render" / "capture") and device UID; ok false = not one.
func macEndpoint(id string) (flow, uid string, ok bool) {
	switch {
	case strings.HasPrefix(id, macOut) && len(id) > len(macOut):
		return "render", id[len(macOut):], true
	case strings.HasPrefix(id, macIn) && len(id) > len(macIn):
		return "capture", id[len(macIn):], true
	}
	return "", "", false
}

// macBTAddr is the Bluetooth address in a Bluetooth audio device's UID ("AC-12-34-56-78-9A:output",
// "ac:12:34:56:78:9a:input"), as 12 uppercase hex; "" when the UID doesn't start with one.
func macBTAddr(uid string) string {
	if len(uid) < 17 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < 17; i++ {
		c := uid[i]
		if i%3 == 2 {
			if c != '-' && c != ':' {
				return ""
			}
			continue
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(c)) {
			return ""
		}
		b.WriteByte(c)
	}
	if len(uid) > 17 && uid[17] != ':' && uid[17] != '-' {
		return ""
	}
	return strings.ToUpper(b.String())
}

// macDev is what the device list needs of a Core Audio device.
type macDev struct {
	uid, name     string
	in, out       bool // it has input / output streams
	virtual       bool // transport type virtual (a loopback driver)
	bt            bool // transport type Bluetooth or Bluetooth LE
	builtIn       bool // transport type built-in
	hidden        bool
	aggregate     bool // an aggregate or multi-output device the user made in Audio MIDI Setup
	defIn, defOut bool
}

// macCableNames are name fragments of virtual audio devices that loop their output back to their input, best
// first: BlackHole (GPL-3.0, existential.audio), VB-Audio's VB-CABLE for Mac, Rogue Amoeba's Loopback.
var macCableNames = []string{"blackhole 2ch", "blackhole", "vb-cable", "cable", "loopback"}

// macVirtualMic picks the virtual cable a phone's or another PC's mic plays into: a virtual device with both an
// output (Orbit plays into it) and an input (call apps pick it as their microphone), by name, best first; else any
// such virtual device. ok false = none is installed (Orbit never installs one).
func macVirtualMic(devs []macDev) (macDev, bool) {
	cables := make([]macDev, 0, len(devs))
	for _, d := range devs {
		if d.virtual && d.in && d.out && !d.hidden && !d.aggregate && d.uid != "" {
			cables = append(cables, d)
		}
	}
	for _, frag := range macCableNames {
		for _, d := range cables {
			if strings.Contains(strings.ToLower(d.name), frag) {
				return d, true
			}
		}
	}
	if len(cables) > 0 {
		return cables[0], true
	}
	return macDev{}, false
}

// macGroups groups the devices as the dashboard shows them (PROTOCOL 19.6, like Windows' physical devices): a
// Bluetooth device by its address (a headset's input and output may be two Core Audio devices), everything built
// into the Mac as "This Mac", any other device on its own. Hidden devices are left out.
func macGroups(devs []macDev) []Group {
	var groups []Group
	index := map[string]int{}
	for _, d := range devs {
		if d.hidden || d.uid == "" || !d.in && !d.out {
			continue
		}
		key, name := "dev:"+d.uid, d.name
		switch {
		case d.builtIn:
			key, name = "mac", "This Mac"
		case d.bt && macBTAddr(d.uid) != "":
			key = "bt:" + macBTAddr(d.uid)
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, Group{ID: key, Name: name})
		}
		if g := &groups[i]; key != "mac" && name != "" && (g.Name == "" || len(name) < len(g.Name)) {
			g.Name = name
		}
		if d.out {
			groups[i].Devices = append(groups[i].Devices, Device{ID: macOut + d.uid, Name: d.name, Flow: "render",
				Default: d.defOut, DefaultComm: d.defOut})
		}
		if d.in {
			groups[i].Devices = append(groups[i].Devices, Device{ID: macIn + d.uid, Name: d.name, Flow: "capture",
				Default: d.defIn, DefaultComm: d.defIn})
		}
	}
	return groups
}

// A queue can play normally with a different UID from the default. Use a
// match or the first stable pair as this queue's baseline. Only a later,
// persistent mismatch is evidence that the route changed.
type macOutputRoute struct {
	baseWant, baseGot string
	want, got         string
	count             int
}

func (r *macOutputRoute) observe(want, got string) bool {
	if want == "" || got == "" {
		r.count = 0
		return false
	}
	if want == got {
		*r = macOutputRoute{baseWant: want, baseGot: got}
		return false
	}
	if r.want != want || r.got != got {
		r.want, r.got, r.count = want, got, 0
	}
	r.count++
	if r.count < 3 {
		return false
	}
	if r.baseWant == "" {
		r.baseWant, r.baseGot = want, got
	}
	return want != r.baseWant || got != r.baseGot
}

// Only a callback returning a buffer successfully counts, including a buffer
// filled with silence. Priming and network writes tell us nothing about playback.
type macRenderProgress struct {
	returned atomic.Uint64
	status   atomic.Int32
	retired  atomic.Bool
	active   atomic.Int32
}

func (p *macRenderProgress) enqueued(st int32) {
	if st != 0 {
		p.status.CompareAndSwap(0, st)
		return
	}
	p.returned.Add(1)
}

func (p *macRenderProgress) RenderProgress() (uint64, int32) {
	return p.returned.Load(), p.status.Load()
}

// A callback can still have the old stream after its key was removed. Count
// it before checking retirement, before it can touch any native memory.
func (p *macRenderProgress) enter() bool {
	p.active.Add(1)
	if p.retired.Load() {
		p.leave()
		return false
	}
	return true
}

func (p *macRenderProgress) leave() { p.active.Add(-1) }

// pcmQueue is a player's queue of PCM bytes between Write (the network) and the audio thread's pull: it holds at
// most max bytes (a write that would go past it is dropped, like Windows' players when they fall behind) and,
// after running dry, waits for prime bytes before it plays again, so a late packet doesn't stutter.
type pcmQueue struct {
	mu         sync.Mutex
	buf        []byte
	max, prime int
	primed     bool
	monitored  atomic.Bool // only the PC sound listener opts in
}

func newPCMQueue(max, prime int) *pcmQueue {
	return &pcmQueue{max: max, prime: min(prime, max)}
}

// push queues pcm (whole as given); false = dropped.
func (q *pcmQueue) push(pcm []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.buf)+len(pcm) > q.max {
		return false
	}
	q.buf = append(q.buf, pcm...)
	if len(q.buf) >= q.prime {
		q.primed = true
	}
	return true
}

// pull fills dst with queued bytes and the rest with silence; it returns how many were real.
func (q *pcmQueue) pull(dst []byte) int {
	// Never wait on a network writer on the Audio Queue thread.
	if !q.monitored.Load() {
		q.mu.Lock()
	} else if !q.mu.TryLock() {
		clear(dst)
		return 0
	}
	defer q.mu.Unlock()
	n := 0
	if q.primed {
		n = copy(dst, q.buf)
		q.buf = q.buf[:copy(q.buf, q.buf[n:])]
		if len(q.buf) == 0 {
			q.primed = false
		}
	}
	clear(dst[n:])
	return n
}

// interleave joins non-interleaved planes (one per channel, the same length, size-byte samples) into interleaved
// frames.
func interleave(planes [][]byte, size int) []byte {
	if len(planes) == 0 || size <= 0 {
		return nil
	}
	frames := len(planes[0]) / size
	for _, p := range planes[1:] {
		frames = min(frames, len(p)/size)
	}
	out := make([]byte, 0, frames*size*len(planes))
	for f := 0; f < frames; f++ {
		for _, p := range planes {
			out = append(out, p[f*size:(f+1)*size]...)
		}
	}
	return out
}

// bytes is the find tone's next n samples (mono PCM16LE).
func (t *findTone) bytes(n int) []byte {
	s := make([]int16, n)
	t.fill(s)
	out := make([]byte, 2*n)
	for i, v := range s {
		binary.LittleEndian.PutUint16(out[2*i:], uint16(v))
	}
	return out
}
