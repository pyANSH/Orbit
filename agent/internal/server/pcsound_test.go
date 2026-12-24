// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/model"
)

const soundPCIP = "100.64.1.20"

func tone10ms() []byte {
	var tone []byte
	for range 480 {
		tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
		tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
	}
	return tone
}

// Another of the owner's PCs gets what this PC plays; a phone doesn't on this route, and a PC whose sound plays
// here doesn't either (the two would feed each other).
func TestPCListenStream(t *testing.T) {
	e := newLinkEnv(t)
	tok := e.pair(t, "pc2", "pc", soundPCIP)
	get := func(token, ip string) *http.Request {
		r := httptest.NewRequest("GET", "http://100.64.0.1:47800/api/pc/listen?mute=1", nil)
		r.RemoteAddr = ip + ":50000"
		r.Header.Set("Authorization", "Bearer "+token)
		return r
	}
	if w := e.req("GET", "/api/pc/listen", phoneIP+":50000", e.tok, ""); w.Code != http.StatusForbidden {
		t.Fatalf("a phone on the PC route: %d", w.Code)
	}

	rec := &syncRec{hdr: http.Header{}}
	done := make(chan struct{})
	go func() {
		e.srv.Handler().ServeHTTP(rec, get(tok, soundPCIP))
		close(done)
	}()
	running := func() bool { _, on := e.srv.plink().running("pc2", linkPCListen); return on }
	waitUntil(t, func() bool { return running() && len(rec.bytes()) > 0 })
	if ct := rec.Header().Get("Content-Type"); ct != "audio/L16; rate=48000; channels=2" {
		t.Fatalf("content type %q", ct)
	}
	if got := e.srv.listeningNames(); len(got) != 0 {
		t.Fatalf("a PC playing this PC's sound is on the banner: %v", got)
	}
	e.lastLoop().onPCM(tone10ms())
	waitUntil(t, func() bool { return bytes.Contains(rec.bytes(), []byte{0x20, 0x4e, 0x20, 0x4e}) })

	// This PC is told to play that PC's sound: the stream the other way ends, and a new one is refused.
	if _, err := e.cfg.Update(func(c *config.Config) error { c.ShareMouse.Sound = []string{"pc2"}; return nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream still runs")
	}
	if n := len(rec.bytes()); n%1920 != 0 {
		t.Fatalf("%d bytes is not whole packets", n)
	}
	if w := e.req("GET", "/api/pc/listen", soundPCIP+":50000", tok, ""); w.Code != http.StatusConflict {
		t.Fatalf("both ways at once: %d", w.Code)
	}
}

// The listening side plays what arrives, whole frames only, and says how the stream ended.
func TestPCSoundPlay(t *testing.T) {
	e := newLinkEnv(t)
	status := http.StatusOK
	stop := make(chan struct{})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/pc/listen" || r.URL.Query().Get("mute") != "1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "audio/L16; rate=48000; channels=2")
		w.WriteHeader(http.StatusOK)
		b := tone10ms()
		w.Write(b[:1001]) // a frame split between writes
		w.(http.Flusher).Flush()
		w.Write(b[1001:])
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer src.Close()
	host, port, _ := net.SplitHostPort(src.Listener.Addr().String())
	pn, _ := strconv.Atoi(port)
	dev := model.Device{ID: "pc2", Name: "Desk", Host: host, Port: pn, Online: true}
	e.srv.opt.Client = src.Client()

	type result struct {
		state  string
		played bool
	}
	res := make(chan result, 1)
	go func() {
		st, played := e.srv.pcSoundPlay(context.Background(), dev)
		res <- result{st, played}
	}()
	waitUntil(t, func() bool { p := e.lastPlayer(); return p != nil && len(p.bytes()) == 1920 })
	if !bytes.Equal(e.lastPlayer().bytes(), tone10ms()) {
		t.Fatal("what was played isn't what was sent")
	}
	close(stop)
	select {
	case r := <-res:
		if r.state != soundWaiting || !r.played {
			t.Fatalf("after the stream ended: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still playing after the stream ended")
	}
	for code, want := range map[int]string{http.StatusForbidden: soundRefused, http.StatusConflict: soundCant, http.StatusNotFound: soundUpdate, http.StatusBadGateway: soundOffline} {
		status = code
		if st, played := e.srv.pcSoundPlay(context.Background(), dev); st != want || played {
			t.Errorf("answer %d: %q, played %v; want %q", code, st, played, want)
		}
	}
}

func TestPCSoundFormat(t *testing.T) {
	if r, c := pcSoundFormat("audio/L16; rate=48000; channels=2"); r != 48000 || c != 2 {
		t.Errorf("%d, %d", r, c)
	}
	if r, c := pcSoundFormat("text/html"); r != 0 || c != 0 {
		t.Errorf("a page: %d, %d", r, c)
	}
}

// Choosing whose sound plays here is checked against the paired devices and saved, and Orbithread goes on answering.
func TestPCSoundChosen(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	e.srv.smState()
	done := make(chan string, 1)
	go func() {
		w := e.req("PUT", "/api/sharemouse", local, "s", `{"sound":["peer1","nobody","peer1"]}`)
		done <- fmt.Sprint(w.Code, e.cfg.Get().ShareMouse.Sound)
	}()
	select {
	case got := <-done:
		if got != "200 [peer1]" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stuck")
	}
}

// A complete PC listen response in memory. No server, sockets, device lookup or audio hardware.
type pcSoundBody func([]byte) (int, error)

func (b pcSoundBody) Read(p []byte) (int, error) { return b(p) }
func (b pcSoundBody) Close() error               { return nil }
func (b pcSoundBody) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: b, Request: req,
		Header: http.Header{"Content-Type": {"audio/L16; rate=48000; channels=2"}}}, nil
}

