// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A test session's report (PROTOCOL 66.4). A meeting of kind "test" (a test session, live or imported) gets a test
// report instead of meeting notes, by the same runner and rules as the notes (voice_notes.go): Claude gets the
// transcript with times, the issues marked while testing (issues.json, meet_test_session.go) with their screenshots'
// full paths, the other screenshots on contact sheets, and reportAsk. It answers Markdown (summary, user stories,
// issues, tasks) ending in a fenced JSON block, which Orbit takes out of the note and saves as report.json in the
// meeting's folder; when that block is missing or isn't valid, report.json is made from issues.json alone (no
// stories). The note becomes the Meetings database's row as notes do, with the property kind: test.
//
// Claude also finds the problems nobody marked, said in any words; each comes with its time ("at"). Those are added
// to issues.json (source "report", the said words the transcript's there) with the flow screenshots of that moment
// (reportShotsNear), merged with the marked ones: one within testCueJoin of a marked issue is that issue.

const (
	reportFile = "report.json"
	// the flow screenshots kept for an issue the report found: from this long before it was said to this long after
	reportShotsBefore = 25
	reportShotsAfter  = 10
)

// reportPrompt is appended to Claude Code's system prompt for a test report (notesPrompt's counterpart).
const reportPrompt = `You write the report of a test session from its transcript: someone used an app and said what ` +
	`was wrong with it. Reply with the report in plain Markdown and nothing else: no preamble, no closing remarks. ` +
	`Don't create files, documents or artifacts: your reply is saved as the report.` + "\n"

// reportAskHead and reportAskTail go around the sentence about the screenshots (the notes' own, notesAsk*).
const reportAskHead = `Write the report of a test session from its transcript below: someone tested an app and ` +
	`talked about what they saw. The transcript was written down by a speech model as they spoke, so it may contain ` +
	`mishearings; each line starts with its time since the recording began. Issues they marked (by saying so, or by ` +
	`pressing a key) are listed after the transcript with the screenshots taken at that moment: look at every one of ` +
	`those with your Read tool, each issue's sheet first. ` + sheetHow + ` Where the frames show motion, an animation ` +
	`or a transition going wrong (a flicker, a jump, something appearing late, in the wrong place or not at all), ` +
	`describe it from the sheet frame by frame in the issue, by the frames' numbers. `

const reportAskTail = `Use only what was said or shown: never invent features, numbers or decisions; where something ` +
	`is unclear, say so. Line 1 is "# " and a short title for the session. Then a short summary paragraph of two or ` +
	`three sentences. Then "## User stories": each as "As a … I want … so that …" with its acceptance criteria as a ` +
	`list. Then "## Issues": one "### " heading per issue with its number and a title, then what was said and when, ` +
	`the screenshots that show it by file name, likely steps to reproduce, expected and actual behaviour, a severity ` +
	`(blocker, major, minor or polish) and the user story it belongs to. Also find the problems that were said but ` +
	`not marked, in any words: not only "issue" or "bug", but anything that didn't do what they wanted, looked off, ` +
	`confused them, or that they asked "why" about; number them after the marked ones, and never list a marked issue ` +
	`twice. Then "## Tasks": a checklist ("- [ ] …") of the work to do, each task on one line ending in the ` +
	`issues it settles, as "(issue 3)" or "(issues 3, 5)". Last, a ` +
	"fenced ```json block with exactly this shape: " + `{"stories":[{"id":"S1","title":"","story":"","acceptance":[""]}],` +
	`"issues":[{"n":1,"at":65,"title":"","severity":"minor","story":"S1","expected":"","actual":"","steps":[""],"shots":["issue-01-1-00-01-05.jpg"]}]}` +
	` (at: the seconds into the recording when it was said, from its line's time; shots are file names). Nothing ` +
	`after it.`

// reportAsk is the instruction before the transcript of a test session (as notesAsk for meetings).
func reportAsk(shots, sheets, unseen bool) string {
	switch {
	case !shots:
		return reportAskHead + reportAskTail
	case unseen:
		return reportAskHead + notesAskNone + reportAskTail
	case sheets:
		return reportAskHead + notesAskSheets + reportAskTail
	}
	return reportAskHead + notesAskList + reportAskTail
}

// importAsk follows the instruction for an imported recording: one source, so nobody is "Me".
const importAsk = `This recording was imported from a file: everyone in it is labelled "Them", whoever spoke.`

