// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package audio

// StartPCLoopback uses the ordinary loopback outside Windows.
func StartPCLoopback(onPCM func([]byte)) (Stream, error) {
	return StartLoopback(onPCM)
}
