// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/speak"
)

// workClaudeRig is a work rig with asking Claude on, and a fake Claude Code on both PCs: far is what the helper's jobs
// started, here what the laptop started.
type workClaudeRig struct {
	*workRig
	v     *voiceState
	cmu   sync.Mutex
	far   []*fakeClaude
	here  []*fakeClaude
	fopts []claudecode.Options
	hopts []claudecode.Options
	say   func(far bool, o claudecode.Options, q string) ([]claudecode.Line, claudecode.ResultInfo, error)
	wait  chan struct{} // set: each line of the helper's waits for one
}

func newWorkClaude(t *testing.T) *workClaudeRig {
	c := &workClaudeRig{workRig: newWorkRig(t)}
	oldFind, oldStart, oldDir, oldSpeak, oldCfg := claudeFind, claudeStart, claudeDir, speakNew, claudeConfigFile
	oldFollow, oldMin, oldMax := claudeFollowFor, answerMin, answerMax
	dir := t.TempDir()
	claudeDir = func() string { return dir }
	claudeConfigFile = func() string { return filepath.Join(dir, ".claude.json") }
	claudeFind = func() (string, error) { return `C:\claude.exe`, nil }
	speakNew = func() (speak.Engine, error) { return newFakeSpeech(), nil }
	claudeStart = func(o claudecode.Options) (claudeConv, error) {
		c.cmu.Lock()
		defer c.cmu.Unlock()
		far := strings.Contains(o.Dir, workJobDirs)
		f := &fakeClaude{sess: "00000000-0000-4000-8000-000000000001"}
		f.say = func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) { return c.say(far, o, q) }
		if far {
			f.step = c.wait
			c.far, c.fopts = append(c.far, f), append(c.fopts, o)
		} else {
			c.here, c.hopts = append(c.here, f), append(c.hopts, o)
		}
		return f, nil
	}
	c.say = func(far bool, _ claudecode.Options, q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		if far {
			return answers("From the helper.")(q)
		}
		return answers("From the laptop.")(q)
	}
	c.v = c.lap.srv.voice()
	c.lap.srv.opt.VaultDir, c.help.srv.opt.VaultDir = filepath.Join(t.TempDir(), "none"), t.TempDir()
	c.lap.cfg.Update(func(g *config.Config) error {
		g.Voice.Enabled, g.Voice.Claude.Enabled = true, true
		return nil
	})
	t.Cleanup(func() {
		c.v.claudeShutdown()
		c.v.claude.answers.Wait()
		claudeFind, claudeStart, claudeDir, speakNew, claudeConfigFile = oldFind, oldStart, oldDir, oldSpeak, oldCfg
		claudeFollowFor, answerMin, answerMax = oldFollow, oldMin, oldMax
	})
	return c
}

// ask asks a question as the listener does and returns the finished answer.
func (c *workClaudeRig) ask(q string) string {
	c.t.Helper()
	c.v.claudeAsk(q)
	return c.answer(q)
}

func (c *workClaudeRig) turn(q string) (t chatTurn, ok bool) {
	ch := &c.v.claude
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.chat == nil {
		return t, false
	}
	for _, x := range ch.chat.turns {
		if x.Q == q {
			t, ok = x, true
		}
	}
	return t, ok
}