// reportIssues is the list of issues after the transcript: number, time, what was said, the window in front, and each
// screenshot's full path as Claude sees it (path: a name in the folder, "shots/issue-01-1-00-01-05.jpg", to that).
// unseen: Claude took too long with the pictures, the issues go without them.
func reportIssues(d recDone, path func(string) string, unseen bool) string {
	list := issuesRead(d.dir)
	if len(list) == 0 {
		return "\nNo issues were marked while testing.\n"
	}
	var b strings.Builder
	b.WriteString("\nIssues marked while testing (number, time, how it was marked: voice, hotkey or report (found by an earlier report), what was said, the window in front")
	if !unseen {
		b.WriteString(", then each screenshot's file name and full path")
	}
	b.WriteString("):\n\n")
	for _, is := range list {
		fmt.Fprintf(&b, "Issue %d at %s (%s): %q", is.N, clockOf(is.At), is.Source, is.Said)
		if is.Window != "" {
			fmt.Fprintf(&b, " in %q", is.Window)
		}
		b.WriteString("\n")
		if unseen {
			continue
		}
		names := slices.Clone(is.Shots)
		slices.SortStableFunc(names, func(a, b string) int { return shotRank(a) - shotRank(b) })
		for _, s := range names {
			what := ""
			if r := shotRank(s); r < 2 {
				what = map[int]string{0: "sheet: ", 1: "moment: "}[r]
			}
			fmt.Fprintf(&b, "  %s%s %s\n", what, s, path(recShotsDir+"/"+s))
		}
	}
	return b.String()
}

// clockOf is seconds as "mm:ss" (or "h:mm:ss").
func clockOf(s int) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// report is report.json.
type report struct {
	Stories []reportStory `json:"stories"`
	Issues  []reportIssue `json:"issues"`
	// FromIssues: Claude's JSON was missing or not valid, so this was made from issues.json alone
	FromIssues bool `json:"fromIssues,omitempty"`
}

type reportStory struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Story      string   `json:"story"`
	Acceptance []string `json:"acceptance"`
}

type reportIssue struct {
	N        int      `json:"n"`
	At       *int     `json:"at,omitempty"` // seconds into the recording (Claude's; nil: not given)
	Title    string   `json:"title"`
	Severity string   `json:"severity"`
	Story    string   `json:"story"`
	Expected string   `json:"expected"`
	Actual   string   `json:"actual"`
	Steps    []string `json:"steps"`
	Shots    []string `json:"shots"`
}

// reportJSONRe is the last fenced json block of a reply, and what follows it.
var reportJSONRe = regexp.MustCompile("(?s)```(?:json|JSON)?[ \t]*\r?\n(\\{.*?\\})[ \t]*\r?\n?```\\s*$")

// reportSplit takes the JSON block off the end of Claude's report: the Markdown without it, and the report when the
// block is there and valid (ok).
func reportSplit(reply string) (string, report, bool) {
	text := strings.TrimRight(reply, " \t\r\n")
	m := reportJSONRe.FindStringSubmatchIndex(text)
	if m == nil {
		return reply, report{}, false
	}
	var rep report
	body := strings.TrimRight(text[:m[0]], " \t\r\n")
	if err := json.Unmarshal([]byte(text[m[2]:m[3]]), &rep); err != nil || len(rep.Issues) == 0 && len(rep.Stories) == 0 {
		return body, report{}, false
	}
	rep.FromIssues = false
	return body, rep, true
}

// reportFromIssues is report.json made from issues.json alone: one issue each, no stories.
func reportFromIssues(list []testIssue) report {
	rep := report{Stories: []reportStory{}, Issues: []reportIssue{}, FromIssues: true}
	for _, is := range list {
		rep.Issues = append(rep.Issues, reportIssue{N: is.N, Title: cutText(plainText(is.Said), 80), Severity: "",
			Actual: is.Said, Steps: []string{}, Shots: append([]string{}, is.Shots...)})
	}
	return rep
}

