// SPDX-License-Identifier: GPL-3.0-or-later

package audio

// What the Mac plays, for listening to it on a phone (PROTOCOL 29, "listen"): ScreenCaptureKit's audio capture
// (macOS 13+; Orbit needs 14), which macOS grants with the Screen & System Audio Recording permission (it asks the
// first time). The stream captures the main display's audio mix without Orbit's own sound, at 48 kHz stereo; its
// video is 2×2 pixels and thrown away. Sample buffers arrive on a dispatch queue of their own and are converted
// in Go to 48 kHz stereo PCM16 (Converter), like Windows' loopback.

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// SCStreamOutputType.
const (
	scOutputScreen = 0
	scOutputAudio  = 1
)

// AudioStreamBasicDescription's format flags Orbit reads.
const (
	asbdFloat          = 1 << 0 // kAudioFormatFlagIsFloat
	asbdNonInterleaved = 1 << 5 // kAudioFormatFlagIsNonInterleaved
)

var sck struct {
	once       sync.Once
	ok         bool
	queue      uintptr // the sample handler's serial dispatch queue
	formatDesc func(sbuf uintptr) uintptr
	streamDesc func(desc uintptr) uintptr
	bufferList func(sbuf uintptr, sizeOut *uintptr, list unsafe.Pointer, size uintptr, bbsa, bbma uintptr, flags uint32, block *uintptr) int32
	cfRelease  func(cf uintptr)

	mu   sync.Mutex
	live map[cocoa.ID]*scLoop // the running captures by output object: a meeting's and the phone's can run at once
}

var scQueueLabel = []byte("orbit.audio.loopback\x00")

// screenCaptureKit binds ScreenCaptureKit, the Core Media calls and the output class once.
func screenCaptureKit() bool {
	sck.once.Do(func() {
		if cocoa.Load("ScreenCaptureKit") == 0 || cocoa.Class("SCStream") == 0 {
			return
		}
		var queueCreate func(label unsafe.Pointer, attr uintptr) uintptr
		sck.ok = cocoa.Func(&sck.formatDesc, "CoreMedia", "CMSampleBufferGetFormatDescription") &&
			cocoa.Func(&sck.streamDesc, "CoreMedia", "CMAudioFormatDescriptionGetStreamBasicDescription") &&
			cocoa.Func(&sck.bufferList, "CoreMedia", "CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer") &&
			cocoa.Func(&sck.cfRelease, "CoreFoundation", "CFRelease") &&
			cocoa.Func(&queueCreate, "", "dispatch_queue_create")
		if !sck.ok {
			return
		}
		sck.queue = queueCreate(unsafe.Pointer(&scQueueLabel[0]), 0) // serial
		cocoa.Define("OrbitLoopbackOutput", "NSObject", []string{"SCStreamOutput", "SCStreamDelegate"},
			cocoa.Method{Sel: "stream:didOutputSampleBuffer:ofType:", Fn: func(self cocoa.ID, _ cocoa.SEL, stream cocoa.ID, sbuf uintptr, typ int64) {
				defer cocoa.Recover("loopback")
				if typ == scOutputAudio {
					scSample(self, sbuf)
				}
			}},
			cocoa.Method{Sel: "stream:didStopWithError:", Fn: func(self cocoa.ID, _ cocoa.SEL, stream, err cocoa.ID) {
				defer cocoa.Recover("loopback")
				if l := scLoopOf(self); l != nil {
					log.Printf("audio: loopback capture stopped by macOS: %s", nsError(err))
					go l.Stop()
				}
			}})
	})
	return sck.ok
}

// LoopbackAvailable: the Mac can capture what it plays (ScreenCaptureKit; the permission is asked when it starts).
func LoopbackAvailable() bool { return screenCaptureKit() }

// scLoop is one running capture.
type scLoop struct {
	out    cocoa.ID // the OrbitLoopbackOutput (output and delegate)
	stream cocoa.ID
	onPCM  func([]byte)

	mu   sync.Mutex // the converter and its format (the dispatch queue is serial; Stop reads too)
	f    PCMFormat
	conv *Converter

	stopOnce sync.Once
	done     chan struct{}
}

func scLoopOf(out cocoa.ID) *scLoop {
	sck.mu.Lock()
	defer sck.mu.Unlock()
	return sck.live[out]
}

