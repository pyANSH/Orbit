// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

package platform

import (
	"errors"
	"net/netip"
	"syscall"
	"time"
)

// ErrNotRunning: no running instance answered on the named pipe.
var ErrNotRunning = errors.New("Orbithread is not running")

// ExclusiveListenControl: Windows only; elsewhere listeners are exclusive by default.
func ExclusiveListenControl(network, address string, c syscall.RawConn) error { return nil }

// LoopbackPeerIsCurrentUser is Windows only.
func LoopbackPeerIsCurrentUser(client, server netip.AddrPort) (bool, error) {
	return false, ErrUnsupported
}

func PipeName() (string, error)                                  { return "", ErrUnsupported }
func PipeServe(handle func(cmd string) string) (func(), error)   { return nil, ErrUnsupported }
func PipeCall(cmd string, timeout time.Duration) (string, error) { return "", ErrUnsupported }

// ProtectSecret is DPAPI on Windows; the dev build keeps the bytes as they are.
func ProtectSecret(data []byte) ([]byte, error) { return append([]byte(nil), data...), nil }

// UnprotectSecret undoes ProtectSecret.
func UnprotectSecret(data []byte) ([]byte, error) { return append([]byte(nil), data...), nil }
