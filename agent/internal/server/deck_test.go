// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/codingmode"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
)

const deckIP, deckPhone = "100.64.5.5", "100.64.5.5:40000"

// withFakeDeck: no Codex files of this machine, and a PC that can hear itself.
func withFakeDeck(t *testing.T) {
	t.Helper()
	b, c, h, k, u := deckBandsSupported, deckCodexLimits, deckHeartbeat, deckCheck, deckClaudeUsage
	t.Cleanup(func() { deckBandsSupported, deckCodexLimits, deckHeartbeat, deckCheck, deckClaudeUsage = b, c, h, k, u })
	deckClaudeUsage = func(time.Time) []deckLimits { return nil }
	deckBandsSupported = func() bool { return true }
	deckCodexLimits = func() *deckLimits { return nil }
}

func deckGet(t *testing.T, e *env, remote, tok string) deckView {
	t.Helper()
	w := e.req("GET", "/api/deck", remote, tok, "")
	var v deckView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Limits == nil {
		t.Fatalf("deck: %d %s", w.Code, w.Body)
	}
	return v
}

func TestDeckAuth(t *testing.T) {
	withFakeDeck(t)
	e := vaultEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", deckIP)
	if w := e.req("GET", "/api/deck", "100.64.9.9:1", "", ""); w.Code != 401 && w.Code != 403 {
		t.Errorf("unpaired: %d", w.Code)
	}
	if w := e.req("GET", "/api/deck/bands", "100.64.9.9:1", "", ""); w.Code != 401 && w.Code != 403 {
		t.Errorf("unpaired bands: %d", w.Code)
	}
	if v := deckGet(t, e, deckPhone, tok); !v.Bands || len(v.Limits) != 0 || v.Working != 0 {
		t.Errorf("paired: %+v", v)
	}
	if w := e.req("GET", "/api/deck", deckPhone, tok, ""); !strings.Contains(w.Body.String(), `"limits":[]`) {
		t.Errorf("nothing known: %s", w.Body)
	}
	if v := deckGet(t, e, local, testKey); !v.Bands {
		t.Errorf("the dashboard: %+v", v)
	}
	e.setPerm("android-1", auth.PermMedia, auth.Ask)
	if v := deckGet(t, e, deckPhone, tok); v.Bands {
		t.Error("bands offered without the media permission")
	}
	for _, d := range []auth.Decision{auth.Ask, auth.Deny} { // "ask" never brings up a question for a launcher
		e.setPerm("android-1", auth.PermMedia, d)
		e.setPerm("android-1", auth.PermNotify, d)
		if a, b := e.req("GET", "/api/deck", deckPhone, tok, ""), e.req("GET", "/api/deck/bands", deckPhone, tok, ""); a.Code != 403 || b.Code != 403 {
			t.Errorf("%v: %d %d", d, a.Code, b.Code)
		}
	}
	if w := e.req("POST", "/api/x/v1/agent/limits", deckPhone, tok, `{"windows":{}}`); w.Code == 200 {
		t.Error("a phone told limits")
	}
	if w := e.xreq("POST", "/api/x/v1/agent/limits", "", `{"windows":{}}`); w.Code != 401 {
		t.Errorf("limits without a token: %d", w.Code)
	}
}

