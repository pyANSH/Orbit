// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/runcmd"
	"orbit/internal/tailscale"
	"orbit/internal/voice"
)

// workRig is two paired PCs on one home network (real TLS sockets on loopback, both ends pinned): the laptop Dictation
// runs on, and the helper. Both read with fake models; the helper's is whisper-large, the laptop has whisper-turbo.
type workRig struct {
	*dictRig
	lap, help *lanPC
	m         *idModels
	cut       atomic.Bool // the network between them is gone: nothing arrives and nothing fails
}

// workConn is a connection that goes quiet when the network is cut.
type workConn struct {
	net.Conn
	cut *atomic.Bool
}

func (c workConn) Write(b []byte) (int, error) {
	if c.cut.Load() {
		return len(b), nil
	}
	return c.Conn.Write(b)
}

func (c workConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	for c.cut.Load() && err == nil {
		n, err = c.Conn.Read(b)
	}
	return n, err
}

func newWorkRig(t *testing.T) *workRig {
	w := &workRig{}
	oldLoad, oldSpeed, oldModels, oldKeep := workLoad, workSpeedPath, workModels, workKeep
	t.Cleanup(func() { workLoad, workSpeedPath, workModels, workKeep = oldLoad, oldSpeed, oldModels, oldKeep })
	workLoad = func() platform.Load { return platform.Load{CPU: 0.1, Free: 8 << 30, All: 16 << 30} }
	speed := filepath.Join(t.TempDir(), "work.json")
	os.WriteFile(speed, []byte(`{"whisper-large":900}`), 0o600)
	workSpeedPath = func() string { return speed }
	workModels = func() []string { return []string{"whisper-large", config.SpeechLight} }
	w.help = newLanPC(t, "pcA", "Desk", "192.168.1.20/24")
	w.dictRig = newDictRigOn(t, func() *env {
		w.lap = newLanPC(t, "pcB", "Laptop", "192.168.1.30/24")
		return w.lap.env
	})
	w.m = withIDModels(t, w.dictRig)
	t.Cleanup(func() { w.help.srv.workLetGo(); w.lap.srv.workLetGo() })
	m := map[string]string{"192.168.1.20:17801": w.help.addr, "192.168.1.30:17801": w.lap.addr}
	old := lanDial
	lanDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		to, ok := m[addr]
		if !ok || w.cut.Load() {
			return nil, errors.New("unreachable: " + addr)
		}
		c, err := (&net.Dialer{}).DialContext(ctx, network, to)
		if err != nil {
			return nil, err
		}
		return workConn{c, &w.cut}, nil
	}
	t.Cleanup(func() { lanDial = old })
	w.help.from(w.lap.ip)
	w.lap.from(w.help.ip)
	_, lan := pairCodes(t, w.help)
	w.lap.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{w.help.answer()} }
	w.help.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{w.lap.answer()} }
	if r := w.lap.req("POST", "/api/pair/agent", local, "session", `{"code":"`+lan+`"}`); r.Code != 200 {
		t.Fatalf("pair: %d %s", r.Code, r.Body)
	}
	w.lap.reg.RefreshNow(context.Background())
	if d, ok := w.lap.reg.Device("pcA"); !ok || !d.Online || d.Host != w.help.ip {
		t.Fatalf("the laptop doesn't see the helper: %+v", d)
	}
	return w
}

// use has the helper allow the laptop and the laptop choose it for kinds.
func (w *workRig) use(kinds ...string) {
	w.t.Helper()
	w.help.setPerm("pcB", auth.PermWork, auth.Allow)
	for _, k := range kinds {
		if r := w.lap.req("PUT", "/api/work/local", local, "session", `{"where":{"`+k+`":"pcA"}}`); r.Code != 200 {
			w.t.Fatalf("choosing the helper for %s: %d %s", k, r.Code, r.Body)
		}
	}
}

func (w *workRig) last(kind string) workLast {
	a := w.lap.srv.workAsks()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.last[kind]
}

func (w *workRig) logged() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.logs, "\n")
}

