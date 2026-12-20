// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"errors"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Expressions of .base files (filters and formulas, docs/NOTES.md 9): a subset of Obsidian's Bases syntax, parsed
// by a Pratt parser and evaluated per note. An expression that can't be parsed or evaluated is an error for that
// expression only (a filter is then false, a formula null); nothing here panics past evalExpr.

const (
	maxExprLen   = 4000
	maxExprDepth = 100
)

type exprNode interface{}

type (
	eLit    struct{ v any }
	eIdent  struct{ name string }
	eMember struct {
		x    exprNode
		name string
	}
	eIndex struct{ x, i exprNode }
	eCall  struct {
		fn   exprNode
		args []exprNode
	}
	eUnary struct {
		op string
		x  exprNode
	}
	eBinary struct {
		op   string
		l, r exprNode
	}
	eList struct{ items []exprNode }
)

// Expr is a parsed expression.
type Expr struct {
	Src  string
	root exprNode
}

var globalFuncs = map[string]bool{"if": true, "today": true, "now": true, "date": true, "number": true, "min": true,
	"max": true, "list": true, "string": true}

var methodNames = map[string]bool{
	// file.
	"hasTag": true, "inFolder": true, "hasLink": true, "hasProperty": true,
	// values
	"contains": true, "containsAny": true, "containsAll": true, "isEmpty": true, "startsWith": true,
	"endsWith": true, "lower": true, "upper": true, "trim": true, "toString": true, "join": true,
}

// ---- lexer ------------------------------------------------------------------------------------------------

type tokKind int

const (
	tEOF tokKind = iota
	tNum
	tStr
	tIdent
	tOp
)

type token struct {
	kind tokKind
	text string
	val  any
	pos  int
}

func lexExpr(src string) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.' || src[j] == '_') {
				j++
			}
			if j < len(src) && (src[j] == 'e' || src[j] == 'E') {
				k := j + 1
				if k < len(src) && (src[k] == '+' || src[k] == '-') {
					k++
				}
				if k < len(src) && src[k] >= '0' && src[k] <= '9' {
					for j = k; j < len(src) && src[j] >= '0' && src[j] <= '9'; j++ {
					}
				}
			}
			f, err := strconv.ParseFloat(strings.ReplaceAll(src[i:j], "_", ""), 64)
			if err != nil {
				return nil, fmt.Errorf("bad number %q at %d", src[i:j], i+1)
			}
			out = append(out, token{tNum, src[i:j], f, i})
			i = j
		case c == '"' || c == '\'':
			var b strings.Builder
			j := i + 1
			closed := false
			for j < len(src) {
				d := src[j]
				if d == c {
					closed = true
					j++
					break
				}
				if d == '\\' && j+1 < len(src) {
					j++
					switch src[j] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					default:
						b.WriteByte(src[j])
					}
					j++
					continue
				}
				b.WriteByte(d)
				j++
			}
			if !closed {
				return nil, fmt.Errorf("unclosed string at %d", i+1)
			}
			out = append(out, token{tStr, src[i:j], b.String(), i})
			i = j
		case c == '_' || c == '$' || c >= 0x80 || unicode.IsLetter(rune(c)):
			j := i
			for j < len(src) {
				r, n := utf8.DecodeRuneInString(src[j:])
				if r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break // other names: note["due-date"]
				}
				j += n
			}
			if j == i {
				return nil, fmt.Errorf("unexpected %q at %d", src[i:i+1], i+1)
			}
			w := src[i:j]
			switch w {
			case "true":
				out = append(out, token{tNum, w, true, i})
			case "false":
				out = append(out, token{tNum, w, false, i})
			case "null":
				out = append(out, token{tNum, w, nil, i})
			default:
				out = append(out, token{tIdent, w, nil, i})
			}
			i = j
		default:
			op := ""
			for _, o := range []string{"==", "!=", ">=", "<=", "&&", "||", "(", ")", "[", "]", ",", ".", "!", "<", ">", "+", "-", "*", "/", "%"} {
				if strings.HasPrefix(src[i:], o) {
					op = o
					break
				}
			}
			if op == "" {
				return nil, fmt.Errorf("unexpected %q at %d", src[i:i+1], i+1)
			}
			out = append(out, token{tOp, op, nil, i})
			i += len(op)
		}
	}
	return append(out, token{kind: tEOF, pos: len(src)}), nil
}

