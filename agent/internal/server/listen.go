// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The agent listens on 127.0.0.1 and this PC's Tailscale addresses only (PROTOCOL 19.1), never on a wildcard
// address: a LAN or a hostile Wi-Fi can't even open a connection. The Tailscale set is re-checked every 30 s
// (every 5 s until the first one is bound), and at once when this PC's own tailnet addresses change (Tailscale
// started, stopped, or its adapter came back after sleep). A listener that died or stopped answering is bound
// again by itself: a phone must never need "Restart listening" on the PC to get back in.

const (
	rebindEvery = 30 * time.Second
	rebindFirst = 5 * time.Second
	watchEvery  = 3 * time.Second // local address check (one cheap syscall)
	probeWait   = 1500 * time.Millisecond
)

type listenerSet struct {
	port   int
	listen func(network, addr string) (net.Listener, error)
	conns  chan net.Conn
	done   chan struct{}
	once   sync.Once

	// probe checks that a Tailscale listener still takes connections (nil: not checked); local are this PC's own
	// tailnet-range interface addresses (nil: not watched); changed runs when they differ from the last look, before
	// the wanted set is read again (it refreshes discovery).
	probe   func(hostport string) error
	local   func() []netip.Addr
	changed func(ctx context.Context)
	kick    chan struct{}

	mu      sync.Mutex
	lns     map[netip.Addr]net.Listener
	bindErr map[netip.Addr]string // last bind error logged per address (logged once, not every 5 s)
}

// newListenerSet binds 127.0.0.1:port (an error means the port is busy).
func newListenerSet(port int, listen func(network, addr string) (net.Listener, error)) (*listenerSet, error) {
	l := &listenerSet{port: port, listen: listen, conns: make(chan net.Conn), done: make(chan struct{}),
		kick: make(chan struct{}, 1), lns: map[netip.Addr]net.Listener{}, bindErr: map[netip.Addr]string{}}
	if err := l.add(netip.MustParseAddr("127.0.0.1")); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *listenerSet) add(ip netip.Addr) error {
	network := "tcp4"
	if ip.Is6() {
		network = "tcp6"
	}
	ln, err := l.listen(network, net.JoinHostPort(ip.String(), strconv.Itoa(l.port)))
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.lns[ip] = ln
	l.mu.Unlock()
	go l.accept(ip, ln)
	return nil
}

func (l *listenerSet) accept(ip netip.Addr, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			// The listener is gone. When nobody closed it on purpose (sync and Close take it out of lns first), its
			// address went away under it: forget it so the next sync binds it again, and sync now.
			l.mu.Lock()
			died := l.lns[ip] == ln
			if died {
				delete(l.lns, ip)
			}
			l.mu.Unlock()
			if died {
				ln.Close()
				logf("listener: stopped on %s (%v), binding again", ip, err)
				l.wake()
			}
			return
		}
		select {
		case l.conns <- c:
		case <-l.done:
			c.Close()
			return
		}
	}
}

// sync binds new Tailscale addresses and closes the ones that went away. Loopback stays.
func (l *listenerSet) sync(want []netip.Addr) {
	keep := map[netip.Addr]bool{}
	for _, ip := range want {
		ip = ip.Unmap().WithZone("")
		if !ip.IsValid() || !IsTailscale(ip) {
			continue
		}
		keep[ip] = true
	}
	l.mu.Lock()
	var gone []net.Listener
	for ip, ln := range l.lns {
		if !ip.IsLoopback() && !keep[ip] {
			gone = append(gone, ln)
			delete(l.lns, ip)
			logf("listener: stopped on %s", ip)
		}
	}
	var add []netip.Addr
	for ip := range keep {
		if l.lns[ip] == nil {
			add = append(add, ip)
		}
	}
	l.mu.Unlock()
	for _, ln := range gone {
		ln.Close()
	}
	slices.SortFunc(add, func(a, b netip.Addr) int { return a.Compare(b) })
	for _, ip := range add {
		l.bind(ip)
	}
}

// bind listens on ip and logs the outcome; the same failure is logged once (the address is retried every 5 s
// while Tailscale reports it before its adapter has it).
func (l *listenerSet) bind(ip netip.Addr) bool {
	err := l.add(ip)
	l.mu.Lock()
	last := l.bindErr[ip]
	if err != nil {
		l.bindErr[ip] = err.Error()
	} else {
		delete(l.bindErr, ip)
	}
	l.mu.Unlock()
	if err != nil {
		if err.Error() != last {
			logf("listener: %s: %v", ip, err)
		}
		return false
	}
	logf("listener: serving on %s", net.JoinHostPort(ip.String(), strconv.Itoa(l.port)))
	return true
}