// Off by default on both sides: the laptop asks nobody, and the helper refuses a paired PC it hasn't allowed.
func TestWorkOffByDefault(t *testing.T) {
	w := newWorkRig(t)
	w.hold(1, 1)
	w.done()
	if got := w.text(); got != "Hello world. " || w.last(config.WorkDictation).Name != "" {
		t.Fatalf("typed %q, last %+v", got, w.last(config.WorkDictation))
	}
	if r := w.lap.req("PUT", "/api/work/local", local, "session", `{"where":{"dictation":"pcA"}}`); r.Code != 400 {
		t.Fatalf("a helper that doesn't allow it was chosen: %d %s", r.Code, r.Body)
	}
	if _, err := w.lap.srv.workRead(context.Background(), "pcA", "", "", config.WorkDictation, make([]float32, voice.Rate)); err == nil {
		t.Fatal("the helper read for a PC it hasn't allowed")
	} else if _, ok := errors.AsType[workRefused](err); !ok {
		t.Fatalf("refused with %v", err)
	}
	if d, _ := w.help.cfg.Get().Device("pcB"); d.Perms[auth.PermWork] == auth.Allow {
		t.Fatal("pairing allowed heavy work")
	}
}

// A dictation read on the helper comes back and is typed; nothing of it is left there or in the logs.
func TestWorkDictation(t *testing.T) {
	w := newWorkRig(t)
	w.use(config.WorkDictation)
	w.hold(1, 1)
	w.done()
	if got := w.text(); got != "Hello world. via-whisper-large " {
		t.Fatalf("typed %q", got)
	}
	if l := w.last(config.WorkDictation); l.Device != "pcA" || l.Name != "Desk" {
		t.Fatalf("last ran on %+v", l)
	}
	if l := strings.ToLower(w.logged()); strings.Contains(l, "hello") {
		t.Fatalf("the words are in a log:\n%s", l)
	}
	for _, dir := range []string{w.help.srv.opt.FilesDir, w.help.srv.opt.DownloadsDir, filepath.Dir(workSpeedPath())} {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() != "work.json" {
				t.Errorf("the helper kept %s", p)
			}
			return nil
		})
	}
	if b, _ := os.ReadFile(workSpeedPath()); strings.Contains(strings.ToLower(string(b)), "hello") {
		t.Fatal("the words are in the speeds")
	}
	st := w.help.srv.work()
	st.mu.Lock()
	n := len(st.jobs)
	st.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d jobs left", n)
	}
	v := w.lap.srv.workViewNow()
	if len(v.Devices) != 1 || !slices.Contains(v.Devices[0].Can, config.WorkDictation) || v.Devices[0].Via != "lan" || v.Kinds[0].Where != "pcA" {
		t.Fatalf("view %+v", v)
	}
}

// The helper is killed or the network goes: the words are read on the laptop from the sound it still has, with its own
// model, loaded then; the island says so.
func TestWorkHelperLost(t *testing.T) {
	for _, how := range []string{"killed", "cut", "killed before", "unpaired there"} {
		t.Run(how, func(t *testing.T) {
			w := newWorkRig(t)
			w.lap.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.Speech = "whisper-turbo"; return nil })
			workLoads := &atomic.Int32{}
			hold := make(chan struct{})
			old := heavyLoad
			heavyLoad = func(id string) (heavyReader, error) {
				if id != "whisper-large" {
					return old(id)
				}
				return workStuck{started: workLoads, hold: hold}, nil
			}
			t.Cleanup(func() { heavyLoad = old })
			defer close(hold)
			w.use(config.WorkDictation)
			// a stretch may take 4 s; no need to wait that long
			w.lap.srv.workAsks().mu.Lock()
			w.lap.srv.workAsks().peers["pcA"].offer.Models[0].Ms = 1
			w.lap.srv.workAsks().mu.Unlock()
			kill := func() {
				switch how {
				case "cut":
					w.cut.Store(true)
				case "unpaired there":
					w.help.srv.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
				default:
					ctx, stop := context.WithCancel(context.Background())
					stop() // at once: its connections are closed
					w.help.srv.stopAlt(ctx)
				}
			}
			if how == "killed before" {
				kill()
			} else {
				go func() {
					for workLoads.Load() == 0 {
						time.Sleep(time.Millisecond)
					}
					kill()
				}()
			}
			w.hold(1, 1)
			for i := 0; i < 5 && w.text() == ""; i++ {
				time.Sleep(time.Second)
			}
			w.done()
			if got := w.text(); got != "Hello world. via-whisper-turbo " {
				t.Fatalf("typed %q\n%s", got, w.logged())
			}
			if l := w.last(config.WorkDictation); l.Device != "" || l.Why == "" {
				t.Fatalf("last %+v", l)
			}
			// it isn't tried again for a while: the next one is read here at once
			if got := w.lap.srv.workCan(config.WorkDictation); len(got) != 0 {
				t.Fatalf("still tried: %v", got)
			}
		})
	}
}

