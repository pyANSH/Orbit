// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"

	"orbit/internal/orbitsaver"
	"orbit/internal/registry"
)

// sysSaver is a fakeSaver whose OS battery saver can also be switched from outside (the user, Windows itself).
type sysSaver struct {
	fakeSaver
	os bool
}

func (f *sysSaver) SystemOn() (bool, error) { return f.on || f.os, nil }

func TestSaverLink(t *testing.T) {
	ps := &sysSaver{}
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.PowerSaver = ps })
	s := e.srv
	if !s.saverLinkStep() {
		t.Fatal("link off with a system saver")
	}
	// the system's battery saver first: Orbit power saver follows, and goes off with it
	ps.os = true
	s.saverLinkStep()
	if st := s.opt.Saver.Get(); !st.On || st.Why != orbitsaver.WhySystem {
		t.Fatalf("orbit saver %+v", st)
	}
	s.saverLinkStep()
	if len(ps.calls) != 0 {
		t.Fatalf("the system's saver was switched: %v", ps.calls)
	}
	ps.os = false
	s.saverLinkStep()
	if s.opt.Saver.On() {
		t.Fatal("orbit saver stayed on")
	}
	// Orbit power saver first (by hand): the system's turns on, and off with it
	s.setOrbitSaver(true, orbitsaver.WhyHand)
	s.saverLinkStep()
	if !ps.on || len(ps.calls) != 1 || !ps.calls[0] {
		t.Fatalf("system saver: on %v calls %v", ps.on, ps.calls)
	}
	s.saverLinkStep() // its own switch is no change
	if len(ps.calls) != 1 || !s.opt.Saver.On() {
		t.Fatalf("echo: calls %v", ps.calls)
	}
	s.setOrbitSaver(false, orbitsaver.WhyHand)
	s.saverLinkStep()
	if ps.on || len(ps.calls) != 2 || ps.calls[1] {
		t.Fatalf("system saver off: on %v calls %v", ps.on, ps.calls)
	}
	// the system's turned on by the user stays on when Orbit power saver goes off by hand
	ps.os = true
	s.saverLinkStep()
	s.setOrbitSaver(false, orbitsaver.WhyHand)
	s.saverLinkStep()
	if len(ps.calls) != 2 {
		t.Fatalf("the user's system saver was switched: %v", ps.calls)
	}
}

func TestSaverLinkNeedsASystemSaver(t *testing.T) {
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.PowerSaver = &fakeSaver{} })
	if e.srv.saverLinkStep() {
		t.Fatal("link on without a way to read the system's saver")
	}
}
