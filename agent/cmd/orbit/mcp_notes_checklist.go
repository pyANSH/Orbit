// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The checklist tool of `Orbit mcp` (docs/NOTES.md 8): an agent gives the user a short-lived checklist they follow
// and tick in a full-page view on their PC and Android phone. It is a note in Checklists/ (front matter type:
// checklist), made by POST /api/x/v1/vault/checklist, which also notifies the user. The same gates as the other
// Notes tools: AI agents and Orbit Notes on, and an agent on another machine needs its "Can use Orbit Notes" switch.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

const checklistMaxItems = 50

func init() {
	mcpTools = append(mcpTools, mcpChecklistTool)
	mcpNoteHandlers["checklist"] = (*mcpServer).checklistTool
}

var mcpChecklistTool = map[string]any{
	"name": "checklist",
	"description": "Give the user a checklist to follow: steps they tick off one by one in a full-page view on their PC " +
		"and Android phone (an iPhone shows it as a normal note). Use it when the user has to do several things " +
		"themselves, in order (set something up, a release, a trip). It is saved in their Orbithread notes (Checklists/), " +
		"they get a notification that opens it, and it is removed after a few days (the user chooses how long; " +
		"keep_days overrides that). Read their ticks later with notes_read (\"- [x]\" = done) and change it with " +
		"notes_write (mode overwrite, keep the front matter). Steps: short, one action each.",
	"inputSchema": schema(map[string]any{
		"title": str(`What the checklist is for, e.g. "Set up the new laptop".`),
		"items": map[string]any{"type": "array", "minItems": 1, "maxItems": checklistMaxItems,
			"description": `The steps, in order: a text, or {"text": "...", "note": "a detail shown under the step"}.`,
			"items": map[string]any{"anyOf": []any{
				map[string]any{"type": "string"},
				map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"},
					"note": map[string]any{"type": "string"}}, "required": []string{"text"}},
			}}},
		"intro":     str("A sentence or two shown above the steps. Optional."),
		"keep_days": map[string]any{"type": "integer", "minimum": 1, "maximum": 30, "description": "How many days to keep it. Optional: the user's setting otherwise."},
	}, "title", "items"),
}

func (s *mcpServer) checklistTool(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Title    string            `json:"title"`
		Items    []json.RawMessage `json:"items"`
		Intro    string            `json:"intro"`
		KeepDays *int              `json:"keep_days"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	title := clip(a.Title, 100)
	switch {
	case title == "":
		return "", errors.New("title is required")
	case len(a.Items) == 0 || len(a.Items) > checklistMaxItems:
		return "", fmt.Errorf("items: 1 to %d steps", checklistMaxItems)
	case a.KeepDays != nil && (*a.KeepDays < 1 || *a.KeepDays > 30):
		return "", errors.New("keep_days is 1 to 30")
	}
	body := map[string]any{"agent": s.title(""), "title": title, "items": a.Items, "intro": a.Intro}
	if a.KeepDays != nil {
		body["keepDays"] = *a.KeepDays
	}
	if op := hookOpen(os.Getenv, readSmall); op != nil { // "Open in T3 Code" (PROTOCOL 42.6)
		body["open"] = op
	}
	b, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	st, ans, err := s.orbit.vaultReq(ctx, "checklist", http.MethodPost, "/checklist", func() (io.Reader, error) { return bytes.NewReader(b), nil }, nil, nil)
	if err != nil {
		return "", err
	}
	switch {
	case st == http.StatusNotFound:
		return "", errors.New("This Orbithread can't make checklists yet. Update Orbithread, then try again.")
	case st == http.StatusForbidden && apiError(ans) == "module off":
		return "", errors.New("Orbithread Notes (or AI agents) is turned off in Orbithread, so no checklist was made.")
	case st != http.StatusOK:
		return "", refusal(st, ans)
	}
	var out struct {
		Path  string `json:"path"`
		Steps int    `json:"steps"`
		Keep  int    `json:"keep"`
		quietAnswer
	}
	if err := json.Unmarshal(ans, &out); err != nil {
		return "", err
	}
	return checklistAnswer(title, out.Path, out.Steps, out.Keep, out.quietAnswer), nil
}

// checklistAnswer tells the agent what was made and how the user reaches it.
func checklistAnswer(title, p string, steps, keep int, q quietAnswer) string {
	var t strings.Builder
	fmt.Fprintf(&t, "Made the checklist %q (%d step%s) at %s. ", title, steps, sOf(steps), p)
	if line := q.line("the notification is in Orbithread's list"); line != "" {
		t.WriteString(line + " The user can open it in Orbithread Notes → Checklists. ")
	} else {
		t.WriteString("The user got a notification on their PC and phones that opens it; it is also in Orbithread Notes → Checklists. ")
	}
	if keep == 0 {
		t.WriteString("It is kept until they delete it. ")
	} else {
		fmt.Fprintf(&t, "It is removed in %d day%s unless they keep it longer. ", keep, sOf(keep))
	}
	t.WriteString("Read their ticks with notes_read (\"- [x]\" = done); change it with notes_write (mode overwrite, keep the front matter).")
	return t.String()
}

// sOf is "s" unless n is 1.
func sOf(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
