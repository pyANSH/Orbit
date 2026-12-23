// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const tasksNote = "---\nkind: test\n---\n# Checkout test\n\n- [ ] Not a task: before the section (issue 1)\n\n" +
	"## Issues\n\n### 1 Total\n\n## Tasks\n\n" +
	"- [ ] Fix the total (issue 1)\n" +
	"  - [ ] an indented sub-step isn't counted (issue 9)\n" +
	"* [x] Restyle the button (issues 2, 3)\n" +
	"```\n- [ ] in a code block (issue 4)\n```\n" +
	"+ [ ] Check the coupon (Issues #4 and 5).\n" +
	"- [ ]No space: not a task\n" +
	"-  [ ] two spaces: not a task\n" +
	"- [ ] Write the docs\n" +
	"### Later\n\n- [X] still in the section (issue 6)\n\n" +
	"## Notes\n\n- [ ] after the section (issue 1)\n"

func TestNoteTasks(t *testing.T) {
	tasks := noteTasks(tasksNote)
	type got struct {
		n      int
		done   bool
		issues []int
	}
	var have []got
	for _, x := range tasks {
		have = append(have, got{x.N, x.Done, x.Issues})
	}
	want := []got{{1, false, []int{1}}, {2, true, []int{2, 3}}, {3, false, []int{4, 5}}, {4, false, nil}, {5, true, []int{6}}}
	if len(have) != len(want) {
		t.Fatalf("tasks %+v", have)
	}
	for i := range want {
		if have[i].n != want[i].n || have[i].done != want[i].done || !slices.Equal(have[i].issues, want[i].issues) {
			t.Fatalf("task %d: %+v, want %+v", i+1, have[i], want[i])
		}
	}
	for _, c := range []string{"", "# x\n\n- [ ] a\n", "## Tasks\n\nNothing to do.\n", "## Taskset\n- [ ] a\n"} {
		if l := noteTasks(c); len(l) != 0 {
			t.Errorf("%q: %+v", c, l)
		}
	}
	// CRLF, a heading with more after it
	if l := noteTasks("## Tasks (2)\r\n- [ ] a (issue 2)\r\n- [x] b\r\n"); len(l) != 2 || !slices.Equal(l[0].Issues, []int{2}) || !l[1].Done {
		t.Errorf("CRLF %+v", l)
	}
}

// Only the box's character changes: the rest of each line (as the user edited it) and of the note stays.
func TestTasksSet(t *testing.T) {
	out, changed := tasksSet(tasksNote, map[int]bool{1: true, 2: false, 4: true, 5: true, 9: true})
	if !slices.Equal(changed, []int{1, 2, 4}) {
		t.Fatalf("changed %v", changed)
	}
	want := strings.NewReplacer("- [ ] Fix the total", "- [x] Fix the total", "* [x] Restyle", "* [ ] Restyle",
		"- [ ] Write the docs", "- [x] Write the docs").Replace(tasksNote)
	if out != want {
		t.Fatalf("note:\n%s", out)
	}
	if again, ch := tasksSet(out, map[int]bool{1: true}); again != out || ch != nil {
		t.Fatal("ticked twice")
	}
	if same, ch := tasksSet("# x\n", map[int]bool{1: true}); same != "# x\n" || ch != nil {
		t.Fatal("no section")
	}
	crlf := "## Tasks\r\n- [ ] a\r\n"
	if got, _ := tasksSet(crlf, map[int]bool{1: true}); got != "## Tasks\r\n- [x] a\r\n" {
		t.Fatalf("CRLF %q", got)
	}
}

// A task is ticked by an update when every issue it names is fixed or skipped and the update says something of one.
func TestTasksDoneBy(t *testing.T) {
	tasks := noteTasks(tasksNote)
	all := []jobIssue{{N: 1, State: "fixed"}, {N: 2, State: "skipped"}, {N: 3, State: "fixed"}, {N: 4, State: "fixed"}, {N: 5, State: "needs-human"}}
	got := tasksDoneBy(tasks, []jobIssue{{N: 1, State: "fixed"}, {N: 4, State: "fixed"}}, all)
	if len(got) != 1 || !got[1] { // 2 is ticked already, 3 waits for issue 5, 4 names no issue
		t.Fatalf("got %v", got)
	}
	if got := tasksDoneBy(tasks, []jobIssue{{N: 7, State: "fixed"}}, all); len(got) != 0 {
		t.Fatalf("an update about no task's issue: %v", got)
	}
}

