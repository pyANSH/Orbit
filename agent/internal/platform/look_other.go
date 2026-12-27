// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

package platform

func DetectMachine() Machine                    { return Machine{Finish: "graphite"} }
func WallpaperFiles() ([]string, bool)          { return nil, true }
func ReadWallpaper(path string) ([]byte, error) { return readWallpaperFile(path) }
