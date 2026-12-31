// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/voice"
)

func TestWorkEstimate(t *testing.T) {
	base := workOffer{Models: []workModel{{ID: "whisper-large", Ms: 1000}}, CPU: 0, MemFree: 16 << 30}
	est := func(f func(*workOffer)) float64 {
		o := base
		f(&o)
		return workEstimate(o, "whisper-turbo", true, 5*time.Millisecond)
	}
	idle := est(func(*workOffer) {})
	for name, f := range map[string]func(*workOffer){
		"a slower model": func(o *workOffer) { o.Models = []workModel{{ID: "whisper-large", Ms: 2000}} },
		"not measured":   func(o *workOffer) { o.Models = []workModel{{ID: "whisper-large"}} },
		"a busy one":     func(o *workOffer) { o.CPU = 0.6 },
		"a job there":    func(o *workOffer) { o.Jobs = 1 },
		"little memory":  func(o *workOffer) { o.MemFree = 2 << 30 },
		"on battery":     func(o *workOffer) { o.Battery = &workPower{Level: 80} },
		"slower the way": func(o *workOffer) {},
		"the chosen model": func(o *workOffer) { // what it reads with counts, not its quickest
			o.Models = []workModel{{ID: "whisper-large", Ms: 1000}, {ID: "whisper-turbo", Ms: 1500}}
		},
	} {
		got := est(f)
		if name == "slower the way" {
			got = workEstimate(base, "", true, 200*time.Millisecond)
		}
		if got <= idle {
			t.Errorf("%s: %.0f, idle %.0f", name, got, idle)
		}
	}
	if got := est(func(o *workOffer) { o.Battery = &workPower{Level: 5, Plugged: true} }); got != idle {
		t.Errorf("plugged in: %.0f", got)
	}
	for name, f := range map[string]func(*workOffer){
		"low battery":  func(o *workOffer) { o.Battery = &workPower{Level: 10} },
		"no memory":    func(o *workOffer) { o.MemFree = 200 << 20 },
		"no model":     func(o *workOffer) { o.Models = nil },
		"only a light": func(o *workOffer) { o.Models = []workModel{{ID: config.SpeechLight, Ms: 100}} },
	} {
		if got := est(f); got != 0 {
			t.Errorf("%s: %.0f", name, got)
		}
	}
}

