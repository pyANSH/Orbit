// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This PC's own cameras, through a Media Foundation source reader that turns whatever the camera gives (MJPEG, YUY2, …)
// into NV12. Only real cameras are listed: the virtual ones (OBS's too) are DirectShow filters Media Foundation doesn't
// know. The reader lives on one goroutine; its light is on from OpenCamera to Close.

var (
	mfDLL          = windows.NewLazySystemDLL("mf.dll")
	mfreadwrite    = windows.NewLazySystemDLL("mfreadwrite.dll")
	mfProcEnumDevs = mfDLL.NewProc("MFEnumDeviceSources")
	mfProcReader   = mfreadwrite.NewProc("MFCreateSourceReaderFromMediaSource")
	mfProcAttrs    = mfplat.NewProc("MFCreateAttributes")

	mfDevSourceType     = mustGUID("{C60AC5FE-252A-478F-A0EF-BC8FA5F7CAD3}")
	mfDevSourceVideo    = mustGUID("{8AC3587A-4AE7-42D8-99E0-0A6013EEF90F}")
	mfDevSourceName     = mustGUID("{60D0E559-52F8-4FA2-BBCE-ACDB34A8EC01}")
	mfDevSourceLink     = mustGUID("{58F0AAD8-22BF-4F8A-BB3D-D2C4978C6E2F}")
	mfReaderProcessing  = mustGUID("{0F81DA2C-B537-4672-A8B2-A681B17307A3}")
	mfReaderLowLatency  = mfLowLatency
	mfIIDMediaSource    = mustGUID("{279A808D-AEC7-40C8-9C6B-A6B492C78A66}")
	errCameraNone       = errors.New("this PC has no camera")
	errCameraEnded      = errors.New("the camera stopped")
	errCameraNoPictures = errors.New("the camera gave no picture")
)

const (
	mfSlotSourceShutdown = 12 // IMFMediaSource::Shutdown
	mfSlotSetStreamSel   = 4  // IMFSourceReader
	mfSlotGetNativeType  = 5
	mfSlotGetReaderType  = 6
	mfSlotSetReaderType  = 7
	mfSlotReadSample     = 9
	mfReaderAllStreams   = 0xFFFFFFFE
	mfReaderFirstVideo   = 0xFFFFFFFC
	mfReadError          = 0x1
	mfReadEnd            = 0x2
	mfReadTypeChanged    = 0x20
	cameraOpenWait       = 15 * time.Second
	cameraPictureWait    = 6 * time.Second
	cameraMaxNative      = 512
	mfRangeFull          = 1          // MFNominalRange_0_255
	mfErrStartStreaming  = 0xC00D3704 // MF_E_HW_MFT_FAILED_START_STREAMING: another app has the camera
	mfErrCameraGone      = 0xC00D3EA2 // MF_E_VIDEO_RECORDING_DEVICE_INVALIDATED
	mfErrCameraTaken     = 0xC00D3EA3 // MF_E_VIDEO_RECORDING_DEVICE_PREEMPTED
)

// CameraSupported reports whether Orbit can open this PC's cameras.
func CameraSupported() bool { return true }

type mfCameraDev struct {
	CameraInfo
	act unsafe.Pointer
}

// mfCameras lists the cameras; the caller releases each act.
func mfCameras() ([]mfCameraDev, error) {
	var attrs unsafe.Pointer
	hr, _, _ := mfProcAttrs.Call(uintptr(unsafe.Pointer(&attrs)), 1)
	if err := hrErr("MFCreateAttributes", hr); err != nil {
		return nil, err
	}
	defer release(attrs)
	if err := mfSetGUID(attrs, &mfDevSourceType, &mfDevSourceVideo); err != nil {
		return nil, err
	}
	var arr unsafe.Pointer
	var n uint32
	hr, _, _ = mfProcEnumDevs.Call(uintptr(attrs), uintptr(unsafe.Pointer(&arr)), uintptr(unsafe.Pointer(&n)))
	if err := hrErr("MFEnumDeviceSources", hr); err != nil || arr == nil {
		return nil, err
	}
	defer windows.CoTaskMemFree(arr)
	var out []mfCameraDev
	for _, a := range unsafe.Slice((*unsafe.Pointer)(arr), n) {
		out = append(out, mfCameraDev{CameraInfo{ID: mfGetString(a, &mfDevSourceLink), Name: mfGetString(a, &mfDevSourceName)}, a})
	}
	return out, nil
}

// Cameras lists this PC's cameras.
func Cameras() ([]CameraInfo, error) {
	type result struct {
		list []CameraInfo
		err  error
	}
	res := make(chan result, 1)
	go func() {
		leave, err := mfThread()
		if err != nil {
			res <- result{nil, err}
			return
		}
		defer leave()
		devs, err := mfCameras()
		list := []CameraInfo{}
		for _, d := range devs {
			list = append(list, d.CameraInfo)
			release(d.act)
		}
		res <- result{list, err}
	}()
	select {
	case r := <-res:
		return r.list, r.err
	case <-time.After(cameraOpenWait):
		return nil, errors.New("Windows didn't list the cameras")
	}
}

