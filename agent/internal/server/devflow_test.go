// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// PROTOCOL 28: developer flow.

func needShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
}

// withCommands adds commands to an env's config.
func withCommands(t *testing.T, e *env, cmds ...config.Command) {
	t.Helper()
	if _, err := e.cfg.Update(func(c *config.Config) error { c.Commands = append(c.Commands, cmds...); return nil }); err != nil {
		t.Fatal(err)
	}
}

// lastLine is the final {"exit"…} line of a command stream.
func lastLine(body string) map[string]any {
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	var m map[string]any
	json.Unmarshal([]byte(lines[len(lines)-1]), &m)
	return m
}

func TestRunCommandOutput(t *testing.T) {
	needShell(t)
	e := newEnv(t, nil)
	var cards []platform.IslandCard
	var cardsMu sync.Mutex
	old := islandCardsSet
	islandCardsSet = func(c []platform.IslandCard) { cardsMu.Lock(); cards = append(cards, c...); cardsMu.Unlock() }
	t.Cleanup(func() { islandCardsSet = old })
	withCommands(t, e, config.Command{ID: "build", Label: "Build", Run: "sh", Args: []string{"-c", "echo out; echo err >&2; printf tail; exit 3"}, Output: true})

	w := e.req("POST", "/api/commands/build/run?stream=1", tsPeer, testKey, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != cmdTextType {
		t.Fatalf("run: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	body := w.Body.String()
	if !strings.Contains(body, "out\n") || !strings.Contains(body, "err\n") || !strings.Contains(body, "tail\n{") {
		t.Errorf("output %q", body)
	}
	if m := lastLine(body); m["exit"] != float64(3) {
		t.Errorf("last line %v in %q", m, body)
	}
	cardsMu.Lock()
	shown := slices.ContainsFunc(cards, func(c platform.IslandCard) bool {
		return c.Kind == "job" && c.Title == "Running Build" && c.Text == "for Peer PC" && len(c.Buttons) == 1 && c.Buttons[0].ID == "stop"
	})
	cardsMu.Unlock()
	if !shown {
		t.Errorf("no job card: %+v", cards)
	}
	if len(e.srv.Cards()) != 0 {
		t.Errorf("card left after the run: %+v", e.srv.Cards())
	}

	// only names from config.json, stream=1 required, other commands start visibly as before
	if w := e.req("POST", "/api/commands/nope/run?stream=1", tsPeer, testKey, ""); w.Code != 404 {
		t.Errorf("unknown command: %d", w.Code)
	}
	if w := e.req("POST", "/api/commands/build/run", tsPeer, testKey, ""); w.Code != 400 {
		t.Errorf("no stream=1: %d", w.Code)
	}
	w = e.req("POST", "/api/commands/steam/run?stream=1", tsPeer, testKey, "")
	if m := lastLine(w.Body.String()); w.Code != 200 || m["started"] != true {
		t.Errorf("visible command: %d %s", w.Code, w.Body)
	}
	if got := e.exec.got(); len(got) != 1 || !strings.HasPrefix(got[0], "run:steam.exe -silent") {
		t.Errorf("exec: %v", got)
	}

	// permission commands: deny refuses, ask prompts (naming the command)
	e.setPerm("peer1", auth.PermCommands, auth.Deny)
	if w := e.req("POST", "/api/commands/build/run?stream=1", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("denied: %d", w.Code)
	}
	e.setPerm("peer1", auth.PermCommands, auth.Ask)
	oldC := auth.Consent
	var asked []string
	auth.Consent = func(peer, perm, detail string) (bool, bool) {
		asked = append(asked, perm+"|"+detail)
		return false, false
	}
	t.Cleanup(func() { auth.Consent = oldC })
	if w := e.req("POST", "/api/commands/build/run?stream=1", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("refused prompt: %d", w.Code)
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "commands|") || !strings.Contains(asked[0], "Build") {
		t.Errorf("prompt: %v", asked)
	}
}

func TestCommandOutputLimit(t *testing.T) {
	needShell(t)
	e := newEnv(t, nil)
	withCommands(t, e, config.Command{ID: "big", Run: "sh", Args: []string{"-c", "head -c 1200000 /dev/zero | tr '\\0' a; echo; echo after"}, Output: true})
	w := e.req("POST", "/api/commands/big/run?stream=1", local, "session", "")
	body := w.Body.String()
	if n := strings.Count(body[:max(0, strings.Index(body, "[Orbithread"))], "a"); n != maxCmdOutput {
		t.Errorf("%d bytes of output passed on, want %d", n, maxCmdOutput)
	}
	if !strings.Contains(body, "output stopped at 1 MB") || strings.Contains(body, "after") {
		t.Errorf("tail %q", body[max(0, len(body)-200):])
	}
	if m := lastLine(body); m["exit"] != float64(0) {
		t.Errorf("last line %v", m)
	}
}

func TestCommandKillOnClose(t *testing.T) {
	needShell(t)
	e := newEnv(t, nil)
	withCommands(t, e,
		config.Command{ID: "kill", Run: "sh", Args: []string{"-c", "echo started; sleep 30"}, Output: true, KillOnClose: true},
		config.Command{ID: "keep", Run: "sh", Args: []string{"-c", "echo started; sleep 1"}, Output: true})
	run := func(name string) time.Duration {
		ctx, cancel := context.WithCancel(context.Background())
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/commands/"+name+"/run?stream=1", nil).WithContext(ctx)
		r.RemoteAddr = tsPeer
		r.Header.Set("Authorization", "Bearer "+testKey)
		pr, pw := io.Pipe()
		w := &pipeRecorder{ResponseRecorder: httptest.NewRecorder(), pw: pw}
		done := make(chan struct{})
		go func() { e.srv.Handler().ServeHTTP(w, r); pw.Close(); close(done) }()
		br := bufio.NewReader(pr)
		if l, _ := br.ReadString('\n'); l != "started\n" {
			t.Errorf("%s: first line %q", name, l)
		}
		go io.Copy(io.Discard, br)
		cancel() // the viewer goes away
		<-done
		start := time.Now()
		for e.srv.cmdJobs().count() > 0 && time.Since(start) < 10*time.Second {
			time.Sleep(20 * time.Millisecond)
		}
		return time.Since(start)
	}
	if took := run("kill"); took > 5*time.Second {
		t.Errorf("killOnClose: still running after %s", took)
	}
	if took := run("keep"); took < 300*time.Millisecond {
		t.Errorf("without killOnClose it ended after %s (killed?)", took)
	}
}

func (j *cmdJobs) count() int { j.mu.Lock(); defer j.mu.Unlock(); return len(j.list) }

// pipeRecorder streams what a handler writes (httptest.ResponseRecorder only buffers).
type pipeRecorder struct {
	*httptest.ResponseRecorder
	pw  *io.PipeWriter
	job string // X-Orbit-Job as sent
}

func (p *pipeRecorder) WriteHeader(code int) {
	p.job = p.Header().Get(jobHeader)
	p.ResponseRecorder.WriteHeader(code)
}

func (p *pipeRecorder) Write(b []byte) (int, error) { return p.pw.Write(b) }
func (p *pipeRecorder) Flush()                      {}

// twoPCs: env a (this PC) paired with a real in-process agent b, which sees a's requests as peer1 over Tailscale.
func twoPCs(t *testing.T, aMods ...func(*Options, *registry.Options)) (a, b *env, bID string) {
	t.Helper()
	b = newEnv(t, func(o *Options, _ *registry.Options) {
		o.Config.Update(func(c *config.Config) error { c.ID, c.Name = "bpc1", "Build box"; return nil })
	})
	bsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = tsPeer // a over Tailscale
		b.srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(bsrv.Close)
	_, ps, _ := net.SplitHostPort(bsrv.Listener.Addr().String())
	port, _ := strconv.Atoi(ps)
	a = newEnv(t, func(o *Options, r *registry.Options) {
		onTailnet(port)(o, r)
		for _, m := range aMods {
			m(o, r)
		}
	})
	a.pairAgent(t, "bpc1", "127.0.0.1", port, testKey)
	a.reg.RefreshNow(context.Background())
	if d, ok := a.reg.Device("bpc1"); !ok || !d.Agent || !d.Online {
		t.Fatalf("b not seen: %+v %v", d, ok)
	}
	return a, b, "bpc1"
}

func TestRunCommandOnOtherPC(t *testing.T) {
	needShell(t)
	a, b, id := twoPCs(t)
	withCommands(t, b, config.Command{ID: "test", Label: "Tests", Run: "sh", Args: []string{"-c", "echo ok from b"}, Output: true})
	b.reg.RefreshNow(context.Background())
	a.reg.RefreshNow(context.Background())
	d, _ := a.reg.Device(id)
	if !slices.ContainsFunc(d.CustomActions, func(c model.CustomAction) bool { return c.ID == "test" && c.Output }) {
		t.Errorf("b's commands as a sees them: %+v", d.CustomActions)
	}
	w := a.req("POST", "/api/devices/"+id+"/commands/test/run", local, "session", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != cmdTextType || !strings.HasPrefix(w.Body.String(), "ok from b\n") {
		t.Fatalf("proxied run: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if m := lastLine(w.Body.String()); m["exit"] != float64(0) {
		t.Errorf("last line %v", m)
	}
	if w := a.req("POST", "/api/devices/"+id+"/commands/nope/run", local, "session", ""); w.Code != 404 || !strings.Contains(errorOf(t, w), "no such command") {
		t.Errorf("unknown: %d %s", w.Code, w.Body)
	}
	b.setPerm("peer1", auth.PermCommands, auth.Deny)
	if w := a.req("POST", "/api/devices/"+id+"/commands/test/run", local, "session", ""); w.Code != 403 {
		t.Errorf("denied there: %d %s", w.Code, w.Body)
	}
	// a paired device can't use the dashboard route
	if w := a.req("POST", "/api/devices/"+id+"/commands/test/run", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("relay by a device: %d", w.Code)
	}
}

func TestShortcutCodeKind(t *testing.T) {
	kind, dev, arg, ok := parseShortcutID("code:desk%3A1:VDMgQ29kZQ")
	if !ok || kind != "code" || dev != "desk:1" || arg != "VDMgQ29kZQ" {
		t.Errorf("code: %q %q %q %v", kind, dev, arg, ok)
	}
	for _, bad := range []string{"code:", "code:desk", "code:desk:", "code:desk:a/b", "code:de sk:YQ"} {
		if validShortcutID(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if !validIntent("shortcut:code:desk:YQ") {
		t.Errorf("intent refused")
	}
}

// codeLines runs POST /api/devices/{id}/code and returns its progress lines.
func codeLines(t *testing.T, e *env, id, app string) []codeStep {
	t.Helper()
	w := e.req("POST", "/api/devices/"+id+"/code", local, "session", `{"app":"`+app+`"}`)
	if w.Code != 200 {
		t.Fatalf("code: %d %s", w.Code, w.Body)
	}
	var out []codeStep
	for l := range strings.SplitSeq(strings.TrimSpace(w.Body.String()), "\n") {
		var st codeStep
		json.Unmarshal([]byte(l), &st)
		out = append(out, st)
	}
	return out
}

func TestWakeToCode(t *testing.T) {
	a, b, id := twoPCs(t)
	withCommands(t, b, config.Command{ID: "t3", Label: "T3 Code", Run: "t3code.exe"})
	a.reg.RefreshNow(context.Background())
	// online: no wake, its command starts there
	l := codeLines(t, a, id, "t3 code")
	if len(l) != 2 || l[0].Step != "launch" || l[0].Command != "T3 Code" || !l[1].OK || !l[1].Launched {
		t.Errorf("remote: %+v", l)
	}
	if got := b.exec.got(); len(got) != 1 || !strings.HasPrefix(got[0], "run:t3code.exe") {
		t.Errorf("b ran %v", got)
	}
	// no such command: just the screen
	if l := codeLines(t, a, id, "Figma"); len(l) != 2 || l[0].Step != "screen" || !l[1].OK || l[1].Launched {
		t.Errorf("no command: %+v", l)
	}
	// this PC: its own command
	withCommands(t, a, config.Command{ID: "ed", Label: "Editor", Run: "ed.exe"})
	if l := codeLines(t, a, "self1", "editor"); len(l) != 2 || !l[1].Launched {
		t.Errorf("self: %+v", l)
	}
	// not a PC with Orbit
	if w := a.req("POST", "/api/devices/m:2/code", local, "session", `{"app":"x"}`); w.Code != 400 {
		t.Errorf("printer: %d %s", w.Code, w.Body)
	}
	if w := a.req("POST", "/api/devices/"+id+"/code", tsPeer, testKey, `{"app":"x"}`); w.Code != 403 {
		t.Errorf("by a device: %d", w.Code)
	}
}

func TestWakeToCodeWaits(t *testing.T) {
	codeWait, codePoll = 300*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { codeWait, codePoll = codeWaitMax, 3*time.Second })
	e := newEnv(t, nil)
	e.srv.ShowCard(platform.IslandCard{ID: "x"}, nil) // cards work
	dev := model.Device{ID: "pc9", Name: "Tower", Agent: true, Wake: &model.WakeInfo{MAC: "AA:BB:CC:DD:EE:09"}}
	var steps []codeStep
	_, err := e.srv.wakeToCode(context.Background(), dev, "Code", func(st codeStep) { steps = append(steps, st) })
	if err == nil || !strings.Contains(err.Error(), "didn't come online") {
		t.Errorf("err %v", err)
	}
	if len(steps) < 2 || steps[0].Step != "wake" || steps[1].Step != "wait" {
		t.Errorf("steps %+v", steps)
	}
	if len(e.woken) != 2 || e.woken[0] != "AA:BB:CC:DD:EE:09@" {
		t.Errorf("magic packets %v", e.woken)
	}
	_, err = e.srv.wakeToCode(context.Background(), model.Device{ID: "pc8", Name: "NoMac", Agent: true}, "Code", func(codeStep) {})
	if err == nil || !strings.Contains(err.Error(), "no wake-on-LAN address") {
		t.Errorf("no mac: %v", err)
	}
}

func TestDownloadScan(t *testing.T) {
	var d dlScan
	t0 := time.Unix(1000, 0)
	if got := d.step([]string{"old.zip", "big.iso.crdownload", "quick.pdf.part", "Unconfirmed 1.crdownload"}, t0); len(got) != 0 {
		t.Errorf("first scan: %v", got)
	}
	// quick.pdf finished after 10 s: too short
	if got := d.step([]string{"old.zip", "big.iso.crdownload", "quick.pdf", "Unconfirmed 1.crdownload"}, t0.Add(10*time.Second)); len(got) != 0 {
		t.Errorf("short download: %v", got)
	}
	// big.iso after 40 s; the Unconfirmed one became a new name
	got := d.step([]string{"old.zip", "big.iso", "quick.pdf", "movie.mkv"}, t0.Add(40*time.Second))
	if !slices.Equal(got, []string{"big.iso", "movie.mkv"}) {
		t.Errorf("finished: %v", got)
	}
	// a cancelled download (temp gone, nothing new) says nothing
	d.step([]string{"old.zip", "x.tmp"}, t0.Add(50*time.Second))
	if got := d.step([]string{"old.zip"}, t0.Add(100*time.Second)); len(got) != 0 {
		t.Errorf("cancelled: %v", got)
	}
}

func TestProcsAndWatch(t *testing.T) {
	oldL, oldP := listProcsFn, procPoll
	var mu sync.Mutex
	procs := []procInfo{{1, 0, "init"}, {10, 1, "chrome.exe"}, {11, 10, "chrome.exe"}, {20, 1, "cmd.exe"}, {21, 20, "ffmpeg.exe"}}
	listProcsFn = func() ([]procInfo, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(procs), nil }
	procPoll = 20 * time.Millisecond
	t.Cleanup(func() { listProcsFn, procPoll = oldL, oldP })
	e := newEnv(t, nil)
	w := e.req("GET", "/api/procs", local, "session", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `{"name":"chrome.exe","count":1}`) || !strings.Contains(w.Body.String(), `"ffmpeg.exe"`) || strings.Contains(w.Body.String(), "pid") {
		t.Errorf("procs: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/procs", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("procs for a device: %d", w.Code)
	}
	if w := e.req("POST", "/api/procs/watch", local, "session", `{"name":"nope"}`); w.Code != 404 {
		t.Errorf("not running: %d", w.Code)
	}
	if w := e.req("POST", "/api/procs/watch", local, "session", `{"name":"ffmpeg.exe"}`); w.Code != 200 {
		t.Fatalf("watch: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/procs/watch", local, "session", ""); !strings.Contains(w.Body.String(), "ffmpeg.exe") {
		t.Errorf("watches: %s", w.Body)
	}
	mu.Lock()
	procs = procs[:4]
	mu.Unlock()
	start := time.Now()
	for len(e.srv.Cards()) == 0 && time.Since(start) < 3*time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	if c := e.srv.Cards(); len(c) != 1 || c[0].Kind != "job" || c[0].Title != "Finished: ffmpeg.exe" {
		t.Errorf("cards %+v", c)
	}
	if w := e.req("GET", "/api/procs/watch", local, "session", ""); strings.Contains(w.Body.String(), "ffmpeg") {
		t.Errorf("watch left: %s", w.Body)
	}
}

func TestTopLevelAndPS(t *testing.T) {
	ps := parsePS([]byte("  1     0 /sbin/launchd\n 50     1 /Applications/Code.app/Contents/MacOS/Electron\n 51    50 /Applications/Code.app/Contents/MacOS/Electron\n 60     1 node\nbad line\n"))
	if len(ps) != 4 || ps[1].Name != "Electron" || ps[3].PPID != 1 {
		t.Fatalf("ps %+v", ps)
	}
	top := topLevel(ps, 60)
	if len(top["Electron"]) != 1 || top["node"] != nil || len(top["launchd"]) != 1 {
		t.Errorf("top %v", top)
	}
	for d, want := range map[time.Duration]string{12 * time.Second: "12 s", 192 * time.Second: "3 min 12 s", 3 * time.Minute: "3 min", 65 * time.Minute: "1 h 5 min"} {
		if got := humanDur(d); got != want {
			t.Errorf("humanDur(%s) = %q", d, got)
		}
	}
}

func TestJobDoneAndNotify(t *testing.T) {
	e := newEnv(t, nil)
	e.srv.JobDone("npm test", 1, 75*time.Second)
	c := e.srv.Cards()
	if len(c) != 1 || c[0].Title != "Failed: npm test (exit 1)" || c[0].Text != "after 1 min 15 s on Desk" || c[0].Accent != "bad" {
		t.Errorf("card %+v", c)
	}
	if n := e.srv.NotifyPhones("", "hi"); n != 0 {
		t.Errorf("no phones yet, told %d", n)
	}
}

func TestDevFlowSettings(t *testing.T) {
	e := newEnv(t, nil)
	if w := e.req("GET", "/api/devflow", local, "session", ""); w.Body.String() != `{"watchDownloads":false}`+"\n" {
		t.Errorf("defaults %q", w.Body)
	}
	if w := e.req("PUT", "/api/devflow", tsPeer, testKey, `{"watchDownloads":true}`); w.Code != 403 {
		t.Errorf("PUT devflow by a device: %d", w.Code)
	}
	old := downloadsDir
	downloadsDir = t.TempDir
	t.Cleanup(func() { downloadsDir = old; e.srv.watchDownloads(false) })
	w := e.req("PUT", "/api/devflow", local, "session", `{"watchDownloads":true}`)
	if w.Code != 200 || !e.cfg.Get().WatchDownloads {
		t.Errorf("put: %d %s", w.Code, w.Body)
	}
	if v, _ := downloadWatchOf.Load(e.srv); v == nil || v.(*downloadWatch).stop == nil {
		t.Errorf("downloads watch didn't start")
	}
}

func TestNewPermsAsk(t *testing.T) {
	for _, kind := range []string{"pc", "phone"} {
		m := auth.DefaultPerms(kind)
		if m[auth.PermCommands] != auth.Ask {
			t.Errorf("%s: %v", kind, m)
		}
		full := auth.TrustPerms(auth.TrustFull, kind)
		full[auth.PermCommands] = auth.Allow // "Always allow" keeps the level
		if lv := auth.TrustOf(full, kind); lv != auth.TrustFull {
			t.Errorf("%s: %s", kind, lv)
		}
	}
}

func TestCommandStop(t *testing.T) {
	needShell(t)
	e := newEnv(t, nil)
	withCommands(t, e, config.Command{ID: "long", Run: "sh", Args: []string{"-c", "echo started; sleep 30"}, Output: true})
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/devices/self1/commands/long/run", nil)
	r.RemoteAddr = local
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.session()})
	pr, pw := io.Pipe()
	w := &pipeRecorder{ResponseRecorder: httptest.NewRecorder(), pw: pw}
	go func() { e.srv.Handler().ServeHTTP(w, r); pw.Close() }()
	br := bufio.NewReader(pr)
	if l, _ := br.ReadString('\n'); l != "started\n" {
		t.Fatalf("first line %q", l)
	}
	job := w.job
	if !validJobID(job) {
		t.Fatalf("job header %q", job)
	}
	if w := e.req("POST", "/api/commands/jobs/"+job+"/stop", tsPeer, testKey, ""); w.Code != 404 {
		t.Errorf("another device stopped it: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/self1/commands/jobs/"+job+"/stop", local, "session", ""); w.Code != 200 {
		t.Errorf("stop: %d %s", w.Code, w.Body)
	}
	rest, _ := io.ReadAll(br)
	if m := lastLine(string(rest)); m["stopped"] != true {
		t.Errorf("after stop: %q", rest)
	}
}

// A command's output stream ends when its viewer is unpaired or loses "commands" (as if it went away: a command set
// to stop on close stops), not when the command exits (perimeter-auth 2).
func TestCommandStreamCutOnUnpair(t *testing.T) {
	needShell(t)
	for _, change := range []struct {
		name string
		do   func(c *config.Config)
	}{
		{"commands denied", func(c *config.Config) {
			for i := range c.Devices {
				if c.Devices[i].ID == "peer1" {
					c.Devices[i].Perms[auth.PermCommands] = auth.Deny
				}
			}
		}},
		{"unpaired", func(c *config.Config) {
			c.Devices = slices.DeleteFunc(c.Devices, func(d config.Device) bool { return d.ID == "peer1" })
		}},
	} {
		e := newEnv(t, nil)
		withCommands(t, e, config.Command{ID: "tail", Run: "sh", Args: []string{"-c", "echo started; sleep 30"}, Output: true, KillOnClose: true})
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/commands/tail/run?stream=1", nil)
		r.RemoteAddr = tsPeer
		r.Header.Set("Authorization", "Bearer "+testKey)
		pr, pw := io.Pipe()
		w := &pipeRecorder{ResponseRecorder: httptest.NewRecorder(), pw: pw}
		done := make(chan struct{})
		go func() { e.srv.Handler().ServeHTTP(w, r); pw.Close(); close(done) }()
		br := bufio.NewReader(pr)
		if l, _ := br.ReadString('\n'); l != "started\n" {
			t.Fatalf("%s: first line %q", change.name, l)
		}
		go io.Copy(io.Discard, br)
		e.cfg.Update(func(c *config.Config) error { change.do(c); return nil })
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the stream stayed open", change.name)
		}
		for start := time.Now(); e.srv.cmdJobs().count() > 0 && time.Since(start) < 10*time.Second; {
			time.Sleep(20 * time.Millisecond)
		}
		if n := e.srv.cmdJobs().count(); n != 0 {
			t.Fatalf("%s: %d jobs still running", change.name, n)
		}
	}
}
