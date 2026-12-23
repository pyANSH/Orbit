// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/vault"
)

// Orbit Notes for Claude when Claude Code can't reach the vault's folder (PROTOCOL 49.7, 49.13). Claude reads the
// vault as a folder (--add-dir, read-only) wherever Claude Code can be given it. Where it can't (Claude Code in WSL
// and the vault on a drive WSL doesn't mount, as Google Drive's G: is, or a path claude.cmd can't take), the
// conversation gets Orbit's own read-only notes tools instead: search, read a note, list a folder, a database's rows.
// They are served the way a meeting's tools are (meet_tools.go): Claude Code starts `Orbit meeting-mcp notes` from
// the conversation's MCP file (only the user can read it, in the conversation's own folder under <data>/claude/ask-*,
// gone when it ends), and that server asks the running Orbit over 127.0.0.1 with the conversation's random token,
// valid only while its process lives. Nothing here writes, and nothing is logged with words. A meeting's session has
// the same tools among its meeting tools.
//
//	GET  /api/voice/notes/tools        (this PC, a conversation's token) → {tools: [MCP tool definitions]}
//	POST /api/voice/notes/tools/call   (this PC, a conversation's token) {name, arguments} → {text, isError}

const (
	notesToolList = "notes_list"
	notesToolDB   = "db_query"

	notesReadMax    = 40000 // characters of a note given at once: the rest is read on with from
	notesEntriesMax = 300   // entries listed at most
	notesRowsMax    = 100   // a database's rows at most
)

// notesWay is how a Claude Code conversation reads the Orbit Notes vault.
type notesWay int

const (
	notesNone  notesWay = iota // there is no vault on this PC
	notesFiles                 // as files: its folder is given (or inside Claude's own)
	notesAdd                   // as files, once its folder is given (--add-dir)
	notesTools                 // the folder can't be given where Claude Code runs: Orbit's notes tools instead
)

// notesWayOf is how Claude Code started with o can read the vault.
func (v *voiceState) notesWayOf(o claudecode.Options) notesWay {
	nd := v.notesDir()
	if nd == "" || o.Quick {
		return notesNone
	}
	if slices.Contains(o.AddDirs, nd) {
		return notesFiles
	}
	p, err := o.Path(nd)
	if err != nil {
		return notesTools
	}
	if o.WSL != nil && linuxInside(p, o.Dir) || o.WSL == nil && inDirs(nd, []string{o.Dir}) {
		return notesFiles
	}
	with := o
	with.AddDirs = append(slices.Clone(o.AddDirs), nd)
	if _, err := claudecode.Args(o); err == nil {
		if _, err := claudecode.Args(with); err != nil { // a character claude.cmd can't take, …
			return notesTools
		}
	}
	return notesAdd
}

// notesGive gives o (being made: claudeOptions…) the vault's folder when Claude Code can read it so, and says how
// the conversation reads the notes.
func (v *voiceState) notesGive(o *claudecode.Options) notesWay {
	w := v.notesWayOf(*o)
	if w == notesAdd {
		o.AddDirs = append(o.AddDirs, v.notesDir())
		return notesFiles
	}
	return w
}

// notesToolsWhy says why Orbit's notes tools can't run where Claude Code runs (w: in WSL; nil: on this computer),
// as the end of a sentence ("" … nil: they can).
func notesToolsWhy(w *claudecode.WSL) error {
	exe, err := meetExe()
	if err != nil {
		return errors.New("Orbithread's own program can't be found")
	}
	if w == nil {
		return nil
	}
	if !w.Interop {
		return errors.New("Windows programs can't be started there (WSL's interop is off)")
	}
	if _, err := w.Mounts.Linux(exe); err != nil {
		return errors.New("Orbithread's own folder isn't reachable there")
	}
	if _, err := w.Mounts.Linux(claudeDir()); err != nil {
		return errors.New("Orbithread's data folder isn't reachable there")
	}
	return nil
}

// notesServerDef is the notes server's entry in a conversation's MCP file (tok its token), as Claude Code starts it
// where it runs: this program's `meeting-mcp notes`, told where Orbit listens and the token in its environment.
func (v *voiceState) notesServerDef(tok string, w *claudecode.WSL) (map[string]any, error) {
	exe, err := meetExe()
	if err != nil {
		return nil, err
	}
	env := map[string]string{"ORBIT_MEETING_URL": "http://127.0.0.1:" + strconv.Itoa(v.s.opt.Port), "ORBIT_MEETING_TOKEN": tok}
	if w != nil { // started on Windows through WSL's interop, as a meeting's server is
		if exe, err = meetWSLServer(w, exe, env); err != nil {
			return nil, err
		}
	}
	return map[string]any{"type": "stdio", "command": exe, "args": []string{"meeting-mcp", "notes"}, "env": env}, nil
}

