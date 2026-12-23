// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/vault"
)

// The meeting note's Tasks checklist (PROTOCOL 66.6). A test report (meet_report.go) ends its note with "## Tasks":
// one "- [ ] …" line per piece of work, each ending in "(issue N)" or "(issues N, M)". A hand-off ticks them as the
// work gets done: meeting_job_update's tasks ([{n, done}], n counts the section's tasks from 1), a task whose every
// issue an update says is fixed or skipped, and the user's Mark done (all of them). Only the box's one character
// changes ("[ ]" ↔ "[x]"); the rest of the note is the user's, and a note changed meanwhile is read again first.
//
// How the section reads: it starts at the first "## Tasks" heading and ends at the next "#" or "##" heading. A task
// is a line with no indent: -, * or +, a space, then [ ], [x] or [X] and a space or the line's end. Lines inside a
// fenced code block (``` or ~~~) are never tasks; indented ones (a task's sub-steps) aren't counted.

var (
	tasksHeadRe  = regexp.MustCompile(`(?i)^##\s+tasks\b`)
	tasksEndRe   = regexp.MustCompile(`^#{1,2}(\s|$)`)
	taskLineRe   = regexp.MustCompile(`^[-*+] \[([ xX])\](\s|$)`)
	taskIssuesRe = regexp.MustCompile(`(?i)\(\s*issues?\s+([#0-9][#0-9,;&\sand]*)\)\s*[.;]?\s*$`)
	taskNumRe    = regexp.MustCompile(`[0-9]+`)
)

// noteTask is one task of the section: its number, the line it is on, the byte of its box's mark in that line, whether
// it is ticked and the issues it names.
type noteTask struct {
	N      int
	Line   int
	Mark   int
	Done   bool
	Issues []int
}

// noteTasks are the tasks of the note's "## Tasks" section (none: no section, or no tasks in it).
func noteTasks(content string) []noteTask {
	var out []noteTask
	in, fence := false, ""
	for i, l := range strings.Split(content, "\n") {
		l = strings.TrimSuffix(l, "\r")
		t := strings.TrimSpace(l)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		if !in {
			if tasksHeadRe.MatchString(l) {
				in = true
			}
			continue
		}
		if tasksEndRe.MatchString(l) {
			break
		}
		m := taskLineRe.FindStringSubmatchIndex(l)
		if m == nil {
			continue
		}
		task := noteTask{N: len(out) + 1, Line: i, Mark: m[2], Done: l[m[2]] != ' '}
		if im := taskIssuesRe.FindStringSubmatch(l); im != nil {
			for _, s := range taskNumRe.FindAllString(im[1], -1) {
				if n, err := strconv.Atoi(s); err == nil && n > 0 && !slices.Contains(task.Issues, n) {
					task.Issues = append(task.Issues, n)
				}
			}
		}
		out = append(out, task)
	}
	return out
}

// tasksSet ticks (true) or unticks (false) the tasks numbered in want; the numbers it changed, in order. A task
// already as wanted, or a number with no task, is left alone.
func tasksSet(content string, want map[int]bool) (string, []int) {
	if len(want) == 0 {
		return content, nil
	}
	lines := strings.Split(content, "\n")
	var changed []int
	for _, t := range noteTasks(content) {
		done, ok := want[t.N]
		if !ok || done == t.Done {
			continue
		}
		mark := byte(' ')
		if done {
			mark = 'x'
		}
		b := []byte(lines[t.Line])
		b[t.Mark] = mark
		lines[t.Line] = string(b)
		changed = append(changed, t.N)
	}
	if changed == nil {
		return content, nil
	}
	return strings.Join(lines, "\n"), changed
}

// tasksDoneBy are the tasks to tick for an update's issues: each unticked task that names one of them and whose every
// issue is fixed or skipped in all (the job's issues after the update).
func tasksDoneBy(tasks []noteTask, update, all []jobIssue) map[int]bool {
	state := map[int]string{}
	for _, is := range all {
		state[is.N] = is.State
	}
	out := map[int]bool{}
	for _, t := range tasks {
		if t.Done || len(t.Issues) == 0 || !slices.ContainsFunc(update, func(is jobIssue) bool { return slices.Contains(t.Issues, is.N) }) {
			continue
		}
		if !slices.ContainsFunc(t.Issues, func(n int) bool { return state[n] != "fixed" && state[n] != "skipped" }) {
			out[t.N] = true
		}
	}
	return out
}

var errNoTasks = errors.New("the meeting's note has no Tasks section")

// jobTasks changes the Tasks checklist of the meeting in dir: pick says what to set from the tasks as they are now
// (nil: every task ticked). It returns the tasks it changed. Through the vault when the note is in it (a note
// changed between the read and the write is read again), else the file itself.
func (v *voiceState) jobTasks(dir string, pick func([]noteTask) map[int]bool) ([]int, error) {
	p := recNotesPath(dir)
	if p == "" {
		return nil, errNoTasks
	}
	apply := func(content string) (string, []int, error) {
		tasks := noteTasks(content)
		if len(tasks) == 0 {
			return content, nil, errNoTasks
		}
		var want map[int]bool
		if pick == nil {
			want = map[int]bool{}
			for _, t := range tasks {
				want[t.N] = true
			}
		} else {
			want = pick(tasks)
		}
		out, changed := tasksSet(content, want)
		return out, changed, nil
	}
	if vt, rel := v.recInVault(p); vt != nil {
		for try := 0; try < 3; try++ {
			n, err := vt.Read(rel)
			if err != nil {
				return nil, err
			}
			out, changed, err := apply(n.Content)
			if err != nil || changed == nil {
				return nil, err
			}
			if _, err := vt.Write(rel, out, n.Hash); errors.Is(err, vault.ErrConflict) {
				continue
			} else if err != nil {
				return nil, err
			}
			return changed, nil
		}
		return nil, vault.ErrConflict
	}
	for try := 0; try < 3; try++ {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out, changed, err := apply(string(b))
		if err != nil || changed == nil {
			return nil, err
		}
		if now, err := os.ReadFile(p); err != nil || string(now) != string(b) {
			continue // changed meanwhile: read it again
		}
		if err := writeFileAtomic(p, []byte(out)); err != nil {
			return nil, err
		}
		return changed, nil
	}
	return nil, vault.ErrConflict
}
