// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// A small YAML subset for .base files (base.go): block maps and lists, flow lists and maps, plain, quoted and block
// (| >) scalars. It reads into an ordered tree (YMap, []any, string, float64, bool, nil) and writes one back, so a
// file edited here keeps every key it had, in order. Comments are dropped; anchors, tags and multi-document files
// aren't understood (anchors and tags read as plain text).

// YPair is one key of a YMap.
type YPair struct {
	Key string
	Val any
}

// YMap is a map that keeps its keys' order. As JSON it is an object, keys in order.
type YMap []YPair

// Get returns the value of key k.
func (m YMap) Get(k string) (any, bool) {
	for _, p := range m {
		if p.Key == k {
			return p.Val, true
		}
	}
	return nil, false
}

// Set replaces k's value, or adds k at the end.
func (m *YMap) Set(k string, v any) {
	for i := range *m {
		if (*m)[i].Key == k {
			(*m)[i].Val = v
			return
		}
	}
	*m = append(*m, YPair{k, v})
}

// Str is k's value when it is a scalar, as text.
func (m YMap) Str(k string) string {
	v, _ := m.Get(k)
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case YMap, []any:
		return ""
	}
	return yamlScalar(v)
}

// MarshalJSON writes the keys in order.
func (m YMap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range m {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(p.Key)
		b.Write(k)
		b.WriteByte(':')
		v, err := json.Marshal(p.Val)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// UnmarshalJSON reads an object keeping its keys' order (nested objects become YMaps, numbers float64).
func (m *YMap) UnmarshalJSON(b []byte) error {
	v, err := JSONTree(b)
	if err != nil {
		return err
	}
	ym, ok := v.(YMap)
	if !ok {
		return errors.New("not an object")
	}
	*m = ym
	return nil
}

// JSONTree decodes JSON into the tree types: objects as YMap (in order), arrays as []any, numbers as float64.
func JSONTree(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := jsonValue(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err == nil {
		return nil, errors.New("invalid JSON: trailing data")
	}
	return v, nil
}

func jsonValue(d *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("nested too deep")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		switch x {
		case '{':
			m := YMap{}
			for d.More() {
				kt, err := d.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := jsonValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				m.Set(k, v)
			}
			_, err := d.Token()
			return m, err
		case '[':
			l := []any{}
			for d.More() {
				v, err := jsonValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			_, err := d.Token()
			return l, err
		}
		return nil, fmt.Errorf("unexpected %v", x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return x.String(), nil
		}
		return f, nil
	}
	return t, nil // string, bool, nil
}

// ---- reading ----------------------------------------------------------------------------------------------

type yamlReader struct {
	lines []string
	i     int
	depth int
}

// ParseYAML reads a YAML document (the subset above) into a tree. An empty document is an empty YMap.
func ParseYAML(src string) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("YAML: %v", r)
		}
	}()
	src = strings.TrimPrefix(src, "\ufeff")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\t", "  ")
	y := &yamlReader{lines: strings.Split(src, "\n")}
	y.skip()
	if y.i < len(y.lines) && strings.TrimSpace(y.lines[y.i]) == "---" {
		y.i++
		y.skip()
	}
	if y.i >= len(y.lines) {
		return YMap{}, nil
	}
	v, err := y.node(indentOf(y.lines[y.i]))
	if err != nil {
		return nil, err
	}
	y.skip()
	if y.i < len(y.lines) && strings.TrimSpace(y.lines[y.i]) != "..." && strings.TrimSpace(y.lines[y.i]) != "---" {
		return nil, fmt.Errorf("YAML line %d: unexpected %q", y.i+1, strings.TrimSpace(y.lines[y.i]))
	}
	return v, nil
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// skip moves past blank and comment lines.
func (y *yamlReader) skip() {
	for y.i < len(y.lines) {
		t := strings.TrimSpace(y.lines[y.i])
		if t != "" && !strings.HasPrefix(t, "#") {
			return
		}
		y.i++
	}
}

func isItem(t string) bool { return t == "-" || strings.HasPrefix(t, "- ") }

// node reads the block node whose first line is the current one, indented col.
func (y *yamlReader) node(col int) (any, error) {
	y.depth++
	defer func() { y.depth-- }()
	if y.depth > 64 {
		return nil, errors.New("YAML nested too deep")
	}
	t := strings.TrimSpace(y.lines[y.i])
	if isItem(t) {
		return y.list(col)
	}
	if _, _, ok := cutYAMLKey(t); ok {
		return y.mapping(col)
	}
	// a scalar (possibly a flow collection over several lines)
	y.i++
	return y.inlineValue(t, col-1)
}

func (y *yamlReader) mapping(col int) (any, error) {
	m := YMap{}
	for {
		y.skip()
		if y.i >= len(y.lines) {
			return m, nil
		}
		l := y.lines[y.i]
		ind := indentOf(l)
		if ind < col {
			return m, nil
		}
		t := strings.TrimSpace(l)
		if ind > col {
			return nil, fmt.Errorf("YAML line %d: bad indentation", y.i+1)
		}
		if isItem(t) {
			return m, nil // a list at this column belongs to the parent (key:\n- item)
		}
		k, rest, ok := cutYAMLKey(t)
		if !ok {
			return nil, fmt.Errorf("YAML line %d: expected key: value", y.i+1)
		}
		y.i++
		v, err := y.value(rest, col, true)
		if err != nil {
			return nil, err
		}
		m.Set(k, v)
	}
}

func (y *yamlReader) list(col int) (any, error) {
	l := []any{}
	for {
		y.skip()
		if y.i >= len(y.lines) {
			return l, nil
		}
		line := y.lines[y.i]
		ind := indentOf(line)
		t := strings.TrimSpace(line)
		if ind < col || ind == col && !isItem(t) {
			return l, nil
		}
		if ind > col {
			return nil, fmt.Errorf("YAML line %d: bad indentation", y.i+1)
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(t, "-"), " ")
		rest = strings.TrimLeft(rest, " ")
		if rest == "" || strings.HasPrefix(rest, "#") {
			y.i++
			v, err := y.value("", col, false)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
			continue
		}
		// "- key: v" or "- - x": the item is a block node starting at the content's column
		c := ind + (len(t) - len(rest))
		if _, _, isKey := cutYAMLKey(rest); isKey || isItem(rest) {
			y.lines[y.i] = strings.Repeat(" ", c) + rest
			v, err := y.node(c)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
			continue
		}
		y.i++
		if rest[0] == '|' || rest[0] == '>' {
			l = append(l, y.blockScalar(stripYAMLComment(rest), col))
			continue
		}
		v, err := y.inlineValue(rest, col)
		if err != nil {
			return nil, err
		}
		l = append(l, v)
	}
}

// value reads what follows "key:" (rest) on the line just consumed: an inline value, a block scalar, or a nested
// block. inMap: a list may start at the key's own column.
func (y *yamlReader) value(rest string, col int, inMap bool) (any, error) {
	rest = stripYAMLComment(rest)
	if rest != "" {
		if rest[0] == '|' || rest[0] == '>' {
			return y.blockScalar(rest, col), nil
		}
		return y.inlineValue(rest, col)
	}
	y.skip()
	if y.i >= len(y.lines) {
		return nil, nil
	}
	l := y.lines[y.i]
	ind := indentOf(l)
	if ind > col || inMap && ind == col && isItem(strings.TrimSpace(l)) {
		return y.node(ind)
	}
	return nil, nil
}

// inlineValue reads a scalar or flow collection that starts on the line just consumed (s), continuing on the
// next lines while brackets are open or a quoted string isn't closed.
func (y *yamlReader) inlineValue(s string, col int) (any, error) {
	s = strings.TrimSpace(s)
	if s != "" && (s[0] == '[' || s[0] == '{' || s[0] == '"' || s[0] == '\'') {
		for !flowClosed(s) && y.i < len(y.lines) && indentOf(y.lines[y.i]) > col {
			s += " " + strings.TrimSpace(y.lines[y.i])
			y.i++
		}
		if s[0] == '[' || s[0] == '{' {
			p := &flowParser{s: s}
			v, err := p.value(0)
			if err != nil {
				return nil, err
			}
			p.space()
			if p.i < len(p.s) && p.s[p.i] != '#' {
				return nil, fmt.Errorf("YAML: unexpected %q after %s", p.s[p.i:], s[:p.i])
			}
			return v, nil
		}
		end := quotedEnd(s)
		if end < 0 {
			return nil, fmt.Errorf("YAML: unclosed quote in %s", s)
		}
		return yamlUnquote(s[:end+1]), nil
	}
	s = stripYAMLComment(s)
	// a plain scalar may continue on more indented lines
	for y.i < len(y.lines) {
		l := y.lines[y.i]
		t := strings.TrimSpace(l)
		if t == "" || indentOf(l) <= col || strings.HasPrefix(t, "#") {
			break
		}
		if _, _, isKey := cutYAMLKey(t); isKey || isItem(t) {
			break
		}
		s += " " + stripYAMLComment(t)
		y.i++
	}
	return scalar(s), nil
}

// blockScalar reads a | or > scalar whose header is h, indented more than col.
func (y *yamlReader) blockScalar(h string, col int) string {
	fold := h[0] == '>'
	chomp := byte(0)
	for _, c := range h[1:] {
		if c == '-' || c == '+' {
			chomp = byte(c)
		}
	}
	var lines []string
	ind := -1
	for y.i < len(y.lines) {
		l := y.lines[y.i]
		if strings.TrimSpace(l) == "" {
			lines = append(lines, "")
			y.i++
			continue
		}
		n := indentOf(l)
		if n <= col || ind >= 0 && n < ind {
			break
		}
		if ind < 0 {
			ind = n
		}
		lines = append(lines, l[ind:])
		y.i++
	}
	trail := 0
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
		trail++
	}
	var b strings.Builder
	for i, l := range lines {
		switch {
		case i == 0:
		case !fold:
			b.WriteByte('\n')
		case l == "":
			b.WriteByte('\n')
			continue
		case lines[i-1] == "":
		case strings.HasPrefix(l, " ") || strings.HasPrefix(lines[i-1], " "):
			b.WriteByte('\n')
		default:
			b.WriteByte(' ')
		}
		b.WriteString(l)
	}
	s := b.String()
	switch {
	case len(lines) == 0:
		return ""
	case chomp == '-':
	case chomp == '+':
		s += strings.Repeat("\n", trail+1)
	default:
		s += "\n"
	}
	return s
}

