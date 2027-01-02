// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	crmCasesFile = filepath.Join("..", "..", "web", "ui", "src", "lib", "shared", "crm-cases.json")
	crmDemo      = filepath.Join("..", "..", "..", "demo", "crm-vault")
)

// crmCases is the part of crm-cases.json that the agent can check. The TypeScript and Kotlin tests run every entry.
type crmCases struct {
	Today  string
	Stages []string
	Notes  []struct {
		Path, Title, Content string
		Props                map[string]any
	}
	Records []struct{ Path, Kind, Title string }
	Resolve []struct {
		Target, From string
		Path         *string
	}
	LinkTo    []struct{ Path, Link string }
	FollowUps map[string][]string
	Pipeline  struct {
		Columns []crmColumn
		Open    crmColumn
	}
	Stale   []string
	SetProp []struct {
		Name, In, Key, Out string
		Value              any
	}
	NewRecord []struct {
		Kind, Out string
		Props     map[string]any
	}
}

type crmColumn struct {
	Stage   string
	Count   int
	Value   float64
	NoValue int
}

func readCRMCases(t *testing.T) crmCases {
	t.Helper()
	b, err := os.ReadFile(crmCasesFile)
	if err != nil {
		t.Fatal(err)
	}
	var c crmCases
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Notes) < 30 || len(c.Records) < 25 || len(c.SetProp) < 30 {
		t.Fatalf("%d notes, %d records, %d edits", len(c.Notes), len(c.Records), len(c.SetProp))
	}
	return c
}

func atNoon(t *testing.T, day string) func() time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return func() time.Time { return d.Add(12 * time.Hour) }
}

// caseVault holds the notes of the shared cases and the CRM's own files.
func caseVault(t *testing.T, c crmCases) *Vault {
	t.Helper()
	v := open(t)
	v.now = atNoon(t, c.Today)
	if _, _, err := v.SetupCRM(ByUser); err != nil {
		t.Fatal(err)
	}
	for _, n := range c.Notes {
		if _, err := v.Write(n.Path, n.Content, IfNew); err != nil {
			t.Fatalf("%s: %v", n.Path, err)
		}
	}
	return v
}

func runView(t *testing.T, v *Vault, base, view string) BaseResult {
	t.Helper()
	name, _ := json.Marshal(view)
	r, err := v.QueryBase(BaseQuery{Path: "CRM/" + base + "/" + base + ".base", View: name})
	if err != nil {
		t.Fatalf("%s, %s: %v", base, view, err)
	}
	if len(r.Errors) > 0 {
		t.Errorf("%s, %s: %+v", base, view, r.Errors)
	}
	return r
}

