// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/subtle"
	"encoding/json"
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
	"orbit/internal/voice"
)

// The meeting tools (PROTOCOL 49.8): what a meeting's Claude session can look up while the meeting runs, all
// read-only. Claude Code reaches them through `Orbit meeting-mcp` (cmd/orbit/meeting_mcp.go), an MCP server on its
// standard input and output that it starts from the session's MCP file; that server asks the running Orbit here,
// over 127.0.0.1, with the session's random token (given in that file, which only the user can read, and valid only
// while the session lives). Nothing here writes, and nothing is logged with words.
//
//	GET  /api/voice/meeting/tools        (this PC, the session's token) → {tools: [MCP tool definitions]}
//	POST /api/voice/meeting/tools/call   (this PC, the session's token) {name, arguments} → {text, isError}

const (
	meetToolTranscript = "transcript"
	meetToolInfo       = "meeting_info"
	meetToolList       = "meetings_list"
	meetToolRead       = "meeting_read"
	meetToolSearch     = "notes_search"
	meetToolNote       = "notes_read"

	meetToolMax  = 60000 // characters of a tool's answer at most
	meetListMax  = 50    // earlier meetings listed at most
	meetToolBody = 64 << 10
)

// meetTool is an MCP tool's definition.
type meetTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func meetToolDef(name, desc string, props map[string]any, required ...string) meetTool {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return meetTool{Name: name, Description: desc, InputSchema: schema, Annotations: map[string]any{"readOnlyHint": true}}
}

// meetTools are the tools (notes: the Orbit Notes vault is there).
func meetTools(notes bool) []meetTool {
	num := func(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	t := []meetTool{
		meetToolDef(meetToolTranscript, "The live meeting's transcript, as \"#line [mm:ss] Who: text\" lines in the order they were said "+
			"(Me is the user, Them everyone else; times since the meeting started). Whole, or only lines after a line number.",
			map[string]any{"since": num("Only lines numbered after this one (0 or none: all)."),
				"last": num("Only the newest this many lines.")}),
		meetToolDef(meetToolInfo, "The live meeting: its app, when it started, whether it is recorded, how long a transcript is kept.", map[string]any{}),
		meetToolDef(meetToolList, "The user's earlier recorded meetings, newest first: each one's name and whether it has notes.",
			map[string]any{"limit": num(fmt.Sprintf("How many at most (default 20, at most %d).", meetListMax))}),
		meetToolDef(meetToolRead, "An earlier recorded meeting's notes or transcript.",
			map[string]any{"meeting": str("Its name, as meetings_list gives it."),
				"part": map[string]any{"type": "string", "enum": []string{"notes", "transcript"}, "description": "notes (the default) or transcript."}},
			"meeting"),
	}
	if notes { // the notes tools (voice_claude_notes.go)
		t = append(t, notesToolDefs()...)
	}
	return t
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/meeting/tools", s.meetToolAuth(s.meetToolList))
		s.mux.Handle("POST /api/voice/meeting/tools/call", s.meetToolAuth(s.meetToolCall))
	})
}

// meetToolAuth lets in only requests from this PC, not from a web page, with the meeting session's token.
func (s *Server) meetToolAuth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !linkGuard(w, r) {
			return
		}
		v := s.voice()
		v.claude.mu.Lock()
		sess := v.claude.meet
		v.claude.mu.Unlock()
		if sess == nil || !sess.tokenOK(bearer(r)) {
			s.opt.Sleep(failDelay)
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !s.featureRoute(w, r) { // Meetings turned off (PROTOCOL 48.5)
			return
		}
		h(w, r)
	})
}

// tokenEqual compares two tokens in constant time ("" never matches).
func tokenEqual(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) meetToolList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tools": meetTools(s.voice().notesDir() != "")})
}

func (s *Server) meetToolCall(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, meetToolBody)
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if !decode(w, r, &in) {
		return
	}
	text, err := s.voice().meetToolRun(in.Name, in.Arguments)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"text": err.Error(), "isError": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": meetClip(text), "isError": false})
}

