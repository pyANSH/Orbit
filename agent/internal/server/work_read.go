// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// workReader reads stretches of sound on another device (PROTOCOL 61), and here when no device does: nothing said is
// lost, whatever happens to the helper. The sound of a stretch stays in this computer's memory (a meeting's in its
// recording too) until its words are here, so a stretch a helper didn't answer is read again, on the next device or by
// this one. It stays with one device while that one answers, so a sentence isn't split between two.
//
// This computer's own model isn't loaded until it's needed.
type workReader struct {
	v    *voiceState
	kind string // config.WorkDictation, WorkMeetings or WorkPhoneMeetings (read as a meeting there, workAs)
	// model is the speech model chosen here for this use ("" = the light one): a helper that has it reads with it, else
	// with its own
	model string
	lang  string
	use   string           // what readings here are counted as (usage.go)
	lost  func(why string) // the device in use stopped answering (once a device)
	// local reads with this computer's own model eng (id: which it is), for a meeting; nil: as a dictation, where the
	// light model's reading stands when there is no other (errWorkHere)
	local func(ctx context.Context, eng voice.Transcriber, id string, samples []float32) (string, error)

	mu   sync.Mutex
	plan []string // a dictation's devices, chosen when it started: Automatic doesn't move it halfway
	dev  string   // the device in use ("" = none yet, or here)
	eng  voice.Transcriber
	id   string // … which it is
	free func()
	why  string // the model couldn't be loaded here
}

var errWorkHere = errors.New("no device reads it: the light model does")

func (r *workReader) Transcribe(samples []float32) (string, error) {
	return r.TranscribeLang(samples, r.lang)
}

func (r *workReader) TranscribeLang(samples []float32, lang string) (string, error) {
	return r.read(context.Background(), samples, lang)
}

// read reads samples: on the device in use, else on the next that can, else here.
func (r *workReader) read(ctx context.Context, samples []float32, lang string) (string, error) {
	s := r.v.s
	r.mu.Lock()
	dev, plan := r.dev, r.plan
	r.mu.Unlock()
	ids := s.workCan(r.kind)
	if plan != nil && s.cfg.Get().Voice.Work.Effective(r.kind) == config.WorkAuto {
		ids = slices.DeleteFunc(slices.Clone(plan), func(id string) bool { p, _ := s.workKnown(id); return time.Now().Before(p.down) })
	}
	if dev != "" && slices.Contains(ids, dev) && ids[0] != dev && !s.workSwitch(r.kind, dev, ids[0]) { // stay with it
		ids = append([]string{dev}, slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == dev })...)
	}
	why := ""
	for _, id := range ids {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		p, _ := s.workKnown(id)
		if time.Since(p.at) > workFresh { // nothing heard of it lately: is it there, and by which way?
			if p = s.workLookAt(ctx, id); p.err != "" {
				why = p.err
				s.workFailed(id)
				r.gone(id, dev, p.err)
				continue
			}
		}
		wctx, stop := context.WithCancelCause(ctx)
		rctx, cancel := context.WithTimeout(wctx, workWait(p, r.kind, r.model, len(samples)))
		go s.workAlive(rctx, id, stop)
		t0 := time.Now()
		out, err := s.workRead(rctx, id, r.model, lang, r.kind, samples)
		if c := context.Cause(wctx); err != nil && c != nil {
			err = c
		}
		cancel()
		stop(nil)
		if err == nil {
			r.mu.Lock()
			r.dev = id
			r.mu.Unlock()
			s.workRan(r.kind, id, int(time.Since(t0).Milliseconds()), "")
			return out.Text, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("it took too long")
		}
		why = err.Error()
		s.workFailed(id)
		r.gone(id, dev, why)
	}
	r.mu.Lock()
	r.dev = ""
	r.mu.Unlock()
	t0 := time.Now()
	text, err := r.readHere(ctx, samples, lang)
	s.workRan(r.kind, "", int(time.Since(t0).Milliseconds()), why)
	return text, err
}

// gone says that a device isn't used any more: in the log, and to lost when it was the one in use or the first tried.
func (r *workReader) gone(id, dev, why string) {
	d, _ := r.v.s.cfg.Get().Device(id)
	logf("heavy work: %s: %s: %s", r.kind, d.Name, why)
	if r.lost != nil && (dev == "" || dev == id) {
		if !strings.Contains(why, d.Name) {
			why = d.Name + ": " + why
		}
		r.lost(why)
	}
}

