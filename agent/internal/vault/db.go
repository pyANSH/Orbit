// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Databases (Notion style, stored Obsidian style): a database is a folder holding _database.json (its name and
// fields); each row is a note directly in that folder, its fields are the note's properties and its page is the
// note's body. Agents and people query them by field values.

const SchemaFile = "_database.json"

// Field types.
const (
	FText     = "text"
	FNumber   = "number"
	FDate     = "date"
	FCheckbox = "checkbox"
	FSelect   = "select"
	FMulti    = "multi" // a list of values (tags, people…)
	FURL      = "url"
)

var fieldTypes = []string{FText, FNumber, FDate, FCheckbox, FSelect, FMulti, FURL}

// Field is one column of a database.
type Field struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Options []string `json:"options,omitempty"` // select / multi: the known values
	Default string   `json:"default,omitempty"` // what a new row gets when it doesn't name the field
}

// Schema is a database's _database.json.
type Schema struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Fields      []Field `json:"fields"`
}

// DB is a database as listed.
type DB struct {
	Path string `json:"path"` // its folder
	Schema
	Rows int `json:"rows"`
}

// Row is one row of a query.
type Row struct {
	Path  string         `json:"path"`
	Title string         `json:"title"`
	Props map[string]any `json:"props"`
	Mtime int64          `json:"mtime"`
	Hash  string         `json:"hash"`
}

// Filter is one condition: op is eq, ne, gt, gte, lt, lte, contains, in, exists or empty. Field may be a
// property, or title / path / mtime.
type Filter struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value,omitempty"`
}

// Sort orders rows by a field.
type Sort struct {
	Field string `json:"field"`
	Desc  bool   `json:"desc,omitempty"`
}

// Query selects rows of a database (or of any folder of notes).
type Query struct {
	Where []Filter `json:"where,omitempty"`
	Sort  []Sort   `json:"sort,omitempty"`
	Limit int      `json:"limit,omitempty"`
	Text  string   `json:"text,omitempty"` // also: these words appear in the row (title, fields, page)
}

func cleanSchema(s Schema) (Schema, error) {
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	if s.Name == "" || len(s.Name) > 100 {
		return s, errors.New("a database needs a name (up to 100 characters)")
	}
	if len(s.Fields) > 50 {
		return s, errors.New("at most 50 fields")
	}
	seen := map[string]bool{}
	out := make([]Field, 0, len(s.Fields))
	for _, f := range s.Fields {
		f.Name = strings.TrimSpace(f.Name)
		f.Type = strings.ToLower(strings.TrimSpace(f.Type))
		if f.Type == "" {
			f.Type = FText
		}
		switch f.Type {
		case "string", "rich_text":
			f.Type = FText
		case "bool", "boolean":
			f.Type = FCheckbox
		case "multi_select", "multiselect", "list", "tags":
			f.Type = FMulti
		case "datetime":
			f.Type = FDate
		}
		lk := strings.ToLower(f.Name)
		switch {
		case f.Name == "" || len(f.Name) > 60:
			return s, errors.New("every field needs a name (up to 60 characters)")
		case lk == "title" || lk == "path" || lk == "mtime":
			return s, fmt.Errorf("%q is built in: every row has a title, path and mtime", f.Name)
		case seen[lk]:
			return s, fmt.Errorf("two fields are called %q", f.Name)
		case !slices.Contains(fieldTypes, f.Type):
			return s, fmt.Errorf("field %q: type must be one of %s", f.Name, strings.Join(fieldTypes, ", "))
		}
		seen[lk] = true
		var opts []string
		for _, o := range f.Options {
			if o = strings.TrimSpace(o); o != "" && !slices.Contains(opts, o) && len(opts) < 100 {
				opts = append(opts, o)
			}
		}
		f.Options = opts
		f.Default = strings.TrimSpace(f.Default)
		out = append(out, f)
	}
	s.Fields = out
	return s, nil
}

