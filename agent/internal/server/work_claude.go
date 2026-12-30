// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Claude's work on another paired PC (PROTOCOL 61): questions, the quick calls (Dictation's cleanup, what Orbithread
// doesn't know) and a meeting's notes run in the Claude Code of the chosen device, with its sign-in. The way between the
// two PCs is that of all heavy work (work_ask.go); from there Claude Code sends the text to Anthropic, as it does from
// this computer.
//
//	POST /api/work/claude   multipart: "job" (workClaudeJob), then the files it names → lines of JSON (workClaudeLine),
//	                        the last one with the result or an error
//
// The helper gives Claude Code an empty folder of the job's own (the meeting's screenshots in it, for notes), no MCP
// servers and none of the helper's folders. Only a question may read the helper's Orbit Notes, and only when the device
// may use its files. The folder is deleted when the job ends, however it ends, and Claude Code keeps no transcript.
//
// A conversation is held by the PC that asks: every question goes with what was said before, so any device can answer
// the next one, this computer too. What stays here always: questions during a meeting (their tools read the meeting on
// this computer), and questions when a folder or MCP servers of this computer were chosen for Claude.

const (
	workClaudeMax   = 64 << 20 // a job with its files
	workClaudeFiles = 48 << 20 // the files, on the asking side: more than that is done here
	workClaudeText  = 4 << 20  // the job's text
	workClaudeBack  = 16 << 20 // an answer with its stream
	workClaudeSlack = 30 * time.Second
	workPastMax     = 24000 // characters of the conversation that go with a question
	workJobDirs     = "job-"
)

// The kinds of a job for Claude.
const (
	workQuick    = "quick" // no tools, its own system prompt (claudecode.Options.Quick)
	workNotes    = "notes" // a meeting's notes: reads the files sent with it, no web
	workQuestion = "ask"   // a question
)

type workClaudeJob struct {
	Kind   string `json:"kind"`
	Prompt string `json:"prompt"` // the system prompt
	Model  string `json:"model"`
	Input  string `json:"input"`
	NoWeb  bool   `json:"noWeb,omitempty"`
	// Files stands for the folder of the files in Input, and in the answer
	Files string `json:"files,omitempty"`
	Max   int    `json:"max,omitempty"` // seconds it may run
}

type workClaudeLine struct {
	K     string         `json:"k"` // "message", "text", "tool", "end" or "error"
	T     string         `json:"t,omitempty"`
	End   *workClaudeEnd `json:"end,omitempty"`
	Error string         `json:"error,omitempty"`
}

type workClaudeEnd struct {
	Text    string           `json:"text"`
	IsError bool             `json:"isError,omitempty"`
	Subtype string           `json:"subtype,omitempty"`
	Ms      int64            `json:"ms,omitempty"`
	Spend   claudecode.Spend `json:"spend"`
}

// workFile is a file sent with a job: its name there ("shots/0007.jpg") and where it is here.
type workFile struct{ name, path string }

var (
	workFileRe  = regexp.MustCompile(`^[a-z0-9_-]{1,40}/[A-Za-z0-9_-][A-Za-z0-9._-]{0,119}$`)
	workFilesRe = regexp.MustCompile(`^orbit-files-[0-9a-f]{16}$`)
)

// ---- the helper ----------------------------------------------------------------------------------------------------

// workClaudeSeen is whether Claude Code in WSL was there when last asked (st.mu held).
type workClaudeSeen struct {
	at   time.Time
	ok   bool
	busy bool
}

// workClaudeHas: this computer can run Claude's work. It never waits: WSL is asked in the background.
func (s *Server) workClaudeHas() bool {
	c := s.cfg.Get().Voice
	if c.Work.NoClaude {
		return false
	}
	if c.Claude.Where != config.ClaudeWhereWSL {
		_, err := claudeFind()
		return err == nil
	}
	st := s.work()
	st.mu.Lock()
	defer st.mu.Unlock()
	if w := &st.claude; !w.busy && time.Since(w.at) > time.Minute {
		w.busy = true
		go func() {
			ok, _ := s.voice().claudeWSLStatus()
			st.mu.Lock()
			st.claude = workClaudeSeen{at: time.Now(), ok: ok}
			st.mu.Unlock()
		}()
	}
	return st.claude.ok
}

