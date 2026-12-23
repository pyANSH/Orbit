// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/meetroutine"
	"orbit/internal/platform"
	"orbit/internal/vault"
	"orbit/internal/voice"
)

// Notes after a recorded meeting (PROTOCOL 49.9). When a recorded meeting ends with at least notesMinSpeech of
// speech and asking Claude is on, Claude Code (the same rules as for questions: Windows, read-only tools, the text on
// stdin, nothing that skips asking) gets the owner's own instructions, a fixed instruction, the whole transcript with
// times and the screenshots it may look at (on contact sheets, voice_notes_sheets.go), and answers with the notes in Markdown. Orbit writes them
// (Claude writes nothing) beside the meeting's folder, renamed "<date> — <title>", as a row of the Meetings database
// (voice_rows.go), with only the meeting's own screenshots shown in them and links to the transcript, the audio and
// the screenshots, and the island says so with a button that opens them. When the meeting's folder can't be given to
// Claude Code where it runs (a drive WSL doesn't mount), Claude reads a copy in Orbit's data folder instead
// (voice_notes_copy.go). Notes that failed can be written later: Write notes on the card, or in Settings
// (voice_notes_again.go).

const (
	notesCardID    = "voice-notes"
	notesCardOn    = time.Minute
	notesMinSpeech = time.Minute
)

// recOpenPath opens a file with its app (notes saved outside the vault; a variable for tests).
var recOpenPath = platform.OpenPath

// notesPrompt is appended to Claude Code's system prompt for the notes (instead of claudecode.Prompt, which is for
// short spoken answers).
const notesPrompt = `You write the notes of a meeting from its transcript, for the user's own notes. ` +
	`Reply with the notes in plain Markdown and nothing else: no preamble, no closing remarks. ` +
	`Don't create files, documents or artifacts: your reply is saved as the note.` + "\n" + claudecode.AllAgesKeep

// notesAskHead, a sentence about the screenshots (when there are some) and notesAskTail are the instruction that goes
// before the transcript (notesAsk).
const notesAskHead = `Write the notes of a meeting I was in, from its transcript below. The transcript was written down by a ` +
	`speech model on my PC as people spoke, so it may contain mishearings: "Me" is me, "Them" is everyone else, and ` +
	`each line starts with its time since the recording began. `

const notesAskTail = `Use only what was said or shown: never invent names, numbers, dates or ` +
	`decisions, and where a word is unclear, say so. Line 1 is "# " and a short title for the meeting. Line 2 is ` +
	`"With: " and the people or companies in the meeting other than me, separated by commas, only names that were ` +
	`said or shown ("With: unknown" when there are none). Then a short summary paragraph of two or three sentences. ` +
	`Then "## Discussion": what was discussed, topic by topic in the order it came up, each topic a "### " heading ` +
	`and a few sentences or points. Then the sections "## Decisions", "## Action items" (who, what, and when if it ` +
	`was said) and "## Open questions"; write "None." in a section with nothing in it.`

// notesAskSheets: the screenshots are on contact sheets (voice_notes_sheets.go), and listed one by one after them.
const notesAskSheets = `Screenshots of the meeting window taken during it come after the transcript, on contact ` +
	`sheets: each sheet is one picture of up to 10 screenshots, each labelled with its time and file name. Before you ` +
	`write, look at every sheet with your Read tool, so the notes can say what was on the screen. Read a single ` +
	`screenshot full size, from its full path in the list after the sheets, only when you need its detail, for ` +
	`example small text on a slide. `

// notesAskList: no sheets could be made, the screenshots are listed one by one.
const notesAskList = `Screenshots of the meeting window taken during it are listed after the transcript with their ` +
	`times, file names and full paths: before you write, look at them with your Read tool (all of them when there ` +
	`are up to 20, else the ones from when something was being shown), so the notes can say what was on the screen. `

// notesAskNone: Claude took too long with the screenshots, these notes are from the transcript alone.
const notesAskNone = `Screenshots were taken during it, but they aren't given to you this time: write the notes from ` +
	`the transcript alone, with no pictures. `

// notesAsk is the instruction that goes before the transcript, for a meeting with screenshots given as sheets, as a
// list, not given (unseen), or without any.
func notesAsk(shots, sheets, unseen bool) string {
	switch {
	case !shots:
		return notesAskHead + notesAskTail
	case unseen:
		return notesAskHead + notesAskNone + notesAskTail
	case sheets:
		return notesAskHead + notesAskSheets + notesAskTail
	}
	return notesAskHead + notesAskList + notesAskTail
}