// CreateDB makes folder p a database (creating the folder), or updates its schema.
func (v *Vault) CreateDB(p string, s Schema) (DB, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return DB{}, ErrBadPath
	}
	if s, err = cleanSchema(s); err != nil {
		return DB{}, err
	}
	// A caller that doesn't know defaults (an agent, an older app) must not drop them: CRM rows need theirs.
	if old, err := v.DB(p); err == nil {
		for i, f := range s.Fields {
			if o := old.field(f.Name); f.Default == "" && o != nil && o.Type == f.Type && (len(f.Options) == 0 || slices.Contains(f.Options, o.Default)) {
				s.Fields[i].Default = o.Default
			}
		}
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	if _, err := v.PutFile(p+"/"+SchemaFile, bytes.NewReader(append(b, '\n')), false); err != nil {
		return DB{}, err
	}
	return v.DB(p)
}

// DB reads one database.
func (v *Vault) DB(p string) (DB, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return DB{}, ErrBadPath
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	return v.dbLocked(p)
}

func (v *Vault) dbLocked(p string) (DB, error) {
	it := v.lookup(p + "/" + SchemaFile)
	if it == nil || it.dir {
		return DB{}, ErrNotFound
	}
	p = path.Dir(it.path)
	fp, err := v.abs(it.path)
	if err != nil {
		return DB{}, err
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return DB{}, ErrNotFound
	}
	var s Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return DB{}, fmt.Errorf("%s: %v", it.path, err)
	}
	if s.Name == "" {
		s.Name = path.Base(p)
	}
	if s.Fields == nil {
		s.Fields = []Field{}
	}
	d := DB{Path: p, Schema: s}
	for k, x := range v.items {
		if x.doc != nil && path.Dir(k) == p && !strings.HasPrefix(path.Base(k), "_") {
			d.Rows++
		}
	}
	return d, nil
}