// Through meeting_job_update: tasks named are set, a task whose issues are done is ticked, a user's edit meanwhile
// is kept; Mark done ticks every task. The note outside the vault, then in it.
func TestJobTasks(t *testing.T) {
	for _, inVault := range []bool{false, true} {
		re, dir, id, tok := settleEnv(t)
		note := dir + ".md"
		if inVault { // the meeting's notes in the vault: written through it
			vdir := filepath.Join(re.srv.vaultDir(), recMeetings, filepath.Base(dir))
			os.MkdirAll(filepath.Dir(vdir), 0o700)
			if err := os.Rename(dir, vdir); err != nil {
				t.Fatal(err)
			}
			os.Remove(note)
			dir, note = vdir, vdir+".md"
		}
		body := "---\nkind: test\n---\n# Checkout test\n\n## Tasks\n\n- [ ] Fix the total (issue 1)\n- [ ] Restyle the button (issue 2)\n- [ ] Write it down\n"
		os.WriteFile(note, []byte(body), 0o600)
		if vt, _ := re.v.recInVault(note); (vt != nil) != inVault {
			t.Fatalf("vault %v: the note's vault %v", inVault, vt)
		}
		if _, ok := re.v.jobFind(id); !ok {
			t.Fatalf("vault %v: no job", inVault)
		}
		w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"working","issues":[{"n":1,"state":"fixed"}],"tasks":[{"n":3,"done":true},{"n":7,"done":true}]}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"ticked":[1,3]`) || !strings.Contains(w.Body.String(), "no task 7") {
			t.Fatalf("vault %v: update %d %s", inVault, w.Code, w.Body)
		}
		b, _ := os.ReadFile(note)
		// (in the vault the front matter gets the row's routine properties too: the body is compared)
		if noteBody(string(b)) != noteBody(strings.NewReplacer("- [ ] Fix", "- [x] Fix", "- [ ] Write", "- [x] Write").Replace(body)) {
			t.Fatalf("vault %v: note\n%s", inVault, b)
		}
		// the user unticks 3 and edits a line; untick 1 by hand, the agent's issue 2 doesn't touch them
		edited := strings.NewReplacer("- [x] Write it down", "- [ ] Write it down, and the FAQ", "Restyle the button", "Restyle the blue button").Replace(string(b))
		os.WriteFile(note, []byte(edited), 0o600)
		w = re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"partial","issues":[{"n":2,"state":"needs-human"}],"tasks":[{"n":1,"done":false}]}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"unticked":[1]`) {
			t.Fatalf("vault %v: untick %d %s", inVault, w.Code, w.Body)
		}
		b, _ = os.ReadFile(note)
		if noteBody(string(b)) != noteBody(strings.Replace(edited, "- [x] Fix", "- [ ] Fix", 1)) {
			t.Fatalf("vault %v: the user's edit\n%s", inVault, b)
		}
		if code, body := re.call("POST", "/api/meeting/jobs/settle", `{"id":"`+id+`","do":"done"}`); code != 200 {
			t.Fatalf("vault %v: mark done %d %s", inVault, code, body)
		}
		b, _ = os.ReadFile(note)
		if strings.Contains(string(b), "- [ ]") || strings.Count(string(b), "- [x]") != 3 || !strings.Contains(string(b), "and the FAQ") {
			t.Fatalf("vault %v: marked done\n%s", inVault, b)
		}
	}
}

// A note with no Tasks list: tasks asked for say so, the update still counts.
func TestJobTasksMissing(t *testing.T) {
	re, dir, id, tok := settleEnv(t)
	w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"done","tasks":[{"n":1,"done":true}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "no Tasks list") || jobsIn(dir)[0].State != jobDone {
		t.Fatalf("update %d %s", w.Code, w.Body)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"done","tasks":[{"n":0,"done":true}]}`); w.Code != 400 {
		t.Fatalf("task 0: %d", w.Code)
	}
}
