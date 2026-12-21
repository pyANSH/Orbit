// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/runcmd"
)

// jobsRig is two paired PCs: agents on the laptop have the helper run its saved commands (the real thing, in sh).
type jobsRig struct {
	*workRig
	dir string // the helper's project folder
	tok string // the agents' token on the laptop
}

func newJobsRig(t *testing.T) *jobsRig {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh here")
	}
	j := &jobsRig{workRig: newWorkRig(t), dir: filepath.Join(t.TempDir(), "secret-place", "app")}
	if err := exec.Command("mkdir", "-p", j.dir).Run(); err != nil {
		t.Fatal(err)
	}
	var told sync.Mutex
	m := j.help.srv.runs()
	end := m.OnEnd
	m.OnEnd = func(r runcmd.Run) { told.Lock(); defer told.Unlock(); end(r) }
	oldPoll, oldLook := jobsPoll, jobsLook
	jobsPoll, jobsLook = 20*time.Millisecond, time.Second
	t.Cleanup(func() {
		jobsPoll, jobsLook = oldPoll, oldLook
		j.help.srv.runs().StopWhere(func(runcmd.Run) bool { return true })
		for i := 0; i < 100 && j.help.srv.runs().Running() > 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond) // the end of a run is told after it
		told.Lock()
		defer told.Unlock()
	})
	j.tok = linkTokenPrefix + auth.NewToken()
	j.lap.cfg.Update(func(c *config.Config) error {
		c.AgentLink = &config.AgentLink{Token: auth.HashToken(j.tok)}
		return nil
	})
	j.help.cfg.Update(func(c *config.Config) error {
		c.RunCommands = config.RunCommands{On: true, Warned: true, List: []config.SavedCommand{
			{ID: "ctests00", Name: "Tests", Text: "echo SECRET-ARG >/dev/null; echo started; pwd | wc -l; echo done", Shell: config.ShellSh, Dir: j.dir, Agents: true},
			{ID: "cslow000", Name: "Slow", Text: "echo begin; sleep 30; echo never", Shell: config.ShellSh, Dir: j.dir, Agents: true},
			{ID: "cphones0", Name: "Phones only", Text: "echo no", Shell: config.ShellSh, Dir: j.dir, Phones: true},
		}}
		return nil
	})
	return j
}

func (j *jobsRig) agent(method, path, body string) (int, string) {
	j.t.Helper()
	r := j.lap.xreq(method, path, j.tok, body)
	return r.Code, r.Body.String()
}

func (j *jobsRig) run(body string) jobView {
	j.t.Helper()
	code, b := j.agent("POST", "/api/x/v1/jobs", body)
	return j.view(code, b)
}

func (j *jobsRig) view(code int, b string) jobView {
	j.t.Helper()
	var v jobView
	if code != 200 || json.Unmarshal([]byte(b), &v) != nil {
		j.t.Fatalf("%d %s", code, b)
	}
	return v
}

func (j *jobsRig) refused(body, want string) {
	j.t.Helper()
	if code, b := j.agent("POST", "/api/x/v1/jobs", body); code != 409 || !strings.Contains(b, want) {
		j.t.Fatalf("not refused with %q: %d %s", want, code, b)
	}
}

func TestJobsRun(t *testing.T) {
	j := newJobsRig(t)
	// off for a paired PC, also one that may use this computer for heavy work
	j.help.setPerm("pcB", auth.PermWork, auth.Allow)
	j.refused(`{"command":"Tests"}`, "isn't allowed running its agents' jobs here")
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)

	_, b := j.agent("GET", "/api/x/v1/jobs", "")
	for _, secret := range []string{"SECRET-ARG", "secret-place", "Phones only"} {
		if strings.Contains(b, secret) {
			t.Errorf("the list tells %q: %s", secret, b)
		}
	}
	if !strings.Contains(b, `"project":"app"`) || !strings.Contains(b, `"ready":true`) {
		t.Fatalf("the list: %s", b)
	}
	v := j.run(`{"command":"tests","wait":10}`)
	if v.State != runcmd.Done || v.Device != "Desk" || v.Exit != 0 || !strings.Contains(v.Output, "started\n") || !strings.Contains(v.Output, "done") {
		t.Fatalf("the job: %+v", v)
	}
	// asked about again by its id
	if got := j.view(j.agent("GET", "/api/x/v1/jobs/run?id="+v.ID, "")); got.State != runcmd.Done || got.Output != v.Output {
		t.Errorf("again: %+v", got)
	}
	j.refused(`{"command":"Phones only"}`, "no command")
	j.refused(`{"command":"echo hi; rm -rf /"}`, "no command")
	j.refused(`{"command":"Tests","device":"Nowhere"}`, "no paired computer is called")
	for _, id := range []string{"", "x", "0123456789abcdef.pcZ", "../../../api/state.pcA", v.ID + "/stop"} {
		if code, b := j.agent("GET", "/api/x/v1/jobs/run?id="+id, ""); code != 404 {
			t.Errorf("job %q: %d %s", id, code, b)
		}
	}
	if l := j.logged(); strings.Contains(l, "SECRET-ARG") || strings.Contains(l, "secret-place") {
		t.Errorf("the log tells the command: %s", l)
	}
	// Commands off there: nothing
	j.help.cfg.Update(func(c *config.Config) error { c.RunCommands.On = false; return nil })
	j.refused(`{"command":"Tests"}`, "Commands are off there")
}

