// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"strings"
	"testing"

	"orbit/internal/meetroutine"
)

func TestRoutinePrompt(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runRoutine([]string{"prompt"}, &out, &errOut); code != 0 || out.String() != meetroutine.SchedulePrompt() {
		t.Fatalf("code %d, out %q", code, out.String())
	}
	if !strings.Contains(out.String(), "meeting_job_take") {
		t.Errorf("prompt doesn't name meeting_job_take: %q", out.String())
	}
	out.Reset()
	if code := runRoutine(nil, &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "routine prompt") {
		t.Fatalf("no verb: code %d, out %q, err %q", code, out.String(), errOut.String())
	}
}
