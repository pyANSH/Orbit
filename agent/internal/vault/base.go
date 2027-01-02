// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Bases (docs/NOTES.md 9): Obsidian's .base files, YAML views over the vault's notes (filters, formulas, views).
// The file is edited as an ordered tree (yaml.go), so keys Orbit doesn't use stay as they were; queries evaluate
// its expressions (expr.go) over every note.

const (
	BaseExt          = ".base"
	baseLimit        = 500
	baseMaxLimit     = 5000
	baseMaxErrors    = 50
	baseDefaultOrder = 20 // properties shown when a view has no order
)

// BaseView names one view of a base.
type BaseView struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// BaseInfo is a base as listed.
type BaseInfo struct {
	Path  string     `json:"path"`
	Name  string     `json:"name"`
	Views []BaseView `json:"views"`
}

// BaseFile is a .base as read: the YAML as a tree (every key kept, in order).
type BaseFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Hash string `json:"hash"`
	Base YMap   `json:"base"`
}

// BaseQuery asks for the rows of one view. Base, inline, is a ```base block (YAML text or the tree as JSON);
// From is the note holding it (what `this` is). View is a name or an index.
type BaseQuery struct {
	Path  string          `json:"path,omitempty"`
	Base  json.RawMessage `json:"base,omitempty"`
	View  json.RawMessage `json:"view,omitempty"`
	Text  string          `json:"text,omitempty"`
	Limit int             `json:"limit,omitempty"`
	From  string          `json:"from,omitempty"`
}

// BaseColumn is one column of a view.
type BaseColumn struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Editable bool     `json:"editable"`
}

// BaseGroup is the rows (indexes into Rows) whose group-by value is Key ("" = none).
type BaseGroup struct {
	Key  string `json:"key"`
	Rows []int  `json:"rows"`
}

// BaseRow is a row: the note, and the value of each property the view uses, by property id.
type BaseRow struct {
	Row
	Values map[string]any `json:"values"`
}

// BaseError is an expression that couldn't be read or evaluated.
type BaseError struct {
	Expr  string `json:"expr"`
	Error string `json:"error"`
}

// BaseViewRef is the view a result is for. Date and Image: the calendar's date property, the cards' image.
type BaseViewRef struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Index int    `json:"index"`
	Date  string `json:"date,omitempty"`
	Image string `json:"image,omitempty"`
}

// BaseResult is what a query answers.
type BaseResult struct {
	View    BaseViewRef  `json:"view"`
	Views   []BaseView   `json:"views"`
	Columns []BaseColumn `json:"columns"`
	GroupBy string       `json:"groupBy,omitempty"`
	Groups  []BaseGroup  `json:"groups,omitempty"`
	Rows    []BaseRow    `json:"rows"`
	Total   int          `json:"total"`
	Errors  []BaseError  `json:"errors"`
}

func isBase(p string) bool { return strings.EqualFold(path.Ext(p), BaseExt) }

func baseName(p string) string { return strings.TrimSuffix(path.Base(p), path.Ext(p)) }

// ParseBase reads a .base file's YAML; it must be a map (an empty file is an empty base).
func ParseBase(src string) (YMap, error) {
	t, err := ParseYAML(src)
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case YMap:
		return x, nil
	case nil:
		return YMap{}, nil
	}
	return nil, errors.New("a .base file is a YAML map (filters, formulas, properties, views)")
}

func checkBase(b YMap) error {
	if v, ok := b.Get("views"); ok && v != nil {
		l, isList := v.([]any)
		if !isList {
			return errors.New("views must be a list")
		}
		for _, it := range l {
			if _, isMap := it.(YMap); !isMap {
				return errors.New("each view must be a map (type, name…)")
			}
		}
	}
	if v, ok := b.Get("formulas"); ok && v != nil {
		if _, isMap := v.(YMap); !isMap {
			return errors.New("formulas must be a map of name: expression")
		}
	}
	return nil
}

// baseViews lists b's views (name and type); a base without views has one table.
func baseViews(b YMap) []BaseView {
	var out []BaseView
	l, _ := b.Get("views")
	ls, _ := l.([]any)
	for i, it := range ls {
		m, _ := it.(YMap)
		vw := BaseView{Name: m.Str("name"), Type: m.Str("type")}
		if vw.Type == "" {
			vw.Type = "table"
		}
		if vw.Name == "" {
			vw.Name = fmt.Sprintf("View %d", i+1)
		}
		out = append(out, vw)
	}
	if len(out) == 0 {
		out = []BaseView{{Name: "Table", Type: "table"}}
	}
	return out
}

