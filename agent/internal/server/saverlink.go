// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
	"orbit/internal/powersave"
)

// Orbit power saver and the system's battery saver turn on together, whichever is first (orbitsaver.Link). The
// system's side is the agent's PowerSaver (the same one Coding mode switches), read every saverLinkEvery and right
// after Orbit power saver changes.
const saverLinkEvery = 30 * time.Second

// systemSaver is a PowerSaver that can also read the OS's own battery saver (powersave.Saver).
type systemSaver interface {
	SystemOn() (bool, error)
}

type saverLinkSrv struct {
	mu   sync.Mutex
	link orbitsaver.Link
	kick chan struct{}
}

var saverLinkOf sync.Map // *Server → *saverLinkSrv

func (s *Server) saverLink() *saverLinkSrv {
	v, _ := saverLinkOf.LoadOrStore(s, &saverLinkSrv{kick: make(chan struct{}, 1)})
	return v.(*saverLinkSrv)
}

// saverLinkKick asks for a reading now (Orbit power saver just changed).
func (s *Server) saverLinkKick() {
	select {
	case s.saverLink().kick <- struct{}{}:
	default:
	}
}

// saverLinkStep reads both sides once and switches the other one if one of them changed. ok is false where the
// system's saver can't be read (the link then does nothing).
func (s *Server) saverLinkStep() (ok bool) {
	ss, isSys := s.opt.PowerSaver.(systemSaver)
	if !isSys {
		return false
	}
	sysOn, err := ss.SystemOn()
	if err != nil {
		return !errors.Is(err, platform.ErrUnsupported)
	}
	st := s.opt.Saver.Get()
	l := s.saverLink()
	l.mu.Lock()
	defer l.mu.Unlock()
	orbitAct, sysAct := l.link.Step(st.On, st.On && st.Why == orbitsaver.WhySystem, sysOn)
	switch orbitAct {
	case orbitsaver.TurnOn:
		if _, err := s.setOrbitSaver(true, orbitsaver.WhySystem); err != nil {
			logf("saver link: %v", err)
		} else {
			logf("saver link: the system's battery saver is on, so Orbit power saver is too")
		}
	case orbitsaver.TurnOff:
		if _, err := s.setOrbitSaver(false, orbitsaver.WhySystem); err != nil {
			logf("saver link: %v", err)
		} else {
			logf("saver link: the system's battery saver is off, so Orbit power saver is too")
		}
	}
	switch sysAct {
	case orbitsaver.TurnOn:
		if failed, err := s.opt.PowerSaver.On(); err != nil {
			l.link.Failed(false)
			logf("saver link: couldn't turn on the system's battery saver: %v", err)
		} else {
			logf("saver link: Orbit power saver is on, so the system's battery saver is too (failed: %v)", failed)
		}
	case orbitsaver.TurnOff:
		if s.coding().eng.State().On { // Coding mode switches it too: it turns it off when it ends
			break
		}
		if _, err := s.opt.PowerSaver.Off(); err != nil {
			l.link.Failed(true)
			logf("saver link: couldn't turn off the system's battery saver: %v", err)
		} else {
			logf("saver link: Orbit power saver is off, so the system's battery saver is too")
		}
	}
	return true
}

// watchSaverLink runs the link until ctx ends.
func (s *Server) watchSaverLink(ctx context.Context) {
	if _, real := s.opt.PowerSaver.(*powersave.Saver); real && testing.Testing() {
		return // tests never follow this machine's own battery saver
	}
	if !s.saverLinkStep() {
		return // no system battery saver to follow here
	}
	tick := time.NewTicker(saverLinkEvery)
	defer tick.Stop()
	kick := s.saverLink().kick
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-kick:
		}
		s.saverLinkStep()
	}
}