// nsError is an NSError's description ("" for nil).
func nsError(err cocoa.ID) string {
	if err == 0 {
		return "no error"
	}
	return cocoa.GoString(cocoa.Send(err, "localizedDescription"))
}

// StartLoopback captures what the Mac plays as 48 kHz stereo PCM16 and calls onPCM with each packet (a fresh slice)
// on the capture queue; onPCM must not block. Nothing is delivered while nothing plays (the caller fills silence).
func StartLoopback(onPCM func([]byte)) (Stream, error) {
	if !screenCaptureKit() {
		return nil, errors.New("audio: ScreenCaptureKit is missing")
	}
	content, err := scShareable()
	if err != nil {
		return nil, err
	}
	l := &scLoop{onPCM: onPCM, done: make(chan struct{})}
	var startErr error
	cocoa.Pool(func() {
		defer cocoa.Release(content)
		displays := cocoa.Items(cocoa.Send(content, "displays"))
		if len(displays) == 0 {
			startErr = errors.New("audio: no display to capture the sound of")
			return
		}
		filter := cocoa.Send(cocoa.Send(cocoa.Class("SCContentFilter"), "alloc"), "initWithDisplay:excludingWindows:",
			displays[0], cocoa.Array())
		defer cocoa.Release(filter)
		cfg := cocoa.New("SCStreamConfiguration")
		defer cocoa.Release(cfg)
		cocoa.Send(cfg, "setCapturesAudio:", true)
		cocoa.Send(cfg, "setExcludesCurrentProcessAudio:", true) // not Orbit's own sounds (a ring, a call)
		cocoa.Send(cfg, "setSampleRate:", int64(ListenRate))
		cocoa.Send(cfg, "setChannelCount:", int64(ListenChannels))
		cocoa.Send(cfg, "setWidth:", uint64(2)) // the video nobody looks at: as small as it gets
		cocoa.Send(cfg, "setHeight:", uint64(2))
		cocoa.Send(cfg, "setQueueDepth:", int64(3))
		l.out = cocoa.New("OrbitLoopbackOutput")
		l.stream = cocoa.Send(cocoa.Send(cocoa.Class("SCStream"), "alloc"), "initWithFilter:configuration:delegate:",
			filter, cfg, l.out)
		if l.stream == 0 {
			startErr = errors.New("audio: couldn't make the capture stream")
			return
		}
		for _, typ := range []int64{scOutputScreen, scOutputAudio} { // with a screen output macOS doesn't log every dropped frame
			var nerr cocoa.ID
			if !cocoa.Get[bool](l.stream, "addStreamOutput:type:sampleHandlerQueue:error:", l.out, typ, sck.queue,
				unsafe.Pointer(&nerr)) {
				startErr = fmt.Errorf("audio: capture output: %s", nsError(nerr))
				return
			}
		}
	})
	if startErr == nil {
		sck.mu.Lock()
		if sck.live == nil {
			sck.live = map[cocoa.ID]*scLoop{}
		}
		sck.live[l.out] = l
		sck.mu.Unlock()
		startErr = scCall(l.stream, "startCaptureWithCompletionHandler:")
	}
	if startErr != nil {
		l.Stop()
		return nil, startErr
	}
	return l, nil
}

// scShareable is the shareable content (displays) as macOS reports it (retained): asking for it is what shows
// the Screen & System Audio Recording prompt the first time; denied, it fails.
func scShareable() (cocoa.ID, error) {
	type answer struct {
		content cocoa.ID
		err     string
	}
	got := make(chan answer, 1)
	cocoa.Pool(func() {
		blk := cocoa.Block(func(_ objc.Block, content, err cocoa.ID) {
			a := answer{}
			if content != 0 {
				a.content = cocoa.Retain(content)
			} else {
				a.err = nsError(err)
			}
			got <- a
		})
		cocoa.Send(cocoa.Class("SCShareableContent"), "getShareableContentWithCompletionHandler:", blk)
		blk.Release()
	})
	select {
	case a := <-got:
		if a.content == 0 {
			return 0, fmt.Errorf("audio: can't capture this Mac's sound (allow Orbithread in System Settings → Privacy & Security → Screen & System Audio Recording): %s", a.err)
		}
		return a.content, nil
	case <-time.After(30 * time.Second): // the first time macOS waits for the user's answer
		return 0, errors.New("audio: macOS didn't answer the screen recording check")
	}
}