func TestDeckClaudeLimits(t *testing.T) {
	withFakeDeck(t)
	var mu sync.Mutex
	now := time.Unix(1797300000, 0)
	e := vaultEnv(t, func(o *Options) { o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now } })
	tok, phone := connectAgent(t, e), e.pair(t, "android-1", "phone", deckIP)
	post := func(body string) {
		t.Helper()
		if w := e.xreq("POST", "/api/x/v1/agent/limits", tok, body); w.Code != 200 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	show := func() string {
		t.Helper()
		b, _ := json.Marshal(deckGet(t, e, deckPhone, phone).Limits)
		return string(b)
	}
	post(`{"windows":{"five_hour":{"used":61.6,"resetsAt":1797307800},"seven_day":{"used":81,"resetsAt":1797700000}}}`)
	want := `[{"agent":"claude","name":"Claude Code","at":1797300000,"windows":[{"id":"5h","label":"5 hours","used":62,"resetsAt":1797307800},{"id":"week","label":"Week","used":81,"resetsAt":1797700000}]}]`
	if got := show(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// an idle session's old numbers, nonsense, and other keys change nothing
	for _, b := range []string{
		`{"windows":{"five_hour":{"used":10,"resetsAt":1797307800}}}`,
		`{"windows":{"five_hour":{"used":99,"resetsAt":1797304000}}}`,
		`{"windows":{"five_hour":{"used":-4,"resetsAt":1797307800}}}`,
		`{"windows":{"five_hour":{"used":70,"resetsAt":1799999999}}}`,
		`{"windows":{"one_day":{"used":70,"resetsAt":1797307800}}}`, `{}`,
	} {
		post(b)
		if got := show(); got != want {
			t.Fatalf("%s: %s", b, got)
		}
	}
	post(`{"windows":{"five_hour":{"used":64,"resetsAt":1797307800}}}`) // the week absent: it stays
	if got := show(); !strings.Contains(got, `"used":64`) || !strings.Contains(got, `"used":81`) {
		t.Fatalf("one window: %s", got)
	}
	mu.Lock()
	now = time.Unix(1797307801, 0)
	mu.Unlock()
	if got := show(); strings.Contains(got, `"5h"`) || !strings.Contains(got, `"week"`) {
		t.Fatalf("a window that is over: %s", got)
	}
	post(`{"windows":{"five_hour":{"used":3,"resetsAt":1797325000}}}`)
	if got := show(); !strings.Contains(got, `"used":3`) {
		t.Fatalf("the next window: %s", got)
	}
	mu.Lock()
	now = time.Unix(1797800000, 0)
	mu.Unlock()
	if got := show(); got != `[]` {
		t.Fatalf("all over: %s", got)
	}
	if w := e.xreq("POST", "/api/x/v1/agent/limits", tok, `nope`); w.Code != 400 {
		t.Errorf("not JSON: %d", w.Code)
	}
	// an agent on another machine has no word in this PC's limits
	ra := raAdd(t, e, true, true)
	if w := e.req("POST", "/api/x/v1/agent/limits", raRemote, ra, `{"windows":{}}`); w.Code == 200 {
		t.Error("an agent machine told limits")
	}
}

// Claude Code's last numbers outlive a restart of Orbit: the next session may be hours away.
func TestDeckClaudeLimitsKept(t *testing.T) {
	withFakeDeck(t)
	path := filepath.Join(t.TempDir(), "deck-claude.json")
	old := deckClaudeFile
	t.Cleanup(func() { deckClaudeFile = old })
	deckClaudeFile = func() string { return path }
	now := func() time.Time { return time.Unix(1797300000, 0) }
	e := vaultEnv(t, func(o *Options) { o.Now = now })
	tok := connectAgent(t, e)
	if w := e.xreq("POST", "/api/x/v1/agent/limits", tok, `{"windows":{"five_hour":{"used":40,"resetsAt":1797307800}}}`); w.Code != 200 {
		t.Fatalf("post: %d", w.Code)
	}
	again := vaultEnv(t, func(o *Options) { o.Now = now })
	phone := again.pair(t, "android-1", "phone", deckIP)
	if l := deckGet(t, again, deckPhone, phone).Limits; len(l) != 1 || l[0].Windows[0].Used != 40 {
		t.Fatalf("after a restart: %+v", l)
	}
	os.WriteFile(path, []byte(`{"agent":"other","windows":[{"id":"5h","used":9,"resetsAt":1797307800}]}`), 0o600)
	third := vaultEnv(t, func(o *Options) { o.Now = now })
	if l := deckGet(t, third, deckPhone, third.pair(t, "android-1", "phone", deckIP)).Limits; len(l) != 0 {
		t.Fatalf("a strange file: %+v", l)
	}
}

func codexLine(at, rates string) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":{"secret":"text"},"rate_limits":` + rates + `}}` + "\n"
}