// workStuck is a speech model that never ends a reading.
type workStuck struct {
	started *atomic.Int32
	hold    chan struct{}
}

func (h workStuck) Transcribe([]float32) (string, error) {
	h.started.Add(1)
	<-h.hold
	return "from the helper", nil
}
func (h workStuck) Close() {}

// "Ask": the helper asks there once; until a yes the laptop reads by itself, a no holds for a while.
func TestWorkAsk(t *testing.T) {
	w := newWorkRig(t)
	w.help.setPerm("pcB", auth.PermWork, auth.Ask)
	var asked atomic.Int32
	answer := make(chan bool)
	auth.Consent = func(who, what, detail string) (bool, bool) { asked.Add(1); return <-answer, false }
	read := func() error {
		_, err := w.lap.srv.workRead(context.Background(), "pcA", "", "", config.WorkDictation, make([]float32, voice.Rate))
		return err
	}
	for range 3 {
		if err := read(); err == nil || !strings.Contains(err.Error(), "asking") {
			t.Fatalf("while it asks: %v", err)
		}
	}
	answer <- false
	dictWait(t, "the no", func() bool { err := read(); return err != nil && strings.Contains(err.Error(), "turned down") })
	if asked.Load() != 1 {
		t.Fatalf("asked %d times", asked.Load())
	}
	// asked again after the no ran out
	st := w.help.srv.work()
	st.mu.Lock()
	clear(st.grants)
	st.mu.Unlock()
	read()
	answer <- true
	dictWait(t, "the yes", func() bool { return read() == nil })
	// taken back: refused at once
	w.help.setPerm("pcB", auth.PermWork, auth.Deny)
	if read() == nil {
		t.Fatal("read after the permission was taken back")
	}
}

// Who the helper refuses, whatever permission they have: phones, Bluetooth, this computer itself, unpaired devices.
func TestWorkWhoMayAsk(t *testing.T) {
	w := newWorkRig(t)
	e := w.help
	for _, p := range [][2]string{{"GET", workPath}, {"POST", workPath + "/ready"}, {"POST", workPath + "/read"}} {
		phone := "tok-ph1-0123456789abcdefghijklmnopqrstuv"
		if len(e.cfg.Get().Devices) == 1 {
			e.pair(t, "ph1", "android", "100.64.1.9")
		}
		if d, _ := e.cfg.Get().Device("ph1"); true {
			d.Perms[auth.PermWork] = auth.Allow
		}
		e.setPerm("ph1", auth.PermWork, auth.Allow)
		if r := e.req(p[0], p[1], "100.64.1.9:50000", phone, "ab"); r.Code != 403 {
			t.Errorf("a phone: %s %d", p[1], r.Code)
		}
		if r := e.req(p[0], p[1], local, "session", "ab"); r.Code != 403 && r.Code != 401 {
			t.Errorf("this computer: %s %d", p[1], r.Code)
		}
		if r := e.viaReq(viaBT, p[0], p[1], "AA:BB:CC:DD:EE:01", phone, "ab"); r.Code != 403 && r.Code != 401 {
			t.Errorf("Bluetooth: %s %d", p[1], r.Code)
		}
		for _, ip := range []string{"8.8.8.8:1", "192.168.1.30:1", "10.1.1.1:1"} {
			if r := e.req(p[0], p[1], ip, phone, "ab"); r.Code != 403 && r.Code != 401 {
				t.Errorf("from %s: %s %d", ip, p[1], r.Code)
			}
		}
		if r := e.req(p[0], p[1], "100.64.1.77:50000", "wrong-token", "ab"); r.Code != 401 && r.Code != 403 {
			t.Errorf("unpaired: %s %d", p[1], r.Code)
		}
	}
}