// workClaudeSweep deletes what a crash left of other devices' jobs.
func workClaudeSweep() {
	old, _ := filepath.Glob(filepath.Join(claudeDir(), workJobDirs+"*"))
	for _, d := range old {
		os.RemoveAll(d)
	}
}

func workHex() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// workClaudeHTTP runs one job for Claude.
func (s *Server) workClaudeHTTP(w http.ResponseWriter, r *http.Request) {
	v := s.voice()
	if v.claudeOut() {
		writeErr(w, http.StatusConflict, "Claude is kept out on "+s.cfg.Name())
		return
	}
	ctx, end, ok := s.workBegin(w, r)
	if !ok {
		return
	}
	defer end()
	longTransfer(w)
	dir := filepath.Join(claudeDir(), workJobDirs+workHex())
	files := filepath.Join(dir, "files")
	if err := os.MkdirAll(files, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "no room for the job on "+s.cfg.Name())
		return
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			logf("heavy work: couldn't delete a job's folder: %v", recErr(err))
		}
	}()
	r.Body = http.MaxBytesReader(baseWriter(w), r.Body, workClaudeMax)
	job, err := workClaudeRead(r, files)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "not a job for Claude: "+err.Error())
		return
	}
	o, at, err := v.workClaudeOptions(job, dir, files, peerOf(r).Can(auth.PermFiles) == auth.Allow)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	conv, err := claudeStart(o)
	if err != nil {
		writeErr(w, http.StatusConflict, "couldn't start Claude Code on "+s.cfg.Name())
		return
	}
	defer conv.Close() // before its folder goes

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	rc, enc := http.NewResponseController(w), json.NewEncoder(w)
	send := func(l workClaudeLine) {
		enc.Encode(l)
		rc.Flush()
	}
	rc.Flush()
	q, back := job.Input, func(t string) string { return t }
	if job.Files != "" {
		q = strings.ReplaceAll(q, job.Files, at)
		back = func(t string) string {
			return strings.ReplaceAll(strings.ReplaceAll(t, at, job.Files), files, job.Files)
		}
	}
	var text strings.Builder
	res, err := conv.Ask(ctx, q, func(l claudecode.Line) {
		switch l.Kind {
		case claudecode.Message:
			text.Reset()
			if job.Kind == workQuestion {
				send(workClaudeLine{K: "message"})
			}
		case claudecode.Text:
			text.WriteString(l.Text)
			if job.Kind == workQuestion {
				send(workClaudeLine{K: "text", T: l.Text})
			}
		case claudecode.Tool:
			if job.Kind == workQuestion {
				send(workClaudeLine{K: "tool", T: l.Tool})
			}
		}
	})
	if err == nil {
		err = ctx.Err() // unpaired, or no longer allowed, meanwhile
	}
	if err != nil {
		if ctx.Err() == nil {
			logf("heavy work: Claude for %s: %v", peerOf(r).Name, err)
		}
		send(workClaudeLine{K: "error", Error: clip(err.Error(), 200)})
		return
	}
	send(workClaudeLine{K: "end", End: &workClaudeEnd{Text: back(nonEmpty(res.Text, text.String())), IsError: res.IsError,
		Subtype: res.Subtype, Ms: res.Duration, Spend: res.Spend}})
}

