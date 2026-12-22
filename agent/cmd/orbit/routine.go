// SPDX-License-Identifier: GPL-3.0-or-later

package main

// `Orbit routine prompt`: prints the prompt for a scheduled task (T3 Code, Claude Code) that picks up meeting
// hand-offs through Orbit's MCP tools (meeting_job_take…, PROTOCOL 61). The same words as the Meetings page's
// Copy agent prompt; no running Orbit needed.

import (
	"fmt"
	"io"

	"orbit/internal/meetroutine"
	"orbit/internal/platform"
)

func runRoutine(args []string, out, errOut io.Writer) int {
	platform.AttachConsole()
	if len(args) == 1 && args[0] == "prompt" {
		fmt.Fprint(out, meetroutine.SchedulePrompt())
		return 0
	}
	fmt.Fprintln(errOut, "usage: orbit routine prompt   (prints the prompt for a scheduled coding agent that picks up meeting hand-offs)")
	return 2
}