// The output comes while it runs, and Stop ends it; so do the permission taken back, the switch and unpairing.
func TestJobsStop(t *testing.T) {
	j := newJobsRig(t)
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	start := func() jobView {
		t.Helper()
		v := j.run(`{"command":"cslow000","wait":0}`)
		dictWait(t, "the first line", func() bool {
			v = j.view(j.agent("GET", "/api/x/v1/jobs/run?id="+v.ID, ""))
			return strings.Contains(v.Output, "begin")
		})
		if v.State != runcmd.Running {
			t.Fatalf("running: %+v", v)
		}
		return v
	}
	idle := func(what string) {
		t.Helper()
		dictWait(t, what, func() bool { return j.help.srv.runs().Running() == 0 })
	}
	v := start()
	j.refused(`{"command":"Slow"}`, "still running")
	if got := j.view(j.agent("POST", "/api/x/v1/jobs/stop?id="+v.ID, "")); got.State != runcmd.Stopped {
		t.Fatalf("stopped: %+v", got)
	}
	idle("the end")
	// a change of something else leaves it alone
	start()
	j.help.cfg.Update(func(c *config.Config) error { c.Name = "Desk 2"; return nil })
	time.Sleep(50 * time.Millisecond)
	if j.help.srv.runs().Running() != 1 {
		t.Fatal("a change of the name ended the job")
	}
	j.help.setPerm("pcB", auth.PermJobs, auth.Deny)
	idle("the permission taken back")
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	start()
	j.help.cfg.Update(func(c *config.Config) error {
		c.RunCommands.List = append([]config.SavedCommand(nil), c.RunCommands.List...)
		c.RunCommands.List[1].Agents = false
		return nil
	})
	idle("no longer for agents")
	j.help.cfg.Update(func(c *config.Config) error {
		c.RunCommands.List = append([]config.SavedCommand(nil), c.RunCommands.List...)
		c.RunCommands.List[1].Agents = true
		return nil
	})
	start()
	j.help.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
	idle("unpaired")
}

// The connection goes: the agent is told, the job isn't started again, and it can be asked about once it's back.
func TestJobsLost(t *testing.T) {
	j := newJobsRig(t)
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	v := j.run(`{"command":"Slow","wait":0}`)
	j.cut.Store(true)
	got := j.view(j.agent("GET", "/api/x/v1/jobs/run?id="+v.ID, ""))
	if got.State != jobLost || got.ID != v.ID || got.Why == "" || strings.Contains(got.Why, "192.168") {
		t.Fatalf("lost: %+v", got)
	}
	j.cut.Store(false)
	dictWait(t, "the way back", func() bool {
		return j.view(j.agent("GET", "/api/x/v1/jobs/run?id="+v.ID, "")).State == runcmd.Running
	})
	if n := len(j.help.srv.runs().Runs("cslow000")); n != 1 {
		t.Fatalf("%d runs", n)
	}
	// Orbit restarted there: nobody knows
	j.help.srv.runs().StopWhere(func(runcmd.Run) bool { return true })
	dictWait(t, "the end", func() bool { return j.help.srv.runs().Running() == 0 })
	runManagers.Delete(j.help.srv)
	if got := j.view(j.agent("GET", "/api/x/v1/jobs/run?id="+v.ID, "")); got.State != jobUnknown || !strings.Contains(got.Why, "isn't known") {
		t.Fatalf("after a restart: %+v", got)
	}
}

