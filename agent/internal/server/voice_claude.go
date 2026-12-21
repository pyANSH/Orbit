// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Asking Claude by voice (PROTOCOL 49.7): "Orbit, ask Claude …" is dictation (voice.Session); the
// question, as text, goes to Claude Code running headless on this PC (claudecode), and the answer streams onto the
// island's answer card. One Claude Code process is one conversation: it starts as soon as "ask Claude" is heard,
// stays for follow-ups (asked without "Orbit" for a few seconds after an answer, with config voice.claude.followUp),
// and ends after claudeIdle without a question, when asking (or voice) is turned off and when Orbit stops. Nothing
// here ever runs on the listening loop: the listener only hands questions over. While a meeting is on (PROTOCOL 49.8,
// voice_meeting.go) answers are silent, nothing is asked without "Orbit", and questions go to the meeting's own
// session (meet_session.go) instead.

const (
	claudeCardID    = "voice-claude"
	claudeShowEvery = 150 * time.Millisecond // a streaming answer's card changes at most this often
	claudeErrShow   = 4 * time.Second
	claudeRecentMax = 200 // runes of an answer kept in the recent list
	claudeCheckOK   = 10 * time.Minute
	claudeCheckNone = 30 * time.Second
	claudePillFor   = 5 * time.Minute // "Claude is thinking…" stays until the answer (or its error) replaces it
)

// Times of an answer (variables for tests).
var (
	claudeIdle      = 5 * time.Minute // a conversation ends after this long without a question
	claudeFollowFor = 8 * time.Second // the follow-up window after an answer
	claudeRecheck   = time.Second     // a done answer's clock looks at the mouse this often (answerClock)
)

// claudeConv is one Claude Code conversation (claudecode.Proc; a fake in tests).
type claudeConv interface {
	Ask(ctx context.Context, question string, on func(claudecode.Line)) (claudecode.ResultInfo, error)
	Alive() bool
	Close()
	SessionID() string // Claude Code's id for it ("" until it said it)
}

// The Claude Code backend (variables for tests).
var (
	claudeFind    = claudecode.Find
	claudeVersion = claudecode.Version
	claudeStart   = func(o claudecode.Options) (claudeConv, error) {
		p, err := claudecode.Start(o)
		if err != nil {
			return nil, err
		}
		return p, nil
	}
	claudeDir = func() string { return filepath.Join(platform.DataDir(), "claude") }
	// claudeDenyDirs are Orbit's own folders (its config with the pairing records and tokens, its data): Claude Code
	// never reads them, but for the folders it works in inside them (claudecode.Options.Deny).
	claudeDenyDirs = func() []string { return []string{platform.ConfigDir(), platform.DataDir()} }
)

// claudeWorkDir is the folder Claude Code works in when the user chose none: an empty one of Orbit's, so that it
// reads only the Orbit Notes vault (added) and what the user chose, never the whole home folder.
func claudeWorkDir() string { return filepath.Join(claudeDir(), "work") }

