// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/server"
)

// The hook's side of writing to a session (docs/PROTOCOL.md 62), Claude Code only:
//   - `--talk` on SessionStart and Stop: an asyncRewake hook that stays in the background while the session is open,
//     takes what the user writes in Orbit and exits 2 with it. Claude Code reads it at once: at rest it starts a turn,
//     at work it reads it between two steps. Its next UserPromptSubmit carries the text's id back (talkPrompt).
//   - the code changes, output and replies of a session, sent only when Orbit asks for them (sendContent).

var (
	hookTalkFor  = 11*time.Hour + 55*time.Minute // under claudeTalkTimeout: the hook ends by itself
	hookTalkDown = 10 * time.Minute              // Orbit may be away this long (an update, a restart)
	hookTalkSlow = 5 * time.Second               // between two tries then
)

// talkFields adds what Orbit needs to know to write to this session.
func talkFields(ev *hookPost, talk bool, env func(string) string) {
	ev.Run = env(claudecode.RunEnv)
	ev.Headless = strings.HasPrefix(env("CLAUDE_CODE_ENTRYPOINT"), "sdk-")
	ev.Talks = talk
	ev.Distro = env("WSL_DISTRO_NAME")
}

// talkHead starts the text Claude Code is given; talkPrompt finds it again.
const talkHead = "Orbithread message "

var talkHeadRe = regexp.MustCompile(talkHead + `([0-9a-f]{16})\.`)

const wokeHead = "Orbithread: the user answered your question"

// talkText is what Claude Code reads: only what is so. Claude Code tells Claude that a hook's text isn't user input, and
// Orbit doesn't argue with that: Claude may ask the user to confirm in the session (PROTOCOL 62.4).
func talkText(id, by, text string) string {
	return talkHead + id + ". Written in Orbithread on " + platform.CleanDisplay(by, 48) +
		":\n\n" + text
}

// talkPrompt: a prompt that is Orbit's own waking of the session, as UserPromptSubmit has it: the text's id, or woke
// for a late answer, with the line to show for it. Orbit fills in the text of an id.
func talkPrompt(prompt string) (line, id string, woke bool) {
	if !strings.Contains(prompt, "<task-notification>") && !strings.HasPrefix(strings.TrimSpace(prompt), talkHead) {
		return "", "", false
	}
	if m := talkHeadRe.FindStringSubmatch(prompt); m != nil {
		return "", m[1], false
	}
	if strings.Contains(prompt, liveHead) { // its words stay in the call
		return "the live call goes on", "", true
	}
	if i := strings.Index(prompt, wokeHead); i >= 0 {
		text, _, _ := strings.Cut(prompt[i:], "\n")
		return promptText(strings.TrimPrefix(text, "Orbithread: ")), "", true
	}
	return "", "", false
}

// parentGone: the agent that started this hook is gone (killed, its terminal closed).
func parentGone(parent int) bool { return runtime.GOOS != "windows" && os.Getppid() != parent }

// hookWait waits for a late answer and a live call's words (late) and for what the user writes (ev.listen), whichever comes first; both when
// they come together. "" = nothing to tell Claude Code.
func hookWait(ctx context.Context, o *mcpOrbit, ev hookPost, late bool) string {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ppid := os.Getppid()
	got := make(chan string, 2)
	n := 0
	run := func(f func() string) {
		n++
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("internal error: %v", r)
					got <- ""
				}
			}()
			got <- f()
		}()
	}
	if late {
		// a stop that follows a stop hook (Orbit's own waking too): only a live call still counts
		run(func() string { return hookWakeLive(ctx, o, ppid, ev.Session, ev.StopActive) })
	}
	if ev.Talks && !ev.Headless && ev.Run == "" {
		run(func() string { return hookTalk(ctx, o, ev) })
	}
	var texts []string
	for range n {
		if t := <-got; t != "" {
			texts = append(texts, t)
			cancel() // the other one ends too; what it had already taken is told as well
		}
	}
	return strings.Join(texts, "\n\n")
}

