// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"orbit/internal/claudecode"
)

// The quick calls to Claude Code (PROTOCOL 49.20): what Orbit doesn't know (voice_fallback.go) and Dictation's cleanup
// (voice_clean.go). Each is one process for one question, started when it's needed and ended with its answer: no
// tools at all, its own system prompt (the file named, written each time) in place of Claude Code's, none of the
// user's customisations, nothing kept on disk (claudecode.Options.Quick), in the place Ask Claude's Claude Code runs
// (this PC or WSL). The text goes on standard input, never on a command line, and the sound never leaves the PC.

// errQuickNone: Claude Code isn't installed (where Ask Claude looks for it).
var errQuickNone = errors.New("Claude Code isn't installed")

// claudeQuick asks Claude Code input with the system prompt prompt (file: its name in Claude's data folder) and
// model, and returns the reply's text. ctx bounds it all, starting included.
func (v *voiceState) claudeQuick(ctx context.Context, file, prompt, model, input string) (string, error) {
	if v.claudeOut() {
		return "", errClaudeOut
	}
	if text, ok := v.workQuickly(ctx, file, prompt, model, input); ok { // on another device (work_claude.go)
		return text, nil
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}
	o, err := v.claudeOptionsFor(model)
	if err != nil {
		if strings.Contains(err.Error(), "isn't installed") {
			return "", errQuickNone
		}
		return "", err
	}
	o.Prompt = filepath.Join(claudeDir(), file)
	if err := promptWrite(o.Prompt, prompt); err != nil { // another quick call may start at the same time
		return "", err
	}
	o.Quick, o.AddDirs, o.Resume = true, nil, ""
	type started struct {
		conv claudeConv
		err  error
	}
	got := make(chan started, 1)
	go func() {
		conv, err := claudeStart(o)
		got <- started{conv, err}
	}()
	var conv claudeConv
	select {
	case s := <-got:
		if s.err != nil {
			return "", s.err
		}
		conv = s.conv
	case <-ctx.Done():
		go func() { // it may still start: end it then
			if s := <-got; s.conv != nil {
				s.conv.Close()
			}
		}()
		return "", ctx.Err()
	}
	defer conv.Close()
	var text strings.Builder
	res, err := claudeCount{conv, quickUse(file)}.Ask(ctx, input, func(l claudecode.Line) {
		if l.Kind == claudecode.Text {
			text.WriteString(l.Text)
		}
	})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil && res.IsError {
		err = errors.New("Claude: " + nonEmpty(strings.TrimSpace(res.Text), "something went wrong"))
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(nonEmpty(res.Text, text.String())), nil
}