func TestCodexLimits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	write := func(day, name, body string, age time.Duration) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(day), name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		os.Chtimes(p, at, at)
	}
	if l := readCodexLimits(filepath.Join(dir, "none")); l != nil {
		t.Fatalf("no folder: %+v", l)
	}
	write("2026/12/01", "a.jsonl", codexLine("2026-12-01T10:00:00Z", `{"primary":{"used_percent":99,"window_minutes":300,"resets_at":1797000000},"secondary":null}`), 3*time.Hour)
	write("2026/12/14", "b.jsonl", codexLine("2026-12-14T10:00:00Z", `{"primary":{"used_percent":5,"window_minutes":300,"resets_at":1797300001}}`)+
		codexLine("2026-12-14T11:00:00Z", `{"limit_id":"codex","primary":{"used_percent":10.4,"window_minutes":43200,"resets_at":1797368896},"secondary":{"used_percent":55.5,"window_minutes":10080,"resets_at":1797400000}}`)+
		codexLine("2026-12-14T12:00:00Z", `{"limit_id":"codex_mini","primary":{"used_percent":77,"window_minutes":300,"resets_at":1797300001}}`)+
		codexLine("2026-12-14T12:00:01Z", `null`)+
		`{"timestamp":"2026-12-14T12:01:00Z","type":"response_item","payload":{"type":"message","text":"\"rate_limits\""}}`+"\n{broken \"rate_limits\"", time.Hour)
	write("2026/12/14", "c.jsonl", "{}\n", time.Minute) // a new session without numbers
	l := readCodexLimits(dir)
	b, _ := json.Marshal(l)
	want := fmt.Sprintf(`{"agent":"codex","name":"Codex","at":%d,"windows":[{"id":"primary","label":"Month","used":10,"resetsAt":1797368896},{"id":"secondary","label":"Week","used":56,"resetsAt":1797400000}]}`,
		time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC).Unix())
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	// an old session taken up again is the newest file, in an old folder; only its tail is read
	write("2026/12/01", "a.jsonl", strings.Repeat("x", codexTail)+"\n"+codexLine("2026-12-15T10:00:00Z", `{"primary":{"used_percent":12,"window_minutes":300,"resets_at":1797500000}}`), 0)
	if l := readCodexLimits(dir); l == nil || l.Windows[0].Used != 12 || l.Windows[0].Label != "5 hours" {
		t.Fatalf("resumed: %+v", l)
	}
	// archived since, and written before the other: the newest numbers count, wherever they are
	write("../archived_sessions", "d.jsonl", codexLine("2026-12-15T11:00:00Z", `{"primary":{"used_percent":6,"window_minutes":10080,"resets_at":1797600000}}`), time.Minute)
	if l := readCodexLimits(dir); l == nil || l.Windows[0].Used != 6 {
		t.Fatalf("archived: %+v", l)
	}
	for m, want := range map[int64]string{300: "5 hours", 60: "1 hour", 1440: "Day", 10080: "Week", 43200: "Month", 44640: "Month", 4320: "3 days", 90: "90 minutes", 0: "Limit"} {
		if got := windowLabel(m); got != want {
			t.Errorf("%d minutes: %q, want %q", m, got, want)
		}
	}
}

func TestDeckClaudeAccounts(t *testing.T) {
	withFakeDeck(t)
	now := time.Unix(1797300000, 0)
	e := vaultEnv(t, func(o *Options) { o.Now = func() time.Time { return now } })
	runs, answer := 0, []deckLimits{
		claudeLimits("/home/u/.claude-personal", []claudecode.UsageWindow{{ID: "week", Label: "Week", Used: 27, Resets: now.Add(time.Hour)}}, now),
		claudeLimits("/home/u/.claude-team", []claudecode.UsageWindow{{ID: "week", Label: "Week", Used: 32, Resets: now.Add(2 * time.Hour)}}, now)}
	deckClaudeUsage = func(time.Time) []deckLimits { runs++; return answer }
	for range 2 { // the first look waits for Claude Code, the next ones don't ask again
		if l := deckGet(t, e, local, testKey).Limits; len(l) != 2 || l[0].Agent != "claude-personal" || l[1].Name != "Claude team" || l[1].Windows[0].Used != 32 {
			t.Fatalf("%+v", l)
		}
	}
	if runs != 1 {
		t.Errorf("asked %d times", runs)
	}
	now, answer = now.Add(90*time.Minute), nil // Claude Code can't say: what it said stays while it is true
	deckGet(t, e, local, testKey)
	if l := deckGet(t, e, local, testKey).Limits; len(l) != 1 || l[0].Agent != "claude-team" {
		t.Errorf("later: %+v", l)
	}
}