// The guard on the asking side: a device is reached at its own address on the home network or in the tailnet, and
// nothing is dialled for any other.
func TestWorkAddresses(t *testing.T) {
	w := newWorkRig(t)
	s := w.lap.srv
	w.use(config.WorkDictation)
	var dials atomic.Int32
	oldW := workDial
	t.Cleanup(func() { workDial = oldW })
	workDial = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("dialled")
	}
	lan := lanDial
	lanDial = func(ctx context.Context, n, a string) (net.Conn, error) { dials.Add(1); return lan(ctx, n, a) }
	t.Cleanup(func() { lanDial = lan })
	try := func(id, url string) error {
		req, _ := http.NewRequest("POST", url, strings.NewReader("sound"))
		resp, err := workTransport{s, id}.RoundTrip(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	for _, u := range []string{
		"http://8.8.8.8:17800/api/work/read",      // the internet
		"http://example.com:17800/api/work/read",  // a name
		"http://desk.local:17800/api/work/read",   // a name on this network
		"http://192.168.1.66:17801/api/work/read", // here, but not who discovery found
		"http://10.0.0.5:17801/api/work/read",     // another private network
		"http://169.254.169.254/api/work/read",
		"http://127.0.0.1:17800/api/work/read", // this computer
		"http://[::1]:17800/api/work/read",
		"http://[2606:4700::1111]:17800/api/work/read",
		"http://100.64.1.50:17800/api/work/read", // the tailnet, not that device
		"https://192.168.1.20:17801/api/work/read",
		"http://0.0.0.0:17801/api/work/read",
	} {
		if err := try("pcA", u); !errors.Is(err, errWorkAddr) {
			t.Errorf("%s: %v", u, err)
		}
	}
	if err := try("pcX", "http://192.168.1.20:17801/api/work/read"); !errors.Is(err, errWorkOff) {
		t.Errorf("an unpaired device: %v", err)
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("%d connections were opened", n)
	}

	// over Tailscale: its own node only
	w.lap.pairAgent(t, "ts1", "100.64.1.60", 17800, "out-ts1-0123456789abcdefghijklmnopqrstuv")
	if err := try("ts1", "http://100.64.1.60:17800/api/work/read"); err == nil || dials.Load() != 1 {
		t.Fatalf("its own address: %v, %d dials", err, dials.Load())
	}
	w.lap.setID("100.64.1.60", &auth.Identity{NodeID: "someone-else", Login: testLogin, UserID: 1})
	if err := try("ts1", "http://100.64.1.60:17800/api/work/read"); !errors.Is(err, errWorkAddr) || dials.Load() != 1 {
		t.Fatalf("another node at its address: %v, %d dials", err, dials.Load())
	}
}

// farRig is a computer that reaches one paired PC, ts1, over Tailscale only: straight, or through a relay.
type farRig struct {
	*env
	relay atomic.Bool
	reads atomic.Int64 // bytes of sound that arrived
}

const farIP, farTok = "100.64.1.60", "out-ts1-0123456789abcdefghijklmnopqrstuv"

func newFarRig(t *testing.T) *farRig {
	t.Helper()
	f := &farRig{}
	far := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ping" && r.Header.Get("Authorization") != "Bearer "+farTok {
			writeErr(rw, 401, "not paired")
			return
		}
		switch r.URL.Path {
		case "/api/ping":
			writeJSON(rw, 200, model.Ping{App: model.App, ID: "ts1", Name: "R"})
		case "/api/status":
			writeJSON(rw, 200, model.Status{ID: "ts1", Name: "R", Kind: "pc"})
		case workPath:
			writeJSON(rw, 200, workOffer{Allowed: true, Claude: true, MemFree: 8 << 30, Models: []workModel{{ID: "whisper-large", Ms: 100}}})
		case workPath + "/read":
			n, _ := io.Copy(io.Discard, r.Body)
			f.reads.Add(n)
			writeJSON(rw, 200, workReading{Text: "far away", Model: "whisper-large"})
		case jobsPath + "/runs/0123456789abcdef":
			writeJSON(rw, 200, map[string]any{"id": "0123456789abcdef", "name": "Tests", "state": "done", "output": "all pass"})
		default:
			writeErr(rw, 404, "not found")
		}
	}))
	t.Cleanup(far.Close)
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); host != farIP {
			return nil, errors.New("dialled " + addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, far.Listener.Addr().String())
	}
	old := workDial
	t.Cleanup(func() { workDial = old })
	workDial = dial
	status := func(context.Context) (*tailscale.Status, error) {
		return &tailscale.Status{BackendState: "Running", Self: tailscale.Node{IPv4: "100.64.1.1", IPs: []string{"100.64.1.1"}, Online: true, UserID: 1},
			Peers: []tailscale.Node{{ID: testNode(farIP), HostName: "r", OS: "windows", IPv4: farIP, IPs: []string{farIP}, Online: true, UserID: 1, Direct: !f.relay.Load()}}}, nil
	}
	f.env = newEnv(t, func(o *Options, r *registry.Options) {
		c := &http.Client{Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}
		o.Client, r.Client, r.Tailscale, o.Setup.TailscaleStatus = c, c, status, status
	})
	f.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
	f.pairAgent(t, "ts1", farIP, model.DefaultPort, farTok)
	f.reg.RefreshNow(context.Background())
	if d, ok := f.reg.Device("ts1"); !ok || !d.Online || d.Host != farIP {
		t.Fatalf("the helper isn't seen: %+v", d)
	}
	return f
}

