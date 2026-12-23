// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// onOS makes this computer and both PCs of the rig run hereOS and peerOS.
func (w *workRig) onOS(hereOS, peerOS string) {
	w.t.Helper()
	old := peerGOOS
	w.t.Cleanup(func() { peerGOOS = old })
	peerGOOS = hereOS
	for _, p := range []*lanPC{w.lap, w.help} {
		p.cfg.Update(func(c *config.Config) error {
			for i := range c.Devices {
				c.Devices[i].OS = peerOS
			}
			return nil
		})
	}
	// what the registry heard of each other is this test machine's own system: the stored one counts here
	old2 := peerOSNow
	w.t.Cleanup(func() { peerOSNow = old2 })
	peerOSNow = func(*Server, string) string { return "" }
}

func (w *workRig) decision(perm string) auth.Decision {
	d, _ := w.help.cfg.Get().Device("pcB")
	return d.Perms[perm]
}

// personSays replaces the consent dialog; every question is kept.
func personSays(allow, always bool) *[]string {
	var asked []string
	auth.Consent = func(name, perm, detail string) (bool, bool) {
		asked = append(asked, name+" "+perm)
		return allow, always
	}
	return &asked
}

const askHelper = "/api/devices/pcA/perms/ask"

func TestPeerPermsReadAndAsk(t *testing.T) {
	w := newWorkRig(t)
	w.onOS("windows", "windows")
	r := w.lap.req("GET", "/api/devices/pcA/perms", local, "session", "")
	var v peerPermsView
	if json.Unmarshal(r.Body.Bytes(), &v); r.Code != 200 || v.State != "ok" || v.Name != "Desk" || len(v.Perms) != len(auth.AllPerms) || v.Perms[auth.PermWork] != auth.Deny || v.Perms[auth.PermHome] != auth.Ask {
		t.Fatalf("perms: %d %s", r.Code, r.Body)
	}

	// turned down: nothing is stored
	asked := personSays(false, false)
	if r = w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 403 || w.decision(auth.PermWork) != auth.Deny || !slices.Equal(*asked, []string{"Laptop heavy_work"}) {
		t.Fatalf("no: %d %s, %v", r.Code, r.Body, *asked)
	}
	// Allow without the tick: asked each time
	personSays(true, false)
	if r = w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 200 || w.decision(auth.PermWork) != auth.Ask {
		t.Fatalf("allow: %d %s %s", r.Code, r.Body, w.decision(auth.PermWork))
	}
	before, _ := w.help.cfg.Get().Device("pcB")
	personSays(true, true)
	if r = w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 200 || w.decision(auth.PermWork) != auth.Allow {
		t.Fatalf("always: %d %s", r.Code, r.Body)
	}
	for _, p := range auth.AllPerms { // only the one asked for
		if p != auth.PermWork && w.decision(p) != before.Perms[p] {
			t.Errorf("%s changed to %s", p, w.decision(p))
		}
	}
	// nothing changed on the PC that asked
	if d, _ := w.lap.cfg.Get().Device("pcA"); d.Perms[auth.PermWork] != auth.Deny {
		t.Error("asking gave the other PC a right here")
	}
	// allowed already: no question
	asked = personSays(false, false)
	if r = w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 200 || len(*asked) != 0 {
		t.Fatalf("allowed already: %d %v", r.Code, *asked)
	}
	for _, body := range []string{`{"perm":"root"}`, `{"perm":""}`, `{}`} {
		if r = w.lap.req("POST", askHelper, local, "session", body); r.Code != 400 {
			t.Errorf("%s: %d", body, r.Code)
		}
	}
	// a decision in the request means nothing
	if r = w.lap.req("POST", askHelper, local, "session", `{"perm":"agent_jobs","decision":"allow","always":true}`); r.Code != 403 || w.decision(auth.PermJobs) != auth.Deny {
		t.Errorf("a decision sent along: %d %s", r.Code, w.decision(auth.PermJobs))
	}
}

