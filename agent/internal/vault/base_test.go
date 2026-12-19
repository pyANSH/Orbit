// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const tasksBase = `filters:
  and:
    - file.inFolder("Databases/Tasks")
    - '!file.name.startsWith("_")'
formulas:
  overdue: 'due < today() && status != "done"'
  bad: 'priority / 0'
properties:
  status:
    displayName: Status
views:
  - type: table
    name: Open
    filters:
      and:
        - status != "done"
    order: [file.name, status, due, formula.overdue]
    sort:
      - property: priority
        direction: DESC
    limit: 2
    columnSize:
      file.name: 300
  - type: board
    name: Board
    order: [file.name, status]
    groupBy:
      property: status
      direction: ASC
  - type: calendar
    name: When
    date: due
  - type: table
    name: Broken
    filters:
      or:
        - 'status ==='
        - file.hasTag("x")
obsidianOnly:
  keep: [me]
`

func basesVault(t *testing.T) *Vault {
	t.Helper()
	v := open(t)
	v.now = func() time.Time { return time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local) }
	if _, err := v.CreateDB("Databases/Tasks", Schema{Name: "Tasks", Fields: []Field{
		{Name: "status", Type: FSelect, Options: []string{"todo", "doing", "done"}},
		{Name: "due", Type: FDate}, {Name: "priority", Type: FNumber}}}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]string{
		"Databases/Tasks/A.md":         "---\nstatus: todo\ndue: 2026-12-01\npriority: 1\n---\n# A\nalpha\n",
		"Databases/Tasks/B.md":         "---\nstatus: doing\ndue: 2026-12-30\npriority: 3\n---\nbeta #x\n",
		"Databases/Tasks/C.md":         "---\nstatus: done\ndue: 2026-11-01\npriority: 2\n---\n",
		"Databases/Tasks/D.md":         "---\npriority: 2\n---\nno status\n",
		"Databases/Tasks/_template.md": "---\nstatus: todo\n---\n",
		"Other/E.md":                   "---\nstatus: todo\n---\n",
	} {
		if _, err := v.Write(name, c, IfNew); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.PutFile("Databases/Tasks/Tasks.base", strings.NewReader(tasksBase), true); err != nil {
		t.Fatal(err)
	}
	return v
}

func paths(r BaseResult) []string {
	var out []string
	for _, row := range r.Rows {
		out = append(out, row.Path)
	}
	return out
}

func TestQueryBase(t *testing.T) {
	v := basesVault(t)
	r, err := v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base"})
	if err != nil {
		t.Fatal(err)
	}
	// Open: not done, priority descending, limit 2 of 3
	if got := paths(r); !reflect.DeepEqual(got, []string{"Databases/Tasks/B.md", "Databases/Tasks/D.md"}) || r.Total != 3 {
		t.Fatalf("rows %v total %d", got, r.Total)
	}
	if r.View != (BaseViewRef{Name: "Open", Type: "table", Index: 0}) || len(r.Views) != 4 || r.Views[1] != (BaseView{"Board", "board"}) {
		t.Fatalf("views %+v %+v", r.View, r.Views)
	}
	wantCols := []BaseColumn{{ID: "file.name", Name: "Name", Type: FText}, {ID: "status", Name: "Status", Type: FSelect,
		Options: []string{"todo", "doing", "done"}, Editable: true}, {ID: "due", Name: "due", Type: FDate, Editable: true},
		{ID: "formula.overdue", Name: "overdue", Type: FCheckbox}}
	if !reflect.DeepEqual(r.Columns, wantCols) {
		t.Fatalf("columns %+v", r.Columns)
	}
	b := r.Rows[0]
	if b.Values["file.name"] != "B.md" || b.Values["status"] != "doing" || b.Values["due"] != "2026-12-30" ||
		b.Values["formula.overdue"] != false || b.Values["priority"] != 3.0 || b.Title != "B" || b.Hash == "" {
		t.Fatalf("row %+v", b)
	}
	if len(r.Errors) != 0 || r.GroupBy != "" || r.Groups != nil {
		t.Fatalf("errors %+v groups %v", r.Errors, r.Groups)
	}
	// the request's limit wins; a text filter narrows
	r, _ = v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", Limit: 10})
	if got := paths(r); len(got) != 3 || got[2] != "Databases/Tasks/A.md" {
		t.Fatalf("limit 10: %v", got)
	}
	if r.Rows[2].Values["formula.overdue"] != true {
		t.Fatalf("A is overdue: %+v", r.Rows[2].Values)
	}
	r, _ = v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", Text: "alpha"})
	if got := paths(r); !reflect.DeepEqual(got, []string{"Databases/Tasks/A.md"}) {
		t.Fatalf("text: %v", got)
	}

	// Board: groups by status in option order, empty options too, "" last
	r, err = v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", View: json.RawMessage(`"Board"`)})
	if err != nil {
		t.Fatal(err)
	}
	if r.GroupBy != "status" || len(r.Rows) != 4 {
		t.Fatalf("board %+v", r)
	}
	var keys []string
	for _, g := range r.Groups {
		keys = append(keys, g.Key)
		for _, i := range g.Rows {
			if toText(r.Rows[i].Values["status"]) != g.Key {
				t.Fatalf("group %q holds %v", g.Key, r.Rows[i].Values)
			}
		}
	}
	if !reflect.DeepEqual(keys, []string{"todo", "doing", "done", ""}) {
		t.Fatalf("groups %v", keys)
	}
	// Calendar by index; its date property is reported and valued
	r, _ = v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", View: json.RawMessage(`2`)})
	if r.View.Date != "due" || r.View.Type != "calendar" || r.Rows[0].Values["due"] == nil {
		t.Fatalf("calendar %+v %+v", r.View, r.Rows[0].Values)
	}
	if len(r.Columns) < 4 || r.Columns[0].ID != "file.name" || r.Columns[1].ID != "status" { // no order: the fields
		t.Fatalf("default columns %+v", r.Columns)
	}
	// Broken: the bad expression is reported, the rest still works
	r, err = v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", View: json.RawMessage(`"broken"`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(r); !reflect.DeepEqual(got, []string{"Databases/Tasks/B.md"}) || len(r.Errors) != 1 || r.Errors[0].Expr != "status ===" {
		t.Fatalf("broken: %v %+v", got, r.Errors)
	}
	if _, err := v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", View: json.RawMessage(`"Nope"`)}); err == nil {
		t.Fatal("unknown view")
	}
	if _, err := v.QueryBase(BaseQuery{Path: "Databases/Tasks/Tasks.base", View: json.RawMessage(`9`)}); err == nil {
		t.Fatal("view 9")
	}
	if _, err := v.QueryBase(BaseQuery{Path: "Nope.base"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := v.QueryBase(BaseQuery{Path: "../x.base"}); !errors.Is(err, ErrBadPath) {
		t.Fatalf("bad path: %v", err)
	}
}

func TestQueryBaseFormulaErrors(t *testing.T) {
	v := basesVault(t)
	in, _ := json.Marshal(`
