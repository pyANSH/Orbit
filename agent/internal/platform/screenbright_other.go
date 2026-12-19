// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !windows

package platform

// WatchBrightKeys: this system's brightness keys can't be watched.
func WatchBrightKeys(take func(up bool) bool) (stop func(), err error) { return nil, ErrUnsupported }

// ScreenBrightOwn: the keys do what they do.
func ScreenBrightOwn() bool { return true }

// ScreenBrightStep: no screen's brightness is reached here yet.
func ScreenBrightStep(steps int) (BrightResult, error) { return BrightResult{}, ErrUnsupported }

// ScreenDimRestore: no screen is dimmed in software here.
func ScreenDimRestore(levels map[string]float64) {}

// ShowBright: no bar is drawn here.
func ShowBright(res BrightResult) {}

// SetVolumeKeys: this system's volume keys aren't watched.
func SetVolumeKeys(take func(step int) bool) {}

// ShowVolume: no bar is drawn here.
func ShowVolume(level float64, muted bool) {}
