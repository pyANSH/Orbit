// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// What a session did, in full (docs/PROTOCOL.md 62.3): the code changes, a command's output and the agent's replies.
// Off until the user turns it on (config agents.content). The hook asks nothing and sends nothing of it while it is
// off: hookAnswer.Content says when to. It passes through CleanItem twice, in the hook and here, so that a secret
// Orbit knows the look of doesn't leave the agent's side. In memory only, never logged, never in an event.

const (
	itemMaxDiff   = 16 << 10  // bytes of one change
	itemMaxOutput = 8 << 10   // bytes of one output or reply
	itemsMax      = 40        // items kept per session
	itemsMaxBytes = 256 << 10 // … and their bytes
	itemBodyLimit = 256 << 10
	itemRate      = 300 // a minute
)

// AgentItem is one code change (diff), one command's output or one reply of the agent.
type AgentItem struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"` // diff | output | reply
	Tool    string    `json:"tool,omitempty"`
	Title   string    `json:"title,omitempty"`   // diff: the file (inside the project: relative); output: the command's one line
	Text    string    `json:"text,omitempty"`    // diff: unified hunks ("@@ …", " ", "-", "+"); output, reply: the text
	Added   int       `json:"added,omitempty"`   // diff: lines, of the whole change
	Removed int       `json:"removed,omitempty"` // …
	Created bool      `json:"created,omitempty"` // diff: a new file
	Failed  bool      `json:"failed,omitempty"`  // output: the command failed or was stopped
	Cut     int       `json:"cut,omitempty"`     // characters left out of Text
	Hidden  string    `json:"hidden,omitempty"`  // why Text is empty: secret | image
}

// secretFileRe: files whose content is a secret, by name; secretDirRe: folders of them.
var (
	secretFileRe = regexp.MustCompile(`(?i)^(\.env(\..+)?|\.envrc|.*\.(pem|key|p12|pfx|jks|keystore|kdbx|ppk|p8|mobileprovision)|id_(rsa|dsa|ecdsa|ed25519)[^.]*|\.?credentials(\..+)?|\.npmrc|\.pypirc|\.netrc|_netrc|\.git-credentials|\.pgpass|\.htpasswd|\.dockercfg|secrets?(\..+)?|.*[-_.]secrets?\.(json|ya?ml|toml|env|ini)|(local|keystore|signing)\.properties|service[-_]?account.*\.json|kubeconfig|.*\.tfvars(\.json)?|.*\.tfstate(\.backup)?)$`)
	sampleFileRe = regexp.MustCompile(`(?i)\.(example|sample|template|dist)$`)
	codeFileRe   = regexp.MustCompile(`(?i)\.(go|ts|js|tsx|jsx|mjs|py|kt|java|swift|rs|rb|php|c|cc|cpp|h|cs|md|svelte|vue|html|css)$`)
	secretDirRe  = regexp.MustCompile(`(?i)(^|/)\.(ssh|aws|gnupg|kube|docker|azure)/`)
	// a command that prints the environment
	envCmdRe = regexp.MustCompile(`(?i)(^|[;&|(\n]\s*)(env|printenv|export(\s+-p)?|set|declare\s+-x|get-childitem\s+env:|gci\s+env:|dir\s+env:|ls\s+env:)\s*($|[;&|)\n])`)
	// commands whose whole purpose is a secret
	secretCmdRe = regexp.MustCompile(`(?i)\b(gh\s+auth\s+token|op\s+read|pass\s+show|security\s+find-\w+-password|kubectl\s+get\s+secrets?|(vault|secret-tool|gcloud\s+secrets|aws\s+secretsmanager|aws\s+configure)\s)`)
)

