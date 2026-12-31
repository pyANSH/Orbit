// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package core

import "os/exec"

func guardCommand(path string) *exec.Cmd { return exec.Command(path) }

func realPath(path string) string { return path }