// claudeHoldsHome: folder dir is the home folder or one above it (Windows and macOS ignore letter case).
func claudeHoldsHome(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || dir == "" {
		return false
	}
	if goos != "linux" {
		home, dir = strings.ToLower(home), strings.ToLower(dir)
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(home))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// claudeState is asking Claude's part of voiceState.
type claudeState struct {
	mu       sync.Mutex
	conv     claudeConv  // the conversation (nil = none)
	noWeb    bool        // conv was started without the web (claudecode.Options.NoWeb): it has had a meeting's words
	idle     *time.Timer // ends it after claudeIdle
	run      *claudeRun  // the question being answered (nil = none)
	runs     int         // questions asked (a run's id)
	follow   time.Time   // a follow-up may come without "Orbit" until then
	answer   string      // the answer on the card ("" = no card)
	card     platform.IslandCard
	hide     *time.Timer    // the done answer's clock (claudeTick): ends the follow-up window, takes the card away
	gen      int            // the card's generation: a new question, a hide or a stop makes every older show stale
	showMu   sync.Mutex     // one show or hide of the answer card at a time, each checked against gen (claudeCard)
	clock    answerClock    // the done answer's time left (voice_claude_stay.go)
	kept     bool           // the answer was clicked: it stays until it's closed
	doing    string         // what Claude does while it answers, for the status pill ("" = thinking)
	startMu  sync.Mutex     // one Start at a time
	answers  sync.WaitGroup // answer goroutines, and their wait for the voice (tests wait for them)
	foundAt  time.Time      // when found / version were checked
	foundOK  bool
	version  string
	pillMine bool // the voice pill says what Claude does ("Claude is thinking…")

	meet *meetSess // the meeting's session (meet_session.go; nil = none)

	wsl wslState // what WSL said (voice_claude_where.go)

	ask claudeAskState // the plain conversation's MCP servers (voice_claude_mcpask.go)

	// the chat (voice_claude_chat.go): the plain conversation's record, the meeting's, and the conversations that
	// ended (read from their file once)
	chat     *claudeChat
	meetChat *claudeChat
	past     []chatPast
	pastRead bool
	saveMu   sync.Mutex // one write of that file at a time
}

type claudeRun struct {
	id     int
	q      string // the question as shown and logged
	cancel context.CancelFunc
	done   chan struct{} // closed when its answer is over: the next question waits for it (one at a time)
	// send is what goes to Claude, made once its conversation is known (nil: q); a meeting's answer sends the
	// meeting's words, which are never shown in the recent list or logged
	send func(conv claudeConv) string
	// conv is the conversation it goes to (nil: the running one, claudeConvNow): a meeting's session
	conv    func() (claudeConv, error)
	meeting bool // asked in a meeting: logged without its words
	silent  bool // never read aloud, and no follow-up window after it (a meeting)
	voice   bool // it was spoken
	// meetWords: its conversation carried a meeting's words (one continued from a meeting's): logged without words
	meetWords bool
	gen       int         // the answer card's generation it shows on (claudeState.gen)
	wrote     atomic.Bool // some of the answer was written (claudeWatch)
	// quiet: a sentence Claude took because Orbit didn't know it (voice_fallback.go): logged without its words
	quiet bool
}

// claudeOn: asking Claude is turned on.
func (v *voiceState) claudeOn() bool {
	c := v.s.cfg.Get().Voice
	return c.Enabled && c.Claude.Enabled && !c.Work.NoClaude
}

// claudeOut: Claude is kept out (Settings → Voice → Keep Claude out): nothing is sent to it, whoever asks.
func (v *voiceState) claudeOut() bool { return v.s.cfg.Get().Voice.Work.NoClaude }

// errClaudeOut is the refusal then.
var errClaudeOut = errors.New("Claude is kept out: Settings → Voice")

// claudeOffWhy is why Claude does nothing now: it's kept out, else the text off.
func (v *voiceState) claudeOffWhy(off string) string {
	if v.claudeOut() {
		return errClaudeOut.Error()
	}
	return off
}

// claudeKey is what needs a new Claude Code process when it changes.
func claudeKey(c config.Voice) string {
	if !c.Enabled || !c.Claude.Enabled || c.Work.NoClaude {
		return ""
	}
	return c.Claude.Dir + "\x00" + c.AskModel() + "\x00" + c.MeetModel() + "\x00" + strings.Join(c.Claude.MCP, ",") +
		"\x00" + c.Claude.Where + "\x00" + c.Claude.Distro + "\x00" + c.Claude.WSLDir // another place: a new process there
}

// claudeOptions is how to start Claude Code now: the program, the folder (checked), the model (Opus unless another is
// chosen), the prompt file
// (written each time: it's tiny, and the data folder may have been cleaned), and the Orbit Notes vault as a folder it
// may also read.
func (v *voiceState) claudeOptions() (claudecode.Options, error) {
	return v.claudeOptionsFor(v.s.cfg.Get().Voice.AskModel())
}

// claudeOptionsFor is claudeOptions with another model: the one chosen for that use (config/voice_uses.go).
func (v *voiceState) claudeOptionsFor(model string) (claudecode.Options, error) {
	c := v.s.cfg.Get().Voice.Claude
	c.Model = model
	return v.claudeOptionsWith(c)
}

// claudeOptionsWith is claudeOptions with the settings c.
func (v *voiceState) claudeOptionsWith(c config.VoiceClaude) (claudecode.Options, error) {
	if v.claudeOut() {
		return claudecode.Options{}, errClaudeOut
	}
	if c.Where == config.ClaudeWhereWSL { // inside WSL (voice_claude_where.go)
		return v.claudeWSLOptions(c)
	}
	exe, err := claudeFind()
	if err != nil {
		return claudecode.Options{}, errors.New("Claude Code isn't installed on this PC")
	}
	dir := c.Dir
	if dir == "" {
		if dir = claudeWorkDir(); os.MkdirAll(dir, 0o700) != nil {
			return claudecode.Options{}, errors.New("couldn't make Claude's folder in Orbithread's data folder")
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return claudecode.Options{}, errors.New("Claude's folder isn't there")
	}
	pd := claudeDir()
	prompt := filepath.Join(pd, "prompt.txt")
	if err := os.MkdirAll(pd, 0o700); err != nil {
		return claudecode.Options{}, err
	}
	if err := os.WriteFile(prompt, []byte(v.claudePrompt()), 0o600); err != nil {
		return claudecode.Options{}, err
	}
	o := claudecode.Options{Exe: exe, Dir: dir, Model: c.ModelName(), Prompt: prompt, Deny: claudeDenyDirs(),
		NoFetch: claudeHoldsHome(dir)}
	v.notesGive(&o) // the Orbit Notes vault too, read-only, where Claude Code can be given it (voice_claude_notes.go)
	return o, nil
}

// notesDir is the Orbit Notes vault's folder while it's there ("" = none): Claude may read it too, and meeting answers
// look there first (PROTOCOL 49.7, 49.8).
func (v *voiceState) notesDir() string {
	d := v.s.vaultDir()
	if st, err := os.Stat(d); err != nil || !st.IsDir() || !filepath.IsAbs(d) {
		return ""
	}
	return d
}

// claudeConvNow is the conversation's process: the one running, else a new one. noWeb: the question carries a
// meeting's words (other people's): it goes to a conversation without the web, never to one that has it, and a
// conversation that had them never gets the web back (a new one starts for the next plain question).
func (v *voiceState) claudeConvNow(noWeb bool) (claudeConv, error) {
	if conv := v.workConvNow(noWeb); conv != nil { // on another device (work_claude.go)
		return conv, nil
	}
	return v.claudeConvHere(noWeb)
}

// claudeConvHere is claudeConvNow on this computer.
func (v *voiceState) claudeConvHere(noWeb bool) (claudeConv, error) {
	c := &v.claude
	c.startMu.Lock()
	defer c.startMu.Unlock()
	place := v.claudePlaceNow()
	c.mu.Lock()
	conv, convNoWeb, ask := c.conv, c.noWeb, c.ask.run
	rec := c.chatRec(false) // the conversation goes on (--resume) when its process ended (voice_claude_chat.go)
	noWeb = noWeb || rec.noWeb
	resume := rec.session
	if resume != "" && rec.place.Dir != "" {
		place = rec.place
	}
	c.mu.Unlock()
	if rec.away { // the last answers came from another device: what was said goes with the next question instead
		resume = ""
	}
	if _, away := conv.(*workConv); conv != nil && !away && conv.Alive() && convNoWeb == noWeb {
		if noWeb || v.claudeAskKey(ask.cwd) == ask.key {
			return conv, nil
		}
		// its MCP servers changed (voice_claude_mcpask.go): it ends, and goes on with the new ones
		c.mu.Lock()
		c.chatSync()
		if c.conv == conv {
			c.conv = nil
		}
		if c.chat == rec && rec.session != "" {
			resume = rec.session
			if rec.place.Dir != "" {
				place = rec.place
			}
		}
		c.mu.Unlock()
		conv.Close()
	}
	dir := "" // a conversation that goes on does so in its own folder
	if resume != "" && !place.WSL {
		dir = place.Dir
	}
	o, err := v.claudeOptionsAt(dir)
	if err != nil {
		return nil, err
	}
	o.NoWeb, o.Resume = noWeb, resume
	if o.NoFetch && !noWeb {
		logf("voice: Claude's folder holds the whole home folder: no web fetch in this conversation, web search only")
	}
	// the user's MCP servers, never with other people's words (PROTOCOL 49.17), and Orbit's notes tools when the
	// vault's folder can't be given (voice_claude_notes.go)
	if ask, err = v.claudeAskWrite(&o, noWeb); err != nil {
		return nil, err
	}
	ask.cwd = o.Dir
	conv, err = claudeStart(o)
	if err != nil {
		v.claudeAskDrop(ask)
		return nil, errors.New("couldn't start Claude Code: " + err.Error())
	}
	if ask.dir != "" {
		f := ask
		conv = &askConv{conv, func() { v.claudeAskDrop(f) }} // a pointer: conversations are compared
	}
	if rec.away {
		conv = &pastConv{claudeConv: conv, past: v.workPast(rec)}
	}
	if !noWeb && v.s.cfg.Get().Voice.Claude.MCPAsk != "" {
		logf("voice: Claude's conversation started (MCP servers: %d)", len(ask.names))
	}
	if ask.notesTok != "" {
		logf("voice: Claude reads Orbithread Notes through Orbithread's notes tools: the vault's folder isn't reachable where Claude Code runs")
	}
	c.mu.Lock()
	old := c.conv
	c.conv, c.noWeb, c.ask.run = conv, noWeb, ask
	if c.chat == rec {
		rec.place, rec.noWeb, rec.resuming, rec.away = place, noWeb, resume != "", false
	}
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	v.claudeIdleFrom()
	return conv, nil
}

// claudeIdleFrom (re)starts the idle countdown: the conversation ends claudeIdle from now unless asked again.
func (v *voiceState) claudeIdleFrom() {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idle != nil {
		c.idle.Stop()
	}
	c.idle = time.AfterFunc(claudeIdle, func() {
		c.mu.Lock()
		conv := c.conv
		if c.run != nil || conv == nil {
			c.mu.Unlock()
			return // answering: the answer's end starts it again
		}
		c.chatSync() // the conversation stays: the next question continues it (voice_claude_chat.go)
		c.conv = nil
		c.mu.Unlock()
		conv.Close()
		v.talkClose() // the voice's memory too (the natural voice: about 240 MB); "ask Claude" loads it again
		v.chatSave()
	})
}

// claudeWarm starts Claude Code while the question is still being said ("ask Claude" was just heard): it takes a
// few seconds to get ready. From the listener: never waits.
func (v *voiceState) claudeWarm() {
	if !v.claudeOn() {
		return
	}
	if r := v.meetNow(); r != nil { // during a meeting the question goes to its session (meetQuestion), silently
		v.claude.answers.Add(1)
		go func() {
			defer v.claude.answers.Done()
			v.meetSessGet(r)
		}()
		return
	}
	go v.claudeConvNow(false)
	go v.talkWarm()
}

// claudeBusy reports whether a question is being answered.
func (v *voiceState) claudeBusy() bool {
	v.claude.mu.Lock()
	defer v.claude.mu.Unlock()
	return v.claude.run != nil
}

// claudeFollowing reports whether a question may come without "Orbit" now (the follow-up window).
func (v *voiceState) claudeFollowing() bool {
	if v.meetOn() { // others are talking: never a question without "Orbit"
		return false
	}
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.follow)
}

// claudeAsk asks Claude a spoken question (from the listener: it only hands it over). While a meeting is on, the
// meeting so far goes with it and the answer is silent (meetQuestion).
func (v *voiceState) claudeAsk(q string) {
	r := v.meetQuestion(q)
	r.voice = true
	v.claudeStart(r)
}

// claudeStart asks r (its q, send and silent set). A question asked while another is answered replaces it, and
// the last answer's card goes (its "Listening…" would be wrong from now on). Its id (its turn's in the chat); 0: it
// wasn't asked.
func (v *voiceState) claudeStart(r *claudeRun) int {
	v.mu.Lock()
	training := v.training > 0
	v.shown = "" // the answer takes the island over
	v.mu.Unlock()
	if training || !v.claudeOn() {
		return 0
	}
	c := &v.claude
	c.mu.Lock()
	prev := c.run
	if prev != nil {
		prev.cancel()
	}
	c.runs++
	ctx, cancel := context.WithCancel(context.Background())
	r.id, r.cancel, r.done = c.runs, cancel, make(chan struct{})
	c.run, c.follow = r, time.Time{}
	c.chatAdd(r)
	c.mu.Unlock()
	v.talkStop()   // the last answer, if it's still being read
	v.claudeHide() // the last answer's card (a newer generation: a late show of the one replaced can't bring it back)
	c.mu.Lock()
	r.gen, c.doing = c.gen, ""
	c.mu.Unlock()
	v.claudePill("Claude is thinking…")
	stop := v.claudeWatch(r) // the net: never thinking or writing for good (voice_claude_stay.go)
	c.answers.Add(1)
	go func() {
		defer c.answers.Done()
		defer close(r.done)
		defer stop()
		if prev != nil { // its process is being ended: this one needs a new one
			<-prev.done
		}
		v.claudeAnswer(ctx, r)
	}()
	return r.id
}

// claudePill shows what Claude is doing on the voice pill, until the answer comes.
func (v *voiceState) claudePill(text string) {
	if v.s.statusBeside() { // the status pill's Claude says it (island_status.go): nothing in the island itself
		v.claude.mu.Lock()
		v.claude.doing = text
		v.claude.mu.Unlock()
		v.s.pushIslandStatus()
		return
	}
	v.claude.mu.Lock()
	v.claude.pillMine = true
	v.claude.mu.Unlock()
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: text,
		Accent: "live", Until: time.Now().Add(claudePillFor)}, nil)
}