// Bases lists every .base in the vault, by path.
func (v *Vault) Bases() []BaseInfo {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	out := []BaseInfo{}
	for k, it := range v.items {
		if it.dir || !isBase(k) {
			continue
		}
		bi := BaseInfo{Path: k, Name: baseName(k), Views: []BaseView{}}
		if b, _, err := v.readBaseLocked(it); err == nil {
			bi.Views = baseViews(b)
		}
		out = append(out, bi)
	}
	slices.SortFunc(out, func(a, b BaseInfo) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return out
}

func (v *Vault) readBaseLocked(it *item) (YMap, string, error) {
	if it.size > MaxNote {
		return nil, "", ErrTooBig
	}
	fp, err := v.abs(it.path)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(fp)
	if err != nil {
		return nil, "", ErrNotFound
	}
	h := hashBytes(raw)
	if h != it.hash {
		it.hash = h
	}
	b, err := ParseBase(string(raw))
	if err != nil {
		return nil, h, fmt.Errorf("%s: %w", it.path, err)
	}
	return b, h, nil
}

// ReadBase reads a .base file.
func (v *Vault) ReadBase(p string) (BaseFile, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" || !isBase(p) {
		return BaseFile{}, ErrBadPath
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	it := v.lookup(p)
	if it == nil {
		return BaseFile{}, ErrNotFound
	}
	if it.dir {
		return BaseFile{}, ErrIsDir
	}
	b, h, err := v.readBaseLocked(it)
	if err != nil {
		return BaseFile{}, err
	}
	return BaseFile{Path: it.path, Name: baseName(it.path), Hash: h, Base: b}, nil
}

// WriteBase writes b as p's YAML. ifHash as for Write: "" overwrites, IfNew must not exist, else the hash read.
func (v *Vault) WriteBase(p string, b YMap, ifHash string, o Origin) (BaseFile, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" || !isBase(p) {
		return BaseFile{}, ErrBadPath
	}
	if b == nil {
		b = YMap{}
	}
	if err := checkBase(b); err != nil {
		return BaseFile{}, err
	}
	content := WriteYAML(b)
	if len(b) == 0 {
		content = ""
	}
	if len(content) > MaxNote {
		return BaseFile{}, ErrTooBig
	}
	if !utf8.ValidString(content) {
		return BaseFile{}, fmt.Errorf("%w: not UTF-8 text", ErrBadPath)
	}
	v.mu.Lock()
	if v.refusedLocked(o, p) {
		v.mu.Unlock()
		return BaseFile{}, ErrRefused
	}
	v.refresh()
	if it := v.lookup(p); it != nil {
		if it.dir {
			v.mu.Unlock()
			return BaseFile{}, ErrIsDir
		}
		p = it.path
		switch {
		case ifHash == IfNew:
			v.mu.Unlock()
			return BaseFile{}, ErrExists
		case ifHash != "" && ifHash != v.hashOf(it):
			v.mu.Unlock()
			return BaseFile{}, ErrConflict
		}
	} else if ifHash != "" && ifHash != IfNew {
		v.mu.Unlock()
		return BaseFile{}, ErrConflict
	}
	undo, err := v.keepLocked(o, v.lookup(p), hashBytes([]byte(content)))
	if err == nil {
		if err = v.writeLocked(p, strings.NewReader(content), time.Time{}); err != nil {
			undo()
		} else {
			v.markLocked(o, p)
		}
	}
	v.mu.Unlock()
	if err != nil {
		return BaseFile{}, err
	}
	v.wrote(p)
	return v.ReadBase(p)
}

// ---- filters ----------------------------------------------------------------------------------------------

// filterNode is a compiled filter: an expression, or and / or / not of filters.
type filterNode struct {
	op   string // expr, and, or, not, const
	e    *Expr
	val  bool
	kids []*filterNode
}

// baseCtx is what a query needs to compile and evaluate one base.
type baseCtx struct {
	errs     []BaseError
	seen     map[string]bool
	compiled map[string]*Expr
}