type pcSoundPlayer struct {
	*fakeStream
	callbacks uint64
	status    int32
	diverged  bool
}

func (p *pcSoundPlayer) WatchRender() func() (uint64, int32, bool) {
	return func() (uint64, int32, bool) { return p.callbacks, p.status, p.diverged }
}

// Keep dashboard publication active, with every platform capability disabled.
type pcSoundNoHost struct{ shareHost }

func (pcSoundNoHost) Supported() bool { return false }

func testMacSound(t *testing.T, ctx context.Context, body func([]byte, string) (int, error), open func() (audio.Player, error)) {
	t.Helper()
	s := &Server{cfg: &config.Store{}}
	defer extrasOf.Delete(s)
	st := &s.ext().share
	st.once.Do(func() { st.host = pcSoundNoHost{} })
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.pcSound().run["pc"] = cancel
	s.pcSound().state["pc"] = soundWaiting
	defer volStates.Delete(s)
	defer pcSoundHubs.Delete(s)
	defer linkHubs.Delete(s)
	s.volSt().pcs["pc"] = &pcVol{level: 0.5}
	s.opt.Client = &http.Client{Transport: pcSoundBody(func(b []byte) (int, error) { return body(b, s.pcSoundState("pc")) })}
	oldOut, oldRender := linkHasOutput, linkRender
	defer func() { linkHasOutput, linkRender = oldOut, oldRender }()
	linkHasOutput = func() bool { return true }
	linkRender = func(id string, rate, ch int) (audio.Player, error) {
		if id != "" || rate != 48000 || ch != 2 {
			t.Errorf("unexpected render format")
		}
		return open()
	}
	s.pcSoundPlay(ctx, model.Device{ID: "pc", Host: "fake.invalid"})
}