// workClaudeRead reads a job and writes its files into dir.
func workClaudeRead(r *http.Request, dir string) (job workClaudeJob, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return job, errors.New("no parts")
	}
	p, err := mr.NextPart()
	if err != nil || p.FormName() != "job" {
		return job, errors.New("no job")
	}
	b, err := io.ReadAll(io.LimitReader(p, workClaudeText+1))
	switch {
	case err != nil:
		return job, errors.New("it didn't arrive whole")
	case len(b) > workClaudeText:
		return job, errors.New("too long")
	case json.Unmarshal(b, &job) != nil, !slices.Contains([]string{workQuick, workNotes, workQuestion}, job.Kind),
		strings.TrimSpace(job.Prompt) == "", strings.TrimSpace(job.Input) == "", !claudecode.ValidModel(job.Model),
		job.Files != "" && !workFilesRe.MatchString(job.Files):
		return job, errors.New("something is missing")
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return job, nil
		}
		if err != nil {
			return job, errors.New("it didn't arrive whole")
		}
		name := p.FormName()
		if job.Files == "" || !workFileRe.MatchString(name) {
			return job, errors.New("a file it can't have")
		}
		f := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			return job, errors.New("couldn't keep its files")
		}
		out, err := os.OpenFile(f, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return job, errors.New("couldn't keep its files")
		}
		_, err = io.Copy(out, p)
		if cerr := out.Close(); err != nil || cerr != nil {
			return job, errors.New("its files didn't arrive whole")
		}
	}
}

// workClaudeOptions is how Claude Code runs job here, in the job's folder dir with its files in files (at: as Claude
// Code sees them). notes: the device may use this computer's files, so its questions may read Orbit Notes.
func (v *voiceState) workClaudeOptions(job workClaudeJob, dir, files string, notes bool) (o claudecode.Options, at string, err error) {
	c := v.s.cfg.Get().Voice.Claude
	c.Dir, c.WSLDir, c.Model = "", "", job.Model // never the folder chosen here
	if o, err = v.claudeOptionsWith(c); err != nil {
		return o, "", err
	}
	o.Prompt = filepath.Join(dir, "prompt.txt")
	if !strings.Contains(job.Prompt, claudecode.AllAges) && !strings.Contains(job.Prompt, claudecode.AllAgesKeep) {
		rule := claudecode.AllAgesKeep // the rule holds whatever Orbithread asks
		if job.Kind == workQuestion {
			rule = claudecode.AllAges
		}
		job.Prompt += "\n" + rule
	}
	if err := os.WriteFile(o.Prompt, []byte(job.Prompt), 0o600); err != nil {
		return o, "", errors.New("no room for the job on " + v.s.cfg.Name())
	}
	if at, err = o.Path(files); err != nil {
		return o, "", errors.New("Orbithread's data folder isn't reachable from where Claude Code runs on " + v.s.cfg.Name())
	}
	o.Dir, o.AddDirs, o.Resume, o.NoFetch = at, nil, "", false
	o.NoWeb = job.NoWeb || job.Kind == workNotes
	o.RunMax = min(time.Duration(max(job.Max, 0))*time.Second, notesRunMost)
	if job.Kind == workQuick {
		o.Quick = true
		return o, at, nil
	}
	o.Forget = true
	if job.Kind == workQuestion && notes {
		v.notesGive(&o)
	}
	return o, at, nil
}

// ---- the PC that asks ----------------------------------------------------------------------------------------------

// claudeAny: Claude Code is on this computer, or on the device its work goes to.
func (v *voiceState) claudeAny() bool {
	if ok, _ := v.claudeStatus(); ok {
		return true
	}
	return !v.claudeOut() && len(v.s.workCan(config.WorkPrompts)) > 0
}

