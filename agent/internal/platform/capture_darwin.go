// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// Screen capture on macOS through ScreenCaptureKit (macOS 14+, the minimum Orbit supports), the API that replaced
// CGDisplayCreateImage and CGWindowListCreateImage:
//   - a running capture (SCStream) of one display delivers BGRA frames only when the screen changes, on a serial
//     dispatch queue of its own; the latest one is copied into a buffer of Orbit's. It feeds the JPEG tile stream
//     (OpenScreen, screen_darwin.go) and the H.264 video stream (OpenDuplicator, video_darwin.go);
//   - single pictures (a recorded meeting's screenshots, meetshot_darwin.go) come from SCScreenshotManager, of a
//     display or of one window drawn on its own (desktop independent: never the windows in front of it).
//
// Both need Screen Recording access: screenAccess (screen_darwin.go) asks once per run and fails with a clear error.
// When ScreenCaptureKit can't start, OpenScreen falls back to the Quartz capture (screen_darwin.go).

const (
	sckWait     = 5 * time.Second        // ScreenCaptureKit's answers (content, start, a screenshot)
	sckFirst    = 2 * time.Second        // a new capture's first frame
	sckBGRA     = 0x42475241             // kCVPixelFormatType_32BGRA ('BGRA')
	sckStatusOK = 0                      // SCFrameStatusComplete
	sckStarted  = 4                      // SCFrameStatusStarted: the first frame
	sckDeclined = -3801                  // SCStreamErrorUserDeclined: no Screen Recording access
	sckLockRead = 1                      // kCVPixelBufferLock_ReadOnly
	sckMaxSide  = 16384                  // px: a bigger capture is refused
	sckIdleWait = 250 * time.Millisecond // stop waits this long for ScreenCaptureKit
)

// cmTime is CMTime.
type cmTime struct {
	Value     int64
	Timescale int32
	Flags     uint32 // kCMTimeFlags_Valid = 1
	Epoch     int64
}

var sck struct {
	once sync.Once
	err  error

	imageBuffer func(sbuf uintptr) uintptr                       // CMSampleBufferGetImageBuffer
	attachments func(sbuf uintptr, create bool) uintptr          // CMSampleBufferGetSampleAttachmentsArray
	lock        func(pb uintptr, flags uint64) int32             // CVPixelBufferLockBaseAddress
	unlock      func(pb uintptr, flags uint64) int32             // CVPixelBufferUnlockBaseAddress
	base        func(pb uintptr) uintptr                         // CVPixelBufferGetBaseAddress
	bpr         func(pb uintptr) uint64                          // CVPixelBufferGetBytesPerRow
	width       func(pb uintptr) uint64                          // CVPixelBufferGetWidth
	height      func(pb uintptr) uint64                          // CVPixelBufferGetHeight
	queueCreate func(label unsafe.Pointer, attr uintptr) uintptr // dispatch_queue_create
	imgW        func(img uintptr) uint64                         // CGImageGetWidth
	imgH        func(img uintptr) uint64                         // CGImageGetHeight
	imgRetain   func(img uintptr) uintptr                        // CGImageRetain

	statusKey ID // SCStreamFrameInfoStatus
}

// sckQueueLabel is the capture queues' label (C string; kept for the process's life).
var sckQueueLabel = []byte("orbit.screencapture\x00")

