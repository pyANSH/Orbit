// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// One-click voice setup (PROTOCOL 49.1): one button runs every step voice commands need, in order, each with a line
// of its own, and turns voice on at the end. A failed step says why in plain words and is retried on its own (the
// steps after it then run). The speech runtime and models stay a separate download (the Mac app doesn't carry them).
//
//	POST   /api/voice/setup {step?} (local) runs the steps from the first one not done (or from step) → 202 + GET /api/voice
//	DELETE /api/voice/setup         (local) removes voice: turns it off and deletes the runtime and every model
//
// Steps: download (runtime, Light model, voice detector; hashes checked), mic (the OS's permission: macOS asks its own
// question; turned down, the step shows the button to System Settings), pick (the microphone: the one already chosen
// if it's connected, else the computer's built-in one, never "whatever is the default" later), test (the model
// loads and reads a short sample of "Orbit, pause" made by the Mac's `say` into a file: nothing is played) and on.

const (
	setupDownload = "download"
	setupMic      = "mic"
	setupPick     = "pick"
	setupTest     = "test"
	setupOn       = "on"
)

const (
	stepTodo    = "todo"
	stepRunning = "running"
	stepDone    = "done"
	stepFailed  = "failed"
)

// setupSteps are the steps in order, with their lines.
var setupSteps = []struct{ id, label string }{
	{setupDownload, "Download the speech model"},
	{setupMic, "Allow the microphone"},
	{setupPick, "Pick the microphone"},
	{setupTest, "Test the speech model"},
	{setupOn, "Turn on voice commands"},
}

// setupReady is what a finished setup says.
const setupReady = "Voice is ready: say “Orbit, pause”"

// setupStep is one step as the dashboard shows it. Fix is an OS permission (POST /api/os/perms/{fix}/open) whose
// settings page turns the failure around.
type setupStep struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	State  string `json:"state"` // todo | running | done | failed
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// voiceSetupView is the setup's state (GET /api/voice's "setup").
type voiceSetupView struct {
	Running bool        `json:"running"`
	Ready   bool        `json:"ready"`            // every step done: voice is on
	Line    string      `json:"line,omitempty"`   // setupReady once ready
	Steps   []setupStep `json:"steps"`            // in order
	Claude  string      `json:"claude,omitempty"` // where Claude Code was found (ready only; "" = not installed)
}

type setupState struct {
	mu      sync.Mutex
	running bool
	steps   []setupStep
	claude  string
}

var (
	voiceInstall    = voice.Install          // the download (fakes in tests)
	setupMicAccess  = platform.MicAccess     // the microphone permission's state
	setupAskMic     = platform.AskMicAccess  // macOS's microphone prompt
	setupSample     = sayPause               // "Orbit, pause" as 16 kHz samples (errNoSample: none here)
	setupMicWait    = 2 * time.Minute        // how long the microphone prompt waits for an answer
	setupMicPoll    = 300 * time.Millisecond // how often it looks
	voiceRemoveAll  = func(dir string) error { return os.RemoveAll(dir) }
	setupClaudeFind = func() string { p, _ := claudeFind(); return p }
)

// errNoSample: this OS has no way to make the test sample (the test then only loads the model).
var errNoSample = errors.New("no test sample here")

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/setup", s.localOnly(s.voiceSetup))
		s.mux.Handle("DELETE /api/voice/setup", s.localOnly(s.voiceRemove))
	})
}

func freshSteps() []setupStep {
	out := make([]setupStep, len(setupSteps))
	for i, s := range setupSteps {
		out[i] = setupStep{ID: s.id, Label: s.label, State: stepTodo}
	}
	return out
}

// setupView is the setup's state now.
func (v *voiceState) setupView() voiceSetupView {
	u := &v.setup
	u.mu.Lock()
	defer u.mu.Unlock()
	steps := u.steps
	if steps == nil {
		steps = freshSteps()
	}
	out := voiceSetupView{Running: u.running, Steps: slices.Clone(steps)}
	out.Ready = !u.running && !slices.ContainsFunc(steps, func(s setupStep) bool { return s.State != stepDone })
	if out.Ready {
		out.Line, out.Claude = setupReady, u.claude
	}
	return out
}