type mfCamera struct {
	name      string
	w, h, fps int
	pics      chan *Picture // the newest picture only
	quit      chan struct{}
	done      chan struct{}
	once      sync.Once
	err       error // why it ended; read after done
	source    atomic.Pointer[byte]
}

// OpenCamera opens camera id ("" = the first) at the format nearest to w×h and fps.
func OpenCamera(id string, w, h, fps int) (CameraIn, error) {
	c := &mfCamera{pics: make(chan *Picture, 1), quit: make(chan struct{}), done: make(chan struct{})}
	started := make(chan error, 1)
	go c.run(id, w, h, fps, started)
	select {
	case err := <-started:
		if err != nil {
			return nil, err
		}
		return c, nil
	case <-time.After(cameraOpenWait):
		c.once.Do(func() { close(c.quit) })
		return nil, errors.New("the camera didn't answer")
	}
}

func (c *mfCamera) Name() string          { return c.name }
func (c *mfCamera) Size() (w, h, fps int) { return c.w, c.h, c.fps }

func (c *mfCamera) Next() (*Picture, error) {
	t := time.NewTimer(cameraPictureWait)
	defer t.Stop()
	select {
	case p := <-c.pics:
		return p, nil
	case <-c.done:
		if c.err != nil {
			return nil, c.err
		}
		return nil, errCameraEnded
	case <-t.C:
		return nil, errCameraNoPictures
	}
}

func (c *mfCamera) Close() {
	c.once.Do(func() { close(c.quit) })
	select {
	case <-c.done:
		return
	case <-time.After(time.Second):
	}
	// ReadSample is stuck (a camera pulled out, a hung driver): shutting the source down ends it.
	if src := c.source.Load(); src != nil {
		comCall(unsafe.Pointer(src), mfSlotSourceShutdown)
	}
	select {
	case <-c.done:
	case <-time.After(mfCloseWait):
	}
}

func (c *mfCamera) run(id string, w, h, fps int, started chan<- error) {
	defer close(c.done)
	leave, err := mfThread()
	if err != nil {
		started <- err
		return
	}
	defer leave()
	source, act, err := c.open(id)
	if err != nil {
		started <- err
		return
	}
	defer func() {
		c.source.Store(nil)
		comCall(source, mfSlotSourceShutdown)
		release(source)
		comCall(act, mfSlotShutdownObject)
		release(act)
	}()
	c.source.Store((*byte)(source))
	reader, err := mfCameraReader(source)
	if err != nil {
		started <- err
		return
	}
	defer release(reader)
	pic, x, y, err := c.format(reader, w, h, fps)
	if err != nil {
		started <- err
		return
	}
	full := fullRange(reader)
	first := true
	report := func(err error) {
		if first {
			first = false
			started <- err
		} else {
			c.err = err
		}
	}
	for empty := 0; ; {
		select {
		case <-c.quit:
			report(errCameraEnded)
			return
		default:
		}
		var idx, flags uint32
		var ts int64
		var sample unsafe.Pointer
		hr := comCall(reader, mfSlotReadSample, mfReaderFirstVideo, 0, uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&flags)),
			uintptr(unsafe.Pointer(&ts)), uintptr(unsafe.Pointer(&sample)))
		if err := cameraErr("ReadSample", hr); err != nil {
			release(sample)
			report(err)
			return
		}
		if flags&(mfReadError|mfReadEnd) != 0 {
			release(sample)
			report(errCameraEnded)
			return
		}
		if flags&mfReadTypeChanged != 0 {
			if p, px, py, err := mfReaderPicture(reader); err == nil {
				pic, x, y = p, px, py
			}
			full = fullRange(reader)
		}
		if sample == nil {
			if empty++; empty > 300 {
				report(errCameraNoPictures)
				return
			}
			continue
		}
		empty = 0
		pix, err := mfSampleBytes(sample)
		release(sample)
		if err != nil {
			report(err)
			return
		}
		p := mfCrop(pix, pic, x, y)
		if p == nil {
			continue
		}
		if full {
			p.videoRange()
		}
		if first {
			c.w, c.h = p.W, p.H
			report(nil)
		}
		select { // only the newest waits
		case <-c.pics:
		default:
		}
		c.pics <- p
	}
}

// cameraErr names what usually keeps a camera from opening.
func cameraErr(what string, hr uintptr) error {
	switch uint32(hr) {
	case eAccessDenied:
		return errors.New("Windows doesn't let desktop apps use the camera (Settings → Privacy & security → Camera)")
	case mfErrStartStreaming, mfErrCameraTaken:
		return errors.New("another app is using the camera")
	case mfErrCameraGone:
		return errCameraEnded
	}
	return hrErr(what, hr)
}

