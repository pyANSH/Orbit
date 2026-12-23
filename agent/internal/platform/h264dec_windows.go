// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// H.264 decoding through Microsoft's decoder MFT, in software and in low-latency mode (one picture out per access unit
// in, for streams without B-frames), as h264_windows.go encodes: every call runs on one goroutine locked to its OS
// thread in the multithreaded apartment.

var (
	mfCLSIDMSH264Decoder = mustGUID("{62CE7E72-4C71-4D20-B15D-452831A87D9D}")
	mfMTDisplayAperture  = mustGUID("{D7388766-18FE-48C6-A177-EE894867C8C4}")
)

const (
	mfDecodeWait     = 2 * time.Second
	mfErrTypeNotSet  = 0xC00D6D60 // MF_E_TRANSFORM_TYPE_NOT_SET
	mfSlotGetUINT64  = 8
	mfDecodeMaxTypes = 16
)

type mfDecoder struct {
	w, h, fps int

	reqs   chan func()
	quit   chan struct{}
	done   chan struct{}
	once   sync.Once
	failed error

	// Owned by the worker.
	mft       unsafe.Pointer
	streaming bool
	out       mfInput
	outSize   uint32
	pic       Picture // the current output format; Pix empty
	picX      int     // where the visible picture starts
	picY      int
}

// OpenH264Decoder opens a decoder for w×h pictures (the coded size may differ: the stream says).
func OpenH264Decoder(w, h, fps int) (VideoDecoder, error) {
	if w < 2 || h < 2 || w > 4096 || h > 4096 {
		return nil, fmt.Errorf("h264 decoder: bad size %dx%d", w, h)
	}
	d := &mfDecoder{w: w &^ 1, h: h &^ 1, fps: max(fps, 1), reqs: make(chan func()), quit: make(chan struct{}), done: make(chan struct{})}
	started := make(chan error, 1)
	go d.run(started)
	if err := <-started; err != nil {
		return nil, err
	}
	return d, nil
}

// mfThread puts the calling goroutine on its own OS thread, in the multithreaded apartment with Media Foundation
// started. The thread is never unlocked, so it ends with the goroutine; leave undoes the rest.
func mfThread() (leave func(), err error) {
	runtime.LockOSThread()
	leave = func() {}
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || err == syscall.Errno(1) {
		leave = windows.CoUninitialize
	} else if err != syscall.Errno(mfErrRPCChangedMode) {
		return leave, fmt.Errorf("CoInitializeEx: %w", err)
	}
	if err := mfStartupOnce(); err != nil {
		leave()
		return func() {}, err
	}
	return leave, nil
}

func (d *mfDecoder) run(started chan<- error) {
	defer close(d.done)
	leave, err := mfThread()
	if err == nil {
		defer leave()
		if err = d.open(); err != nil {
			d.teardown()
		}
	}
	started <- err
	if err != nil {
		return
	}
	for {
		select {
		case f := <-d.reqs:
			f()
		case <-d.quit:
			d.teardown()
			return
		}
	}
}

func (d *mfDecoder) open() error {
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&mfCLSIDMSH264Decoder)), 0, mfClsctxInprocServer,
		uintptr(unsafe.Pointer(&mfIIDTransform)), uintptr(unsafe.Pointer(&d.mft)))
	if err := hrErr("CoCreateInstance(H264 Decoder MFT)", hr); err != nil {
		return err
	}
	var attrs unsafe.Pointer
	if int32(comCall(d.mft, mfSlotGetAttributes, uintptr(unsafe.Pointer(&attrs)))) >= 0 && attrs != nil {
		mfSetU32(attrs, &mfLowLatency, 1)
		release(attrs)
	}
	t, err := mfVideoType(&mfFormatH264, d.w, d.h, d.fps)
	if err != nil {
		return err
	}
	err = hrErr("SetInputType(H264)", comCall(d.mft, mfSlotSetInputType, 0, uintptr(t), 0))
	release(t)
	if err != nil {
		return err
	}
	if err := d.outputType(); err != nil {
		return err
	}
	if err := hrErr("BEGIN_STREAMING", comCall(d.mft, mfSlotProcessMessage, mfMsgBeginStreaming, 0)); err != nil {
		return err
	}
	d.streaming = true
	return hrErr("START_OF_STREAM", comCall(d.mft, mfSlotProcessMessage, mfMsgStartOfStream, 0))
}