filters: file.inFolder("Databases/Tasks")
formulas:
  bad: 'priority / 0'
  half: 'priority / 2'
views:
  - type: table
    order: [file.name, formula.bad, formula.half]
    sort: [{property: formula.half, direction: DESC}]
`)
	r, err := v.QueryBase(BaseQuery{Base: in})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 5 || r.Rows[0].Values["formula.half"] != 1.5 || r.Rows[0].Values["formula.bad"] != nil {
		t.Fatalf("rows %+v", r.Rows)
	}
	if len(r.Errors) != 1 || r.Errors[0].Expr != "priority / 0" || !strings.Contains(r.Errors[0].Error, "division by zero") {
		t.Fatalf("errors %+v", r.Errors)
	}
	if r.Columns[2].Type != FNumber {
		t.Fatalf("formula type %+v", r.Columns[2])
	}
}

func TestQueryBaseInlineThisAndTypes(t *testing.T) {
	v := basesVault(t)
	os.MkdirAll(filepath.Join(v.Root(), ".obsidian"), 0o755)
	os.WriteFile(filepath.Join(v.Root(), ".obsidian", "types.json"), []byte(`{"types":{"when":"date","n":"number","ok":"checkbox"}}`), 0o644)
	v.Write("Notes/Home.md", "---\nowner: Ann\n---\n", "")
	v.Write("Notes/P1.md", "---\nowner: Ann\nwhen: 2026-12-20\nn: '5'\nok: 'true'\n---\nlinks [[Home]]\n", "")
	v.Write("Notes/P2.md", "---\nowner: Bob\nwhen: 2026-12-01\n---\n", "")
	tree := `{"filters":{"and":["owner == this.owner","file.hasLink(\"Home\")"]},"views":[{"type":"table","order":["file.name","when","n","ok"]}]}`
	r, err := v.QueryBase(BaseQuery{Base: json.RawMessage(tree), From: "Notes/Home.md"})
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(r); !reflect.DeepEqual(got, []string{"Notes/P1.md"}) {
		t.Fatalf("this: %v %+v", got, r.Errors)
	}
	types := map[string]string{}
	for _, c := range r.Columns {
		types[c.ID] = c.Type
	}
	if types["when"] != FDate || types["n"] != FNumber || types["ok"] != FCheckbox || r.Rows[0].Values["n"] != 5.0 || r.Rows[0].Values["ok"] != true {
		t.Fatalf("types %v %v", types, r.Rows[0].Values)
	}
}

func TestBaseReadWrite(t *testing.T) {
	v := basesVault(t)
	f, err := v.ReadBase("Databases/Tasks/Tasks.base")
	if err != nil || f.Name != "Tasks" || f.Hash == "" {
		t.Fatalf("%+v %v", f, err)
	}
	if _, ok := f.Base.Get("obsidianOnly"); !ok {
		t.Fatal("unknown key dropped on read")
	}
	// change one thing through JSON (as the dashboard does); every other key stays
	j, _ := json.Marshal(f.Base)
	var tree YMap
	if err := json.Unmarshal(j, &tree); err != nil {
		t.Fatal(err)
	}
	views, _ := tree.Get("views")
	vm := views.([]any)[0].(YMap)
	vm.Set("name", "Open tasks")
	views.([]any)[0] = vm
	f2, err := v.WriteBase(f.Path, tree, f.Hash, ByUser)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(v.Root(), "Databases/Tasks/Tasks.base"))
	for _, want := range []string{"name: Open tasks", "columnSize:\n      file.name: 300", "obsidianOnly:\n  keep:\n    - me", "displayName: Status"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %q in\n%s", want, raw)
		}
	}
	if _, err := v.WriteBase(f.Path, tree, f.Hash, ByUser); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale hash: %v", err)
	}
	if _, err := v.WriteBase(f.Path, tree, IfNew, ByUser); !errors.Is(err, ErrExists) {
		t.Fatalf("new over existing: %v", err)
	}
	if _, err := v.WriteBase("Databases/Tasks/x.md", tree, "", ByUser); !errors.Is(err, ErrBadPath) {
		t.Fatalf("not .base: %v", err)
	}
	if _, err := v.WriteBase("B.base", YMap{{"views", "x"}}, "", ByUser); err == nil {
		t.Fatal("views not a list")
	}
	if f2.Hash == f.Hash {
		t.Fatal("hash unchanged")
	}
	bs := v.Bases()
	if len(bs) != 1 || bs[0].Name != "Tasks" || bs[0].Views[0] != (BaseView{"Open tasks", "table"}) {
		t.Fatalf("bases %+v", bs)
	}
}

func TestAddBaseRow(t *testing.T) {
	v := basesVault(t)
	v.PutFile("Views/Work.base", strings.NewReader(`filters:
  and:
    - file.inFolder("Work/Inbox")
    - area == "work"
    - file.hasTag("inbox")
