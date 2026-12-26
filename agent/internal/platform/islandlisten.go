// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"sync"
	"time"
)

// The Listen and Record group (Windows): at the right end of the island's shortcuts (inside the open island, or in
// the floating shortcuts' pill), a column of round buttons (or tiles) beside the two rows of Home's shortcuts:
//
//	idle       (🎙)            a click: dictation starts (hands-free; a click again stops it and types),
//	                           a double click: the meeting is recorded (as the recording shortcut)
//	recording  (⏸)            Pause (Resume while paused) and Stop, for a meeting listened to or recorded
//	           (⏹)
//
// A double click is two clicks within the system's double-click time (GetDoubleClickTime): the first click waits
// that long before it starts dictation, so a double click never also starts it. The agent does the work
// (MediaIslandHost.Listen with a Listen* act) and tells the island what runs (SetIslandListen).

// IslandListen is what the group shows.
type IslandListen struct {
	On                      bool      // the group shows (voice can listen on this PC)
	Dict                    bool      // a dictation is being spoken (Listen's button is lit; a click stops it)
	Meeting                 bool      // a meeting is listened to or recorded: Pause (Resume) and Stop instead of Listen
	Rec                     bool      // … and recorded
	Paused                  bool      // … and paused
	CanDictate              bool      // hands-free dictation has been set up
	CanRecord               bool      // meeting recording has been set up
	Asking                  bool      // waiting for the recording consent card
	DictSince, MeetingSince time.Time // bind controls to the capture shown when pressed
}

// The group's acts (MediaIslandHost.Listen).
const (
	ListenDictate     = "dictate"      // a click on Listen: start dictation (or stop the one being spoken)
	ListenRecord      = "record"       // a double click on Listen: record the meeting
	ListenRecordStart = "record-start" // Shelf: approve the meeting already awaiting consent
	ListenPause       = "pause"
	ListenResume      = "resume"
	ListenStop        = "stop"
)

var islandListen struct {
	sync.Mutex
	l IslandListen
}

// SetIslandListen gives the island what the Listen and Record group shows. Cheap when nothing changed.
func SetIslandListen(l IslandListen) {
	islandListen.Lock()
	same := islandListen.l == l
	islandListen.l = l
	islandListen.Unlock()
	if !same {
		islandCardsChanged()
	}
}

// currentIslandListen is the latest SetIslandListen.
func currentIslandListen() IslandListen {
	islandListen.Lock()
	defer islandListen.Unlock()
	return islandListen.l
}

// slots are the group's buttons, top to bottom (their acts; nil = no group).
func (l IslandListen) slots() []string {
	switch {
	case l.Meeting && l.Paused:
		return []string{ListenResume, ListenStop}
	case l.Meeting:
		return []string{ListenPause, ListenStop}
	case l.On:
		return []string{ListenDictate}
	}
	return nil
}

// caption is what the island says about the group's button act while the mouse is on it: its name and what a click
// does.
func (l IslandListen) caption(act string) (title, sub string) {
	switch act {
	case ListenDictate:
		if l.Dict {
			return "Listening", "Click to stop and type it"
		}
		return "Listen", "Double-click to record the meeting"
	case ListenPause:
		if l.Rec {
			return "Pause recording", "Nothing is recorded until you resume"
		}
		return "Pause the meeting", "Nothing is heard until you resume"
	case ListenResume:
		return "Resume", "Paused"
	case ListenStop:
		if l.Rec {
			return "Stop recording", "The meeting ends and is saved"
		}
		return "Stop listening", "The meeting ends"
	}
	return "", ""
}

// listenClicks tells a click on Listen from a double click: the first click waits dbl (the system's double-click
// time); a second within it is a double click and the first never counts.
type listenClicks struct {
	pending bool
	at      time.Time
}

// press is a click at now: ListenRecord for a double click's second click; ListenDictate for an earlier click that
// was due but its timer hadn't fired yet (this click then waits in its place); else "" (the click waits: due).
func (c *listenClicks) press(now time.Time, dbl time.Duration) string {
	if c.pending && now.Sub(c.at) <= dbl {
		c.pending = false
		return ListenRecord
	}
	late := c.pending
	c.pending, c.at = true, now
	if late {
		return ListenDictate
	}
	return ""
}

// due is ListenDictate once a waiting click had no second one within dbl ("" otherwise: none waits, or not yet).
func (c *listenClicks) due(now time.Time, dbl time.Duration) string {
	if !c.pending || now.Sub(c.at) <= dbl {
		return ""
	}
	c.pending = false
	return ListenDictate
}

// wait is how long until a waiting click is due (0: none waits).
func (c *listenClicks) wait(now time.Time, dbl time.Duration) time.Duration {
	if !c.pending {
		return 0
	}
	return max(c.at.Add(dbl).Sub(now)+time.Millisecond, time.Millisecond)
}
