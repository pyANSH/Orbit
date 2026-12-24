// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
)

type testPCCapture struct {
	*fakeStream
	stable, changed bool
	id              string
	stops           int
}

func (c *testPCCapture) OutputID() string   { return c.id }
func (c *testPCCapture) RouteChanged() bool { return c.changed }
func (c *testPCCapture) Stop()              { c.stops++; c.fakeStream.Stop() }
func (c *testPCCapture) Stable() bool       { return c.stable }

func pcListenerFixture(t *testing.T, vol VolumeControl) (*Server, *http.Request, context.CancelFunc, *int, *int) {
	held, released := 0, 0

	s := &Server{cfg: config.Memory(config.Config{Name: "PC"}), opt: Options{Now: time.Now, Desktop: &fakeDesktop{}, Volume: vol}}
	t.Cleanup(func() { linkHubs.Delete(s) })
	oldMute := speakerMute
	speakerMute = newEndpointMute()
	t.Cleanup(func() { speakerMute = oldMute })
	oldOpen, oldOK, oldMarker := linkPCLoopback, linkLoopbackOK, listenMuteMarker
	oldVM, oldCable, oldUsers := audioVirtualMic, audioCableMic, micUsers
	t.Cleanup(func() {
		linkPCLoopback, linkLoopbackOK, listenMuteMarker = oldOpen, oldOK, oldMarker
		audioVirtualMic, audioCableMic, micUsers = oldVM, oldCable, oldUsers
	})
	linkLoopbackOK = func() bool { return true }
	listenMuteMarker = func() string { return "" }
	audioVirtualMic = func() (string, string) { return "fake", "fake" }

	audioCableMic = func(string) func() { held++; return func() { released++ } }
	micUsers = func(...string) ([]audio.MicUser, error) { return nil, nil }
	ctx, cancel := context.WithCancel(auth.WithPeer(context.Background(), &auth.Peer{DeviceID: "pc", Kind: "pc", Perms: allAllow()}))
	r := httptest.NewRequestWithContext(ctx, "GET", "/api/pc/listen?mute=1", nil)
	return s, r, cancel, &held, &released
}

func TestPCCaptureListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vol := &fakeVolume{}
		s, r, cancel, held, released := pcListenerFixture(t, vol)
		defer cancel()
		var captures []*testPCCapture
		unblock := make(chan struct{})
		linkPCLoopback = func(on func([]byte)) (audio.Stream, error) {
			c := &testPCCapture{fakeStream: newFakeStream()}
			c.onPCM = on
			captures = append(captures, c)
			if len(captures) == 2 {
				<-unblock
			}
			return c, nil
		}
		rec := &syncRec{hdr: http.Header{}}
		go s.pcListenStream(rec, r)
		synctest.Wait()
		link, ok := s.plink().running("pc", linkPCListen)
		if !ok || len(captures) != 1 {
			t.Fatal("listener did not start")
		}
		first := captures[0]
		first.onPCM(make([]byte, 1920))
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if len(captures) != 1 {
			t.Fatal("quiet restarted capture")
		}
		first.onPCM(tone10ms())
		first.fakeStream.Stop()
		synctest.Wait()
		before := rec.buf.Len()
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		if len(captures) != 2 || first.stops != 1 || rec.buf.Len() <= before || bytes.Contains(rec.buf.Bytes(), tone10ms()) {
			t.Fatal("pacer stalled or played stale data while reopening")
		}
		close(unblock)
		synctest.Wait()
		captures[1].onPCM(tone10ms())
		time.Sleep(25 * time.Millisecond)
		synctest.Wait()
		if current, _ := s.plink().running("pc", linkPCListen); current != link || !bytes.Contains(rec.buf.Bytes(), tone10ms()) || !vol.muted || vol.reads != 1 || *held != 1 || *released != 0 {
			t.Fatal("replacement did not resume on the same muted link and mic session")
		}
		cancel()
		synctest.Wait()
		if captures[1].stops != 1 || vol.muted || *released != 1 {
			t.Fatal("listener leaked capture, mute or mic")
		}

		linkPCLoopback = func(func([]byte)) (audio.Stream, error) { return nil, fmt.Errorf("unavailable") }
		w := httptest.NewRecorder()
		s.pcListenStream(w, r.WithContext(auth.WithPeer(context.Background(), peerOf(r))))
		if w.Code != http.StatusConflict || *held != 1 || *released != 1 || vol.reads != 1 {
			t.Fatal("first open failure changed")
		}
	})
}

func TestPCCaptureRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := &testPCCapture{fakeStream: newFakeStream()}
		next := &testPCCapture{fakeStream: newFakeStream()}
		start := time.Now()
		// The same endpoint becomes available again after a long outage.
		want := []int{1, 3, 7, 15, 31, 51, 71}
		var times []int
		open := func() (audio.Stream, error) {
			times = append(times, int(time.Since(start)/time.Second))
			if len(times) == len(want) {
				return next, nil
			}
			return nil, fmt.Errorf("invalidated")
		}
		go keepPCCapture(ctx, first, &pcmPacer{}, open, nil)
		first.fakeStream.Stop()
		time.Sleep(72 * time.Second)
		synctest.Wait()
		if !slices.Equal(times, want) {
			t.Fatalf("retry times in seconds %v, want %v", times, want)
		}
		next.fakeStream.Stop()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if len(times) != len(want) || next.stops != 1 {
			t.Fatal("retried after cancel")
		}
	})
}

// Opening a device that immediately fails should not reset the delay.
// Only sustained delivery brings the delay back to one second.
func TestPCCaptureShortLivedReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		initial := &testPCCapture{fakeStream: newFakeStream()}
		start := time.Now()
		var opens []int
		open := func() (audio.Stream, error) {
			opens = append(opens, int(time.Since(start)/time.Second))
			c := &testPCCapture{fakeStream: newFakeStream(), stable: len(opens) == 2}
			c.fakeStream.Stop()
			return c, nil
		}
		go keepPCCapture(ctx, initial, &pcmPacer{}, open, nil)
		initial.fakeStream.Stop()
		time.Sleep(20 * time.Second)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !slices.Equal(opens, []int{1, 3, 4, 6, 10, 18}) {
			t.Fatalf("unexpected retry schedule %v", opens)
		}
	})
}

func TestPCCaptureLateOpen(t *testing.T) {
	for _, fail := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			vol := newTestOutputs()
			s, r, cancel, held, released := pcListenerFixture(t, vol)
			defer cancel()
			first := &testPCCapture{fakeStream: newFakeStream(), id: "a"}
			next := &testPCCapture{fakeStream: newFakeStream(), id: "b"}
			release := make(chan struct{})
			opened := 0
			linkPCLoopback = func(on func([]byte)) (audio.Stream, error) {
				opened++
				if opened == 1 {
					return first, nil
				}
				<-release
				if fail {
					return nil, fmt.Errorf("late failure")
				}
				on(tone10ms())
				return next, nil
			}
			done := make(chan struct{})
			rec := &syncRec{hdr: http.Header{}}
			go func() { defer close(done); s.pcListenStream(rec, r) }()
			synctest.Wait()
			first.fakeStream.Stop()
			time.Sleep(1500 * time.Millisecond)
			synctest.Wait()
			if opened != 2 || !vol.outputs["a"].muted || *held != 1 || *released != 0 {
				t.Error("lost listener during reopen")
			}
			// A second listener must not stack another blocked native open.
			if got := reopenPCCapture(r.Context(), func() (audio.Stream, error) { t.Error("concurrent reopen"); return nil, nil }); got != nil {
				t.Error("second open")
			}
			cancel()
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Error("listener still waiting for reopen")
			}
			if *released != 1 || vol.outputs["a"].muted || first.stops != 1 {
				t.Error("mic or mute still held after cancellation")
			}
			n := rec.buf.Len()
			close(release)
			synctest.Wait()
			if opened != 2 || (!fail && next.stops != 1) || vol.outputs["b"].reads != 0 || rec.buf.Len() != n || len(pcReopening) != 0 {
				t.Fatal("late result reused the canceled session or leaked")
			}
		})
	}
}