// workAsk has one of the devices ids run job, the first that does; on gets what comes meanwhile. The error says why none
// did, or is ctx's.
func (v *voiceState) workAsk(ctx context.Context, ids []string, job workClaudeJob, files []workFile, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	s := v.s
	body, kind, err := workClaudeBody(job, files)
	if err != nil {
		return claudecode.ResultInfo{}, err
	}
	why := errors.New("no device takes it")
	for i, id := range ids {
		p, _ := s.workKnown(id)
		if time.Since(p.at) > workFresh {
			p = s.workLookAt(ctx, id)
		}
		err := errors.New(p.err)
		if p.err == "" {
			var res claudecode.ResultInfo
			t0 := time.Now()
			if res, err = v.workAskOne(ctx, id, job, body, kind, on); err == nil {
				s.workRan(config.WorkPrompts, id, int(time.Since(t0).Milliseconds()), "")
				return res, nil
			}
		}
		if ctx.Err() != nil {
			return claudecode.ResultInfo{}, ctx.Err()
		}
		why = err
		s.workFailed(id)
		d, _ := s.cfg.Get().Device(id)
		logf("heavy work: %s: %s: %v", config.WorkPrompts, d.Name, err)
		if i == 0 && job.Kind != workQuick {
			s.ShowCard(platform.IslandCard{ID: workCardID, Kind: "info", Icon: "message", Title: "Claude can’t run on " + d.Name + " now",
				Text: err.Error(), Until: time.Now().Add(8 * time.Second)}, nil)
		}
	}
	s.workRan(config.WorkPrompts, "", 0, why.Error())
	return claudecode.ResultInfo{}, why
}

func (v *voiceState) workAskOne(ctx context.Context, id string, job workClaudeJob, body []byte, kind string, on func(claudecode.Line)) (res claudecode.ResultInfo, err error) {
	limit := claudecode.RunMax
	if job.Max > 0 {
		limit = time.Duration(job.Max) * time.Second
	}
	wctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	rctx, cancel := context.WithTimeout(wctx, limit+workClaudeSlack)
	defer cancel()
	defer func() {
		if c := context.Cause(wctx); err != nil && c != nil {
			err = c
		} else if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("it took too long")
		}
	}()
	go v.s.workAlive(rctx, id, stop)
	resp, err := v.s.workSend(rctx, http.MethodPost, id, workPath+"/claude", kind, body)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(bufio.NewReader(io.LimitReader(resp.Body, workClaudeBack)))
	for {
		var l workClaudeLine
		if err := dec.Decode(&l); err != nil {
			if rctx.Err() != nil {
				return res, rctx.Err()
			}
			return res, errors.New("it stopped before the answer was done")
		}
		switch l.K {
		case "message":
			on(claudecode.Line{Kind: claudecode.Message})
		case "text":
			on(claudecode.Line{Kind: claudecode.Text, Text: l.T})
		case "tool":
			on(claudecode.Line{Kind: claudecode.Tool, Tool: l.T})
		case "error":
			return res, errors.New(clip(nonEmpty(l.Error, "Claude failed there"), 200))
		case "end":
			switch {
			case l.End == nil:
				return res, errors.New("Claude failed there")
			case l.End.IsError: // its account's limit, no sign-in there: another device has its own
				return res, errors.New("Claude there: " + clip(nonEmpty(strings.TrimSpace(l.End.Text), "something went wrong"), 160))
			}
			return claudecode.ResultInfo{Text: l.End.Text, Subtype: l.End.Subtype, Duration: l.End.Ms, Spend: l.End.Spend}, nil
		}
	}
}

// workClaudeBody is a job with its files as a request's body.
func workClaudeBody(job workClaudeJob, files []workFile) ([]byte, string, error) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	w, err := mw.CreateFormField("job")
	if err == nil {
		err = json.NewEncoder(w).Encode(job)
	}
	if err == nil && b.Len() > workClaudeText {
		err = errors.New("too much text to send")
	}
	n := 0
	for _, f := range files {
		if err != nil {
			break
		}
		var data []byte
		if data, err = os.ReadFile(f.path); err != nil {
			err = recErr(err)
			break
		}
		if n += len(data); n > workClaudeFiles {
			err = errors.New("too many pictures to send")
			break
		}
		if w, err = mw.CreateFormFile(f.name, "x"); err == nil {
			_, err = w.Write(data)
		}
	}
	if err == nil {
		err = mw.Close()
	}
	return b.Bytes(), mw.FormDataContentType(), err
}