// ---- parser -----------------------------------------------------------------------------------------------

type exprParser struct {
	toks  []token
	i     int
	depth int
}

var binPrec = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 4, "<=": 4, ">": 4, ">=": 4, "+": 5, "-": 5,
	"*": 6, "/": 6, "%": 6}

const precUnary, precPostfix = 7, 8

// ParseExpr parses an expression.
func ParseExpr(src string) (e *Expr, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, err = nil, fmt.Errorf("can't read the expression: %v", r)
		}
	}()
	if len(src) > maxExprLen {
		return nil, errors.New("expression too long")
	}
	if strings.TrimSpace(src) == "" {
		return nil, errors.New("empty expression")
	}
	toks, err := lexExpr(src)
	if err != nil {
		return nil, err
	}
	p := &exprParser{toks: toks}
	n, err := p.expr(0)
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, fmt.Errorf("unexpected %q at %d", t.text, t.pos+1)
	}
	return &Expr{Src: src, root: n}, nil
}

func (p *exprParser) peek() token { return p.toks[p.i] }
func (p *exprParser) next() token { t := p.toks[p.i]; p.i++; return t }

func (p *exprParser) isOp(s string) bool { t := p.peek(); return t.kind == tOp && t.text == s }

func (p *exprParser) expect(s string) error {
	if !p.isOp(s) {
		t := p.peek()
		if t.kind == tEOF {
			return fmt.Errorf("expected %q at the end", s)
		}
		return fmt.Errorf("expected %q at %d, got %q", s, t.pos+1, t.text)
	}
	p.i++
	return nil
}

func (p *exprParser) expr(minPrec int) (exprNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxExprDepth {
		return nil, errors.New("expression nested too deep")
	}
	left, err := p.prefix()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tOp {
			return left, nil
		}
		switch t.text {
		case ".":
			p.i++
			nt := p.next()
			if nt.kind != tIdent {
				return nil, fmt.Errorf("expected a name after '.' at %d", nt.pos+1)
			}
			left = &eMember{left, nt.text}
			continue
		case "[":
			p.i++
			idx, err := p.expr(0)
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			left = &eIndex{left, idx}
			continue
		case "(":
			p.i++
			args, err := p.args(")")
			if err != nil {
				return nil, err
			}
			switch f := left.(type) {
			case *eIdent:
				if !globalFuncs[f.name] {
					return nil, fmt.Errorf("unknown function %s()", f.name)
				}
			case *eMember:
				if !methodNames[f.name] {
					return nil, fmt.Errorf("unknown function %s()", f.name)
				}
			default:
				return nil, errors.New("only functions can be called")
			}
			left = &eCall{left, args}
			continue
		}
		prec, ok := binPrec[t.text]
		if !ok || prec <= minPrec {
			return left, nil
		}
		p.i++
		right, err := p.expr(prec)
		if err != nil {
			return nil, err
		}
		left = &eBinary{t.text, left, right}
	}
}

func (p *exprParser) args(end string) ([]exprNode, error) {
	var out []exprNode
	if p.isOp(end) {
		p.i++
		return out, nil
	}
	for {
		a, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
		if p.isOp(",") {
			p.i++
			continue
		}
		return out, p.expect(end)
	}
}

func (p *exprParser) prefix() (exprNode, error) {
	t := p.next()
	switch t.kind {
	case tNum, tStr:
		return &eLit{t.val}, nil
	case tIdent:
		return &eIdent{t.text}, nil
	case tEOF:
		return nil, errors.New("the expression ends too early")
	}
	switch t.text {
	case "(":
		n, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		return n, p.expect(")")
	case "[":
		items, err := p.args("]")
		if err != nil {
			return nil, err
		}
		return &eList{items}, nil
	case "!", "-", "+":
		x, err := p.expr(precUnary)
		if err != nil {
			return nil, err
		}
		return &eUnary{t.text, x}, nil
	}
	return nil, fmt.Errorf("unexpected %q at %d", t.text, t.pos+1)
}

// ---- values -----------------------------------------------------------------------------------------------

// dateVal is a date (timed=false: a whole day) or a date and time.
type dateVal struct {
	t     time.Time
	timed bool
}

// rowFile is what file.* reads of a note.
type rowFile struct {
	path, name, folder, ext string
	mtime, ctime            time.Time
	size                    int64
	tags                    []string
	links                   []string // link targets as written
	props                   map[string]any
}