func (c *baseCtx) fail(src string, err error) {
	k := src + "\x00" + err.Error()
	if c.seen[k] || len(c.errs) >= baseMaxErrors {
		return
	}
	c.seen[k] = true
	c.errs = append(c.errs, BaseError{Expr: src, Error: err.Error()})
}

func (c *baseCtx) parse(src string) *Expr {
	if e, ok := c.compiled[src]; ok {
		return e
	}
	e, err := ParseExpr(src)
	if err != nil {
		c.fail(src, err)
	}
	c.compiled[src] = e
	return e
}

func (c *baseCtx) filter(v any, depth int) *filterNode {
	if depth > 32 {
		c.fail("filters", errors.New("filters nested too deep"))
		return &filterNode{op: "const"}
	}
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		return &filterNode{op: "const", val: x}
	case string:
		e := c.parse(x)
		if e == nil {
			return &filterNode{op: "const"}
		}
		return &filterNode{op: "expr", e: e}
	case []any: // a bare list: all of them
		n := &filterNode{op: "and"}
		for _, it := range x {
			if k := c.filter(it, depth+1); k != nil {
				n.kids = append(n.kids, k)
			}
		}
		return n
	case YMap:
		n := &filterNode{op: "and"}
		for _, p := range x {
			var k *filterNode
			switch p.Key {
			case "and", "or", "not":
				k = &filterNode{op: p.Key}
				items, ok := p.Val.([]any)
				if !ok && p.Val != nil {
					items = []any{p.Val}
				}
				for _, it := range items {
					if kk := c.filter(it, depth+1); kk != nil {
						k.kids = append(k.kids, kk)
					}
				}
			default:
				c.fail(p.Key, fmt.Errorf("unknown filter %q (and, or, not)", p.Key))
				k = &filterNode{op: "const"}
			}
			n.kids = append(n.kids, k)
		}
		if len(n.kids) == 1 {
			return n.kids[0]
		}
		return n
	}
	c.fail(fmt.Sprint(v), errors.New("a filter is an expression, or and / or / not of filters"))
	return &filterNode{op: "const"}
}

func (c *baseCtx) test(n *filterNode, env *exprEnv) bool {
	if n == nil {
		return true
	}
	switch n.op {
	case "const":
		return n.val
	case "expr":
		ok, err := testExpr(n.e, env)
		if err != nil {
			c.fail(n.e.Src, err)
			return false
		}
		return ok
	case "and":
		for _, k := range n.kids {
			if !c.test(k, env) {
				return false
			}
		}
		return true
	case "or":
		for _, k := range n.kids {
			if c.test(k, env) {
				return true
			}
		}
		return false
	case "not": // none of them
		for _, k := range n.kids {
			if c.test(k, env) {
				return false
			}
		}
		return true
	}
	return false
}

// andExprs: the expressions of f that must all hold (top level and nested and lists; or / not skipped).
func andExprs(f any, out *[]string, depth int) {
	if depth > 32 {
		return
	}
	switch x := f.(type) {
	case string:
		*out = append(*out, x)
	case []any:
		for _, it := range x {
			andExprs(it, out, depth+1)
		}
	case YMap:
		if a, ok := x.Get("and"); ok {
			if l, ok := a.([]any); ok {
				for _, it := range l {
					andExprs(it, out, depth+1)
				}
			} else {
				andExprs(a, out, depth+1)
			}
		}
	}
}

// ---- views ------------------------------------------------------------------------------------------------

