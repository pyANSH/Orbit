// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

package claudecode

import "context"

// Claude Code is started on Windows, macOS and Linux only (proc.go).

// Proc is one Claude Code process (never here).
type Proc struct{}

func Find() (string, error)              { return "", ErrUnsupported }
func Version(exe string) (string, error) { return "", ErrUnsupported }
func Start(o Options) (*Proc, error)     { return nil, ErrUnsupported }
func (p *Proc) Alive() bool              { return false }
func (p *Proc) SessionID() string        { return "" }
func (p *Proc) Close()                   {}
func (p *Proc) Ask(ctx context.Context, question string, on func(Line)) (ResultInfo, error) {
	return ResultInfo{}, ErrUnsupported
}
func (p *Proc) Turn(ctx context.Context, question string, on func(Line)) (ResultInfo, error) {
	return ResultInfo{}, ErrUnsupported
}