// workCall is one job as a conversation of one question, so that it's counted as any other (claudeCount).
type workCall struct {
	v     *voiceState
	ids   []string
	job   workClaudeJob
	files []workFile
}

func (c workCall) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	c.job.Input = q
	return c.v.workAsk(ctx, c.ids, c.job, c.files, on)
}
func (workCall) Alive() bool       { return true }
func (workCall) Close()            {}
func (workCall) SessionID() string { return "" }

// workQuickly is claudeQuick on another device (false: it's done here).
func (v *voiceState) workQuickly(ctx context.Context, file, prompt, model, input string) (string, bool) {
	ids := v.s.workCan(config.WorkPrompts)
	if len(ids) == 0 {
		return "", false
	}
	res, err := claudeCount{workCall{v: v, ids: ids, job: workClaudeJob{Kind: workQuick, Prompt: prompt, Model: model}}, quickUse(file)}.
		Ask(ctx, input, func(claudecode.Line) {})
	return strings.TrimSpace(res.Text), err == nil
}

// workNotes writes a meeting's notes on another device (false: they're written here). The transcript and the
// screenshots go there for as long as it takes; the meeting's folder stays here.
func (v *voiceState) workNotes(d recDone) (notesOut, bool) {
	ids := v.s.workCan(config.WorkPrompts)
	if len(ids) == 0 || v.claudeOut() {
		return notesOut{}, false
	}
	token := "orbit-files-" + workHex()
	var files []workFile
	var sh notesSheets
	if len(d.shots) > 0 {
		tmp, drop, err := notesTemp()
		if err != nil {
			return notesOut{}, false
		}
		defer drop()
		if sh, err = notesMakeSheets(&d, d.dir, tmp); err != nil {
			logf("voice: the meeting's notes: no contact sheets: %v", recErr(err))
			sh = notesSheets{}
		}
		for i := range sh.list {
			f := workFile{"sheets/" + filepath.Base(sh.list[i].file), sh.list[i].file}
			files = append(files, f)
			sh.list[i].file = filepath.Join(token, filepath.FromSlash(f.name))
		}
		for _, x := range d.shots {
			files = append(files, workFile{x.name, filepath.Join(d.dir, filepath.FromSlash(x.name))})
		}
	}
	q := v.notesQuestion(d, claudecode.Options{}, token, sh, false)
	for _, f := range files { // with / between, whatever this computer writes
		q = strings.ReplaceAll(q, filepath.Join(token, filepath.FromSlash(f.name)), path.Join(token, f.name))
	}
	limit := notesLimit(d.length(), len(sh.list))
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(len(ids))*(limit+2*workClaudeSlack))
	defer cancel()
	job := workClaudeJob{Kind: workNotes, Prompt: notesPrompt, Model: v.s.cfg.Get().Voice.MeetModel(), NoWeb: true, Files: token,
		Max: int(limit / time.Second)}
	res, err := claudeCount{workCall{v: v, ids: ids, job: job, files: files}, useNotes}.Ask(ctx, q, func(claudecode.Line) {})
	if err != nil || strings.TrimSpace(res.Text) == "" {
		return notesOut{}, false
	}
	return notesOut{strings.TrimSpace(res.Text), []string{token}, false}, true
}

// ---- conversations -------------------------------------------------------------------------------------------------

// workConv is the plain conversation while another device answers it: each question goes with what was said before.
type workConv struct {
	v     *voiceState
	noWeb bool
	rec   *claudeChat
}

func (c *workConv) Alive() bool       { return true }
func (c *workConv) Close()            {}
func (c *workConv) SessionID() string { return "" }

