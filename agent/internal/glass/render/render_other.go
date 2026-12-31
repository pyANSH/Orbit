// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows || !amd64

package render

import (
	"errors"
	"runtime"
	"time"

	"orbit/internal/glass/core"
)

// Shell is the running glass shell; here there is none.
type Shell struct{}

// Supported says why there is no shell. On Windows it needs the x64 program: Go can't hand Windows' compositor
// fractional numbers on ARM.
func Supported() error {
	if runtime.GOOS == "windows" {
		return errors.New("the glass shell needs the x64 version of Orbithread")
	}
	return core.ErrUnsupported
}

func Open(Options) (*Shell, error) { return nil, Supported() }

func (*Shell) Set(core.Settings)                       {}
func (*Shell) Toggle(string)                           {}
func (*Shell) Hide(bool)                               {}
func (*Shell) Stats() core.Report                      { return core.Report{} }
func (*Shell) Perf() core.PerfReport                   { return core.PerfReport{} }
func (*Shell) Close()                                  {}
func (*Shell) Done() <-chan struct{}                   { c := make(chan struct{}); close(c); return c }
func (*Shell) Measure(time.Duration, bool) core.Report { return core.Report{} }