func (c *workClaudeRig) answer(q string) string {
	c.t.Helper()
	for i := 0; i < 2000; i++ {
		if t, ok := c.turn(q); ok && (t.State == turnDone || t.State == turnError) {
			return t.A
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.t.Fatalf("no answer to %q\n%s", q, c.logged())
	return ""
}

func (c *workClaudeRig) counts() (far, here int) {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	return len(c.far), len(c.here)
}

// none checks that nothing of a job is left on the helper.
func (c *workClaudeRig) none() {
	c.t.Helper()
	left := func() []string { l, _ := filepath.Glob(filepath.Join(claudeDir(), workJobDirs+"*")); return l }
	for i := 0; i < 400 && len(left()) > 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if l := left(); len(l) > 0 {
		c.t.Errorf("left on the helper: %v", l)
	}
}

func (c *workClaudeRig) put(body string) {
	c.t.Helper()
	if r := c.lap.req("PUT", "/api/work/local", local, "session", body); r.Code != 200 {
		c.t.Fatalf("%s: %d %s", body, r.Code, r.Body)
	}
}

// Questions are answered by the helper's Claude Code, each with what was said before; nothing stays there. Chosen for
// this computer again, the conversation goes on here with everything said.
func TestWorkClaudeAsk(t *testing.T) {
	c := newWorkClaude(t)
	if got := c.ask("before?"); got != "From the laptop." {
		t.Fatalf("off by default: %q", got)
	}
	c.use(config.WorkPrompts)
	if got := c.ask("capital of France?"); got != "From the helper." || c.last(config.WorkPrompts).Device != "pcA" {
		t.Fatalf("got %q, last %+v", got, c.last(config.WorkPrompts))
	}
	c.none()
	q := c.far[0].questions()[0]
	inOrder(t, q, "Me: before?", "You: From the laptop.", "capital of France?")
	if o := c.fopts[0]; !o.Forget || o.Resume != "" || o.MCPConfig != "" || o.NoWeb {
		t.Fatalf("the helper ran it with %+v", o)
	}
	c.ask("and Spain?")
	inOrder(t, c.far[1].questions()[0], "Me: before?", "Me: capital of France?", "You: From the helper.", "and Spain?")
	c.put(`{"where":{"prompts":""}}`)
	if got := c.ask("and Italy?"); got != "From the laptop." {
		t.Fatalf("back here: %q", got)
	}
	_, n := c.counts()
	inOrder(t, c.here[n-1].questions()[0], "Me: and Spain?", "and Italy?")
	c.ask("and Malta?")
	if _, m := c.counts(); m != n || c.here[n-1].questions()[1] != "and Malta?" {
		t.Fatalf("the conversation here started again: %d, %q", m, c.here[n-1].questions())
	}
	for _, w := range []string{"earlier>", "From the helper"} {
		if strings.Contains(c.logged(), w) {
			t.Errorf("%q is in a log", w)
		}
	}
}

// The helper's Orbit Notes are read only for a device that may use its files.
func TestWorkClaudeNotesOfHelper(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	c.help.setPerm("pcB", auth.PermFiles, auth.Deny)
	c.ask("one?")
	c.help.setPerm("pcB", auth.PermFiles, auth.Allow)
	c.ask("two?")
	if a, b := c.fopts[0].AddDirs, c.fopts[1].AddDirs; len(a) != 0 || !slices.Equal(b, []string{c.help.srv.opt.VaultDir}) {
		t.Fatalf("folders: %v without, %v with", a, b)
	}
}

// The network goes in the middle of an answer: it's answered here from the start, with what was said before.
func TestWorkClaudeLost(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	c.ask("first?")
	c.wait = make(chan struct{})
	c.v.claudeAsk("second?")
	c.wait <- struct{}{}
	c.wait <- struct{}{}
	for i := 0; ; i++ {
		if x, ok := c.turn("second?"); ok && x.A != "" {
			break
		} else if i > 1000 {
			t.Fatal("nothing streamed from the helper")
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.cut.Store(true)
	if got := c.answer("second?"); got != "From the laptop." {
		t.Fatalf("got %q\n%s", got, c.logged())
	}
	_, n := c.counts()
	inOrder(t, c.here[n-1].questions()[0], "Me: first?", "You: From the helper.", "second?")
	if l := c.last(config.WorkPrompts); l.Device != "" || l.Why == "" {
		t.Fatalf("last %+v", l)
	}
}

// Claude's own failure on the helper (its limit, no sign-in) isn't an answer: it's done here.
func TestWorkClaudeFailsThere(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	c.say = func(far bool, _ claudecode.Options, q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		if far {
			return nil, claudecode.ResultInfo{IsError: true, Text: "You've hit your limit"}, nil
		}
		return answers("Here.")(q)
	}
	if got := c.ask("hello?"); got != "Here." || !strings.Contains(c.last(config.WorkPrompts).Why, "limit") {
		t.Fatalf("%q, last %+v", got, c.last(config.WorkPrompts))
	}
}

// Stopping an answer stops it on the helper too.
func TestWorkClaudeStop(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	c.wait = make(chan struct{})
	c.v.claudeAsk("long one?")
	c.wait <- struct{}{}
	c.v.claudeStop()
	claudeWait(t, "the helper to stop", func() bool { c.far[0].mu.Lock(); defer c.far[0].mu.Unlock(); return c.far[0].closed })
	c.none()
	if _, n := c.counts(); n != 0 {
		t.Fatal("a stopped question was asked again here")
	}
}

// What needs this computer stays on it: a chosen folder, MCP servers.
func TestWorkClaudeStays(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	c.lap.cfg.Update(func(g *config.Config) error { g.Voice.Claude.Dir = t.TempDir(); return nil })
	if got := c.ask("in my folder?"); got != "From the laptop." || !strings.Contains(c.last(config.WorkPrompts).Why, "folder") {
		t.Fatalf("%q, last %+v", got, c.last(config.WorkPrompts))
	}
}

// Automatic: questions stay here while Claude Code is here and the computer has power and room.
func TestWorkClaudeAutomatic(t *testing.T) {
	c := newWorkClaude(t)
	c.help.setPerm("pcB", auth.PermWork, auth.Allow)
	c.put(`{"where":{"prompts":"auto"}}`)
	s := c.lap.srv
	s.workLookAt(context.Background(), "pcA")
	set := func(o workOffer) {
		a := s.workAsks()
		a.mu.Lock()
		a.here = &o
		a.mu.Unlock()
	}
	for _, x := range []struct {
		name string
		o    workOffer
		away bool
	}{
		{"idle", workOffer{Claude: true, CPU: 0.1, MemFree: 8 << 30}, false},
		{"no Claude Code", workOffer{CPU: 0.1, MemFree: 8 << 30}, true},
		{"battery", workOffer{Claude: true, Battery: &workPower{Level: 90}}, true},
		{"plugged", workOffer{Claude: true, Battery: &workPower{Level: 90, Plugged: true}}, false},
		{"busy", workOffer{Claude: true, CPU: 0.95}, true},
		{"no memory", workOffer{Claude: true, MemFree: 1 << 29}, true},
	} {
		set(x.o)
		if got := len(s.workCan(config.WorkPrompts)) > 0; got != x.away {
			t.Errorf("%s: away %v", x.name, got)
		}
	}
}

// Keep Claude out: the laptop asks nobody, the helper refuses and stops what runs.
func TestWorkNoClaude(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	ctx := context.Background()
	c.put(`{"noClaude":true}`)
	if !strings.Contains(c.lap.req("GET", "/api/work/local", local, "session", "").Body.String(), `"noClaude":true`) {
		t.Fatal("the switch isn't in the view")
	}
	if c.v.claudeOn() || len(c.v.claudeOffWhy("x")) < 2 {
		t.Fatal("asking Claude is still on")
	}
	if _, err := c.v.claudeQuick(ctx, "q.txt", "p", "haiku", "hello"); !errors.Is(err, errClaudeOut) {
		t.Fatalf("a quick call: %v", err)
	}
	if _, err := c.v.notesWrite(recDone{dir: t.TempDir()}); !errors.Is(err, errClaudeOut) {
		t.Fatalf("notes: %v", err)
	}
	if far, here := c.counts(); far+here != 0 {
		t.Fatalf("Claude Code was started: %d there, %d here", far, here)
	}
	c.put(`{"noClaude":false}`)

	c.wait = make(chan struct{})
	c.v.claudeAsk("still going?")
	c.wait <- struct{}{}
	c.help.cfg.Update(func(g *config.Config) error { g.Voice.Work.NoClaude = true; return nil })
	if got := c.answer("still going?"); got != "From the laptop." {
		t.Fatalf("got %q", got)
	}
	c.none()
	n, _ := c.counts()
	if _, err := c.v.workAskOne(ctx, "pcA", workClaudeJob{}, nil, "", nil); err == nil {
		t.Fatal("the helper took a job although Claude is kept out there")
	}
	if p := c.lap.srv.workLookAt(ctx, "pcA"); workAble(p, config.WorkPrompts) == "" || workAble(p, config.WorkDictation) != "" {
		t.Fatalf("what it can do: %+v", p.offer)
	}
	if m, _ := c.counts(); m != n {
		t.Fatal("Claude Code was started there")
	}
}

// The quick calls (Dictation's cleanup) run there too, without a kept conversation; lost, they run here.
func TestWorkClaudeQuick(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	prompt := ""
	c.say = func(far bool, o claudecode.Options, q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		if far {
			b, _ := os.ReadFile(o.Prompt)
			prompt = string(b)
			return answers("From the helper.")(q)
		}
		return answers("From the laptop.")(q)
	}
	got, err := c.v.claudeQuick(context.Background(), "clean.txt", "Clean it.", "haiku", "um hello")
	if !strings.HasPrefix(prompt, "Clean it.") || !strings.Contains(prompt, claudecode.AllAgesKeep) {
		t.Errorf("the prompt there: %q", prompt)
	}
	if err != nil || got != "From the helper." || !c.fopts[0].Quick || c.far[0].questions()[0] != "um hello" {
		t.Fatalf("%q, %v, %+v", got, err, c.fopts)
	}
	c.none()
	c.help.setPerm("pcB", auth.PermWork, auth.Deny)
	if got, err = c.v.claudeQuick(context.Background(), "clean.txt", "Clean it.", "haiku", "um hello"); err != nil || got != "From the laptop." {
		t.Fatalf("not allowed any more: %q, %v", got, err)
	}
}

// A meeting's notes are written there from the transcript and the screenshots; the pictures' paths in the answer are
// the meeting's own again, and nothing of it is left.
func TestWorkClaudeNotes(t *testing.T) {
	c := newWorkClaude(t)
	c.use(config.WorkPrompts)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700)
	var b bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 320, 200))
	jpeg.Encode(&b, img, nil)
	name := recShotsDir + "/0001.jpg"
	os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), b.Bytes(), 0o600)
	pathRe := regexp.MustCompile(`\S*` + recShotsDir + `/0001\.jpg`)
	c.say = func(far bool, o claudecode.Options, q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		p := pathRe.FindString(q)
		if got, err := os.ReadFile(p); !far || err != nil || !bytes.Equal(got, b.Bytes()) {
			t.Errorf("the screenshot %q there: %v", p, err)
		}
		if !o.NoWeb || !o.Forget || !strings.HasPrefix(p, o.Dir) {
			t.Errorf("options %+v", o)
		}
		return answers("# Pricing\n\n![](" + p + ")")(q)
	}
	d := recDone{dir: dir, at: time.Now(), start: time.Now(), shots: []recShot{{name: name}}}
	out, err := c.v.notesWrite(d)
	if err != nil || !regexp.MustCompile(`!\[\]\(orbit-files-[0-9a-f]{16}/`+recShotsDir+`/0001\.jpg\)`).MatchString(out.text) {
		t.Fatalf("%q, %v\n%s", out.text, err, c.logged())
	}
	if got := notesImages(out.text, d.shots, out.at, "x/"); !strings.Contains(got, "x/"+recShotsDir+"/0001.jpg") || strings.Contains(got, "orbit-files") {
		t.Fatalf("in the note: %q", got)
	}
	c.none()
}