// claudePillOff takes the pill away if it's still Claude's (not someone's words, said meanwhile).
func (v *voiceState) claudePillOff() {
	c := &v.claude
	c.mu.Lock()
	mine := c.pillMine
	c.pillMine = false
	c.mu.Unlock()
	v.mu.Lock()
	ours := v.shown == ""
	v.mu.Unlock()
	if mine && ours {
		v.s.HideCard(voiceCardID)
	}
}

// current reports whether r is still the question being answered.
func (v *voiceState) current(r *claudeRun) bool {
	v.claude.mu.Lock()
	defer v.claude.mu.Unlock()
	return v.claude.run == r
}

// claudeAnswer gets r's answer onto the island, then keeps it there a while (off the listening loop).
func (v *voiceState) claudeAnswer(ctx context.Context, r *claudeRun) {
	defer r.cancel()
	defer v.chatSave() // its session id, once known (voice_claude_chat.go)
	started := time.Now()
	var conv claudeConv
	var err error
	if r.conv != nil {
		conv, err = r.conv()
	} else {
		conv, err = v.claudeConvNow(r.send != nil) // send: the run carries other people's words
	}
	if ctx.Err() != nil {
		v.claudeLog(r, "cancelled")
		v.chatFinish(r, turnStopped, "", "")
		return
	}
	if err != nil {
		v.claudeFailed(r, err)
		return
	}
	var text strings.Builder
	var shownAt time.Time
	status, toolRan := "", false
	say := sentences{emit: func(s string) { // read aloud as each sentence is done (voice_speak.go)
		if ctx.Err() == nil && !r.silent {
			v.talkSay(r, s)
		}
	}}
	show := func(force bool) {
		if !force && time.Since(shownAt) < claudeShowEvery || !v.current(r) {
			return
		}
		shownAt = time.Now()
		t := claudeClean(text.String())
		if t == "" { // nothing said yet: what Claude does is on the pill
			if status != "" {
				v.claudePill(status)
			}
			return
		}
		if !r.wrote.Swap(true) {
			v.claude.mu.Lock()
			v.claude.doing = "Claude is answering"
			v.claude.mu.Unlock()
			v.s.pushIslandStatus()
		}
		v.claudePillOff()
		v.claudeCard(r.gen, t, true, status, false)
	}
	q := r.q
	if r.send != nil {
		q = r.send(conv)
	}
	res, err := claudeCount{conv, claudeUse(r)}.Ask(ctx, q, func(l claudecode.Line) {
		switch l.Kind {
		case claudecode.Message:
			if toolRan { // what came before the tool was a preamble ("Let me check."): the answer starts again
				text.Reset()
				toolRan = false
				v.chatText(r, "", status)
			}
		case claudecode.Tool:
			status, toolRan = claudecode.ToolStatus(l.Tool), true
			say.flush()
			show(true)
			v.chatText(r, text.String(), status)
		case claudecode.Text:
			text.WriteString(l.Text)
			say.add(l.Text)
			if status != "" {
				status = ""
				show(true)
			} else {
				show(false)
			}
			v.chatText(r, text.String(), status)
		}
	})
	v.claudeIdleFrom()
	if ctx.Err() != nil { // cancelled ("Orbit, stop", Close) or another question took over: whoever did it showed so
		v.claudeLog(r, "cancelled")
		v.chatFinish(r, turnStopped, "", "")
		return
	}
	if err == nil && res.IsError {
		err = errors.New("Claude: " + nonEmpty(strings.TrimSpace(res.Text), "something went wrong"))
	}
	if err != nil && r.conv == nil && v.chatResumeFailed(conv, res, err) {
		err = errors.New("Couldn't continue the conversation. Ask again to start a new one.")
	}
	if err != nil {
		v.claudeFailed(r, err)
		return
	}
	full := nonEmpty(res.Text, text.String())
	answer := claudeClean(full)
	if answer == "" {
		v.claudeFailed(r, errors.New("Claude had no answer"))
		return
	}
	say.flush()
	v.chatFinish(r, turnDone, full, "")
	v.claudeDone(r, answer, time.Since(started))
}