func TestSetupCRM(t *testing.T) {
	v := open(t)
	created, kept, err := v.SetupCRM(ByPeer)
	if err != nil || len(created) != 10 || kept == nil || len(kept) != 0 {
		t.Fatalf("%v %v %v", created, kept, err)
	}
	for _, f := range crmFiles() {
		b, err := os.ReadFile(filepath.Join(v.Root(), filepath.FromSlash(f.path)))
		if err != nil || string(b) != f.content {
			t.Errorf("%s: %v\n%s", f.path, err, b)
		}
		if !strings.HasSuffix(f.content, "\n") || strings.HasSuffix(f.content, "\n\n") || strings.Contains(f.content, "\r") {
			t.Errorf("%s: line ends", f.path)
		}
		// the sample vault has the same files
		d, err := os.ReadFile(filepath.Join(crmDemo, filepath.FromSlash(f.path)))
		if err != nil || strings.ReplaceAll(string(d), "\r\n", "\n") != f.content {
			t.Errorf("demo/crm-vault/%s differs (%v)", f.path, err)
		}
	}
	// saving a base or a schema as Orbit does keeps what it says
	for _, db := range v.DBs() {
		again, err := v.CreateDB(db.Path, db.Schema)
		if err != nil || !reflect.DeepEqual(again.Schema, db.Schema) {
			t.Errorf("%s: %+v, %v", db.Path, again.Schema, err)
		}
		if f := db.field("type"); f == nil || f.Default == "" || !reflect.DeepEqual(f.Options, []string{f.Default}) {
			t.Errorf("%s: type %+v", db.Path, f)
		}
	}

	// files other apps made a moment ago, not in the index yet
	v = open(t)
	v.List()
	own := map[string]string{"CRM/Deals/_database.json": "{}", "CRM/Deals/deals.base": "views: []\n", "CRM/note.md": "mine"}
	for p, c := range own {
		fp := filepath.Join(v.Root(), filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		if err := os.WriteFile(fp, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	created, kept, err = v.SetupCRM(ByUser)
	if err != nil || len(created) != 8 || !reflect.DeepEqual(kept, []string{"CRM/Deals/_database.json", "CRM/Deals/Deals.base"}) {
		t.Fatalf("%v %v %v", created, kept, err)
	}
	for p, c := range own {
		if b, _ := os.ReadFile(filepath.Join(v.Root(), filepath.FromSlash(p))); string(b) != c {
			t.Errorf("%s is now %q", p, b)
		}
	}
}

// PutFile with ifNew never replaces a file the index doesn't know yet.
func TestPutFileIfNewUnseen(t *testing.T) {
	v := open(t)
	v.List()
	fp := filepath.Join(v.Root(), "a.json")
	if err := os.WriteFile(fp, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PutFile("a.json", strings.NewReader("ours"), true); err != ErrExists {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(fp); string(b) != "theirs" {
		t.Fatalf("%q", b)
	}
}

// Obsidian saves a note right after the last scan: a write made from the older text must not replace it.
func TestWriteSeesOtherPrograms(t *testing.T) {
	v := open(t)
	n, err := v.Write("Ada.md", "old", IfNew)
	if err != nil {
		t.Fatal(err)
	}
	v.List()
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(v.Root(), name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("Ada.md", "theirs")
	if _, err := v.Write("Ada.md", "ours", n.Hash); err != ErrConflict {
		t.Errorf("a stale hash: %v", err)
	}
	put("New.md", "theirs")
	if _, err := v.Write("New.md", "ours", IfNew); err != ErrExists {
		t.Errorf("a file not seen yet: %v", err)
	}
	for _, p := range []string{"Ada.md", "New.md"} {
		if got := content(t, v, p); got != "theirs" {
			t.Errorf("%s: %q", p, got)
		}
	}
	if n, err = v.Read("Ada.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Write("Ada.md", "ours", n.Hash); err != nil {
		t.Errorf("the newest hash: %v", err)
	}
}

// A schema sent without defaults (an agent that doesn't know them) keeps those there are.
func TestCreateDBKeepsDefaults(t *testing.T) {
	v := open(t)
	if _, _, err := v.SetupCRM(ByUser); err != nil {
		t.Fatal(err)
	}
	db, err := v.DB("CRM/Deals")
	if err != nil {
		t.Fatal(err)
	}
	s := db.Schema
	s.Fields = append([]Field{}, s.Fields...)
	for i := range s.Fields {
		s.Fields[i].Default = ""
	}
	s.Fields = append(s.Fields, Field{Name: "source", Type: FText})
	if _, err := v.CreateDB("CRM/Deals", s); err != nil {
		t.Fatal(err)
	}
	n, err := v.AddRow("CRM/Deals", "X", nil, "")
	if err != nil || n.Props["type"] != "deal" || n.Props["stage"] != "lead" {
		t.Errorf("%#v %v", n.Props, err)
	}
}

func TestCRMSharedCasesReading(t *testing.T) {
	c := readCRMCases(t)
	v := caseVault(t, c)
	for _, n := range c.Notes {
		got, err := v.Read(n.Path)
		if err != nil || got.Title != n.Title || !reflect.DeepEqual(got.Props, n.Props) {
			t.Errorf("%s: %q %#v, want %q %#v (%v)", n.Path, got.Title, got.Props, n.Title, n.Props, err)
		}
	}
	for _, r := range c.Resolve {
		want := ""
		if r.Path != nil {
			want = *r.Path
		}
		if got := v.resolve(r.Target, r.From); got != want {
			t.Errorf("resolve(%q, %q) = %q, want %q", r.Target, r.From, got, want)
		}
	}
	for _, l := range c.LinkTo {
		m := wikiRe.FindStringSubmatch(l.Link)
		if m == nil || v.resolve(m[1], "Somewhere/else.md") != l.Path {
			t.Errorf("%s doesn't lead to %s", l.Link, l.Path)
		}
	}
	// what the clients write reads back as the value, spelled as the agent spells it
	for _, e := range c.SetProp {
		if e.Value == nil || e.Value == "" {
			continue
		}
		props, _ := SplitProps(e.Out)
		var got any
		for k, x := range props {
			if strings.EqualFold(k, e.Key) {
				got = x
			}
		}
		if !reflect.DeepEqual(got, e.Value) {
			t.Errorf("%s: reads back as %#v", e.Name, got)
		}
		if !strings.Contains(e.Out, ": "+yamlScalar(e.Value)) {
			t.Errorf("%s: the agent writes %s", e.Name, yamlScalar(e.Value))
		}
	}
	for _, e := range c.NewRecord {
		props, _ := SplitProps(e.Out)
		if props["type"] != e.Kind {
			t.Errorf("new %s: %#v", e.Kind, props)
		}
		for k, x := range e.Props {
			if x != "" && !reflect.DeepEqual(props[k], x) {
				t.Errorf("new %s: %s is %#v", e.Kind, k, props[k])
			}
		}
	}
}

var strictNumber = regexp.MustCompile(`^[+-]?\d+(\.\d+)?$`)

// The views of the ten files select what the shared rules select.
func TestCRMSharedCasesViews(t *testing.T) {
	c := readCRMCases(t)
	v := caseVault(t, c)
	odd := map[string]string{
		"Notes/Team list.md":                 "a list as type: the base engine lets a list equal a value it holds, a record needs the one value",
		"CRM/Follow-ups/No day like that.md": "a day that doesn't exist: the base engine compares it as text, the rules see no date",
		"Notes/Odd date.md":                  "the same for the last contact",
	}
	paths := func(ps []string) []string {
		out := []string{}
		for _, p := range ps {
			if odd[p] == "" {
				out = append(out, p)
			}
		}
		slices.Sort(out)
		return out
	}
	check := func(base, view string, want []string) BaseResult {
		t.Helper()
		r := runView(t, v, base, view)
		var got []string
		for _, x := range r.Rows {
			got = append(got, x.Path)
		}
		if !reflect.DeepEqual(paths(got), paths(want)) {
			t.Errorf("%s, %s:\n got %q\nwant %q", base, view, paths(got), paths(want))
		}
		return r
	}
	kind := func(k string) []string {
		var out []string
		for _, r := range c.Records {
			if r.Kind == k {
				out = append(out, r.Path)
			}
		}
		return out
	}
	check("People", "People", kind("person"))
	check("People", "Not contacted lately", c.Stale)
	check("Companies", "Companies", kind("company"))
	check("Deals", "All deals", kind("deal"))
	check("Projects", "Projects", kind("project"))
	check("Projects", "By status", kind("project"))
	f := c.FollowUps
	open := slices.Concat(f["overdue"], f["today"], f["week"], f["later"], f["undated"])
	check("Follow-ups", "Open", open)
	check("Follow-ups", "Due now", slices.Concat(f["overdue"], f["today"]))
	var done []string
	for _, p := range kind("follow-up") {
		if !slices.Contains(open, p) {
			done = append(done, p)
		}
	}
	if len(done) == 0 {
		t.Error("no follow-up is done")
	}
	check("Follow-ups", "Done", done)

	// the pipeline: columns in order, each with its deals and their total
	r := check("Deals", "Pipeline", kind("deal"))
	if r.View.Type != "kanban" || len(r.Groups) < len(c.Stages) {
		t.Fatalf("%+v %+v", r.View, r.Groups)
	}
	for i, s := range c.Stages {
		if r.Groups[i].Key != s {
			t.Errorf("column %d is %q, want %q", i, r.Groups[i].Key, s)
		}
	}
	got := map[string]*crmColumn{}
	for _, g := range r.Groups {
		key := g.Key
		for _, s := range c.Stages { // "Talking" counts as talking; a board of a base keeps the spelling apart
			if strings.EqualFold(s, key) {
				key = s
			}
		}
		if got[key] == nil {
			got[key] = &crmColumn{Stage: key}
		}
		for _, i := range g.Rows {
			got[key].add(r.Rows[i].Props)
		}
	}
	if len(got) != len(c.Pipeline.Columns) {
		t.Errorf("%d columns, want %d", len(got), len(c.Pipeline.Columns))
	}
	for _, want := range c.Pipeline.Columns {
		if g := got[want.Stage]; g == nil || *g != want {
			t.Errorf("stage %q: %+v, want %+v", want.Stage, g, want)
		}
	}
	all := &crmColumn{}
	for _, x := range runView(t, v, "Deals", "Open deals").Rows {
		all.add(x.Props)
	}
	if *all != c.Pipeline.Open {
		t.Errorf("open deals: %+v, want %+v", *all, c.Pipeline.Open)
	}

	// notes outside the folders still have the options of their select columns
	for _, x := range [][3]string{{"Deals", "All deals", "stage"}, {"Projects", "Projects", "status"}} {
		for _, col := range runView(t, v, x[0], x[1]).Columns {
			if col.ID == x[2] && (col.Type != FSelect || len(col.Options) < 4 || !col.Editable) {
				t.Errorf("%s: %+v", x[0], col)
			}
		}
	}
}

func (c *crmColumn) add(props map[string]any) {
	c.Count++
	n, ok := props["value"].(float64)
	if s, isText := props["value"].(string); isText && strictNumber.MatchString(strings.TrimSpace(s)) {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		n, ok = f, err == nil
	}
	if !ok {
		c.NoValue++
		return
	}
	c.Value = math.Round((c.Value+n)*100) / 100
}

// demoVault is a copy of demo/crm-vault at the day it was written for.
func demoVault(t *testing.T) *Vault {
	t.Helper()
	v := open(t)
	v.now = atNoon(t, "2027-01-04")
	if err := os.CopyFS(v.Root(), os.DirFS(crmDemo)); err != nil {
		t.Fatal(err)
	}
	v.Rescan()
	return v
}

func TestCRMSampleVault(t *testing.T) {
	v := demoVault(t)
	bases := v.Bases()
	if len(bases) != 5 {
		t.Fatalf("%d bases", len(bases))
	}
	for _, b := range bases {
		for _, vw := range b.Views {
			if r := runView(t, v, b.Name, vw.Name); r.Total == 0 {
				t.Errorf("%s, %s is empty", b.Name, vw.Name)
			}
		}
	}
	for base, want := range map[string]int{"People": 12, "Companies": 5, "Projects": 4} {
		if r := runView(t, v, base, base); r.Total != want {
			t.Errorf("%s: %d, want %d", base, r.Total, want)
		}
	}
	r := runView(t, v, "Deals", "Pipeline")
	if r.Total != 8 {
		t.Errorf("%d deals", r.Total)
	}
	for _, g := range r.Groups {
		if len(g.Rows) == 0 || g.Key == "" {
			t.Errorf("stage %q has %d deals", g.Key, len(g.Rows))
		}
	}
	if n := runView(t, v, "Follow-ups", "Open").Total + runView(t, v, "Follow-ups", "Done").Total; n != 14 {
		t.Errorf("%d follow-ups", n)
	}
	// every link leads somewhere, and the meetings are backlinks of their people
	outside, meetings := 0, 0
	for _, e := range v.List() {
		if e.Kind != "note" {
			continue
		}
		n, err := v.Read(e.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range n.Links {
			if l.Path == "" {
				t.Errorf("%s: [[%s]] leads nowhere", e.Path, l.Target)
			}
		}
		if !strings.HasPrefix(e.Path, "CRM/") && slices.Contains([]any{"person", "company", "deal"}, n.Props["type"]) {
			outside++
		}
		if strings.HasPrefix(e.Path, "Meetings/") {
			meetings++
			if with, _ := n.Props["with"].([]any); len(with) != 2 || len(n.Links) != 2 {
				t.Errorf("%s: with %v, links %v", e.Path, n.Props["with"], n.Links)
			}
		}
	}
	if outside != 3 || meetings != 4 {
		t.Errorf("%d records outside CRM, %d meetings", outside, meetings)
	}
	ada, _ := v.Read("CRM/People/Ada Brook.md")
	if !slices.ContainsFunc(ada.Backlinks, func(r Ref) bool { return r.Path == "Meetings/Harbour menu review.md" }) {
		t.Errorf("backlinks of Ada: %+v", ada.Backlinks)
	}
}

// node demo/crm-vault.mjs writes the vault with its dates moved, and only to an empty folder.
func TestCRMSampleVaultScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("this test runs demo/crm-vault.mjs with Node.js, which the web UI build needs too: %v", err)
	}
	script := filepath.Join("..", "..", "..", "demo", "crm-vault.mjs")
	run := func(args ...string) (string, error) {
		b, err := exec.Command(node, append([]string{script}, args...)...).CombinedOutput()
		return string(b), err
	}
	out := filepath.Join(t.TempDir(), "new", "vault")
	if b, err := run(out, "--today", "2028-02-29"); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	v, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	v.now = atNoon(t, "2028-02-29")
	demo := demoVault(t)
	for _, b := range demo.Bases() {
		for _, vw := range b.Views {
			want, got := runView(t, demo, b.Name, vw.Name), runView(t, v, b.Name, vw.Name)
			if !reflect.DeepEqual(paths(want), paths(got)) {
				t.Errorf("%s, %s:\n got %q\nwant %q", b.Name, vw.Name, paths(got), paths(want))
			}
		}
	}
	ada, err := v.Read("CRM/People/Ada Brook.md")
	if err != nil || ada.Props["last_contact"] != "2028-02-23" || !strings.Contains(ada.Content, "\n- 2028-02-23 Agreed") {
		t.Errorf("%v\n%s", err, ada.Content)
	}
	if n, _ := v.Read("CRM/Follow-ups/Send the poster sizes.md"); n.Props["due"] != "2028-02-29T15:30" {
		t.Errorf("due %v", n.Props["due"])
	}

	full := t.TempDir()
	if err := os.WriteFile(filepath.Join(full, "mine.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := run(full); err == nil {
		t.Errorf("a folder that isn't empty: %s", b)
	}
	if e, _ := os.ReadDir(full); len(e) != 1 {
		t.Errorf("%d entries in the refused folder", len(e))
	}
	missing := filepath.Join(full, "x")
	for _, args := range [][]string{{}, {missing, "--today", "2027-02-30"}, {missing, "--today"}, {missing, "--other"}} {
		if b, err := run(args...); err == nil {
			t.Errorf("%q: %s", args, b)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("a refused call wrote: %v", err)
	}
}

func TestFieldDefaults(t *testing.T) {
	v := open(t)
	db, err := v.CreateDB("T", Schema{Name: "T", Fields: []Field{
		{Name: "status", Type: FSelect, Options: []string{"open", "done"}, Default: "  open "},
		{Name: "count", Type: FNumber, Default: "3"}, {Name: "labels", Type: FMulti, Default: "a, b"}, {Name: "note", Type: FText}}})
	if err != nil || db.Fields[0].Default != "open" {
		t.Fatalf("%+v %v", db, err)
	}
	add := func(props map[string]any) map[string]any {
		t.Helper()
		n, err := v.AddRow("T", "Row", props, "")
		if err != nil {
			t.Fatal(err)
		}
		return n.Props
	}
	if p := add(nil); !reflect.DeepEqual(p, map[string]any{"status": "open", "count": 3.0, "labels": []any{"a", "b"}}) {
		t.Errorf("defaults: %#v", p)
	}
	if p := add(map[string]any{"STATUS": "done", "Count": nil, "labels": []any{}}); !reflect.DeepEqual(p, map[string]any{"status": "done", "labels": []any{}}) {
		t.Errorf("named: %#v", p)
	}

	if _, _, err := v.SetupCRM(ByUser); err != nil {
		t.Fatal(err)
	}
	row := func(base, view string, props map[string]any) Note {
		t.Helper()
		vw, _ := json.Marshal(view)
		n, err := v.AddBaseRow(BaseRowReq{Path: "CRM/" + base + "/" + base + ".base", View: vw, Title: "New", Props: props}, ByUser)
		if err != nil || path.Dir(n.Path) != "CRM/"+base {
			t.Fatalf("%s: %v", n.Path, err)
		}
		return n
	}
	if p := row("Deals", "All deals", map[string]any{"value": "12"}).Props; !reflect.DeepEqual(p, map[string]any{"type": "deal", "stage": "lead", "value": 12.0}) {
		t.Errorf("deal: %#v", p)
	}
	if p := row("Follow-ups", "Done", nil).Props; p["status"] != "done" || p["type"] != "follow-up" { // the filter names it
		t.Errorf("done view: %#v", p)
	}
	if p := row("Follow-ups", "Open", map[string]any{"Status": nil}).Props; !reflect.DeepEqual(p, map[string]any{"type": "follow-up"}) {
		t.Errorf("status sent empty: %#v", p)
	}
	if n, err := v.AddRow("CRM/People", "Ada", map[string]any{"phone": "+15550100"}, ""); err != nil || n.Content != "---\nphone: \"+15550100\"\ntype: person\n---\n" {
		t.Errorf("%q %v", n.Content, err)
	}
}

func TestPhoneLikeScalars(t *testing.T) {
	for src, want := range map[string]any{"+15550100": "+15550100", "0555010": "0555010", "00": "00", "+3": "+3", "0": 0.0, "0.5": 0.5,
		"-4": -4.0, "10": 10.0, `"[[Acme]]" # the shop`: "[[Acme]]", `'it''s' # x`: "it's", "a # b": "a", "+1 555 0100": "+1 555 0100"} {
		if got := scalar(src); got != want {
			t.Errorf("scalar(%s) = %#v, want %#v", src, got, want)
		}
	}
	for s, want := range map[string]string{"+15550100": `"+15550100"`, "0555010": `"0555010"`, "+1 555 0100": "+1 555 0100", "[[R & D]]": `"[[R & D]]"`} {
		if got := yamlScalar(s); got != want {
			t.Errorf("yamlScalar(%s) = %s, want %s", s, got, want)
		}
	}
	if out := WriteYAML(YMap{{"a", "0555010"}, {"b", "+3"}}); out != "a: '0555010'\nb: '+3'\n" {
		t.Errorf("base: %q", out)
	}
	// numbers compare as before
	if compare("+15", 15.0) != 0 || compare("007", 8.0) >= 0 {
		t.Error("numeric text no longer compares as a number")
	}
}

func TestSetPropsKeepsTheNote(t *testing.T) {
	for _, c := range [][3]string{
		{"---\r\nStatus: open\r\nx: 1.10\r\n---\r\nText\r\n", "---\r\nStatus: done\r\nx: 1.10\r\n---\r\nText\r\n", "Windows line ends, the note's spelling"},
		{"\ufeff---\nstatus: open\n---\nText\n", "\ufeff---\nstatus: done\n---\nText\n", "byte order mark"},
		{"\ufeffText\n", "\ufeff---\nstatus: done\n---\nText\n", "byte order mark, no front matter"},
	} {
		if got := SetProps(c[0], map[string]any{"status": "done"}); got != c[1] {
			t.Errorf("%s: %q", c[2], got)
		}
	}
	if got := SetProps("---\nStatus: open\na: 1\n---\n", map[string]any{"status": nil}); got != "---\na: 1\n---\n" {
		t.Errorf("removed in another case: %q", got)
	}
}

func TestKanbanGroups(t *testing.T) {
	v := basesVault(t)
	run := func(view string) []string {
		t.Helper()
		r, err := v.QueryBase(BaseQuery{Base: json.RawMessage(strconv.Quote("filters: '!file.name.startsWith(\"_\")'\nviews:\n  - name: K\n" + view))})
		if err != nil || len(r.Errors) > 0 {
			t.Fatalf("%v %+v", err, r.Errors)
		}
		var out []string
		for _, g := range r.Groups {
			out = append(out, g.Key+":"+strconv.Itoa(len(g.Rows)))
		}
		return out
	}
	inFolder := "    filters: 'file.inFolder(\"Databases/Tasks\")'\n    groupBy: {property: note.status, direction: ASC}\n"
	for view, want := range map[string][]string{
		"    type: kanban\n" + inFolder:                                      {"todo:1", "doing:1", "done:1", ":1"},
		"    type: kanban\n    groupOrder: [done, null, later]\n" + inFolder: {"done:1", "todo:1", "doing:1", ":1"},
		"    type: table\n    groupOrder: [doing]\n" + inFolder:              {"doing:1", "todo:1", "done:1", ":1"},
		// no database, so no options: the order names the columns
		"    type: kanban\n    groupOrder: [later, done]\n    groupBy: status\n": {"later:0", "done:1", "doing:1", "todo:2", ":1"},
	} {
		if got := run(view); !reflect.DeepEqual(got, want) {
			t.Errorf("%s got %q, want %q", view, got, want)
		}
	}
	if _, err := v.UpdateRow("Databases/Tasks/C.md", map[string]any{"status": "todo"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := run("    type: kanban\n" + inFolder); !reflect.DeepEqual(got, []string{"todo:2", "doing:1", "done:0", ":1"}) {
		t.Errorf("an empty option: %q", got)
	}
}
