// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package audio

// Linux audio streams through the sound server's own tools, run as child processes that read or write raw PCM16 on a
// pipe: pw-cat (PipeWire 1.2 and later) when PipeWire runs, else pacat (PulseAudio's pulseaudio-utils, which also talks to
// pipewire-pulse). No cgo and no library to link: the static binary keeps running on any desktop, and a stream that
// dies takes nothing with it. Each process gets SIGKILL when Orbit exits (Pdeathsig).
//
//   - StartCapture: a microphone (16 kHz mono) for a remote mic or Voice.
//   - StartPlayback / StartRender: PCM written by the network, on a given sink (Orbit's virtual mic, a phone's
//     audio). Writes are dropped while the player is behind (at most playQueue packets wait), as on Windows.
//   - Ring / StopRing: the find tone on one sink only (pw-cat --target, pacat --device), the default output left alone.
//   - VirtualMic: Orbit's own virtual microphone, made on first use with pactl (module-null-sink plus a
//     module-remap-source of its monitor; pipewire-pulse runs both modules too), so call apps list "Orbit Mic".

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// pipewireRunning: PipeWire's socket is there (pw-cat would talk to it).
func pipewireRunning() bool {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	_, err := os.Stat(filepath.Join(dir, cmpOr(os.Getenv("PIPEWIRE_REMOTE"), "pipewire-0")))
	return err == nil
}

// usePwCat: stream with pw-cat (PipeWire) rather than pacat. pw-cat reads and writes raw PCM on a pipe from PipeWire
// 1.2 (--raw); older ones (Ubuntu 24.04 has 1.0) want a sound file there, so pacat (through pipewire-pulse) streams.
func usePwCat() bool {
	pwCatRaw.once.Do(func() {
		if have("pw-cat") {
			out, _ := exec.Command("pw-cat", "--help").CombinedOutput()
			pwCatRaw.ok = strings.Contains(string(out), "--raw")
		}
	})
	return pwCatRaw.ok && pipewireRunning()
}

var pwCatRaw struct {
	once sync.Once
	ok   bool
}

var errNoStreamTool = errors.New("audio: install pipewire-bin (pw-cat) or pulseaudio-utils (pacat)")

// streamCmd is the command line for a raw PCM16 stream on node target ("" = the default device). monitor records
// what sink target (or the default sink) plays.
func streamCmd(record bool, target string, rate, channels int, monitor bool) (string, []string, error) {
	const latency = 60 // ms: low enough for a call, enough for a busy desktop
	switch {
	case usePwCat():
		return "pw-cat", pwCatArgs(record, target, rate, channels, monitor, latency), nil
	case have("pacat"):
		if monitor {
			target = cmpOr(target, "@DEFAULT_SINK@") + ".monitor"
			if target == "@DEFAULT_SINK@.monitor" {
				target = "@DEFAULT_MONITOR@"
			}
		}
		return "pacat", pacatArgs(record, target, rate, channels, latency), nil
	}
	return "", nil, errNoStreamTool
}

// playQueue is how many packets may wait for a player (Write drops beyond).
const playQueue = 8

// procStream is a pw-cat / pacat process carrying one stream.
type procStream struct {
	cmd  *exec.Cmd
	in   *os.File    // the player's stdin (nil when recording)
	q    chan []byte // packets waiting for the player
	quit chan struct{}
	done chan struct{}
	stop sync.Once
	tail *tailBuf
}

