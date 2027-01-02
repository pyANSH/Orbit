// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Markdown notes, Obsidian style: an optional YAML front matter block ("---" lines) holding properties, then the
// body. Only the YAML that properties use is understood (scalars, inline and block lists); any other value is kept
// verbatim and written back unchanged.

// prop is one front matter key: its parsed value, or raw lines kept verbatim (nested maps, block strings).
type prop struct {
	key   string
	value any      // string, float64, bool, nil or []any
	raw   []string // non-nil: lines kept as they were (value is then a string of them, for reading)
}

type frontMatter struct {
	props []prop
}

func (f *frontMatter) get(k string) (any, bool) {
	for _, p := range f.props {
		if p.key == k && k != "" {
			return p.value, true
		}
	}
	return nil, false
}

func (f *frontMatter) set(k string, v any) {
	for i := range f.props {
		if f.props[i].key == k && k != "" {
			f.props[i] = prop{key: k, value: v}
			return
		}
	}
	f.props = append(f.props, prop{key: k, value: v})
}

func (f *frontMatter) del(k string) {
	f.props = slices.DeleteFunc(f.props, func(p prop) bool { return p.key == k && k != "" })
}

// spelling is the key of the property called k in any case ("Status" for "status"), or k when there is none: one
// property is never written twice, as Obsidian's names ignore case too.
func (f *frontMatter) spelling(k string) string {
	if _, ok := f.get(k); ok {
		return k
	}
	for _, p := range f.props {
		if p.key != "" && strings.EqualFold(p.key, k) {
			return p.key
		}
	}
	return k
}

func (f *frontMatter) asMap() map[string]any {
	m := make(map[string]any, len(f.props))
	for _, p := range f.props {
		if p.key != "" {
			m[p.key] = p.value
		}
	}
	return m
}

func (f *frontMatter) hasText() bool {
	for _, p := range f.props {
		for _, l := range p.raw {
			if strings.TrimSpace(l) != "" {
				return true
			}
		}
	}
	return false
}

func (f *frontMatter) keys() []string {
	ks := make([]string, 0, len(f.props))
	for _, p := range f.props {
		if p.key != "" {
			ks = append(ks, p.key)
		}
	}
	return ks
}

// splitFrontMatter returns the front matter lines (nil = none) and the body.
func splitFrontMatter(content string) (fm []string, body string) {
	c := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(c, "---\n") && !strings.HasPrefix(c, "---\r\n") {
		return nil, content
	}
	rest := c[strings.IndexByte(c, '\n')+1:]
	lines := []string{} // non-nil: an empty block is still front matter
	for {
		i := strings.IndexByte(rest, '\n')
		line := rest
		if i >= 0 {
			line = rest[:i]
		}
		t := strings.TrimRight(line, "\r")
		if t == "---" || t == "..." {
			if i < 0 {
				return lines, ""
			}
			return lines, rest[i+1:]
		}
		lines = append(lines, t)
		if i < 0 {
			return nil, content // never closed: not front matter
		}
		rest = rest[i+1:]
	}
}

// parseFrontMatter keeps every line verbatim (prop.raw), so writing properties back changes only the keys that
// were set: comments, number spellings and anything not understood stay as they were.
func parseFrontMatter(lines []string) frontMatter {
	var f frontMatter
	for i := 0; i < len(lines); {
		line := lines[i]
		t := strings.TrimSpace(line)
		k, v, found := cutKey(line)
		if t == "" || strings.HasPrefix(t, "#") || line[0] == ' ' || line[0] == '\t' || line[0] == '-' || !found || k == "" {
			f.props = append(f.props, prop{raw: []string{line}}) // blank, comment, stray line: kept as is
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || lines[j][0] == ' ' || lines[j][0] == '\t' || strings.HasPrefix(lines[j], "- ") || lines[j] == "-") {
			j++
		}
		for j > i+1 && strings.TrimSpace(lines[j-1]) == "" { // trailing blank lines belong to nobody
			j--
		}
		block := lines[i+1 : j]
		raw := append([]string{line}, block...)
		var val any
		switch propForm(v, block) {
		case formList:
			items := make([]any, 0, len(block))
			for _, b := range block {
				if b = strings.TrimSpace(b); b != "" {
					items = append(items, scalar(strings.TrimSpace(strings.TrimPrefix(b, "-"))))
				}
			}
			val = items
		case formRaw:
			val = rawValue(v, block)
		case formInline:
			v, _ = inlineSource(v)
			val = inlineList(v[1 : len(v)-1])
		default:
			val = scalar(v)
		}
		f.props = append(f.props, prop{key: k, value: val, raw: raw})
		i = j // j > i: the loop always advances
	}
	return f
}

