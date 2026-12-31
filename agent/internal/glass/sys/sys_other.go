// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package sys

import "orbit/internal/glass/core"

// New needs Windows.
func New() (*Sys, error) { return nil, core.ErrUnsupported }
