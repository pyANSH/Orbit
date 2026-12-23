// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestAccept(t *testing.T) {
	me := Owner{Login: "me@x.com", UserID: 1}
	cases := []struct {
		id    *Identity
		trust []string
		want  error
	}{
		{&Identity{NodeID: "n", Login: "me@x.com", UserID: 1}, nil, nil},
		{&Identity{NodeID: "n", Login: "Me@X.com", UserID: 1}, nil, nil},
		{&Identity{NodeID: "n", Login: "eve@x.com", UserID: 2}, nil, ErrOtherOwner},
		{&Identity{NodeID: "n", Login: "me@x.com", UserID: 3}, nil, ErrOtherOwner},
		{&Identity{NodeID: "n", Login: "me@x.com", UserID: 1, Shared: true}, nil, ErrShared},
		{&Identity{NodeID: "n", Tags: []string{"tag:a"}}, nil, ErrTagged},
		{&Identity{NodeID: "n", Tags: []string{"tag:a"}}, []string{"tag:a"}, nil},
		{&Identity{NodeID: "n", Tags: []string{"tag:a", "tag:b"}}, []string{"tag:a"}, ErrTagged},
		{nil, nil, ErrWhoIsFailed},
	}
	for i, c := range cases {
		if err := Accept(c.id, me, c.trust); !errors.Is(err, c.want) {
			t.Errorf("%d: %v, want %v", i, err, c.want)
		}
	}
	if err := Accept(&Identity{NodeID: "n", Login: "me@x.com"}, Owner{}, nil); !errors.Is(err, ErrNoOwner) {
		t.Errorf("unknown owner: %v", err)
	}
}

func TestGateCachesAndForgets(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	g := &Gate{Now: func() time.Time { return now },
		WhoIs: func(context.Context, netip.Addr) (*Identity, error) {
			calls++
			return &Identity{NodeID: "n", Login: "me@x.com"}, nil
		},
		Owner: func(context.Context) (Owner, error) { return Owner{Login: "me@x.com"}, nil }}
	ip := netip.MustParseAddr("100.64.0.5")
	for range 3 {
		if _, err := g.Check(context.Background(), ip); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("whois ran %d times", calls)
	}
	now = now.Add(11 * time.Minute)
	g.Check(context.Background(), ip)
	g.Forget(ip)
	g.Check(context.Background(), ip)
	if calls != 3 {
		t.Fatalf("after expiry and forget: %d calls", calls)
	}
}

func TestCodesTokensPerms(t *testing.T) {
	c := NewCode()
	if len(c) != CodeLen || strings.Trim(c, CodeAlphabet) != "" {
		t.Fatalf("code %q", c)
	}
	if got := NormalizeCode(" abcd-efgh "); got != "ABCDEFGH" {
		t.Errorf("normalize %q", got)
	}
	if got := NormalizeCode("o1il"); got != "0111" {
		t.Errorf("look-alikes %q", got)
	}
	if a, b := NewToken(), NewToken(); a == b || len(a) != 43 || HashToken(a) == HashToken(b) {
		t.Fatal("tokens")
	}
	phone, pc := DefaultPerms("phone"), DefaultPerms("pc")
	if phone[PermRelay] != Deny || phone[PermScreenControl] != Ask || phone[PermPower] != Allow ||
		pc[PermRelay] != Allow || pc[PermScreenView] != Ask {
		t.Fatalf("defaults %v / %v", phone, pc)
	}
	if f := FillPerms(map[string]Decision{PermPower: Deny, "bogus": Allow, PermMedia: "maybe"}, "phone"); f[PermPower] != Deny ||
		f[PermMedia] != Allow || len(f) != len(AllPerms) {
		t.Fatalf("fill %v", f)
	}
	if (&Peer{Local: true}).Can(PermPower) != Allow || (*Peer)(nil).Can(PermPower) != Deny ||
		(&Peer{Perms: map[string]Decision{}}).Can("x") != Deny {
		t.Fatal("Can")
	}
}