// notesShotsAsk follows the list of screenshots: each picture goes beside the words it explains, so the notes read
// with the slide in view, never several in one block (Claude, left to it, puts them all after the summary). It is the
// screenshot's own file name, never a sheet's: the notes link the meeting's own files.
const notesShotsAsk = `Where a screenshot shows what the notes are talking about at that point (a slide, a shared ` +
	`document, a diagram, a screen being shown), put it in "## Discussion" right after the sentence or point it ` +
	`explains, on a line of its own as ![what it shows](0007.jpg): the screenshot's own file name (as on its label, ` +
	`never a sheet's name), and a few words, from what you saw in it, that say what is on it. Each picture goes with ` +
	`its own topic, so a reader sees it next to the words about it: never two pictures in a row, never in the ` +
	`summary, never the same one twice, never one that only shows faces. Only the ones that add something.`

// hasIssues: a test session marked issues (issues.json), or someone said one (an imported recording has no marks).
func (d *recDone) hasIssues() bool {
	if len(issuesRead(d.dir)) > 0 {
		return true
	}
	return slices.ContainsFunc(d.lines, func(l voice.Line) bool { _, ok := meetroutine.Cue(l.Text); return ok })
}

// recNotes writes the notes of a finished recording, or says on the island why there are none.
func (v *voiceState) recNotes(d recDone) {
	why := ""
	switch {
	case d.spoken() < notesMinSpeech && !(d.kind == meetKindTest && d.hasIssues()): // a short test with issues still gets its report
		why = "Recording and transcript saved; no notes: under a minute of speech"
	case !v.claudeOn():
		why = "Recording and transcript saved. " + v.claudeOffWhy("Turn on “Ask Claude” for notes")
	}
	if why != "" {
		if d.phone != "" { // from a phone: quiet here, the phone is told (meet_phone.go)
			v.s.phoneMeetEnd(d.dir, pmDone, why, recFile{}, "")
			return
		}
		v.notesCard(d.file(recTranscript), "Meeting saved", why)
		return
	}
	v.notesRun(d)
}

// notesRun writes the notes of the recording d (when it ended, or Write notes): Claude's notes placed as a row of
// the Meetings database, or the card says why there are none, with Write notes to try again. One run per meeting at
// a time.
func (v *voiceState) notesRun(d recDone) {
	runs := &v.meet.runs
	if !runs.begin(d.dir) {
		return // being written already
	}
	if d.phone != "" {
		v.s.phoneMeetEnd(d.dir, pmWriting, "", recFile{}, "")
	}
	t0 := time.Now()
	v.meet.catch.claude.take() // at most notesAtOnce at once, in order (voice_catch_side.go)
	out, err := v.notesWrite(d)
	v.meet.catch.claude.give()
	var n notesParts
	var f recFile
	if err == nil {
		d.shotsAt, d.shotsUnseen = out.at, out.unseen
		text := out.text
		if d.kind == meetKindTest { // the report's JSON goes to report.json (meet_report.go)
			text = reportSave(d, text)
		}
		n = notesSplit(text)
		f, err = v.recPlaceNotes(&d, n)
	}
	if err != nil {
		why := recErr(err).Error()
		runs.end(d.dir, why)
		logf("voice: the meeting's notes: %v", recErr(err))
		if d.phone != "" {
			v.s.phoneMeetEnd(d.dir, pmFailed, "The notes failed: "+why, recFile{}, "")
			return
		}
		v.notesFailCard(d, why)
		return
	}
	runs.end(d.dir, "")
	logf("voice: the meeting's notes written in %s", time.Since(t0).Round(time.Second))
	if d.phone == "" {
		v.notesCard(f, "Meeting notes saved", nonEmpty(n.title, d.title()))
	}
	v.s.routinesAfterNotes(d, f) // hand it to the routines it matches (meet_routines.go)
	if d.phone != "" {
		v.s.phoneMeetEnd(d.dir, pmDone, "", f, nonEmpty(n.title, d.title()))
	}
}

// notesOut are Claude's notes, where the screenshots it was given are (the meeting's folder, or its copy, as Orbit
// and as Claude Code see it), and whether they were written from the transcript alone.
type notesOut struct {
	text   string
	at     []string
	unseen bool
}