// The answer to the start gets lost: unknown, and started once.
func TestJobsStartUnsure(t *testing.T) {
	j := newJobsRig(t)
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	var starts atomic.Int32
	m := j.help.srv.runs()
	m.Start = func(c config.SavedCommand, out io.Writer) (runcmd.Proc, error) {
		starts.Add(1)
		j.cut.Store(true) // the way back breaks while it starts
		return runcmd.Start(c, out)
	}
	old := jobsStartWait
	t.Cleanup(func() { jobsStartWait = old })
	jobsStartWait = time.Second
	v := j.run(`{"command":"Slow"}`)
	if v.State != jobUnknown || v.ID != "" || !strings.Contains(v.Why, "may or may not") {
		t.Fatalf("%+v", v)
	}
	j.cut.Store(false)
	time.Sleep(300 * time.Millisecond)
	if starts.Load() != 1 {
		t.Fatalf("started %d times", starts.Load())
	}
}

// Ask: the person at that PC sees the command's name each time; a no is final, also for the next PC.
func TestJobsAsk(t *testing.T) {
	j := newJobsRig(t)
	j.help.setPerm("pcB", auth.PermJobs, auth.Ask)
	var details []string
	yes := false
	auth.Consent = func(who, what, detail string) (bool, bool) {
		details = append(details, what+": "+detail)
		return yes, false
	}
	j.refused(`{"command":"Tests"}`, "wasn't allowed")
	if len(j.help.srv.runs().Runs("ctests00")) != 0 {
		t.Fatal("it ran after a no")
	}
	yes = true
	if v := j.run(`{"command":"Tests","wait":10}`); v.State != runcmd.Done {
		t.Fatalf("%+v", v)
	}
	if len(details) != 2 || details[0] != auth.PermJobs+": Run “Tests” in app" {
		t.Errorf("asked: %q", details)
	}
	// changed while it asked: not what the person said yes to
	auth.Consent = func(string, string, string) (bool, bool) {
		j.help.cfg.Update(func(c *config.Config) error {
			c.RunCommands.List = append([]config.SavedCommand(nil), c.RunCommands.List...)
			c.RunCommands.List[0].Text = "echo other"
			return nil
		})
		return true, false
	}
	j.refused(`{"command":"Tests"}`, "changed there meanwhile")
}

func TestJobsWhoMayAsk(t *testing.T) {
	j := newJobsRig(t)
	e := j.help
	phone := e.pair(t, "ph1", "android", "100.64.1.9")
	e.setPerm("ph1", auth.PermJobs, auth.Allow)
	e.setPerm("ph1", auth.PermRunSaved, auth.Allow)
	for _, p := range [][2]string{{"GET", jobsPath}, {"POST", jobsPath + "/ctests00"}, {"GET", jobsPath + "/runs/x"}, {"POST", jobsPath + "/runs/x/stop"}} {
		for who, code := range map[string]int{
			"a phone":       e.req(p[0], p[1], "100.64.1.9:50000", phone, "").Code,
			"this computer": e.req(p[0], p[1], local, "session", "").Code,
			"the internet":  e.req(p[0], p[1], "8.8.8.8:1", phone, "").Code,
			"another LAN":   e.req(p[0], p[1], "10.1.1.1:1", phone, "").Code,
			"Bluetooth":     e.viaReq(viaBT, p[0], p[1], "AA:BB:CC:DD:EE:01", phone, "").Code,
			"not paired":    e.req(p[0], p[1], "100.64.1.77:50000", "wrong", "").Code,
		} {
			if code != 403 && code != 401 {
				t.Errorf("%s: %s %s %d", who, p[0], p[1], code)
			}
		}
	}
	if e.srv.runs().Running() != 0 || len(e.srv.runs().Runs("ctests00")) != 0 {
		t.Error("something ran")
	}
	// the other PC can't read or stop a run that isn't its own
	e.setPerm("pcB", auth.PermJobs, auth.Allow)
	run, _ := e.srv.runs().Run(config.SavedCommand{ID: "cslow000", Name: "Slow", Text: "sleep 30", Shell: config.ShellSh, TimeoutSec: 60}, "Pixel", "ph1")
	if v := j.view(j.agent("POST", "/api/x/v1/jobs/stop?id="+run.ID+".pcA", "")); v.State != jobUnknown || v.Name != "" || e.srv.runs().Running() != 1 {
		t.Errorf("another device's run: %+v", v)
	}
	// and without the agents' token nothing on this side
	for _, tok := range []string{"", "session", "orbx_wrong"} {
		if r := j.lap.xreq("POST", "/api/x/v1/jobs", tok, `{"command":"Tests"}`); r.Code != 401 {
			t.Errorf("token %q: %d", tok, r.Code)
		}
	}
}