// meetToolErr is a tool's answer that it couldn't do what was asked (said to Claude, never logged).
type meetToolErr string

func (e meetToolErr) Error() string { return string(e) }

// meetToolRun runs a tool.
func (v *voiceState) meetToolRun(name string, raw json.RawMessage) (string, error) {
	var a struct {
		Since   int    `json:"since"`
		Last    int    `json:"last"`
		Limit   int    `json:"limit"`
		Meeting string `json:"meeting"`
		Part    string `json:"part"`
	}
	if len(raw) > 0 && string(raw) != "null" && !notesToolName(name) { // the notes tools read their own
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", meetToolErr("arguments: " + err.Error())
		}
	}
	r := v.meetNow()
	if r == nil {
		return "", meetToolErr("The meeting has ended.")
	}
	switch name {
	case meetToolTranscript:
		return r.toolTranscript(a.Since, a.Last), nil
	case meetToolInfo:
		return r.toolInfo(), nil
	case meetToolList:
		return v.toolMeetings(r, a.Limit), nil
	case meetToolRead:
		return v.toolMeeting(r, a.Meeting, a.Part)
	}
	if notesToolName(name) {
		return v.notesToolRun(name, raw)
	}
	return "", meetToolErr("No such tool: " + name)
}

// toolTranscript is the transcript's lines after since (the newest last of them when last > 0), in time order.
func (r *meetRun) toolTranscript(since, last int) string {
	r.mu.Lock()
	lines, all := r.t.Lines(), r.t.All
	r.mu.Unlock()
	lines = slices.DeleteFunc(lines, func(l voice.Line) bool { return l.Seq <= since })
	if last > 0 && len(lines) > last {
		byNew := slices.Clone(lines)
		sort.Slice(byNew, func(i, j int) bool { return byNew[i].Seq > byNew[j].Seq })
		keep := byNew[last-1].Seq
		lines = slices.DeleteFunc(lines, func(l voice.Line) bool { return l.Seq < keep })
	}
	newest := 0
	for _, l := range lines {
		newest = max(newest, l.Seq)
	}
	head := fmt.Sprintf("%d lines", len(lines))
	if newest > 0 {
		head += fmt.Sprintf(", the newest is #%d", newest)
	}
	if !all {
		head += fmt.Sprintf("; only the last %d minutes are kept", voice.MeetKeep/voice.Rate/60)
	}
	var keep []string // the newest lines are what matters most: the oldest go first past meetToolMax
	n, cut := 0, false
	for i := len(lines) - 1; i >= 0; i-- {
		l := meetLinesText(lines[i : i+1])
		if n+len(l) > meetToolMax {
			cut = true
			break
		}
		keep, n = append(keep, l), n+len(l)
	}
	slices.Reverse(keep)
	text := strings.Join(keep, "")
	if cut {
		text = "… (older lines left out: ask with since)\n" + text
	}
	if text == "" {
		text = "(nothing yet)\n"
	}
	return head + ".\n\n" + text
}

// toolInfo is what is known about the meeting.
func (r *meetRun) toolInfo() string {
	var b strings.Builder
	if r.call != "" {
		b.WriteString("A " + r.call + " call (Orbithread started listening when the call began).\n")
	} else {
		b.WriteString("Started by the user (the app isn't known).\n")
	}
	fmt.Fprintf(&b, "Started at %s, %s ago.\n", r.start.Format("15:04"), time.Since(r.start).Round(time.Minute))
	r.mu.Lock()
	n, sound, all := len(r.t.Lines()), r.sound, r.t.All
	r.mu.Unlock()
	if r.rec.recording() {
		b.WriteString("It is being recorded: its transcript and notes are saved when it ends.\n")
	} else {
		b.WriteString("It isn't recorded.\n")
	}
	fmt.Fprintf(&b, "The transcript has %d lines", n)
	if !all {
		fmt.Fprintf(&b, " (only the last %d minutes are kept)", voice.MeetKeep/voice.Rate/60)
	}
	b.WriteString(".\n")
	if !sound {
		b.WriteString("Only the user's microphone is heard: the other people aren't in the transcript.\n")
	}
	return b.String()
}