type fileObj struct{ f *rowFile }
type noteObj struct{ f *rowFile }
type thisObj struct{ f *rowFile }
type formulaObj struct{}

// exprEnv evaluates expressions for one note.
type exprEnv struct {
	row      *rowFile
	this     *rowFile
	types    map[string]string // property (lower case) → Orbit field type
	formulas map[string]*Expr
	fErr     map[string]error // formulas that don't parse
	memo     map[string]any
	busy     map[string]bool
	now      time.Time
	loc      *time.Location
	onErr    func(src string, err error)      // a formula's evaluation error
	resolve  func(target, from string) string // a link target's vault path ("" = none)
	depth    int
}

func (env *exprEnv) reset(row *rowFile) {
	env.row = row
	env.memo = map[string]any{}
	env.busy = map[string]bool{}
}

// evalExpr evaluates e for env's note; the result is exported (dates as text).
func evalExpr(e *Expr, env *exprEnv) (v any, err error) {
	defer func() {
		if r := recover(); r != nil {
			v, err = nil, fmt.Errorf("internal error: %v", r)
		}
	}()
	x, err := env.eval(e.root)
	if err != nil {
		return nil, err
	}
	return exportVal(x), nil
}

// testExpr evaluates e as a condition.
func testExpr(e *Expr, env *exprEnv) (ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			ok, err = false, fmt.Errorf("internal error: %v", r)
		}
	}()
	x, err := env.eval(e.root)
	if err != nil {
		return false, err
	}
	return truthy(x), nil
}

// exportVal turns an evaluated value into a JSON / front matter value.
func exportVal(v any) any {
	switch x := v.(type) {
	case dateVal:
		if x.timed {
			return x.t.Format("2006-01-02T15:04")
		}
		return x.t.Format("2006-01-02")
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, it := range x {
			out[i] = exportVal(it)
		}
		return out
	case fileObj:
		return x.f.path
	case thisObj:
		return x.f.path
	case noteObj, formulaObj:
		return nil
	}
	return v
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	}
	return true
}