// How a property's value is written.
const (
	formScalar = iota
	formList   // a block list
	formInline // [a, b]
	formRaw    // kept as text: block strings, maps, values over several lines
)

// propForm is how a property is written: v follows its key, block is its more indented lines.
func propForm(v string, block []string) int {
	switch {
	case v == "" && len(block) > 0 && allListItems(block):
		return formList
	case len(block) > 0 || strings.HasPrefix(v, "|") || strings.HasPrefix(v, ">") || strings.HasPrefix(v, "{"):
		return formRaw
	}
	if _, ok := inlineSource(v); ok {
		return formInline
	}
	return formScalar
}

// inlineSource is the [a, b] that v is, without a comment after it.
func inlineSource(v string) (string, bool) {
	if !strings.HasPrefix(v, "[") {
		return "", false
	}
	if !strings.HasSuffix(v, "]") {
		v = stripYAMLComment(v)
	}
	return v, len(v) > 1 && strings.HasSuffix(v, "]")
}

// cutKey splits "key: value", where the key may be quoted (and then hold ":").
func cutKey(line string) (key, value string, ok bool) {
	if line != "" && (line[0] == '"' || line[0] == '\'') {
		q := line[0]
		for i := 1; i < len(line); i++ {
			if line[i] == '\\' && q == '"' {
				i++
				continue
			}
			if line[i] == q {
				rest := strings.TrimLeft(line[i+1:], " ")
				if !strings.HasPrefix(rest, ":") {
					return "", "", false
				}
				return unquote(line[:i+1]), strings.TrimSpace(rest[1:]), true
			}
		}
		return "", "", false
	}
	k, v, found := strings.Cut(line, ":")
	return strings.TrimSpace(k), strings.TrimSpace(v), found
}

func allListItems(block []string) bool {
	n := 0
	for _, b := range block {
		t := strings.TrimSpace(b)
		if t == "" {
			continue
		}
		if t != "-" && !strings.HasPrefix(t, "- ") {
			return false
		}
		if v := strings.TrimSpace(strings.TrimPrefix(t, "-")); strings.HasSuffix(v, ":") || strings.Contains(v, ": ") && !isQuoted(v) {
			return false // a list of maps
		}
		n++
	}
	return n > 0
}

func rawValue(v string, block []string) string {
	var b strings.Builder
	if v != "" && v != "|" && v != ">" && !strings.HasPrefix(v, "|") && !strings.HasPrefix(v, ">") {
		b.WriteString(v)
	}
	for _, l := range block {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimSpace(l))
	}
	return strings.TrimSpace(b.String())
}

func isQuoted(s string) bool {
	return len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'')
}

func unquote(s string) string {
	if !isQuoted(s) {
		return s
	}
	if s[0] == '"' {
		var out string
		if json.Unmarshal([]byte(s), &out) == nil {
			return out
		}
		return s[1 : len(s)-1]
	}
	return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
}

// quotedToken is the quoted string v starts with when only a comment follows it; ok=false otherwise.
func quotedToken(v string) (tok string, ok bool) {
	if v == "" || v[0] != '"' && v[0] != '\'' {
		return "", false
	}
	e := quotedEnd(v)
	if e < 0 {
		return "", false
	}
	rest := strings.TrimLeft(v[e+1:], " \t")
	return v[:e+1], rest == "" || rest[0] == '#' && len(rest) < len(v[e+1:])
}

// scalar reads one YAML scalar: quoted strings, null, booleans, numbers, else the plain string. A number with a
// leading "+" or 0 is text (phoneLike).
func scalar(v string) any {
	v = strings.TrimSpace(v)
	if tok, ok := quotedToken(v); ok {
		return unquote(tok)
	}
	if isQuoted(v) {
		return unquote(v)
	}
	if i := strings.Index(v, " #"); i >= 0 { // a trailing comment
		v = strings.TrimSpace(v[:i])
	}
	switch v {
	case "", "~", "null", "Null", "NULL":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}
	if looksNumeric(v) && !phoneLike(v) {
		if f, err := strconv.ParseFloat(v, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			return f
		}
	}
	return v
}

