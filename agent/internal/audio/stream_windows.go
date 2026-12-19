// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package audio

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Remote microphone (PROTOCOL 15, "Remote mic"): the viewing PC captures its mic as 16 kHz mono PCM16
// (StartCapture) and streams it to the viewed PC, which plays it into a virtual audio cable (StartPlayback on
// the cable's render side, found by VirtualMic). Apps there (Wispr Flow, Teams, …) pick the cable's capture side
// ("CABLE Output") as their microphone. Windows has no user-mode way to create a microphone, hence the cable.

const (
	netTarget = pcmRate * 160 / 1000 // frames queued at most on the render side (160 ms of network jitter)
	netPrime  = pcmRate * 60 / 1000  // silence written at start and after an underrun (60 ms)
	netBuf    = 300 * 10000          // REFERENCE_TIME of the render buffer: must hold netTarget
)

// virtualNames are lowercase name fragments of virtual cable render endpoints, best first.
var virtualNames = []string{"cable input", "vb-audio", "voicemeeter input", "voicemeeter aux input", "virtual"}

// VirtualMic finds the render endpoint of a virtual audio cable whose other end is a microphone.
// "" when none is installed.
func VirtualMic() (id, name string) {
	withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		eps, err := scan(en, eRender, stateActive, false)
		if err != nil {
			return err
		}
		for _, frag := range virtualNames {
			for _, e := range eps {
				if !e.phone && strings.Contains(strings.ToLower(e.name+" "+e.iface+" "+e.desc), frag) {
					id, name = e.id, e.name
					return nil
				}
			}
		}
		return nil
	})
	return id, name
}

// MicName is the friendly name of the capture endpoint StartCapture("") would open.
func MicName() string {
	var name string
	withCOM(func() error {
		en, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(en)
		id := defaultID(en, eCapture, eConsole)
		if id == "" {
			id = defaultID(en, eCapture, eCommunications)
		}
		if id == "" {
			return nil
		}
		dev, err := getDevice(en, id)
		if err != nil {
			return err
		}
		defer release(dev)
		if e, err := describe(dev); err == nil {
			name = e.name
		}
		return nil
	})
	return name
}

// stream is a capture or playback loop on its own locked OS thread.
type stream struct {
	stop chan struct{}
	once sync.Once
	done chan struct{}
	pcm  chan []byte // playback only
	// playback only, for Health
	gaps, cut, lost atomic.Uint64
}

// Health says how the sound given to a player was played: gaps is how often it ran out of sound while playing
// (silence was heard), cut how much sound it dropped for arriving faster than it plays.
func (s *stream) Health() (gaps int, cut time.Duration) {
	return int(s.gaps.Load()), time.Duration(s.cut.Load()+s.lost.Load()) * time.Second / pcmRate
}

func (s *stream) Stop() {
	s.once.Do(func() { close(s.stop) })
	<-s.done
}

// Write queues one chunk of 16 kHz mono PCM16 for playback; dropped when the player is behind.
func (s *stream) Write(pcm []byte) {
	select {
	case s.pcm <- pcm:
	case <-s.stop:
	default:
		s.lost.Add(uint64(len(pcm) / frameBytes))
	}
}

// Done is closed when the stream ended (Stop, or the device went away).
func (s *stream) Done() <-chan struct{} { return s.done }

// run starts body on a locked COM thread; body reports readiness through ready exactly once.
func (s *stream) run(name string, body func(p *pipe, ready func(error)) error) error {
	ready := make(chan error, 1)
	go func() {
		defer close(s.done)
		reported := false
		report := func(err error) {
			if !reported {
				reported = true
				ready <- err
			}
		}
		defer func() {
			if r := recover(); r != nil {
				log.Printf("audio: %s panic: %v", name, r)
				report(fmt.Errorf("%s: panic: %v", name, r))
			}
		}()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		uninit, err := coInit()
		if err != nil {
			report(fmt.Errorf("%s: %w", name, err))
			return
		}
		if uninit {
			defer procCoUninitialize.Call()
		}
		p := &pipe{name: name}
		defer p.close()
		if p.en, err = newEnumerator(); err != nil {
			report(err)
			return
		}
		if err := body(p, report); err != nil {
			report(fmt.Errorf("%s: %w", name, err))
			log.Printf("audio: %s stopped: %v", name, err)
		}
	}()
	return <-ready
}

