// SPDX-License-Identifier: GPL-3.0-or-later

// Package tailscale reads `tailscale status --json` (PROTOCOL section 6).
package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// Node is one tailnet machine. LastSeen is zero when unknown (Tailscale reports year 0001).
type Node struct {
	ID       string
	HostName string
	DNSName  string // without trailing dot
	OS       string
	IPs      []string
	IPv4     string // first IPv4 of IPs = the address Orbit uses
	Online   bool
	LastSeen time.Time
	UserID   int64
	Tags     []string
	Shared   bool // ShareeNode: shared into this tailnet from another one
	// Direct: packets go straight between the two devices now; false: through a relay, or nothing was sent lately
	Direct bool
}

// Has reports whether ip is one of the node's Tailscale addresses.
func (n Node) Has(ip string) bool {
	for _, x := range n.IPs {
		if x == ip {
			return true
		}
	}
	return false
}

type Status struct {
	BackendState string
	Self         Node
	SelfLogin    string // login name of Self's owner ("" for a tagged node)
	Tailnet      string // CurrentTailnet.Name ("" when logged out)
	MagicDNS     string // MagicDNSSuffix, e.g. tail0000aa.ts.net
	Peers        []Node // sorted by HostName
}

var ErrNotFound = errors.New("tailscale CLI not found")

type rawNode struct {
	ID           string
	PublicKey    string
	HostName     string
	DNSName      string
	OS           string
	TailscaleIPs []string
	Online       bool
	LastSeen     time.Time
	UserID       int64
	Tags         []string
	ShareeNode   bool
	CurAddr      string // the address packets go straight to ("" = none: a relay, or idle)
}

func (r rawNode) node(key string) Node {
	n := Node{ID: r.ID, HostName: r.HostName, DNSName: strings.TrimSuffix(r.DNSName, "."), OS: r.OS,
		IPs: r.TailscaleIPs, Online: r.Online, UserID: r.UserID, Tags: r.Tags, Shared: r.ShareeNode, Direct: r.CurAddr != ""}
	if n.ID == "" {
		n.ID = r.PublicKey
	}
	if n.ID == "" {
		n.ID = key
	}
	if n.HostName == "" {
		n.HostName, _, _ = strings.Cut(n.DNSName, ".")
	}
	for _, ip := range r.TailscaleIPs {
		if a, err := netip.ParseAddr(ip); err == nil && a.Is4() {
			n.IPv4 = ip
			break
		}
	}
	if r.LastSeen.Year() > 1 {
		n.LastSeen = r.LastSeen.UTC()
	}
	return n
}

// Parse decodes status JSON.
func Parse(data []byte) (*Status, error) {
	var raw struct {
		BackendState string
		Self         *rawNode
		Peer         map[string]rawNode
		User         map[string]struct {
			ID        int64
			LoginName string
		}
		MagicDNSSuffix string
		CurrentTailnet *struct {
			Name           string
			MagicDNSSuffix string
		}
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("tailscale status: %w", err)
	}
	st := &Status{BackendState: raw.BackendState, MagicDNS: raw.MagicDNSSuffix}
	if t := raw.CurrentTailnet; t != nil {
		st.Tailnet = t.Name
		if t.MagicDNSSuffix != "" {
			st.MagicDNS = t.MagicDNSSuffix
		}
	}
	if raw.Self != nil {
		st.Self = raw.Self.node("self")
		for _, u := range raw.User {
			if u.ID == raw.Self.UserID && len(raw.Self.Tags) == 0 {
				st.SelfLogin = u.LoginName
			}
		}
	}
	for k, p := range raw.Peer {
		st.Peers = append(st.Peers, p.node(k))
	}
	sort.Slice(st.Peers, func(i, j int) bool { return st.Peers[i].HostName < st.Peers[j].HostName })
	return st, nil
}

// Query runs `<cli> status --json` without a console window, 5 s timeout.
func Query(ctx context.Context, cli string) (*Status, error) {
	out, err := run(ctx, cli, "status", "--json")
	if err != nil {
		return nil, err
	}
	return Parse(out)
}

// WhoIs is the answer of `tailscale whois --json <ip>` (PROTOCOL 19.1).
type WhoIs struct {
	StableID string   // node StableID
	Name     string   // MagicDNS short name
	UserID   int64    // node owner
	Login    string   // owner's login name
	Tags     []string // ACL tags
	Sharer   int64    // non-zero: shared in by this user
}

// ParseWhoIs decodes whois JSON.
func ParseWhoIs(data []byte) (*WhoIs, error) {
	var raw struct {
		Node *struct {
			StableID     string
			Name         string
			ComputedName string
			User         int64
			Tags         []string
			Sharer       int64
		}
		UserProfile *struct {
			ID        int64
			LoginName string
		}
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("tailscale whois: %w", err)
	}
	if raw.Node == nil || raw.Node.StableID == "" {
		return nil, errors.New("tailscale whois: no node")
	}
	w := &WhoIs{StableID: raw.Node.StableID, Name: raw.Node.ComputedName, UserID: raw.Node.User, Tags: raw.Node.Tags,
		Sharer: raw.Node.Sharer}
	if w.Name == "" {
		w.Name, _, _ = strings.Cut(raw.Node.Name, ".")
	}
	if raw.UserProfile != nil {
		w.Login = raw.UserProfile.LoginName
		if w.UserID == 0 {
			w.UserID = raw.UserProfile.ID
		}
	}
	return w, nil
}

// QueryWhoIs runs `<cli> whois --json <ip>` (5 s timeout).
func QueryWhoIs(ctx context.Context, cli string, ip netip.Addr) (*WhoIs, error) {
	out, err := run(ctx, cli, "whois", "--json", ip.Unmap().WithZone("").String())
	if err != nil {
		return nil, err
	}
	return ParseWhoIs(out)
}

// run starts the CLI without a console window and returns stdout if it looks like JSON.
func run(ctx context.Context, cli string, args ...string) ([]byte, error) {
	if cli == "" {
		return nil, ErrNotFound
	}
	what := "tailscale " + args[0]
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := command(context.Background(), cli, args...) // killed below when ctx ends
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.WaitDelay = time.Second // don't hang on pipes held open by grandchildren
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		cmd.Process.Kill()
		<-done
		return nil, fmt.Errorf("%s: %w", what, ctx.Err())
	}
	if !bytes.HasPrefix(bytes.TrimSpace(out.Bytes()), []byte("{")) {
		msg := strings.TrimSpace(stderr.String() + " " + out.String())
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s: %s", what, msg)
	}
	return out.Bytes(), nil
}