// pickView finds the view raw names (a name or an index; empty: the first). A base without views has a table.
func pickView(b YMap, raw json.RawMessage) (YMap, int, error) {
	l, _ := b.Get("views")
	ls, _ := l.([]any)
	idx := -1
	s := strings.TrimSpace(string(raw))
	switch {
	case s == "" || s == "null" || s == `""`:
		idx = 0
	case s[0] == '"':
		var name string
		_ = json.Unmarshal(raw, &name)
		for i, it := range ls {
			if m, _ := it.(YMap); m.Str("name") == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			for i, it := range ls {
				if m, _ := it.(YMap); strings.EqualFold(m.Str("name"), name) {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			if n, err := strconv.Atoi(name); err == nil {
				idx = n
			}
		}
		if idx < 0 {
			return nil, 0, fmt.Errorf("no view named %q", name)
		}
	default:
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, 0, errors.New("view is a name or an index")
		}
		idx = n
	}
	if len(ls) == 0 && idx == 0 {
		return YMap{{"type", "table"}, {"name", "Table"}}, 0, nil
	}
	if idx < 0 || idx >= len(ls) {
		return nil, 0, fmt.Errorf("no view %d (the base has %d)", idx, len(ls))
	}
	m, _ := ls[idx].(YMap)
	return m, idx, nil
}

// propID normalises a property id: note.x → x; file.x and formula.x stay.
func propID(id string) string {
	id = strings.TrimSpace(id)
	return strings.TrimPrefix(id, "note.")
}

func strList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		if strings.TrimSpace(x) != "" {
			out = append(out, strings.TrimSpace(x))
		}
	}
	return out
}

type baseSort struct {
	id   string
	desc bool
}

func viewSorts(view YMap) []baseSort {
	var out []baseSort
	sv, _ := view.Get("sort")
	l, _ := sv.([]any)
	for _, it := range l {
		switch x := it.(type) {
		case YMap:
			if id := x.Str("property"); id != "" {
				out = append(out, baseSort{id, strings.EqualFold(x.Str("direction"), "desc")})
			}
		case string:
			out = append(out, baseSort{x, false})
		}
	}
	return out
}

// isBoard: a view of columns by a property. kanban is Obsidian's own (1.14 and later), board is Orbit's.
func isBoard(typ string) bool { return typ == "board" || typ == "kanban" }

// groupOrder is a view's groupOrder: the groups that come first, in order ("" for null, the notes without a value).
func groupOrder(view YMap) []string {
	v, _ := view.Get("groupOrder")
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, it := range l {
		out = append(out, strings.TrimSpace(toText(it)))
	}
	return out
}

func viewGroup(view YMap) (string, bool) {
	g, _ := view.Get("groupBy")
	switch x := g.(type) {
	case YMap:
		return x.Str("property"), strings.EqualFold(x.Str("direction"), "desc")
	case string:
		return x, false
	}
	return "", false
}

// ---- property types ---------------------------------------------------------------------------------------

// obsidianTypes reads .obsidian/types.json: property (lower case) → Orbit field type.
func (v *Vault) obsidianTypes() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(v.root, ".obsidian", "types.json"))
	if err != nil || len(b) > 1<<20 {
		return out
	}
	var t struct {
		Types map[string]string `json:"types"`
	}
	if json.Unmarshal(b, &t) != nil {
		return out
	}
	for k, ty := range t.Types {
		var f string
		switch strings.ToLower(ty) {
		case "text":
			f = FText
		case "number":
			f = FNumber
		case "date", "datetime":
			f = FDate
		case "checkbox":
			f = FCheckbox
		case "multitext", "tags", "aliases":
			f = FMulti
		default:
			continue
		}
		out[strings.ToLower(k)] = f
	}
	return out
}

func fileColumn(id string) (name, typ string, ok bool) {
	switch strings.TrimPrefix(id, "file.") {
	case "name":
		return "Name", FText, true
	case "basename":
		return "Name", FText, true
	case "path":
		return "Path", FText, true
	case "folder":
		return "Folder", FText, true
	case "ext":
		return "Extension", FText, true
	case "mtime":
		return "Modified", FDate, true
	case "ctime":
		return "Created", FDate, true
	case "size":
		return "Size", FNumber, true
	case "tags":
		return "Tags", FMulti, true
	case "links":
		return "Links", FMulti, true
	}
	return "", "", false
}

func inferType(vals []any) string {
	t := ""
	for _, v := range vals {
		var k string
		switch x := v.(type) {
		case nil:
			continue
		case bool:
			k = FCheckbox
		case float64:
			k = FNumber
		case []any:
			k = FMulti
		case string:
			if strings.TrimSpace(x) == "" {
				continue
			}
			if _, ok := coerce(&Field{Type: FDate}, x).(string); ok && looksDate(x) {
				k = FDate
			} else {
				k = FText
			}
		default:
			k = FText
		}
		if t == "" {
			t = k
		} else if t != k {
			return FText
		}
	}
	if t == "" {
		return FText
	}
	return t
}

func looksDate(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	_, err := time.Parse("2006-01-02", s[:10])
	return err == nil
}