// meetPast is an earlier recorded meeting.
type meetPast struct {
	name, dir string
	notes     string // its notes' file ("" = none): beside the folder, or notes.md in it (recNotesPath)
	start     time.Time
}

// pastMeetings are the recorded meetings, newest first: Orbit's own folders (with its marker) in the vault's
// Meetings and in the data folder, not r's.
func (v *voiceState) pastMeetings(r *meetRun) []meetPast {
	cur := ""
	if r != nil && r.rec != nil {
		r.rec.mu.Lock()
		cur = r.rec.dir
		r.rec.mu.Unlock()
	}
	var out []meetPast
	seen := map[string]bool{}
	for _, base := range v.recBases() {
		ents, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range ents {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || dir == cur || seen[e.Name()] {
				continue
			}
			mark, ok := recMarkOf(dir)
			if !ok {
				continue
			}
			seen[e.Name()] = true
			out = append(out, meetPast{name: e.Name(), dir: dir, notes: recNotesPath(dir), start: mark.Start})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { // by when they started; the names start with the date too
		if a, b := out[i].start, out[j].start; !a.IsZero() && !b.IsZero() && !a.Equal(b) {
			return a.After(b)
		}
		return out[i].name > out[j].name
	})
	return out
}

func (v *voiceState) toolMeetings(r *meetRun, limit int) string {
	if limit <= 0 {
		limit = 20
	}
	list := v.pastMeetings(r)
	if len(list) == 0 {
		return "No earlier recorded meetings.\n"
	}
	var b strings.Builder
	for i, m := range list {
		if i == min(limit, meetListMax) {
			fmt.Fprintf(&b, "(%d more)\n", len(list)-i)
			break
		}
		b.WriteString(m.name)
		if m.notes != "" {
			b.WriteString(" (notes)")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (v *voiceState) toolMeeting(r *meetRun, name, part string) (string, error) {
	switch part {
	case "", "notes", "transcript":
	default:
		return "", meetToolErr("part is notes or transcript")
	}
	for _, m := range v.pastMeetings(r) { // only a meeting of the list, by its exact name: never a path
		if m.name != name {
			continue
		}
		file := m.notes // beside its folder, or in it
		if part == "transcript" {
			file = filepath.Join(m.dir, recTranscript)
		}
		b, err := os.ReadFile(file)
		if file == "" || err != nil {
			return "", meetToolErr("That meeting has no " + nonEmpty(part, "notes") + ".")
		}
		return string(b), nil
	}
	return "", meetToolErr("No recorded meeting has that name: use meetings_list.")
}

// meetClip shortens a tool's answer to meetToolMax characters.
func meetClip(s string) string {
	if len(s) <= meetToolMax {
		return s
	}
	cut := meetToolMax
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (cut: " + strconv.Itoa(len(s)) + " characters in all)"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// meetMCPConfig is the session's MCP file: Orbit's meeting server (this program's `meeting-mcp`, told where Orbit
// listens and the token in its environment) and the user's allowed servers' definitions (defs, by name).
func (v *voiceState) meetMCPConfig(token string, defs map[string]json.RawMessage, wsl *claudecode.WSL) ([]byte, error) {
	exe, err := meetExe()
	if err != nil {
		return nil, err
	}
	servers := map[string]any{}
	for n, d := range defs {
		servers[n] = d
	}
	env := map[string]string{"ORBIT_MEETING_URL": "http://127.0.0.1:" + strconv.Itoa(v.s.opt.Port), "ORBIT_MEETING_TOKEN": token}
	if wsl != nil { // Claude Code in WSL starts this program through WSL's Windows interop
		if exe, err = meetWSLServer(wsl, exe, env); err != nil {
			return nil, err
		}
	}
	servers[claudecode.MeetingServer] = map[string]any{"type": "stdio", "command": exe, "args": []string{"meeting-mcp"}, "env": env}
	return json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
}

// meetExe is this program (a variable for tests).
var meetExe = meetSelf