// claudeDone shows a finished answer from its start, then (once it has been read aloud) opens the follow-up window
// and keeps the card for a while.
func (v *voiceState) claudeDone(r *claudeRun, answer string, took time.Duration) {
	c := &v.claude
	c.mu.Lock()
	if c.run != r {
		c.mu.Unlock()
		return
	}
	c.run = nil
	c.mu.Unlock()
	v.s.pushIslandStatus() // Claude's icon goes
	v.claudePillOff()
	v.remember(voiceHeard{Heard: r.q, Intent: "claude", Result: voiceClipN(answer, claudeRecentMax), OK: true, At: v.s.now()})
	v.claudeLog(r, "answered in "+took.Round(100*time.Millisecond).String())
	stay := answerStay(answer) // as long as it takes to read (voice_claude_stay.go)
	follow := v.s.cfg.Get().Voice.Claude.FollowUpOn() && !r.silent
	spoken := v.talkLeft(r)
	if spoken == nil {
		v.claudeListen(r.gen, answer, stay, follow)
		v.followDemand(r, follow)
		return
	}
	// still being read: no "Listening…" yet (the microphone would hear the voice); the card waits for it, and its
	// reading time starts when the voice ends (talkWait at most)
	v.claudeCard(r.gen, answer, false, "", false)
	c.answers.Add(1)
	go func() {
		defer c.answers.Done()
		select {
		case <-spoken:
		case <-time.After(talkWait):
		}
		c.mu.Lock()
		same := c.gen == r.gen && c.answer == answer && c.run == nil // not closed, stopped or replaced meanwhile
		c.mu.Unlock()
		if same {
			v.claudeListen(r.gen, answer, stay, follow)
			v.followDemand(r, follow)
		}
	}()
}

