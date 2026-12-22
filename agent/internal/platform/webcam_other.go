// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// WebcamReady reports whether the virtual camera is installed.
func WebcamReady() bool { return false }

// WebcamSupported reports whether this system can have one.
func WebcamSupported() bool { return false }

func OpenWebcam(w, h, fps int) (WebcamOut, error) { return nil, ErrUnsupported }

func OpenH264Decoder(w, h, fps int) (VideoDecoder, error) { return nil, ErrUnsupported }

// CameraSupported reports whether Orbit can open this PC's cameras.
func CameraSupported() bool { return false }

func Cameras() ([]CameraInfo, error) { return nil, ErrUnsupported }

func OpenCamera(id string, w, h, fps int) (CameraIn, error) { return nil, ErrUnsupported }
