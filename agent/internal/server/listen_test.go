// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// fakeListen hands out real loopback listeners whatever address is asked for, and remembers them per address.
type fakeListen struct {
	mu    sync.Mutex
	made  map[string][]net.Listener
	fail  map[string]error
	binds int
}

func (f *fakeListen) listen(_, addr string) (net.Listener, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[addr]; err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if f.made == nil {
		f.made = map[string][]net.Listener{}
	}
	f.made[addr] = append(f.made[addr], ln)
	f.binds++
	return ln, nil
}

func (f *fakeListen) count(addr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.made[addr])
}

func (f *fakeListen) last(addr string) net.Listener {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.made[addr]
	if len(l) == 0 {
		return nil
	}
	return l[len(l)-1]
}

func waitListen(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func newTestListeners(t *testing.T, f *fakeListen) *listenerSet {
	t.Helper()
	l, err := newListenerSet(17800, f.listen)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() { // drain accepted connections like http.Server does
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l
}

// A Tailscale listener that dies under Orbit (its address went away) is bound again without waiting for the
// 30 s tick, and without anyone pressing "Restart listening".
func TestListenerDiedIsBoundAgain(t *testing.T) {
	f := &fakeListen{}
	l := newTestListeners(t, f)
	ts := netip.MustParseAddr("100.64.0.9")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.follow(ctx, func() []netip.Addr { return []netip.Addr{ts} })
	waitListen(t, "first bind", func() bool { return l.bound(ts) })

	f.last("100.64.0.9:17800").Close() // the OS took the socket away
	waitListen(t, "second bind", func() bool { return f.count("100.64.0.9:17800") == 2 && l.bound(ts) })
}

// A listener that is still open but takes no connections is replaced; a healthy one is left alone.
func TestListenerHeal(t *testing.T) {
	f := &fakeListen{}
	l := newTestListeners(t, f)
	ts := netip.MustParseAddr("100.64.0.9")
	var mu sync.Mutex
	dead := false
	probes := 0
	l.probe = func(string) error {
		mu.Lock()
		defer mu.Unlock()
		probes++
		if dead {
			return errors.New("connection refused")
		}
		return nil
	}
	l.sync([]netip.Addr{ts})
	l.heal()
	if got := f.count("100.64.0.9:17800"); got != 1 {
		t.Fatalf("healthy listener was bound %d times, want 1", got)
	}
	first := f.last("100.64.0.9:17800")

	mu.Lock()
	dead = true
	mu.Unlock()
	l.heal()
	if got := f.count("100.64.0.9:17800"); got != 2 {
		t.Fatalf("dead listener: %d binds, want 2", got)
	}
	if !l.bound(ts) {
		t.Fatal("not bound after heal")
	}
	if _, err := first.Accept(); err == nil {
		t.Fatal("the dead listener was left open")
	}
	mu.Lock()
	defer mu.Unlock()
	if probes != 3 { // 1 healthy + 2 (a miss is checked twice before it counts)
		t.Fatalf("probes = %d, want 3", probes)
	}
}

// Tailscale's macOS app doesn't connect this Mac to its own tailnet IPv6. While the IPv4 listener answers, the
// IPv6 one is left alone; when IPv4 is silent too (a stale socket after Tailscale restarted), both are bound again.
func TestListenerHealSelfUnreachableIPv6(t *testing.T) {
	f := &fakeListen{}
	l := newTestListeners(t, f)
	v4, v6 := netip.MustParseAddr("100.64.0.9"), netip.MustParseAddr("fd7a:115c:a1e0::9")
	v4hp, v6hp := "100.64.0.9:17800", "[fd7a:115c:a1e0::9]:17800"
	var mu sync.Mutex
	v4dead := false
	l.probe = func(hp string) error {
		mu.Lock()
		defer mu.Unlock()
		if hp == v6hp || v4dead {
			return errors.New("i/o timeout")
		}
		return nil
	}
	l.sync([]netip.Addr{v6, v4})
	for range 3 {
		l.heal()
	}
	if f.count(v4hp) != 1 || f.count(v6hp) != 1 || !l.bound(v6) {
		t.Fatalf("IPv4 answering: binds v4=%d v6=%d, want 1 and 1", f.count(v4hp), f.count(v6hp))
	}

	mu.Lock()
	v4dead = true
	mu.Unlock()
	l.heal()
	if f.count(v4hp) != 2 || f.count(v6hp) != 2 || !l.bound(v4) || !l.bound(v6) {
		t.Fatalf("both silent: binds v4=%d v6=%d, want 2 and 2", f.count(v4hp), f.count(v6hp))
	}
}

// Loopback is never probed or replaced.
func TestListenerHealLeavesLoopback(t *testing.T) {
	f := &fakeListen{}
	l := newTestListeners(t, f)
	l.probe = func(string) error { return errors.New("no") }
	l.heal()
	if f.binds != 1 || !l.bound(netip.MustParseAddr("127.0.0.1")) {
		t.Fatalf("loopback touched: %d binds", f.binds)
	}
}

// A change of this PC's own tailnet addresses refreshes discovery and syncs at once.
func TestListenerFollowsLocalChange(t *testing.T) {
	f := &fakeListen{}
	l := newTestListeners(t, f)
	ts := netip.MustParseAddr("100.64.0.9")
	var mu sync.Mutex
	var local, want []netip.Addr
	l.local = func() []netip.Addr { mu.Lock(); defer mu.Unlock(); return local }
	l.changed = func(context.Context) { mu.Lock(); defer mu.Unlock(); want = local }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.follow(ctx, func() []netip.Addr { mu.Lock(); defer mu.Unlock(); return want })
	time.Sleep(20 * time.Millisecond)
	if l.bound(ts) {
		t.Fatal("bound before Tailscale has the address")
	}
	mu.Lock()
	local = []netip.Addr{ts}
	mu.Unlock()
	deadline := time.Now().Add(watchEvery + 2*time.Second)
	for !l.bound(ts) {
		if time.Now().After(deadline) {
			t.Fatal("not bound after the address appeared")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The same bind failure is remembered, so it is logged once and still retried.
func TestListenerBindRetry(t *testing.T) {
	f := &fakeListen{fail: map[string]error{"100.64.0.9:17800": errors.New("bind: not valid in its context")}}
	l := newTestListeners(t, f)
	ts := netip.MustParseAddr("100.64.0.9")
	l.sync([]netip.Addr{ts})
	l.sync([]netip.Addr{ts})
	if l.bound(ts) {
		t.Fatal("bound although listen fails")
	}
	f.mu.Lock()
	delete(f.fail, "100.64.0.9:17800")
	f.mu.Unlock()
	l.sync([]netip.Addr{ts})
	if !l.bound(ts) {
		t.Fatal("not bound once listen works")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.bindErr) != 0 {
		t.Fatalf("bind error kept: %v", l.bindErr)
	}
}
