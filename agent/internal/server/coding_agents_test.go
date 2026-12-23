// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// agentTree: the agent (100) started Orbit mcp (101) and a shell (150) that started node (200); chrome (300) and
// an older node (400, its parent pid 100 reused) are someone else's; csrss (4) is Windows'.
func agentTree() []codingmode.Proc {
	self := codingmode.OwnerSelf
	return []codingmode.Proc{
		{PID: 100, PPID: 1, Name: "claude.exe", Created: 1000, Owner: self},
		{PID: 101, PPID: 100, Name: "Orbit.exe", Created: 1100, Owner: self},
		{PID: 150, PPID: 100, Name: "bash.exe", Created: 1200, Owner: self},
		{PID: 200, PPID: 150, Name: "node.exe", Created: 1300, Owner: self},
		{PID: 300, PPID: 1, Name: "chrome.exe", Created: 500, Owner: self},
		{PID: 400, PPID: 100, Name: "node.exe", Created: 900, Owner: self},
		{PID: 4, PPID: 1, Name: "csrss.exe", Created: 10, Owner: codingmode.OwnerSystem},
	}
}

// codingAgentEnv is a Coding mode PC with an agent connected over MCP; the loopback peer is pid peer (0: unknown).
func codingAgentEnv(t *testing.T, peer *int) (*codingEnv, string) {
	t.Helper()
	ce := newCodingEnv(t)
	old, oldOS := codingPeerPID, goos
	codingPeerPID = func(*http.Request) (int, error) {
		if *peer == 0 {
			return 0, errors.New("can't tell")
		}
		return *peer, nil
	}
	goos = "windows"
	t.Cleanup(func() { codingPeerPID, goos = old, oldOS })
	ce.fake.procs = agentTree()
	tok := connectAgent(t, ce.env)
	return ce, tok
}

func (ce *codingEnv) kill(t *testing.T, tok, body string) codingKill {
	t.Helper()
	w := ce.xreq("POST", "/api/x/v1/coding/kill", tok, body)
	var k codingKill
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &k) != nil {
		t.Fatalf("kill %s: %d %s", body, w.Code, w.Body)
	}
	return k
}

func (ce *codingEnv) killWait(t *testing.T, tok, id string) codingKill {
	t.Helper()
	w := ce.xreq("GET", "/api/x/v1/coding/kill/"+id+"?wait=5", tok, "")
	var k codingKill
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &k) != nil {
		t.Fatalf("kill get: %d %s", w.Code, w.Body)
	}
	return k
}

func (ce *codingEnv) closed(pid int) bool {
	ce.fake.mu.Lock()
	defer ce.fake.mu.Unlock()
	return slices.Contains(ce.fake.closed, pid)
}

func (ce *codingEnv) agentQ(id string) *AgentMsg {
	ce.srv.amsg.mu.Lock()
	defer ce.srv.amsg.mu.Unlock()
	ce.srv.agentLocked()
	if m := ce.srv.agentFind(id); m != nil {
		c := *m
		return &c
	}
	return nil
}

func TestCodingHookPIDs(t *testing.T) {
	peer := 101
	ce, tok := codingAgentEnv(t, &peer)
	hook := func(body string) {
		t.Helper()
		if w := ce.xreq("POST", "/api/x/v1/agent/hook", tok, body); w.Code != 200 {
			t.Fatalf("hook: %d %s", w.Code, w.Body)
		}
	}
	// the feature is off: no pid kept
	hook(`{"event":"start","agent":"Claude Code","session":"s1","source":"mcp","pid":555}`)
	if pids := ce.srv.codingAgentPIDs(); len(pids) != 0 {
		t.Fatalf("pids while off: %v", pids)
	}
	ce.featureOn(t)
	// verified: the parent of the calling process, whatever the body says
	hook(`{"event":"working","agent":"Claude Code","session":"s1","source":"mcp","pid":555}`)
	if pids := ce.srv.codingAgentPIDs(); !slices.Equal(pids, []int{100}) {
		t.Fatalf("pids %v", pids)
	}
	if w := ce.req("GET", "/api/agent/sessions", local, testKey, ""); strings.Contains(w.Body.String(), `"pid"`) || strings.Contains(w.Body.String(), "555") {
		t.Errorf("pid sent out: %s", w.Body)
	}
	// can't be verified (not Windows): what the hook sent
	peer = 0
	hook(`{"event":"working","agent":"Codex","session":"s2","pid":555}`)
	if pids := ce.srv.codingAgentPIDs(); !slices.Contains(pids, 555) || !slices.Contains(pids, 100) {
		t.Errorf("pids %v", pids)
	}
	// finished sessions don't count
	hook(`{"event":"stop","agent":"Claude Code","session":"s1","source":"mcp","text":"done"}`)
	hook(`{"event":"end","agent":"Codex","session":"s2"}`)
	if pids := ce.srv.codingAgentPIDs(); len(pids) != 0 {
		t.Errorf("pids after the end %v", pids)
	}
}

