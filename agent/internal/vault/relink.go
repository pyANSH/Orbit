// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"os"
	"path"
	"strings"
	"time"
)

// After a move (MoveBy), the wikilinks that pointed to a moved note and no longer find it are rewritten, in text and
// in properties. Everything else in the linking note stays byte for byte: labels, headings, code, line ends, comments
// and the other values of a list.

// relinkLocked rewrites note p's wikilinks whose target is a key of targets (as written) to the new paths; v.mu is
// held and the index is the one after the move.
func (v *Vault) relinkLocked(p string, targets map[string]string) {
	fp, err := v.abs(p)
	if err != nil {
		return
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return
	}
	content := relink(string(b), func(target string) string {
		nu, ok := targets[strings.TrimSpace(target)]
		if !ok || v.resolve(target, p) == nu {
			return target
		}
		return v.linkTarget(target, nu, p)
	})
	if content != string(b) {
		_ = v.writeLocked(p, strings.NewReader(content), time.Time{})
	}
}

// linkTarget is how a link written old, in the note from, names the note nu: by its file name when it had no folder
// and that finds it, else by its path (with .md only when it had one).
func (v *Vault) linkTarget(old, nu, from string) string {
	if strings.ContainsAny(nu, "#|[]") { // no wikilink can hold it
		return old
	}
	// "\|" inside a table: the backslash is the table's, not the target's
	old, esc := strings.CutSuffix(strings.TrimSpace(old), `\`)
	tail := ""
	if esc {
		tail = `\`
	}
	noExt := nu
	if isNote(nu) {
		noExt = strings.TrimSuffix(nu, path.Ext(nu))
	}
	if !strings.ContainsAny(old, `/\`) {
		if name := path.Base(noExt); v.resolve(name, from) == nu {
			return name + tail
		}
	} else if isNote(old) {
		return nu + tail
	}
	if v.resolve(noExt, from) != nu { // another file has that path without .md
		return nu + tail
	}
	return noExt + tail
}

// relink passes the target of every wikilink of a note, in its properties and its text (not in code), through f.
func relink(content string, f func(string) string) string {
	head, body := content, ""
	lines, rest := splitFrontMatter(content)
	if lines == nil {
		head, body = "", content
	} else {
		head, body = content[:len(content)-len(rest)], rest
		head = relinkProps(head, f)
	}
	return head + relinkText(body, blankCode(body, true), f)
}

// relinkText rewrites the wikilinks of s found in mask, a text of the same length.
func relinkText(s, mask string, f func(string) string) string {
	var b strings.Builder
	at := 0
	for _, m := range wikiRe.FindAllStringSubmatchIndex(mask, -1) {
		t := s[m[2]:m[3]]
		if strings.TrimSpace(t) == "" {
			continue
		}
		if nu := f(t); nu != t {
			b.WriteString(s[at:m[2]])
			b.WriteString(nu)
			at = m[3]
		}
	}
	if at == 0 {
		return s
	}
	b.WriteString(s[at:])
	return b.String()
}

// relinkProps does it in a front matter block (its "---" lines included).
func relinkProps(head string, f func(string) string) string {
	var ends []string
	lines := strings.SplitAfter(head, "\n")
	for i, l := range lines {
		t := strings.TrimRight(l, "\r\n")
		ends = append(ends, l[len(t):])
		lines[i] = t
	}
	last := len(lines) - 1
	if lines[last] == "" && last > 0 {
		last--
	}
	inner := lines[1:last]
	fm := parseFrontMatter(inner)
	at := 0
	for _, p := range fm.props {
		n := len(p.raw)
		if p.key != "" {
			relinkProp(inner[at:at+n], f)
		}
		at += n
	}
	var b strings.Builder
	for i, l := range lines {
		b.WriteString(l)
		b.WriteString(ends[i])
	}
	return b.String()
}

// relinkProp rewrites one property's lines in place. A changed value is written again as a property is (yamlScalar);
// what is kept as text (block strings, maps) only gets the new target.
func relinkProp(lines []string, f func(string) string) {
	_, val, _ := cutKey(lines[0])
	line := strings.TrimRight(lines[0], " \t")
	start := line[:len(line)-len(val)]
	text := func(s string) string { return relinkText(s, s, f) }
	switch propForm(val, lines[1:]) {
	case formScalar:
		if nu := relinkToken(val, false, text); nu != val {
			lines[0] = start + nu
		}
	case formInline:
		src, _ := inlineSource(val)
		if nu := relinkInline(src, text); nu != src {
			lines[0] = start + nu + val[len(src):]
		}
	case formList:
		for i := 1; i < len(lines); i++ {
			item := strings.TrimLeft(lines[i], " \t")
			if item == "" {
				continue
			}
			rest := strings.TrimLeft(item[1:], " \t") // after the "-"
			tok := strings.TrimRight(rest, " \t")
			if nu := relinkToken(tok, false, text); nu != tok {
				lines[i] = lines[i][:len(lines[i])-len(rest)] + nu
			}
		}
	case formRaw:
		if strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">") {
			for i := 1; i < len(lines); i++ {
				lines[i] = text(lines[i])
			}
			return
		}
		all := strings.Join(lines, "\n")
		copy(lines, strings.Split(all[:len(start)]+relinkQuoted(all[len(start):], f), "\n"))
	}
}

// relinkToken rewrites one YAML scalar; a comment after it stays. flow: it stands in a [ ] list.
func relinkToken(tok string, flow bool, text func(string) string) string {
	// A YAML anchor or tag before the value ("&a [[Acme]]") is not part of it. "![[pic.png]]" is no tag.
	if len(tok) > 1 && (tok[0] == '&' || tok[0] == '!' && tok[1] != '[') {
		if i := strings.IndexAny(tok, " \t"); i > 0 {
			rest := strings.TrimLeft(tok[i:], " \t")
			return tok[:len(tok)-len(rest)] + relinkToken(rest, flow, text)
		}
	}
	core, rest := tok, ""
	if q, ok := quotedToken(tok); ok {
		core, rest = q, tok[len(q):]
	} else if i := strings.Index(tok, " #"); i >= 0 && !isQuoted(tok) {
		core = strings.TrimRight(tok[:i], " \t")
		rest = tok[len(core):]
	}
	s, ok := scalar(core).(string)
	if !ok {
		return tok
	}
	nu := text(s)
	if nu == s {
		return tok
	}
	out := yamlScalar(nu)
	if flow && out == nu && strings.ContainsAny(nu, ",[]{}") {
		out = jsonText(nu)
	}
	return out + rest
}

// relinkInline rewrites the items of an inline list, cut as inlineList cuts them.
func relinkInline(src string, text func(string) string) string {
	var b strings.Builder
	b.WriteByte('[')
	s := src[1 : len(src)-1]
	from := 0
	item := func(to int) {
		raw := s[from:to]
		tok := strings.TrimSpace(raw)
		if tok == "" {
			b.WriteString(raw)
			return
		}
		i := strings.Index(raw, tok)
		b.WriteString(raw[:i])
		b.WriteString(relinkToken(tok, true, text))
		b.WriteString(raw[i+len(tok):])
	}
	var q byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == ',':
			item(i)
			b.WriteByte(',')
			from = i + 1
		}
	}
	item(len(s))
	b.WriteByte(']')
	return b.String()
}

// relinkQuoted rewrites the wikilinks in YAML source that isn't read further. A file name holds no " or \, so only
// a ' inside single quotes needs care.
func relinkQuoted(src string, f func(string) string) string {
	single := make([]bool, len(src)+1) // inside single quotes
	var q byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		single[i] = q == '\''
		switch {
		case q == '"' && c == '\\':
			i++
		case q != 0 && c == q:
			q = 0 // a doubled '' opens again at once
		case q == 0 && (c == '"' || c == '\'') && (i == 0 || strings.IndexByte(" \n\t[{,:('", src[i-1]) >= 0):
			q = c
		}
	}
	var b strings.Builder
	at := 0
	for _, m := range wikiRe.FindAllStringSubmatchIndex(src, -1) {
		t := src[m[2]:m[3]]
		plain := t
		if single[m[0]] {
			plain = strings.ReplaceAll(t, "''", "'")
		}
		if strings.TrimSpace(plain) == "" {
			continue
		}
		nu := f(plain)
		if nu == plain {
			continue
		}
		if single[m[0]] {
			nu = strings.ReplaceAll(nu, "'", "''")
		}
		b.WriteString(src[at:m[2]])
		b.WriteString(nu)
		at = m[3]
	}
	b.WriteString(src[at:])
	return b.String()
}
