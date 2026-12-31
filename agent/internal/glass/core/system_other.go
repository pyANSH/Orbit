// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package core

import "time"

func systemExplorer() explorer { return nil }

// Keys is the running key takeover; Windows only.
type Keys struct{}

// StartKeys needs Windows.
func StartKeys(uintptr, uint32, bool) (*Keys, error) { return nil, ErrUnsupported }

func (*Keys) Pause(bool)                             {}
func (*Keys) Stop()                                  {}
func (*Keys) Latency() (keys int, p99 time.Duration) { return 0, 0 }
