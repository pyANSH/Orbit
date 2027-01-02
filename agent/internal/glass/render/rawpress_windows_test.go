package render

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

var (
	procRegisterRawInput = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData  = user32.NewProc("GetRawInputData")
)

// rawPresses counts the presses of the left button that Windows makes of what the tests send, whichever window they then go to. It only
// listens beside their way, as a hook would not. So a press that Windows never made is told from one that got lost at our windows.
type rawPresses struct {
	n          atomic.Int32
	quit, gone chan struct{}
}

func hearPresses(t *testing.T) *rawPresses {
	t.Helper()
	p := &rawPresses{quit: make(chan struct{}), gone: make(chan struct{})}
	made := make(chan error, 1)
	go func() {
		defer close(p.gone)
		runtime.LockOSThread()
		registerClass()
		hwnd := newWindow(wsExToolWindow|wsExNoActivate, box4{0, 0, 1, 1}) // never shown
		defer destroyWindow(hwnd)
		device := struct {
			page, usage uint16
			flags       uint32
			target      uintptr
		}{1, 2, 0x100, hwnd} // the mouse, RIDEV_INPUTSINK
		if r, _, err := procRegisterRawInput.Call(uintptr(unsafe.Pointer(&device)), 1, unsafe.Sizeof(device)); r == 0 {
			made <- err
			return
		}
		defer func() {
			device.flags, device.target = 1, 0 // RIDEV_REMOVE
			procRegisterRawInput.Call(uintptr(unsafe.Pointer(&device)), 1, unsafe.Sizeof(device))
		}()
		made <- nil
		for {
			var m winMsg
			for {
				if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
					break
				}
				if m.message == 0xFF { // WM_INPUT
					var b [16]uint64 // RAWINPUT: a header of 24 bytes, then RAWMOUSE with its button flags at 4
					size := uint32(unsafe.Sizeof(b))
					r, _, _ := procGetRawInputData.Call(m.lparam, 0x10000003, uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&size)), 24) // RID_INPUT
					if int32(r) >= 48 && *(*uint16)(unsafe.Add(unsafe.Pointer(&b), 28))&1 != 0 {
						p.n.Add(1)
					}
				}
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			select {
			case <-p.quit:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	if err := <-made; err != nil {
		<-p.gone
		t.Fatalf("RegisterRawInputDevices: %v", err)
	}
	return p
}

func (p *rawPresses) end() { close(p.quit); <-p.gone }