// cutYAMLKey splits "key: rest" (or "key:"); the key may be quoted. ok=false: not a key line.
func cutYAMLKey(t string) (key, rest string, ok bool) {
	if t == "" || t[0] == '[' || t[0] == '{' || t[0] == '#' || isItem(t) {
		return "", "", false
	}
	if t[0] == '"' || t[0] == '\'' {
		end := quotedEnd(t)
		if end < 0 {
			return "", "", false
		}
		after := strings.TrimLeft(t[end+1:], " ")
		if after == ":" || strings.HasPrefix(after, ": ") {
			return yamlUnquote(t[:end+1]), strings.TrimSpace(after[1:]), true
		}
		return "", "", false
	}
	depth := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '(':
			depth++
		case ')':
			depth--
		case '"', '\'':
			if i > 0 && t[i-1] != ' ' && t[i-1] != '(' && t[i-1] != ',' {
				continue
			}
			if e := quotedEnd(t[i:]); e > 0 {
				i += e
			}
		case '#':
			if i > 0 && t[i-1] == ' ' {
				return "", "", false
			}
		case ':':
			if depth == 0 && (i == len(t)-1 || t[i+1] == ' ') {
				return strings.TrimSpace(t[:i]), strings.TrimSpace(t[i+1:]), true
			}
		}
	}
	return "", "", false
}

