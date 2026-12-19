// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func testEnv() *exprEnv {
	loc := time.UTC
	now := time.Date(2026, 12, 19, 15, 30, 0, 0, loc)
	row := &rowFile{path: "Work/Tasks/Ship it.md", name: "Ship it.md", folder: "Work/Tasks", ext: "md",
		mtime: now.Add(-time.Hour), ctime: now.Add(-time.Hour), size: 120, tags: []string{"work/urgent", "home"},
		links: []string{"Plan", "Docs/Spec.md"},
		props: map[string]any{"status": "todo", "due": "2026-12-10", "priority": 3.0, "people": []any{"Ann", "Bob"},
			"done": "true", "title": "Ship It", "empty": "", "start": "2026-12-01T09:30"}}
	this := &rowFile{path: "Home.md", name: "Home.md", ext: "md", props: map[string]any{"owner": "Ann"}}
	env := &exprEnv{this: this, types: map[string]string{"done": FCheckbox}, now: now, loc: loc,
		formulas: map[string]*Expr{}, fErr: map[string]error{}}
	for k, src := range map[string]string{"late": `due < today()`, "self": `formula.self + 1`, "double": `priority * 2`,
		"bad": `1 / 0`} {
		e, err := ParseExpr(src)
		if err != nil {
			panic(err)
		}
		env.formulas[k] = e
	}
	env.reset(row)
	return env
}

func TestExprEval(t *testing.T) {
	cases := []struct {
		src  string
		want any
	}{
		{`1 + 2 * 3`, 7.0},
		{`(1 + 2) * 3`, 9.0},
		{`10 % 4`, 2.0},
		{`-priority + 1`, -2.0},
		{`"a" + 1`, "a1"},
		{`'it\'s'`, "it's"},
		{`[1, 2, "x"]`, []any{1.0, 2.0, "x"}},
		{`status == "todo"`, true},
		{`status != "todo"`, false},
		{`note.status == "todo" && priority >= 3`, true},
		{`note["status"]`, "todo"},
		{`!done`, false},
		{`done == true`, true},
		{`missing == null`, true},
		{`missing > 1`, false},
		{`priority > 2 || missing`, true},
		{`file.name`, "Ship it.md"},
		{`file.basename`, "Ship it"},
		{`file.folder`, "Work/Tasks"},
		{`file.ext`, "md"},
		{`file.size`, 120.0},
		{`file.tags`, []any{"work/urgent", "home"}},
		{`file.hasTag("work")`, true},
		{`file.hasTag("#urgent", "home")`, true},
		{`file.hasTag("wor")`, false},
		{`file.inFolder("Work")`, true},
		{`file.inFolder("work/tasks/")`, true},
		{`file.inFolder("Wor")`, false},
		{`file.hasLink("Plan")`, true},
		{`file.hasLink("Spec")`, false},
		{`file.hasLink("Docs/Spec")`, true},
		{`file.hasProperty("Status")`, true},
		{`file.hasProperty("nope")`, false},
		{`due < today()`, true},
		{`date(due) < today()`, true},
		{`date("2026-12-19") == today()`, true},
		{`today()`, "2026-12-19"},
		{`now()`, "2026-12-19T15:30"},
		{`date(due) + "7d"`, "2026-12-17"},
		{`due + "1w"`, "2026-12-17"},
		{`date(due) - "1M"`, "2026-11-10"},
		{`date(due) + "1y"`, "2027-12-10"},
		{`date(start) + "2h"`, "2026-12-01T11:30"},
		{`today() - date(due)`, float64(9 * 24 * 3600 * 1000)},
		{`date(due).year`, 2026.0},
		{`date(due).month`, 12.0},
		{`due.day`, 10.0},
		{`title.lower()`, "ship it"},
		{`title.upper()`, "SHIP IT"},
		{`title.length`, 7.0},
		{`people.length`, 2.0},
		{`people.contains("Ann")`, true},
		{`people.contains("Zed")`, false},
		{`title.contains("Ship")`, true},
		{`people.containsAny("Zed", "Bob")`, true},
		{`people.containsAll("Ann", "Bob")`, true},
		{`people.containsAll("Ann", "Zed")`, false},
		{`empty.isEmpty()`, true},
		{`missing.isEmpty()`, true},
		{`people.isEmpty()`, false},
		{`title.startsWith("Ship")`, true},
		{`title.endsWith("It")`, true},
		{`people.join(" & ")`, "Ann & Bob"},
		{`if(priority > 2, "high", "low")`, "high"},
		{`if(false, 1)`, nil},
		{`number("4.5") + 1`, 5.5},
		{`number(true)`, 1.0},
		{`min(3, 1, 2)`, 1.0},
		{`max([3, 9], 2)`, 9.0},
		{`formula.late`, true},
		{`formula.double + 1`, 7.0},
		{`formula.bad`, nil}, // the formula's own error: its cell is empty
		{`this.owner`, "Ann"},
		{`this.file.name`, "Home.md"},
		{`people.contains(this.owner)`, true},
		{`list("a")`, []any{"a"}},
		{`1_000 + 0.5`, 1000.5},
		{`missing * 2`, nil},
		{`"a" + missing`, "a"},
	}
	for _, c := range cases {
		env := testEnv()
		e, err := ParseExpr(c.src)
		if err != nil {
			t.Errorf("ParseExpr(%q): %v", c.src, err)
			continue
		}
		got, err := evalExpr(e, env)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %#v, %v; want %#v", c.src, got, err, c.want)
		}
	}
}

