// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The usage tool of `Orbit mcp` (PROTOCOL 49.21): what Orbit spent on this PC, counted per day: meetings' minutes,
// the speech models' sound and compute, Claude's calls, time and tokens, dictations. Numbers only, read-only, from
// GET /api/x/v1/usage with the token Orbit's MCP connection already has (the one presence uses).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

func init() {
	mcpTools = append(mcpTools, mcpUsageTool)
	mcpNoteHandlers["usage"] = (*mcpServer).usageTool
}

var mcpUsageTool = map[string]any{
	"name": "usage",
	"description": "What Orbithread spent on this PC, counted per day (numbers only, read-only): meetings (how many, minutes " +
		"listened and recorded, started by itself or by hand); each speech model by use (commands, shortcut, dictation, " +
		"meeting, after, again): readings, seconds of sound read and of compute, times it was too slow, stretches a " +
		"meeting skipped; Claude by use and model: calls, seconds waited, failures by kind, and the tokens and price " +
		"Claude Code reported; dictations. derived has hours of sound and compute per model, computePerSound (compute ÷ " +
		"sound: times real time on this PC) and the share of meeting sound each model fell behind on. Use it to weigh " +
		"running models here against paying per use.",
	"inputSchema": schema(map[string]any{
		"days": map[string]any{"type": "integer", "minimum": 1, "maximum": 400, "default": 30,
			"description": "How many days back, today included."},
		"by": map[string]any{"type": "string", "enum": []string{"day", "week", "total"}, "default": "total",
			"description": "Each day with something counted, each week (Monday to Sunday), or the whole range."},
	}),
	"annotations": map[string]any{"readOnlyHint": true},
}

func (s *mcpServer) usageTool(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Days *int   `json:"days"`
		By   string `json:"by"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	q := url.Values{}
	if a.Days != nil {
		if *a.Days < 1 || *a.Days > 400 {
			return "", errors.New("days is 1 to 400")
		}
		q.Set("days", strconv.Itoa(*a.Days))
	}
	switch a.By {
	case "":
	case "day", "week", "total":
		q.Set("by", a.By)
	default:
		return "", errors.New("by is day, week or total")
	}
	path := "/api/x/v1/usage"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	st, b, err := s.orbit.call(ctx, "usage", http.MethodGet, path, nil)
	switch {
	case err != nil:
		return "", err
	case st == http.StatusNotFound:
		return "", errors.New("This Orbithread is too old to count what it spends. Update Orbithread.")
	case st != http.StatusOK:
		return "", refusal(st, b)
	}
	return string(b), nil
}