// quotedEnd is the index of the quote closing the string s starts with, or -1.
func quotedEnd(s string) int {
	q := s[0]
	for i := 1; i < len(s); i++ {
		switch {
		case q == '"' && s[i] == '\\':
			i++
		case s[i] == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'':
			i++
		case s[i] == q:
			return i
		}
	}
	return -1
}

func yamlUnquote(s string) string {
	if s[0] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	var out string
	if json.Unmarshal([]byte(s), &out) == nil {
		return out
	}
	// YAML escapes JSON lacks (\x41, \', …): keep the text, unescaping what is simple
	r := strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n", `\t`, "\t", `\'`, "'", `\/`, "/")
	return r.Replace(s[1 : len(s)-1])
}

// stripYAMLComment removes a trailing " # comment" outside quotes.
func stripYAMLComment(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		return ""
	}
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == '\\' && q == '"' {
				i++
			} else if c == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
			} else if c == q {
				q = 0
			}
		case (c == '"' || c == '\'') && (i == 0 || strings.IndexByte(" [{,:(", s[i-1]) >= 0):
			q = c
		case c == '#' && i > 0 && s[i-1] == ' ':
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// flowClosed: every bracket and quote of s is closed.
func flowClosed(s string) bool {
	depth := 0
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == '\\' && q == '"' {
				i++
			} else if c == q {
				if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					q = 0
				}
			}
		case c == '"' || c == '\'':
			q = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		}
	}
	return q == 0 && depth <= 0
}