views:
  - type: board
    name: Board
    filters: 'status == "todo" && priority > 1'
`), true)
	n, err := v.AddBaseRow(BaseRowReq{Path: "Views/Work.base", Title: "Call Ann", Props: map[string]any{"priority": 2}}, ByPeer)
	if err != nil {
		t.Fatal(err)
	}
	if n.Path != "Work/Inbox/Call Ann.md" || n.Props["area"] != "work" || n.Props["status"] != "todo" || n.Props["priority"] != 2.0 ||
		!reflect.DeepEqual(n.Tags, []string{"inbox"}) {
		t.Fatalf("row %+v", n)
	}
	r, _ := v.QueryBase(BaseQuery{Path: "Views/Work.base"})
	if got := paths(r); !reflect.DeepEqual(got, []string{"Work/Inbox/Call Ann.md"}) {
		t.Fatalf("not in the view: %v %+v", got, r.Errors)
	}
	// same title again: a free name; given props win over seeds; folder given
	n, err = v.AddBaseRow(BaseRowReq{Path: "Views/Work.base", Title: "Call Ann", Props: map[string]any{"status": "doing"}}, ByUser)
	if err != nil || n.Path != "Work/Inbox/Call Ann 2.md" || n.Props["status"] != "doing" {
		t.Fatalf("second %+v %v", n, err)
	}
	n, err = v.AddBaseRow(BaseRowReq{Path: "Views/Work.base", Title: "Elsewhere", Folder: "Misc"}, ByUser)
	if err != nil || n.Path != "Misc/Elsewhere.md" {
		t.Fatalf("folder %+v %v", n, err)
	}
	// in a database folder the values follow its fields' types
	n, err = v.AddBaseRow(BaseRowReq{Path: "Databases/Tasks/Tasks.base", Title: "New", Props: map[string]any{"priority": "4"}}, ByUser)
	if err != nil || n.Path != "Databases/Tasks/New.md" || n.Props["priority"] != 4.0 {
		t.Fatalf("db row %+v %v", n, err)
	}
	if _, err := v.AddBaseRow(BaseRowReq{Path: "Views/Work.base", Title: " "}, ByUser); err == nil {
		t.Fatal("no title")
	}
	if _, err := v.AddBaseRow(BaseRowReq{Path: "Views/Work.base", Title: "x", Folder: "../up"}, ByUser); !errors.Is(err, ErrBadPath) {
		t.Fatalf("bad folder: %v", err)
	}
}

func TestBaseFromDB(t *testing.T) {
	v := basesVault(t)
	os.Remove(filepath.Join(v.Root(), "Databases/Tasks/Tasks.base"))
	v.Rescan()
	f, err := v.BaseFromDB("Databases/Tasks", ByUser)
	if err != nil {
		t.Fatal(err)
	}
	if f.Path != "Databases/Tasks/Tasks.base" {
		t.Fatal(f.Path)
	}
	vs := baseViews(f.Base)
	if !reflect.DeepEqual(vs, []BaseView{{"Table", "table"}, {"Board", "board"}, {"Calendar", "calendar"}}) {
		t.Fatalf("views %+v", vs)
	}
	r, err := v.QueryBase(BaseQuery{Path: f.Path})
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(r); len(got) != 4 || len(r.Errors) != 0 { // _template.md and Other/ aren't rows
		t.Fatalf("rows %v %+v", got, r.Errors)
	}
	r, _ = v.QueryBase(BaseQuery{Path: f.Path, View: json.RawMessage(`"Board"`)})
	if r.GroupBy != "status" || len(r.Groups) != 4 {
		t.Fatalf("board %+v", r.Groups)
	}
	if _, err := v.BaseFromDB("Databases/Tasks", ByUser); !errors.Is(err, ErrExists) {
		t.Fatalf("again: %v", err)
	}
	if _, err := v.BaseFromDB("Other", ByUser); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not a db: %v", err)
	}
}