// notesWrite asks Claude Code for the notes, in a conversation of their own: the screenshots on contact sheets, within
// a limit that grows with the meeting (voice_notes_sheets.go). When that takes too long, it asks once more with the
// transcript alone, within the same limit.
func (v *voiceState) notesWrite(d recDone) (notesOut, error) {
	if out, ok := v.workNotes(d); ok { // on another device (work_claude.go)
		return out, nil
	}
	o, err := v.claudeOptionsFor(v.s.cfg.Get().Voice.MeetModel()) // meetings' own model (PROTOCOL 49.20)
	if err != nil {
		return notesOut{}, err
	}
	o.Prompt = filepath.Join(claudeDir(), "notes-prompt.txt")
	o.NoWeb = true // the transcript holds other people's words: no web, so they can't have Claude send files out
	prompt := notesPrompt
	if d.kind == meetKindTest { // a test session's report (meet_report.go)
		o.Prompt, prompt = filepath.Join(claudeDir(), "report-prompt.txt"), reportPrompt
	}
	if err := promptWrite(o.Prompt, prompt); err != nil { // other notes may be written at the same time
		return notesOut{}, err
	}
	at, copied := d.dir, false // where Claude reads the screenshots
	if !inDirs(d.dir, append([]string{o.Dir}, o.AddDirs...)) {
		with := o
		with.AddDirs = append(slices.Clone(o.AddDirs), d.dir) // the screenshots
		if _, err := claudecode.Args(with); err != nil {
			// The folder can't be given to Claude Code where it runs (a drive WSL doesn't mount): a copy it can
			// reach, in Orbit's data folder, gone when the notes are done.
			cp, drop, cerr := notesCopy(d)
			if cerr != nil {
				logf("voice: couldn't copy the meeting for its notes: %v", recErr(cerr))
				return notesOut{}, errors.New("couldn't start Claude Code: " + err.Error())
			}
			defer drop()
			with.AddDirs[len(with.AddDirs)-1] = cp
			if _, cerr := claudecode.Args(with); cerr != nil {
				return notesOut{}, errors.New("couldn't start Claude Code: " + err.Error())
			}
			logf("voice: the meeting's folder isn't reachable from where Claude Code runs: its notes are written from a copy in Orbithread's data folder")
			at, copied = cp, true
		}
		o = with
	}
	seen := []string{at}
	if p, err := o.Path(at); err == nil && p != at {
		seen = append(seen, p)
	}
	var sh notesSheets
	if len(d.shots) > 0 {
		sh = v.notesSheetsFor(&d, &o, at, copied)
		defer sh.done()
	}
	limit := notesLimit(d.length(), len(sh.list))
	o.RunMax = limit
	if len(d.shots) > 0 {
		logf("voice: the meeting's notes: %d sheets from %d screenshots (%d alike left out), up to %d min",
			len(sh.list), len(d.shots), sh.alike, int(limit/time.Minute))
	} else {
		logf("voice: the meeting's notes: no screenshots, up to %d min", int(limit/time.Minute))
	}
	text, err := notesAskClaude(o, v.notesQuestion(d, o, at, sh, false), limit)
	if err != nil && len(d.shots) > 0 && notesSlow(err) {
		logf("voice: the meeting's notes: Claude took too long with the screenshots; once more from the transcript only, up to %d min",
			int(limit/time.Minute))
		if text, err = notesAskClaude(o, v.notesQuestion(d, o, at, sh, true), limit); err == nil {
			logf("voice: the meeting's notes are from the transcript only: the screenshots weren't looked at")
			return notesOut{text, seen, true}, nil
		}
	}
	if err != nil {
		return notesOut{}, err
	}
	return notesOut{text, seen, false}, nil
}

