// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"slices"
)

// Heavy work on another paired computer (PROTOCOL 61): where dictations and meetings are read, Claude's prompts run,
// agents' jobs run and recordings from a phone are read. One Processing device (Device) decides for all of it; each
// kind may keep its own choice (an override, Settings → Processing device → Advanced).

// Where a kind of heavy work runs: VoiceWork.Device is "" (this computer), WorkAuto or a paired computer's id; a
// kind's own value is WorkSame (follow Device), WorkThis, WorkAuto or an id.
const (
	WorkSame = ""     // a kind: the same as the Processing device
	WorkThis = "here" // a kind: this computer, whatever the Processing device is
	WorkAuto = "auto" // the strongest device that can now, or this one
	// WorkHere is this computer as Effective says it (and Device's default)
	WorkHere = ""
)

// The kinds of heavy work.
const (
	WorkDictation     = "dictation"
	WorkMeetings      = "meetings"
	WorkPrompts       = "prompts"
	WorkJobs          = "jobs"          // agents' jobs (pc_job_run) named without a device
	WorkPhoneMeetings = "phoneMeetings" // recordings a phone sends this computer
)

// WorkKinds are the kinds, as shown.
var WorkKinds = []string{WorkDictation, WorkMeetings, WorkPrompts, WorkJobs, WorkPhoneMeetings}

// workVersion is VoiceWork.Version now: configs from before the Processing device have none (fix migrates them).
const workVersion = 1

// VoiceWork is where heavy work runs. All of it is on this computer until chosen.
type VoiceWork struct {
	// Device is the Processing device: "" this computer, WorkAuto, or a paired computer's id
	Device        string `json:"device,omitempty"`
	Dictation     string `json:"dictation,omitempty"`
	Meetings      string `json:"meetings,omitempty"`
	Prompts       string `json:"prompts,omitempty"`
	Jobs          string `json:"jobs,omitempty"`
	PhoneMeetings string `json:"phoneMeetings,omitempty"`
	// Order are the devices put first by hand (ids), for WorkAuto; the others follow, strongest first
	Order []string `json:"order,omitempty"`
	// Out are the devices left out of WorkAuto
	Out []string `json:"out,omitempty"`
	// NoClaude keeps Claude out of all of it: dictations, meetings and questions send nothing to Claude, from here
	// or for another device
	NoClaude bool `json:"noClaude,omitempty"`
	// Version: 0 for a config written before the Processing device (its per-kind values are migrated once by Load);
	// set by every change made here (Set, SetDevice, SetLists)
	Version int `json:"version,omitempty"`
}

func (w *VoiceWork) kind(kind string) *string {
	switch kind {
	case WorkDictation:
		return &w.Dictation
	case WorkMeetings:
		return &w.Meetings
	case WorkPrompts:
		return &w.Prompts
	case WorkJobs:
		return &w.Jobs
	case WorkPhoneMeetings:
		return &w.PhoneMeetings
	}
	return nil
}

// Where is kind's own choice: WorkSame, WorkThis, WorkAuto or an id.
func (w VoiceWork) Where(kind string) string {
	if p := w.kind(kind); p != nil {
		return *p
	}
	return WorkSame
}

// Effective is where kind runs now: WorkHere (this computer), WorkAuto or a paired computer's id.
func (w VoiceWork) Effective(kind string) string {
	v := w.Where(kind)
	if w.kind(kind) == nil {
		return WorkHere
	}
	if v == WorkSame {
		v = w.Device
	}
	if v == WorkThis {
		return WorkHere
	}
	return v
}

// Set chooses where kind runs (false: no such kind).
func (w *VoiceWork) Set(kind, where string) bool {
	p := w.kind(kind)
	if p == nil {
		return false
	}
	*p, w.Version = where, workVersion
	return true
}

// SetDevice chooses the Processing device ("" or WorkThis: this computer).
func (w *VoiceWork) SetDevice(where string) {
	if where == WorkThis {
		where = WorkHere
	}
	w.Device, w.Version = where, workVersion
}

// Away: some heavy work may run on another device.
func (w VoiceWork) Away() bool {
	return slices.ContainsFunc(WorkKinds, func(k string) bool { return w.Effective(k) != WorkHere })
}

func (w VoiceWork) clone() VoiceWork {
	w.Order, w.Out = slices.Clone(w.Order), slices.Clone(w.Out)
	return w
}

const maxWorkID = 64

// workIDs keeps the usable ids of a list, each once.
func workIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if id != "" && len(id) <= maxWorkID && !slices.Contains(out, id) && len(out) < MaxDevices {
			out = append(out, id)
		}
	}
	return out
}

// migrate turns a config from before the Processing device into one (Load and Read, once: it has no Version): the same
// choice for dictation, meetings and prompts becomes the Processing device; different choices stay as each kind's own,
// and a phone's recordings, which were read where meetings are, keep that choice.
// Before, a kind's "" meant this computer; now it means "the same as the Processing device", which is this computer
// too while Device is "", so nothing changes for them. true: something changed.
func (w *VoiceWork) migrate() bool {
	if w.Version >= workVersion {
		return false
	}
	w.Version = workVersion
	if v := w.Dictation; w.Device == WorkHere && v != "" && v == w.Meetings && v == w.Prompts {
		w.Device, w.Dictation, w.Meetings, w.Prompts = v, WorkSame, WorkSame, WorkSame
		if v == WorkThis {
			w.Device = WorkHere
		}
	} else if w.PhoneMeetings == WorkSame {
		w.PhoneMeetings = w.Meetings
	}
	return true
}

// migrateVoiceWork migrates voice.work of a config file written before the Processing device (no "version" in it).
func migrateVoiceWork(raw map[string]json.RawMessage, c *Config) bool {
	var v struct {
		Work map[string]json.RawMessage `json:"work"`
	}
	if json.Unmarshal(raw["voice"], &v) != nil || v.Work == nil {
		return false
	}
	if _, has := v.Work["version"]; has {
		return false
	}
	c.Voice.Work.Version = 0
	return c.Voice.Work.migrate()
}

func (w *VoiceWork) fix() (changed bool) {
	if w.Device == WorkThis {
		w.Device, changed = WorkHere, true
	}
	for _, p := range []*string{&w.Device, &w.Dictation, &w.Meetings, &w.Prompts, &w.Jobs, &w.PhoneMeetings} {
		if len(*p) > maxWorkID {
			*p, changed = WorkSame, true
		}
	}
	for _, l := range []*[]string{&w.Order, &w.Out} {
		if ids := workIDs(*l); !slices.Equal(ids, *l) {
			*l, changed = ids, true
		}
	}
	return changed
}

// SetLists sets Order and Out (nil: left as it is), cleaned.
func (w *VoiceWork) SetLists(order, out []string) {
	w.Version = workVersion
	if order != nil {
		w.Order = workIDs(order)
	}
	if out != nil {
		w.Out = workIDs(out)
	}
}