// SecretFile reports whether a file is one whose content Orbit never shows.
func SecretFile(p string) bool {
	p = strings.Trim(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"), `"'`)
	if secretDirRe.MatchString(p) {
		return true
	}
	b := path.Base(p)
	return secretFileRe.MatchString(b) && !sampleFileRe.MatchString(b) && !codeFileRe.MatchString(b)
}

// secretCommand: a command whose output holds a secret file or the environment.
func secretCommand(cmd string) bool {
	if envCmdRe.MatchString(cmd) || secretCmdRe.MatchString(cmd) {
		return true
	}
	for _, w := range strings.FieldsFunc(cmd, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`;|&<>()=$,", r) }) {
		if len(w) > 2 && (strings.ContainsAny(w, "./_") || strings.EqualFold(w, "credentials")) && SecretFile(w) {
			return true
		}
	}
	return false
}

const secretWord = `(?:pass(?:word|wd|phrase)?|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth[_-]?key|credentials?|connection[_-]?string)`

var (
	pemRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|$)`)
	// tokens known by their look
	tokenRe = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{16,}|whsec_[A-Za-z0-9+/=]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abeprs]-[A-Za-z0-9-]{10,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|ya29\.[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{30,}|pypi-[A-Za-z0-9_-]{30,}|hf_[A-Za-z0-9]{30,}|tskey-[A-Za-z0-9-]{16,}|SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*)`)
	// "password": "…", token: '…', and the same unquoted when the value looks like a secret and not like a type
	colonQuotedRe = regexp.MustCompile(`(?i)(["']?[\w.-]*` + secretWord + `[\w.-]*["']?\s*:\s*)("[^"\n]+"|'[^'\n]+')`)
	colonBareRe   = regexp.MustCompile(`(?i)(["']?[\w.-]*` + secretWord + `[\w.-]*["']?\s*:\s+)([^\s"',;{}()\[\]]{8,})`)
	// --password x, -p is left alone (it means too many things)
	flagRe = regexp.MustCompile(`(?i)(--[\w-]*` + secretWord + `[\w-]*\s+)([^\s-][^\s]*)`)
	ansiRe = regexp.MustCompile("\x1b(?:\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?|[@-Z\\\\^_=>()][0-9A-B]?)")
)

// redactText takes what looks like a secret out of a text of many lines: everything redactStep knows but an address's
// query (that would eat code), private keys, tokens known by their look, and "password: …" pairs.
func redactText(s string) string {
	s = pemRe.ReplaceAllString(s, "*** private key ***")
	s = tokenRe.ReplaceAllString(s, "***")
	s = stepAuthRe.ReplaceAllString(s, "${1}***")
	s = stepBearerRe.ReplaceAllString(s, "${1} ***")
	s = stepSecretRe.ReplaceAllString(s, "${1}***")
	s = colonQuotedRe.ReplaceAllString(s, `${1}"***"`)
	s = colonBareRe.ReplaceAllStringFunc(s, func(m string) string {
		g := colonBareRe.FindStringSubmatch(m)
		if strings.ContainsAny(g[2], "0123456789") {
			return g[1] + "***"
		}
		return m
	})
	s = flagRe.ReplaceAllString(s, "${1}***")
	return stepURLUserRe.ReplaceAllString(s, "${1}***@")
}

// cleanOutput is text from a terminal or a person as plain lines: no colours, no control characters.
func cleanOutput(s string) string {
	s = ansiRe.ReplaceAllString(strings.ToValidUTF8(s, ""), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}

// CleanItem makes an item fit to keep: no secrets Orbit knows the look of, plain text, cut to size. command is the
// whole command of an output ("" when only its line is known).
func CleanItem(it AgentItem, command string) AgentItem {
	it.Tool = platform.CleanDisplay(it.Tool, 80)
	it.Title = redactStep(platform.CleanDisplay(it.Title, 200))
	if it.Kind == "diff" && SecretFile(it.Title) || it.Kind == "output" && (secretCommand(command) || secretCommand(it.Title)) {
		it.Hidden = "secret"
	}
	if it.Hidden != "" {
		it.Text, it.Cut = "", 0
		return it
	}
	text, _ := showHidden(redactText(strings.TrimRight(cleanOutput(it.Text), "\n \t")))
	cut := 0
	if it.Kind == "diff" {
		text, cut = cutHead(text, itemMaxDiff)
	} else if it.Kind == "reply" {
		text, cut = cutHead(text, itemMaxOutput)
	} else {
		text, cut = cutMiddle(text, itemMaxOutput)
	}
	it.Text, it.Cut = text, max(it.Cut, 0)+cut
	return it
}

// cutHead keeps the first n bytes, in whole lines when it can.
func cutHead(s string, n int) (string, int) {
	if len(s) <= n {
		return s, 0
	}
	h := strings.ToValidUTF8(s[:n], "")
	if i := strings.LastIndexByte(h, '\n'); i > n/2 {
		h = h[:i]
	}
	return h, utf8.RuneCountInString(s) - utf8.RuneCountInString(h)
}

// cutMiddle keeps the start and, more of it, the end: that is where a command says how it went.
func cutMiddle(s string, n int) (string, int) {
	if len(s) <= n {
		return s, 0
	}
	head, _ := cutHead(s, n/4)
	tail := strings.ToValidUTF8(s[len(s)-n*3/4:], "")
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i < len(tail)/2 {
		tail = tail[i+1:]
	}
	cut := utf8.RuneCountInString(s) - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	return fmt.Sprintf("%s\n[… %d characters left out …]\n%s", head, cut, tail), cut
}

// linkAgentContent: POST /api/x/v1/agent/hook/content {"session","item"}: the hook of a session on this PC, after
// hookAnswer.Content asked for it.
func (s *Server) linkAgentContent(w http.ResponseWriter, r *http.Request) {
	if s.callerOf(r).ext != linkID || !onThisPC(r) {
		writeErr(w, http.StatusForbidden, "only for agents on this PC")
		return
	}
	if !s.cfg.Get().Agents.Content {
		writeErr(w, http.StatusForbidden, "showing code changes and output is off")
		return
	}
	var in struct {
		Session string    `json:"session"`
		Item    AgentItem `json:"item"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, itemBodyLimit)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	switch in.Item.Kind {
	case "diff", "output", "reply":
	default:
		writeErr(w, http.StatusBadRequest, "kind must be diff, output or reply")
		return
	}
	if !s.linkRate(w, r, "content", itemRate) {
		return
	}
	it := CleanItem(in.Item, "")
	it.ID, it.At = config.RandomHex(6), s.now()
	it.Added, it.Removed = max(it.Added, 0), max(it.Removed, 0)
	key := linkID + ":" + platform.CleanDisplay(in.Session, 100)
	t := s.talk()
	t.mu.Lock()
	x := t.sess[key]
	kept := x != nil && !x.hidden && s.cfg.Get().Agents.Content // again under the lock: talkConfig clears what is kept
	if kept {
		x.addItem(it)
	}
	t.mu.Unlock()
	if kept {
		s.talkChanged(key)
	}
	ok(w)
}

// addItem keeps an item (a new slice: views already given out keep theirs) within the limits, the oldest going first.
func (x *talkSession) addItem(it AgentItem) {
	items := append(append(make([]AgentItem, 0, len(x.items)+1), x.items...), it)
	size := 0
	for _, i := range items {
		size += len(i.Text) + len(i.Title) + 100
	}
	for len(items) > 1 && (len(items) > itemsMax || size > itemsMaxBytes) {
		size -= len(items[0].Text) + len(items[0].Title) + 100
		items = items[1:]
	}
	x.items = items
}