// The endpoint itself, as another PC's token reaches it.
func TestPeerPermsAskDirect(t *testing.T) {
	const pc = "100.64.1.2:5000" // peer1, testKey
	old, oldOS := peerGOOS, peerOSNow
	t.Cleanup(func() { peerGOOS, peerOSNow = old, oldOS })
	peerGOOS = "windows"
	setup := func(os, kind string) *env {
		e := newEnv(t, nil)
		peerOSNow = func(*Server, string) string { return os }
		e.cfg.Update(func(c *config.Config) error { c.Devices[0].Kind = kind; return nil })
		e.setPerm("peer1", auth.PermWork, auth.Deny)
		return e
	}
	ask := func(e *env, perm string) int {
		return e.req("POST", peerPermsPath+"/ask", pc, testKey, `{"perm":"`+perm+`"}`).Code
	}
	e := setup("windows", "pc")
	asked := personSays(true, true)
	if c := e.req("POST", peerPermsPath+"/ask", pc, "wrong", `{"perm":"heavy_work"}`).Code; c != 401 || len(*asked) != 0 {
		t.Errorf("a wrong token: %d %v", c, *asked)
	}
	if c := e.req("POST", peerPermsPath+"/ask", local, "session", `{"perm":"heavy_work"}`).Code; c != 404 {
		t.Errorf("this PC itself: %d", c)
	}
	if c := e.req("PATCH", "/api/paired/peer1", pc, testKey, `{"perms":{"heavy_work":"allow"}}`).Code; c != 403 {
		t.Errorf("a PC changed its own row: %d", c)
	}
	if c := e.req("POST", "/api/devices/peer1/perms/ask", pc, testKey, `{"perm":"heavy_work"}`).Code; c != 403 {
		t.Errorf("the local route from another PC: %d", c)
	}
	if c := ask(e, "run_saved"); c != 400 {
		t.Errorf("run_saved: %d", c)
	}
	if len(*asked) != 0 {
		t.Fatalf("asked %v", *asked)
	}
	// unpaired while the question was open: nothing is stored for the new pairing
	auth.Consent = func(string, string, string) (bool, bool) {
		e.cfg.Update(func(c *config.Config) error { c.Devices[0].TokenHash = auth.HashToken("another"); return nil })
		return true, true
	}
	if c := ask(e, "heavy_work"); c != 401 {
		t.Errorf("paired anew meanwhile: %d", c)
	}
	if d, _ := e.cfg.Get().Device("peer1"); d.Perms[auth.PermWork] != auth.Deny {
		t.Error("the answer went to the new pairing")
	}

	e = setup("windows", "pc")
	asked = personSays(false, false)
	for i := range peerAsksMost {
		if c := ask(e, "heavy_work"); c != 403 {
			t.Fatalf("ask %d: %d", i, c)
		}
	}
	if c := ask(e, "heavy_work"); c != 429 || len(*asked) != peerAsksMost {
		t.Errorf("one too many: %d, asked %d times", c, len(*asked))
	}
	// one question at a time
	e = setup("windows", "pc")
	auth.Consent = func(string, string, string) (bool, bool) {
		if c := ask(e, "agent_prompt"); c != 200 && c != 429 {
			t.Errorf("a second question: %d", c)
		}
		return false, false
	}
	e.setPerm("peer1", auth.PermPrompt, auth.Deny)
	ask(e, "heavy_work")

	for _, x := range []struct{ os, kind string }{{"darwin", "laptop"}, {"linux", "pc"}, {"android", "phone"}, {"windows", "phone"}} {
		e = setup(x.os, x.kind)
		asked = personSays(true, true)
		if c := ask(e, "heavy_work"); c != 404 || len(*asked) != 0 {
			t.Errorf("%s %s: %d %v", x.os, x.kind, c, *asked)
		}
		if c := e.req("GET", peerPermsPath, pc, testKey, "").Code; c != 404 {
			t.Errorf("%s %s reads the list: %d", x.os, x.kind, c)
		}
	}
}

// A refusal between two Windows PCs names both and the permission; any other pair gets the words it always got.
func TestRefusalWords(t *testing.T) {
	const pc = "100.64.1.2:5000"
	old, oldOS := peerGOOS, peerOSNow
	t.Cleanup(func() { peerGOOS, peerOSNow = old, oldOS })
	get := func(host, peer string, d auth.Decision) string {
		e := newEnv(t, nil)
		peerGOOS, peerOSNow = host, func(*Server, string) string { return peer }
		e.setPerm("peer1", auth.PermMedia, d)
		r := e.req("POST", "/api/action", pc, testKey, `{"action":"mute"}`)
		if r.Code != 403 {
			t.Fatalf("%s %s: %d %s", host, peer, r.Code, r.Body)
		}
		return strings.TrimSpace(r.Body.String())
	}
	if got, want := get("windows", "windows", auth.Deny), `{"error":"Desk doesn't allow Peer PC to control its music and volume","perm":"media","pc":{"id":"self1","name":"Desk"}}`; got != want {
		t.Errorf("deny: %s", got)
	}
	if got := get("windows", "windows", auth.Ask); !strings.Contains(got, "Nobody at Desk allowed Peer PC to") {
		t.Errorf("ask: %s", got)
	}
	for _, x := range [][2]string{{"windows", "darwin"}, {"darwin", "windows"}, {"darwin", "darwin"}, {"windows", "linux"}, {"linux", "windows"}} {
		for _, d := range []auth.Decision{auth.Deny, auth.Ask} {
			if got, want := get(x[0], x[1], d), `{"error":"Peer PC isn't allowed media and volume on this PC"}`; got != want {
				t.Errorf("%v %s: %s", x, d, got)
			}
		}
	}
	for _, p := range auth.AllPerms {
		if permTo[p] == "" {
			t.Errorf("%s has no words", p)
		}
	}
}