func TestDeckCodexCachedAndExpired(t *testing.T) {
	withFakeDeck(t)
	now := time.Unix(1797300000, 0)
	e := vaultEnv(t, func(o *Options) { o.Now = func() time.Time { return now } })
	reads := 0
	deckCodexLimits = func() *deckLimits {
		reads++
		return &deckLimits{Agent: "codex", Name: "Codex", At: 1797290000, Windows: []deckWindow{
			{ID: "primary", Label: "5 hours", Used: 9, ResetsAt: 1797299999}, {ID: "secondary", Label: "Week", Used: 10, ResetsAt: 1797300010}}}
	}
	for range 3 {
		if v := deckGet(t, e, local, testKey); len(v.Limits) != 1 || len(v.Limits[0].Windows) != 1 || v.Limits[0].Windows[0].ID != "secondary" {
			t.Fatalf("%+v", v)
		}
	}
	if reads != 1 {
		t.Errorf("read %d times", reads)
	}
	now = now.Add(deckCodexEvery)
	if v := deckGet(t, e, local, testKey); len(v.Limits) != 0 || reads != 2 {
		t.Errorf("after the reset: %+v, %d reads", v, reads)
	}
}

func TestDeckWorking(t *testing.T) {
	withFakeDeck(t)
	liveCards(t)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	var fake *codingFake
	e := vaultEnv(t, func(o *Options) {
		o.Now = func() time.Time { return now }
		eng, f := newCodingFake(t, t.TempDir())
		o.Coding, fake = eng, f
	})
	h := hookEnv{env: e, tok: connectAgent(t, e)}
	working := func() int { t.Helper(); return deckGet(t, e, local, testKey).Working }

	// no hook ever spoke: the agents' processes, a child of one not counted twice
	fake.mu.Lock()
	fake.procs = []codingmode.Proc{{PID: 10, PPID: 2, Name: "claude.exe"}, {PID: 11, PPID: 10, Name: "claude.exe"}, {PID: 12, PPID: 2, Name: "codex.exe"}, {PID: 13, PPID: 2, Name: "notepad.exe"}}
	fake.mu.Unlock()
	if n := working(); n != 2 {
		t.Fatalf("processes: %d", n)
	}
	// the hooks know better
	h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"s1"}`)
	h.hook(t, `{"event":"start","agent":"Claude Code","session":"s2"}`)
	h.hook(t, `{"event":"prompt","agent":"Codex","session":"s3"}`)
	if n := working(); n != 2 {
		t.Fatalf("two at work, one idle: %d", n)
	}
	h.hook(t, `{"event":"stop","agent":"Codex","session":"s3"}`)
	if n := working(); n != 1 {
		t.Fatalf("one finished: %d", n)
	}
	// another machine's sessions aren't this PC's
	ra := raAdd(t, e, true, true)
	if w := e.req("POST", "/api/x/v1/agent/hook", raRemote, ra, `{"event":"prompt","agent":"Claude Code","session":"far"}`); w.Code != 200 {
		t.Fatalf("remote hook: %d %s", w.Code, w.Body)
	}
	if n := working(); n != 1 {
		t.Fatalf("with one on another machine: %d", n)
	}
	// killed without a word
	now = now.Add(deckWorkingFor + time.Second)
	if n := working(); n != 0 {
		t.Fatalf("stale: %d", n)
	}
	h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"s1"}`)
	if n := working(); n != 1 {
		t.Fatalf("back: %d", n)
	}
	// the AI agents feature off
	if w := e.req("PUT", "/api/features", local, testKey, `{"id":"agents","on":false}`); w.Code != 200 {
		t.Fatalf("features: %d %s", w.Code, w.Body)
	}
	if n := working(); n != 0 {
		t.Fatalf("feature off: %d", n)
	}
}