// notesSheetsFor makes d's contact sheets where Claude Code started with o can read them: in the copy at (copied),
// else in a folder of their own in Orbit's data folder, added to o. None when that can't be: the screenshots are
// listed one by one then. Its drop deletes them.
func (v *voiceState) notesSheetsFor(d *recDone, o *claudecode.Options, at string, copied bool) notesSheets {
	dir := filepath.Join(at, notesSheetsDir)
	var drop func()
	if !copied {
		tmp, del, err := notesTemp()
		if err != nil {
			logf("voice: the meeting's notes: no contact sheets: %v", recErr(err))
			return notesSheets{}
		}
		if !inDirs(tmp, append([]string{o.Dir}, o.AddDirs...)) {
			with := *o
			with.AddDirs = append(slices.Clone(o.AddDirs), tmp)
			if _, err := claudecode.Args(with); err != nil {
				del()
				logf("voice: the meeting's notes: no contact sheets: Orbithread's data folder isn't reachable from where Claude Code runs")
				return notesSheets{}
			}
			*o = with
		}
		dir, drop = filepath.Join(tmp, notesSheetsDir), del
	} else {
		drop = func() { os.RemoveAll(dir) } // the copy goes too, after
	}
	sh, err := notesMakeSheets(d, at, dir)
	if err != nil {
		logf("voice: the meeting's notes: no contact sheets: %v", recErr(err))
		drop()
		return notesSheets{}
	}
	sh.del = drop
	return sh
}

// notesSlow reports whether err is Claude taking longer than its limit.
func notesSlow(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "took too long")
}

// notesAskClaude asks Claude Code started with o the question q, in a conversation of its own, within limit, and
// returns its notes.
func notesAskClaude(o claudecode.Options, q string, limit time.Duration) (string, error) {
	conv, err := claudeStart(o)
	if err != nil {
		return "", errors.New("couldn't start Claude Code: " + err.Error())
	}
	defer conv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), limit+notesSlack) // the net: claudecode stops at limit
	defer cancel()
	var text strings.Builder
	res, err := claudeCount{conv, useNotes}.Ask(ctx, q, func(l claudecode.Line) {
		switch l.Kind {
		case claudecode.Message: // what came before a tool was a preamble
			text.Reset()
		case claudecode.Text:
			text.WriteString(l.Text)
		}
	})
	switch {
	case err != nil:
		return "", err
	case res.IsError:
		return "", errors.New("Claude: " + nonEmpty(strings.TrimSpace(res.Text), "something went wrong"))
	}
	out := strings.TrimSpace(nonEmpty(res.Text, text.String()))
	if out == "" {
		return "", errors.New("Claude had no notes")
	}
	return out, nil
}

// notesQuestion is what goes to Claude on stdin: the owner's instructions, the instruction, the transcript and the
// screenshots: their contact sheets, then each with its full path as Claude Code started with o sees it (in the folder
// at); with more than notesListAll only the ones on the sheets. unseen: the transcript alone, no pictures.
func (v *voiceState) notesQuestion(d recDone, o claudecode.Options, at string, sh notesSheets, unseen bool) string {
	var b strings.Builder
	if in := strings.TrimSpace(v.s.cfg.Get().Voice.Meeting.Instructions); in != "" {
		b.WriteString(meetMine + "\n" + in + "\n\n")
	}
	b.WriteString(meetCtxNotes(d.dir)) // what the owner gave for it (meet_context.go)
	shots, sheets := len(d.shots) > 0, len(sh.list) > 0
	claudePath := func(p string) string {
		if lp, err := o.Path(p); err == nil {
			return lp
		}
		return p
	}
	ask, what := notesAsk(shots, sheets, unseen), "The meeting: "
	if d.kind == meetKindTest {
		ask, what = reportAsk(shots, sheets, unseen), "The test session: "
	}
	switch {
	case d.phone != "":
		ask += " " + phoneAsk
	case d.imported:
		ask += " " + importAsk
	}
	b.WriteString(ask + "\n\n" + what + d.title() + ".\n\nTranscript:\n\n" + d.transcript())
	if d.kind == meetKindTest {
		b.WriteString(reportIssues(d, func(p string) string { return claudePath(filepath.Join(at, filepath.FromSlash(p))) }, unseen))
	}
	if !shots || unseen {
		return b.String()
	}
	list := d.shots
	if sheets {
		b.WriteString("\nContact sheets (each one picture of up to 10 screenshots, labelled with their times and file names):\n\n")
		for i, s := range sh.list {
			fmt.Fprintf(&b, "Sheet %d of %d, %s to %s: %s\n", i+1, len(sh.list), d.stamp(s.from), d.stamp(s.to), claudePath(s.file))
		}
		if len(d.shots) > notesListAll {
			list = sh.kept
		}
	}
	if len(list) < len(d.shots) {
		b.WriteString("\nThe screenshots on the sheets, to read one full size (time, file name, full path):\n\n")
	} else {
		b.WriteString("\nScreenshots (time, file name, full path):\n\n")
	}
	for _, s := range list {
		fmt.Fprintf(&b, "[%s] %s %s\n", d.stamp(s.at), path.Base(s.name), claudePath(filepath.Join(at, filepath.FromSlash(s.name))))
	}
	b.WriteString("\n" + notesShotsAsk + "\n")
	return b.String()
}