// Only a proper job is taken, and no file goes outside its folder.
func TestWorkClaudeBadJobs(t *testing.T) {
	good := `{"kind":"ask","prompt":"p","model":"haiku","input":"q","files":"orbit-files-0123456789abcdef"}`
	try := func(job string, files ...string) error {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		w, _ := mw.CreateFormField("job")
		w.Write([]byte(job))
		for _, f := range files {
			w, _ := mw.CreateFormFile(f, "x")
			w.Write([]byte("data"))
		}
		mw.Close()
		r, _ := http.NewRequest("POST", "/", &b)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		_, err := workClaudeRead(r, t.TempDir())
		return err
	}
	if err := try(good, "shots/0001.jpg", "sheets/a.jpg"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"../x.jpg", "shots/../../x", "/etc/passwd", "shots/.hidden", "shots", "a/b/c.jpg", `shots\x.jpg`, "C:/x", "shots/a:b"} {
		if try(good, f) == nil {
			t.Errorf("a file %q was taken", f)
		}
	}
	if try(good, "shots/1.jpg", "shots/1.jpg") == nil {
		t.Error("the same file twice")
	}
	for _, j := range []string{`{}`, `x`, strings.Replace(good, "ask", "shell", 1), strings.Replace(good, "haiku", "--x", 1),
		strings.Replace(good, "orbit-files-", "", 1), strings.Replace(good, `"q"`, `" "`, 1)} {
		if try(j) == nil {
			t.Errorf("a job %s was taken", j)
		}
	}
	if try(`{"kind":"ask","prompt":"p","model":"haiku","input":"q"}`, "shots/1.jpg") == nil {
		t.Error("a file without the job saying so")
	}
}