// ---- query ------------------------------------------------------------------------------------------------

// loadBase is the base a query or a new row is about: the file at q.Path, or q.Base inline.
func (v *Vault) loadBase(q BaseQuery) (YMap, string, error) {
	if len(bytes.TrimSpace(q.Base)) > 0 && string(bytes.TrimSpace(q.Base)) != "null" {
		raw := bytes.TrimSpace(q.Base)
		if len(raw) > MaxNote {
			return nil, "", ErrTooBig
		}
		if raw[0] == '"' {
			var src string
			if err := json.Unmarshal(raw, &src); err != nil {
				return nil, "", err
			}
			b, err := ParseBase(src)
			return b, "", err
		}
		t, err := JSONTree(raw)
		if err != nil {
			return nil, "", err
		}
		b, ok := t.(YMap)
		if !ok {
			return nil, "", errors.New("base must be an object or YAML text")
		}
		return b, "", nil
	}
	if strings.TrimSpace(q.Path) == "" {
		return nil, "", errors.New("path (a .base file) or base is required")
	}
	f, err := v.ReadBase(q.Path)
	if err != nil {
		return nil, "", err
	}
	return f.Base, f.Path, nil
}

// fileOf is what expressions read of a note (v.mu held).
func fileOf(it *item) *rowFile {
	dir := path.Dir(it.path)
	if dir == "." {
		dir = ""
	}
	f := &rowFile{path: it.path, name: path.Base(it.path), folder: dir, ext: strings.TrimPrefix(path.Ext(it.path), "."),
		mtime: it.mtime, ctime: it.mtime, size: it.size}
	if it.doc != nil {
		f.tags, f.links, f.props = it.doc.tags, it.doc.links, it.doc.fm.asMap()
	}
	return f
}