// notesFile is the meeting's notes: the properties of a row of the Meetings database, Claude's notes with only the
// meeting's own screenshots in them, then links to what was recorded. shotsAt are the folder the screenshots' paths
// given to Claude were in, as Orbit and as Claude Code see it; prefix is the meeting's folder as a link from where the note is
// ("2026-12-09%20—%20Pricing%20review/"; "" for notes.md in it).
func notesFile(d recDone, n notesParts, shotsAt []string, prefix string) string {
	props := map[string]any{"meeting": d.at.Format("2006-01-02T15:04"), "tags": []any{"meeting", "meeting-notes"},
		"date": d.begin().Format("2006-01-02T15:04")}
	if d.kind == meetKindTest { // PROTOCOL 66
		props["kind"] = meetKindTest
	}
	if d.imported {
		props["imported"] = true
	}
	if len(n.with) > 0 {
		props["with"] = n.with
	}
	if n.summary != "" {
		props["summary"] = n.summary
	}
	var b strings.Builder
	b.WriteString(vault.SetProps("", props))
	if n.title == "" {
		b.WriteString("\n# " + d.title() + "\n")
	}
	b.WriteString("\n" + notesImages(n.body, d.shots, shotsAt, prefix) + "\n\n## Recording\n\n- [Transcript](" + prefix + recTranscript + ")\n")
	for _, f := range []struct{ name, label string }{{recMeFile, "My microphone"}, {recThemFile, "The PC's sound"}} {
		if _, err := os.Stat(filepath.Join(d.dir, f.name)); err == nil {
			b.WriteString("- [" + f.label + "](" + prefix + f.name + ")\n")
		}
	}
	for _, f := range []struct{ name, label string }{{issuesFile, "The issues marked while testing"}, {reportFile, "The report as data"}} {
		if _, err := os.Stat(filepath.Join(d.dir, f.name)); err == nil {
			b.WriteString("- [" + f.label + "](" + prefix + f.name + ")\n")
		}
	}
	if len(d.shots) > 0 {
		fmt.Fprintf(&b, "- Screenshots (%d, in %s/):", len(d.shots), recShotsDir)
		for _, s := range d.shots {
			b.WriteString(" [" + d.stamp(s.at) + "](" + prefix + linkPath(strings.Split(s.name, "/")...) + ")")
		}
		b.WriteString("\n")
		if d.shotsUnseen {
			b.WriteString("- The screenshots weren't looked at for these notes: Claude took too long with them.\n")
		}
	} else if d.shotsWhy != "" {
		b.WriteString("- No screenshots: " + d.shotsWhy + "\n")
	}
	if d.why != "" {
		b.WriteString("\nRecording stopped early: " + d.why + "\n")
	}
	return b.String()
}

// notesCard says the meeting is saved, with a button that opens f (its notes, else its transcript): in Orbit Notes
// when it's in the vault, else with its app.
func (v *voiceState) notesCard(f recFile, title, text string) {
	v.s.ShowCard(platform.IslandCard{ID: notesCardID, Kind: "info", Icon: "check", Title: title, Text: text,
		Until: time.Now().Add(notesCardOn), Buttons: []platform.IslandButton{{ID: "open", Label: "Open", Primary: true}}},
		func(b string) {
			if b == "open" && !v.s.opt.Demo {
				v.notesOpen(f)
			}
		})
}

// notesOpen opens f: in Orbit Notes when it's in the vault, else with its app.
func (v *voiceState) notesOpen(f recFile) {
	if f.note != "" {
		v.s.want("note:" + f.note)
		if v.s.opt.OnShow != nil {
			v.s.opt.OnShow()
		}
		return
	}
	if err := recOpenPath(f.disk); err != nil {
		logf("voice: couldn't open the meeting's notes: %v", recErr(err))
	}
}

// inDirs reports whether dir is one of dirs or inside one.
func inDirs(dir string, dirs []string) bool {
	for _, d := range dirs {
		if rel, err := filepath.Rel(d, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