// hookTalk waits for what the user writes to the session and returns what Claude Code is told.
func hookTalk(ctx context.Context, o *mcpOrbit, ev hookPost) string {
	parent := os.Getppid()
	waiter := config.RandomHex(8)
	until, down := time.Now().Add(hookTalkFor), time.Time{}
	first, told := "&first=1", 0
	for time.Now().Before(until) && ctx.Err() == nil {
		if parentGone(parent) {
			return ""
		}
		tok := o.loadToken()
		if tok == "" {
			return ""
		}
		st, b, err := o.do(ctx, http.MethodGet, "/api/x/v1/agent/talk?session="+url.QueryEscape(ev.Session)+"&waiter="+waiter+first+
			fmt.Sprintf("&wait=%d", hookPollWait), tok, nil)
		if err != nil || st == http.StatusTooManyRequests || st >= 500 {
			if ctx.Err() != nil {
				return ""
			}
			if down.IsZero() {
				down = time.Now()
			}
			if time.Since(down) > hookTalkDown {
				return ""
			}
			select {
			case <-time.After(hookTalkSlow):
			case <-ctx.Done():
			}
			continue
		}
		var a struct{ State, ID, Text, By string }
		if st != http.StatusOK || json.Unmarshal(b, &a) != nil {
			return "" // turned off, or an older Orbit
		}
		down = time.Time{}
		switch a.State {
		case "message":
			return talkText(a.ID, a.By, a.Text)
		case "open":
			first, told = "", 0
		case "unknown": // Orbit was restarted: tell it about the session again
			again := hookPost{Event: "start", Kind: "relisten", Agent: ev.Agent, Session: ev.Session, Project: ev.Project, Silent: true,
				PID: ev.PID, Branch: ev.Branch, App: ev.App, Open: ev.Open, Talks: true, Distro: ev.Distro}
			st, _, err := o.do(ctx, http.MethodPost, "/api/x/v1/agent/hook", tok, again)
			if told++; told > 5 {
				return ""
			}
			if err != nil || st != http.StatusOK || told > 1 {
				select {
				case <-time.After(hookTalkSlow):
				case <-ctx.Done():
				}
			}
		default:
			return ""
		}
	}
	return ""
}

// ---- code changes, output, replies ----------------------------------------------------------------------------

// sendContent sends the event's content when Orbit's answer b asks for it, without the secrets Orbit knows the look of.
func sendContent(ctx context.Context, o *mcpOrbit, ev hookPost, b []byte) {
	var a struct {
		Content bool `json:"content"`
	}
	if ev.content == nil || json.Unmarshal(b, &a) != nil || !a.Content {
		return
	}
	body := map[string]any{"session": ev.Session, "item": server.CleanItem(*ev.content, ev.command)}
	if st, b, err := o.do(ctx, http.MethodPost, "/api/x/v1/agent/hook/content", o.loadToken(), body); err != nil {
		log.Print(err)
	} else if st != http.StatusOK {
		log.Print(refusal(st, b))
	}
}

func replyItem(text string) *server.AgentItem {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return &server.AgentItem{Kind: "reply", Text: text}
}

// toolItem is what a tool call that ran changed or printed, with the whole command of an output. Only edits (their
// diff) and shell commands (their output): never what a file held that was only read, or an MCP tool's answer.
func toolItem(h claudeHook) (*server.AgentItem, string) {
	var in struct {
		Command string `json:"command"`
		Path    string `json:"file_path"`
		Note    string `json:"notebook_path"`
	}
	_ = json.Unmarshal(h.ToolInput, &in)
	switch h.ToolName {
	case "Bash", "PowerShell":
		it := &server.AgentItem{Kind: "output", Tool: h.ToolName, Title: stepSummary("claude", h.ToolName, h.ToolInput, h.Cwd)}
		if h.Event == "PostToolUseFailure" {
			it.Text, it.Failed = h.Error, true
			return it, in.Command
		}
		var out struct {
			Stdout      string `json:"stdout"`
			Stderr      string `json:"stderr"`
			Interrupted bool   `json:"interrupted"`
			Image       bool   `json:"isImage"`
		}
		if json.Unmarshal(h.Response, &out) != nil && json.Unmarshal(h.Response, &out.Stdout) != nil {
			return nil, ""
		}
		it.Text, it.Failed = joinNonEmpty(strings.TrimRight(out.Stdout, "\n"), strings.TrimRight(out.Stderr, "\n")), out.Interrupted
		if out.Image {
			it.Text, it.Hidden = "", "image"
		}
		return it, in.Command
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		if h.Event != "PostToolUse" {
			return nil, ""
		}
		var out struct {
			Type    string `json:"type"`
			Content string `json:"content"`
			Patch   []struct {
				OldStart, OldLines, NewStart, NewLines int
				Lines                                  []string
			} `json:"structuredPatch"`
		}
		if json.Unmarshal(h.Response, &out) != nil {
			return nil, ""
		}
		it := &server.AgentItem{Kind: "diff", Tool: h.ToolName, Title: relPath(cmpOr(in.Path, in.Note), h.Cwd)}
		var b strings.Builder
		for _, p := range out.Patch {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", p.OldStart, p.OldLines, p.NewStart, p.NewLines)
			for _, l := range p.Lines {
				b.WriteString(l + "\n")
				switch {
				case strings.HasPrefix(l, "+"):
					it.Added++
				case strings.HasPrefix(l, "-"):
					it.Removed++
				}
			}
		}
		if len(out.Patch) == 0 && out.Type == "create" {
			it.Created = true
			lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(out.Content, "\r\n", "\n"), "\n"), "\n")
			if out.Content == "" {
				lines = nil
			}
			it.Added = len(lines)
			fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
			for _, l := range lines {
				b.WriteString("+" + l + "\n")
			}
		}
		if b.Len() == 0 {
			return nil, ""
		}
		it.Text = b.String()
		return it, ""
	}
	return nil, ""
}
