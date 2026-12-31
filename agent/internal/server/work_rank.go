// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"math"
	"slices"
	"time"

	"orbit/internal/config"
	"orbit/internal/voice"
)

// Automatic (PROTOCOL 61): which device does a job. The paired PCs that can do it are ranked by how long it would take
// there now: the measured speed of the speech model it would read with, how busy the processor and the device are, how
// much memory is left, whether it runs on battery, and the way there (sound takes longer through a relay of Tailscale's:
// a device it reaches straight comes first unless the other is much quicker). The graphics card doesn't count: the speech models
// run on the processor. What is known of the devices is at most workFresh old (watchWork), so the choice follows them:
// one that goes off, gets busy or is unplugged falls back at the next job.
//
//   - The devices the person put in order come first, in that order; the ones left out aren't used.
//   - A dictation stays here when this computer reads it well by itself (workSwift) or no device is quicker, and it isn't
//     low on battery: nothing is faster than not sending it.
//   - A meeting goes away when a device is quicker, or this computer runs on battery.
//   - Claude's work stays here unless Claude Code isn't on this computer, or it runs on battery, is short of memory or
//     has no processor to spare.
//   - A device that fails is skipped for workDown; the next one does the job, and in the end this computer.

const (
	workSwift    = 1500 // ms for 10 s of sound: a computer this quick reads its dictations itself
	workLow      = 25   // % of battery below which an unplugged device isn't used, and this one hands work over
	workGuess    = 4000 // ms, for a speech model nobody measured yet: behind every measured one that is any good
	workFull     = 0.85 // of the processor in use: this computer hands Claude's work over
	workMemLeast = 1 << 30
	workMemTight = 3 << 30
)

// workEstimate is how long device o would take for 10 s of sound with model want (0: it can't, or shouldn't). heavy: a
// device with nothing but the light model doesn't count.
func workEstimate(o workOffer, want string, heavy bool, rtt time.Duration) float64 {
	ms, any := 0, false
	for _, m := range o.Models {
		if heavy && m.ID == config.SpeechLight {
			continue
		}
		any = true
		if m.ID == want { // what it would read with
			ms = m.Ms
			break
		}
		if m.Ms > 0 && (ms == 0 || m.Ms < ms) {
			ms = m.Ms
		}
	}
	if !any {
		return 0
	}
	if ms == 0 {
		ms = workGuess
	}
	est := float64(ms)
	if o.CPU > 0 {
		est /= max(0.1, 1-o.CPU)
	}
	est *= float64(1 + o.Jobs) // they take turns
	if o.MemFree > 0 {
		if o.MemFree < workMemLeast {
			return 0
		}
		if o.MemFree < workMemTight {
			est *= 1.5
		}
	}
	if b := o.Battery; b != nil && !b.Plugged {
		if b.Level < workLow {
			return 0
		}
		est *= 1.5
	}
	return est + 4*float64(rtt.Milliseconds()) // there, back, and the sound's way
}

// workOnline: the device is there now (tests replace it).
var workOnline = func(s *Server, id string) bool {
	d, ok := s.reg.Device(id)
	return ok && d.Online
}

// workRanked puts the paired PCs in the order Automatic tries them for kind; the ones that can't do it now are left out.
func (s *Server) workRanked(kind string) []string {
	c := s.cfg.Get().Voice
	type dev struct {
		id    string
		place int
		est   float64
	}
	var devs []dev
	for _, d := range s.workPaired() {
		p, ok := s.workKnown(d.ID)
		if !ok || slices.Contains(c.Work.Out, d.ID) || p.at.IsZero() || time.Since(p.at) > workFresh || time.Now().Before(p.down) ||
			workAble(p, kind) != "" || !p.offer.Allowed && !p.offer.Asks {
			continue
		}
		if !workOnline(s, d.ID) {
			continue
		}
		est := workThere(c, kind, p)
		if est == 0 {
			continue
		}
		place := slices.Index(c.Work.Order, d.ID)
		if place < 0 {
			place = math.MaxInt
		}
		devs = append(devs, dev{d.ID, place, est})
	}
	slices.SortStableFunc(devs, func(a, b dev) int { return cmp.Or(cmp.Compare(a.place, b.place), cmp.Compare(a.est, b.est)) })
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.id
	}
	return ids
}