// claudeListen starts a done answer's clock (stay to read it) and opens the follow-up window under it (follow).
func (v *voiceState) claudeListen(gen int, answer string, stay time.Duration, follow bool) {
	c := &v.claude
	now := time.Now()
	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		return
	}
	c.clock = newAnswerClock(now, stay)
	if follow {
		c.follow = now.Add(claudeFollowFor)
	}
	c.mu.Unlock()
	v.claudeCard(gen, answer, false, "", follow)
	v.claudeLater(min(claudeRecheck, stay), func() { v.claudeTick(gen) })
}

// followDemand listens for a follow-up to r's answer when nothing else does (PROTOCOL 49.22): with voice listening on
// demand the microphone is opened for the follow-up window only, after a spoken question only (a typed one never opens
// it); a shortcut pressed meanwhile takes it over.
func (v *voiceState) followDemand(r *claudeRun, follow bool) {
	if !follow || !r.voice || v.s.cfg.Get().Voice.Live() || v.status().Listening || v.meetOn() {
		return // the listener hears it (claudeFollowing)
	}
	v.keyStartFor(keyForFollow)
}

// claudeTick moves a done answer's clock on: "Listening…" goes when the follow-up window closes, the card goes when
// its time is up — held while the mouse is on the island, never for one that's kept (clicked, or island.answerStay
// "closed").
func (v *voiceState) claudeTick(gen int) {
	c := &v.claude
	now := time.Now()
	kept := v.s.cfg.Get().Island.AnswersKept()
	pointer := claudePointer()
	c.mu.Lock()
	if c.gen != gen || c.run != nil || c.answer == "" {
		c.mu.Unlock()
		return
	}
	text, following := c.answer, now.Before(c.follow)
	relabel := c.card.Accent == "live" && !following
	kept = kept || c.kept
	left := c.clock.step(now, pointer)
	c.mu.Unlock()
	if relabel {
		v.claudeCard(gen, text, false, "", false)
	}
	if !kept && left <= 0 {
		v.claudeHideGen(gen)
		return
	}
	next := claudeRecheck
	if !kept {
		next = min(next, left)
	}
	if following {
		next = min(next, c.follow.Sub(now))
	} else if kept {
		return // nothing changes by itself any more: it stays until it's closed
	}
	v.claudeLater(max(next, 10*time.Millisecond), func() { v.claudeTick(gen) })
}