func (c *workConv) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	v, s := c.v, c.v.s
	if ids := s.workCan(config.WorkPrompts); len(ids) > 0 {
		d, _ := s.cfg.Get().Device(ids[0])
		v.claudePill("Claude is thinking on " + d.Name + "…")
		said := false
		cfg := s.cfg.Get().Voice
		job := workClaudeJob{Kind: workQuestion, Prompt: v.claudePrompt(), Model: cfg.AskModel(), Input: v.workPast(c.rec) + q, NoWeb: c.noWeb}
		res, err := v.workAsk(ctx, ids, job, nil, func(l claudecode.Line) {
			said = said || l.Kind == claudecode.Text
			on(l)
		})
		if err == nil || ctx.Err() != nil {
			return res, err
		}
		if said { // it starts again: what came so far goes
			on(claudecode.Line{Kind: claudecode.Tool})
			on(claudecode.Line{Kind: claudecode.Message})
		}
	}
	conv, err := v.claudeConvHere(c.noWeb)
	if err != nil {
		return claudecode.ResultInfo{}, err
	}
	v.claudePill("Claude is thinking…")
	return conv.Ask(ctx, q, on)
}

// workConvNow is the plain conversation on another device (nil: it's answered here). With Automatic, a conversation
// that runs here stays here until its process ends.
func (v *voiceState) workConvNow(noWeb bool) claudeConv {
	cfg := v.s.cfg.Get().Voice
	where := cfg.Work.Effective(config.WorkPrompts)
	if where == config.WorkHere || v.claudeOut() || v.s.opt.Demo {
		return nil
	}
	if c := cfg.Claude; c.MCPAsk != "" || c.Where != config.ClaudeWhereWSL && c.Dir != "" || c.Where == config.ClaudeWhereWSL && c.WSLDir != "" {
		v.s.workRan(config.WorkPrompts, "", 0, "the folder or the MCP servers you chose for Claude are here")
		return nil
	}
	ids := v.s.workCan(config.WorkPrompts)
	if len(ids) == 0 {
		why := ""
		if where != config.WorkAuto {
			p, _ := v.s.workKnown(where)
			why = nonEmpty(p.err, "it failed a moment ago")
		}
		v.s.workRan(config.WorkPrompts, "", 0, why)
		return nil
	}
	c := &v.claude
	c.startMu.Lock()
	defer c.startMu.Unlock()
	c.mu.Lock()
	rec, old := c.chatRec(false), c.conv
	noWeb = noWeb || rec.noWeb
	_, away := old.(*workConv)
	c.chatSync()
	if old != nil && !away && old.Alive() && where == config.WorkAuto && c.noWeb == noWeb ||
		rec.session != "" && !slices.ContainsFunc(rec.turns, func(t chatTurn) bool { return t.State == turnDone }) {
		c.mu.Unlock() // it runs here, or was continued from the past list: only Claude Code here knows it
		return nil
	}
	if rec.session != "" { // what was said so far stays on the list, to continue here
		c.chatEnd(rec)
		rec.session = ""
	}
	conv := &workConv{v: v, noWeb: noWeb, rec: rec}
	rec.away, rec.noWeb, rec.resuming = true, noWeb, false
	c.conv, c.noWeb = conv, noWeb
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	v.claudeIdleFrom()
	return conv
}

// workPast is what was said in conversation rec, to go before the next question ("": nothing yet); the newest of it
// when it's long.
func (v *voiceState) workPast(rec *claudeChat) string {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	var parts []string
	n := 0
	for _, t := range slices.Backward(rec.turns) {
		if t.State != turnDone {
			continue
		}
		p := "Me: " + t.Q + "\nYou: " + t.A
		if n += len(p); n > workPastMax {
			break
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return ""
	}
	slices.Reverse(parts)
	return "<earlier>\n" + strings.Join(parts, "\n") + "\n</earlier>\nThat is our conversation so far. My next message:\n\n"
}

// pastConv is a conversation that another device answered so far, on this computer: its first question goes with what
// was said.
type pastConv struct {
	claudeConv
	past string
}

func (c *pastConv) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	q, c.past = c.past+q, ""
	return c.claudeConv.Ask(ctx, q, on)
}