func TestLimiter(t *testing.T) {
	l := Limiter{Window: time.Minute}
	now := time.Now()
	for i := range 5 {
		if !l.Allow("ip", 5, now.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("attempt %d", i)
		}
	}
	if l.Allow("ip", 5, now.Add(10*time.Second)) || !l.Allow("other", 5, now) {
		t.Fatal("limit per key")
	}
	if !l.Allow("ip", 5, now.Add(61*time.Second)) {
		t.Fatal("window slides")
	}
}

func TestTrustLevels(t *testing.T) {
	for _, kind := range []string{"phone", "pc"} {
		for _, level := range TrustLevels {
			if got := TrustOf(TrustPerms(level, kind), kind); got != level {
				t.Errorf("%s %s: round trip gives %s", kind, level, got)
			}
		}
		if got := TrustOf(DefaultPerms(kind), kind); got != TrustFull {
			t.Errorf("%s defaults: %s", kind, got)
		}
	}
	ctl := TrustPerms(TrustControl, "pc")
	if ctl[PermPower] != Allow || ctl[PermRelay] != Allow || ctl[PermScenes] != Allow || ctl[PermClipboard] != Deny ||
		ctl[PermTelephony] != Deny || ctl[PermScreenView] != Ask {
		t.Fatalf("control %v", ctl)
	}
	if ask := TrustPerms(TrustAsk, "phone"); ask[PermPower] != Ask || ask[PermRelay] != Ask {
		t.Fatalf("ask %v", ask)
	}
	if TrustPerms("custom", "pc") != nil || TrustPerms("", "pc") != nil {
		t.Fatal("only real levels can be set")
	}
	// "Always allow" on the screen prompt keeps the level; any other edit makes it custom
	full := TrustPerms(TrustFull, "phone")
	full[PermScreenView], full[PermScreenControl] = Allow, Allow
	if got := TrustOf(full, "phone"); got != TrustFull {
		t.Errorf("full + screen always allowed: %s", got)
	}
	full[PermFiles] = Ask
	if got := TrustOf(full, "phone"); got != TrustCustom {
		t.Errorf("edited: %s", got)
	}
	ask := TrustPerms(TrustAsk, "pc")
	ask[PermScreenView] = Allow
	if got := TrustOf(ask, "pc"); got != TrustCustom {
		t.Errorf("ask with screen allowed: %s", got)
	}
}

// approve (answering an AI agent's tool request) is allowed for phones and asks on PCs; a 5.1.0 table without it
// gets the default for its kind, and a table where everything asks keeps asking.
func TestApprovePerm(t *testing.T) {
	if DefaultPerms("phone")[PermApprove] != Allow || DefaultPerms("tablet")[PermApprove] != Allow ||
		DefaultPerms("pc")[PermApprove] != Ask || DefaultPerms("laptop")[PermApprove] != Ask {
		t.Fatal("approve defaults")
	}
	old := map[string]Decision{PermPower: Allow, PermNotify: Allow, PermCommands: Ask}
	if FillPerms(old, "phone")[PermApprove] != Allow || FillPerms(old, "pc")[PermApprove] != Ask {
		t.Fatal("approve filled in on load")
	}
	asks := map[string]Decision{PermPower: Ask, PermNotify: Ask}
	if f := FillPerms(asks, "phone"); f[PermApprove] != Ask || f[PermMedia] != Ask {
		t.Fatalf("ask level: %v", f)
	}
	full := TrustPerms(TrustFull, "pc")
	full[PermApprove] = Allow // "Always allow" on the prompt
	if got := TrustOf(full, "pc"); got != TrustFull {
		t.Errorf("full pc + approve always allowed: %s", got)
	}
}