// outputType picks NV12 among the decoder's output types and reads how its pictures lie in memory.
func (d *mfDecoder) outputType() error {
	for i := range mfDecodeMaxTypes {
		var t unsafe.Pointer
		if err := hrErr("GetOutputAvailableType", comCall(d.mft, mfSlotGetOutputAvailable, 0, uintptr(i), uintptr(unsafe.Pointer(&t)))); err != nil {
			return err
		}
		if mfGetGUID(t, &mfMTSubtype) != mfFormatNV12 {
			release(t)
			continue
		}
		defer release(t)
		if err := hrErr("SetOutputType(NV12)", comCall(d.mft, mfSlotSetOutputType, 0, uintptr(t), 0)); err != nil {
			return err
		}
		pic, x, y, err := mfPicture(t)
		if err != nil {
			return err
		}
		d.pic, d.picX, d.picY = pic, x, y
		var si mfStreamInfo
		if err := hrErr("GetOutputStreamInfo", comCall(d.mft, mfSlotGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&si)))); err != nil {
			return err
		}
		size := max(si.Size, uint32(pic.UV+pic.UV/2))
		if size != d.outSize {
			release(d.out.sample)
			release(d.out.buf)
			d.out, d.outSize = mfInput{}, size
		}
		return nil
	}
	return errors.New("h264 decoder: no NV12 output")
}

// mfPicture is how the pictures of an NV12 media type lie in a contiguous buffer: UV is where the chroma starts, x and y
// where the visible part does (the coded size is a multiple of 16: 1088 lines for 1080).
func mfPicture(t unsafe.Pointer) (p Picture, x, y int, err error) {
	var size uint64
	if err := hrErr("MF_MT_FRAME_SIZE", comCall(t, mfSlotGetUINT64, uintptr(unsafe.Pointer(&mfMTFrameSize)), uintptr(unsafe.Pointer(&size)))); err != nil {
		return p, 0, 0, err
	}
	cw, ch := int(size>>32), int(uint32(size))
	if cw < 2 || ch < 2 || cw > 8192 || ch > 8192 {
		return p, 0, 0, fmt.Errorf("a %dx%d picture", cw, ch)
	}
	stride := cw
	if v, ok := mfGetU32(t, &mfMTDefaultStride); ok && int32(v) >= int32(cw) {
		stride = int(v)
	}
	p = Picture{W: cw &^ 1, H: ch &^ 1, Stride: stride, UV: stride * ch}
	// MFVideoArea: x and y as {u16 fraction, i16 value}, then the size.
	if b := mfGetBlob(t, &mfMTDisplayAperture); len(b) >= 16 {
		ax, ay := int(int16(binary.LittleEndian.Uint16(b[2:]))), int(int16(binary.LittleEndian.Uint16(b[6:])))
		aw, ah := int(int32(binary.LittleEndian.Uint32(b[8:]))), int(int32(binary.LittleEndian.Uint32(b[12:])))
		if ax >= 0 && ay >= 0 && aw >= 2 && ah >= 2 && ax+aw <= cw && ay+ah <= ch {
			x, y, p.W, p.H = ax&^1, ay&^1, aw&^1, ah&^1
		}
	}
	return p, x, y, nil
}

// mfCrop is a picture's bytes as the picture the media type describes.
func mfCrop(pix []byte, p Picture, x, y int) *Picture {
	if off := y*p.Stride + x; off > 0 && len(pix) > off {
		p.UV += y/2*p.Stride + x - off
		pix = pix[off:]
	}
	p.Pix = pix
	if !p.valid() {
		return nil
	}
	return &p
}

