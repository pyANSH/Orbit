// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/logx"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/voice"
)

// Heavy work between two real Orbit processes (PROTOCOL 61), each with its own data folder, network (a network namespace
// with one cable between the two) and speech models: real discovery, pairing, TLS, consent and reading. Only the
// laptop's microphone, shortcut and typing are the test's. Skipped unless ORBIT_WORK_REAL names a folder with the
// voice folder's content (runtime for Linux, light model, voice detector, the natural voice that speaks the test's
// sentences, and a larger speech model for the helper). Needs unshare and ip.
//
//	ORBIT_WORK_REAL=<voice folder> go test ./internal/server -run TestWorkTwoProcesses -v

const workRealModel = "whisper-distil"

// workFakeClaude stands for Claude Code, which needs the internet: it streams an answer that says which PC it ran on and
// repeats the end of the question, and takes its time when asked something slow.
const workFakeClaude = `#!/bin/bash
echo '{"type":"system","subtype":"init","session_id":"67781986-32f5-4720-bd7d-58e8f015b0f7"}'
while IFS= read -r l; do
  case "$l" in *'"type":"user"'*) ;; *) continue;; esac
  q=$(sed -E 's/.*My next message://; s/[^a-zA-Z ]//g; s/ (role|content|user|type|text|message)//g' <<<"$l" | tail -c 40)
  a="Answered on $(basename "$HOME"): $q"
  echo '{"type":"stream_event","event":{"type":"message_start"}}'
  echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Answered on "}}}'
  case "$l" in *slow*) [ "$(basename "$HOME")" = help ] && sleep 30;; esac
  echo '{"type":"result","subtype":"success","is_error":false,"duration_ms":10,"result":"'"$a"'"}'
done
`

