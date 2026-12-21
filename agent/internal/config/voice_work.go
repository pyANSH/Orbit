// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "slices"

// Heavy work on another paired PC (PROTOCOL 61): where dictations and meetings are read and Claude's prompts run.

// Where a kind of heavy work runs (VoiceWork's Dictation, Meetings and Prompts): one of these, or a paired PC's id.
const (
	WorkHere = ""     // this computer (the default)
	WorkAuto = "auto" // the strongest device that can now, or this one
)

// The kinds of heavy work.
const (
	WorkDictation = "dictation"
	WorkMeetings  = "meetings"
	WorkPrompts   = "prompts"
)

// WorkKinds are the kinds, as shown.
var WorkKinds = []string{WorkDictation, WorkMeetings, WorkPrompts}

// VoiceWork is where heavy work runs. All of it is off (this computer) until chosen.
type VoiceWork struct {
	Dictation string `json:"dictation,omitempty"`
	Meetings  string `json:"meetings,omitempty"`
	Prompts   string `json:"prompts,omitempty"`
	// Order are the devices put first by hand (ids), for WorkAuto; the others follow, strongest first
	Order []string `json:"order,omitempty"`
	// Out are the devices left out of WorkAuto
	Out []string `json:"out,omitempty"`
	// NoClaude keeps Claude out of all of it: dictations, meetings and questions send nothing to Claude, from here
	// or for another device
	NoClaude bool `json:"noClaude,omitempty"`
}

// Where is where kind runs.
func (w VoiceWork) Where(kind string) string {
	switch kind {
	case WorkDictation:
		return w.Dictation
	case WorkMeetings:
		return w.Meetings
	case WorkPrompts:
		return w.Prompts
	}
	return WorkHere
}

// Set chooses where kind runs (false: no such kind).
func (w *VoiceWork) Set(kind, where string) bool {
	switch kind {
	case WorkDictation:
		w.Dictation = where
	case WorkMeetings:
		w.Meetings = where
	case WorkPrompts:
		w.Prompts = where
	default:
		return false
	}
	return true
}

// Away: some heavy work may run on another device.
func (w VoiceWork) Away() bool {
	return w.Dictation != WorkHere || w.Meetings != WorkHere || w.Prompts != WorkHere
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

func (w *VoiceWork) fix() (changed bool) {
	for _, p := range []*string{&w.Dictation, &w.Meetings, &w.Prompts} {
		if len(*p) > maxWorkID {
			*p, changed = WorkHere, true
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
	if order != nil {
		w.Order = workIDs(order)
	}
	if out != nil {
		w.Out = workIDs(out)
	}
}