// run_saved (starting the commands saved on this PC) is off for every device until the person allows it: new ones,
// and ones paired before it existed whatever else they may do. Allowing it doesn't change a device's trust level.
func TestRunSavedPerm(t *testing.T) {
	old := map[string]Decision{PermPower: Allow, PermCommands: Allow, PermScreenControl: Allow}
	for _, kind := range []string{"phone", "tablet", "pc", "laptop", "server"} {
		if d := DefaultPerms(kind)[PermRunSaved]; d != Deny {
			t.Errorf("%s: a new one gets %s", kind, d)
		}
		if d := FillPerms(old, kind)[PermRunSaved]; d != Deny {
			t.Errorf("%s: one paired earlier gets %s", kind, d)
		}
		for _, level := range []string{TrustFull, TrustControl} {
			perms := TrustPerms(level, kind)
			if perms[PermRunSaved] != Deny {
				t.Errorf("%s %s: %s", kind, level, perms[PermRunSaved])
			}
			for _, d := range []Decision{Allow, Ask} {
				perms[PermRunSaved] = d
				if got := TrustOf(perms, kind); got != level {
					t.Errorf("%s %s with run_saved %s: %s", kind, level, d, got)
				}
			}
		}
	}
	if d := FillPerms(map[string]Decision{PermPower: Ask}, "phone")[PermRunSaved]; d != Ask {
		t.Errorf("a device that asks for everything: %s", d)
	}
	ask := TrustPerms(TrustAsk, "phone")
	ask[PermRunSaved] = Allow
	if got := TrustOf(ask, "phone"); got != TrustCustom {
		t.Errorf("ask with run_saved allowed: %s", got)
	}
}

// Heavy work and agents' jobs are off for every device, also one that has or asks for everything else, until the user turns it on.
func TestHeavyWorkPerm(t *testing.T) {
	for _, perm := range []string{PermWork, PermJobs} {
		testOwnPerm(t, perm)
	}
}

func testOwnPerm(t *testing.T, perm string) {
	for _, kind := range []string{"phone", "tablet", "pc", "laptop", "server"} {
		if d := DefaultPerms(kind)[perm]; d != Deny {
			t.Errorf("%s: a new one gets %s", kind, d)
		}
		for _, old := range []map[string]Decision{{PermPower: Allow, PermCommands: Allow}, {PermPower: Ask}} {
			if d := FillPerms(old, kind)[perm]; d != Deny {
				t.Errorf("%s: one paired earlier with %v gets %s", kind, old, d)
			}
		}
		for _, level := range TrustLevels {
			if d := TrustPerms(level, kind)[perm]; d != Deny {
				t.Errorf("%s %s: %s", kind, level, d)
			}
		}
	}
}

func TestTrustEverything(t *testing.T) {
	for _, kind := range []string{"phone", "pc"} {
		all := TrustPerms(TrustAll, kind)
		for _, p := range AllPerms {
			want := Allow
			if p == PermRelay && !IsPC(kind) || ownPerm(p) {
				want = Deny
			}
			if all[p] != want {
				t.Errorf("%s everything %s = %s", kind, p, all[p])
			}
		}
		// full with every prompt "always allowed" but run_saved still denied stays full
		full := TrustPerms(TrustFull, kind)
		for _, p := range AllPerms {
			if full[p] == Ask {
				full[p] = Allow
			}
		}
		if got := TrustOf(full, kind); got != TrustFull {
			t.Errorf("%s full, prompts allowed: %s", kind, got)
		}
		full[PermRunSaved] = Allow
		if got := TrustOf(full, kind); got != TrustAll {
			t.Errorf("%s every permission allowed: %s", kind, got)
		}
		// a permission added in a later version joins an everything table as allow
		old := TrustPerms(TrustAll, kind)
		delete(old, PermScreenView)
		if got := FillPerms(old, kind)[PermScreenView]; got != Allow {
			t.Errorf("%s new permission in everything: %s", kind, got)
		}
		if got := TrustOf(old, kind); got == TrustAll {
			t.Errorf("%s missing permission reads as everything", kind)
		}
	}
	if got := TrustOf(map[string]Decision{PermMic: Allow}, "phone"); got != TrustFull {
		t.Errorf("one allow reads as %s", got)
	}
	if got := FillPerms(map[string]Decision{PermMic: Allow}, "phone")[PermScreenView]; got != Ask {
		t.Errorf("one allow fills screen as %s", got)
	}
}