type flowParser struct {
	s string
	i int
}

func (p *flowParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\n') {
		p.i++
	}
}

func (p *flowParser) value(depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("YAML nested too deep")
	}
	p.space()
	if p.i >= len(p.s) {
		return nil, errors.New("YAML: unexpected end of a [ ] or { } value")
	}
	switch p.s[p.i] {
	case '[':
		p.i++
		l := []any{}
		for {
			p.space()
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				return l, nil
			}
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
			p.space()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				return l, nil
			}
			return nil, errors.New("YAML: expected , or ] in " + p.s)
		}
	case '{':
		p.i++
		m := YMap{}
		for {
			p.space()
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				return m, nil
			}
			k, err := p.key()
			if err != nil {
				return nil, err
			}
			p.space()
			var v any
			if p.i < len(p.s) && p.s[p.i] == ':' {
				p.i++
				p.space()
				if p.i < len(p.s) && p.s[p.i] != ',' && p.s[p.i] != '}' {
					if v, err = p.value(depth + 1); err != nil {
						return nil, err
					}
				}
			}
			m.Set(k, v)
			p.space()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				return m, nil
			}
			return nil, errors.New("YAML: expected , or } in " + p.s)
		}
	case '"', '\'':
		e := quotedEnd(p.s[p.i:])
		if e < 0 {
			return nil, errors.New("YAML: unclosed quote in " + p.s)
		}
		s := yamlUnquote(p.s[p.i : p.i+e+1])
		p.i += e + 1
		return s, nil
	}
	// plain: up to , ] } outside parentheses and quotes (expressions like f("a", "b") stay whole)
	start, depthP := p.i, 0
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '"' || c == '\'' {
			if e := quotedEnd(p.s[p.i:]); e > 0 {
				p.i += e + 1
				continue
			}
		}
		if c == '(' {
			depthP++
		} else if c == ')' {
			depthP--
		} else if depthP <= 0 && (c == ',' || c == ']' || c == '}') {
			break
		}
		p.i++
	}
	return scalar(p.s[start:p.i]), nil
}

func (p *flowParser) key() (string, error) {
	p.space()
	if p.i < len(p.s) && (p.s[p.i] == '"' || p.s[p.i] == '\'') {
		e := quotedEnd(p.s[p.i:])
		if e < 0 {
			return "", errors.New("YAML: unclosed quote in " + p.s)
		}
		k := yamlUnquote(p.s[p.i : p.i+e+1])
		p.i += e + 1
		return k, nil
	}
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ',' || c == '}' || c == ':' && (p.i+1 == len(p.s) || strings.IndexByte(" ,}", p.s[p.i+1]) >= 0) {
			break
		}
		p.i++
	}
	return strings.TrimSpace(p.s[start:p.i]), nil
}