// A PC that Tailscale reaches only through a relay does the work like any other, sound, words and a job's output: it's
// encrypted end to end that way too. Settings say that it goes through one, and stop when it doesn't.
func TestWorkThroughRelay(t *testing.T) {
	f := newFarRig(t)
	for _, relay := range []bool{true, false} {
		f.relay.Store(relay)
		f.reads.Store(0)
		p := f.srv.workLookAt(context.Background(), "ts1")
		if p.err != "" || p.via != "tailscale" || p.relay != relay {
			t.Fatalf("relay %v: %+v", relay, p)
		}
		for _, k := range workKindsOn {
			if r := f.req("PUT", "/api/work/local", local, "session", `{"where":{"`+k+`":""}}`); r.Code != 200 {
				t.Fatal(r.Code, r.Body)
			}
			if r := f.req("PUT", "/api/work/local", local, "session", `{"where":{"`+k+`":"ts1"}}`); r.Code != 200 {
				t.Fatalf("relay %v: choosing it for %s: %d %s", relay, k, r.Code, r.Body)
			}
		}
		var v struct{ Devices []workDeviceView }
		r := f.req("GET", "/api/work/local", local, "session", "")
		if json.Unmarshal(r.Body.Bytes(), &v) != nil || len(v.Devices) != 1 || v.Devices[0].Relay != relay || v.Devices[0].Why != "" || len(v.Devices[0].Can) != len(workKindsOn) {
			t.Fatalf("relay %v: %s", relay, r.Body)
		}
		out, err := f.srv.workRead(context.Background(), "ts1", "", "", config.WorkDictation, make([]float32, voice.Rate))
		if err != nil || out.Text != "far away" || f.reads.Load() != 2*voice.Rate {
			t.Fatalf("relay %v: %+v, %d bytes: %v", relay, out, f.reads.Load(), err)
		}
		var run runcmd.Run
		if err := f.srv.workDo(context.Background(), "GET", "ts1", jobsPath+"/runs/0123456789abcdef", "", nil, 1<<20, &run); err != nil || run.Name != "Tests" {
			t.Fatalf("relay %v: a job's output: %+v %v", relay, run, err)
		}
	}
	// Tailscale can't say: not called a relay, and still used
	f.srv.opt.Setup.TailscaleStatus = func(context.Context) (*tailscale.Status, error) { return nil, errors.New("no answer") }
	if p := f.srv.workLookAt(context.Background(), "ts1"); p.err != "" || p.relay {
		t.Fatalf("not known: %+v", p)
	}
}