// loadSCK loads ScreenCaptureKit and the CoreMedia / CoreVideo functions its frames need.
func loadSCK() error {
	sck.once.Do(func() {
		if err := loadCG(); err != nil {
			sck.err = err
			return
		}
		cocoa.Load("ScreenCaptureKit")
		if cocoa.Class("SCStream") == 0 || cocoa.Class("SCShareableContent") == 0 || cocoa.Class("SCScreenshotManager") == 0 {
			sck.err = errors.New("ScreenCaptureKit is missing (Orbithread needs macOS 14 or later)")
			return
		}
		need := func(f any, fw, name string) {
			if !cocoa.Func(f, fw, name) && sck.err == nil {
				sck.err = fmt.Errorf("screen capture: %s is missing on this macOS", name)
			}
		}
		need(&sck.imageBuffer, "CoreMedia", "CMSampleBufferGetImageBuffer")
		need(&sck.attachments, "CoreMedia", "CMSampleBufferGetSampleAttachmentsArray")
		need(&sck.lock, "CoreVideo", "CVPixelBufferLockBaseAddress")
		need(&sck.unlock, "CoreVideo", "CVPixelBufferUnlockBaseAddress")
		need(&sck.base, "CoreVideo", "CVPixelBufferGetBaseAddress")
		need(&sck.bpr, "CoreVideo", "CVPixelBufferGetBytesPerRow")
		need(&sck.width, "CoreVideo", "CVPixelBufferGetWidth")
		need(&sck.height, "CoreVideo", "CVPixelBufferGetHeight")
		need(&sck.queueCreate, "", "dispatch_queue_create")
		need(&sck.imgW, "CoreGraphics", "CGImageGetWidth")
		need(&sck.imgH, "CoreGraphics", "CGImageGetHeight")
		need(&sck.imgRetain, "CoreGraphics", "CGImageRetain")
		sck.statusKey = cocoa.StringConst("ScreenCaptureKit", "SCStreamFrameInfoStatus")
	})
	return sck.err
}

// sckError turns ScreenCaptureKit's NSError into an error (errNoRecording when access was refused).
func sckError(what string, nserr ID) error {
	if nserr == 0 {
		return fmt.Errorf("%s failed", what)
	}
	if cocoa.Get[int64](nserr, "code") == sckDeclined {
		return errNoRecording
	}
	return fmt.Errorf("%s: %s", what, cocoa.GoString(cocoa.Send(nserr, "localizedDescription")))
}

// sckContent is the shareable content (displays, on-screen windows), retained: release it. Desktop elements (the
// wallpaper, desktop icons) aren't in its windows.
func sckContent() (ID, error) {
	if err := loadSCK(); err != nil {
		return 0, err
	}
	if err := screenAccess(); err != nil {
		return 0, err
	}
	type result struct {
		content ID
		err     error
	}
	ch := make(chan result, 1)
	cocoa.Pool(func() {
		blk := cocoa.Block(func(_ objc.Block, content, nserr ID) {
			defer cocoa.Recover("shareable content")
			if content == 0 {
				ch <- result{err: sckError("listing what can be captured", nserr)}
				return
			}
			ch <- result{content: cocoa.Retain(content)}
		})
		cocoa.Send(cocoa.Class("SCShareableContent"), "getShareableContentExcludingDesktopWindows:onScreenWindowsOnly:completionHandler:",
			true, true, blk)
		blk.Release()
	})
	select {
	case r := <-ch:
		return r.content, r.err
	case <-time.After(sckWait):
		go func() { cocoa.Release((<-ch).content) }()
		return 0, errors.New("ScreenCaptureKit didn't answer")
	}
}

// sckDisplay finds display id in content (0 when it isn't there).
func sckDisplay(content ID, id uint32) ID {
	for _, d := range cocoa.Items(cocoa.Send(content, "displays")) {
		if cocoa.Get[uint32](d, "displayID") == id {
			return d
		}
	}
	return 0
}

// sckWindow finds window id (a CGWindowID) in content (0 when it isn't on screen).
func sckWindow(content ID, id uint32) ID {
	for _, w := range cocoa.Items(cocoa.Send(content, "windows")) {
		if cocoa.Get[uint32](w, "windowID") == id {
			return w
		}
	}
	return 0
}

// sckDisplayFilter is an autoreleased content filter of the whole display.
func sckDisplayFilter(display ID) ID {
	f := cocoa.Send(cocoa.Send(cocoa.Class("SCContentFilter"), "alloc"), "initWithDisplay:excludingWindows:", display, cocoa.Array())
	return cocoa.Send(f, "autorelease")
}