func TestWorkTwoProcesses(t *testing.T) {
	models := os.Getenv("ORBIT_WORK_REAL")
	if models == "" {
		t.Skip("ORBIT_WORK_REAL isn't set")
	}
	exe, _ := os.Executable()
	dir := t.TempDir()
	for _, who := range []string{"help", "lap"} {
		v := filepath.Join(dir, who, "data", "orbit", "voice")
		os.MkdirAll(v, 0o700)
		es, _ := os.ReadDir(models)
		for _, e := range es {
			if who == "lap" && strings.HasPrefix(e.Name(), "whisper") {
				continue // the laptop has the light model only
			}
			if err := os.Symlink(filepath.Join(models, e.Name()), filepath.Join(v, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	os.WriteFile(filepath.Join(dir, "claude"), []byte(workFakeClaude), 0o700)
	script := `set -e
ip link set lo up
role() { env -u ORBIT_WORK_REAL HOME="$D/$1" XDG_DATA_HOME="$D/$1/data" XDG_CONFIG_HOME="$D/$1/config" XDG_STATE_HOME="$D/$1/state" \
  ORBIT_WORK_ROLE=$1 ORBIT_WORK_DIR="$D" "$EXE" -test.run '^TestWorkProcess$' -test.v; }
export -f role
unshare -n bash -c 'echo $$ > "$D/ns"; while [ ! -e "$D/up" ]; do sleep 0.05; done; ip link set lo up; ip addr add 192.168.77.2/24 dev orb1; ip link set orb1 up
  ip route add default via 192.168.77.1; ping -c1 -W5 192.168.77.1 >/dev/null
  while [ ! -e "$D/stop" ]; do role help > "$D/help.log" 2>&1 || true; cat "$D/help.log" >> "$D/help.all"; : > "$D/help.log"; sleep 0.2; done' &
while [ ! -s "$D/ns" ]; do sleep 0.05; done
ip link add orb0 type veth peer name orb1 netns $(cat "$D/ns")
ip addr add 192.168.77.1/24 dev orb0; ip link set orb0 up; touch "$D/up"; ip route add default via 192.168.77.2
for i in $(seq 50); do ping -c1 -W1 192.168.77.2 >/dev/null 2>&1 && break; sleep 0.1; done
r=0; role lap || r=$?
touch "$D/stop"; wait; exit $r`
	c := exec.Command("unshare", "-rUn", "bash", "-c", script)
	c.Env = append(os.Environ(), "D="+dir, "EXE="+exe, "ORBIT_TEST_SECRET_KEY="+strings.Repeat("k", 32))
	out, err := c.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		h, _ := os.ReadFile(filepath.Join(dir, "help.all"))
		h2, _ := os.ReadFile(filepath.Join(dir, "help.log"))
		t.Fatalf("%v\nthe helper:\n%s\n%s", err, h, h2)
	}
}

// workProc is one of the two processes: a whole server on its own config file.
type workProc struct {
	*testing.T
	dir string
	cfg *config.Store
	reg *registry.Registry
	srv *Server
}

func startWorkProc(t *testing.T, role string) *workProc {
	p := &workProc{T: t, dir: os.Getenv("ORBIT_WORK_DIR")}
	logs := logx.Init(platform.DataDir(), true)
	t.Cleanup(func() { logs.Close() })
	var err error
	if p.cfg, _, _, err = func() (*config.Store, bool, string, error) {
		s, created, err := config.Load(config.DefaultPath())
		return s, created, "", err
	}(); err != nil {
		t.Fatal(err)
	}
	nets := platform.LANNets()
	if len(nets) == 0 || nets[0].Name == "" {
		t.Fatalf("no home network: %+v", nets)
	}
	p.cfg.Update(func(c *config.Config) error {
		c.Name, c.LANAuto = role, false
		c.LAN = config.LAN{Enabled: true, Port: 17801, Networks: []string{nets[0].Name}}
		return nil
	})
	p.reg = registry.New(registry.Options{Config: p.cfg, Version: "5.2.0", Port: 17800})
	claudeFind = func() (string, error) { return filepath.Join(p.dir, "claude"), nil }
	p.srv = New(Options{Config: p.cfg, Registry: p.reg, Version: "5.2.0", Port: 17800})
	if err := p.srv.Start(":17800"); err != nil {
		t.Fatal(err)
	}
	p.reg.Start()
	return p
}

// call is a request from this computer's own dashboard.
func (p *workProc) call(method, path, body string) (int, string) {
	_, tok, _ := strings.Cut(p.srv.LaunchURL(), "#launch=")
	r := httptest.NewRequest("POST", "http://127.0.0.1:17800/api/app/session", strings.NewReader(`{"launch":"`+tok+`"}`))
	r.RemoteAddr = local
	w := httptest.NewRecorder()
	p.srv.Handler().ServeHTTP(w, r)
	r = httptest.NewRequest(method, "http://127.0.0.1:17800"+path, strings.NewReader(body))
	r.RemoteAddr = local
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	w = httptest.NewRecorder()
	p.srv.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (p *workProc) has(name string) bool {
	_, err := os.Stat(filepath.Join(p.dir, name))
	return err == nil
}
func (p *workProc) put(name, text string) {
	f := filepath.Join(p.dir, name)
	os.WriteFile(f+".new", []byte(text), 0o600)
	os.Rename(f+".new", f)
}

func (p *workProc) wait(what string, limit time.Duration, f func() bool) {
	p.Helper()
	for t0 := time.Now(); !f(); time.Sleep(20 * time.Millisecond) {
		if time.Since(t0) > limit {
			p.Fatalf("waited %s for %s", limit, what)
		}
	}
}

// TestWorkProcess is one process of TestWorkTwoProcesses.
func TestWorkProcess(t *testing.T) {
	switch os.Getenv("ORBIT_WORK_ROLE") {
	case "help":
		workHelperProc(startWorkProc(t, "Desk"))
	case "lap":
		workLaptopProc(startWorkProc(t, "Laptop"))
	default:
		t.Skip("run by TestWorkTwoProcesses")
	}
}

// workHelperProc serves until it's killed: it hands out a pairing code and does what the files say.
func workHelperProc(p *workProc) {
	auth.Consent = func(string, string, string) (bool, bool) { return false, false }
	if len(p.cfg.Get().Devices) == 0 {
		code, b := p.call("POST", "/api/pair/code", "")
		var c struct{ LanCode string }
		if code != 200 || json.Unmarshal([]byte(b), &c) != nil {
			p.Fatal(code, b)
		}
		p.put("code", c.LanCode)
	}
	p.put("pid", fmt.Sprint(os.Getpid()))
	for ; !p.has("stop"); time.Sleep(20 * time.Millisecond) {
		for _, d := range p.cfg.Get().Devices {
			if p.has("allow") {
				os.Remove(filepath.Join(p.dir, "allow"))
				p.srv.setPerm(d.ID, auth.PermWork, auth.Allow)
			}
			if p.has("jobs") { // commands for the other PC's agents
				p.cfg.Update(func(c *config.Config) error {
					c.RunCommands = config.RunCommands{On: true, Warned: true, List: []config.SavedCommand{
						{ID: "ctests00", Name: "Tests", Text: "basename \"$HOME\"; echo built", Shell: config.ShellSh, Dir: p.dir, Agents: true},
						{ID: "cslow000", Name: "Slow", Text: "echo x >> slowran; echo begin; sleep 20", Shell: config.ShellSh, Dir: p.dir, Agents: true},
						{ID: "cphones0", Name: "Phones only", Text: "echo no", Shell: config.ShellSh, Dir: p.dir, Phones: true},
					}}
					return nil
				})
				p.srv.setPerm(d.ID, auth.PermJobs, auth.Allow)
				os.Remove(filepath.Join(p.dir, "jobs"))
			}
			if p.has("unpair") {
				p.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
				os.Remove(filepath.Join(p.dir, "unpair"))
			}
		}
		st := p.srv.work()
		st.mu.Lock()
		n := len(st.jobs)
		st.mu.Unlock()
		if n > 0 != p.has("busy") {
			if n > 0 {
				p.put("busy", "1")
			} else {
				os.Remove(filepath.Join(p.dir, "busy"))
			}
		}
	}
}

func workLaptopProc(p *workProc) {
	var mu sync.Mutex
	var typed []string
	var mic func([]byte)
	audioCapture = func(_ string, on func([]byte)) (audio.Stream, error) {
		mu.Lock()
		mic = on
		mu.Unlock()
		return &fakeMic{done: make(chan struct{})}, nil
	}
	dictTyper = func(s string) error { mu.Lock(); typed = append(typed, s); mu.Unlock(); return nil }
	dictMods = func() bool { return false }
	dictWatch = func(map[string]string, func(string, platform.DictEvent)) (func(), map[string]error) {
		return func() {}, nil
	}
	p.cfg.Update(func(c *config.Config) error {
		c.Voice = config.Voice{Mic: "mic1", MicName: "Mic", Dictation: config.VoiceDictation{On: true, Hold: "ctrl+win"}}
		return nil
	})
	v := p.srv.voice()

	tts, err := voice.LoadTTS(voice.PathsIn(voiceDir()))
	if err != nil {
		p.Fatal(err)
	}
	say := func(text string) []byte {
		x, err := tts.Generate(text, 1, 1)
		if err != nil {
			p.Fatal(err)
		}
		out := make([]float32, 0, len(x)/2)
		for i := 0; ; i++ { // to 16 kHz: the average of the samples each one covers
			a, b := i*tts.SampleRate()/voice.Rate, (i+1)*tts.SampleRate()/voice.Rate
			if b > len(x) {
				break
			}
			var s float32
			for _, y := range x[a:b] {
				s += y
			}
			out = append(out, s/float32(b-a))
		}
		return workPCM(out)
	}
	// dictate holds the shortcut, says pcm at the pace someone speaks, and returns what was typed and how long after
	dictate := func(pcm []byte, during func()) (string, time.Duration) {
		mu.Lock()
		typed, mic = nil, nil
		mu.Unlock()
		v.dictKey(dictHold, platform.DictDown)
		p.wait("the microphone", 10*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return mic != nil })
		quiet := make([]byte, 9600)
		all := append(append(append([]byte(nil), quiet...), pcm...), quiet...)
		for i := 0; i < len(all); i += 320 {
			mic(append([]byte(nil), all[i:min(i+320, len(all))]...))
			time.Sleep(5 * time.Millisecond) // twice as fast as spoken
		}
		v.dictKey(dictHold, platform.DictUp)
		t0 := time.Now()
		if during != nil {
			go during()
		}
		text := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(typed, "") }
		p.wait("the words", 40*time.Second, func() bool { return text() != "" })
		return text(), time.Since(t0)
	}
	last := func() workLast {
		a := p.srv.workAsks()
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.last[config.WorkDictation]
	}
	sentence := "Please move the marketing budget review to Thursday, and tell Margaret about the elephant."
	pcm := say(sentence)
	check := func(what, got string) {
		p.Helper()
		l := strings.ToLower(got)
		for _, w := range []string{"budget", "thursday", "elephant"} {
			if !strings.Contains(l, w) {
				p.Errorf("%s: %q lost %q", what, got, w)
			}
		}
	}

	// not paired: here
	got, took := dictate(pcm, nil)
	check("here", got)
	p.Logf("on the laptop, light model: %q, %s after the key", got, took.Round(time.Millisecond))

	// paired by the code over the network
	p.wait("the helper's code", 20*time.Second, func() bool { return p.has("code") })
	code, _ := os.ReadFile(filepath.Join(p.dir, "code"))
	if c, b := p.call("POST", "/api/pair/agent", `{"code":"`+string(code)+`"}`); c != 200 {
		p.Fatalf("pair: %d %s", c, b)
	}
	id := p.cfg.Get().Devices[0].ID
	p.reg.RefreshNow(context.Background())
	p.wait("the helper online", 20*time.Second, func() bool { d, ok := p.reg.Device(id); return ok && d.Online && d.Host != "" })
	choose := func() (int, string) { return p.call("PUT", "/api/work/local", `{"where":{"dictation":"`+id+`"}}`) }
	if c, b := choose(); c != 400 {
		p.Fatalf("chosen without the permission there: %d %s", c, b)
	}
	p.put("allow", "1")
	p.wait("the permission", 5*time.Second, func() bool { return !p.has("allow") })
	p.wait("the choice", 5*time.Second, func() bool { c, _ := choose(); return c == 200 })

	remote := func(what string) {
		p.Helper()
		got, took := dictate(pcm, nil)
		check(what, got)
		if l := last(); l.Device != id {
			p.Fatalf("%s ran here: %+v", what, l)
		}
		p.Logf("%s: %q, %s after the key", what, got, took.Round(time.Millisecond))
	}
	remote("on the helper, " + workRealModel)
	remote("again, its model loaded")
	if c, b := p.call("PUT", "/api/work/local", `{"where":{"dictation":"auto"}}`); c != 200 {
		p.Fatal(c, b)
	}
	p.wait("Automatic to know the helper", 20*time.Second, func() bool { return len(p.srv.workCan(config.WorkDictation)) == 1 })
	remote("Automatic")
	if c, b := choose(); c != 200 {
		p.Fatal(c, b)
	}
	p.wait("the helper's job to end", 5*time.Second, func() bool { return !p.has("busy") })

	// nothing of it is kept there
	filepath.WalkDir(filepath.Join(p.dir, "help"), func(f string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		b, _ := os.ReadFile(f)
		if l := strings.ToLower(string(b)); strings.Contains(l, "elephant") || strings.Contains(l, "margaret") {
			p.Errorf("the words are on the helper, in %s", f)
		}
		if strings.HasSuffix(f, ".wav") || strings.HasSuffix(f, ".pcm") {
			p.Errorf("sound on the helper: %s", f)
		}
		return nil
	})
	if b, _ := os.ReadFile(filepath.Join(p.dir, "help.log")); strings.Contains(strings.ToLower(string(b)), "elephant") {
		p.Error("the words are in the helper's log")
	}

	mid := func(f func()) func() { // f while the helper reads
		return func() {
			for t0 := time.Now(); !p.has("busy") && time.Since(t0) < 10*time.Second; {
				time.Sleep(5 * time.Millisecond)
			}
			f()
		}
	}
	lost := func(what string, during func()) {
		p.Helper()
		got, took := dictate(pcm, during)
		check(what, got)
		if l := last(); l.Device != "" || l.Why == "" {
			p.Errorf("%s: last ran %+v", what, l)
		} else {
			p.Logf("%s: %q, %s after the key (%s)", what, got, took.Round(time.Millisecond), l.Why)
		}
	}
	again := func() {
		p.wait("the helper again", 60*time.Second, func() bool {
			p.reg.RefreshNow(context.Background())
			return p.srv.workLookAt(context.Background(), id).err == ""
		})
		a := p.srv.workAsks()
		a.mu.Lock()
		a.peers[id].down = time.Time{}
		a.mu.Unlock()
	}
	link := func(s string) func() {
		return func() {
			if b, err := exec.Command("ip", "link", "set", "orb0", s).CombinedOutput(); err != nil {
				p.Errorf("%v %s", err, b)
			}
		}
	}
	lost("the network dropped while it read", mid(link("down")))
	link("up")()
	exec.Command("ip", "route", "add", "default", "via", "192.168.77.2").Run()
	exec.Command("ping", "-c1", "-W3", "192.168.77.2").Run()
	again()
	remote("the network is back")
	lost("the helper killed while it read", mid(func() {
		var pid int
		b, _ := os.ReadFile(filepath.Join(p.dir, "pid"))
		fmt.Sscan(string(b), &pid)
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			p.Error(err)
		}
	}))
	os.Remove(filepath.Join(p.dir, "busy"))
	again()
	remote("the helper started again")

	// a meeting: read there, then the network goes and the rest is read here; the recording never leaves the laptop
	meetSupported, meetHasOutput = func() bool { return true }, func() bool { return true }
	meetLoopback = func(func([]byte)) (audio.Stream, error) { return &fakeMic{done: make(chan struct{})}, nil }
	p.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled, c.Voice.Meeting.Record, c.Voice.Meeting.AskOff, c.Voice.Work.Meetings = true, true, true, id
		return nil
	})
	if err := v.meetStart(); err != nil {
		p.Fatal(err)
	}
	r := v.meetNow()
	stretch := func(i int) {
		x := voiceSamples(nil, pcm)
		from := r.rec.from + i*20*voice.Rate
		r.rec.recAudio(true, from, x)
		r.queue(voice.Stretch{Who: voice.Me, From: from, To: from + len(x), Samples: x})
	}
	lines := func() []voice.Line { r.mu.Lock(); defer r.mu.Unlock(); return r.t.Lines() }
	where := func() string {
		a := p.srv.workAsks()
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.last[config.WorkMeetings].Device
	}
	stretch(1)
	p.wait("the meeting's line from the helper", 30*time.Second, func() bool { return len(lines()) == 1 })
	if where() != id {
		p.Error("the meeting was read here")
	}
	stretch(2)
	mid(link("down"))()
	p.wait("the meeting's line from here", 30*time.Second, func() bool { return len(lines()) == 2 })
	if where() != "" {
		p.Error("the meeting's second line wasn't read here")
	}
	for i, l := range lines() {
		check(fmt.Sprintf("the meeting's line %d", i+1), l.Text)
		p.Logf("the meeting's line %d: %q", i+1, l.Text)
	}
	v.meetStop("")
	v.meet.notes.Wait()
	link("up")()
	exec.Command("ip", "route", "add", "default", "via", "192.168.77.2").Run()
	exec.Command("ping", "-c1", "-W3", "192.168.77.2").Run()
	again()
	p.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil })

	// questions for Claude: answered there, then the helper is killed in the middle of one and it's answered here
	p.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled, c.Voice.Claude.Enabled, c.Voice.Work.Prompts = true, true, id
		return nil
	})
	time.Sleep(time.Second) // turning it on starts a new conversation
	ask := func(q string, during func()) string {
		v.claudeAsk(q)
		if during != nil {
			during()
		}
		a := ""
		p.wait("an answer to "+q, 40*time.Second, func() bool {
			c := &v.claude
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.chat == nil || len(c.chat.turns) == 0 {
				return false
			}
			t := c.chat.turns[len(c.chat.turns)-1]
			a = t.A + t.Error
			return t.Q == q && (t.State == turnDone || t.State == turnError)
		})
		p.Logf("%s: %q", q, a)
		return a
	}
	if a := ask("where is the giraffe", nil); !strings.Contains(a, "Answered on help") {
		p.Errorf("the question ran here: %q", a)
	}
	p.wait("the helper's job to end", 5*time.Second, func() bool { return !p.has("busy") })
	filepath.WalkDir(filepath.Join(p.dir, "help"), func(f string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(f); strings.Contains(string(b), "giraffe") || strings.Contains(f, workJobDirs) {
				p.Errorf("the question is on the helper, in %s", f)
			}
		}
		return nil
	})
	if a := ask("a slow one", mid(func() {
		var pid int
		b, _ := os.ReadFile(filepath.Join(p.dir, "pid"))
		fmt.Sscan(string(b), &pid)
		syscall.Kill(pid, syscall.SIGKILL)
	})); !strings.Contains(a, "Answered on lap") {
		p.Errorf("after the helper was killed: %q", a)
	}
	os.Remove(filepath.Join(p.dir, "busy"))
	again()
	if left, _ := filepath.Glob(filepath.Join(p.dir, "help", "data", "orbit", "claude", workJobDirs+"*")); len(left) > 0 {
		p.Errorf("left on the helper after it was killed and started again: %v", left)
	}
	p.cfg.Update(func(c *config.Config) error { c.Voice.Enabled, c.Voice.Work.Prompts = false, ""; return nil })

	// an agent's jobs (PROTOCOL 64): refused until allowed there, only the marked commands, and one whose PC is killed
	// is said to be lost and never started again
	jobTok := linkTokenPrefix + auth.NewToken()
	p.cfg.Update(func(c *config.Config) error {
		c.AgentLink = &config.AgentLink{Token: auth.HashToken(jobTok)}
		return nil
	})
	job := func(method, path, body string) (int, jobView, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1:17800"+path, strings.NewReader(body))
		r.RemoteAddr = local
		r.Header.Set("Authorization", "Bearer "+jobTok)
		w := httptest.NewRecorder()
		p.srv.Handler().ServeHTTP(w, r)
		var v jobView
		json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v, w.Body.String()
	}
	if c, _, b := job("POST", "/api/x/v1/jobs", `{"command":"Tests"}`); c == 200 {
		p.Errorf("a job without the permission: %s", b)
	} else {
		p.Logf("a job without the permission: %d %s", c, b)
	}
	p.put("jobs", "1")
	p.wait("the commands", 5*time.Second, func() bool { return !p.has("jobs") })
	if c, _, b := job("POST", "/api/x/v1/jobs", `{"command":"Phones only"}`); c == 200 {
		p.Errorf("a command that isn't for agents: %s", b)
	}
	_, jv, b := job("POST", "/api/x/v1/jobs", `{"command":"Tests"}`)
	if jv.ID == "" {
		p.Fatalf("the job: %s", b)
	}
	_, jv, b = job("GET", "/api/x/v1/jobs/run?wait=20&id="+jv.ID, "")
	if jv.State != "done" || !strings.Contains(jv.Output, "help\nbuilt") {
		p.Errorf("the job's end: %s", b)
	}
	p.Logf("the job: %s", b)
	_, jv, b = job("POST", "/api/x/v1/jobs", `{"command":"Slow"}`)
	p.wait("the slow job", 10*time.Second, func() bool { return p.has("slowran") })
	pidText, _ := os.ReadFile(filepath.Join(p.dir, "pid"))
	var pid int
	fmt.Sscan(string(pidText), &pid)
	syscall.Kill(pid, syscall.SIGKILL)
	_, lostJob, b2 := job("GET", "/api/x/v1/jobs/run?wait=20&id="+jv.ID, "")
	if lostJob.State != jobLost && lostJob.State != jobUnknown || lostJob.Why == "" {
		p.Errorf("a job whose PC was killed: %s then %s", b, b2)
	}
	p.Logf("a job whose PC was killed: %s", b2)
	again()
	_, lostJob, b2 = job("GET", "/api/x/v1/jobs/run?id="+jv.ID, "")
	if ran, _ := os.ReadFile(filepath.Join(p.dir, "slowran")); lostJob.State != jobUnknown || string(ran) != "x\n" {
		p.Errorf("after the helper started again: %s, started %q", b2, ran)
	}

	// addresses that aren't the helper's: nothing goes there
	for _, u := range []string{"http://1.1.1.1/x", "http://192.168.77.3:17801/x", "http://100.64.0.9:17800/x", "http://127.0.0.1:17800/x", "http://desk.lan/x"} {
		r, _ := http.NewRequest("POST", u, strings.NewReader("sound"))
		if _, err := (workTransport{p.srv, id}).RoundTrip(r); !errors.Is(err, errWorkAddr) {
			p.Errorf("%s: %v", u, err)
		}
	}

	// unpaired there: refused, and read here
	p.put("unpair", "1")
	p.wait("the helper to unpair", 5*time.Second, func() bool { return !p.has("unpair") })
	if _, err := p.srv.workRead(context.Background(), id, "", "", config.WorkDictation, make([]float32, voice.Rate)); err == nil {
		p.Error("an unpaired helper read")
	}
	lost("unpaired there", nil)
}
