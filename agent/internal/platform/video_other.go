// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin

package platform

import "image"

// Video stream and window sharing are Windows only (PROTOCOL 20.6); see video.go.

func OpenDuplicator(m Monitor) (Duplicator, error)    { return nil, ErrUnsupported }
func OpenH264(o EncoderOptions) (VideoEncoder, error) { return nil, ErrUnsupported }
func ListWindows() ([]WindowInfo, error)              { return nil, ErrUnsupported }
func ListTestWindows() ([]WindowInfo, error)          { return nil, ErrUnsupported }
func WindowState(id uint64) (r image.Rectangle, minimized, ok bool) {
	return image.Rectangle{}, false, false
}
func WindowTitle(id uint64) string                              { return "" }
func FocusWindow(id uint64) error                               { return ErrUnsupported }
func IsFrontWindow(id uint64) bool                              { return false }
func FitWindow(id uint64, w, h int) (restore func(), err error) { return nil, ErrUnsupported }
func WorkArea(m Monitor) image.Rectangle                        { return image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height) }
func CursorNow(prev uintptr) Cursor                             { return Cursor{} }
func SetKeyGrab(sink func(KeyStroke), winOnly bool)             {}

// SetWindowView: only the bigger window; full screen is the page's (DOM Fullscreen API).
func SetWindowView(v WindowView) bool {
	SetWindowMode(v.Mode != "normal")
	return false
}