// sckConfig is an autoreleased stream configuration: w×h BGRA pixels in sRGB, the pointer drawn in or not.
func sckConfig(w, h int, cursor bool) ID {
	cfg := cocoa.Send(cocoa.New("SCStreamConfiguration"), "autorelease")
	cocoa.Send(cfg, "setWidth:", uint64(w))
	cocoa.Send(cfg, "setHeight:", uint64(h))
	cocoa.Send(cfg, "setPixelFormat:", uint32(sckBGRA))
	cocoa.Send(cfg, "setShowsCursor:", cursor)
	cocoa.Send(cfg, "setScalesToFit:", true)
	if cs := cocoa.StringConst("CoreGraphics", "kCGColorSpaceSRGB"); cs != 0 {
		cocoa.Send(cfg, "setColorSpaceName:", cs)
	}
	return cfg
}

// ---- running capture ---------------------------------------------------------------------------------------------

// sckStream is a running capture: the latest complete frame (tight BGRA rows) is copied into back on the capture
// queue; take hands it out by swapping buffers, so a frame handed out stays valid until the next take.
type sckStream struct {
	stream ID
	output ID // OrbitStreamOutput (pooled: see sckOutputs)
	queue  uintptr
	w, h   int

	mu    sync.Mutex
	back  []byte
	seq   uint64 // frames copied
	err   error  // the capture stopped
	ready chan struct{}

	front    []byte
	frontSeq uint64
}

var (
	sckOutputs    cocoa.Ivar[*sckStream] // output object → its capture
	sckOutputPool struct {
		sync.Mutex
		free []ID
	}
	dispatchRelease = sync.OnceValue(func() func(uintptr) {
		var f func(uintptr)
		if !cocoa.Func(&f, "", "dispatch_release") {
			return func(uintptr) {}
		}
		return f
	})
)

// sckOutputClass receives the frames (SCStreamOutput) and the stop (SCStreamDelegate). An output object is reused
// by later captures instead of freed (ScreenCaptureKit may still call it once after a stop): the stream argument
// tells a late frame from the current capture's.
func sckOutputClass() ID {
	return cocoa.Define("OrbitStreamOutput", "NSObject", []string{"SCStreamOutput", "SCStreamDelegate"},
		cocoa.Method{Sel: "stream:didOutputSampleBuffer:ofType:", Fn: func(self ID, _ cocoa.SEL, stream, sbuf ID, typ int64) {
			defer cocoa.Recover("screen capture")
			if s := sckOutputs.Get(self); s != nil && typ == 0 && stream == s.stream {
				s.frame(uintptr(sbuf))
			}
		}},
		cocoa.Method{Sel: "stream:didStopWithError:", Fn: func(self ID, _ cocoa.SEL, stream, nserr ID) {
			defer cocoa.Recover("screen capture")
			if s := sckOutputs.Get(self); s != nil && stream == s.stream {
				s.stopped(sckError("screen capture", nserr))
			}
		}},
	)
}

// startSCKStream captures filter at w×h pixels, at most fps frames a second, and waits for the first frame (up to
// sckFirst: a still screen may send none at first; the front buffer is black until one comes).
func startSCKStream(filter ID, w, h, fps int, cursor bool) (*sckStream, error) {
	if w <= 0 || h <= 0 || w > sckMaxSide || h > sckMaxSide {
		return nil, errors.New("invalid capture size")
	}
	s := &sckStream{w: w, h: h, ready: make(chan struct{}, 1), front: make([]byte, w*h*4)}
	var err error
	cocoa.Pool(func() { err = s.start(filter, fps, cursor) })
	if err != nil {
		s.close()
		return nil, err
	}
	select {
	case <-s.ready:
		s.ready <- struct{}{} // still news for the first take
	case <-time.After(sckFirst):
	}
	return s, nil
}

