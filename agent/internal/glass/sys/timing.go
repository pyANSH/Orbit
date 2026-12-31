// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"sync"
	"time"
)

// holdBack is how much longer a change waits before it is read: until nothing more came for quiet, at the latest
// longest after the first one. Windows reports in bursts, and a program that never stops must not keep the shell
// from being updated.
func holdBack(first, last, now time.Time, quiet, longest time.Duration) time.Duration {
	due := last.Add(quiet)
	if end := first.Add(longest); end.Before(due) {
		due = end
	}
	return max(due.Sub(now), 0)
}

// follow calls read after every kick, held back as holdBack says, until stop closes. The first kick is served at once.
func follow(stop <-chan struct{}, kick <-chan struct{}, quiet, longest time.Duration, read func()) {
	for served := false; ; served = true {
		select {
		case <-stop:
			return
		case <-kick:
		}
		if served && !settle(stop, kick, quiet, longest) {
			return
		}
		read()
	}
}

func settle(stop <-chan struct{}, kick <-chan struct{}, quiet, longest time.Duration) bool {
	first := time.Now()
	last := first
	t := time.NewTimer(quiet)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return false
		case <-kick: // the timer runs on: it only looks again how long is left
			last = time.Now()
		case <-t.C:
			d := holdBack(first, last, time.Now(), quiet, longest)
			if d == 0 {
				return true
			}
			t.Reset(d)
		}
	}
}

// echo tells apart who wrote Windows' notification database. Listing the notifications makes Windows write to it, some
// times for each one, and every write looks like something new. One shell alone has been seen to come to rest all the same, but two (another
// Orbithread, a test) made each other read for as long as both ran. So the
// writes during a listing are counted. A list of the same length causes the same number, and only more than that mean
// that something else happened meanwhile and the list has to be read again.
type echo struct {
	mu      sync.Mutex
	reading bool
	n       int
	last    time.Time   // of the last write
	least   map[int]int // by the list's length, the fewest writes seen
	again   int         // readings in a row that asked for another
}

const maxAgain = 3 // a count that never comes out right must not keep it reading

func (e *echo) begin() {
	e.mu.Lock()
	e.reading, e.n, e.last = true, 0, time.Now()
	e.mu.Unlock()
}

// wrote notes n writes and says whether they are news.
func (e *echo) wrote(n int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.reading {
		e.n += n
		e.last = time.Now()
	}
	return !e.reading
}

const (
	echoQuiet = 300 * time.Millisecond // without a write: the listing's are over
	echoMost  = 3 * time.Second
)

// settle waits until the writes of a listing have ended.
func (e *echo) settle(halt <-chan struct{}) {
	for end := time.Now().Add(echoMost); time.Now().Before(end); {
		e.mu.Lock()
		left := echoQuiet - time.Since(e.last)
		e.mu.Unlock()
		if left <= 0 {
			return
		}
		select {
		case <-halt:
			return
		case <-time.After(left):
		}
	}
}

// end says whether the list just read, of that length, has to be read again.
func (e *echo) end(length int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reading = false
	least, known := e.least[length]
	if !known && len(e.least) > 200 || e.least == nil {
		e.least = map[int]int{}
	}
	if !known || e.n < least {
		e.least[length] = e.n
	}
	if e.n == 0 || known && e.n <= least+1 || // one more happens by itself, a new notification makes several
		e.again >= maxAgain {
		e.again = 0
		return false
	}
	e.again++
	return true
}

// latest writes values one at a time and skips the ones a newer value overtook. A slider sends far more of them than
// a monitor takes: its cable needs 50 ms for each.
type latest struct {
	mu        sync.Mutex
	v         float64
	has, busy bool
}

// put writes v. While another put is writing it only leaves v for that one and returns nil; the error of the last
// write goes to who made it.
func (l *latest) put(v float64, write func(float64) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.v, l.has = v, true
	if l.busy {
		return nil
	}
	l.busy = true
	var err error
	for l.has {
		v, l.has = l.v, false
		l.mu.Unlock()
		err = write(v)
		l.mu.Lock()
	}
	l.busy = false
	return err
}

// restore gets a minimized window back up. ask is the usual way, which does nothing to a program that runs as administrator; force is
// what Alt+Tab does and may still reach that one. It says whether the window is up.
func restore(down func() bool, ask, force func()) bool {
	ask()
	if wait(restoreAsk, func() bool { return !down() }) {
		return true
	}
	force()
	return wait(restoreForce, func() bool { return !down() })
}

const ( // in steps of wait
	restoreAsk   = 15
	restoreForce = 45
)

// wait looks every 10 ms whether ok holds.
func wait(times int, ok func() bool) bool {
	for i := 0; ; i++ {
		if ok() {
			return true
		}
		if i == times {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
