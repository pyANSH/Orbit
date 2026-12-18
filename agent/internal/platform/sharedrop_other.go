// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

type shareDropOS struct{}

// ShareDropProbeAt: seeing what a drag carries as it passes is Windows' for now (a Mac reads its drag pasteboard).
func ShareDropProbeAt(x, y int) (*ShareDropProbe, error) { return nil, ErrUnsupported }

// Close: see ShareDropProbeAt.
func (p *ShareDropProbe) Close() {}
