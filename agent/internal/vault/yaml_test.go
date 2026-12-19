// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const obsidianBase = `# a comment
filters:
  and:
    - file.inFolder("Databases/Tasks")
    - 'status != "done"'
    - or:
        - file.hasTag("work", "home")
        - priority > 2 # trailing comment
formulas:
  overdue: 'due < today() && status != "done"'
  label: if(priority > 2, "high", "low")
properties:
  status:
    displayName: Status
  formula.overdue: { displayName: Overdue }
views:
  - type: table
    name: All
    limit: 100
    order: [file.name, status, due, formula.overdue]
    sort:
      - property: due
        direction: ASC
    columnSize:
      file.name: 240
  - type: cards
    name: "Gallery: wide"
    image: note.cover
    filters:
      not:
        - file.hasTag("archived")
  - type: map
    name: Places
    mapZoom: 4.5
    nested:
      - - a
        - b
      - {k: [1, 2], "q k": 'it''s'}
description: |
  First line
  second line
folded: >-
  one
  two

  three
empty:
flag: true
`

func TestYAMLParse(t *testing.T) {
	v, err := ParseYAML(obsidianBase)
	if err != nil {
		t.Fatal(err)
	}
	b := v.(YMap)
	if got := []string{}; true {
		for _, p := range b {
			got = append(got, p.Key)
		}
		want := []string{"filters", "formulas", "properties", "views", "description", "folded", "empty", "flag"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys %v", got)
		}
	}
	f, _ := b.Get("filters")
	and, _ := f.(YMap).Get("and")
	l := and.([]any)
	if l[1] != `status != "done"` || l[0] != `file.inFolder("Databases/Tasks")` {
		t.Fatalf("filters %#v", l)
	}
	or, _ := l[2].(YMap).Get("or")
	if or.([]any)[1] != "priority > 2" || or.([]any)[0] != `file.hasTag("work", "home")` {
		t.Fatalf("or %#v", or)
	}
	views, _ := b.Get("views")
	vs := views.([]any)
	v0 := vs[0].(YMap)
	if v0.Str("limit") != "100" || !reflect.DeepEqual(strList(func() any { o, _ := v0.Get("order"); return o }()),
		[]string{"file.name", "status", "due", "formula.overdue"}) {
		t.Fatalf("view 0 %#v", v0)
	}
	if vs[1].(YMap).Str("name") != "Gallery: wide" {
		t.Fatalf("view 1 %#v", vs[1])
	}
	nested, _ := vs[2].(YMap).Get("nested")
	want := []any{[]any{"a", "b"}, YMap{{"k", []any{1.0, 2.0}}, {"q k", "it's"}}}
	if !reflect.DeepEqual(nested, want) {
		t.Fatalf("nested %#v", nested)
	}
	if b.Str("description") != "First line\nsecond line\n" {
		t.Fatalf("literal %q", b.Str("description"))
	}
	if b.Str("folded") != "one two\nthree" {
		t.Fatalf("folded %q", b.Str("folded"))
	}
	if e, ok := b.Get("empty"); !ok || e != nil {
		t.Fatalf("empty %#v", e)
	}
	if fl, _ := b.Get("flag"); fl != true {
		t.Fatalf("flag %#v", fl)
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	a, err := ParseYAML(obsidianBase)
	if err != nil {
		t.Fatal(err)
	}
	out := WriteYAML(a)
	b, err := ParseYAML(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("round trip changed it:\n%s", out)
	}
	if !strings.Contains(out, "  - type: table\n    name: All\n") || !strings.Contains(out, "columnSize:\n      file.name: 240\n") ||
		!strings.Contains(out, `- 'status != "done"'`) || !strings.Contains(out, "mapZoom: 4.5") {
		t.Fatalf("written:\n%s", out)
	}
	// through JSON (what the dashboard sends back) the order and every key stay
	j, _ := json.Marshal(a)
	c, err := JSONTree(j)
	if err != nil || !reflect.DeepEqual(a, c) {
		t.Fatalf("json round trip: %v\n%s", err, j)
	}
	if !strings.HasPrefix(string(j), `{"filters":{"and":[`) {
		t.Fatalf("json order: %s", j)
	}
	// writing again is stable
	if WriteYAML(b) != out {
		t.Fatal("not stable")
	}
}

func TestYAMLScalars(t *testing.T) {
	cases := map[string]any{
		"a: 1":                    YMap{{"a", 1.0}},
		"a: '1'":                  YMap{{"a", "1"}},
		`a: "x\ny"`:               YMap{{"a", "x\ny"}},
		"a: [ ]":                  YMap{{"a", []any{}}},
		"a: {}":                   YMap{{"a", YMap{}}},
		"a: [x, 'y, z', f(1, 2)]": YMap{{"a", []any{"x", "y, z", "f(1, 2)"}}},
		"a:\n- x\n- y":            YMap{{"a", []any{"x", "y"}}},
		"- a\n- b":                []any{"a", "b"},
		"a: null\nb: ~":           YMap{{"a", nil}, {"b", nil}},
		"a: x # c":                YMap{{"a", "x"}},
		"a: 'x # not'":            YMap{{"a", "x # not"}},
		"\"k: q\": v":             YMap{{"k: q", "v"}},
		"a: [1,\n  2]":            YMap{{"a", []any{1.0, 2.0}}},
		"":                        YMap{},
		"a: |-\n  x\n\n  y\n":     YMap{{"a", "x\n\ny"}},
		"- |\n  t\n- u":           []any{"t\n", "u"},
	}
	for src, want := range cases {
		got, err := ParseYAML(src)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseYAML(%q) = %#v, %v; want %#v", src, got, err, want)
			continue
		}
		again, err := ParseYAML(WriteYAML(got))
		if err != nil || !reflect.DeepEqual(again, want) {
			t.Errorf("round trip of %q: %q → %#v, %v", src, WriteYAML(got), again, err)
		}
	}
	for _, bad := range []string{"a: [1, 2", "a: 'x", "a: 1\n   b: 2", "a: {x: 1"} {
		if _, err := ParseYAML(bad); err == nil {
			t.Errorf("ParseYAML(%q) accepted", bad)
		}
	}
}

func TestYAMLWriteQuotes(t *testing.T) {
	m := YMap{{"a", "true"}, {"b", "x: y"}, {"c", "- z"}, {"d", "it's #1"}, {"e", "multi\nline\n"}, {"f", "tab\there"},
		{"g", ""}, {"h", `"quoted"`}, {"i", "plain text"}, {"j", 12.5}, {"k", "12"}}
	out := WriteYAML(m)
	back, err := ParseYAML(out)
	if err != nil || !reflect.DeepEqual(back, m) {
		t.Fatalf("%v\n%s\n%#v", err, out, back)
	}
	if !strings.Contains(out, "i: plain text\n") || !strings.Contains(out, "e: |\n  multi\n  line\n") {
		t.Fatalf("written:\n%s", out)
	}
}
