// SPDX-License-Identifier: GPL-3.0-or-later

package audio

import (
	"testing"
	"testing/synctest"
	"time"
)

// No Audio Queue is created. Hold an admitted callback across retirement.
func TestMacQueueRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &aqStream{key: aq.next.Add(1)}
		aq.live.Store(s.key, s)
		defer aq.live.Delete(s.key)
		stale := aqLookup(s.key)
		if !stale.enter() {
			t.Fatal("callback rejected")
		}
		done := make(chan struct{})
		go func() { s.retire(); close(done) }()
		synctest.Wait()
		if aqLookup(s.key) != nil || stale.enter() {
			t.Fatal("retired callback accepted")
		}
		select {
		case <-done:
			t.Fatal("disposed during callback")
		default:
		}
		stale.leave()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("retirement stuck")
		}
	})
}