// tailBuf keeps the end of a tool's stderr for the error message.
type tailBuf struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// startProc starts name args. A recorder calls onPCM with each packet of chunk bytes (a fresh slice); a player gets
// what Write queues.
func startProc(name string, args []string, onPCM func([]byte), chunk int) (*procStream, error) {
	s := &procStream{cmd: exec.Command(name, args...), quit: make(chan struct{}), done: make(chan struct{}), tail: &tailBuf{}}
	s.cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "PULSE_PROP=application.name=Orbithread")
	s.cmd.Stderr = s.tail
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var out io.ReadCloser
	if onPCM != nil {
		var err error
		if out, err = s.cmd.StdoutPipe(); err != nil {
			return nil, err
		}
	} else {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		// A small pipe: what waits in it is latency (the player reads as its buffer asks).
		unix.FcntlInt(w.Fd(), unix.F_SETPIPE_SZ, 4096)
		s.cmd.Stdin, s.in, s.q = r, w, make(chan []byte, playQueue)
		defer r.Close()
	}
	if err := s.cmd.Start(); err != nil {
		if s.in != nil {
			s.in.Close()
		}
		return nil, fmt.Errorf("audio: couldn't start %s: %w", name, err)
	}
	waited := make(chan struct{})
	go func() {
		err := s.cmd.Wait()
		select {
		case <-s.quit:
		default:
			if msg := s.tail.String(); msg != "" {
				log.Printf("audio: %s ended: %s", name, msg)
			} else if err != nil {
				log.Printf("audio: %s ended: %v", name, err)
			}
		}
		close(waited)
	}()
	go func() {
		defer close(s.done)
		if onPCM != nil {
			br := bufio.NewReaderSize(out, chunk*4)
			for {
				buf := make([]byte, chunk)
				if _, err := io.ReadFull(br, buf); err != nil {
					break
				}
				onPCM(buf)
			}
		} else {
			s.feed()
		}
		<-waited
	}()
	return s, nil
}

// feed writes queued packets to the player until Stop or the player ends.
func (s *procStream) feed() {
	defer s.in.Close()
	for {
		select {
		case <-s.quit:
			return
		case p := <-s.q:
			if _, err := s.in.Write(p); err != nil {
				s.Stop()
				return
			}
		}
	}
}

// Write queues pcm for the player; dropped when playQueue packets already wait.
func (s *procStream) Write(pcm []byte) {
	if s.q == nil {
		return
	}
	select {
	case <-s.quit:
	case s.q <- pcm:
	default:
	}
}

// Stop ends the stream: the process is stopped (SIGTERM, then SIGKILL).
func (s *procStream) Stop() {
	s.stop.Do(func() {
		close(s.quit)
		if s.cmd.Process != nil {
			s.cmd.Process.Signal(syscall.SIGTERM)
			go func() {
				select {
				case <-s.done:
				case <-time.After(time.Second):
					s.cmd.Process.Kill()
				}
			}()
		}
	})
}

func (s *procStream) Done() <-chan struct{} { return s.done }

// startStream starts a raw stream of rate / channels on node target; a recorder delivers 20 ms packets to onPCM.
func startStream(record bool, target string, rate, channels int, monitor bool, onPCM func([]byte)) (*procStream, error) {
	name, args, err := streamCmd(record, target, rate, channels, monitor)
	if err != nil {
		return nil, err
	}
	s, err := startProc(name, args, onPCM, rate/50*channels*2)
	if err != nil {
		return nil, err
	}
	// A tool that can't reach the server or the device quits at once: say so rather than return a dead stream.
	select {
	case <-s.done:
		msg := cmpOr(s.tail.String(), "it ended at once")
		return nil, fmt.Errorf("audio: %s: %s", name, msg)
	case <-time.After(150 * time.Millisecond):
	}
	return s, nil
}

// nodeName is the node of endpoint id with flow ("" = the default device), checked against the devices.
func nodeName(id, flow string) (string, error) {
	if id == "" {
		return "", nil
	}
	f, name, ok := macEndpoint(id)
	if !ok || f != flow {
		return "", ErrUnknownEndpoint
	}
	if _, err := node(id); err != nil {
		return "", err
	}
	return name, nil
}