// QueryBase runs one view of a base over every note of the vault.
func (v *Vault) QueryBase(q BaseQuery) (BaseResult, error) {
	b, basePath, err := v.loadBase(q)
	if err != nil {
		return BaseResult{}, err
	}
	if err := checkBase(b); err != nil {
		return BaseResult{}, err
	}
	view, idx, err := pickView(b, q.View)
	if err != nil {
		return BaseResult{}, err
	}
	views := baseViews(b)
	res := BaseResult{Views: views, View: BaseViewRef{Name: views[min(idx, len(views)-1)].Name, Type: views[min(idx, len(views)-1)].Type,
		Index: idx, Date: propID(view.Str("date")), Image: propID(view.Str("image"))}}
	c := &baseCtx{seen: map[string]bool{}, compiled: map[string]*Expr{}}
	fv, _ := b.Get("filters")
	vf, _ := view.Get("filters")
	global, local := c.filter(fv, 0), c.filter(vf, 0)

	env := &exprEnv{formulas: map[string]*Expr{}, fErr: map[string]error{}, now: v.now(), loc: time.Local,
		onErr: c.fail, types: v.obsidianTypes()}
	if fm, ok := b.Get("formulas"); ok {
		m, _ := fm.(YMap)
		for _, p := range m {
			src := toText(p.Val)
			if e := c.parse(src); e != nil {
				env.formulas[p.Key] = e
			} else {
				env.fErr[p.Key] = fmt.Errorf("formula %q doesn't parse", p.Key)
			}
		}
	}
	limit := q.Limit
	if limit <= 0 {
		if n, ok := num(view.Str("limit")); ok && n > 0 {
			limit = int(n)
		}
	}
	if limit <= 0 {
		limit = baseLimit
	}
	limit = min(limit, baseMaxLimit)
	tq := parseQuery(q.Text)
	props, _ := b.Get("properties")
	display, _ := props.(YMap)

	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	env.resolve = v.resolve

	// the database whose folder holds the base, or that the filters name, gives field types and options
	var schema *Schema
	var folders []string
	if basePath != "" {
		folders = append(folders, path.Dir(basePath))
	}
	var conds []string
	andExprs(fv, &conds, 0)
	andExprs(vf, &conds, 0)
	for _, s := range conds {
		if e := c.compiled[s]; e != nil {
			if f := inFolderOf(e.root); f != "" {
				folders = append(folders, f)
			}
		}
	}
	for _, f := range folders {
		if f == "." || f == "" {
			continue
		}
		if d, err := v.dbLocked(f); err == nil {
			schema = &d.Schema
			for _, fl := range d.Fields {
				switch fl.Type {
				case FSelect, FURL:
					env.types[strings.ToLower(fl.Name)] = FText
				default:
					env.types[strings.ToLower(fl.Name)] = fl.Type
				}
			}
			break
		}
	}

	// this: the note holding the block, else the base itself
	if q.From != "" {
		if fp, err := CleanPath(q.From); err == nil {
			if it := v.lookup(fp); it != nil && !it.dir {
				env.this = fileOf(it)
			}
		}
	}
	if env.this == nil && basePath != "" {
		if it := v.lookup(basePath); it != nil {
			env.this = fileOf(it)
		}
	}

	var hits []*rowFile
	var items []*item
	for _, it := range v.items {
		if it.dir || it.doc == nil {
			continue
		}
		f := fileOf(it)
		env.reset(f)
		if !c.test(global, env) || !c.test(local, env) {
			continue
		}
		if len(tq.terms) > 0 || len(tq.phrases) > 0 {
			text := strings.ToLower(it.doc.title + "\n" + it.doc.body + "\n" + propText(f.props))
			okText := true
			for _, t := range append(append([]string{}, tq.terms...), tq.phrases...) {
				if !strings.Contains(text, t) {
					okText = false
					break
				}
			}
			if !okText {
				continue
			}
		}
		hits = append(hits, f)
		items = append(items, it)
	}
	res.Total = len(hits)

	// the properties the view shows or uses
	order := strList(func() any { o, _ := view.Get("order"); return o }())
	if len(order) == 0 {
		order = []string{"file.name"}
		if schema != nil {
			for _, fl := range schema.Fields {
				order = append(order, fl.Name)
			}
		} else {
			seen := map[string]bool{}
			for _, f := range hits {
				keys := make([]string, 0, len(f.props))
				for k := range f.props {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					if !seen[strings.ToLower(k)] && len(order) <= baseDefaultOrder {
						seen[strings.ToLower(k)] = true
						order = append(order, k)
					}
				}
			}
		}
	}
	sorts := viewSorts(view)
	group, groupDesc := viewGroup(view)
	group = propID(group)
	need := append([]string{}, order...)
	for _, s := range sorts {
		need = append(need, s.id)
	}
	for _, id := range []string{group, res.View.Date, res.View.Image} {
		if id != "" {
			need = append(need, id)
		}
	}
	ids := []string{}
	seenID := map[string]bool{}
	for _, id := range need {
		id = propID(id)
		if id != "" && !seenID[id] {
			seenID[id] = true
			ids = append(ids, id)
		}
	}

	rows := make([]BaseRow, len(hits))
	for i, f := range hits {
		env.reset(f)
		vals := make(map[string]any, len(ids))
		for _, id := range ids {
			vals[id] = env.value(id)
		}
		it := items[i]
		rows[i] = BaseRow{Row: Row{Path: it.path, Title: it.doc.title, Props: f.props, Mtime: it.mtime.UnixMilli(),
			Hash: v.hashOf(it)}, Values: vals}
	}

	if len(sorts) == 0 {
		sorts = []baseSort{{id: "file.name"}}
	}
	slices.SortStableFunc(rows, func(a, b BaseRow) int {
		for _, s := range sorts {
			id := propID(s.id)
			x, y := sortVal(a, id), sortVal(b, id)
			switch {
			case isEmpty(x) && isEmpty(y):
				continue
			case isEmpty(x):
				return 1 // empty last, either way
			case isEmpty(y):
				return -1
			}
			cmp := compare(x, y)
			if s.desc {
				cmp = -cmp
			}
			if cmp != 0 {
				return cmp
			}
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(rows) > limit {
		rows = rows[:limit]
	}

	// columns
	for _, id := range order {
		id = propID(id)
		col := BaseColumn{ID: id}
		switch {
		case strings.HasPrefix(id, "file."):
			col.Name, col.Type, _ = fileColumn(id)
			if col.Name == "" {
				col.Name, col.Type = id, FText
			}
		case strings.HasPrefix(id, "formula."):
			col.Name = strings.TrimPrefix(id, "formula.")
			col.Type = inferType(columnVals(rows, id))
		default:
			col.Name, col.Editable = id, true
			if schema != nil {
				if fl := schema.field(id); fl != nil {
					col.Type, col.Options = fl.Type, fl.Options
				}
			}
			if col.Type == "" {
				col.Type = env.types[strings.ToLower(id)]
			}
			if col.Type == "" {
				col.Type = inferType(columnVals(rows, id))
			}
		}
		for _, key := range []string{id, "note." + id} {
			if m, ok := display.Get(key); ok {
				if mm, ok := m.(YMap); ok && mm.Str("displayName") != "" {
					col.Name = mm.Str("displayName")
				}
			}
		}
		res.Columns = append(res.Columns, col)
	}
	if res.Columns == nil {
		res.Columns = []BaseColumn{}
	}

	// groups
	if group != "" {
		res.GroupBy = group
		first := groupOrder(view)
		var options []string
		if schema != nil && !strings.Contains(group, ".") {
			if fl := schema.field(group); fl != nil && (fl.Type == FSelect || fl.Type == FMulti) {
				options = fl.Options
			}
		}
		byKey := map[string][]int{}
		var keys []string
		for i, r := range rows {
			k := toText(r.Values[group])
			if _, ok := byKey[k]; !ok {
				keys = append(keys, k)
			}
			byKey[k] = append(byKey[k], i)
		}
		if isBoard(res.View.Type) { // every option is a column, rows or not; without options, every group of groupOrder
			columns := options
			if len(columns) == 0 {
				columns = first
			}
			for _, o := range columns {
				if _, ok := byKey[o]; !ok && o != "" {
					keys = append(keys, o)
					byKey[o] = []int{}
				}
			}
		}
		slices.SortStableFunc(keys, func(a, b string) int {
			ia, ib := slices.Index(options, a), slices.Index(options, b)
			fa, fb := slices.Index(first, a), slices.Index(first, b)
			switch {
			case a == "" && b == "":
				return 0
			case a == "":
				return 1
			case b == "":
				return -1
			case fa >= 0 && fb >= 0:
				return fa - fb
			case fa >= 0:
				return -1
			case fb >= 0:
				return 1
			case ia >= 0 && ib >= 0:
				return ia - ib
			case ia >= 0:
				return -1
			case ib >= 0:
				return 1
			}
			c := compare(a, b)
			if groupDesc {
				c = -c
			}
			return c
		})
		res.Groups = []BaseGroup{}
		for _, k := range keys {
			res.Groups = append(res.Groups, BaseGroup{Key: k, Rows: byKey[k]})
		}
	}
	res.Rows = nonNil(rows)
	res.Errors = nonNil(c.errs)
	return res, nil
}

func sortVal(r BaseRow, id string) any {
	if v, ok := r.Values[id]; ok {
		return v
	}
	return fieldOf(r.Row, id)
}

func columnVals(rows []BaseRow, id string) []any {
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Values[id])
	}
	return out
}

// value is the exported value of property id for env's note.
func (env *exprEnv) value(id string) (out any) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
		}
	}()
	switch {
	case strings.HasPrefix(id, "file."):
		v, err := env.fileProp(env.row, strings.TrimPrefix(id, "file."))
		if err != nil {
			return nil
		}
		return exportVal(v)
	case strings.HasPrefix(id, "formula."):
		v, _ := env.formula(strings.TrimPrefix(id, "formula."))
		return exportVal(v)
	}
	return exportVal(env.prop(env.row, id))
}