// heal checks every Tailscale listener with probe and binds again the ones that don't take connections (the
// socket can outlive its address: Tailscale restarted or its adapter was re-created after sleep).
func (l *listenerSet) heal() {
	if l.probe == nil {
		return
	}
	l.mu.Lock()
	var ips []netip.Addr
	for ip := range l.lns {
		if !ip.IsLoopback() {
			ips = append(ips, ip)
		}
	}
	l.mu.Unlock()
	slices.SortFunc(ips, func(a, b netip.Addr) int { return a.Compare(b) }) // IPv4 first
	// v4OK: an IPv4 Tailscale listener answered this round.
	v4OK := false
	for _, ip := range ips {
		hp := net.JoinHostPort(ip.String(), strconv.Itoa(l.port))
		err := l.probe(hp)
		if err != nil && ip.Is6() && v4OK {
			// Tailscale's macOS app never delivers a connection from this Mac to its own tailnet IPv6 address
			// (any program, any port), while IPv4 works. A stale socket (Tailscale restarted, adapter re-created)
			// takes IPv4 down with it, so with IPv4 answering a silent IPv6 is that, not a dead listener; binding
			// it again every round only drops the connections that arrive in between.
			continue
		}
		if err != nil {
			select { // once more: a single miss (a full backlog, a busy moment) is not a dead listener
			case <-l.done:
				return
			case <-time.After(500 * time.Millisecond):
			}
			err = l.probe(hp)
		}
		if err == nil {
			v4OK = v4OK || ip.Is4()
			continue
		}
		l.mu.Lock()
		ln := l.lns[ip]
		delete(l.lns, ip)
		l.mu.Unlock()
		if ln == nil {
			continue // went away meanwhile
		}
		ln.Close()
		logf("listener: no answer on %s (%v), binding again", hp, err)
		l.bind(ip)
	}
}

// wake makes follow sync now.
func (l *listenerSet) wake() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// follow keeps the Tailscale listeners in step with ips() until ctx ends.
func (l *listenerSet) follow(ctx context.Context, ips func() []netip.Addr) {
	var seen []netip.Addr
	if l.local != nil {
		seen = l.local()
	}
	for {
		l.sync(ips())
		l.heal()
		wait := rebindEvery
		if l.count() < 2 {
			wait = rebindFirst
		}
		due := time.After(wait)
	idle:
		for {
			var watch <-chan time.Time
			if l.local != nil {
				watch = time.After(watchEvery)
			}
			select {
			case <-ctx.Done():
				return
			case <-l.done:
				return
			case <-due:
				break idle
			case <-l.kick:
				break idle
			case <-watch:
				now := l.local()
				if slices.Equal(now, seen) {
					continue
				}
				seen = now
				if l.changed != nil {
					l.changed(ctx)
				}
				break idle
			}
		}
	}
}

// localTailnetAddrs are the tailnet-range addresses on this PC's interfaces right now, sorted. Only used to
// notice a change early; what is bound still comes from Tailscale itself (a carrier address in 100.64/10 on
// another adapter is never listened on).
func localTailnetAddrs() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		if ip = ip.Unmap().WithZone(""); IsTailscale(ip) {
			out = append(out, ip)
		}
	}
	slices.SortFunc(out, func(a, b netip.Addr) int { return a.Compare(b) })
	return out
}

// dialProbe is the default listenerSet.probe: a TCP connect from this PC to its own address.
func dialProbe(hostport string) error {
	c, err := net.DialTimeout("tcp", hostport, probeWait)
	if err != nil {
		return err
	}
	return c.Close()
}

func (l *listenerSet) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.lns)
}

// bound reports whether ip is an address currently listened on.
func (l *listenerSet) bound(ip netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lns[ip] != nil
}

func (l *listenerSet) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *listenerSet) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.mu.Lock()
		for ip, ln := range l.lns {
			ln.Close()
			delete(l.lns, ip)
		}
		l.mu.Unlock()
	})
	return nil
}

func (l *listenerSet) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.port}
}

// tailscaleIPs are this PC's Tailscale addresses (registry's last discovery unless injected).
func (s *Server) tailscaleIPs() []netip.Addr {
	if s.opt.TailscaleIPs != nil {
		return s.opt.TailscaleIPs()
	}
	if s.reg == nil {
		return nil
	}
	var out []netip.Addr
	for _, ip := range s.reg.TailscaleIPs() {
		if a, err := netip.ParseAddr(ip); err == nil {
			out = append(out, a)
		}
	}
	return out
}