// A Mac on either side, and a Windows PC without the endpoint.
func TestPeerPermsOthers(t *testing.T) {
	w := newWorkRig(t)
	asked := personSays(true, true)
	for _, x := range [][2]string{{"windows", "darwin"}, {"darwin", "windows"}, {"linux", "windows"}} {
		w.onOS(x[0], x[1])
		if r := w.lap.req("GET", "/api/devices/pcA/perms", local, "session", ""); r.Code != 404 {
			t.Errorf("%v: %d %s", x, r.Code, r.Body)
		}
		if r := w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 404 || len(*asked) != 0 {
			t.Errorf("%v ask: %d %v", x, r.Code, *asked)
		}
	}
	// the other PC answers 404, as one without the endpoint does: here because it takes the asker for a Mac
	w.onOS("windows", "windows")
	w.help.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			c.Devices[i].OS = "darwin"
		}
		return nil
	})
	if r := w.lap.req("GET", "/api/devices/pcA/perms", local, "session", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"state":"older"`) {
		t.Errorf("older: %d %s", r.Code, r.Body)
	}
	if r := w.lap.req("POST", askHelper, local, "session", `{"perm":"heavy_work"}`); r.Code != 501 || !strings.Contains(r.Body.String(), "Update Orbithread on Desk") {
		t.Errorf("older ask: %d %s", r.Code, r.Body)
	}
}

// Heavy work that was refused runs as soon as it's allowed: the minute a failed device rests doesn't count then.
func TestWorkAllowedAfterRefusal(t *testing.T) {
	for _, os := range []string{"windows", "darwin"} {
		w := newWorkRig(t)
		w.onOS("windows", os)
		if r := w.lap.req("PUT", "/api/work/local", local, "session", `{"where":{"dictation":"pcA"}}`); os == "windows" && (r.Code != 403 || !strings.Contains(r.Body.String(), `"perm":"heavy_work"`)) ||
			os == "darwin" && (r.Code != 400 || r.Body.String() != `{"error":"Desk: Laptop isn't allowed using this PC for its heavy work on this PC"}`+"\n") {
			t.Fatalf("%s: %d %s", os, r.Code, r.Body)
		}
		w.lap.srv.workFailed("pcA")
		w.help.setPerm("pcB", auth.PermWork, auth.Allow)
		if p := w.lap.srv.workLookAt(t.Context(), "pcA"); p.err != "" || time.Now().Before(p.down) != (os == "darwin") {
			t.Errorf("%s: %q, down until %v", os, p.err, p.down)
		}
	}
}

// An action the other Windows PC asks about waits for its person, past the few seconds an action has otherwise.
func TestActionWaitsForTheQuestion(t *testing.T) {
	w := newWorkRig(t)
	w.onOS("windows", "windows")
	w.help.setPerm("pcB", auth.PermMedia, auth.Ask)
	auth.Consent = func(string, string, string) (bool, bool) { time.Sleep(600 * time.Millisecond); return false, false }
	dev, ok := w.lap.reg.Device("pcA")
	if !ok {
		t.Fatal("no device")
	}
	try := func() (int, string) {
		ctx, cancel := w.lap.srv.askWait(t.Context(), nil, "pcA", 250*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", agentURL(dev, "/api/action", nil), strings.NewReader(`{"action":"`+model.ActMute+`"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := w.lap.srv.opt.Client.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		var e refusal
		json.NewDecoder(resp.Body).Decode(&e)
		return resp.StatusCode, e.Error
	}
	if c, why := try(); c != 403 || !strings.Contains(why, "Nobody at Desk allowed Laptop") {
		t.Errorf("windows: %d %s", c, why)
	}
	w.onOS("windows", "darwin")
	if c, _ := try(); c != 0 {
		t.Errorf("a Mac's answer was waited for: %d", c)
	}
}