// What a crash left is deleted at the start; the rest of Claude's folder stays.
func TestWorkClaudeSweep(t *testing.T) {
	old, dir := claudeDir, t.TempDir()
	defer func() { claudeDir = old }()
	claudeDir = func() string { return dir }
	os.MkdirAll(filepath.Join(dir, workJobDirs+"1", "files"), 0o700)
	os.MkdirAll(filepath.Join(dir, "work"), 0o700)
	workClaudeSweep()
	if es, _ := os.ReadDir(dir); len(es) != 1 || es[0].Name() != "work" {
		t.Fatal(es)
	}
}

// A question, and one that follows it, answered by the helper's real Claude Code (ORBIT_REAL_CLAUDE = its path).
func TestWorkClaudeReal(t *testing.T) {
	exe := os.Getenv("ORBIT_REAL_CLAUDE")
	if exe == "" {
		t.Skip("ORBIT_REAL_CLAUDE isn't set")
	}
	real := claudeStart
	c := newWorkClaude(t)
	fake := claudeStart
	claudeFind = func() (string, error) { return exe, nil }
	claudeStart = func(o claudecode.Options) (claudeConv, error) {
		if !strings.Contains(o.Dir, workJobDirs) {
			return fake(o)
		}
		c.cmu.Lock()
		c.fopts = append(c.fopts, o)
		c.cmu.Unlock()
		return real(o)
	}
	c.use(config.WorkPrompts)
	q := "Remember the number 4917. What do its digits add up to? Digits only."
	c.v.claudeAsk(q)
	wait := func(q string) string {
		for i := 0; i < 900; i++ {
			if x, ok := c.turn(q); ok && (x.State == turnDone || x.State == turnError) {
				return x.A + x.Error
			}
			time.Sleep(100 * time.Millisecond)
		}
		return ""
	}
	if a := wait(q); !strings.Contains(a, "21") {
		t.Errorf("first answer %q", a)
	}
	q = "Which number did I ask you to remember? Digits only."
	c.v.claudeAsk(q)
	if a := wait(q); !strings.Contains(a, "4917") {
		t.Errorf("second answer %q", a)
	}
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if len(c.fopts) < 1 || len(c.here) > 0 {
		t.Errorf("helper started %d, laptop %d", len(c.fopts), len(c.here))
	}
	for _, o := range c.fopts {
		if _, err := os.Stat(o.Dir); err == nil {
			t.Errorf("the job's folder is still there: %s", o.Dir)
		}
	}
}