func TestExprErrors(t *testing.T) {
	parse := []string{``, `1 +`, `(1`, `"open`, `foo()`, `x.nope()`, `1 2`, `a ? b : c`, `[1, 2`, `#`,
		strings.Repeat("(", 500) + "1" + strings.Repeat(")", 500), strings.Repeat("x", maxExprLen+1), `3()`}
	for _, src := range parse {
		if _, err := ParseExpr(src); err == nil {
			t.Errorf("ParseExpr(%q) accepted", src)
		}
	}
	eval := []string{`1 / 0`, `"a" * 2`, `file.nope`, `formula.missing`, `date("soon")`,
		`date(due) + "soon"`, `status.year`, `if(1)`, `file.inFolder()`, `people.lower()`, `date(due).foo`}
	for _, src := range eval {
		e, err := ParseExpr(src)
		if err != nil {
			t.Errorf("ParseExpr(%q): %v", src, err)
			continue
		}
		if v, err := evalExpr(e, testEnv()); err == nil {
			t.Errorf("%s = %#v; want an error", src, v)
		}
		if ok, err := testExpr(e, testEnv()); err == nil || ok {
			t.Errorf("test %s = %v, %v", src, ok, err)
		}
	}
}

func TestExprNeverPanics(t *testing.T) {
	// odd inputs read or fail, never crash
	for _, src := range []string{`file`, `note`, `this`, `formula`, `file.tags.length`, `this.file.this`, `[][0]`,
		`people[5]`, `people[-1]`, `note[1]`, `null.length`, `!!null`, `-"x"`, `+"2"`, `file.name.lower().upper()`,
		`min()`, `max(null)`, `number(null)`, `date(null)`, `today().toString()`, `"é" + 'ü'`, `ä.b`, `x[1`} {
		e, err := ParseExpr(src)
		if err != nil {
			continue
		}
		_, _ = evalExpr(e, testEnv())
		_, _ = testExpr(e, testEnv())
	}
}

func TestExprFormulaErrors(t *testing.T) {
	env := testEnv()
	var got []string
	env.onErr = func(src string, err error) { got = append(got, src+": "+err.Error()) }
	for _, src := range []string{`formula.self`, `formula.bad`} {
		e, _ := ParseExpr(src)
		if v, err := evalExpr(e, env); err != nil || v != nil {
			t.Errorf("%s = %#v, %v", src, v, err)
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "refers to itself") || !strings.Contains(got[1], "division by zero") {
		t.Fatalf("errors %q", got)
	}
}

func TestDuration(t *testing.T) {
	for in, want := range map[string]struct {
		n int
		u byte
	}{"7d": {7, 'd'}, "1w": {1, 'w'}, "1M": {1, 'M'}, "30m": {30, 'm'}, "2 days": {2, 'd'}, "-1 week": {-1, 'w'},
		"1y": {1, 'y'}, "3h": {3, 'h'}, "10s": {10, 's'}} {
		n, u, ok := parseDuration(in)
		if !ok || n != want.n || u != want.u {
			t.Errorf("parseDuration(%q) = %d %c %v", in, n, u, ok)
		}
	}
	for _, bad := range []string{"", "d", "7", "7x", "seven days"} {
		if _, _, ok := parseDuration(bad); ok {
			t.Errorf("parseDuration(%q) accepted", bad)
		}
	}
}

func TestSeedFrom(t *testing.T) {
	e, _ := ParseExpr(`status == "todo" && "work" == note.area && file.hasTag("#inbox") && priority > 1 && file.inFolder("Tasks")`)
	props := map[string]any{}
	var tags []string
	seedFrom(e.root, props, &tags)
	if !reflect.DeepEqual(props, map[string]any{"status": "todo", "area": "work"}) || !reflect.DeepEqual(tags, []string{"inbox"}) {
		t.Fatalf("seed %v %v", props, tags)
	}
	if f := inFolderOf(e.root); f != "Tasks" {
		t.Fatalf("folder %q", f)
	}
}