// Tailscale's relays carry no job, not even its output (a GET without a body).
func TestJobsNoRelay(t *testing.T) {
	j := newJobsRig(t)
	old := workDirect
	t.Cleanup(func() { workDirect = old })
	workDirect = func(*Server, context.Context, netip.Addr) bool { return false }
	j.lap.pairAgent(t, "ts1", "100.64.1.60", 17800, "out-ts1-0123456789abcdefghijklmnopqrstuv")
	req, _ := http.NewRequest("GET", "http://100.64.1.60:17800"+jobsPath+"/runs/x", nil)
	if _, err := (workTransport{j.lap.srv, "ts1"}).RoundTrip(req); !errors.Is(err, errWorkRelay) {
		t.Fatalf("through a relay: %v", err)
	}
}

func TestJobsRanked(t *testing.T) {
	j := newJobsRig(t)
	peer := func(id string, cores int, cpu float64, ms int, bat *workPower) jobsPeer {
		o := workOffer{Cores: cores, CPU: cpu, MemFree: 8 << 30, Battery: bat}
		if ms > 0 {
			o.Models = []workModel{{ID: "whisper-turbo", Ms: ms}}
		}
		return jobsPeer{ID: id, Ready: true, offer: o}
	}
	order := func(p ...jobsPeer) string {
		var ids []string
		for _, d := range j.lap.srv.jobsRanked(p) {
			ids = append(ids, d.ID)
		}
		return strings.Join(ids, " ")
	}
	if got := order(peer("small", 4, 0, 0, nil), peer("big", 24, 0, 0, nil)); got != "big small" {
		t.Error("cores:", got)
	}
	if got := order(peer("big", 24, 0.95, 0, nil), peer("small", 8, 0, 0, nil)); got != "small big" {
		t.Error("busy:", got)
	}
	if got := order(peer("many", 24, 0, 3000, nil), peer("quick", 8, 0, 700, nil)); got != "quick many" {
		t.Error("measured on both:", got)
	}
	if got := order(peer("many", 24, 0, 3000, nil), peer("quick", 8, 0, 0, nil)); got != "many quick" {
		t.Error("measured on one only:", got)
	}
	low := peer("low", 64, 0, 0, &workPower{Level: 10})
	off := jobsPeer{ID: "off", Why: "off or away"}
	if got := order(off, low, peer("small", 4, 0, 0, nil)); got != "small low off" {
		t.Error("low battery:", got)
	}
	j.lap.cfg.Update(func(c *config.Config) error {
		c.Voice.Work.Order, c.Voice.Work.Out = []string{"small"}, []string{"big"}
		return nil
	})
	if got := order(peer("big", 24, 0, 0, nil), peer("mid", 12, 0, 0, nil), peer("small", 4, 0, 0, nil)); got != "small mid big" {
		t.Error("by hand:", got)
	}
}

// "Get the newest code first", with real git: the commit made elsewhere is there when the command runs.
func TestJobsPull(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	j := newJobsRig(t)
	root := t.TempDir()
	sh := func(line string) {
		t.Helper()
		c := exec.Command("sh", "-ec", line)
		c.Dir = root
		c.Env = append(c.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", line, err, b)
		}
	}
	sh(`git init -q --bare remote.git; git -C remote.git symbolic-ref HEAD refs/heads/main; git clone -q remote.git mine 2>/dev/null; cd mine; git checkout -q -B main 2>/dev/null || git symbolic-ref HEAD refs/heads/main; echo one > f; git add f; git commit -qm one; git push -q origin main; cd ..; git clone -q remote.git app; cd mine; echo two > f; git commit -qam two; git push -q origin main`)
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	j.help.cfg.Update(func(c *config.Config) error {
		c.RunCommands.List = []config.SavedCommand{{ID: "cpull000", Name: "Show", Text: "cat f; echo ran", Shell: config.ShellSh, Dir: filepath.Join(root, "app"), Agents: true, Pull: true}}
		return nil
	})
	if v := j.run(`{"command":"Show","wait":20}`); v.State != runcmd.Done || !strings.Contains(v.Output, "two\nran") {
		t.Fatalf("%+v", v)
	}
	sh(`cd mine; echo three > f; git commit -qam three; git push -q origin main; cd ../app; echo mine > f`)
	if v := j.run(`{"command":"Show","wait":20}`); v.State != runcmd.Failed || strings.Contains(v.Output, "ran\n") || !strings.Contains(v.Output, "didn't run") {
		t.Fatalf("with changes in the way: %+v", v)
	}
}
