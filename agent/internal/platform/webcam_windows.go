// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// OBS's virtual camera, as its "shared memory queue" (plugins/win-dshow/shared-memory-queue.c) lays it out: a header,
// then three frame slots of 32 bytes (the frame's time) and the NV12 picture. The writer counts up write_idx, fills slot
// write_idx % 3 and sets read_idx to it. The camera takes slot read_idx % 3 once per frame time; ten times the same
// one and it looks again whether the queue is still there.

const (
	vcamCLSID   = `{A3FCE0F5-3493-419F-958A-ABA1250EC20B}`
	vcamMapping = "OBSVirtualCamVideo"

	vcamStarting = 1
	vcamReady    = 2
	vcamStopping = 3

	vcamSlots     = 3
	vcamSlotHead  = 32
	vcamOpenWait  = 1500 * time.Millisecond // an app that still holds the previous picture lets go within a frame or two
	vcamOpenRetry = 25 * time.Millisecond
)

// vcamHeader is struct queue_header.
type vcamHeader struct {
	WriteIdx, ReadIdx, State uint32
	Offsets                  [vcamSlots]uint32
	Type                     uint32
	CX, CY                   uint32
	Interval                 uint64 // 100 ns
	_                        [8]uint32
}

// vcamLayout is where the slots start and how large the whole queue is.
func vcamLayout(w, h int) (offsets [vcamSlots]uint32, size uint32) {
	align := func(n uint32) uint32 { return (n + 31) &^ 31 }
	size = align(uint32(unsafe.Sizeof(vcamHeader{})))
	for i := range offsets {
		offsets[i] = size
		size = align(size + uint32(w*h*3/2) + vcamSlotHead)
	}
	return offsets, size
}

type vcamOut struct {
	handle windows.Handle
	view   uintptr
	mem    []byte
	head   *vcamHeader
	frame  int
}

// WebcamSupported reports whether this system can have one.
func WebcamSupported() bool { return true }

// WebcamReady reports whether the virtual camera is installed: registered, with its module still there.
func WebcamReady() bool {
	k, err := registry.OpenKey(registry.CLASSES_ROOT, `CLSID\`+vcamCLSID+`\InprocServer32`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	path, _, err := k.GetStringValue("")
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// OpenWebcam starts the virtual camera with w×h pictures. ErrWebcamBusy: OBS feeds it.
func OpenWebcam(w, h, fps int) (WebcamOut, error) {
	if w < 2 || h < 2 || w%2 != 0 || h%2 != 0 || w > 4096 || h > 4096 || fps < 1 {
		return nil, fmt.Errorf("webcam: bad size %dx%d@%d", w, h, fps)
	}
	name, err := windows.UTF16PtrFromString(vcamMapping)
	if err != nil {
		return nil, err
	}
	offsets, size := vcamLayout(w, h)
	var handle windows.Handle
	for end := time.Now().Add(vcamOpenWait); ; time.Sleep(vcamOpenRetry) {
		handle, err = windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, size, name)
		if handle != 0 && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			break
		}
		if handle != 0 {
			windows.CloseHandle(handle)
			err = ErrWebcamBusy
		}
		if !time.Now().Before(end) {
			return nil, fmt.Errorf("webcam: %w", err)
		}
	}
	view, err := windows.MapViewOfFile(handle, windows.FILE_MAP_READ|windows.FILE_MAP_WRITE, 0, 0, uintptr(size))
	if err != nil {
		windows.CloseHandle(handle)
		return nil, fmt.Errorf("webcam: MapViewOfFile: %w", err)
	}
	o := &vcamOut{handle: handle, view: view, frame: w * h * 3 / 2}
	p := *(*unsafe.Pointer)(unsafe.Pointer(&view)) // memory outside Go's heap
	o.mem = unsafe.Slice((*byte)(p), size)
	o.head = (*vcamHeader)(p)
	*o.head = vcamHeader{State: vcamStarting, Offsets: offsets, CX: uint32(w), CY: uint32(h), Interval: uint64(1e7) / uint64(fps)}
	return o, nil
}

func (o *vcamOut) Write(nv12 []byte) error {
	if o.head == nil {
		return errors.New("webcam: closed")
	}
	if len(nv12) < o.frame {
		return fmt.Errorf("webcam: frame is %d bytes, want %d", len(nv12), o.frame)
	}
	inc := o.head.WriteIdx + 1
	atomic.StoreUint32(&o.head.WriteIdx, inc)
	slot := o.mem[o.head.Offsets[inc%vcamSlots]:]
	*(*uint64)(unsafe.Pointer(&slot[0])) = uint64(time.Now().UnixNano())
	copy(slot[vcamSlotHead:], nv12[:o.frame])
	atomic.StoreUint32(&o.head.ReadIdx, inc)
	atomic.StoreUint32(&o.head.State, vcamReady)
	return nil
}

func (o *vcamOut) Close() {
	if o.head == nil {
		return
	}
	atomic.StoreUint32(&o.head.State, vcamStopping)
	o.head, o.mem = nil, nil
	windows.UnmapViewOfFile(o.view)
	windows.CloseHandle(o.handle)
}