// ---- new rows ---------------------------------------------------------------------------------------------

// BaseRowReq makes a note that shows up in a base's view.
type BaseRowReq struct {
	Path   string          `json:"path"`
	View   json.RawMessage `json:"view,omitempty"`
	Title  string          `json:"title"`
	Props  map[string]any  `json:"props,omitempty"`
	Folder string          `json:"folder,omitempty"`
}

// AddBaseRow creates a note for a base: in Folder, else the first file.inFolder("…") of the filters, else the
// base's folder. Its properties: Props, plus what the filters' simple ANDed conditions need (status == "todo",
// file.hasTag("x")) so it shows in the view, plus the defaults of the folder's database.
func (v *Vault) AddBaseRow(r BaseRowReq, o Origin) (Note, error) {
	if strings.TrimSpace(r.Title) == "" {
		return Note{}, errors.New("title is required")
	}
	f, err := v.ReadBase(r.Path)
	if err != nil {
		return Note{}, err
	}
	view, _, err := pickView(f.Base, r.View)
	if err != nil {
		return Note{}, err
	}
	var conds []string
	fv, _ := f.Base.Get("filters")
	vf, _ := view.Get("filters")
	andExprs(fv, &conds, 0)
	andExprs(vf, &conds, 0)
	seed := map[string]any{}
	var tags []string
	folder := ""
	for _, s := range conds {
		e, err := ParseExpr(s)
		if err != nil {
			continue
		}
		seedFrom(e.root, seed, &tags)
		if folder == "" {
			folder = inFolderOf(e.root)
		}
	}
	if strings.TrimSpace(r.Folder) != "" {
		folder = r.Folder
	} else if folder == "" {
		folder = path.Dir(f.Path)
		if folder == "." {
			folder = ""
		}
	}
	if folder, err = CleanPath(folder); err != nil {
		return Note{}, err
	}
	props := map[string]any{}
	for k, val := range seed {
		props[k] = val
	}
	if len(tags) > 0 {
		props["tags"] = mergeTags(props["tags"], tags)
	}
	for k, val := range r.Props {
		for have := range props { // props win over the filters' values, in any case
			if have != k && strings.EqualFold(have, k) && have != "tags" {
				delete(props, have)
			}
		}
		if strings.EqualFold(k, "tags") && len(tags) > 0 {
			props["tags"] = mergeTags(val, tags)
			continue
		}
		props[k] = val
	}
	if d, err := v.DB(folder); err == nil && folder != "" {
		props = d.Schema.withDefaults(props)
	}
	for k, val := range props {
		if val == nil {
			delete(props, k)
		}
	}
	name := SafeName(r.Title) + ".md"
	if folder != "" {
		name = folder + "/" + name
	}
	for range 5 {
		p, err := v.FreeName(name)
		if err != nil {
			return Note{}, err
		}
		n, err := v.WriteBy(p, SetProps("", props), IfNew, o)
		if errors.Is(err, ErrExists) {
			continue // taken meanwhile
		}
		return n, err
	}
	return Note{}, ErrExists
}

