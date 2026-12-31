// SPDX-License-Identifier: GPL-3.0-or-later

// Command orbit-guard puts the Windows taskbar back when Orbithread is gone without having done it: when Windows
// removes the Microsoft Store package while the glass shell is on (internal/glass/core/guard.go, docs/SHELL.md). Only
// that package has it, as OrbitGuard.exe. It waits for its input to end, and does nothing else.
package main

import (
	"os"

	"orbit/internal/glass/core"
)

func main() { os.Exit(core.Guard(os.Stdin, os.Stdout)) }
