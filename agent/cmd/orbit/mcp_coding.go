// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Coding mode tools of `Orbit mcp` (docs/PROTOCOL.md 53): coding_mode (status, pause for a heavy run, resume),
// power_hogs (the watchdog's busiest processes) and kill_process (an agent's own child at once; anything else only
// after the user says Kill). Orbit decides who may end what: the server checks the caller through the loopback
// connection on Windows, never by what this process says.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func init() {
	mcpTools = append(mcpTools, mcpCodingTools...)
	for k, v := range map[string]noteTool{"coding_mode": (*mcpServer).codingModeTool, "power_hogs": (*mcpServer).powerHogsTool,
		"kill_process": (*mcpServer).killProcessTool} {
		mcpNoteHandlers[k] = v
	}
}

var mcpCodingTools = []map[string]any{
	{"name": "coding_mode", "description": "Orbithread's Coding mode on this PC: a low-power profile while agents work and nobody " +
		"is at the PC (CPU capped, boost off, busy apps throttled). status: is it on, why, until when. pause: turn it off for " +
		"1–60 minutes for a heavy run (a full build, a big test suite); the user sees who paused it and why on the island, " +
		"and it comes back by itself. resume: end your pause early. Pausing works only if the user allows it.",
		"inputSchema": schema(map[string]any{
			"action":  map[string]any{"type": "string", "enum": []string{"status", "pause", "resume"}, "default": "status"},
			"minutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 60, "description": "pause: how long (required)."},
			"reason":  str("pause: what the heavy run is, a few words (\"full build\"); shown to the user."),
		})},
	{"name": "power_hogs", "description": "The processes using the most CPU or GPU on this PC, from Orbithread's watchdog: " +
		"CPU and GPU %, minutes over the limit, estimated watts, parent process, whether it lost its parent (orphaned), " +
		"and whether it is protected or may never be ended. Readings come once a minute.",
		"inputSchema": schema(map[string]any{}), "annotations": map[string]any{"readOnlyHint": true}},
	{"name": "kill_process", "description": "End one process on this PC (by pid): Orbithread closes it politely, then by force " +
		"after a grace time; only that process, never its children. A process you started yourself (your own process " +
		"tree) ends at once; anything else is asked to the user first (Kill / Don't kill) and this waits for the answer. " +
		"Orbithread, Windows' own processes, services, other users' and security software are never ended. Only use it for " +
		"something stuck or burning power that you are sure about.",
		"inputSchema": schema(map[string]any{
			"pid":    map[string]any{"type": "integer", "minimum": 1, "description": "The process id (from power_hogs)."},
			"reason": str("Why it should end, one line; the user sees it."),
		}, "pid", "reason"),
		"annotations": map[string]any{"destructiveHint": true}},
}

// Answers that aren't errors to retry: the user decides.
const (
	codingOffText    = "Coding mode is off in Settings → Features (or this PC has none), so there is nothing to change. Don't ask the user to turn it on."
	codingPausesText = "The user doesn't let agents pause Coding mode (Settings → Coding mode → Agents). Run the heavy job anyway, or ask the user."
)

// codingCall makes a Coding mode request; text non-empty is a plain answer (the feature is off, pauses are off).
func (s *mcpServer) codingCall(ctx context.Context, tool, method, path string, body any) (b []byte, text string, err error) {
	st, b, err := s.orbit.call(ctx, tool, method, path, body)
	switch {
	case err != nil:
		return nil, "", err
	case st == http.StatusOK:
		return b, "", nil
	case st == http.StatusForbidden && apiError(b) == "module off":
		return nil, codingOffText, nil
	case st == http.StatusForbidden && apiError(b) == "pauses off":
		return nil, codingPausesText, nil
	case st == http.StatusNotFound && strings.Contains(path, "/kill"):
		return nil, "", errors.New(apiError(b))
	case st == http.StatusNotFound:
		return nil, "", errors.New("This Orbithread is too old for Coding mode. Update Orbithread.")
	case st == http.StatusBadRequest || st == http.StatusConflict:
		return nil, "", errors.New(apiError(b))
	}
	return nil, "", refusal(st, b)
}

