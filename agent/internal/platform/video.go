// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"image"
	"strconv"
	"time"
)

// The video screen stream and window sharing (PROTOCOL 20.6). Windows implements them (dxgi_windows.go,
// h264_windows.go, winshare_windows.go); video_other.go returns ErrUnsupported elsewhere. Pure helpers shared by
// every build live in videoconv.go:
//
//	BGRAToNV12(dst []byte, f Frame, w, h int) []byte // f (whole frame) scaled to w×h (even), BT.709 limited; dst reused
//	AVCCodec(au []byte) string                       // "avc1.PPCCLL" from an access unit's SPS, "" without one
//	IsKeyAU(au []byte) bool                          // the access unit holds an IDR slice
//
// Windows only (stubs elsewhere):
//
//	OpenDuplicator(m Monitor) (Duplicator, error)    // DXGI Desktop Duplication of m
//	OpenH264(o EncoderOptions) (VideoEncoder, error) // Media Foundation: hardware encoder first, then Microsoft's
//	ListWindows() ([]WindowInfo, error)              // the Alt+Tab windows, front to back, not Orbit's own
//	WindowState(id uint64) (r image.Rectangle, minimized, ok bool) // visible frame; ok=false: the window is gone
//	WindowTitle(id uint64) string
//	FocusWindow(id uint64) error                     // restore if minimised and bring to the front
//	IsFrontWindow(id uint64) bool                    // id, or a window it owns / of its process, is in front
//	FitWindow(id uint64, w, h int) (restore func(), err error) // resize the frame to w×h px, clamped to its work area
//	WorkArea(m Monitor) image.Rectangle              // desktop px without the taskbar
//	CursorNow(prev uintptr) Cursor                   // the pointer; Image only when its shape is new (ID != prev)
//	SetWindowView(v WindowView) bool                 // dashboard window mode; false = not native (use the DOM)
//	SetKeyGrab(sink func(KeyStroke), winOnly bool)   // nil = off; winOnly: just the Windows key; see KeyStroke

// ErrCaptureLost: the duplication must be reopened (display mode change, secure desktop, display unplugged).
var ErrCaptureLost = errors.New("screen capture lost")

// ErrInputBlocked: the OS refused injected input (Windows: the lock screen, or an elevated window in front of a
// non-elevated Orbit).
var ErrInputBlocked = errors.New("input blocked (locked screen, or an admin window is in front)")

// ErrPointerHeld: injected input has no effect because a program holds the pointer (a full-screen game with an
// anti-cheat); input is refused while it lasts (Windows, see pointerWatch).
var ErrPointerHeld = errors.New("a program on this PC holds the pointer (a full-screen game?)")

// Duplicator captures one monitor as its desktop changes.
type Duplicator interface {
	// Next waits up to timeout for the desktop to change, then copies region (monitor-relative physical px,
	// clipped to the monitor) into a CPU frame (BGRA) valid until the next call. changed is false when nothing
	// changed within timeout; the frame is then still region's latest picture (a new region is copied from the
	// last desktop image, so retargeting never waits for a change).
	Next(region image.Rectangle, timeout time.Duration) (f Frame, changed bool, err error)
	Close()
}

// EncoderOptions configures an H.264 encoder for low latency (no B-frames, one access unit out per frame in).
type EncoderOptions struct {
	W, H     int // even
	FPS      int
	Kbps     int
	Software bool // skip hardware encoders
}

// EncoderInfo describes an opened encoder.
type EncoderInfo struct {
	Name     string // the MFT's friendly name
	Hardware bool
}

// VideoEncoder compresses NV12 frames (W×H luma, then W×H/2 interleaved CbCr) into Annex B access units.
// Not safe for concurrent use.
type VideoEncoder interface {
	// Encode compresses one frame shown at at; key forces an IDR. au is nil when the encoder held the frame back.
	// SPS and PPS precede every IDR.
	Encode(nv12 []byte, at time.Duration, key bool) (au []byte, err error)
	SetBitrate(kbps int) error
	Info() EncoderInfo
	Close()
}

// WindowInfo is one shareable top-level window.
type WindowInfo struct {
	ID        uint64 // HWND
	Title     string
	App       string          // product name of the exe, else its file name
	Icon      []byte          // 32×32 PNG; nil if none
	Rect      image.Rectangle // visible frame (DWM extended frame bounds), physical desktop px
	Minimized bool
}

// Cursor is the mouse pointer.
type Cursor struct {
	X, Y    int // desktop physical px (the hotspot)
	Visible bool
	ID      uintptr // changes with the shape
	Shape   string  // CSS cursor keyword, or "image" (Image set when ID != prev)
	Image   []byte  // PNG of an app's own colour pointer
	HotX    int
	HotY    int
}

// WindowView is the dashboard window's mode for the screen viewer (PROTOCOL 20.6).
type WindowView struct {
	Mode  string // normal | screen | full | app
	Title string // app: window title
	W, H  int    // app: page size in CSS px (0 = keep)
}

// KeyStroke is one key from the keyboard grab: a Windows virtual-key and scan code. Ctrl+Alt shortcuts never reach
// the sink: the page gets them as window.orbitScreenKey(name).
type KeyStroke struct {
	VK, Scan uint16
	Ext, Up  bool
}

// ownWindowListed: a window of Orbit's own process is listed only when it is the dashboard's main window (dashboard;
// 0: none open, or the tray flyout), and only for ListTestWindows (withDashboard): the island, overlays and other
// helper windows never are.
func ownWindowListed(id, dashboard uint64, withDashboard bool) bool {
	return withDashboard && dashboard != 0 && id == dashboard
}

// WindowID formats a window id as in the protocol (hex HWND); ParseWindowID reads it back.
func WindowID(id uint64) string { return strconv.FormatUint(id, 16) }

func ParseWindowID(s string) (uint64, bool) {
	v, err := strconv.ParseUint(s, 16, 64)
	return v, err == nil && v != 0
}
