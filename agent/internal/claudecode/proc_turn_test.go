// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || darwin || linux

package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With ORBIT_FAKE_CLAUDE=1 this test program is a fake Claude Code (fakeClaudeMain): the Proc tests below start it.
func TestMain(m *testing.M) {
	if os.Getenv("ORBIT_FAKE_CLAUDE") == "1" {
		fakeClaudeMain()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeClaudeMain answers stream-json questions on stdin as Claude Code does: "slow" streams until it is interrupted
// (a control request), "stuck" never ends and ignores interrupts, anything else is answered at once with the turn's
// number.
func fakeClaudeMain() {
	out := json.NewEncoder(os.Stdout)
	lines := make(chan map[string]any)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				lines <- m
			}
		}
		close(lines)
	}()
	out.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "67781986-32f5-4720-bd7d-58e8f015b0f7"})
	turns := 0
	text := func(s string) {
		out.Encode(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta",
			"delta": map[string]any{"type": "text_delta", "text": s}}})
	}
	for m := range lines {
		if m["type"] != "user" {
			continue
		}
		turns++
		q, _ := m["message"].(map[string]any)["content"].(string)
		out.Encode(map[string]any{"type": "stream_event", "event": map[string]any{"type": "message_start"}})
		switch q {
		case "slow", "stuck":
			tick := time.NewTicker(20 * time.Millisecond)
		wait:
			for {
				select {
				case <-tick.C:
					text("…")
				case c, ok := <-lines:
					if !ok {
						return
					}
					if c["type"] == "control_request" && q == "slow" {
						out.Encode(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success",
							"request_id": c["request_id"]}})
						out.Encode(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true})
						break wait
					}
				}
			}
			tick.Stop()
		default:
			a := fmt.Sprintf("answer %d", turns)
			text(a)
			out.Encode(map[string]any{"type": "result", "subtype": "success", "result": a})
		}
	}
}

func fakeProc(t *testing.T) *Proc {
	t.Setenv("ORBIT_FAKE_CLAUDE", "1")
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Start(Options{Exe: exe, Dir: dir, Prompt: filepath.Join(dir, "prompt.txt")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// Turn: a cancelled turn is interrupted and the conversation goes on in the same process; Ask ends the process.
func TestTurnInterrupt(t *testing.T) {
	p := fakeProc(t)
	if res, err := p.Turn(context.Background(), "hello", nil); err != nil || res.Text != "answer 1" {
		t.Fatalf("%+v %v", res, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	var got strings.Builder
	_, err := p.Turn(ctx, "slow", func(l Line) { got.WriteString(l.Text) })
	took := time.Since(t0)
	if !errors.Is(err, context.DeadlineExceeded) || got.Len() == 0 || !p.Alive() || took > time.Second {
		t.Fatalf("interrupted: %v, said %q, alive %v, took %s", err, got.String(), p.Alive(), took)
	}
	t.Logf("the interrupted turn ended %s after it was cancelled", took-200*time.Millisecond)
	if res, err := p.Turn(context.Background(), "again", nil); err != nil || res.Text != "answer 3" {
		t.Fatalf("after the interrupt: %+v %v", res, err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.Ask(ctx, "slow", nil); err == nil || p.Alive() {
		t.Fatalf("Ask cancelled: %v, alive %v", err, p.Alive())
	}
}

// A turn that doesn't end when interrupted ends the process.
func TestTurnStuck(t *testing.T) {
	old := InterruptWait
	InterruptWait = 300 * time.Millisecond
	t.Cleanup(func() { InterruptWait = old })
	p := fakeProc(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.Turn(ctx, "stuck", nil); err == nil || p.Alive() {
		t.Fatalf("stuck: %v, alive %v", err, p.Alive())
	}
}