type codingView struct {
	Status struct {
		On          bool   `json:"on"`
		Source      string `json:"source"`
		Until       string `json:"until"`
		Schedule    string `json:"schedule"`
		PausedUntil string `json:"pausedUntil"`
		PausedBy    string `json:"pausedBy"`
		NeedsAdmin  bool   `json:"needsAdmin"`
	} `json:"status"`
	Reason string `json:"reason"`
	Pauses bool   `json:"pauses"`
}

func (v codingView) text() string {
	st := v.Status
	out := "Coding mode is off"
	if st.On {
		out = "Coding mode is on (" + cmpOr(st.Source, "manual") + ")"
		if t, err := time.Parse(time.RFC3339, st.Until); err == nil {
			out += " until " + t.Local().Format("15:04")
		}
	}
	if v.Reason != "" {
		out += ": " + v.Reason
	}
	out += ". Schedule: " + cmpOr(st.Schedule, "auto") + "."
	if t, err := time.Parse(time.RFC3339, st.PausedUntil); err == nil {
		out += fmt.Sprintf(" Paused by %s until %s.", cmpOr(st.PausedBy, "an agent"), t.Local().Format("15:04"))
	}
	if !v.Pauses {
		out += " Agents may not pause it."
	}
	return out
}

func (s *mcpServer) codingModeTool(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Action  string `json:"action"`
		Minutes int    `json:"minutes"`
		Reason  string `json:"reason"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	var b []byte
	var text string
	var err error
	switch a.Action {
	case "", "status":
		b, text, err = s.codingCall(ctx, "coding_mode", http.MethodGet, "/api/x/v1/coding", nil)
	case "pause":
		if a.Minutes < 1 || a.Minutes > 60 {
			return "", errors.New("minutes is required for pause: 1 to 60")
		}
		b, text, err = s.codingCall(ctx, "coding_mode", http.MethodPost, "/api/x/v1/coding/pause",
			map[string]any{"minutes": a.Minutes, "reason": clip(strings.TrimSpace(a.Reason), 120), "agent": s.title("")})
	case "resume":
		b, text, err = s.codingCall(ctx, "coding_mode", http.MethodPost, "/api/x/v1/coding/resume", map[string]any{})
	default:
		return "", errors.New(`action is "status", "pause" or "resume"`)
	}
	if err != nil || text != "" {
		return text, err
	}
	var v codingView
	if err := json.Unmarshal(b, &v); err != nil {
		return "", errors.New("Orbithread sent an answer this tool can't read. Update Orbithread.")
	}
	switch a.Action {
	case "pause":
		return fmt.Sprintf("Paused for %d min; the user sees it on the island. %s", a.Minutes, v.text()), nil
	case "resume":
		return "Pause ended. " + v.text(), nil
	}
	return v.text(), nil
}

type codingHog struct {
	PID         int     `json:"pid"`
	Name        string  `json:"name"`
	CPU         float64 `json:"cpu"`
	GPU         float64 `json:"gpu"`
	MinutesOver int     `json:"minutesOver"`
	Watts       float64 `json:"watts"`
	ParentPID   int     `json:"parentPid"`
	ParentName  string  `json:"parentName"`
	Orphaned    string  `json:"orphaned"`
	Protected   bool    `json:"protected"`
	NeverKill   string  `json:"neverKill"`
	Hard        bool    `json:"hard"`
	Hog         bool    `json:"hog"`
}

func (s *mcpServer) powerHogsTool(ctx context.Context, _ json.RawMessage) (string, error) {
	b, text, err := s.codingCall(ctx, "power_hogs", http.MethodGet, "/api/x/v1/coding/hogs", nil)
	if err != nil || text != "" {
		return text, err
	}
	var out struct {
		Hogs     []codingHog `json:"hogs"`
		Watchdog bool        `json:"watchdog"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return "", errors.New("Orbithread sent an answer this tool can't read. Update Orbithread.")
	}
	if len(out.Hogs) == 0 {
		if !out.Watchdog {
			return "Orbithread's watchdog is off in Settings → Coding mode, so there are no readings.", nil
		}
		return "No process is busy right now (readings come once a minute).", nil
	}
	var lines []string
	for _, h := range out.Hogs {
		l := fmt.Sprintf("%s (pid %d): %.0f%% CPU, %.0f%% GPU", h.Name, h.PID, h.CPU, h.GPU)
		if h.MinutesOver > 0 {
			l += fmt.Sprintf(", over the limit for %d min", h.MinutesOver)
		}
		if h.Watts >= 1 {
			l += fmt.Sprintf(", about %.0f W", h.Watts)
		}
		if h.ParentPID > 0 {
			l += fmt.Sprintf("; parent %s (pid %d)", cmpOr(h.ParentName, "unknown"), h.ParentPID)
		}
		l += "; orphaned: " + cmpOr(h.Orphaned, "unknown")
		if h.Protected {
			l += "; protected"
		}
		switch {
		case h.Hard:
			l += "; never ended (" + h.NeverKill + ")"
		case h.NeverKill != "":
			l += "; the user is asked first (" + h.NeverKill + ")"
		}
		lines = append(lines, "- "+l)
	}
	return "Busiest processes (CPU % of the whole processor, watts estimated):\n" + strings.Join(lines, "\n"), nil
}

