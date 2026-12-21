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
)

// workReader reads stretches of sound on another device (PROTOCOL 61), and here when no device does: nothing said is
// lost, whatever happens to the helper. The sound of a stretch stays in this computer's memory (a meeting's in its
// recording too) until its words are here, so a stretch a helper didn't answer is read again, on the next device or by
// this one. It stays with one device while that one answers, so a sentence isn't split between two.
//
// This computer's own model isn't loaded until it's needed.
type workReader struct {
	v    *voiceState
	kind string // config.WorkDictation or WorkMeetings
	// model is the speech model chosen here for this use ("" = the light one): a helper that has it reads with it, else
	// with its own
	model string
	lang  string
	use   string           // what readings here are counted as (usage.go)
	lost  func(why string) // the device in use stopped answering (once a device)

	mu   sync.Mutex
	plan []string // a dictation's devices, chosen when it started: Automatic doesn't move it halfway
	dev  string   // the device in use ("" = none yet, or here)
	eng  heavyReader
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
	if plan != nil && s.cfg.Get().Voice.Work.Where(r.kind) == config.WorkAuto {
		ids = slices.DeleteFunc(slices.Clone(plan), func(id string) bool { p, _ := s.workKnown(id); return time.Now().Before(p.down) })
	}
	if dev != "" && slices.Contains(ids, dev) && ids[0] != dev { // stay with it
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
		rctx, cancel := context.WithTimeout(wctx, workWait(p, r.model, len(samples)))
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
	text, err := r.readHere(samples, lang)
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
func (r *workReader) readHere(samples []float32, lang string) (string, error) {
	if r.model == "" || r.model == config.SpeechLight {
		return "", errWorkHere
	}
	r.mu.Lock()
	if r.eng == nil && r.why == "" {
		if r.eng, r.free, r.why = r.v.speechOpen(r.model); r.eng == nil {
			logf("heavy work: %s", r.why)
		}
	}
	eng := r.eng
	r.mu.Unlock()
	if eng == nil {
		return "", errWorkHere
	}
	t0 := time.Now()
	text, err := heavyCommand{v: r.v, eng: eng, wait: heavyWait(r.model), model: r.model, use: r.use, lang: lang}.Transcribe(samples)
	if err == nil {
		r.v.s.workNoted(r.model, len(samples), time.Since(t0))
	}
	return text, err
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
	r.eng, r.free, r.why, r.dev = nil, nil, "", ""
	r.mu.Unlock()
	if free != nil {
		free()
	}
}