// reportSave writes report.json for the test session d from Claude's reply (or from issues.json) and returns the
// reply without its JSON block, for the note.
func reportSave(d recDone, reply string) string {
	body, rep, ok := reportSplit(reply)
	if ok {
		reportMerge(d, &rep)
	} else {
		rep = reportFromIssues(issuesRead(d.dir))
		logf("voice: the test report had no valid JSON: report.json is made from the issues marked")
	}
	if rep.Stories == nil {
		rep.Stories = []reportStory{}
	}
	if rep.Issues == nil {
		rep.Issues = []reportIssue{}
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if err := writeFileAtomic(filepath.Join(d.dir, reportFile), b); err != nil {
		logf("voice: couldn't save report.json: %v", recErr(err))
	}
	return body
}

// reportMerge merges the issues Claude found that nobody marked into issues.json, without twins: an issue numbered as a
// marked one is that one; one said within testCueJoin of a marked issue is that issue too (dropped when Claude listed
// it as well); the rest get the next free numbers, and those with a time are added to issues.json with what was said
// then and the screenshots of that moment.
func reportMerge(d recDone, rep *report) {
	marked := issuesRead(d.dir)
	used := map[int]bool{}
	next := 1
	for _, m := range marked {
		used[m.N] = true
		next = max(next, m.N+1)
	}
	listed := map[int]bool{}
	for _, is := range rep.Issues {
		if used[is.N] {
			listed[is.N] = true
		}
	}
	join := int(testCueJoin / time.Second)
	near := func(at int) (int, bool) {
		for _, m := range marked {
			if m.At-join <= at && at <= m.At+join {
				return m.N, true
			}
		}
		return 0, false
	}
	var added []testIssue
	var keep []reportIssue
	taken := map[int]bool{}
	for _, is := range rep.Issues {
		if used[is.N] && !taken[is.N] {
			taken[is.N] = true
			keep = append(keep, is)
			continue
		}
		if is.At != nil {
			if n, ok := near(max(0, *is.At)); ok {
				if listed[n] || taken[n] {
					continue // the marked issue again
				}
				is.N, taken[n] = n, true
				keep = append(keep, is)
				continue
			}
		}
		if is.N <= 0 || taken[is.N] || used[is.N] {
			is.N = next
		}
		next = max(next, is.N+1)
		taken[is.N] = true
		if is.At != nil && len(marked)+len(added) < testIssuesMost {
			at := max(0, *is.At)
			shots := reportShotsNear(d, at)
			if len(is.Shots) == 0 {
				is.Shots = slices.Clone(shots)
			}
			added = append(added, testIssue{N: is.N, At: at, Said: reportSaidAt(d, at), Shots: shots, Source: "report"})
			marked = append(marked, added[len(added)-1])
		}
		keep = append(keep, is)
	}
	slices.SortStableFunc(keep, func(a, b reportIssue) int { return a.N - b.N })
	rep.Issues = keep
	if len(added) > 0 {
		list := issuesRead(d.dir)
		list = append(list, added...)
		slices.SortStableFunc(list, func(a, b testIssue) int { return a.N - b.N })
		issuesWrite(d.dir, list)
		logf("voice: the test report found %d issues nobody marked", len(added))
	}
}

// reportSaidAt is the transcript's line said at (seconds into the recording) and the one before it.
func reportSaidAt(d recDone, at int) string {
	i := -1
	for j, l := range d.lines {
		if d.secs(l.From) <= at+1 {
			i = j
		}
	}
	if i < 0 {
		return ""
	}
	said := strings.TrimSpace(d.lines[i].Text)
	if i > 0 && strings.TrimSpace(d.lines[i-1].Text) != "" {
		said = strings.TrimSpace(d.lines[i-1].Text) + " " + said
	}
	return said
}

// reportShotsMost is how many flow screenshots an issue found by the report gets.
const reportShotsMost = 6

// reportShotsNear are the screenshots of the moment at (seconds into the recording), for an issue nobody marked: the
// flow screenshots from reportShotsBefore before it to reportShotsAfter after it, at most reportShotsMost spread
// evenly; when there are none, the nearest flow screenshot (else the nearest of any). Names in shots/.
func reportShotsNear(d recDone, at int) []string {
	type shot struct {
		name string
		at   int
	}
	var flow, all []shot
	for _, s := range d.shots {
		name := strings.TrimPrefix(s.name, recShotsDir+"/")
		if strings.Contains(name, "/") {
			continue
		}
		sh := shot{name, d.secs(s.at)}
		all = append(all, sh)
		if !strings.HasPrefix(name, "issue-") {
			flow = append(flow, sh)
		}
	}
	var in []string
	for _, s := range flow {
		if at-reportShotsBefore <= s.at && s.at <= at+reportShotsAfter {
			in = append(in, s.name)
		}
	}
	if len(in) > 0 {
		return spread(in, reportShotsMost)
	}
	if len(flow) == 0 {
		flow = all
	}
	best, dist := "", -1
	for _, s := range flow {
		dd := s.at - at
		if dd < 0 {
			dd = -dd
		}
		if dist < 0 || dd < dist {
			best, dist = s.name, dd
		}
	}
	if best == "" {
		return []string{}
	}
	return []string{best}
}

// writeFileAtomic writes b to p through a hidden file put in place.
func writeFileAtomic(p string, b []byte) error {
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".new")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return os.WriteFile(p, b, 0o600)
	}
	return nil
}