func (env *exprEnv) eval(n exprNode) (any, error) {
	env.depth++
	defer func() { env.depth-- }()
	if env.depth > 200 {
		return nil, errors.New("expression nested too deep")
	}
	switch x := n.(type) {
	case *eLit:
		return x.v, nil
	case *eList:
		out := make([]any, 0, len(x.items))
		for _, it := range x.items {
			v, err := env.eval(it)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case *eIdent:
		switch x.name {
		case "file":
			return fileObj{env.row}, nil
		case "note":
			return noteObj{env.row}, nil
		case "formula":
			return formulaObj{}, nil
		case "this":
			return thisObj{env.this}, nil
		}
		return env.prop(env.row, x.name), nil
	case *eMember:
		o, err := env.eval(x.x)
		if err != nil {
			return nil, err
		}
		return env.member(o, x.name)
	case *eIndex:
		o, err := env.eval(x.x)
		if err != nil {
			return nil, err
		}
		i, err := env.eval(x.i)
		if err != nil {
			return nil, err
		}
		switch ob := o.(type) {
		case noteObj, thisObj, formulaObj, fileObj:
			return env.member(ob, fmt.Sprint(exportVal(i)))
		case []any:
			f, ok := num(i)
			if !ok {
				return nil, errors.New("a list index must be a number")
			}
			k := int(f)
			if k < 0 {
				k += len(ob)
			}
			if k < 0 || k >= len(ob) {
				return nil, nil
			}
			return ob[k], nil
		case nil:
			return nil, nil
		}
		return nil, errors.New("only lists and notes can be indexed")
	case *eCall:
		return env.call(x)
	case *eUnary:
		v, err := env.eval(x.x)
		if err != nil {
			return nil, err
		}
		switch x.op {
		case "!":
			return !truthy(v), nil
		case "-":
			if v == nil {
				return nil, nil
			}
			f, ok := num(v)
			if !ok {
				return nil, fmt.Errorf("can't negate %s", describe(v))
			}
			return -f, nil
		}
		f, ok := num(v)
		if !ok {
			return nil, fmt.Errorf("not a number: %s", describe(v))
		}
		return f, nil
	case *eBinary:
		return env.binary(x)
	}
	return nil, errors.New("unknown expression")
}

func describe(v any) string {
	switch x := exportVal(v).(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(x)
	default:
		return fmt.Sprint(x)
	}
}

// prop reads a note property: exact name first, then any case; typed by types (dates become dates).
func (env *exprEnv) prop(f *rowFile, name string) any {
	if f == nil {
		return nil
	}
	name = strings.TrimPrefix(name, "note.")
	v, ok := f.props[name]
	if !ok {
		for k, pv := range f.props {
			if strings.EqualFold(k, name) {
				v, ok = pv, true
				break
			}
		}
	}
	if !ok {
		return nil
	}
	switch env.types[strings.ToLower(name)] {
	case FDate:
		if d, ok := env.toDate(v); ok {
			return d
		}
	case FNumber:
		if n, ok := num(v); ok {
			return n
		}
	case FCheckbox:
		if s, ok := v.(string); ok {
			return strings.EqualFold(s, "true")
		}
	}
	return v
}

func (env *exprEnv) member(o any, name string) (any, error) {
	switch x := o.(type) {
	case fileObj:
		return env.fileProp(x.f, name)
	case noteObj:
		return env.prop(x.f, name), nil
	case thisObj:
		switch name {
		case "file":
			return fileObj{x.f}, nil
		case "note":
			return noteObj{x.f}, nil
		}
		return env.prop(x.f, name), nil
	case formulaObj:
		return env.formula(name)
	case nil:
		return nil, nil
	case string:
		if name == "length" {
			return float64(utf8.RuneCountInString(x)), nil
		}
		if d, ok := env.toDate(x); ok {
			return dateProp(d, name)
		}
	case []any:
		if name == "length" {
			return float64(len(x)), nil
		}
	case dateVal:
		return dateProp(x, name)
	}
	return nil, fmt.Errorf("%s has no .%s", describe(o), name)
}

func dateProp(d dateVal, name string) (any, error) {
	switch name {
	case "year":
		return float64(d.t.Year()), nil
	case "month":
		return float64(d.t.Month()), nil
	case "day":
		return float64(d.t.Day()), nil
	case "hour":
		return float64(d.t.Hour()), nil
	case "minute":
		return float64(d.t.Minute()), nil
	case "second":
		return float64(d.t.Second()), nil
	}
	return nil, fmt.Errorf("a date has no .%s", name)
}

func (env *exprEnv) fileProp(f *rowFile, name string) (any, error) {
	if f == nil {
		return nil, nil
	}
	switch name {
	case "name":
		return f.name, nil
	case "basename":
		return strings.TrimSuffix(f.name, path.Ext(f.name)), nil
	case "path":
		return f.path, nil
	case "folder":
		return f.folder, nil
	case "ext":
		return f.ext, nil
	case "mtime":
		return dateVal{f.mtime.In(env.loc), true}, nil
	case "ctime":
		return dateVal{f.ctime.In(env.loc), true}, nil
	case "size":
		return float64(f.size), nil
	case "tags":
		out := make([]any, len(f.tags))
		for i, t := range f.tags {
			out[i] = t
		}
		return out, nil
	case "links":
		out := make([]any, len(f.links))
		for i, t := range f.links {
			out[i] = t
		}
		return out, nil
	case "properties":
		return nil, errors.New("file.properties isn't supported")
	}
	return nil, fmt.Errorf("unknown property file.%s", name)
}

func (env *exprEnv) formula(name string) (any, error) {
	if v, ok := env.memo[name]; ok {
		return v, nil
	}
	if err, bad := env.fErr[name]; bad {
		return nil, err
	}
	e := env.formulas[name]
	if e == nil {
		return nil, fmt.Errorf("no formula %q", name)
	}
	if env.busy[name] {
		return nil, fmt.Errorf("formula %q refers to itself", name)
	}
	env.busy[name] = true
	v, err := env.eval(e.root)
	delete(env.busy, name)
	if err != nil {
		if env.onErr != nil {
			env.onErr(e.Src, err)
		}
		v = nil // the formula's cell is empty; what uses it goes on
	}
	env.memo[name] = v
	return v, nil
}

// ---- dates ------------------------------------------------------------------------------------------------

var dateLayouts = []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04",
	"2006-01-02 15:04:05", "2006-01-02T15:04:05Z07:00", time.RFC3339Nano}

