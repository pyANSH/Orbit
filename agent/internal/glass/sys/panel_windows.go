// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"

	"golang.org/x/sys/windows"

	"orbit/internal/platform"
)

// panel is a laptop's own screen, through the driver behind \\.\LCD (ntddvdeo.h). Only the steps it lists can be set.
type panel struct {
	steps []byte
	cur   byte
}

const (
	ioctlPanelSteps = 0x230494 // IOCTL_VIDEO_QUERY_SUPPORTED_BRIGHTNESS
	ioctlPanelGet   = 0x230498 // IOCTL_VIDEO_QUERY_DISPLAY_BRIGHTNESS
	ioctlPanelSet   = 0x23049C // IOCTL_VIDEO_SET_DISPLAY_BRIGHTNESS
	panelOnBattery  = 1
	panelBoth       = 3
)

func openPanel() (windows.Handle, error) {
	return windows.CreateFile(wide(`\\.\LCD`), windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func readPanel() (*panel, error) {
	h, err := openPanel()
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, 256)
	var n uint32
	if err := windows.DeviceIoControl(h, ioctlPanelSteps, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, err
	}
	if n < 2 {
		return nil, errors.New("this panel has no brightness")
	}
	var now [3]byte // policy, on mains, on battery
	var m uint32
	if err := windows.DeviceIoControl(h, ioctlPanelGet, nil, 0, &now[0], 3, &m, nil); err != nil {
		return nil, err
	}
	p := &panel{steps: buf[:n], cur: now[1]}
	if b := platform.Battery(); now[0] == panelOnBattery && b != nil && !b.Plugged {
		p.cur = now[2]
	}
	return p, nil
}

func (p *panel) level() float64 { return panelLevel(p.steps, p.cur) }

func (p *panel) set(level float64) error {
	h, err := openPanel()
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	v := panelStep(p.steps, level)
	in := [3]byte{panelBoth, v, v}
	var n uint32
	return windows.DeviceIoControl(h, ioctlPanelSet, &in[0], 3, nil, 0, &n, nil)
}