// open activates the camera.
func (c *mfCamera) open(id string) (source, act unsafe.Pointer, err error) {
	devs, err := mfCameras()
	if err != nil {
		return nil, nil, err
	}
	pick := -1
	for i, d := range devs {
		if id == "" && pick < 0 || id != "" && strings.EqualFold(d.ID, id) {
			pick = i
		}
	}
	for i, d := range devs {
		if i != pick {
			release(d.act)
		}
	}
	if pick < 0 {
		if id != "" && len(devs) > 0 {
			return nil, nil, errors.New("that camera isn't connected")
		}
		return nil, nil, errCameraNone
	}
	act, c.name = devs[pick].act, devs[pick].Name
	hr := comCall(act, mfSlotActivateObject, uintptr(unsafe.Pointer(&mfIIDMediaSource)), uintptr(unsafe.Pointer(&source)))
	if err := cameraErr("ActivateObject", hr); err != nil {
		release(act)
		return nil, nil, err
	}
	return source, act, nil
}

func mfCameraReader(source unsafe.Pointer) (unsafe.Pointer, error) {
	var attrs, reader unsafe.Pointer
	hr, _, _ := mfProcAttrs.Call(uintptr(unsafe.Pointer(&attrs)), 2)
	if err := hrErr("MFCreateAttributes", hr); err != nil {
		return nil, err
	}
	defer release(attrs)
	mfSetU32(attrs, &mfReaderProcessing, 1)
	mfSetU32(attrs, &mfReaderLowLatency, 1)
	hr, _, _ = mfProcReader.Call(uintptr(source), uintptr(attrs), uintptr(unsafe.Pointer(&reader)))
	return reader, cameraErr("MFCreateSourceReaderFromMediaSource", hr)
}

// format picks the camera's best own format and asks the reader for it as NV12.
func (c *mfCamera) format(reader unsafe.Pointer, w, h, fps int) (p Picture, x, y int, err error) {
	comCall(reader, mfSlotSetStreamSel, mfReaderAllStreams, 0)
	if err := hrErr("SetStreamSelection", comCall(reader, mfSlotSetStreamSel, mfReaderFirstVideo, 1)); err != nil {
		return p, 0, 0, err
	}
	best, bestScore := unsafe.Pointer(nil), 0
	var bw, bh, bf int
	for i := range cameraMaxNative {
		var t unsafe.Pointer
		if int32(comCall(reader, mfSlotGetNativeType, mfReaderFirstVideo, uintptr(i), uintptr(unsafe.Pointer(&t)))) < 0 {
			break
		}
		tw, th := mfGetPair(t, &mfMTFrameSize)
		num, den := mfGetPair(t, &mfMTFrameRate)
		if tw < 16 || th < 16 || den == 0 {
			release(t)
			continue
		}
		rate := (num + den/2) / den
		if s := cameraScore(tw, th, rate, w, h, fps); best == nil || s < bestScore {
			release(best)
			best, bestScore, bw, bh, bf = t, s, tw, th, rate
		} else {
			release(t)
		}
	}
	if best == nil {
		return p, 0, 0, errors.New("the camera offers no format Orbit knows")
	}
	defer release(best)
	// The camera's own format first (it decides size and rate), then what the reader makes of it.
	if err := cameraErr("SetCurrentMediaType(native)", comCall(reader, mfSlotSetReaderType, mfReaderFirstVideo, 0, uintptr(best))); err != nil {
		return p, 0, 0, err
	}
	t, err := mfVideoType(&mfFormatNV12, bw&^1, bh&^1, max(1, bf))
	if err != nil {
		return p, 0, 0, err
	}
	defer release(t)
	if r, ok := mfGetU32(best, &mfMTNominalRange); ok { // unchanged by the reader: run turns full range into video's
		mfSetU32(t, &mfMTNominalRange, r)
	}
	if err := cameraErr("SetCurrentMediaType(NV12)", comCall(reader, mfSlotSetReaderType, mfReaderFirstVideo, 0, uintptr(t))); err != nil {
		return p, 0, 0, fmt.Errorf("%dx%d@%d: %w", bw, bh, bf, err)
	}
	c.fps = max(1, bf)
	return mfReaderPicture(reader)
}

func mfReaderPicture(reader unsafe.Pointer) (p Picture, x, y int, err error) {
	var t unsafe.Pointer
	if err := hrErr("GetCurrentMediaType", comCall(reader, mfSlotGetReaderType, mfReaderFirstVideo, uintptr(unsafe.Pointer(&t)))); err != nil {
		return p, 0, 0, err
	}
	defer release(t)
	return mfPicture(t)
}

// fullRange: the reader's pictures use 0–255 where video uses 16–235, as most webcams do.
func fullRange(reader unsafe.Pointer) bool {
	var t unsafe.Pointer
	if int32(comCall(reader, mfSlotGetReaderType, mfReaderFirstVideo, uintptr(unsafe.Pointer(&t)))) < 0 {
		return false
	}
	defer release(t)
	v, ok := mfGetU32(t, &mfMTNominalRange)
	return ok && v == mfRangeFull
}

// mfGetPair reads a UINT64 attribute made of two UINT32: a size or a ratio.
func mfGetPair(obj unsafe.Pointer, key *windows.GUID) (hi, lo int) {
	var v uint64
	comCall(obj, mfSlotGetUINT64, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)))
	return int(v >> 32), int(uint32(v))
}