func mergeTags(have any, add []string) []any {
	var out []any
	seen := map[string]bool{}
	put := func(s string) {
		s = strings.TrimPrefix(strings.TrimSpace(s), "#")
		if s != "" && !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			out = append(out, s)
		}
	}
	switch x := have.(type) {
	case []any:
		for _, it := range x {
			put(fmt.Sprint(it))
		}
	case string:
		for _, s := range strings.Split(x, ",") {
			put(s)
		}
	}
	for _, s := range add {
		put(s)
	}
	return out
}

// ---- from a database --------------------------------------------------------------------------------------

// BaseFromDB writes <db folder>/<Name>.base, a base over database p's rows: a table of its fields, a board by its
// first select field, a calendar on its first date field. ErrExists when that file is there.
func (v *Vault) BaseFromDB(p string, o Origin) (BaseFile, error) {
	d, err := v.DB(p)
	if err != nil {
		return BaseFile{}, err
	}
	bp := d.Path + "/" + SafeName(d.Name) + BaseExt
	order := []any{"file.name"}
	var sel, date string
	for _, f := range d.Fields {
		order = append(order, f.Name)
		if f.Type == FSelect && sel == "" {
			sel = f.Name
		}
		if f.Type == FDate && date == "" {
			date = f.Name
		}
	}
	views := []any{YMap{{"type", "table"}, {"name", "Table"}, {"order", order}}}
	if sel != "" {
		views = append(views, YMap{{"type", "board"}, {"name", "Board"}, {"order", order},
			{"groupBy", YMap{{"property", sel}, {"direction", "ASC"}}}})
	}
	if date != "" {
		views = append(views, YMap{{"type", "calendar"}, {"name", "Calendar"}, {"order", order}, {"date", date}})
	}
	b := YMap{
		{"filters", YMap{{"and", []any{
			`file.inFolder(` + strconv.Quote(d.Path) + `)`,
			`file.ext == "md"`,
			`!file.name.startsWith("_")`,
		}}}},
		{"views", views},
	}
	return v.WriteBase(bp, b, IfNew, o)
}