// StartCapture records the mic id ("" = the default recording device) as 16 kHz mono PCM16 and calls onPCM
// with each packet (a fresh slice) on the capture thread; onPCM must not block.
func StartCapture(id string, onPCM func([]byte)) (Stream, error) {
	if id != "" {
		if err := withCOM(func() error { return enumerated(id, eCapture) }); err != nil {
			return nil, err
		}
	}
	s := &stream{stop: make(chan struct{}), done: make(chan struct{})}
	err := s.run("mic capture", func(p *pipe, ready func(error)) error {
		var err error
		if id == "" {
			for _, role := range []int{eConsole, eCommunications} {
				if id = defaultID(p.en, eCapture, role); id != "" {
					break
				}
			}
			if id == "" {
				return errors.New("no microphone")
			}
		}
		if p.capDev, err = getDevice(p.en, id); err != nil {
			return err
		}
		if p.event, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
			return fmt.Errorf("CreateEvent: %w", err)
		}
		if p.capClient, err = activateClient(p.capDev, streamflagsEventCallback, captureBuf); err != nil {
			return err
		}
		if err := hrErr("capture SetEventHandle", comCall(p.capClient, slotACSetEventHandle, uintptr(p.event))); err != nil {
			return err
		}
		if p.capSvc, err = service(p.capClient, &iidIAudioCaptureClient); err != nil {
			return err
		}
		if err := hrErr("capture Start", comCall(p.capClient, slotACStart)); err != nil {
			return err
		}
		p.capStarted = true
		ready(nil)
		for {
			select {
			case <-s.stop:
				return nil
			default:
			}
			ev, err := windows.WaitForSingleObject(p.event, 200)
			if err != nil {
				return fmt.Errorf("WaitForSingleObject: %w", err)
			}
			if ev != windows.WAIT_OBJECT_0 {
				var pad uint32 // a removed device fails here
				if err := hrErr("capture GetCurrentPadding", comCall(p.capClient, slotACGetCurrentPadding, uintptr(unsafe.Pointer(&pad)))); err != nil {
					return err
				}
				continue
			}
			for {
				var next uint32
				if err := hrErr("capture GetNextPacketSize", comCall(p.capSvc, slotGetNextPacketSize, uintptr(unsafe.Pointer(&next)))); err != nil {
					return err
				}
				if next == 0 {
					break
				}
				var data unsafe.Pointer
				var frames, flags uint32
				hr := comCall(p.capSvc, slotGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)),
					uintptr(unsafe.Pointer(&flags)), 0, 0)
				if uint32(hr) == audclntSBufferEmpty {
					break
				}
				if err := hrErr("capture GetBuffer", hr); err != nil {
					return err
				}
				buf := make([]byte, int(frames)*frameBytes)
				if flags&bufferflagsSilent == 0 && data != nil {
					copy(buf, unsafe.Slice((*byte)(data), len(buf)))
				}
				if err := hrErr("capture ReleaseBuffer", comCall(p.capSvc, slotReleaseBuffer, uintptr(frames))); err != nil {
					return err
				}
				if len(buf) > 0 {
					onPCM(buf)
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// StartPlayback plays 16 kHz mono PCM16 written with Write on the render endpoint id until Stop.
func StartPlayback(id string) (Player, error) {
	if id == "" {
		return nil, ErrUnknownEndpoint
	}
	if err := withCOM(func() error { return enumerated(id, eRender) }); err != nil {
		return nil, err
	}
	s := &stream{stop: make(chan struct{}), done: make(chan struct{}), pcm: make(chan []byte, 64)}
	err := s.run("mic playback", func(p *pipe, ready func(error)) error {
		var err error
		p.target, p.prime = netTarget, netPrime
		if p.renDev, err = getDevice(p.en, id); err != nil {
			return err
		}
		if p.renClient, err = activateClient(p.renDev, 0, netBuf); err != nil {
			return err
		}
		if err := hrErr("render GetBufferSize", comCall(p.renClient, slotACGetBufferSize, uintptr(unsafe.Pointer(&p.renFrames)))); err != nil {
			return err
		}
		if p.renSvc, err = service(p.renClient, &iidIAudioRenderClient); err != nil {
			return err
		}
		if err := p.write(nil, 0, true); err != nil {
			return err
		}
		if err := hrErr("render Start", comCall(p.renClient, slotACStart)); err != nil {
			return err
		}
		p.renRun = true
		ready(nil)
		for {
			select {
			case <-s.stop:
				return nil
			case b := <-s.pcm:
				if n := len(b) / frameBytes; n > 0 {
					if err := p.write(unsafe.Pointer(&b[0]), uint32(n), false); err != nil {
						return err
					}
					s.gaps.Store(p.gaps)
					s.cut.Store(p.cut)
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}