func (env *exprEnv) toDate(v any) (dateVal, bool) {
	switch x := v.(type) {
	case dateVal:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if len(s) < 10 || s[4] != '-' || s[7] != '-' {
			return dateVal{}, false
		}
		for i, l := range dateLayouts {
			var t time.Time
			var err error
			if strings.Contains(l, "Z07") {
				t, err = time.Parse(l, s)
				t = t.In(env.loc)
			} else {
				t, err = time.ParseInLocation(l, s, env.loc)
			}
			if err == nil {
				return dateVal{t, i > 0}, true
			}
		}
	}
	return dateVal{}, false
}

// parseDuration reads "7d", "1w", "1M", "1y", "3h", "30m", "10s", "2 days", "-1 week"…
func parseDuration(s string) (n int, unit byte, ok bool) {
	s = strings.TrimSpace(s)
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == i {
		return 0, 0, false
	}
	n, err := strconv.Atoi(s[:j])
	if err != nil {
		return 0, 0, false
	}
	u := strings.TrimSpace(s[j:])
	switch u {
	case "M":
		return n, 'M', true
	case "m":
		return n, 'm', true
	}
	switch strings.TrimSuffix(strings.ToLower(u), "s") {
	case "y", "year":
		return n, 'y', true
	case "month":
		return n, 'M', true
	case "w", "week":
		return n, 'w', true
	case "d", "day":
		return n, 'd', true
	case "h", "hour":
		return n, 'h', true
	case "minute", "min":
		return n, 'm', true
	case "", "second", "sec":
		if u == "" {
			return 0, 0, false
		}
		return n, 's', true
	}
	return 0, 0, false
}

func addDuration(d dateVal, n int, unit byte) dateVal {
	switch unit {
	case 'y':
		d.t = d.t.AddDate(n, 0, 0)
	case 'M':
		d.t = d.t.AddDate(0, n, 0)
	case 'w':
		d.t = d.t.AddDate(0, 0, 7*n)
	case 'd':
		d.t = d.t.AddDate(0, 0, n)
	case 'h':
		d.t, d.timed = d.t.Add(time.Duration(n)*time.Hour), true
	case 'm':
		d.t, d.timed = d.t.Add(time.Duration(n)*time.Minute), true
	case 's':
		d.t, d.timed = d.t.Add(time.Duration(n)*time.Second), true
	}
	return d
}

// ---- operators --------------------------------------------------------------------------------------------

func (env *exprEnv) binary(x *eBinary) (any, error) {
	l, err := env.eval(x.l)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "&&":
		if !truthy(l) {
			return false, nil
		}
		r, err := env.eval(x.r)
		return truthy(r), err
	case "||":
		if truthy(l) {
			return true, nil
		}
		r, err := env.eval(x.r)
		return truthy(r), err
	}
	r, err := env.eval(x.r)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "==":
		return env.eq(l, r), nil
	case "!=":
		return !env.eq(l, r), nil
	case "<", "<=", ">", ">=":
		if l == nil || r == nil {
			return false, nil
		}
		c := env.cmp(l, r)
		switch x.op {
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		case ">":
			return c > 0, nil
		}
		return c >= 0, nil
	case "+":
		if d, ok := l.(dateVal); ok {
			return env.dateShift(d, r, 1)
		}
		if d, ok := env.toDate(l); ok {
			if _, isDur := r.(string); isDur {
				if _, _, okD := parseDuration(r.(string)); okD {
					return env.dateShift(d, r, 1)
				}
			}
		}
		la, lok := l.([]any)
		ra, rok := r.([]any)
		if lok && rok {
			return append(append([]any{}, la...), ra...), nil
		}
		_, ls := l.(string)
		_, rs := r.(string)
		if ls || rs {
			return toText(l) + toText(r), nil
		}
	case "-":
		ld, lIsDate := l.(dateVal)
		if !lIsDate {
			if s, ok := l.(string); ok {
				ld, lIsDate = env.toDate(s)
			}
		}
		if lIsDate {
			if rd, ok := env.toDate(r); ok {
				return float64(ld.t.Sub(rd.t).Milliseconds()), nil
			}
			if _, isD := l.(dateVal); isD || isDurationText(r) {
				return env.dateShift(ld, r, -1)
			}
		}
	}
	if l == nil || r == nil { // a missing property: no value, not an error
		return nil, nil
	}
	a, aok := num(l)
	b, bok := num(r)
	if !aok || !bok {
		return nil, fmt.Errorf("can't compute %s %s %s", describe(l), x.op, describe(r))
	}
	var out float64
	switch x.op {
	case "+":
		out = a + b
	case "-":
		out = a - b
	case "*":
		out = a * b
	case "/":
		if b == 0 {
			return nil, errors.New("division by zero")
		}
		out = a / b
	case "%":
		if b == 0 {
			return nil, errors.New("division by zero")
		}
		out = math.Mod(a, b)
	}
	if math.IsInf(out, 0) || math.IsNaN(out) {
		return nil, errors.New("the number is out of range")
	}
	return out, nil
}