// claudeLater runs f after d (one pending at a time: a newer answer replaces it).
func (v *voiceState) claudeLater(d time.Duration, f func()) {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hide != nil {
		c.hide.Stop()
	}
	c.hide = time.AfterFunc(d, f)
}

// claudeCard shows the answer card: text (tail: still coming, its newest lines show), a status at the title's
// right, and "Listening…" in the live colour while a follow-up may come.
func (v *voiceState) claudeCard(gen int, text string, tail bool, status string, listening bool) {
	card := platform.IslandCard{ID: claudeCardID, Kind: "info", Icon: "message", Title: "Claude", Style: platform.CardStyleAnswer,
		Text: text, Tail: tail, Note: status, Pin: true, Buttons: []platform.IslandButton{{ID: "reply", Label: "Reply"}, {ID: "copy", Label: "Copy"}, {ID: "close", Label: "Close"}}}
	c := &v.claude
	c.showMu.Lock() // checked and shown in one go: a hide or a newer question can't come between (a stale card stuck for good)
	defer c.showMu.Unlock()
	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		return
	}
	if c.kept && !tail {
		card.Note = "Pinned"
	}
	if listening {
		card.Accent, card.Note = "live", "Listening…"
	}
	c.answer, c.card = text, card
	c.mu.Unlock()
	v.s.ShowCard(card, v.claudeButton)
}