func TestMacPCSoundRecovery(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac playback")
	}
	for _, fault := range []string{"initial", "enqueue", "stalled", "done", "healthy silence", "read gap"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := &pcSoundPlayer{fakeStream: newFakeStream()}
				next := &pcSoundPlayer{fakeStream: newFakeStream()}
				opens, reads := 0, 0
				testMacSound(t, context.Background(), func(b []byte, state string) (int, error) {
					time.Sleep(20 * time.Millisecond)
					reads++
					if reads == 401 {
						return 0, io.EOF
					}
					if fault == "read gap" && reads == 60 {
						time.Sleep(3 * time.Second)
					}
					if reads <= 10 || fault == "healthy silence" || fault == "read gap" && reads > 70 {
						first.callbacks++
					}
					if reads == 11 {
						switch fault {
						case "enqueue":
							first.status = -42
						case "done":
							first.Stop()
						}
					}
					next.callbacks++
					clear(b)
					if fault != "healthy silence" {
						binary.LittleEndian.PutUint16(b, uint16(reads*4))
					}
					return len(b), nil
				}, func() (audio.Player, error) {
					opens++
					if opens == 1 {
						if fault == "initial" {
							return nil, fmt.Errorf("no output")
						}
						return first, nil
					}
					if fault != "initial" && !stoppedPCPlayer(first) {
						t.Error("old player still running")
					}
					return next, nil
				})
				if reads != 401 {
					t.Fatalf("lost the listen response after %d reads", reads)
				}
				if fault == "healthy silence" || fault == "read gap" {
					if opens != 1 || !stoppedPCPlayer(first) {
						t.Fatalf("healthy player opened %d times or leaked", opens)
					}
					return
				}
				if opens != 2 || !stoppedPCPlayer(next) {
					t.Fatalf("opened %d times or leaked replacement", opens)
				}
				data := next.bytes()
				if len(data) < pcSoundReadBytes || binary.LittleEndian.Uint16(data) < 50 || binary.LittleEndian.Uint16(data[len(data)-pcSoundReadBytes:]) != 400 {
					t.Fatal("new player did not receive current audio at the saved gain")
				}
			})
		})
	}
}

func stoppedPCPlayer(p *pcSoundPlayer) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

func TestMacPCSoundRetryLimit(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac playback")
	}
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var attempts []time.Duration
		recovered := &pcSoundPlayer{fakeStream: newFakeStream()}
		next := &pcSoundPlayer{fakeStream: newFakeStream()}
		testMacSound(t, context.Background(), func(b []byte, state string) (int, error) {
			time.Sleep(20 * time.Millisecond)
			d := time.Since(start)
			if d > 55*time.Second {
				if state != soundPlaying {
					t.Fatalf("late recovery state %q", state)
				}
				return 0, io.EOF
			}
			if d < 45*time.Second && state != soundNoOut {
				t.Fatalf("state while unavailable %q", state)
			}
			if d > 47*time.Second {
				recovered.callbacks++
			}
			if d > 52*time.Second && d < 53*time.Second && state != soundPlaying {
				t.Fatalf("recovered state %q", state)
			}
			if d > 53*time.Second {
				recovered.status = -1
			}
			next.callbacks++
			return pcSoundFrame, nil
		}, func() (audio.Player, error) {
			d := time.Since(start)
			attempts = append(attempts, d)
			if d < 40*time.Second {
				return nil, fmt.Errorf("no output")
			}
			if d < 53*time.Second {
				return recovered, nil
			}
			return next, nil
		})
		want := []time.Duration{0, 1, 3, 7, 27, 47, 54}
		if len(attempts) != len(want) {
			t.Fatalf("open times %v", attempts)
		}
		for i, at := range attempts {
			if at < want[i]*time.Second || at > want[i]*time.Second+250*time.Millisecond {
				t.Fatalf("open times %v", attempts)
			}
		}
		if !stoppedPCPlayer(recovered) || !stoppedPCPlayer(next) || len(next.bytes()) == 0 {
			t.Fatal("missing audio or leaked player")
		}
	})
}