// Automatic follows the devices: the order by hand first, then the quickest now, none that is off, out, low or failed;
// and this computer itself when it's quick.
func TestWorkAutomatic(t *testing.T) {
	w := newWorkRig(t)
	s := w.lap.srv
	w.use(config.WorkDictation)
	w.lap.pairAgent(t, "pcC", "100.64.1.61", 17800, "out-pcC-0123456789abcdefghijklmnopqrstuv")
	w.lap.cfg.Update(func(c *config.Config) error {
		c.Voice.Dictation.Speech, c.Voice.Meeting.Speech = "whisper-turbo", "whisper-turbo"
		return nil
	})
	put := func(body string, code int) {
		t.Helper()
		if r := w.lap.req("PUT", "/api/work/local", local, "session", body); r.Code != code {
			t.Fatalf("%s: %d %s", body, r.Code, r.Body)
		}
	}
	put(`{"where":{"dictation":"auto"}}`, 200)
	put(`{"order":["nobody"]}`, 400)
	a := s.workAsks()
	peer := func(id string, ms int, f func(*workPeer)) {
		p := &workPeer{at: time.Now(), via: "lan", rtt: time.Millisecond, offer: workOffer{Allowed: true, MemFree: 8 << 30, Models: []workModel{{ID: "whisper-large", Ms: ms}}}}
		if f != nil {
			f(p)
		}
		a.mu.Lock()
		a.peers[id] = p
		a.mu.Unlock()
	}
	off := map[string]bool{}
	oldOn := workOnline
	t.Cleanup(func() { workOnline = oldOn })
	workOnline = func(_ *Server, id string) bool { return !off[id] }
	here := func(ms int, b *workPower) {
		a.mu.Lock()
		a.here = &workOffer{MemFree: 8 << 30, Battery: b, Models: []workModel{{ID: "whisper-turbo", Ms: ms}}}
		a.mu.Unlock()
		st := s.work()
		st.mu.Lock()
		st.speeds()["whisper-turbo"] = ms
		st.mu.Unlock()
	}
	want := func(what string, kind string, ids ...string) {
		t.Helper()
		if got := s.workAuto(kind); !slices.Equal(got, ids) {
			t.Errorf("%s: %v, want %v", what, got, ids)
		}
	}
	slow := 5000
	here(slow, nil)
	peer("pcA", 900, nil)
	peer("pcC", 400, nil)
	want("the quicker first", config.WorkDictation, "pcC", "pcA")
	peer("pcC", 400, func(p *workPeer) { p.offer.CPU = 0.95 })
	want("it got busy", config.WorkDictation, "pcA", "pcC")
	peer("pcC", 400, func(p *workPeer) { p.offer.Battery = &workPower{Level: 12} })
	want("its battery is low", config.WorkDictation, "pcA")
	peer("pcC", 400, func(p *workPeer) { p.down = time.Now().Add(time.Minute) })
	want("it failed", config.WorkDictation, "pcA")
	peer("pcC", 400, func(p *workPeer) { p.at = time.Now().Add(-time.Hour) })
	want("nothing heard of it", config.WorkDictation, "pcA")
	peer("pcC", 400, func(p *workPeer) { p.offer.Allowed = false })
	want("not allowed there", config.WorkDictation, "pcA")
	peer("pcC", 400, nil)
	off["pcC"] = true
	want("it's off", config.WorkDictation, "pcA")
	off["pcC"] = false
	put(`{"order":["pcA"]}`, 200)
	want("put first by hand", config.WorkDictation, "pcA", "pcC")
	put(`{"order":[],"out":["pcC"]}`, 200)
	want("left out", config.WorkDictation, "pcA")
	put(`{"out":[]}`, 200)

	relay := func(p *workPeer) { p.via, p.relay = "tailscale", true }
	peer("pcC", 400, relay)
	want("sound takes longer through a relay: the one reached straight first", config.WorkDictation, "pcA", "pcC")
	peer("pcA", 4000, nil)
	want("much quicker, relay and all", config.WorkDictation, "pcC", "pcA")
	peer("pcA", 400, nil)
	peer("pcC", 300, relay)
	w.lap.cfg.Update(func(c *config.Config) error { c.Voice.Work.Out = []string{"pcA"}; return nil })
	want("only through a relay", config.WorkDictation, "pcC")
	want("a meeting, only through a relay", config.WorkMeetings, "pcC")
	here(1600, nil)
	peer("pcC", 700, relay)
	want("no quicker for the relay", config.WorkDictation)
	want("a meeting, no quicker for the relay", config.WorkMeetings)
	here(slow, nil)
	w.lap.cfg.Update(func(c *config.Config) error { c.Voice.Work.Out = nil; return nil })
	peer("pcA", 900, nil)
	peer("pcC", 400, nil)

	here(900, nil)
	want("this one is quick", config.WorkDictation)
	here(900, &workPower{Level: 10})
	want("this one is quick, its battery low", config.WorkDictation, "pcC", "pcA")
	here(300, nil)
	want("a meeting, quicker here", config.WorkMeetings)
	here(900, nil)
	want("a meeting, quicker there", config.WorkMeetings, "pcC", "pcA")
	here(300, &workPower{Level: 90})
	want("a meeting on battery", config.WorkMeetings, "pcC", "pcA")
	w.lap.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.Speech = config.SpeechLight; return nil })
	here(0, nil)
	want("only the light model here", config.WorkDictation, "pcC", "pcA")
}