// claudeButton is a click on the answer card: Reply (the chat opens in the Orbit window; the card stays), Copy (the
// card stays), Close or a dismissal (an answer still coming stops).
func (v *voiceState) claudeButton(id string) {
	c := &v.claude
	if id == "reply" || id == "copy" || id == "pin" {
		c.mu.Lock()
		text, card, gen := c.answer, c.card, c.gen
		pinned := id == "pin" && !c.kept && c.run == nil && text != ""
		if pinned { // a click on the answer itself: it stays until it's closed
			c.kept = true
		}
		c.mu.Unlock()
		switch {
		case id == "reply":
			v.s.Show(SheetIntent("claude", ""))
		case id == "copy" && text != "" && !v.s.opt.Demo:
			if err := v.s.opt.Desktop.SetClipboard(text); err != nil {
				logf("voice: couldn't copy Claude's answer: %v", err)
			}
		}
		if pinned {
			v.claudeCard(gen, text, false, "", card.Accent == "live")
			return
		}
		c.showMu.Lock() // a click takes a card away: put it back, unless it was hidden or replaced meanwhile
		c.mu.Lock()
		same := c.gen == gen && card.ID != ""
		c.mu.Unlock()
		if same {
			v.s.ShowCard(card, v.claudeButton)
		}
		c.showMu.Unlock()
		return
	}
	v.claudeStop()
}

// claudeStop cancels the question being answered and takes the answer card away ("Orbit, stop", Close). false:
// nothing was going on.
func (v *voiceState) claudeStop() bool {
	c := &v.claude
	c.mu.Lock()
	r := c.run
	up := c.answer != "" || r != nil
	c.run, c.follow = nil, time.Time{}
	c.mu.Unlock()
	v.talkStop()
	if r != nil {
		r.cancel() // its answer logs it
		v.s.pushIslandStatus()
	}
	if up {
		v.claudePillOff()
		v.claudeHide()
	}
	return up
}

// claudeHide takes the answer card away (a new generation: whatever was about to show it again doesn't).
func (v *voiceState) claudeHide() {
	c := &v.claude
	c.showMu.Lock()
	defer c.showMu.Unlock()
	c.mu.Lock()
	c.gen++
	c.answer, c.card, c.follow, c.kept = "", platform.IslandCard{}, time.Time{}, false
	if c.hide != nil {
		c.hide.Stop()
		c.hide = nil
	}
	c.mu.Unlock()
	v.s.HideCard(claudeCardID)
}

// claudeHideGen takes the answer card away if it is still generation gen's (its time is up).
func (v *voiceState) claudeHideGen(gen int) {
	c := &v.claude
	c.mu.Lock()
	same := c.gen == gen
	c.mu.Unlock()
	if same {
		v.claudeHide()
	}
}

// claudeFailed says on the island that r couldn't be answered.
func (v *voiceState) claudeFailed(r *claudeRun, err error) { v.claudeFailedFor(r, err, claudeErrShow) }

// claudeFailedFor says it for show. What was shown of the answer goes with it: a part of an answer stopped by a
// timeout or a process that died would otherwise stay on the island for good (nothing else takes it away).
func (v *voiceState) claudeFailedFor(r *claudeRun, err error, show time.Duration) {
	c := &v.claude
	c.mu.Lock()
	if c.run != r {
		c.mu.Unlock()
		v.chatFinish(r, turnStopped, "", "")
		return
	}
	c.run = nil
	c.mu.Unlock()
	v.s.pushIslandStatus()
	v.talkStop()   // a failed answer says nothing aloud (a preamble may have started)
	v.claudeHide() // the part of the answer shown, if any
	msg := err.Error()
	v.chatFinish(r, turnError, "", msg)
	v.claudeLog(r, "failed: "+msg)
	v.remember(voiceHeard{Heard: r.q, Intent: "claude", Result: msg, At: v.s.now()})
	v.claude.mu.Lock()
	v.claude.pillMine = true
	v.claude.mu.Unlock()
	v.mu.Lock()
	v.shown = ""
	v.mu.Unlock()
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: voiceClipN(msg, 80),
		Accent: "bad", Until: time.Now().Add(show)}, nil)
}