// phoneLike: v is digits with a leading "+", or a 0 before another digit. As a number it would lose those (phone
// numbers, codes), so it is text.
func phoneLike(v string) bool {
	if len(v) < 2 || v[0] != '+' && (v[0] != '0' || v[1] < '0' || v[1] > '9') || !looksNumeric(v) {
		return false
	}
	_, err := strconv.ParseFloat(v, 64)
	return err == nil
}

func looksNumeric(v string) bool {
	if v == "" {
		return false
	}
	for i, r := range v {
		if !(unicode.IsDigit(r) || r == '.' || (r == '-' || r == '+') && i == 0 || r == 'e' || r == 'E') {
			return false
		}
	}
	return unicode.IsDigit(rune(v[len(v)-1]))
}

func inlineList(s string) []any {
	var out []any
	var cur strings.Builder
	var q byte
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, scalar(t))
		}
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			cur.WriteByte(c)
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
			cur.WriteByte(c)
		case c == ',':
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	if out == nil {
		out = []any{}
	}
	return out
}

// render writes the front matter block (with its "---" lines), or "" when there are no properties.
func (f *frontMatter) render() string {
	if len(f.keys()) == 0 && !f.hasText() {
		return ""
	}
	var b strings.Builder
	b.WriteString("---\n")
	for _, p := range f.props {
		if p.raw != nil {
			for _, l := range p.raw {
				b.WriteString(l)
				b.WriteByte('\n')
			}
			continue
		}
		b.WriteString(yamlKey(p.key))
		b.WriteByte(':')
		switch v := p.value.(type) {
		case nil:
			b.WriteByte('\n')
		case []any:
			if len(v) == 0 {
				b.WriteString(" []\n")
				continue
			}
			b.WriteByte('\n')
			for _, it := range v {
				b.WriteString("  - ")
				b.WriteString(yamlScalar(it))
				b.WriteByte('\n')
			}
		default:
			b.WriteByte(' ')
			b.WriteString(yamlScalar(v))
			b.WriteByte('\n')
		}
	}
	b.WriteString("---\n")
	return b.String()
}

func yamlKey(k string) string {
	if k == "" || strings.ContainsAny(k, ":#\"'\n[]{},&*!|>%@`") || strings.TrimSpace(k) != k {
		b, _ := json.Marshal(k)
		return string(b)
	}
	return k
}

func yamlScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case string:
		if needsQuote(x) {
			return jsonText(x)
		}
		return x
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// jsonText is s as a double-quoted string, with &, < and > as they are ("[[R & D]]").
func jsonText(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func needsQuote(s string) bool {
	if s == "" || strings.TrimSpace(s) != s || strings.ContainsAny(s, "\n\r\t\"") {
		return true
	}
	switch s[0] {
	case '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '%', '@', '`', '-', '?', ',':
		return true
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, ":") {
		return true
	}
	if _, isStr := scalar(s).(string); !isStr || phoneLike(s) {
		return true // "true", "12", "null" stay strings; other apps would read +15550100 as a number
	}
	return false
}

// ---- body: title, tags, links -----------------------------------------------------------------------------

var (
	headingRe = regexp.MustCompile(`(?m)^#\s+(.+?)\s*#*\s*$`)
	tagRe     = regexp.MustCompile(`(?:^|[\s(,;])#([\p{L}\p{N}_][\p{L}\p{N}_/-]*)`)
	wikiRe    = regexp.MustCompile(`!?\[\[([^\[\]|#\n]*)(#[^\[\]|\n]*)?(?:\|([^\[\]\n]*))?\]\]`)
	mdLinkRe  = regexp.MustCompile(`!?\[[^\]\n]*\]\(\s*(?:<([^<>\n]+)>|([^)\s<>]+))(?:\s+"[^"]*")?\s*\)`) // (path) or (<path with spaces>)
)

// stripCode blanks fenced code blocks and inline code so tags and links inside them aren't read.
func stripCode(body string) string { return blankCode(body, false) }

// blankCode is stripCode; sameLen: fenced lines become as many spaces, so every offset stays.
func blankCode(body string, sameLen bool) string {
	if !strings.Contains(body, "`") {
		return body
	}
	var b strings.Builder
	b.Grow(len(body))
	inFence := false
	fence := ""
	blank := func(line string) {
		if sameLen {
			n := len(strings.TrimSuffix(line, "\n"))
			b.WriteString(strings.Repeat(" ", n))
			b.WriteString(line[n:])
			return
		}
		b.WriteString("\n")
	}
	for _, line := range strings.SplitAfter(body, "\n") {
		t := strings.TrimSpace(line)
		if !inFence && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			inFence, fence = true, t[:3]
			blank(line)
			continue
		}
		if inFence {
			if strings.HasPrefix(t, fence) {
				inFence = false
			}
			blank(line)
			continue
		}
		// inline code spans
		out := []byte(line)
		in := false
		for i := range out {
			if out[i] == '`' {
				in = !in
				out[i] = ' '
			} else if in && out[i] != '\n' {
				out[i] = ' '
			}
		}
		b.Write(out)
	}
	return b.String()
}

// noteTitle: front matter "title", else the first "# heading", else the file name.
func noteTitle(fm *frontMatter, body, name string) string {
	if v, ok := fm.get("title"); ok {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	if m := headingRe.FindStringSubmatch(stripCode(body)); m != nil {
		return strings.TrimSpace(m[1])
	}
	return strings.TrimSuffix(name, ".md")
}

// noteTags: front matter "tags"/"tag" plus #tags in the body, without the "#", deduplicated case-insensitively.
func noteTags(fm *frontMatter, body string) []string {
	var tags []string
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")), "/")
		if t == "" || isAllDigits(t) {
			return
		}
		if k := strings.ToLower(t); !seen[k] {
			seen[k] = true
			tags = append(tags, t)
		}
	}
	for _, key := range []string{"tags", "tag"} {
		v, ok := fm.get(key)
		if !ok {
			continue
		}
		switch x := v.(type) {
		case []any:
			for _, it := range x {
				if s, ok := it.(string); ok {
					add(s)
				}
			}
		case string:
			for _, s := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
				add(s)
			}
		}
	}
	for _, m := range tagRe.FindAllStringSubmatch(stripCode(body), -1) {
		add(m[1])
	}
	return tags
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// noteLinks: the raw targets of the [[wiki links]] in the properties, then of the body's [[wiki links]], ![[embeds]]
// and relative markdown links, in order, deduplicated.
func noteLinks(fm *frontMatter, body string) []string {
	body = stripCode(body)
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	prop := func(v any) {
		if s, ok := v.(string); ok {
			for _, m := range wikiRe.FindAllStringSubmatch(s, -1) {
				add(m[1])
			}
		}
	}
	for _, p := range fm.props {
		if l, ok := p.value.([]any); ok {
			for _, it := range l {
				prop(it)
			}
		} else if p.key != "" {
			prop(p.value)
		}
	}
	for _, m := range wikiRe.FindAllStringSubmatch(body, -1) {
		add(m[1])
	}
	for _, m := range mdLinkRe.FindAllStringSubmatch(body, -1) {
		t := m[1] + m[2]
		if strings.Contains(t, "://") || strings.HasPrefix(t, "mailto:") || strings.HasPrefix(t, "#") {
			continue
		}
		if i := strings.IndexByte(t, '#'); i >= 0 {
			t = t[:i]
		}
		if u, err := urlUnescape(t); err == nil {
			t = u
		}
		add(t)
	}
	return out
}

func urlUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			n, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return s, err
			}
			b.WriteByte(byte(n))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

// SetProps merges props into a note's front matter (a nil value removes the key) and returns the new content. A
// property the note has in another case keeps its spelling; a byte order mark and Windows line ends stay.
func SetProps(content string, props map[string]any) string {
	plain, bom := strings.CutPrefix(content, "\ufeff")
	first, _, _ := strings.Cut(plain, "\n")
	out := setProps(plain, props, strings.HasSuffix(first, "\r"))
	if bom {
		out = "\ufeff" + out
	}
	return out
}

func setProps(content string, props map[string]any, crlf bool) string {
	lines, body := splitFrontMatter(content)
	fm := parseFrontMatter(lines)
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if strings.TrimSpace(k) == "" {
			continue
		}
		v := normalizeValue(props[k])
		if props[k] == nil {
			fm.del(fm.spelling(k))
			continue
		}
		fm.set(fm.spelling(k), v)
	}
	if lines == nil {
		body = content
	}
	head := fm.render()
	if crlf {
		head = strings.ReplaceAll(head, "\n", "\r\n")
	}
	return head + body
}

// normalizeValue turns JSON values into front matter values: numbers to float64, lists to []any of scalars,
// objects to their JSON text.
func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil, string, bool, float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, it := range x {
			switch it.(type) {
			case []any, map[string]any:
				b, _ := json.Marshal(it)
				out = append(out, string(b))
			default:
				out = append(out, normalizeValue(it))
			}
		}
		return out
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