func TestPCCaptureMuteRoute(t *testing.T) {
	for _, alreadyMuted := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			vol := newTestOutputs()
			a, b := vol.outputs["a"], vol.outputs["b"]
			b.muted = alreadyMuted
			s, r, cancel, _, released := pcListenerFixture(t, vol)
			defer cancel()
			first := &testPCCapture{fakeStream: newFakeStream(), id: "a", changed: true}
			next := &testPCCapture{fakeStream: newFakeStream(), id: "b"}
			opens := 0
			linkPCLoopback = func(on func([]byte)) (audio.Stream, error) {
				opens++
				if opens == 1 {
					return first, nil
				}
				return next, nil
			}
			rec := &syncRec{hdr: http.Header{}}
			go s.pcListenStream(rec, r)
			synctest.Wait()
			if !a.muted || rec.Header().Get("X-Orbit-Muted") != "1" {
				t.Fatal("initial mute missing")
			}
			// The system default has already changed again. B is the one captured.
			first.fakeStream.Stop()
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			if opens != 2 || a.muted || !b.muted || *released != 0 {
				t.Fatal("mute failed to follow actual capture")
			}
			a.muted = true // user mutes unrelated output before listener shutdown
			cancel()
			synctest.Wait()
			if !a.muted || b.muted != alreadyMuted || *released != 1 || next.stops != 1 {
				t.Fatal("released the wrong output or a user mute")
			}
		})
	}
}

// A slow first open must never register over a newer healthy request,
// whether the caller disconnected or its reconnect arrived first.
func TestPCInitialOpenSuperseded(t *testing.T) {
	for _, scenario := range []string{"disconnect", "reconnect", "after handoff"} {
		synctest.Test(t, func(t *testing.T) {
			vol := newTestOutputs()
			s, req, cancel, held, released := pcListenerFixture(t, vol)
			defer cancel()
			first := &testPCCapture{fakeStream: newFakeStream(), id: "a"}
			second := &testPCCapture{fakeStream: newFakeStream(), id: "b"}
			unblock := make(chan struct{})
			opens := 0
			// Also suspend after the result was handed to the handler but
			// before it can acquire the hub lock to register.
			if scenario == "after handoff" {
				s.opt.Now = func() time.Time {
					if opens == 1 {
						<-unblock
					}
					return time.Now()
				}
			}
			linkPCLoopback = func(on func([]byte)) (audio.Stream, error) {
				opens++
				if opens == 1 {
					if scenario != "after handoff" {
						<-unblock
					}
					on(tone10ms())
					return first, nil
				}
				second.onPCM = on
				return second, nil
			}
			done := make(chan struct{})
			old := &syncRec{hdr: http.Header{}}
			go func() { defer close(done); s.pcListenStream(old, req) }()
			synctest.Wait()
			if *held != 0 || opens != 1 {
				t.Error("blocked open took the microphone or did not start")
			}
			if scenario == "disconnect" {
				cancel()
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Error("cancel waited for the initial open")
				}
			}
			ctx, stop := context.WithCancel(auth.WithPeer(context.Background(), peerOf(req)))
			defer stop()
			rec := &syncRec{hdr: http.Header{}}
			go s.pcListenStream(rec, req.WithContext(ctx))
			synctest.Wait()
			current, ok := s.plink().running("pc", linkPCListen)
			if !ok || rec.code != http.StatusOK || opens != 2 || *held != 1 || *released != 0 || !vol.outputs["b"].muted {
				t.Error("reconnect did not take ownership")
			}
			if scenario != "after handoff" {
				select {
				case <-done:
				default:
					t.Error("superseded handler still running")
				}
			}
			close(unblock)
			synctest.Wait()
			if got, _ := s.plink().running("pc", linkPCListen); got != current || first.stops != 1 || second.stops != 0 || old.code != 0 || vol.outputs["a"].reads != 0 || *released != 0 {
				t.Error("late initial capture displaced the current request")
			}
			if second.onPCM != nil {
				second.onPCM(tone10ms())
			}
			time.Sleep(25 * time.Millisecond)
			synctest.Wait()
			if !bytes.Contains(rec.buf.Bytes(), tone10ms()) {
				t.Error("reconnected listener is silent")
			}
			stop()
			synctest.Wait()
			if second.stops != 1 || *released != 1 || vol.outputs["b"].muted {
				t.Fatal("replacement did not clean up")
			}
		})
	}
}

func TestPCInitialOpenStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r, cancel, held, _ := pcListenerFixture(t, newTestOutputs())
		defer cancel()
		start := make(chan struct{})
		first := &testPCCapture{fakeStream: newFakeStream(), id: "a"}
		linkPCLoopback = func(func([]byte)) (audio.Stream, error) { <-start; return first, nil }
		done := make(chan struct{})
		go func() { defer close(done); s.pcListenStream(&syncRec{hdr: http.Header{}}, r) }()
		synctest.Wait()
		s.plink().stopLink("pc", linkPCListen, "")
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("revocation did not cancel pending registration")
		}
		close(start)
		synctest.Wait()
		if _, ok := s.plink().running("pc", linkPCListen); ok || *held != 0 || first.stops != 1 {
			t.Fatal("revoked open became active")
		}
	})
}

func TestPCMuteTransferRetry(t *testing.T) {
	for _, outcome := range []string{"recover", "cancel", "change", "exhaust"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				vol := newTestOutputs()
				a, b := vol.outputs["a"], vol.outputs["b"]
				b.err = fmt.Errorf("route settling")
				s, r, cancel, _, released := pcListenerFixture(t, vol)
				defer cancel()
				first := &testPCCapture{fakeStream: newFakeStream(), id: "a", changed: true}
				next := &testPCCapture{fakeStream: newFakeStream(), id: "b", changed: true}
				last := &testPCCapture{fakeStream: newFakeStream(), id: "a"}
				opens := 0
				linkPCLoopback = func(func([]byte)) (audio.Stream, error) {
					opens++
					switch opens {
					case 1:
						return first, nil
					case 2:
						return next, nil
					default:
						return last, nil
					}
				}
				go s.pcListenStream(&syncRec{hdr: http.Header{}}, r)
				synctest.Wait()
				first.fakeStream.Stop()
				time.Sleep(500 * time.Millisecond)
				synctest.Wait()
				if !a.muted || b.reads != 1 || b.muted || *released != 0 {
					t.Error("failed transfer lost the old hold or retried too early")
				}
				switch outcome {
				case "recover":
					time.Sleep(time.Second)
					synctest.Wait()
					if b.reads != 2 {
						t.Error("first retry was not spaced")
					}
					b.err = nil
					time.Sleep(2 * time.Second)
					synctest.Wait()
					if a.muted || !b.muted || b.reads != 3 || *released != 0 {
						t.Error("mute did not move after recovery")
					}
					b.muted = false // user unmutes B
				case "cancel":
					cancel()
				case "change":
					next.fakeStream.Stop()
				case "exhaust":
				}
				time.Sleep(12 * time.Second)
				synctest.Wait()
				want := map[string]int{"recover": 3, "cancel": 1, "change": 1, "exhaust": 4}[outcome]
				if b.reads != want || b.muted {
					t.Errorf("unexpected reads or a stale mute: %d", b.reads)
				}
				if outcome == "change" && (opens != 3 || !a.muted) {
					t.Error("new capture did not supersede retry")
				}
				cancel()
				synctest.Wait()
				if a.muted || *released != 1 {
					t.Fatal("listener did not clean up")
				}
			})
		})
	}
}
