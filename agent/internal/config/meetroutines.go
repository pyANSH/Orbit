// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Meeting routines (PROTOCOL 66): "meetings like this → this project, these instructions, hand to a coding agent".
// Config "meetingRoutines", edited on the Meetings page (GET / PUT /api/meeting/routines), never in the settings
// file (PROTOCOL 59: they hold folders). The server package makes the hand-offs; this file only holds their shape and
// the checks.

// Limits of config "meetingRoutines".
const (
	MaxMeetingRoutines  = 20
	MaxRoutineName      = 80
	MaxRoutineTitleHas  = 120
	MaxRoutineProject   = 1024
	MaxRoutineForge     = 80
	MaxRoutineInstructs = 8000
)

// What a routine's "when" matches.
const (
	RoutineWhenTest     = "test"     // test sessions, live or imported (kind test)
	RoutineWhenMeetings = "meetings" // meetings (kind meeting), live or imported
	RoutineWhenImported = "imported" // anything imported from a recording
	RoutineWhenAll      = "all"
)

// RoutineWhens are the values of MeetingRoutine.When.
var RoutineWhens = []string{RoutineWhenTest, RoutineWhenMeetings, RoutineWhenImported, RoutineWhenAll}

// MeetingRoutine is one routine. AutoHand nil means true (the default): matching meetings are handed over by
// themselves.
type MeetingRoutine struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	On           bool   `json:"on"`
	When         string `json:"when"`
	TitleHas     string `json:"titleHas"`
	Project      string `json:"project"`
	Forge        string `json:"forge"`
	Instructions string `json:"instructions"`
	AutoHand     *bool  `json:"autoHand,omitempty"`
}

// Auto: matching meetings make a hand-off by themselves (autoHand unset or true).
func (r MeetingRoutine) Auto() bool { return r.AutoHand == nil || *r.AutoHand }

// Matches: a meeting of kind ("meeting" | "test"), imported or not, titled title, is one for this routine (on or not;
// the caller checks On and Auto).
func (r MeetingRoutine) Matches(kind string, imported bool, title string) bool {
	switch r.When {
	case RoutineWhenTest:
		if kind != "test" {
			return false
		}
	case RoutineWhenMeetings:
		if kind == "test" {
			return false
		}
	case RoutineWhenImported:
		if !imported {
			return false
		}
	case RoutineWhenAll:
	default:
		return false
	}
	has := strings.TrimSpace(r.TitleHas)
	return has == "" || strings.Contains(strings.ToLower(title), strings.ToLower(has))
}

var routineIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidRoutineID: an id as routines have them (lower-case letters, digits and "-", at most 40).
func ValidRoutineID(id string) bool { return routineIDRe.MatchString(id) }

// CleanRoutines checks a PUT's routines and fills them in: an id for a new one, "all" for an empty when, names and
// text trimmed. An error says which one is wrong, in plain words.
func CleanRoutines(in []MeetingRoutine) ([]MeetingRoutine, error) {
	if len(in) > MaxMeetingRoutines {
		return nil, fmt.Errorf("at most %d routines", MaxMeetingRoutines)
	}
	out := make([]MeetingRoutine, 0, len(in))
	seen := map[string]bool{}
	for i, r := range in {
		r.ID = strings.TrimSpace(r.ID)
		if r.ID == "" {
			r.ID = "r-" + RandomHex(4)
		}
		r.Name = strings.TrimSpace(r.Name)
		r.When = strings.TrimSpace(r.When)
		if r.When == "" {
			r.When = RoutineWhenAll
		}
		r.TitleHas = strings.TrimSpace(r.TitleHas)
		r.Project = strings.TrimSpace(r.Project)
		r.Forge = strings.TrimSpace(r.Forge)
		r.Instructions = strings.TrimSpace(r.Instructions)
		which := fmt.Sprintf("routine %d", i+1)
		if r.Name != "" {
			which = "“" + r.Name + "”"
		}
		switch {
		case !ValidRoutineID(r.ID):
			return nil, errors.New(which + ": its id is not valid")
		case seen[r.ID]:
			return nil, errors.New(which + ": two routines have the same id")
		case r.Name == "":
			return nil, fmt.Errorf("routine %d needs a name", i+1)
		case utf8.RuneCountInString(r.Name) > MaxRoutineName:
			return nil, errors.New(which + ": the name is too long")
		case !slices.Contains(RoutineWhens, r.When):
			return nil, errors.New(which + `: "when" is test, meetings, imported or all`)
		case utf8.RuneCountInString(r.TitleHas) > MaxRoutineTitleHas:
			return nil, errors.New(which + ": “title has” is too long")
		case r.Project == "":
			return nil, errors.New(which + ": choose the project's folder")
		case len(r.Project) > MaxRoutineProject || strings.ContainsAny(r.Project, "\x00\r\n"):
			return nil, errors.New(which + ": the project's folder is not valid")
		case utf8.RuneCountInString(r.Forge) > MaxRoutineForge || strings.ContainsAny(r.Forge, "\x00\r\n`"):
			return nil, errors.New(which + ": the Forge project's name is not valid")
		case utf8.RuneCountInString(r.Instructions) > MaxRoutineInstructs:
			return nil, fmt.Errorf("%s: the instructions are too long (at most %d characters)", which, MaxRoutineInstructs)
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out, nil
}

// CloneRoutines is a deep copy.
func CloneRoutines(in []MeetingRoutine) []MeetingRoutine {
	if in == nil {
		return nil
	}
	out := slices.Clone(in)
	for i, r := range out {
		if r.AutoHand != nil {
			b := *r.AutoHand
			out[i].AutoHand = &b
		}
	}
	return out
}
