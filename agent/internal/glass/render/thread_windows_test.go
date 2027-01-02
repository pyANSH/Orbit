// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"runtime"
	"testing"
	"time"

	"orbit/internal/glass/core"
)

// The shell's thread ends in a way nobody foresaw, as by a t.Fatal on it: the taskbar is given back, everyone who waits hears of it, and the
// next shell opens.
func TestThreadEndsAnyhow(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	restored := make(chan struct{}, 1)
	s.wait(func() {
		restore := s.restore
		s.restore = func(tray *core.Taskbar) error { restored <- struct{}{}; return restore(tray) }
	})
	s.do(runtime.Goexit)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("nobody hears that it has ended")
	}
	if len(restored) != 1 {
		t.Error("the taskbar isn't given back")
	}
	if got := s.Stats().Error; got != errThread.Error() {
		t.Errorf("the report says %q", got)
	}
	again, err := Open(Options{Settings: core.Settings{Style: core.Float}, Scene: smallScene, Host: &fakeHost{}})
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}