func (s *sckStream) start(filter ID, fps int, cursor bool) error {
	cfg := sckConfig(s.w, s.h, cursor)
	cocoa.Send(cfg, "setQueueDepth:", int64(5))
	cocoa.Send(cfg, "setMinimumFrameInterval:", cmTime{Value: 1, Timescale: int32(max(fps, 1)), Flags: 1})

	sckOutputPool.Lock()
	if n := len(sckOutputPool.free); n > 0 {
		s.output, sckOutputPool.free = sckOutputPool.free[n-1], sckOutputPool.free[:n-1]
	}
	sckOutputPool.Unlock()
	if s.output == 0 {
		s.output = cocoa.Send(sckOutputClass(), "new")
	}
	s.stream = cocoa.Send(cocoa.Send(cocoa.Class("SCStream"), "alloc"), "initWithFilter:configuration:delegate:", filter, cfg, s.output)
	if s.stream == 0 {
		return errors.New("SCStream couldn't be created")
	}
	sckOutputs.Set(s.output, s)
	s.queue = sck.queueCreate(unsafe.Pointer(&sckQueueLabel[0]), 0)
	if s.queue == 0 {
		return errors.New("dispatch_queue_create failed")
	}
	if !cocoa.Get[bool](s.stream, "addStreamOutput:type:sampleHandlerQueue:error:", s.output, int64(0), s.queue, uintptr(0)) {
		return errors.New("SCStream refused the frame output")
	}
	done := make(chan error, 1)
	blk := cocoa.Block(func(_ objc.Block, nserr ID) {
		defer cocoa.Recover("capture start")
		if nserr != 0 {
			done <- sckError("starting the screen capture", nserr)
			return
		}
		done <- nil
	})
	cocoa.Send(s.stream, "startCaptureWithCompletionHandler:", blk)
	blk.Release()
	select {
	case err := <-done:
		return err
	case <-time.After(sckWait):
		return errors.New("ScreenCaptureKit didn't start the capture")
	}
}