// setStep changes step id's line.
func (v *voiceState) setStep(id, state, detail, fix string) {
	u := &v.setup
	u.mu.Lock()
	defer u.mu.Unlock()
	if i := slices.IndexFunc(u.steps, func(s setupStep) bool { return s.ID == id }); i >= 0 {
		u.steps[i].State, u.steps[i].Detail, u.steps[i].Fix = state, detail, fix
	}
}

// voiceSetup starts the steps (once at a time). With step, that step and the ones after it run again; without, the
// first one not done and the ones after it (every step again once a setup finished).
func (s *Server) voiceSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Step string `json:"step"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !voiceSupported() {
		writeErr(w, http.StatusBadRequest, "voice commands need Windows, a Mac or Linux")
		return
	}
	from := 0
	if in.Step != "" {
		if from = slices.IndexFunc(setupSteps, func(x struct{ id, label string }) bool { return x.id == in.Step }); from < 0 {
			writeErr(w, http.StatusBadRequest, "there's no such step")
			return
		}
	}
	v := s.voice()
	u := &v.setup
	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		writeJSON(w, http.StatusAccepted, s.voiceView())
		return
	}
	switch {
	case u.steps == nil:
		u.steps = freshSteps()
	case in.Step == "":
		if i := slices.IndexFunc(u.steps, func(x setupStep) bool { return x.State != stepDone }); i >= 0 {
			from = i
		}
	}
	for i := from; i < len(u.steps); i++ {
		u.steps[i].State, u.steps[i].Detail, u.steps[i].Fix = stepTodo, "", ""
	}
	u.running, u.claude = true, ""
	u.mu.Unlock()
	go v.runSetup(from)
	writeJSON(w, http.StatusAccepted, s.voiceView())
}

// runSetup runs the steps from index from, stopping at the first that fails.
func (v *voiceState) runSetup(from int) {
	defer func() {
		v.setup.mu.Lock()
		v.setup.running = false
		v.setup.mu.Unlock()
	}()
	for _, st := range setupSteps[from:] {
		v.setStep(st.id, stepRunning, "", "")
		var detail, fix string
		var err error
		switch st.id {
		case setupDownload:
			detail, err = v.setupDownload()
		case setupMic:
			detail, fix, err = v.setupMic()
		case setupPick:
			detail, err = v.setupPick()
		case setupTest:
			detail, err = v.setupTest()
		case setupOn:
			detail, err = v.setupOn()
		}
		if err != nil {
			logf("voice: setup: %s: %v", st.id, err)
			v.setStep(st.id, stepFailed, err.Error(), fix)
			return
		}
		v.setStep(st.id, stepDone, detail, "")
	}
	p := setupClaudeFind()
	v.setup.mu.Lock()
	v.setup.claude = p
	v.setup.mu.Unlock()
	logf("voice: set up")
}

// setupDownload fetches what listening needs (nothing when it's there), with the same progress as POST
// /api/voice/install; a download already running is waited for.
func (v *voiceState) setupDownload() (string, error) {
	for {
		v.mu.Lock()
		busy := v.st.Installing
		v.mu.Unlock()
		if !busy {
			break
		}
		v.setStep(setupDownload, stepRunning, "Downloading…", "")
		time.Sleep(200 * time.Millisecond)
	}
	if voice.Installed(voiceDir()) {
		return "Downloaded and checked", nil
	}
	v.set(func(st *voiceStatus) { st.Installing, st.Progress, st.Error = true, 0, "" })
	total := setupMB(voice.DownloadSize())
	client := &http.Client{Timeout: 15 * time.Minute}
	err := voiceInstall(context.Background(), voiceDir(), client, func(done, all int64) {
		p := min(float64(done)/float64(max(all, 1)), 1)
		v.set(func(st *voiceStatus) { st.Progress = p })
		v.setStep(setupDownload, stepRunning, fmt.Sprintf("Downloading… %d%% of %s", int(p*100), total), "")
	})
	v.set(func(st *voiceStatus) { st.Installing, st.Progress = false, 0 })
	if err != nil {
		return "", fmt.Errorf("Couldn’t download it. Check the internet connection and retry (%v)", err)
	}
	logf("voice: speech model installed")
	voicePoke(v.changed)
	return "Downloaded and checked", nil
}

// setupMB is a size as the dashboard shows it.
func setupMB(n int64) string { return fmt.Sprintf("%d MB", (n+(1<<19))>>20) }

// setupMic gets the OS's permission: macOS's prompt if it was never asked (waiting for the answer), else the
// button to the settings page.
func (v *voiceState) setupMic() (string, string, error) {
	switch setupMicAccess() {
	case platform.MicGranted:
		return "Allowed", "", nil
	case platform.MicUnknown: // the OS doesn't say: a capture fails later if it's off
		return "Allowed", "", nil
	case platform.MicNotAsked:
		v.setStep(setupMic, stepRunning, "Answer the question on the screen", "")
		setupAskMic()
		for end := time.Now().Add(setupMicWait); time.Now().Before(end); time.Sleep(setupMicPoll) {
			switch setupMicAccess() {
			case platform.MicGranted:
				return "Allowed", "", nil
			case platform.MicDenied:
				return "", "mic", errMicDenied()
			}
		}
		return "", "", errors.New("No answer came to the microphone question. Retry to ask again")
	}
	return "", "mic", errMicDenied()
}

func errMicDenied() error {
	if goos == "darwin" {
		return errors.New("Orbithread isn’t allowed to use the microphone. Turn on Orbithread in System Settings → Privacy & Security → Microphone, then retry")
	}
	return errors.New("Desktop apps aren’t allowed to use the microphone. Turn it on in Settings → Privacy & security → Microphone, then retry")
}

// setupPick keeps the chosen microphone if it's connected, else picks this computer's own: on a Mac the built-in
// one ("This Mac"), elsewhere the one that is the default now (kept by its id: a headset that connects later doesn't
// take over, PROTOCOL 49).
func (v *voiceState) setupPick() (string, error) {
	c := v.s.cfg.Get().Voice
	groups, err := audioGroups()
	if err != nil {
		return "", fmt.Errorf("Couldn’t list the microphones (%v)", err)
	}
	if id, name := pickSetupMic(groups, c.Mic); id != "" {
		if id != c.Mic || name != c.MicName {
			if _, err := v.s.cfg.Update(func(cc *config.Config) error { cc.Voice.Mic, cc.Voice.MicName = id, name; return nil }); err != nil {
				return "", err
			}
		}
		return "Listening only to " + nonEmpty(name, "this microphone") + ". Earbuds that connect later aren’t used", nil
	}
	return "", errors.New("No microphone is connected. Connect one and retry")
}

// pickSetupMic is the microphone setup picks from groups (audio.Groups): cur if it's connected, else a built-in Mac
// microphone, else the default one, else the first; "" when there's none.
func pickSetupMic(groups []audio.Group, cur string) (id, name string) {
	var builtIn, def, first *audio.Device
	for gi := range groups {
		for di := range groups[gi].Devices {
			d := &groups[gi].Devices[di]
			if d.Flow != "capture" {
				continue
			}
			if d.ID == cur {
				return d.ID, d.Name
			}
			if first == nil {
				first = d
			}
			if builtIn == nil && groups[gi].ID == "mac" {
				builtIn = d
			}
			if def == nil && d.Default {
				def = d
			}
		}
	}
	for _, d := range []*audio.Device{builtIn, def, first} {
		if d != nil {
			return d.ID, d.Name
		}
	}
	return "", ""
}

// setupTest loads the speech model and reads the test sample with it. A model that loads but hears nothing in the
// sample fails; one that hears other words passes (a computer's voice isn't the user's: training is for that).
func (v *voiceState) setupTest() (string, error) {
	eng, err := v.acquire()
	if err != nil {
		return "", fmt.Errorf("Couldn’t load the speech model. Retry; if it fails again, remove voice and set it up again (%v)", err)
	}
	defer v.release()
	v.mu.Lock()
	v.training++ // a listener already running leaves the model alone meanwhile (as for a training sample)
	v.mu.Unlock()
	defer func() { v.mu.Lock(); v.training--; v.mu.Unlock() }()
	samples, err := setupSample()
	switch {
	case errors.Is(err, errNoSample):
		return "Loaded", nil
	case err != nil:
		return "", fmt.Errorf("Couldn’t make the test sample (%v)", err)
	}
	text, err := eng.Transcribe(samples)
	if err != nil {
		return "", fmt.Errorf("The speech model couldn’t read the test sample (%v)", err)
	}
	heard := strings.Join(voice.Words(text), " ")
	if heard == "" {
		return "", errors.New("The speech model heard nothing in the test sample. Retry; if it fails again, remove voice and set it up again")
	}
	if p := voice.Parse(heard, v.s.cfg.Get().Voice.Aliases); p.Wake && len(p.Commands) > 0 {
		if run, _ := voice.Decide(voice.Rank(p.Commands[0], v.s.voiceTargets())); run != nil && run.ID == "intent|"+voice.Pause {
			return "Heard “" + heard + "”", nil
		}
	}
	return "Heard “" + heard + "”: the model works. If Orbithread misses you later, teach it your voice", nil
}

// setupOn turns voice commands on.
func (v *voiceState) setupOn() (string, error) {
	if _, err := v.s.cfg.Update(func(c *config.Config) error {
		if c.Voice.Mic == "" {
			return errors.New("Pick a microphone first")
		}
		c.Voice.Enabled = true
		return nil
	}); err != nil {
		return "", err
	}
	voicePoke(v.changed)
	return "On", nil
}

// voiceRemove turns voice off and deletes the speech runtime and every model and voice of it (the voice folder).
// Refused while something of it downloads or a meeting is read.
func (s *Server) voiceRemove(w http.ResponseWriter, r *http.Request) {
	v := s.voice()
	v.mu.Lock()
	installing := v.st.Installing
	v.mu.Unlock()
	v.setup.mu.Lock()
	running := v.setup.running
	v.setup.mu.Unlock()
	v.talk.mu.Lock()
	natural := v.talk.natInstalling
	v.talk.mu.Unlock()
	v.heavy.mu.Lock()
	heavy := v.heavy.installing != ""
	v.heavy.mu.Unlock()
	switch {
	case running:
		writeErr(w, http.StatusConflict, "voice is still being set up")
		return
	case installing || natural || heavy:
		writeErr(w, http.StatusConflict, "a download is still running")
		return
	case v.meetOn():
		writeErr(w, http.StatusConflict, "stop the meeting first")
		return
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled, c.Voice.Model, c.Voice.Meeting.Model = false, "", ""
		if c.Voice.Claude.Natural() {
			c.Voice.Claude.SpeakEngine = config.SpeakWindows
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	voicePoke(v.changed)
	v.talkClose()
	for i := 0; i < 50; i++ { // the listener lets go of its models when it stops; wait a moment for it
		v.mu.Lock()
		busy := v.engine != nil
		v.mu.Unlock()
		v.heavy.mu.Lock()
		busy = busy || v.heavy.eng != nil
		v.heavy.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := voiceRemoveAll(voiceDir()); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't delete voice: "+err.Error())
		return
	}
	v.set(func(st *voiceStatus) { st.Error = "" })
	v.heavy.mu.Lock()
	v.heavy.err, v.heavy.errID = "", ""
	v.heavy.mu.Unlock()
	v.setup.mu.Lock()
	v.setup.steps, v.setup.claude = nil, ""
	v.setup.mu.Unlock()
	logf("voice: removed")
	writeJSON(w, http.StatusOK, s.voiceView())
}

// wavSamples reads a mono 16-bit PCM WAV file at 16 kHz (what `say` writes for the test) as samples (-1..1).
func wavSamples(b []byte) ([]float32, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	var fmtOK bool
	for p := 12; p+8 <= len(b); {
		id, n := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:p+8]))
		p += 8
		if n < 0 || n > len(b)-p {
			n = len(b) - p
		}
		switch id {
		case "fmt ":
			if n < 16 {
				return nil, errors.New("bad WAV format")
			}
			f := b[p : p+n]
			if tag := binary.LittleEndian.Uint16(f[0:2]); tag != 1 && tag != 0xFFFE || binary.LittleEndian.Uint16(f[2:4]) != 1 ||
				binary.LittleEndian.Uint32(f[4:8]) != 16000 || binary.LittleEndian.Uint16(f[14:16]) != 16 {
				return nil, errors.New("not 16 kHz mono 16-bit PCM")
			}
			fmtOK = true
		case "data":
			if !fmtOK {
				return nil, errors.New("bad WAV format")
			}
			return voiceSamples(nil, b[p:p+n]), nil
		}
		p += n + n&1
	}
	return nil, errors.New("no audio in the WAV file")
}