// claudeAskNotes adds Orbit's notes server to f (a plain conversation's MCP file being made for o, servers the
// user's own in it) when o can't read the vault's folder: its token, its entry, and the prompt that says the notes
// are behind it (in f's folder). notes false: o needs none, or it can't run (said in the log, without words).
func (v *voiceState) claudeAskNotes(o *claudecode.Options, f *claudeAskFile, servers map[string]any) (bool, error) {
	if v.notesWayOf(*o) != notesTools {
		return false, nil
	}
	if err := notesToolsWhy(o.WSL); err != nil {
		logf("voice: Claude Code can't read Orbithread Notes: %v", err)
		return false, nil
	}
	base, err := os.ReadFile(o.Prompt)
	if err != nil {
		return false, err
	}
	tok, err := v.notesTokenAdd()
	if err != nil {
		return false, err
	}
	f.notesTok = tok
	def, err := v.notesServerDef(tok, o.WSL)
	if err != nil {
		return false, err
	}
	servers[claudecode.NotesServer] = def
	o.Prompt = filepath.Join(f.dir, "prompt.txt")
	if err := os.WriteFile(o.Prompt, append(base, claudecode.PromptNotes...), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// ---- the tokens -------------------------------------------------------------------------------------------------

// notesTokenAdd is a new token for a conversation's notes tools, valid until notesTokenDrop (its process ended).
func (v *voiceState) notesTokenAdd() (string, error) {
	tok, err := meetToken()
	if err != nil {
		return "", err
	}
	c := &v.claude
	c.mu.Lock()
	if c.ask.notes == nil {
		c.ask.notes = map[string]bool{}
	}
	c.ask.notes[tok] = true
	c.mu.Unlock()
	return tok, nil
}

func (v *voiceState) notesTokenDrop(tok string) {
	c := &v.claude
	c.mu.Lock()
	delete(c.ask.notes, tok)
	c.mu.Unlock()
}

// notesTokenOK reports whether tok is a living conversation's notes token.
func (v *voiceState) notesTokenOK(tok string) bool {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := false
	for t := range c.ask.notes {
		ok = tokenEqual(tok, t) || ok // every one compared, in constant time each
	}
	return ok
}

// ---- the API ------------------------------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/notes/tools", s.notesToolAuth(s.notesToolList))
		s.mux.Handle("POST /api/voice/notes/tools/call", s.notesToolAuth(s.notesToolCall))
	})
}

// notesToolAuth lets in only requests from this PC, not from a web page, with a living conversation's notes token.
func (s *Server) notesToolAuth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !linkGuard(w, r) {
			return
		}
		if !s.voice().notesTokenOK(bearer(r)) {
			s.opt.Sleep(failDelay)
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		h(w, r)
	})
}

func (s *Server) notesToolList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tools": notesToolDefs()})
}

func (s *Server) notesToolCall(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, meetToolBody)
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if !decode(w, r, &in) {
		return
	}
	text, err := "", error(meetToolErr("No such tool: "+in.Name))
	if notesToolName(in.Name) { // these only: nothing that writes is served here
		text, err = s.voice().notesToolRun(in.Name, in.Arguments)
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"text": err.Error(), "isError": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": meetClip(text), "isError": false})
}

// ---- the tools ----------------------------------------------------------------------------------------------------