// deckRec is a ResponseRecorder that may be read while the handler writes.
type deckRec struct {
	mu sync.Mutex
	*httptest.ResponseRecorder
}

func (r *deckRec) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ResponseRecorder.Write(b)
}
func (r *deckRec) WriteHeader(c int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ResponseRecorder.WriteHeader(c)
}
func (r *deckRec) Flush() {}
func (r *deckRec) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Body.String()
}

// openBands reads the stream as a paired phone until stop.
func openBands(e *env, tok string) (rec *deckRec, stop func(), done chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", "http://127.0.0.1:47800/api/deck/bands", nil).WithContext(ctx)
	r.RemoteAddr = deckPhone
	r.Header.Set("Authorization", "Bearer "+tok)
	rec, done = &deckRec{ResponseRecorder: httptest.NewRecorder()}, make(chan struct{})
	go func() { e.srv.Handler().ServeHTTP(rec, r); close(done) }()
	return rec, func() { cancel(); <-done }, done
}

type countedStream struct {
	audio.Stream
	stop func()
}

func (c countedStream) Stop() { c.stop(); c.Stream.Stop() }

type fakeSoundStream struct {
	once sync.Once
	done chan struct{}
}

func (f *fakeSoundStream) Stop()                 { f.once.Do(func() { close(f.done) }) }
func (f *fakeSoundStream) Done() <-chan struct{} { return f.done }

// withFakeSound stands in for the loopback (a 128 BPM kick, fed as fast as it's taken) and a player that plays.
func withFakeSound(t *testing.T) {
	t.Helper()
	lb, we, mn := soundLoopback, soundWatchEvery, mediaNow
	t.Cleanup(func() { soundLoopback, soundWatchEvery, mediaNow = lb, we, mn })
	soundLoopback = func(on func([]byte)) (audio.Stream, error) {
		st := &fakeSoundStream{done: make(chan struct{})}
		go func() {
			const n = 960 // 20 ms of 48 kHz stereo
			pos := 0
			for {
				select {
				case <-st.done:
					return
				default:
				}
				b := make([]byte, n*4)
				for i := 0; i < n; i++ {
					tt := float64(pos) / 48000
					ph := math.Mod(tt, 60.0/128)
					v := 0.8*math.Exp(-ph*25)*math.Sin(2*math.Pi*55*ph) + 0.1*math.Sin(2*math.Pi*110*tt)
					x := int16(v * 32767)
					b[i*4], b[i*4+1], b[i*4+2], b[i*4+3] = byte(x), byte(x>>8), byte(x), byte(x>>8)
					pos++
				}
				on(b)
				time.Sleep(2 * time.Millisecond)
			}
		}()
		return st, nil
	}
	soundWatchEvery = 20 * time.Millisecond
	mediaNow = func(string) (*platform.MediaInfo, error) {
		return &platform.MediaInfo{App: "Spotify", Title: "Strobe", Artist: "deadmau5", State: "playing"}, nil
	}
}

