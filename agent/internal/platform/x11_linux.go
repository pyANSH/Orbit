// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Screen view and control on an X11 session (screen_linux.go): monitors from `xrandr --listmonitors` (xdpyinfo's
// screen size without it), frames from ffmpeg x11grab (GStreamer ximagesrc when ffmpeg is missing), input through
// xdotool (XTEST), else /dev/uinput.

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

var x11Mons struct {
	sync.Mutex
	list []Monitor
	at   time.Time
}

func x11Display() (string, error) {
	d := os.Getenv("DISPLAY")
	if d == "" {
		return "", errors.New("screen control on X11 needs DISPLAY (Orbithread isn't running inside the desktop session)")
	}
	return d, nil
}

// toolOutput runs a short query tool with a deadline.
func toolOutput(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// x11Monitors lists the X screen's monitors (cached for monitorsTTL).
func x11Monitors() ([]Monitor, error) {
	if _, err := x11Display(); err != nil {
		return nil, err
	}
	x11Mons.Lock()
	defer x11Mons.Unlock()
	if x11Mons.list != nil && time.Since(x11Mons.at) < monitorsTTL {
		return append([]Monitor(nil), x11Mons.list...), nil
	}
	var ms []Monitor
	if out, err := toolOutput("xrandr", "--listmonitors"); err == nil {
		ms = parseXrandrMonitors(out)
	}
	if len(ms) == 0 {
		if out, err := toolOutput("xdpyinfo"); err == nil {
			if w, h, ok := parseXdpyinfoSize(out); ok {
				ms = []Monitor{{Width: w, Height: h, Primary: true}}
			}
		}
	}
	if len(ms) == 0 {
		return nil, errors.New("couldn't list the monitors of this X11 desktop (xrandr and xdpyinfo failed: " +
			"sudo apt install x11-xserver-utils x11-utils)")
	}
	x11Mons.list, x11Mons.at = ms, time.Now()
	return append([]Monitor(nil), ms...), nil
}

// x11Open captures m scaled to w×h.
func x11Open(m Monitor, w, h int) (Grabber, error) {
	display, err := x11Display()
	if err != nil {
		return nil, err
	}
	var launch launchFunc
	switch {
	case onPath("ffmpeg"):
		launch = func(cursor bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
			return startCapture("ffmpeg", ffmpegX11Args(display, m, w, h, captureFPS, cursor), nil, 1)
		}
	case onPath("gst-launch-1.0") && gstElement("ximagesrc"):
		launch = func(cursor bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
			return startCapture("gst-launch-1.0", gstXimageArgs(display, m, w, h, captureFPS, cursor, 3), nil, 3)
		}
	default:
		return nil, errors.New("screen capture on X11 needs ffmpeg: sudo apt install ffmpeg")
	}
	return newProcGrabber(w, h, launch, nil, true)
}

var x11InputMu sync.Mutex

var errNoXdotool = errors.New("remote control on X11 needs xdotool (sudo apt install xdotool) or write access to /dev/uinput")

// x11Input injects evs with xdotool, else through uinput.
func x11Input(m Monitor, evs []InputEvent) error {
	if _, err := x11Display(); err != nil {
		return err
	}
	x11InputMu.Lock()
	defer x11InputMu.Unlock()
	if !onPath("xdotool") {
		if !uinputWritable() {
			return errNoXdotool
		}
		ms, _ := x11Monitors()
		return uinputSend(m, ms, evs)
	}
	for _, r := range xdotoolRuns(m, evs) {
		if err := runTool(inputTimeout+time.Duration(len(r.Stdin))*10*time.Millisecond, r.Stdin, "xdotool", r.Args...); err != nil {
			return err
		}
	}
	return nil
}