// frame copies a complete frame (capture queue).
func (s *sckStream) frame(sbuf uintptr) {
	pb := sck.imageBuffer(sbuf)
	if pb == 0 {
		return // an idle or blank frame: nothing changed
	}
	if sck.statusKey != 0 {
		if arr := ID(sck.attachments(sbuf, false)); arr != 0 && cocoa.Get[uint64](arr, "count") > 0 {
			if n := cocoa.Send(cocoa.Send(arr, "objectAtIndex:", uint64(0)), "objectForKey:", sck.statusKey); n != 0 {
				if st := cocoa.Get[int64](n, "integerValue"); st != sckStatusOK && st != sckStarted {
					return
				}
			}
		}
	}
	if sck.lock(pb, sckLockRead) != 0 {
		return
	}
	defer sck.unlock(pb, sckLockRead)
	base, bpr := sck.base(pb), int(sck.bpr(pb))
	w, h := min(int(sck.width(pb)), s.w), min(int(sck.height(pb)), s.h)
	if base == 0 || bpr < w*4 {
		return
	}
	src := unsafe.Slice((*byte)(cocoa.Ptr(base)), bpr*h)
	row := s.w * 4
	s.mu.Lock()
	if len(s.back) != row*s.h {
		s.back = make([]byte, row*s.h)
	}
	for y := 0; y < h; y++ {
		copy(s.back[y*row:y*row+w*4], src[y*bpr:y*bpr+w*4])
	}
	s.seq++
	s.mu.Unlock()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func (s *sckStream) stopped(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// take swaps in the newest frame when there is one (news reports whether it did); waits up to wait for one.
func (s *sckStream) take(wait time.Duration) (news bool, err error) {
	deadline := time.Now().Add(wait)
	for {
		s.mu.Lock()
		err = s.err
		if s.seq != s.frontSeq && len(s.back) == len(s.front) {
			s.front, s.back = s.back, s.front
			s.frontSeq, news = s.seq, true
		}
		s.mu.Unlock()
		if news || err != nil {
			return news, err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return false, nil
		}
		t := time.NewTimer(left)
		select {
		case <-s.ready:
		case <-t.C:
		}
		t.Stop()
	}
}

// frameOf is region (clipped to the capture) of the front buffer.
func (s *sckStream) frameOf(region image.Rectangle) Frame {
	r := region.Intersect(image.Rect(0, 0, s.w, s.h))
	if r.Empty() {
		r = image.Rect(0, 0, s.w, s.h)
	}
	stride := s.w * 4
	off := r.Min.Y*stride + r.Min.X*4
	end := (r.Max.Y-1)*stride + r.Max.X*4
	return Frame{Pix: s.front[off:end], Stride: stride, W: r.Dx(), H: r.Dy(), BGRA: true}
}

// close stops the capture and lets go of it.
func (s *sckStream) close() {
	if s.output != 0 {
		sckOutputs.Delete(s.output) // late frames go nowhere
	}
	if s.stream != 0 {
		done := make(chan struct{}, 1)
		cocoa.Pool(func() {
			blk := cocoa.Block(func(_ objc.Block, nserr ID) { done <- struct{}{} })
			cocoa.Send(s.stream, "stopCaptureWithCompletionHandler:", blk)
			blk.Release()
		})
		select {
		case <-done:
		case <-time.After(sckIdleWait):
		}
		cocoa.Pool(func() {
			cocoa.Get[bool](s.stream, "removeStreamOutput:type:error:", s.output, int64(0), uintptr(0))
			cocoa.Release(s.stream)
		})
		s.stream = 0
	}
	if s.output != 0 {
		sckOutputPool.Lock()
		sckOutputPool.free = append(sckOutputPool.free, s.output)
		sckOutputPool.Unlock()
		s.output = 0
	}
	if s.queue != 0 {
		dispatchRelease()(s.queue) // the queue lives on while blocks are still queued on it
		s.queue = 0
	}
}

// ---- screenshots -------------------------------------------------------------------------------------------------

// sckScreenshot takes one picture of filter at w×h pixels (SCScreenshotManager), as RGBA.
func sckScreenshot(filter ID, w, h int, cursor bool) (*image.RGBA, error) {
	if w <= 0 || h <= 0 || w > sckMaxSide || h > sckMaxSide {
		return nil, errors.New("invalid capture size")
	}
	type result struct {
		img uintptr // CGImageRef, retained
		err error
	}
	ch := make(chan result, 1)
	cocoa.Pool(func() {
		blk := cocoa.Block(func(_ objc.Block, img uintptr, nserr ID) {
			defer cocoa.Recover("screenshot")
			if img == 0 {
				ch <- result{err: sckError("screenshot", nserr)}
				return
			}
			ch <- result{img: sck.imgRetain(img)}
		})
		cocoa.Send(cocoa.Class("SCScreenshotManager"), "captureImageWithFilter:configuration:completionHandler:",
			filter, sckConfig(w, h, cursor), blk)
		blk.Release()
	})
	var r result
	select {
	case r = <-ch:
	case <-time.After(sckWait):
		go func() {
			if r := <-ch; r.img != 0 {
				cg.imageRelease(r.img)
			}
		}()
		return nil, errors.New("ScreenCaptureKit didn't take the screenshot")
	}
	if r.err != nil {
		return nil, r.err
	}
	defer cg.imageRelease(r.img)
	return cgImageRGBA(r.img)
}

// cgImageRGBA draws a CGImage into a new RGBA image of its size (opaque, sRGB).
func cgImageRGBA(img uintptr) (*image.RGBA, error) {
	w, h := int(sck.imgW(img)), int(sck.imgH(img))
	if w <= 0 || h <= 0 || w > sckMaxSide || h > sckMaxSide {
		return nil, errors.New("the screenshot has no size")
	}
	cs := uintptr(0)
	if cg.csWithName != nil {
		if name := cocoa.Sym("CoreGraphics", "kCGColorSpaceSRGB"); name != 0 {
			cs = cg.csWithName(*(*uintptr)(cocoa.Ptr(name)))
		}
	}
	if cs == 0 {
		cs = cg.csDeviceRGB()
	}
	if cs == 0 {
		return nil, errors.New("CGColorSpaceCreate failed")
	}
	const rgbx = 5 // kCGImageAlphaNoneSkipLast, default byte order: R G B x in memory
	ctx := cg.bmpCreate(0, uint64(w), uint64(h), 8, 0, cs, rgbx)
	cg.csRelease(cs)
	if ctx == 0 {
		return nil, errors.New("CGBitmapContextCreate failed")
	}
	defer cg.ctxRelease(ctx)
	data, bpr := cg.bmpData(ctx), int(cg.bmpBPR(ctx))
	if data == 0 || bpr < w*4 {
		return nil, errors.New("CGBitmapContext has no memory")
	}
	cg.setInterp(ctx, 1)
	cg.drawImage(ctx, macRect{W: float64(w), H: float64(h)}, img)
	src := unsafe.Slice((*byte)(cocoa.Ptr(data)), bpr*h)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := out.Pix[y*out.Stride : y*out.Stride+w*4]
		copy(row, src[y*bpr:y*bpr+w*4])
		for x := 3; x < len(row); x += 4 {
			row[x] = 0xff
		}
	}
	return out, nil
}

// ---- the JPEG tile stream's grabber ------------------------------------------------------------------------------

// errDisplayGone: the monitor asked for isn't connected any more.
var errDisplayGone = errors.New("that display is gone")

var fallbackLogged sync.Once

// logScreenFallback says once per run why the Quartz capture is used.
func logScreenFallback(err error) {
	fallbackLogged.Do(func() { log.Printf("screen: ScreenCaptureKit can't capture (%v): using the Quartz capture", err) })
}

// sckMonitor resolves m into its display (Quartz) and runs f with its ScreenCaptureKit display, inside a pool.
func sckMonitor(m Monitor, f func(d macDisplay, display ID) error) error {
	content, err := sckContent()
	if err != nil {
		return err
	}
	defer cocoa.Release(content)
	ds, err := displays()
	if err != nil {
		return err
	}
	d, ok := displayOf(m, ds)
	if !ok {
		return errDisplayGone
	}
	cocoa.Pool(func() {
		display := sckDisplay(content, d.id)
		if display == 0 {
			err = errDisplayGone
			return
		}
		err = f(d, display)
	})
	return err
}

// sckGrabber captures a display for the tile stream: frames come when the screen changes; a grab hands out the
// newest one (the pointer is in it).
type sckGrabber struct {
	s    *sckStream
	rgba *image.RGBA
}

const tileFPS = 30 // the tile stream asks at most this often

func openSCKScreen(m Monitor, scale float64) (Grabber, error) {
	w, h := max(1, int(math.Round(float64(m.Width)*scale))), max(1, int(math.Round(float64(m.Height)*scale)))
	var s *sckStream
	err := sckMonitor(m, func(d macDisplay, display ID) (err error) {
		s, err = startSCKStream(sckDisplayFilter(display), w, h, tileFPS, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &sckGrabber{s: s}, nil
}

var _ RawGrabber = (*sckGrabber)(nil)

// GrabRaw returns the newest frame (BGRA, valid until the next grab).
func (g *sckGrabber) GrabRaw() (Frame, error) {
	if g.s == nil {
		return Frame{}, errors.New("grabber closed")
	}
	if _, err := g.s.take(0); err != nil {
		return Frame{}, err
	}
	return g.s.frameOf(image.Rect(0, 0, g.s.w, g.s.h)), nil
}

// Grab returns the newest frame as RGBA.
func (g *sckGrabber) Grab() (*image.RGBA, error) {
	f, err := g.GrabRaw()
	if err != nil {
		return nil, err
	}
	if g.rgba == nil {
		g.rgba = image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	}
	g.rgba.Pix = frameToRGBA(g.rgba.Pix, f)
	return g.rgba, nil
}

func (g *sckGrabber) Close() {
	if g.s != nil {
		g.s.close()
		g.s = nil
	}
}