// readHere reads samples with this computer's own model, loaded now if it wasn't (errWorkHere: the light one is all
// there is, and its reading stands).
func (r *workReader) readHere(ctx context.Context, samples []float32, lang string) (string, error) {
	light := r.model == "" || r.model == config.SpeechLight
	if light && r.local == nil {
		return "", errWorkHere
	}
	r.mu.Lock()
	if r.eng == nil && r.why == "" {
		r.open(light)
	}
	eng, id, why := r.eng, r.id, r.why
	r.mu.Unlock()
	switch {
	case eng == nil && r.local == nil:
		return "", errWorkHere
	case eng == nil:
		return "", errors.New(why)
	}
	t0 := time.Now()
	var text string
	var err error
	if r.local != nil {
		text, err = r.local(ctx, eng, id, samples)
	} else {
		text, err = heavyCommand{v: r.v, eng: eng.(heavyReader), wait: heavyWait(r.model), model: r.model, use: r.use, lang: lang}.Transcribe(samples)
	}
	if err == nil && id != config.SpeechLight && r.local == nil {
		r.v.s.workNoted(id, len(samples), time.Since(t0))
	}
	return text, err
}

// open loads the model chosen here; a meeting's reader has the light one when that can't be (r.mu held).
func (r *workReader) open(light bool) {
	why := ""
	if !light {
		eng, free, w := r.v.speechOpen(r.model)
		if eng != nil {
			r.eng, r.id, r.free = eng, r.model, free
			return
		}
		logf("heavy work: %s", w)
		why = w
	}
	if r.local != nil {
		eng, err := r.v.acquire()
		if err == nil {
			r.eng, r.id, r.free = eng, config.SpeechLight, r.v.release
			return
		}
		why = "couldn't load the speech model: " + err.Error()
	}
	r.why = why
}

// warm tells the device that will read that sound is coming, so its model is loaded by then.
func (r *workReader) warm(ids []string) {
	s := r.v.s
	for _, id := range ids {
		if err := s.workWarm(id, r.model, r.lang, r.kind); err == nil {
			return
		} else if r2, ok := errors.AsType[workRefused](err); ok {
			logf("heavy work: %s: %s", r.kind, r2.why)
		}
		return
	}
}

// begin starts a job on the devices ids, as chosen now.
func (r *workReader) begin(ids []string) {
	r.mu.Lock()
	r.plan, r.dev = ids, ""
	r.mu.Unlock()
	go r.warm(ids)
}

// Close lets go of the model loaded here.
func (r *workReader) Close() {
	r.mu.Lock()
	free := r.free
	r.eng, r.id, r.free, r.why, r.dev = nil, "", nil, "", ""
	r.mu.Unlock()
	if free != nil {
		free()
	}
}

// ---- meetings ------------------------------------------------------------------------------------------------------

// workMeeting is a reader for the meeting that runs now, when meetings are read on another device (nil: they're read
// here). Every stretch goes to the device that is best then; the recording stays on this computer, and what no device
// answers for is read here.
func (v *voiceState) workMeeting(c config.Voice) *workReader {
	if v.s.opt.Demo || c.Work.Effective(config.WorkMeetings) == config.WorkHere {
		return nil
	}
	r := &workReader{v: v, kind: config.WorkMeetings, model: c.MeetSpeech(), use: useMeeting, lost: v.workMeetLost,
		local: func(ctx context.Context, eng voice.Transcriber, id string, samples []float32) (string, error) {
			if id == config.SpeechLight {
				return speechCounted(eng, id, useMeeting).Transcribe(samples)
			}
			return v.heavyRead(ctx, speechCounted(eng, id, useMeeting), samples, false) // the listener's commands go first
		}}
	go r.warm(v.s.workCan(config.WorkMeetings))
	return r
}

// workPass is workMeeting for a pass over a recording (voice_catchup.go): with the model the pass has, and here only
// when nothing live needs the processor. kind is config.WorkMeetings, or WorkPhoneMeetings for a recording a phone
// sent (meet_phone.go): each goes where its own choice says.
func (v *voiceState) workPass(model, kind string) *workReader {
	if v.s.opt.Demo || v.s.cfg.Get().Voice.Work.Effective(kind) == config.WorkHere {
		return nil
	}
	return &workReader{v: v, kind: kind, model: model, use: useMeeting,
		local: func(ctx context.Context, eng voice.Transcriber, _ string, samples []float32) (text string, err error) {
			if err := v.heavy.gate.enterBack(ctx, eng, !catchSide(eng), v.catchLive, v.catchSlots); err != nil {
				return "", err
			}
			defer v.heavy.gate.leaveBack(eng)
			catchLow(func() { text, err = speechCtx(ctx, eng).Transcribe(samples) })
			return text, err
		}}
}

const workCardID = "voice-work"

// workMeetLost says on the island that the meeting is read here now.
func (v *voiceState) workMeetLost(why string) {
	v.s.ShowCard(platform.IslandCard{ID: workCardID, Kind: "info", Icon: "mic", Title: "The meeting is read on this computer now",
		Text: why, Until: time.Now().Add(8 * time.Second)}, nil)
}