func waitTrue(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func TestDeckBands(t *testing.T) {
	withFakeSound(t)
	withFakeDeck(t)
	deckCheck = 20 * time.Millisecond
	inner := soundLoopback
	var starts, stops atomic.Int32
	soundLoopback = func(on func([]byte)) (audio.Stream, error) {
		st, err := inner(on)
		starts.Add(1)
		return countedStream{st, sync.OnceFunc(func() { stops.Add(1) })}, err
	}
	e := vaultEnv(t, nil)
	t.Cleanup(e.srv.soundStopped)
	tok := e.pair(t, "android-1", "phone", deckIP)
	time.Sleep(60 * time.Millisecond)
	if starts.Load() != 0 {
		t.Fatal("listening though nobody reads")
	}

	// two readers, one loopback
	a, stopA, _ := openBands(e, tok)
	waitTrue(t, "frames", func() bool { return strings.Count(a.text(), "data: ") >= 5 })
	b, stopB, _ := openBands(e, tok)
	waitTrue(t, "frames for the second", func() bool { return strings.Contains(b.text(), "data: ") })
	if starts.Load() != 1 || stops.Load() != 0 {
		t.Fatalf("two readers: %d starts, %d stops", starts.Load(), stops.Load())
	}
	if w := e.req("GET", "/api/deck/bands", deckPhone, tok, ""); w.Code != 429 {
		t.Errorf("a third stream of one phone: %d", w.Code)
	}
	if ct := a.Result().Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
	for _, ev := range strings.Split(strings.TrimSpace(a.text()), "\n\n") {
		if ev != ": hb" && !regexp.MustCompile(`^data: [0-9a-f]{32}$`).MatchString(ev) {
			t.Fatalf("event %q", ev)
		}
	}
	// at most 15 a second
	n, at := strings.Count(a.text(), "data: "), time.Now()
	time.Sleep(time.Second)
	if got := strings.Count(a.text(), "data: ") - n; float64(got) > 15*time.Since(at).Seconds()+2 {
		t.Errorf("%d frames in %v", got, time.Since(at))
	}

	// the readers go: the loopback ends
	stopA()
	stopB()
	waitTrue(t, "the loopback to stop", func() bool { return stops.Load() == 1 })

	// a reader again: again; the permission taken away ends its stream, and the loopback
	c, _, done := openBands(e, tok)
	waitTrue(t, "frames again", func() bool { return strings.Contains(c.text(), "data: ") })
	if starts.Load() != 2 {
		t.Fatalf("starts %d", starts.Load())
	}
	e.setPerm("android-1", auth.PermMedia, auth.Deny)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still streaming without the permission")
	}
	waitTrue(t, "the loopback to stop again", func() bool { return stops.Load() == 2 })
}

func TestDeckBandsQuietAndRefused(t *testing.T) {
	withFakeSound(t)
	withFakeDeck(t)
	var starts atomic.Int32
	soundLoopback = func(func([]byte)) (audio.Stream, error) { // plays, but not a sound
		starts.Add(1)
		return countedStream{&fakeSoundStream{done: make(chan struct{})}, func() {}}, nil
	}
	deckHeartbeat = 20 * time.Millisecond
	e := vaultEnv(t, nil)
	t.Cleanup(e.srv.soundStopped)
	tok := e.pair(t, "android-1", "phone", deckIP)
	a, stop, _ := openBands(e, tok)
	waitTrue(t, "heartbeats", func() bool { return strings.Count(a.text(), ": hb\n\n") >= 3 })
	stop()
	if strings.Contains(a.text(), "data:") {
		t.Errorf("frames of silence: %s", a.text())
	}
	e.srv.soundStopped()
	n := starts.Load()
	if _, err := e.srv.setOrbitSaver(true, orbitsaver.WhyHand); err != nil {
		t.Fatal(err)
	}
	if w := e.req("GET", "/api/deck/bands", deckPhone, tok, ""); w.Code != 503 {
		t.Errorf("power saver: %d", w.Code)
	}
	if v := deckGet(t, e, deckPhone, tok); v.Bands {
		t.Error("bands offered in power saver")
	}
	if _, err := e.srv.setOrbitSaver(false, orbitsaver.WhyHand); err != nil {
		t.Fatal(err)
	}
	deckBandsSupported = func() bool { return false }
	if w := e.req("GET", "/api/deck/bands", deckPhone, tok, ""); w.Code != 404 {
		t.Errorf("unsupported: %d", w.Code)
	}
	if v := deckGet(t, e, deckPhone, tok); v.Bands {
		t.Error("bands offered where there are none")
	}
	if starts.Load() != n {
		t.Error("a refused stream listened")
	}
}