// claudeLog is the one log line of a question (as commands are logged: what was said, and how it went). A meeting's
// questions are logged without words: neither the question nor anything Claude said.
func (v *voiceState) claudeLog(r *claudeRun, how string) {
	if r.quiet {
		logf("voice: Claude answered a sentence Orbithread didn't know: %s", how)
		return
	}
	if r.meeting || r.meetWords {
		if strings.HasPrefix(how, "failed: Claude: ") {
			how = "failed: Claude said it couldn't answer"
		}
		logf("voice: asked Claude in a meeting: %s", how)
		return
	}
	logf("voice: asked Claude %q: %s", r.q, how)
}

// claudeShutdown ends everything: the answer, the card, the conversation (asking turned off, Orbit stopping).
func (v *voiceState) claudeShutdown() {
	v.claudeStop()
	v.claudeEnd()
	v.talkClose()
}

// claudeEnd ends the conversation and its process, and a meeting's session (its folder, model or servers changed;
// shutting down).
func (v *voiceState) claudeEnd() {
	v.meetSessEnd()
	v.claudeEndPlain(nil) // the conversation goes to the past list (voice_claude_chat.go)
}

// claudeStatus is whether Claude Code is installed, and its version (checked now and then: it runs it).
func (v *voiceState) claudeStatus() (bool, string) {
	if v.s.cfg.Get().Voice.Claude.Where == config.ClaudeWhereWSL { // Claude Code in WSL (voice_claude_where.go)
		return v.claudeWSLStatus()
	}
	c := &v.claude
	c.mu.Lock()
	ok, ver, at := c.foundOK, c.version, c.foundAt
	c.mu.Unlock()
	keep := claudeCheckNone
	if ok {
		keep = claudeCheckOK
	}
	if !at.IsZero() && time.Since(at) < keep {
		return ok, ver
	}
	exe, err := claudeFind()
	ok, ver = err == nil, ""
	if ok {
		ver, _ = claudeVersion(exe)
		ver = strings.TrimSpace(strings.TrimSuffix(ver, "(Claude Code)"))
	}
	c.mu.Lock()
	c.foundOK, c.version, c.foundAt = ok, ver, time.Now()
	c.mu.Unlock()
	return ok, ver
}

// voiceClipN shortens s to n runes.
func voiceClipN(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

var (
	mdMarks  = regexp.MustCompile("\\*\\*|__|`+")
	mdHeads  = regexp.MustCompile(`(?m)^\s{0,3}(#{1,6}|[-*•]|\d+[.)])\s+`)
	mdSpaces = regexp.MustCompile(`\s+`)
)

// claudeClean is an answer for the card: Markdown's marks dropped (asked for plain text, Claude still uses some),
// on one line.
func claudeClean(s string) string {
	s = mdHeads.ReplaceAllString(s, "")
	s = mdMarks.ReplaceAllString(s, "")
	return strings.TrimSpace(mdSpaces.ReplaceAllString(s, " "))
}

// sentences cuts a streaming answer into sentences for emit, in order: at ". ", "! ", "? ", "। " (Hindi's full stop)
// or a line break.
type sentences struct {
	buf  string
	emit func(string)
}

func (s *sentences) add(t string) {
	s.buf += t
	for {
		i := strings.IndexFunc(s.buf, func(r rune) bool { return r == '\n' })
		for j := 0; j+1 < len(s.buf); j++ {
			c, n := s.buf[j], 1
			if strings.HasPrefix(s.buf[j:], "।") {
				c, n = '.', len("।")
			}
			if (c == '.' || c == '!' || c == '?') && j+n < len(s.buf) && (s.buf[j+n] == ' ' || s.buf[j+n] == '\n') {
				if i < 0 || j+n-1 < i {
					i = j + n - 1
				}
				break
			}
		}
		if i < 0 {
			return
		}
		s.out(s.buf[:i+1])
		s.buf = s.buf[i+1:]
	}
}

// flush emits what's left (the answer ended, or a tool runs).
func (s *sentences) flush() {
	s.out(s.buf)
	s.buf = ""
}

func (s *sentences) out(t string) {
	if t = claudeClean(t); t != "" && s.emit != nil {
		s.emit(t)
	}
}