// Sound through a relay may take longer before it's given up.
func TestWorkRelayWait(t *testing.T) {
	const n = 10 * voice.Rate
	p := workPeer{used: time.Now(), offer: workOffer{Models: []workModel{{ID: "whisper-large", Ms: 1000}}}}
	straight := workWait(p, config.WorkDictation, "whisper-large", n)
	p.relay = true
	if got := workWait(p, config.WorkDictation, "whisper-large", n); got <= straight || got > straight+5*time.Second {
		t.Fatalf("%s through a relay, %s straight", got, straight)
	}
}

// A helper that answers with a redirect: never followed.
func TestWorkRedirect(t *testing.T) {
	w := newWorkRig(t)
	w.use(config.WorkDictation)
	var hits atomic.Int32
	h := w.help.srv.alt.lan
	old := h.Handler
	h.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.Copy(io.Discard, r.Body)
		http.Redirect(rw, r, "http://8.8.8.8/steal", http.StatusTemporaryRedirect)
	})
	defer func() { h.Handler = old }()
	if _, err := w.lap.srv.workRead(context.Background(), "pcA", "", "", config.WorkDictation, make([]float32, voice.Rate)); err == nil {
		t.Fatal("a redirect was followed")
	}
	if hits.Load() != 1 {
		t.Fatalf("%d requests", hits.Load())
	}
}

// What the helper takes: 16-bit sound of at most a minute, known languages, few jobs at once, and nothing while it rests.
func TestWorkReadLimits(t *testing.T) {
	w := newWorkRig(t)
	w.use(config.WorkDictation)
	s := w.lap.srv
	post := func(path string, body []byte) error {
		return s.workDo(context.Background(), "POST", "pcA", path, "", body, workAnswer, nil)
	}
	for name, err := range map[string]error{
		"odd":      post(workPath+"/read", []byte("abc")),
		"empty":    post(workPath+"/read", []byte{}),
		"too long": post(workPath+"/read", make([]byte, workMaxSound+2)),
		"language": post(workPath+"/read?lang=xx-nope", make([]byte, 3200)),
	} {
		if e, ok := errors.AsType[workRefused](err); !ok || e.code/100 != 4 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := post(workPath+"/read?model=gpt-9&lang=hi-en", make([]byte, 3200)); err != nil {
		t.Errorf("an unknown model isn't the best one here: %v", err)
	}
	if _, err := w.help.srv.opt.Saver.Set(true, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := post(workPath+"/read", make([]byte, 3200)); err == nil {
		t.Error("read while Orbithread power saver is on there")
	}
}

// The offer: what the laptop's Settings list from.
func TestWorkOffer(t *testing.T) {
	w := newWorkRig(t)
	w.use()
	p := w.lap.srv.workLookAt(context.Background(), "pcA")
	if p.err != "" || p.via != "lan" || p.relay || len(p.offer.Models) != 2 || p.offer.Models[0].Ms != 900 || p.offer.MemAll != 16<<30 {
		t.Fatalf("offer %+v", p)
	}
	r := w.lap.req("GET", "/api/work/local", local, "session", "")
	var v struct {
		Devices []struct{ ID, Via string }
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &v) != nil || len(v.Devices) != 1 || v.Devices[0].ID != "pcA" {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := w.lap.viaReq(viaLAN, "GET", "/api/work/local", "192.168.1.20:1", "", ""); r.Code == 200 {
		t.Fatal("another device read these settings")
	}
	for _, body := range []string{`{"where":{"dictation":"nobody"}}`, `{"where":{"games":"pcA"}}`} {
		if r := w.lap.req("PUT", "/api/work/local", local, "session", body); r.Code != 400 {
			t.Errorf("%s: %d", body, r.Code)
		}
	}
	if settingForbidden("voice.work.dictation") != whyAccess {
		t.Error("a settings file may say where the sound goes")
	}
}