// StartCapture records the mic id ("" = the default source) as 16 kHz mono PCM16 and calls onPCM with each 20 ms
// packet (a fresh slice); onPCM must not block.
func StartCapture(id string, onPCM func([]byte)) (Stream, error) {
	name, err := nodeName(id, "capture")
	if err != nil {
		return nil, err
	}
	s, err := startStream(true, name, 16000, 1, false, onPCM)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// StartPlayback plays 16 kHz mono PCM16 written with Write on playback endpoint id (Orbit's virtual mic,
// VirtualMic) until Stop.
func StartPlayback(id string) (Player, error) {
	name, err := nodeName(id, "render")
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrUnknownEndpoint
	}
	s, err := startStream(false, name, 16000, 1, false, nil)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// StartRender plays PCM16LE of rate / channels written with Write on playback endpoint id ("" = the default
// output) until Stop.
func StartRender(id string, rate, channels int) (Player, error) {
	if rate < 8000 || rate > 192000 || channels < 1 || channels > 2 {
		return nil, errors.New("audio: unsupported render format")
	}
	name, err := nodeName(id, "render")
	if err != nil {
		return nil, err
	}
	s, err := startStream(false, name, rate, channels, false, nil)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// The find tone plays at this rate (mono): its beeps reach 3.15 kHz.
const ringRate = 48000

var rings = struct {
	sync.Mutex
	m map[string]*procStream
}{m: map[string]*procStream{}}

// Ring plays the find tone on playback endpoint id for at most d, on that device only (the default output, the
// volume and mute stay as they are). key names the ring for StopRing; ringing the same key again restarts it.
func Ring(key, id string, d time.Duration) error {
	StopRing(key)
	name, err := nodeName(id, "render")
	if err != nil {
		return err
	}
	if name == "" {
		return ErrUnknownEndpoint
	}
	s, err := startStream(false, name, ringRate, 1, false, nil)
	if err != nil {
		return fmt.Errorf("couldn't play on that device: %w", err)
	}
	rings.Lock()
	rings.m[key] = s
	rings.Unlock()
	go func() { // the tone, paced by the player reading its pipe
		t := &findTone{rate: ringRate}
		samples := make([]int16, ringRate/50)
		for {
			t.fill(samples)
			buf := make([]byte, 2*len(samples))
			for i, v := range samples {
				binary.LittleEndian.PutUint16(buf[2*i:], uint16(v))
			}
			select {
			case <-s.quit:
				return
			case s.q <- buf:
			}
		}
	}()
	go func() {
		select {
		case <-time.After(d):
			s.Stop()
		case <-s.done:
		}
		rings.Lock()
		if rings.m[key] == s {
			delete(rings.m, key)
		}
		rings.Unlock()
	}()
	return nil
}

// StopRing stops the ring named key; it reports whether one was playing.
func StopRing(key string) bool {
	rings.Lock()
	s := rings.m[key]
	delete(rings.m, key)
	rings.Unlock()
	if s == nil {
		return false
	}
	s.Stop()
	return true
}

var orbitMicMu sync.Mutex

// VirtualMic is Orbit's virtual microphone a remote mic plays into: its id is the null sink's playback side, its
// name what call apps list. It is made on first use (pactl load-module) and stays until the sound server restarts;
// "" when pactl is missing or the server refuses the modules.
func VirtualMic() (id, name string) {
	orbitMicMu.Lock()
	defer orbitMicMu.Unlock()
	if err := ensureOrbitMic(); err != nil {
		log.Printf("audio: virtual mic: %v", err)
		return "", ""
	}
	return macOut + orbitMicSink, orbitMicName
}

// ensureOrbitMic loads the null sink and the remapped source that are missing.
func ensureOrbitMic() error {
	if !have("pactl") {
		return errors.New("needs pactl (sudo apt install pulseaudio-utils)")
	}
	ns, err := nodes()
	if err != nil {
		return err
	}
	var sink, source bool
	for _, n := range ns {
		sink = sink || n.Out && n.Name == orbitMicSink
		source = source || !n.Out && !n.Monitor && n.Name == orbitMicSource
	}
	if !sink {
		if _, err := run("pactl", "load-module", "module-null-sink", "sink_name="+orbitMicSink,
			// The module argument is quoted as a whole, the description inside it (PulseAudio's modargs and
			// proplist; pipewire-pulse parses the same).
			`sink_properties='device.description="Orbithread Mic (playback)" node.virtual=true'`,
			"channels=1", "rate=48000"); err != nil {
			return err
		}
	}
	if !source {
		if _, err := run("pactl", "load-module", "module-remap-source", "master="+orbitMicSink+".monitor",
			"source_name="+orbitMicSource, `source_properties='device.description="`+orbitMicName+`"'`,
			"channels=1"); err != nil {
			return err
		}
	}
	return nil
}
