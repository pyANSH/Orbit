// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/voice"
)

// Voice is off by default (PROTOCOL 49), all of it: a fresh install's config has voice, asking Claude, meetings and
// recording off, and with it Orbit never opens a microphone, loads a speech model, lists who holds a microphone
// (calls), captures the PC's sound or a window, starts Claude Code, opens the vault for recordings or writes one,
// even while config changes go on. Starting a meeting (or recording one) is refused.
func TestVoiceOffByDefault(t *testing.T) {
	st, created, err := config.Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil || !created {
		t.Fatalf("fresh config: %v %v", created, err)
	}
	fresh := st.Get().Voice
	// dictation is off; once it's on, what was typed is copied and shown at the pointer (5.2)
	off := config.Voice{Dictation: config.VoiceDictation{Copy: true, Pointer: true}}
	if !reflect.DeepEqual(fresh, off) || !reflect.DeepEqual(config.Memory(config.Config{}).Get().Voice, config.Voice{}) {
		t.Fatalf("a fresh config's voice isn't all off: %+v", fresh)
	}
	if fresh.Enabled || fresh.Claude.Enabled || fresh.Meeting.Record || fresh.Heavy() || fresh.Mic != "" {
		t.Fatalf("on by default: %+v", fresh)
	}

	vaultDir, data := filepath.Join(t.TempDir(), "Orbit Vault"), filepath.Join(t.TempDir(), "meetings")
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.VaultDir = vaultDir })
	e.cfg.Update(func(c *config.Config) error { c.Voice = fresh; return nil })
	var used atomic.Int32
	use := func(what string) { used.Add(1); t.Errorf("%s with voice off", what) }
	oldSup, oldMeetSup, oldCap, oldLoad, oldHeavy, oldUsers, oldLoop, oldOut := voiceSupported, meetSupported, audioCapture,
		voiceLoad, heavyLoad, micUsers, meetLoopback, meetHasOutput
	oldWins, oldShot, oldClaude, oldTick, oldData, oldVoiceDir := recWindows, recCapture, claudeStart, callTick, recDataDir, voiceDir
	t.Cleanup(func() {
		voiceSupported, meetSupported, audioCapture, voiceLoad, heavyLoad, micUsers, meetLoopback, meetHasOutput =
			oldSup, oldMeetSup, oldCap, oldLoad, oldHeavy, oldUsers, oldLoop, oldOut
		recWindows, recCapture, claudeStart, callTick, recDataDir, voiceDir = oldWins, oldShot, oldClaude, oldTick, oldData, oldVoiceDir
	})
	vdir := t.TempDir() // the models "installed": voice off still loads none
	for _, d := range []string{filepath.Base(voice.PathsIn("").Runtime), "parakeet-tdt-ctc-110m-en-int8", "silero-vad-5", "parakeet-tdt-0.6b-v2-int8",
		"whisper-large-v3-turbo-int8"} {
		os.MkdirAll(filepath.Join(vdir, d), 0o700)
		os.WriteFile(filepath.Join(vdir, d, ".installed"), nil, 0o600)
	}
	voiceDir = func() string { return vdir }
	voiceSupported, meetSupported = func() bool { return true }, func() bool { return true }
	callTick = 5 * time.Millisecond
	recDataDir = func() string { return data }
	audioCapture = func(string, func([]byte)) (audio.Stream, error) {
		use("a microphone opened")
		return nil, errors.New("no")
	}
	voiceLoad = func() (voiceEngine, error) { use("the speech model loaded"); return nil, errors.New("no") }
	heavyLoad = func(string) (heavyReader, error) { use("the heavy model loaded"); return nil, errors.New("no") }
	micUsers = func(...string) ([]audio.MicUser, error) { use("calls looked for"); return nil, nil }
	meetHasOutput = func() bool { return true }
	meetLoopback = func(func([]byte)) (audio.Stream, error) { use("the PC's sound captured"); return nil, errors.New("no") }
	recWindows = func() ([]platform.WindowInfo, error) { use("windows listed"); return nil, nil }
	recCapture = func(uint64) (*image.RGBA, error) { use("a window captured"); return nil, errors.New("no") }
	claudeStart = func(claudecode.Options) (claudeConv, error) { use("Claude Code started"); return nil, errors.New("no") }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.srv.startVoice(ctx)
	for i := range 5 { // config changes meanwhile wake the listener's manager and the watchers
		e.cfg.Update(func(c *config.Config) error { c.Name = "Desk " + string(rune('A'+i)); return nil })
		time.Sleep(30 * time.Millisecond)
	}
	v := e.srv.voice()
	if err := v.meetStart(); err == nil || v.meetOn() {
		t.Fatal("a meeting started with voice off")
	}
	if w := e.req("POST", "/api/voice/meeting/record", local, testKey, `{"on":true}`); w.Code != 409 {
		t.Fatalf("record with voice off: %d", w.Code)
	}
	if heavy, _ := voice.ModelByID(config.SpeechHeavy); !voice.Installed(vdir) || !heavy.Installed(vdir) {
		t.Fatal("the fake models aren't installed")
	}
	if st := v.status(); st.Listening {
		t.Fatalf("listening: %+v", st)
	}
	for _, d := range []string{vaultDir, data} {
		if _, err := os.Stat(d); err == nil {
			t.Errorf("%s was made with voice off", d)
		}
	}
	if used.Load() != 0 {
		t.Fatalf("%d things ran with voice off", used.Load())
	}
}