// With Automatic a dictation goes to the best device, and on to the next when that one fails.
func TestWorkAutomaticDictation(t *testing.T) {
	w := newWorkRig(t)
	w.use()
	if r := w.lap.req("PUT", "/api/work/local", local, "session", `{"where":{"dictation":"auto"}}`); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	w.lap.pairAgent(t, "pcC", "100.64.1.61", 17800, "out-pcC-0123456789abcdefghijklmnopqrstuv")
	w.lap.srv.workLookAll(context.Background())
	oldOn := workOnline
	t.Cleanup(func() { workOnline = oldOn })
	workOnline = func(*Server, string) bool { return true }
	oldDial := workDial
	t.Cleanup(func() { workDial = oldDial })
	workDial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("unreachable") }
	a := w.lap.srv.workAsks()
	a.mu.Lock() // it looked strongest a moment ago, and is gone
	a.peers["pcC"] = &workPeer{at: time.Now(), via: "tailscale", offer: workOffer{Allowed: true, MemFree: 8 << 30, Models: []workModel{{ID: "whisper-large", Ms: 10}}}}
	a.mu.Unlock()
	if got := w.lap.srv.workAuto(config.WorkDictation); !slices.Equal(got, []string{"pcC", "pcA"}) {
		t.Fatalf("ranked %v", got)
	}
	w.hold(1, 1)
	w.done()
	if got := w.text(); got != "Hello world. via-whisper-large " {
		t.Fatalf("typed %q\n%s", got, w.logged())
	}
	if l := w.last(config.WorkDictation); l.Device != "pcA" {
		t.Fatalf("last %+v", l)
	}
}

// One or two missed checks don't end a reading; three in a row do, and a refusal does at once.
func TestWorkAlive(t *testing.T) {
	w := newWorkRig(t)
	w.use(config.WorkDictation)
	var n, miss atomic.Int32
	run := func(limit time.Duration) (error, time.Duration) {
		ctx, stop := context.WithCancelCause(context.Background())
		defer stop(nil)
		tctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		t0 := time.Now()
		w.lap.srv.workAlive(tctx, "pcA", stop)
		return context.Cause(ctx), time.Since(t0)
	}
	oldAsk := workBeatAsk
	t.Cleanup(func() { workBeatAsk = oldAsk })
	workBeatAsk = func(s *Server, ctx context.Context, id string) (workOffer, error) {
		if i := n.Add(1); miss.Load() < 0 && i%3 == 0 || miss.Load() == 0 {
			return oldAsk(s, ctx, id)
		}
		return workOffer{}, context.DeadlineExceeded
	}
	miss.Store(-1) // two misses, then an answer, again and again
	if err, _ := run(7500 * time.Millisecond); err != nil {
		t.Fatalf("two misses ended it: %v", err)
	}
	miss.Store(1)
	n.Store(0)
	if err, _ := run(10 * time.Second); err != errWorkSilent || n.Load() != workMisses {
		t.Fatalf("silent: %v after %d", err, n.Load())
	}
	miss.Store(0)
	w.help.setPerm("pcB", auth.PermWork, auth.Deny)
	if err, took := run(5 * time.Second); err == nil || took > 2500*time.Millisecond {
		t.Fatalf("refused: %v after %s", err, took)
	} else if _, ok := err.(workRefused); !ok {
		t.Fatalf("refused: %v", err)
	}
}

// Choosing a trust level never turns heavy work on, not even "ask about everything".
func TestWorkTrustLevel(t *testing.T) {
	w := newWorkRig(t)
	for _, level := range []string{"ask", "full", "control", "ask"} {
		if r := w.help.req("PATCH", "/api/paired/pcB", local, "session", `{"trust":"`+level+`"}`); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"trust":"`+level+`"`) {
			t.Fatalf("%s: %d %s", level, r.Code, r.Body)
		}
		if d, _ := w.help.cfg.Get().Device("pcB"); d.Perms[auth.PermWork] != auth.Deny {
			t.Errorf("%s: heavy work is %s", level, d.Perms[auth.PermWork])
		}
		if _, err := w.lap.srv.workRead(context.Background(), "pcA", "", "", config.WorkDictation, make([]float32, voice.Rate)); err == nil {
			t.Errorf("%s: the helper read", level)
		}
	}
}