func isDurationText(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	_, _, ok = parseDuration(s)
	return ok
}

func (env *exprEnv) dateShift(d dateVal, r any, sign int) (any, error) {
	switch x := r.(type) {
	case string:
		n, u, ok := parseDuration(x)
		if !ok {
			return nil, fmt.Errorf("not a duration: %q (e.g. \"7d\", \"1w\", \"1M\", \"1y\")", x)
		}
		return addDuration(d, sign*n, u), nil
	case float64: // milliseconds
		d.t = d.t.Add(time.Duration(float64(sign)*x) * time.Millisecond)
		d.timed = true
		return d, nil
	}
	return nil, fmt.Errorf("can't add %s to a date", describe(r))
}

func toText(v any) string {
	switch x := exportVal(v).(type) {
	case nil:
		return ""
	case string:
		return x
	case float64, bool:
		return yamlScalar(x)
	case []any:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = toText(it)
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprint(x)
	}
}

func (env *exprEnv) eq(a, b any) bool {
	_, ad := a.(dateVal)
	_, bd := b.(dateVal)
	if ad || bd {
		x, ok1 := env.toDate(a)
		y, ok2 := env.toDate(b)
		if !ok1 || !ok2 {
			return false
		}
		if !x.timed || !y.timed { // a day equals any time on it
			return sameDay(x.t, y.t)
		}
		return x.t.Equal(y.t)
	}
	la, lok := a.([]any)
	lb, rok := b.([]any)
	if lok && rok {
		if len(la) != len(lb) {
			return false
		}
		for i := range la {
			if !env.eq(la[i], lb[i]) {
				return false
			}
		}
		return true
	}
	return equal(exportVal(a), exportVal(b))
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func (env *exprEnv) cmp(a, b any) int {
	_, ad := a.(dateVal)
	_, bd := b.(dateVal)
	if ad || bd {
		x, ok1 := env.toDate(a)
		y, ok2 := env.toDate(b)
		if ok1 && ok2 {
			if !x.timed || !y.timed {
				x.t = time.Date(x.t.Year(), x.t.Month(), x.t.Day(), 0, 0, 0, 0, env.loc)
				y.t = time.Date(y.t.Year(), y.t.Month(), y.t.Day(), 0, 0, 0, 0, env.loc)
			}
			return x.t.Compare(y.t)
		}
	}
	return compare(exportVal(a), exportVal(b))
}

// ---- functions --------------------------------------------------------------------------------------------

func (env *exprEnv) call(c *eCall) (any, error) {
	if id, ok := c.fn.(*eIdent); ok {
		return env.global(id.name, c.args)
	}
	m := c.fn.(*eMember)
	o, err := env.eval(m.x)
	if err != nil {
		return nil, err
	}
	args := make([]any, len(c.args))
	for i, a := range c.args {
		if args[i], err = env.eval(a); err != nil {
			return nil, err
		}
	}
	if f, ok := o.(fileObj); ok {
		return env.fileMethod(f.f, m.name, args)
	}
	return env.method(o, m.name, args)
}

func (env *exprEnv) global(name string, argNodes []exprNode) (any, error) {
	if name == "if" { // lazy: only the branch taken is evaluated
		if len(argNodes) < 2 || len(argNodes) > 3 {
			return nil, errors.New("if() takes (condition, then, else)")
		}
		c, err := env.eval(argNodes[0])
		if err != nil {
			return nil, err
		}
		if truthy(c) {
			return env.eval(argNodes[1])
		}
		if len(argNodes) == 3 {
			return env.eval(argNodes[2])
		}
		return nil, nil
	}
	args := make([]any, len(argNodes))
	for i, a := range argNodes {
		v, err := env.eval(a)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	switch name {
	case "today":
		y, m, d := env.now.In(env.loc).Date()
		return dateVal{time.Date(y, m, d, 0, 0, 0, 0, env.loc), false}, nil
	case "now":
		return dateVal{env.now.In(env.loc), true}, nil
	case "date":
		if len(args) != 1 {
			return nil, errors.New("date() takes one value")
		}
		if args[0] == nil {
			return nil, nil
		}
		if d, ok := env.toDate(args[0]); ok {
			return d, nil
		}
		return nil, fmt.Errorf("not a date: %s", describe(args[0]))
	case "number":
		if len(args) != 1 {
			return nil, errors.New("number() takes one value")
		}
		switch x := args[0].(type) {
		case nil:
			return nil, nil
		case bool:
			if x {
				return 1.0, nil
			}
			return 0.0, nil
		case dateVal:
			return float64(x.t.UnixMilli()), nil
		}
		if f, ok := num(args[0]); ok {
			return f, nil
		}
		return nil, fmt.Errorf("not a number: %s", describe(args[0]))
	case "string":
		if len(args) != 1 {
			return nil, errors.New("string() takes one value")
		}
		return toText(args[0]), nil
	case "list":
		if len(args) == 1 {
			if l, ok := args[0].([]any); ok {
				return l, nil
			}
			if args[0] == nil {
				return []any{}, nil
			}
		}
		return args, nil
	case "min", "max":
		var best any
		for _, a := range flatten(args) {
			if a == nil {
				continue
			}
			if best == nil || name == "min" && env.cmp(a, best) < 0 || name == "max" && env.cmp(a, best) > 0 {
				best = a
			}
		}
		return best, nil
	}
	return nil, fmt.Errorf("unknown function %s()", name)
}

func flatten(args []any) []any {
	var out []any
	for _, a := range args {
		if l, ok := a.([]any); ok {
			out = append(out, flatten(l)...)
		} else {
			out = append(out, a)
		}
	}
	return out
}

func strArgs(args []any) []string {
	var out []string
	for _, a := range flatten(args) {
		out = append(out, toText(a))
	}
	return out
}

func (env *exprEnv) fileMethod(f *rowFile, name string, args []any) (any, error) {
	if f == nil {
		return false, nil
	}
	switch name {
	case "hasTag":
		for _, want := range strArgs(args) {
			want = strings.ToLower(strings.TrimPrefix(want, "#"))
			for _, t := range f.tags {
				t = strings.ToLower(t)
				if t == want || strings.HasPrefix(t, want+"/") {
					return true, nil
				}
			}
		}
		return false, nil
	case "inFolder":
		if len(args) != 1 {
			return nil, errors.New("file.inFolder() takes one folder")
		}
		dir := strings.ToLower(strings.Trim(toText(args[0]), "/"))
		folder := strings.ToLower(f.folder)
		return dir == "" || folder == dir || strings.HasPrefix(folder, dir+"/"), nil
	case "hasLink":
		for _, want := range strArgs(args) {
			want = strings.ToLower(strings.TrimSuffix(strings.Trim(want, "[]"), ".md"))
			for _, l := range f.links {
				cands := []string{l}
				if env.resolve != nil {
					if p := env.resolve(l, f.path); p != "" {
						cands = append(cands, p, path.Base(p))
					}
				}
				for _, c := range cands {
					if strings.ToLower(strings.TrimSuffix(c, ".md")) == want {
						return true, nil
					}
				}
			}
		}
		return false, nil
	case "hasProperty":
		if len(args) != 1 {
			return nil, errors.New("file.hasProperty() takes one name")
		}
		k := toText(args[0])
		for pk := range f.props {
			if strings.EqualFold(pk, k) {
				return true, nil
			}
		}
		return false, nil
	}
	return nil, fmt.Errorf("unknown function file.%s()", name)
}

func (env *exprEnv) method(o any, name string, args []any) (any, error) {
	if _, ok := o.(dateVal); ok && name != "isEmpty" && name != "toString" {
		return nil, fmt.Errorf("a date has no %s()", name)
	}
	if _, ok := o.(noteObj); ok {
		return nil, fmt.Errorf("note has no %s()", name)
	}
	contains := func(hay any, needle any) bool {
		switch h := hay.(type) {
		case nil:
			return false
		case []any:
			for _, it := range h {
				if env.eq(it, needle) {
					return true
				}
			}
			return false
		}
		return strings.Contains(toText(hay), toText(needle))
	}
	one := func() error {
		if len(args) != 1 {
			return fmt.Errorf("%s() takes one value", name)
		}
		return nil
	}
	switch name {
	case "isEmpty":
		return isEmpty(exportVal(o)), nil
	case "contains":
		if err := one(); err != nil {
			return nil, err
		}
		return contains(o, args[0]), nil
	case "containsAny", "containsAll":
		if len(args) == 0 {
			return nil, fmt.Errorf("%s() needs values", name)
		}
		for _, a := range flatten(args) {
			c := contains(o, a)
			if c && name == "containsAny" {
				return true, nil
			}
			if !c && name == "containsAll" {
				return false, nil
			}
		}
		return name == "containsAll", nil
	case "startsWith", "endsWith":
		if err := one(); err != nil {
			return nil, err
		}
		if o == nil {
			return false, nil
		}
		if name == "startsWith" {
			return strings.HasPrefix(toText(o), toText(args[0])), nil
		}
		return strings.HasSuffix(toText(o), toText(args[0])), nil
	case "lower", "upper", "trim":
		if o == nil {
			return nil, nil
		}
		if _, isList := o.([]any); isList {
			return nil, fmt.Errorf("a list has no %s()", name)
		}
		s := toText(o)
		switch name {
		case "lower":
			return strings.ToLower(s), nil
		case "upper":
			return strings.ToUpper(s), nil
		}
		return strings.TrimSpace(s), nil
	case "toString":
		return toText(o), nil
	case "join":
		l, ok := o.([]any)
		if !ok {
			return nil, errors.New("join() works on a list")
		}
		sep := ", "
		if len(args) > 0 {
			sep = toText(args[0])
		}
		parts := make([]string, len(l))
		for i, it := range l {
			parts[i] = toText(it)
		}
		return strings.Join(parts, sep), nil
	}
	return nil, fmt.Errorf("unknown function %s()", name)
}

// ---- static reading (new rows) ----------------------------------------------------------------------------

// seedFrom collects what a note must hold for e to be true, when e is simple: prop == literal (ANDed), and
// file.hasTag("x") (tags). Anything else is skipped.
func seedFrom(n exprNode, props map[string]any, tags *[]string) {
	switch x := n.(type) {
	case *eBinary:
		switch x.op {
		case "&&":
			seedFrom(x.l, props, tags)
			seedFrom(x.r, props, tags)
		case "==":
			if k := propName(x.l); k != "" {
				if lit, ok := x.r.(*eLit); ok && lit.v != nil {
					props[k] = lit.v
				}
			} else if k := propName(x.r); k != "" {
				if lit, ok := x.l.(*eLit); ok && lit.v != nil {
					props[k] = lit.v
				}
			}
		}
	case *eCall:
		if m, ok := x.fn.(*eMember); ok && m.name == "hasTag" && len(x.args) == 1 {
			if id, ok := m.x.(*eIdent); ok && id.name == "file" {
				if lit, ok := x.args[0].(*eLit); ok {
					if s, ok := lit.v.(string); ok && s != "" {
						*tags = append(*tags, strings.TrimPrefix(s, "#"))
					}
				}
			}
		}
	}
}

// propName: n names a note property (x, note.x, note["x"]); "" otherwise.
func propName(n exprNode) string {
	switch x := n.(type) {
	case *eIdent:
		switch x.name {
		case "file", "note", "formula", "this":
			return ""
		}
		return x.name
	case *eMember:
		if id, ok := x.x.(*eIdent); ok && id.name == "note" {
			return x.name
		}
	case *eIndex:
		if id, ok := x.x.(*eIdent); ok && id.name == "note" {
			if lit, ok := x.i.(*eLit); ok {
				if s, ok := lit.v.(string); ok {
					return s
				}
			}
		}
	}
	return ""
}

// inFolderOf: e is (or ANDs) file.inFolder("x"): x.
func inFolderOf(n exprNode) string {
	switch x := n.(type) {
	case *eBinary:
		if x.op == "&&" {
			if f := inFolderOf(x.l); f != "" {
				return f
			}
			return inFolderOf(x.r)
		}
	case *eCall:
		if m, ok := x.fn.(*eMember); ok && m.name == "inFolder" && len(x.args) == 1 {
			if id, ok := m.x.(*eIdent); ok && id.name == "file" {
				if lit, ok := x.args[0].(*eLit); ok {
					if s, ok := lit.v.(string); ok {
						return strings.Trim(s, "/")
					}
				}
			}
		}
	}
	return ""
}