// The MCP own-tree rule: a strict descendant of the verified caller's agent ends at once; anything else is asked,
// and ends only on Kill; Windows' own is refused always.
func TestCodingMCPKill(t *testing.T) {
	peer := 101
	cards := liveCards(t)
	ce, tok := codingAgentEnv(t, &peer)
	if w := ce.xreq("POST", "/api/x/v1/coding/kill", tok, `{"pid":200,"reason":"x"}`); w.Code != 403 || errorOf(t, w) != "module off" {
		t.Fatalf("feature off: %d %s", w.Code, w.Body)
	}
	ce.featureOn(t)

	// its own child's child: no question
	k := ce.kill(t, tok, `{"pid":200,"reason":"stuck dev server","agent":"Claude Code","agentPid":100}`)
	if k.State != "killing" || k.Asked {
		t.Fatalf("own tree: %+v", k)
	}
	if k = ce.killWait(t, tok, k.ID); k.State != "killed" || !ce.closed(200) {
		t.Fatalf("own tree done: %+v", k)
	}
	// someone else's: asked; "Don't kill" → left alone
	k = ce.kill(t, tok, `{"pid":300,"reason":"burning CPU","agent":"Claude Code","agentPid":100}`)
	if k.State != "asked" || !k.Asked {
		t.Fatalf("not own: %+v", k)
	}
	q := ce.agentQ(k.ID)
	if q == nil || q.Title != "Claude Code wants to end chrome.exe (pid 300)" || !slices.Equal(q.Options, []string{"Kill", "Don't kill"}) ||
		!strings.Contains(q.Body, "burning CPU") || q.Ext != linkID {
		t.Fatalf("question %+v", q)
	}
	if !slices.ContainsFunc(cards(), func(c platform.IslandCard) bool { return c.ID == "agent:"+k.ID }) {
		t.Error("no island card for the question")
	}
	if w := ce.req("POST", "/api/agent/messages/"+k.ID+"/answer", local, testKey, `{"answer":"Don't kill"}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	if k = ce.killWait(t, tok, k.ID); k.State != "declined" || ce.closed(300) {
		t.Fatalf("declined: %+v", k)
	}
	// asked again, Kill → ended
	k = ce.kill(t, tok, `{"pid":300,"reason":"burning CPU"}`)
	ce.req("POST", "/api/agent/messages/"+k.ID+"/answer", local, testKey, `{"answer":"Kill"}`)
	if k = ce.killWait(t, tok, k.ID); k.State != "killed" || !ce.closed(300) {
		t.Fatalf("allowed: %+v", k)
	}
	// a reused parent pid isn't the agent's tree
	if k = ce.kill(t, tok, `{"pid":400,"reason":"x"}`); k.State != "asked" {
		t.Errorf("reused pid: %+v", k)
	}
	// the agent itself isn't its own descendant
	if k = ce.kill(t, tok, `{"pid":100,"reason":"x"}`); k.State != "asked" {
		t.Errorf("the agent itself: %+v", k)
	}
	// hard never-kill: refused, nothing asked
	if k = ce.kill(t, tok, `{"pid":4,"reason":"busy"}`); k.State != "refused" || ce.agentQ(k.ID) != nil || ce.closed(4) {
		t.Errorf("csrss: %+v", k)
	}
	if k = ce.kill(t, tok, `{"pid":101,"reason":"busy"}`); k.State != "refused" || !strings.Contains(k.Result, "Orbithread itself") {
		t.Errorf("Orbithread: %+v", k)
	}
	// the caller can't be verified: the pid it sent is not enough, it asks
	peer = 0
	ce.fake.mu.Lock()
	ce.fake.dead = map[int]bool{}
	ce.fake.closed = nil
	ce.fake.mu.Unlock()
	if k = ce.kill(t, tok, `{"pid":200,"reason":"x","agentPid":100}`); k.State != "asked" || ce.closed(200) {
		t.Errorf("unverified: %+v", k)
	}
	// errors
	for body, code := range map[string]int{`{"pid":999,"reason":"x"}`: 404, `{"pid":200}`: 400, `{"reason":"x"}`: 400} {
		if w := ce.xreq("POST", "/api/x/v1/coding/kill", tok, body); w.Code != code {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := ce.xreq("GET", "/api/x/v1/coding/kill/nope", tok, ""); w.Code != 404 {
		t.Errorf("unknown id: %d", w.Code)
	}
	// a phone answering one needs "commands"
	if !ce.srv.codingQuestion(k.ID) {
		t.Error("kill question not marked as acting on a process")
	}
	// every kill is in the run log
	if log := ce.srv.codingLogTail(50); !slices.ContainsFunc(log, func(e CodingLogEntry) bool { return strings.Contains(e.Text, "ended chrome.exe") }) {
		t.Errorf("log %+v", log)
	}
}

func TestCodingMCPModeAndHogs(t *testing.T) {
	peer := 101
	cards := liveCards(t)
	ce, tok := codingAgentEnv(t, &peer)
	if w := ce.xreq("GET", "/api/x/v1/coding", tok, ""); w.Code != 403 || errorOf(t, w) != "module off" {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	ce.featureOn(t)
	if w := ce.xreq("GET", "/api/x/v1/coding", tok, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"pauses":true`) {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	w := ce.xreq("POST", "/api/x/v1/coding/pause", tok, `{"minutes":20,"reason":"full build","agent":"Claude Code"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"pausedBy":"Claude Code"`) {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	if i := slices.IndexFunc(cards(), func(c platform.IslandCard) bool { return c.ID == codingPauseCard }); i < 0 ||
		cards()[i].Text != "Claude Code paused Coding mode for 20 min: full build" {
		t.Errorf("pause card %+v", cards())
	}
	if w := ce.xreq("POST", "/api/x/v1/coding/pause", tok, `{"minutes":61}`); w.Code != 400 {
		t.Errorf("61 min: %d", w.Code)
	}
	if w := ce.xreq("POST", "/api/x/v1/coding/resume", tok, `{}`); w.Code != 200 || ce.srv.coding().eng.State().Pause != nil {
		t.Errorf("resume: %d %s", w.Code, w.Body)
	}
	ce.cfg.Update(func(c *config.Config) error { c.CodingMode.Agents.HeavyRunPrompt = false; return nil })
	if w := ce.xreq("POST", "/api/x/v1/coding/pause", tok, `{"minutes":20}`); w.Code != 403 || errorOf(t, w) != "pauses off" {
		t.Errorf("pauses off: %d %s", w.Code, w.Body)
	}
	if w := ce.xreq("GET", "/api/x/v1/coding/hogs", tok, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"hogs":[`) {
		t.Errorf("hogs: %d %s", w.Code, w.Body)
	}
}

// The island shortcut, the tray and the CLI switch the mode; only while the feature is on.
func TestCodingShortcutTrayCLI(t *testing.T) {
	ce := newCodingEnv(t)
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	var tray [][2]bool
	ce.srv.OnCodingTray(func(shown, on bool) { tray = append(tray, [2]bool{shown, on}) })
	if err := ce.srv.RunHomeShortcut("coding"); err == nil {
		t.Error("shortcut while the feature is off")
	}
	if _, err := ce.srv.CodingCommand("status", 0, ""); err != errCodingOff {
		t.Errorf("cli while off: %v", err)
	}
	ce.featureOn(t)
	if shortcutFeature("coding") != "coding" || !validShortcutID("coding") {
		t.Fatal("shortcut id")
	}
	if err := ce.srv.RunHomeShortcut("coding"); err != nil || !ce.srv.coding().eng.Running() {
		t.Fatalf("shortcut on: %v", err)
	}
	if m := ce.srv.coding().eng.State().Manual; m == nil || !m.On || !m.Until.IsZero() {
		t.Errorf("on with no end: %+v", m)
	}
	if len(tray) == 0 || tray[len(tray)-1] != [2]bool{true, true} {
		t.Errorf("tray %v", tray)
	}
	if err := ce.srv.RunHomeShortcut("coding"); err != nil || ce.srv.coding().eng.Running() {
		t.Fatalf("shortcut off: %v", err)
	}
	if tray[len(tray)-1] != [2]bool{true, false} {
		t.Errorf("tray %v", tray)
	}
	if err := ce.srv.CodingFor(120); err != nil || !ce.srv.coding().eng.Running() {
		t.Fatalf("for 2 h: %v", err)
	}
	out, err := ce.srv.CodingCommand("status", 0, "")
	if err != nil || !strings.HasPrefix(out, "Coding mode: on (manual, until ") || !strings.Contains(out, "Last changes:") {
		t.Errorf("status %q %v", out, err)
	}
	out, err = ce.srv.CodingCommand("off", 0, "")
	if err != nil || !strings.HasPrefix(out, "Coding mode: off") || ce.srv.coding().eng.Running() {
		t.Errorf("off %q %v", out, err)
	}
	n := len(ce.fake.vals)
	out, err = ce.srv.CodingCommand("dry-run", 0, "")
	if err != nil || !strings.Contains(out, "nothing was changed") || !strings.Contains(out, "planned") || len(ce.fake.vals) != n {
		t.Errorf("dry-run %q %v", out, err)
	}
	if out, err = ce.srv.CodingCommand("on", 0, "09:00"); err != nil || !strings.Contains(out, "until ") {
		t.Errorf("until %q %v", out, err)
	}
	// the feature goes off: the tray items go
	ce.req("PUT", "/api/features", local, testKey, `{"id":"coding","on":false}`)
	ce.srv.codingDecide()
	if tray[len(tray)-1] != [2]bool{false, false} {
		t.Errorf("tray after off %v", tray)
	}
}

// Scenes and Smart triggers keep coding_on's minutes.
func TestCodingStepValue(t *testing.T) {
	ce := newCodingEnv(t)
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	ce.featureOn(t)
	two, bad := 120, 2000
	r, err := normalizeRule(config.Rule{Name: "Night", Trigger: config.RuleTrigger{Type: "time", At: "22:00"},
		Actions: []config.RuleAction{{Type: config.ActDevice, DeviceID: ce.cfg.ID(), Action: model.ActCodingOn, Value: &two},
			{Type: config.ActDevice, DeviceID: ce.cfg.ID(), Action: model.ActCodingOff},
			{Type: config.ActDevice, DeviceID: ce.cfg.ID(), Action: model.ActLock, Value: &two}}})
	if err != nil || r.Actions[0].Value == nil || *r.Actions[0].Value != 120 || r.Actions[1].Value != nil || r.Actions[2].Value != nil {
		t.Fatalf("rule %+v %v", r.Actions, err)
	}
	if _, err := normalizeRule(config.Rule{Name: "x", Trigger: config.RuleTrigger{Type: "time", At: "22:00"},
		Actions: []config.RuleAction{{Type: config.ActDevice, DeviceID: ce.cfg.ID(), Action: model.ActCodingOn, Value: &bad}}}); err == nil {
		t.Error("2000 minutes accepted")
	}
	body := `{"scenes":[{"id":"sc1","name":"Agents night","steps":[{"deviceId":"` + ce.cfg.ID() + `","action":"coding_on","value":120},` +
		`{"deviceId":"` + ce.cfg.ID() + `","action":"lock","value":5}]}]}`
	if w := ce.req("PUT", "/api/scenes", local, testKey, body); w.Code != 200 {
		t.Fatalf("scenes: %d %s", w.Code, w.Body)
	}
	sc := ce.cfg.Get().Scenes
	if len(sc) != 1 || sc[0].Steps[0].Value == nil || *sc[0].Steps[0].Value != 120 || sc[0].Steps[1].Value != nil {
		t.Fatalf("scene steps %+v", sc)
	}
	bodyBad := strings.Replace(body, `"value":120`, `"value":`+strconv.Itoa(bad), 1)
	if w := ce.req("PUT", "/api/scenes", local, testKey, bodyBad); w.Code != 400 {
		t.Errorf("bad minutes: %d", w.Code)
	}
	// the scene runs it with the limit
	run, then := ce.srv.RunScene(t.Context(), sc[0])
	then()
	if !run.Results[0].OK {
		t.Fatalf("run %+v", run)
	}
	m := ce.srv.coding().eng.State().Manual
	if m == nil || !m.On || m.Until.Sub(ce.now) != 2*time.Hour {
		t.Errorf("manual %+v", m)
	}
}

// A refused CPU setting: one card; Allow once writes through the helper, No remembers never.
func TestCodingAdminCard(t *testing.T) {
	cards := liveCards(t)
	ce := newCodingEnv(t)
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	eng := ce.srv.coding().eng
	write := eng.Power.Write
	eng.Power.Write = func(s, sub, set string, ac bool, v uint32) error {
		if set == codingmode.SetPerfBoostMode || set == codingmode.SetProcThrottleMx {
			return codingmode.ErrAccessDenied
		}
		return write(s, sub, set, ac, v)
	}
	var mu sync.Mutex
	var helped [][]codingmode.Saved
	calls := func() int { mu.Lock(); defer mu.Unlock(); return len(helped) }
	defer func(f func(string, []codingmode.Saved) error) { codingmode.ElevateProcessorSettings = f }(codingmode.ElevateProcessorSettings)
	codingmode.ElevateProcessorSettings = func(scheme string, v []codingmode.Saved) error {
		mu.Lock()
		defer mu.Unlock()
		helped = append(helped, v)
		return nil
	}
	ce.featureOn(t)
	card := func() *platform.IslandCard {
		for _, c := range cards() {
			if c.ID == codingAdminCard {
				return &c
			}
		}
		return nil
	}
	ce.srv.setCodingManual(true, 0, "")
	c := card()
	if c == nil || c.Text != "Windows needs admin rights to cap the CPU on this PC. Allow once?" || len(c.Buttons) != 2 || calls() != 0 {
		t.Fatalf("card %+v, helped %d", c, calls())
	}
	ce.srv.cardClicked(codingAdminCard, "allow")
	for i := 0; i < 100 && calls() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if calls() != 1 || ce.srv.codingStatus().NeedsAdmin {
		t.Fatalf("allow: %d calls", calls())
	}
	// off: the restore of what the helper wrote goes through it too
	ce.srv.setCodingManual(false, 0, "")
	if calls() != 2 {
		t.Errorf("restore: %d calls", calls())
	}
	// on again: asked again; No → never, and never asked after that
	ce.srv.setCodingManual(true, 0, "")
	if card() == nil {
		t.Fatal("not asked again")
	}
	ce.srv.cardClicked(codingAdminCard, "never")
	if ce.cfg.Get().CodingMode.Profile.Elevate != codingmode.ElevateNever {
		t.Error("no not remembered")
	}
	ce.srv.setCodingManual(false, 0, "")
	ce.srv.setCodingManual(true, 0, "")
	if card() != nil || calls() != 2 {
		t.Errorf("asked after never: %d", calls())
	}
}

// killnow is the countdown's kill: it needs confirm like kill.
func TestCodingHogKillNow(t *testing.T) {
	ce := newCodingEnv(t)
	ce.featureOn(t)
	if w := ce.req("POST", "/api/coding/hogs/50/killnow", local, testKey, `{}`); w.Code != 400 || !strings.Contains(w.Body.String(), "confirm") {
		t.Errorf("killnow without confirm: %d %s", w.Code, w.Body)
	}
	if w := ce.req("POST", "/api/coding/hogs/50/killnow", local, testKey, `{"confirm":true}`); w.Code == 400 {
		t.Errorf("killnow refused as unknown: %d %s", w.Code, w.Body)
	}
	if w := ce.req("POST", "/api/coding/hogs/50/cancel", local, testKey, ``); w.Code == 400 {
		t.Errorf("cancel refused: %d %s", w.Code, w.Body)
	}
}