// DBs lists every database in the vault.
func (v *Vault) DBs() []DB {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	out := []DB{}
	for k, it := range v.items {
		if !it.dir && path.Base(k) == SchemaFile {
			if d, err := v.dbLocked(path.Dir(k)); err == nil {
				out = append(out, d)
			}
		}
	}
	slices.SortFunc(out, func(a, b DB) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// QueryDB returns the rows of folder p (a database, or any folder of notes) that match q.
func (v *Vault) QueryDB(p string, q Query) ([]Row, error) {
	p, err := CleanPath(p)
	if err != nil {
		return nil, ErrBadPath
	}
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 100
	}
	for _, f := range q.Where {
		switch f.Op {
		case "eq", "ne", "gt", "gte", "lt", "lte", "contains", "in", "exists", "empty":
		case "":
			return nil, fmt.Errorf("filter on %q needs an op", f.Field)
		default:
			return nil, fmt.Errorf("unknown op %q (eq, ne, gt, gte, lt, lte, contains, in, exists, empty)", f.Op)
		}
	}
	tq := parseQuery(q.Text)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	if p != "" {
		if it := v.lookup(p); it == nil || !it.dir {
			return nil, ErrNotFound
		} else {
			p = it.path
		}
	}
	var rows []Row
	for k, it := range v.items {
		dir := path.Dir(k)
		if dir == "." {
			dir = ""
		}
		if it.doc == nil || dir != p || strings.HasPrefix(path.Base(k), "_") {
			continue
		}
		r := Row{Path: k, Title: it.doc.title, Props: it.doc.fm.asMap(), Mtime: it.mtime.UnixMilli(), Hash: it.hash}
		if !matchAll(r, q.Where) {
			continue
		}
		if len(tq.terms) > 0 || len(tq.phrases) > 0 {
			text := strings.ToLower(it.doc.title + "\n" + it.doc.body + "\n" + propText(r.Props))
			okText := true
			for _, t := range tq.terms {
				if !strings.Contains(text, t) {
					okText = false
				}
			}
			for _, ph := range tq.phrases {
				if !strings.Contains(text, ph) {
					okText = false
				}
			}
			if !okText {
				continue
			}
		}
		rows = append(rows, r)
	}
	sorts := q.Sort
	if len(sorts) == 0 {
		sorts = []Sort{{Field: "mtime", Desc: true}}
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		for _, s := range sorts {
			c := compare(fieldOf(a, s.Field), fieldOf(b, s.Field))
			if s.Desc {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	return nonNil(rows), nil
}

func propText(m map[string]any) string {
	var b strings.Builder
	for _, v := range m {
		b.WriteString(fmt.Sprint(v))
		b.WriteByte(' ')
	}
	return b.String()
}

func fieldOf(r Row, f string) any {
	switch strings.ToLower(f) {
	case "title":
		return r.Title
	case "path":
		return r.Path
	case "mtime":
		return float64(r.Mtime)
	}
	if v, ok := r.Props[f]; ok {
		return v
	}
	for k, v := range r.Props { // field names are case-insensitive
		if strings.EqualFold(k, f) {
			return v
		}
	}
	return nil
}

func matchAll(r Row, fs []Filter) bool {
	for _, f := range fs {
		if !match(fieldOf(r, f.Field), f) {
			return false
		}
	}
	return true
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []any:
		return len(x) == 0
	}
	return false
}

func match(v any, f Filter) bool {
	switch f.Op {
	case "exists":
		return !isEmpty(v)
	case "empty":
		return isEmpty(v)
	case "contains":
		want := strings.ToLower(fmt.Sprint(f.Value))
		if l, ok := v.([]any); ok {
			for _, it := range l {
				if strings.EqualFold(fmt.Sprint(it), want) {
					return true
				}
			}
			return false
		}
		return v != nil && strings.Contains(strings.ToLower(fmt.Sprint(v)), want)
	case "in":
		opts, ok := f.Value.([]any)
		if !ok {
			return false
		}
		for _, o := range opts {
			if equal(v, o) {
				return true
			}
		}
		return false
	case "eq":
		return equal(v, f.Value)
	case "ne":
		return !equal(v, f.Value)
	}
	if v == nil {
		return false
	}
	c := compare(v, f.Value)
	switch f.Op {
	case "gt":
		return c > 0
	case "gte":
		return c >= 0
	case "lt":
		return c < 0
	case "lte":
		return c <= 0
	}
	return false
}

func equal(a, b any) bool {
	if l, ok := a.([]any); ok { // a list equals a value it holds
		for _, it := range l {
			if equal(it, b) {
				return true
			}
		}
		return false
	}
	if a == nil || b == nil {
		return isEmpty(a) && isEmpty(b)
	}
	return compare(a, b) == 0
}

// compare orders values: numbers numerically (numeric strings too), booleans false < true, dates and the rest
// as case-insensitive text; nil sorts last.
func compare(a, b any) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	if fa, ok := num(a); ok {
		if fb, ok := num(b); ok {
			switch {
			case fa < fb:
				return -1
			case fa > fb:
				return 1
			}
			return 0
		}
	}
	if ba, ok := a.(bool); ok {
		bb, ok := b.(bool)
		if !ok {
			bb = strings.EqualFold(fmt.Sprint(b), "true")
		}
		switch {
		case ba == bb:
			return 0
		case !ba:
			return -1
		}
		return 1
	}
	return strings.Compare(strings.ToLower(fmt.Sprint(a)), strings.ToLower(fmt.Sprint(b)))
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		if looksNumeric(strings.TrimSpace(x)) {
			f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			return f, err == nil
		}
	}
	return 0, false
}

// coerce converts a value to a field's type where it can.
func coerce(f *Field, v any) any {
	if v == nil {
		return nil
	}
	switch f.Type {
	case FNumber:
		if n, ok := num(v); ok {
			return n
		}
	case FCheckbox:
		switch x := v.(type) {
		case bool:
			return x
		case string:
			return strings.EqualFold(x, "true") || x == "1" || strings.EqualFold(x, "yes")
		case float64:
			return x != 0
		}
	case FMulti:
		switch x := v.(type) {
		case []any:
			return normalizeValue(x)
		case []string:
			return normalizeValue(x)
		case string:
			var out []any
			for _, s := range strings.Split(x, ",") {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
	case FDate:
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
				if t, err := time.Parse(layout, s); err == nil {
					if layout == "2006-01-02" {
						return t.Format("2006-01-02")
					}
					return t.Format("2006-01-02T15:04")
				}
			}
			return s
		}
	case FText, FSelect, FURL:
		if s, ok := v.(string); ok {
			return s
		}
		if _, isList := v.([]any); !isList {
			return fmt.Sprint(normalizeValue(v))
		}
	}
	return normalizeValue(v)
}

func (s *Schema) field(name string) *Field {
	for i := range s.Fields {
		if strings.EqualFold(s.Fields[i].Name, name) {
			return &s.Fields[i]
		}
	}
	return nil
}

// AddRow creates a row (a note named after title) in database p. Property names follow the schema's spelling;
// unknown properties are kept too, and fields it doesn't name get their default.
func (v *Vault) AddRow(p, title string, props map[string]any, body string) (Note, error) {
	d, err := v.DB(p)
	if err != nil {
		return Note{}, err
	}
	name, err := v.FreeName(d.Path + "/" + SafeName(title) + ".md")
	if err != nil {
		return Note{}, err
	}
	content := SetProps("", d.Schema.withDefaults(props))
	if body = strings.TrimSpace(body); body != "" {
		content += "\n" + body + "\n"
	}
	return v.Write(name, content, IfNew)
}

func (s *Schema) coerceAll(props map[string]any) map[string]any {
	out := make(map[string]any, len(props))
	for k, val := range props {
		if f := s.field(k); f != nil {
			out[f.Name] = coerce(f, val)
		} else {
			out[k] = val
		}
	}
	return out
}

// withDefaults is props for a new row: as the fields' types, plus the default of each field that props doesn't name.
// One named with no value (nil) stays empty.
func (s *Schema) withDefaults(props map[string]any) map[string]any {
	out := s.coerceAll(props)
	for i := range s.Fields {
		f := &s.Fields[i]
		if f.Default == "" {
			continue
		}
		if _, named := out[f.Name]; !named { // coerceAll gave every named field the schema's spelling
			out[f.Name] = coerce(f, f.Default)
		}
	}
	return out
}

// UpdateRow merges props into a note's properties (a nil value removes one) and, when body is non-nil, replaces
// its page. Works on any note; inside a database the values follow its fields' types.
func (v *Vault) UpdateRow(p string, props map[string]any, body *string, ifHash string) (Note, error) {
	return v.UpdateRowBy(p, props, body, ifHash, ByUser)
}

// UpdateRowBy is UpdateRow for a write from o: ByPeer keeps the replaced version in .trash.
func (v *Vault) UpdateRowBy(p string, props map[string]any, body *string, ifHash string, o Origin) (Note, error) {
	for range 5 {
		n, err := v.Read(p)
		if err != nil {
			return Note{}, err
		}
		if ifHash != "" && n.Hash != ifHash {
			return Note{}, ErrConflict
		}
		if d, err := v.DB(path.Dir(n.Path)); err == nil {
			props = d.Schema.coerceAll(props)
		}
		content := n.Content
		if body != nil {
			lines, _ := splitFrontMatter(content)
			fm := parseFrontMatter(lines)
			content = fm.render()
			if b := strings.TrimSpace(*body); b != "" {
				if content != "" {
					content += "\n"
				}
				content += b + "\n"
			}
		}
		if len(props) > 0 {
			content = SetProps(content, props)
		}
		n2, err := v.WriteBy(n.Path, content, n.Hash, o)
		if errors.Is(err, ErrConflict) && ifHash == "" {
			continue
		}
		return n2, err
	}
	return Note{}, ErrConflict
}