type codingKillAnswer struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Result string `json:"result"`
	Asked  bool   `json:"asked"`
	Name   string `json:"name"`
	PID    int    `json:"pid"`
}

func (k codingKillAnswer) text() (string, bool) {
	what := fmt.Sprintf("%s (pid %d)", k.Name, k.PID)
	switch k.State {
	case "refused":
		return "Refused: " + k.Result + ".", true
	case "killed":
		t := "Ended " + what + ": " + k.Result + "."
		if k.Asked {
			t += " The user allowed it."
		}
		return t, true
	case "failed":
		return "Couldn't end " + what + ": " + k.Result + ".", true
	case "declined":
		return "The user said don't kill " + what + ". Don't ask again for it right away.", true
	case "expired":
		return "Nobody answered in time, so " + what + " was not ended.", true
	}
	return "", false
}

func (s *mcpServer) killProcessTool(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		PID    int    `json:"pid"`
		Reason string `json:"reason"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	a.Reason = strings.TrimSpace(a.Reason)
	switch {
	case a.PID <= 0:
		return "", errors.New("pid is required")
	case a.Reason == "":
		return "", errors.New("reason is required: the user sees it")
	}
	body := map[string]any{"pid": a.PID, "reason": clip(a.Reason, 300), "agent": s.title("")}
	if s.orbit.remote == nil {
		body["agentPid"] = os.Getppid() // a hint only: Orbit checks the real caller itself where it can
	}
	b, text, err := s.codingCall(ctx, "kill_process", http.MethodPost, "/api/x/v1/coding/kill", body)
	if err != nil || text != "" {
		return text, err
	}
	until := time.Now().Add(askWait)
	for {
		var k codingKillAnswer
		if err := json.Unmarshal(b, &k); err != nil {
			return "", errors.New("Orbithread sent an answer this tool can't read. Update Orbithread.")
		}
		if t, done := k.text(); done {
			return t, nil
		}
		if time.Now().After(until) {
			return fmt.Sprintf("No answer yet: the user is asked whether to end %s (pid %d). Call kill_process again later only if it still matters.",
				k.Name, k.PID), nil
		}
		b, text, err = s.codingCall(ctx, "kill_process", http.MethodGet, "/api/x/v1/coding/kill/"+url.PathEscape(k.ID)+"?wait=25", nil)
		if err != nil || text != "" {
			return text, err
		}
	}
}