func TestMacPCSoundCancel(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac playback")
	}
	for _, late := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := time.Now()
			opens := 0
			release := make(chan struct{})
			player := &pcSoundPlayer{fakeStream: newFakeStream()}
			testMacSound(t, ctx, func(b []byte, state string) (int, error) {
				time.Sleep(20 * time.Millisecond)
				if time.Since(start) > 1500*time.Millisecond {
					cancel()
					return len(b), nil
				}
				return len(b), nil
			}, func() (audio.Player, error) {
				opens++
				if late && opens == 2 {
					<-release
					return player, nil
				}
				return nil, fmt.Errorf("no output")
			})
			close(release)
			synctest.Wait()
			if opens != 2 || late && !stoppedPCPlayer(player) {
				t.Fatalf("opens %d, late player leaked or retried", opens)
			}
		})
	}
}

// An open player with no successful callbacks must not report playing. The
// replacement gets a fresh baseline even if it returned buffers during open.
func TestMacPCSoundRouteState(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac playback")
	}
	synctest.Test(t, func(t *testing.T) {
		first := &pcSoundPlayer{fakeStream: newFakeStream(), callbacks: 5}
		next := &pcSoundPlayer{fakeStream: newFakeStream(), callbacks: 9}
		reads, opens := 0, 0
		testMacSound(t, context.Background(), func(b []byte, state string) (int, error) {
			time.Sleep(20 * time.Millisecond)
			reads++
			want := soundWaiting
			switch {
			case reads > 100:
				want = soundPlaying
			case reads > 20:
				want = soundNoOut
			case reads > 10:
				want = soundPlaying
			}
			if state != want {
				t.Fatalf("read %d state %q want %q", reads, state, want)
			}
			if reads == 120 {
				return 0, io.EOF
			}
			if reads >= 10 {
				first.callbacks++
			}
			if reads == 20 {
				first.diverged = true
			}
			if reads >= 100 {
				next.callbacks++
			}
			// Silence is legitimate audio.
			return pcSoundFrame, nil
		}, func() (audio.Player, error) {
			opens++
			if opens == 1 {
				return first, nil
			}
			return next, nil
		})
		if opens != 2 || reads != 120 || !stoppedPCPlayer(first) || !stoppedPCPlayer(next) {
			t.Fatalf("opens %d reads %d or leaked player", opens, reads)
		}
	})
}

type pcSoundSlowStop struct {
	*pcSoundPlayer
	started, release chan struct{}
}

func (p *pcSoundSlowStop) Stop() {
	close(p.started)
	<-p.release
	p.fakeStream.Stop()
}

func TestMacPCSoundBlockedRetirement(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac playback")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		p := &pcSoundSlowStop{&pcSoundPlayer{fakeStream: newFakeStream(), status: -1}, make(chan struct{}), make(chan struct{})}
		start := time.Now()
		opens := 0
		testMacSound(t, ctx, func(b []byte, state string) (int, error) {
			time.Sleep(20 * time.Millisecond)
			if time.Since(start) > 15*time.Second {
				cancel()
			}
			return pcSoundFrame, nil
		}, func() (audio.Player, error) {
			opens++
			if opens < 4 {
				return nil, fmt.Errorf("no output")
			}
			return p, nil
		})
		select {
		case <-p.started:
		default:
			t.Fatal("missing retirement")
		}
		close(p.release)
		synctest.Wait()
		if time.Since(start) < 15*time.Second || opens != 4 || !stoppedPCPlayer(p.pcSoundPlayer) {
			t.Fatalf("stopped reading, leaked or opened %d times", opens)
		}
	})
}

func TestMacPCSoundStaleState(t *testing.T) {
	s := &Server{}
	defer pcSoundHubs.Delete(s)
	old, cancelOld := context.WithCancel(context.Background())
	cancelOld()
	_, stop := context.WithCancel(context.Background())
	defer stop()
	h := s.pcSound()
	h.run["pc"], h.state["pc"] = stop, soundWaiting
	s.pcSoundSet(old, "pc", soundPlaying)
	s.pcSoundSet(old, "pc", soundNoOut)
	if got := s.pcSoundState("pc"); got != soundWaiting {
		t.Fatalf("old session published %q", got)
	}
}