// workSwitch: a job of many stretches moves from device dev to better now. Only when that one is much quicker, or put
// in front by hand: moving has a cost, its model may not be loaded.
func (s *Server) workSwitch(kind, dev, better string) bool {
	c := s.cfg.Get().Voice
	if slices.Contains(c.Work.Order, better) {
		return true
	}
	a, _ := s.workKnown(dev)
	b, _ := s.workKnown(better)
	now := workThere(c, kind, a)
	return now == 0 || workThere(c, kind, b) < now/2
}

// workThere is workEstimateFor for a kind on device p, with the time its sound takes through a relay.
func workThere(c config.Voice, kind string, p workPeer) float64 {
	est := workEstimateFor(c, kind, p.offer, p.rtt)
	if est == 0 || kind == config.WorkPrompts { // text is small
		return est
	}
	return est + float64(p.way(10*voice.Rate).Milliseconds())
}

// workEstimateFor is workEstimate for a kind; Claude's work counts as a fixed amount of it.
func workEstimateFor(c config.Voice, kind string, o workOffer, rtt time.Duration) float64 {
	if kind == config.WorkPrompts {
		o.Models = []workModel{{ID: config.WorkPrompts, Ms: 1000}}
		return workEstimate(o, config.WorkPrompts, false, rtt)
	}
	return workEstimate(o, workModelFor(c, kind), true, rtt)
}

// workModelFor is the speech model chosen here for a kind.
func workModelFor(c config.Voice, kind string) string {
	if workAs(kind) == config.WorkMeetings {
		return c.MeetSpeech()
	}
	return c.DictSpeech()
}

// workAuto is Automatic's answer for kind: the devices to try in order, none when this computer does it itself.
func (s *Server) workAuto(kind string) []string {
	ids := s.workRanked(kind)
	if len(ids) == 0 {
		return nil
	}
	a := s.workAsks()
	a.mu.Lock()
	here := a.here
	a.mu.Unlock()
	if here == nil { // not looked at yet: a moment after the start
		return nil
	}
	c := s.cfg.Get().Voice
	if kind == config.WorkPrompts { // the thinking is done at Anthropic: another device only helps when this one is short
		b := here.Battery
		if !here.Claude || b != nil && !b.Plugged || here.CPU > workFull || here.MemFree > 0 && here.MemFree < workMemLeast {
			return ids
		}
		return nil
	}
	want := workModelFor(c, kind)
	have := want != config.SpeechLight && slices.ContainsFunc(here.Models, func(m workModel) bool { return m.ID == want })
	if !have { // only the light model reads here: a better one elsewhere is what Automatic is for
		return ids
	}
	if ms := s.workMs(want); ms > 0 { // measured since
		for i := range here.Models {
			if here.Models[i].ID == want {
				o := *here
				o.Models = []workModel{{ID: want, Ms: ms}}
				here = &o
				break
			}
		}
	}
	est := workEstimate(*here, want, true, 0)
	if est == 0 { // low on battery or memory
		return ids
	}
	p, _ := s.workKnown(ids[0])
	better := slices.Contains(c.Work.Order, ids[0]) || workThere(c, kind, p) < est
	if kind == config.WorkMeetings {
		battery := here.Battery != nil && !here.Battery.Plugged
		if battery || better {
			return ids
		}
		return nil
	}
	if est <= workSwift || s.workMs(want) == 0 || !better { // quick enough, not measured yet, or no quicker there
		return nil
	}
	return ids
}