// notesToolDefs are the notes tools, all read-only (a meeting's session has them too).
func notesToolDefs() []meetTool {
	num := func(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []meetTool{
		meetToolDef(meetToolSearch, "Search the user's Orbithread Notes (their own knowledge base): paths, titles, dates and snippets "+
			"of the best matches. Words match as prefixes; \"exact phrase\", -word, tag:name and in:Folder narrow it. "+
			"An empty query lists the newest notes.",
			map[string]any{"query": str("Words to look for (empty: the newest notes)."), "limit": num("How many at most (default 10, at most 50).")}),
		meetToolDef(meetToolNote, fmt.Sprintf("Read one of the user's Orbithread Notes: its title, date, tags and text. A long note "+
			"comes %d characters at a time: read on from the line it says.", notesReadMax),
			map[string]any{"path": str("The note's path, as notes_search or notes_list gives it."),
				"from": num("Start at this line (default 1).")}, "path"),
		meetToolDef(notesToolList, "List the user's Orbithread Notes: the folders, notes and files of the vault or of one folder. "+
			"Folders that are databases say so.",
			map[string]any{"folder": str("A folder, e.g. \"Projects\" (empty: the whole vault)."),
				"recursive": map[string]any{"type": "boolean", "description": "Also what is in its folders (default true)."}}),
		meetToolDef(notesToolDB, "A database's rows in the user's Orbithread Notes (a folder whose notes are rows: their fields "+
			"are the notes' properties), filtered and sorted.",
			map[string]any{"path": str("The database's folder, as notes_list gives it."),
				"where": map[string]any{"type": "array", "description": `Conditions, e.g. [{"field":"status","op":"eq","value":"todo"}]. ` +
					`op: eq, ne, gt, gte, lt, lte, contains, in, exists, empty. field: a property, or title, path, mtime.`,
					"items": map[string]any{"type": "object"}},
				"sort": map[string]any{"type": "array", "description": `e.g. [{"field":"due"},{"field":"priority","desc":true}]`,
					"items": map[string]any{"type": "object"}},
				"text":  str("Only rows with these words."),
				"limit": num(fmt.Sprintf("How many rows at most (default 50, at most %d).", notesRowsMax))}, "path"),
	}
}

// notesToolName reports whether name is a notes tool.
func notesToolName(name string) bool {
	return slices.ContainsFunc(notesToolDefs(), func(t meetTool) bool { return t.Name == name })
}

// notesToolRun runs notes tool name on the vault.
func (v *voiceState) notesToolRun(name string, raw json.RawMessage) (string, error) {
	var a struct {
		Query     string         `json:"query"`
		Limit     int            `json:"limit"`
		Path      string         `json:"path"`
		From      int            `json:"from"`
		Folder    string         `json:"folder"`
		Recursive *bool          `json:"recursive"`
		Where     []vault.Filter `json:"where"`
		Sort      []vault.Sort   `json:"sort"`
		Text      string         `json:"text"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", meetToolErr("arguments: " + err.Error())
		}
	}
	if v.notesDir() == "" {
		return "", meetToolErr("The user has no Orbithread Notes on this PC.")
	}
	vt, err := v.s.vaultOpen()
	if err != nil {
		return "", meetToolErr("Orbithread Notes can't be opened now.")
	}
	switch name {
	case meetToolSearch:
		return toolNotesSearch(vt, a.Query, a.Limit), nil
	case meetToolNote:
		return toolNotesRead(vt, a.Path, a.From)
	case notesToolList:
		return toolNotesList(vt, a.Folder, a.Recursive == nil || *a.Recursive)
	case notesToolDB:
		return toolNotesDB(vt, a.Path, vault.Query{Where: a.Where, Sort: a.Sort, Text: a.Text, Limit: a.Limit})
	}
	return "", meetToolErr("No such tool: " + name)
}

func toolNotesSearch(vt *vault.Vault, q string, limit int) string {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	hits := vt.Search(q, vault.SearchOpts{Limit: limit, Notes: true})
	if len(hits) == 0 {
		return "No notes match.\n"
	}
	var b strings.Builder
	for _, h := range hits {
		b.WriteString(h.Path + " — " + h.Title)
		if h.Mtime > 0 {
			b.WriteString(" (changed " + time.UnixMilli(h.Mtime).Format("2006-01-02") + ")")
		}
		b.WriteString("\n")
		if h.Snippet != "" {
			b.WriteString("  " + strings.Join(strings.Fields(h.Snippet), " ") + "\n")
		}
	}
	return b.String()
}

// toolNotesRead is the note at p (".md" may be left out) from line from on: at most notesReadMax characters of it, cut
// at a line's end, saying where to read on.
func toolNotesRead(vt *vault.Vault, p string, from int) (string, error) {
	n, err := vt.Read(p)
	if errors.Is(err, vault.ErrNotFound) && !strings.HasSuffix(strings.ToLower(p), ".md") {
		n, err = vt.Read(p + ".md")
	}
	switch {
	case errors.Is(err, vault.ErrBadPath):
		return "", meetToolErr("That isn't a note's path in the vault: use notes_search or notes_list.")
	case err != nil:
		return "", meetToolErr("No such note: use notes_search or notes_list.")
	}
	lines := strings.SplitAfter(n.Content, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" { // the last line's end
		lines = lines[:len(lines)-1]
	}
	if from < 1 {
		from = 1
	}
	if from > len(lines) {
		return "", meetToolErr(fmt.Sprintf("The note has %d lines.", len(lines)))
	}
	var text strings.Builder
	last, wide := from-1, false // the lines given so far; the last one given only in part
	for ; last < len(lines); last++ {
		l := lines[last]
		if text.Len()+len(l) > notesReadMax {
			if text.Len() == 0 { // one line longer than all of it: its start
				cut := notesReadMax
				for cut > 0 && !utf8Start(l[cut]) {
					cut--
				}
				text.WriteString(l[:cut] + "\n")
				last, wide = last+1, true
			}
			break
		}
		text.WriteString(l)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s — %s (changed %s)\n", n.Path, n.Title, time.UnixMilli(n.Mtime).Format("2006-01-02 15:04"))
	if len(n.Tags) > 0 {
		b.WriteString("tags: " + strings.Join(n.Tags, ", ") + "\n")
	}
	if from > 1 || last < len(lines) || wide {
		fmt.Fprintf(&b, "lines %d to %d of %d\n", from, last, len(lines))
	}
	b.WriteString("\n" + text.String())
	switch {
	case wide && last < len(lines):
		fmt.Fprintf(&b, "\n… (cut here: the rest of line %d is left out; read on with from %d)\n", last, last+1)
	case wide:
		fmt.Fprintf(&b, "\n… (cut here: the rest of line %d is left out)\n", last)
	case last < len(lines):
		fmt.Fprintf(&b, "\n… (cut here: read on with from %d)\n", last+1)
	}
	return b.String(), nil
}

// toolNotesList lists folder ("" the whole vault): its folders (databases said), notes and files.
func toolNotesList(vt *vault.Vault, folder string, recursive bool) (string, error) {
	folder, err := vault.CleanPath(folder)
	if err != nil {
		return "", meetToolErr("That isn't a folder of the vault.")
	}
	dbs := map[string]int{}
	for _, d := range vt.DBs() {
		dbs[strings.ToLower(d.Path)] = d.Rows
	}
	var b strings.Builder
	n, found := 0, folder == ""
	for _, e := range vt.List() {
		rel := e.Path
		if folder != "" {
			if strings.EqualFold(e.Path, folder) {
				found = found || e.Kind == "folder"
				continue
			}
			if !strings.HasPrefix(strings.ToLower(e.Path), strings.ToLower(folder)+"/") {
				continue
			}
			rel = e.Path[len(folder)+1:]
		}
		if !recursive && strings.Contains(rel, "/") || strings.HasPrefix(path0(rel), "_") && e.Kind != "folder" {
			continue
		}
		if n++; n > notesEntriesMax {
			b.WriteString("… (more: list one folder)\n")
			break
		}
		switch e.Kind {
		case "folder":
			b.WriteString(e.Path + "/")
			if rows, ok := dbs[strings.ToLower(e.Path)]; ok {
				fmt.Fprintf(&b, " (a database: %d rows)", rows)
			}
		case "note":
			b.WriteString(e.Path + " — " + e.Title)
		default:
			b.WriteString(e.Path + " (a file)")
		}
		b.WriteString("\n")
	}
	switch {
	case !found:
		return "", meetToolErr("No such folder: use notes_list without a folder.")
	case n == 0:
		return "Nothing there.\n", nil
	}
	return b.String(), nil
}

// path0 is p's last part (a Unix-style vault path).
func path0(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

// toolNotesDB is the rows of the database (or folder of notes) at p matching q.
func toolNotesDB(vt *vault.Vault, p string, q vault.Query) (string, error) {
	if q.Limit <= 0 || q.Limit > notesRowsMax {
		q.Limit = 50
	}
	rows, err := vt.QueryDB(p, q)
	switch {
	case errors.Is(err, vault.ErrBadPath):
		return "", meetToolErr("That isn't a folder of the vault.")
	case err != nil:
		return "", meetToolErr(err.Error())
	case len(rows) == 0:
		return "No rows match.\n", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d rows:\n", len(rows))
	for _, r := range rows {
		b.WriteString("- " + r.Title + " (" + r.Path + ")")
		keys := make([]string, 0, len(r.Props))
		for k := range r.Props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			sep := "; "
			if i == 0 {
				sep = " — "
			}
			b.WriteString(sep + k + ": " + propText(r.Props[k]))
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// propText is a property's value as text.
func propText(x any) string {
	switch t := x.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any:
		var s []string
		for _, e := range t {
			s = append(s, propText(e))
		}
		return strings.Join(s, ", ")
	}
	b, err := json.Marshal(x)
	if err != nil {
		return fmt.Sprint(x)
	}
	return string(b)
}