// ---- writing ----------------------------------------------------------------------------------------------

// WriteYAML writes a tree as block YAML (two-space indents, lists indented under their key, as Obsidian does).
func WriteYAML(v any) string {
	var b strings.Builder
	switch x := v.(type) {
	case YMap:
		if len(x) == 0 {
			return "{}\n"
		}
		writeYMap(&b, x, 0, false)
	case []any:
		if len(x) == 0 {
			return "[]\n"
		}
		writeYList(&b, x, 0)
	default:
		b.WriteString(yamlString(v, 0))
		b.WriteByte('\n')
	}
	return b.String()
}

// writeYMap writes m's keys at indent ind; inline: the first key goes where the writer is (after "- ").
func writeYMap(b *strings.Builder, m YMap, ind int, inline bool) {
	pad := strings.Repeat(" ", ind)
	for i, p := range m {
		if i > 0 || !inline {
			b.WriteString(pad)
		}
		b.WriteString(yamlKey(p.Key))
		b.WriteByte(':')
		writeYChild(b, p.Val, ind)
	}
}

// writeYChild writes the value after "key:" or "-".
func writeYChild(b *strings.Builder, v any, ind int) {
	switch x := v.(type) {
	case YMap:
		if len(x) == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteByte('\n')
		writeYMap(b, x, ind+2, false)
	case []any:
		if len(x) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteByte('\n')
		writeYList(b, x, ind+2)
	case nil:
		b.WriteByte('\n')
	default:
		b.WriteByte(' ')
		b.WriteString(yamlString(v, ind))
		b.WriteByte('\n')
	}
}

func writeYList(b *strings.Builder, l []any, ind int) {
	pad := strings.Repeat(" ", ind)
	for _, it := range l {
		b.WriteString(pad)
		b.WriteByte('-')
		switch x := it.(type) {
		case YMap:
			if len(x) == 0 {
				b.WriteString(" {}\n")
				continue
			}
			b.WriteByte(' ')
			writeYMap(b, x, ind+2, true)
		case []any:
			if len(x) == 0 {
				b.WriteString(" []\n")
				continue
			}
			b.WriteByte('\n')
			writeYList(b, x, ind+2)
		case nil:
			b.WriteString(" null\n")
		default:
			b.WriteByte(' ')
			b.WriteString(yamlString(it, ind))
			b.WriteByte('\n')
		}
	}
}

// yamlString writes a scalar: plain when that reads back the same, single quoted when it holds no line breaks,
// a | block for multi-line text, else double quoted.
func yamlString(v any, ind int) string {
	s, ok := v.(string)
	if !ok {
		if f, isF := v.(float64); isF && (math.IsInf(f, 0) || math.IsNaN(f)) {
			return strconv.Quote(fmt.Sprint(f))
		}
		return yamlScalar(v)
	}
	if !plainNeedsQuote(s) && !strings.Contains(s, `"`) {
		return s
	}
	if strings.Contains(s, "\n") && !strings.ContainsAny(s, "\r\t") && strings.TrimRight(s, "\n") != "" &&
		!strings.HasPrefix(s, " ") {
		body := strings.TrimSuffix(s, "\n")
		head := "|"
		switch {
		case !strings.HasSuffix(s, "\n"):
			head = "|-"
		case strings.HasSuffix(body, "\n"):
			head = "|+"
			body = s[:len(s)-1]
		}
		pad := strings.Repeat(" ", ind+2)
		var b strings.Builder
		b.WriteString(head)
		for _, l := range strings.Split(body, "\n") {
			b.WriteByte('\n')
			if l != "" {
				b.WriteString(pad)
				b.WriteString(l)
			}
		}
		return b.String()
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			q, _ := json.Marshal(s)
			return string(q)
		}
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func plainNeedsQuote(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	switch s[0] {
	case '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`', '?', ',':
		return true
	case '-':
		if len(s) == 1 || s[1] == ' ' || s == "---" {
			return true
		}
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, ":") {
		return true
	}
	if _, isStr := scalar(s).(string); !isStr || phoneLike(s) {
		return true
	}
	return false
}