func (d *mfDecoder) Decode(au []byte, at time.Duration) (*Picture, error) {
	if d.failed != nil {
		return nil, d.failed
	}
	if len(au) == 0 {
		return nil, nil
	}
	type result struct {
		p   *Picture
		err error
	}
	res := make(chan result, 1)
	t := time.NewTimer(mfDecodeWait)
	defer t.Stop()
	select {
	case d.reqs <- func() { p, err := d.decode(au, at); res <- result{p, err} }:
	case <-d.done:
		return nil, errors.New("h264 decoder: closed")
	case <-t.C:
		d.failed = errors.New("h264 decoder: stalled")
		return nil, d.failed
	}
	select {
	case r := <-res:
		return r.p, r.err
	case <-t.C:
		d.failed = errors.New("h264 decoder: no answer")
		return nil, d.failed
	}
}

func (d *mfDecoder) decode(au []byte, at time.Duration) (*Picture, error) {
	in, err := mfNewSample(uint32(len(au)))
	if err != nil {
		return nil, err
	}
	defer release(in.buf)
	defer release(in.sample)
	if err := mfFill(in.buf, au); err != nil {
		return nil, err
	}
	comCall(in.sample, mfSlotSetSampleTime, uintptr(int64(at/100)))
	var newest *Picture
	for tries := 0; ; tries++ {
		hr := comCall(d.mft, mfSlotProcessInput, 0, uintptr(in.sample), 0)
		if uint32(hr) == mfErrNotAccepting && tries < 3 {
			if p, err := d.drain(); err != nil {
				return nil, err
			} else if p != nil {
				newest = p
			}
			continue
		}
		if err := hrErr("ProcessInput", hr); err != nil {
			return newest, err
		}
		break
	}
	p, err := d.drain()
	if p == nil {
		p = newest
	}
	return p, err
}

// drain takes every finished picture and returns the last.
func (d *mfDecoder) drain() (*Picture, error) {
	var newest *Picture
	for range 64 {
		if d.out.sample == nil {
			s, err := mfNewSample(d.outSize)
			if err != nil {
				return newest, err
			}
			d.out = s
		}
		comCall(d.out.buf, mfSlotSetCurrentLength, 0)
		buf := mfOutputData{Sample: d.out.sample}
		var status uint32
		hr := comCall(d.mft, mfSlotProcessOutput, 0, 1, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&status)))
		release(buf.Events)
		switch uint32(hr) {
		case mfErrNeedMoreInput:
			return newest, nil
		case mfErrStreamChange, mfErrTypeNotSet:
			if err := d.outputType(); err != nil {
				return newest, err
			}
			continue
		}
		if err := hrErr("ProcessOutput", hr); err != nil {
			return newest, err
		}
		pix, err := mfSampleBytes(d.out.sample)
		if err != nil {
			return newest, err
		}
		if p := mfCrop(pix, d.pic, d.picX, d.picY); p != nil {
			newest = p
		}
	}
	return newest, nil
}

// mfFill copies b into a media buffer.
func mfFill(buf unsafe.Pointer, b []byte) error {
	var p unsafe.Pointer
	var maxLen, cur uint32
	if err := hrErr("IMFMediaBuffer::Lock", comCall(buf, mfSlotLock, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&cur)))); err != nil {
		return err
	}
	n := copy(unsafe.Slice((*byte)(p), maxLen), b)
	comCall(buf, mfSlotUnlock)
	return hrErr("SetCurrentLength", comCall(buf, mfSlotSetCurrentLength, uintptr(n)))
}

func (d *mfDecoder) teardown() {
	if d.mft != nil && d.streaming {
		comCall(d.mft, mfSlotProcessMessage, mfMsgFlush, 0)
		comCall(d.mft, mfSlotProcessMessage, mfMsgEndStreaming, 0)
	}
	release(d.out.sample)
	release(d.out.buf)
	release(d.mft)
	d.mft, d.out, d.streaming = nil, mfInput{}, false
}

func (d *mfDecoder) Close() {
	d.once.Do(func() {
		close(d.quit)
		select {
		case <-d.done:
		case <-time.After(mfCloseWait):
		}
	})
}