// scCall sends sel (a method taking only a completion handler with an NSError) and waits for it.
func scCall(stream cocoa.ID, sel string) error {
	got := make(chan string, 1)
	cocoa.Pool(func() {
		blk := cocoa.Block(func(_ objc.Block, err cocoa.ID) {
			msg := ""
			if err != 0 {
				msg = nsError(err)
			}
			got <- msg
		})
		cocoa.Send(stream, sel, blk)
		blk.Release()
	})
	select {
	case msg := <-got:
		if msg != "" {
			return fmt.Errorf("audio: loopback capture: %s", msg)
		}
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("audio: loopback capture didn't answer")
	}
}

// Stop ends the capture and frees the stream.
func (l *scLoop) Stop() {
	l.stopOnce.Do(func() {
		sck.mu.Lock()
		if sck.live[l.out] == l {
			delete(sck.live, l.out)
		}
		sck.mu.Unlock()
		if l.stream != 0 {
			if err := scCall(l.stream, "stopCaptureWithCompletionHandler:"); err != nil {
				log.Printf("%v", err)
			}
			cocoa.Release(l.stream)
		}
		if l.out != 0 {
			cocoa.Release(l.out)
		}
		close(l.done)
	})
	<-l.done
}

func (l *scLoop) Done() <-chan struct{} { return l.done }

// scSample hands one audio sample buffer of the capture out to its onPCM, converted. On the capture queue.
func scSample(out cocoa.ID, sbuf uintptr) {
	l := scLoopOf(out)
	if l == nil || sbuf == 0 {
		return
	}
	desc := sck.formatDesc(sbuf)
	if desc == 0 {
		return
	}
	ap := sck.streamDesc(desc)
	if ap == 0 {
		return
	}
	a := *(*asbd)(cocoa.Ptr(ap))
	if a.FormatID != fourCC("lpcm") {
		return
	}
	var need uintptr
	if sck.bufferList(sbuf, &need, nil, 0, 0, 0, 0, nil) != 0 || need == 0 || need > 1<<16 {
		return
	}
	list := make([]byte, need)
	var block uintptr
	if sck.bufferList(sbuf, nil, unsafe.Pointer(&list[0]), need, 0, 0, 1 /* 16-byte alignment */, &block) != 0 {
		return
	}
	defer sck.cfRelease(block)
	planes := audioBuffers(list)
	if len(planes) == 0 {
		return
	}
	f := PCMFormat{Rate: int(a.SampleRate), Channels: int(a.ChannelsPerFrame), Bits: int(a.BitsPerChannel), Float: a.FormatFlags&asbdFloat != 0}
	data := planes[0]
	if a.FormatFlags&asbdNonInterleaved != 0 && len(planes) > 1 {
		data = interleave(planes, f.Bits/8)
	}
	l.mu.Lock()
	if f != l.f || l.conv == nil {
		l.f, l.conv = f, NewConverter(f)
	}
	conv := l.conv
	var pcm []byte
	if conv != nil {
		pcm = conv.Convert(data)
	}
	l.mu.Unlock()
	if len(pcm) > 0 {
		l.onPCM(pcm)
	}
}

// audioBuffers reads an AudioBufferList (UInt32 count, then {UInt32 channels, UInt32 bytes, void *data} at 8 + 16 i)
// as the slices of its buffers (Core Media's memory: valid until the block buffer is released).
func audioBuffers(list []byte) [][]byte {
	if len(list) < 8 {
		return nil
	}
	n := int(*(*uint32)(unsafe.Pointer(&list[0])))
	var out [][]byte
	for i := 0; i < n && 8+16*i+16 <= len(list); i++ {
		b := list[8+16*i:]
		size := *(*uint32)(unsafe.Pointer(&b[4]))
		data := *(*uintptr)(unsafe.Pointer(&b[8]))
		if data == 0 || size == 0 {
			continue
		}
		out = append(out, unsafe.Slice((*byte)(cocoa.Ptr(data)), size))
	}
	return out
}
