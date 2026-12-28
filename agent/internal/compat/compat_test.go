// SPDX-License-Identifier: GPL-3.0-or-later

package compat

import (
	"testing"

	"orbit/internal/auth"
)

// Every host has a registered profile with every peer, under its own Pair.
func TestEveryPairRegistered(t *testing.T) {
	for _, h := range Hosts {
		for _, p := range Peers {
			pr, ok := profiles[Pair{h, p}]
			if !ok {
				t.Errorf("%s: no profile", Pair{h, p})
				continue
			}
			if pr.Pair != (Pair{h, p}) {
				t.Errorf("%s: profile says %s", Pair{h, p}, pr.Pair)
			}
		}
	}
	if want := len(Hosts) * len(Peers); len(profiles) != want {
		t.Errorf("%d profiles, want %d", len(profiles), want)
	}
	for _, h := range Hosts {
		if got := Lookup(h, Unknown); got != fallback(h) {
			t.Errorf("%s with an unknown peer: %+v", h, got)
		}
	}
}

// The values each pair has today (what the server did before compat). A change for one pair changes one row.
func TestProfiles(t *testing.T) {
	win := Files{WindowsNames: true, LinkExt: ".url"}
	mac := Files{LinkExt: ".webloc"}
	type row struct {
		phoneTile, control, relay bool
		files                     Files
		ctrlForCmd, winKeys       bool // ShareMouse: a Mac host's capture only
		around                    bool // ShareMouse: Windows to Windows only
		clip                      Clipboard
	}
	clipIOS := Clipboard{Text: true, Images: true, ImageMax: 8 << 20}
	clipAndroid := Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true}
	clipPC := Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true}
	want := map[Pair]row{}
	for _, h := range Hosts {
		want[Pair{h, Android}] = row{phoneTile: true, control: true}
		want[Pair{h, IOS}] = row{relay: true}
		want[Pair{h, Windows}] = row{files: win}
		want[Pair{h, Mac}] = row{files: mac}
		want[Pair{h, Linux}] = row{}
		want[Pair{h, Unknown}] = row{relay: true}
	}
	// A Mac sends Command shortcuts as Ctrl to everything but another Mac (and an iPhone, which is never a target),
	// and its own shortcuts as Windows' to Windows.
	want[Pair{Mac, Android}] = row{phoneTile: true, control: true, ctrlForCmd: true}
	want[Pair{Mac, Windows}] = row{files: win, ctrlForCmd: true, winKeys: true}
	want[Pair{Mac, Linux}] = row{ctrlForCmd: true}
	want[Pair{Mac, Unknown}] = row{relay: true, ctrlForCmd: true}
	want[Pair{Windows, Windows}] = row{files: win, around: true}
	for pair, w := range want {
		switch pair.Peer {
		case Android:
			w.clip = clipAndroid
		case IOS:
			w.clip = clipIOS
		default:
			w.clip = clipPC
		}
		p := Lookup(pair.Host, pair.Peer)
		got := row{p.ShareMouse.PhoneTarget, p.PhoneControl, p.Push.Relay, p.Files,
			p.ShareMouse.CtrlForCommand, p.ShareMouse.WindowsShortcuts, p.ShareMouse.Around, p.Clipboard}
		if got != w {
			t.Errorf("%s: %+v, want %+v", pair, got, w)
		}
	}
}

func TestPeerOS(t *testing.T) {
	for _, c := range []struct {
		kind, os string
		want     OS
	}{
		{"pc", "windows", Windows}, {"laptop", "Windows", Windows}, {"server", "linux", Linux},
		{"pc", "darwin", Mac}, {"laptop", "macos", Mac}, {"pc", "mac", Mac}, {"pc", "MacOS", Mac},
		{"phone", "android", Android}, {"tablet", "Android", Android}, {"phone", "ios", IOS}, {"phone", "iOS", IOS},
		{"", "android", Android}, {"watch", "android", Android},
		// nothing guessed, nothing that doesn't fit the kind
		{"", "darwin", Mac}, {"", "windows", Windows},
		{"phone", "", Unknown}, {"pc", "", Unknown}, {"", "", Unknown}, {"phone", "windows", Unknown},
		{"pc", "android", Unknown}, {"laptop", "ios", Unknown}, {"pc", "osx", Unknown}, {"phone", "iphone", Unknown},
		{"pc", "freebsd", Unknown}, {"pc", " windows", Unknown},
	} {
		if got := PeerOS(c.kind, c.os); got != c.want {
			t.Errorf("PeerOS(%q, %q) = %s, want %s", c.kind, c.os, got, c.want)
		}
	}
	for _, k := range []string{"pc", "laptop", "server", "phone", "tablet", "watch"} {
		if PeerOS(k, "linux").PC() != auth.IsPC(k) || PeerOS(k, "android").Mobile() == auth.IsPC(k) {
			t.Errorf("kind %q: PeerOS disagrees with auth.IsPC", k)
		}
	}
}

func TestHost(t *testing.T) {
	for goos, want := range map[string]OS{"windows": Windows, "darwin": Mac, "linux": Linux, "freebsd": Linux} {
		if got := FromGOOS(goos); got != want {
			t.Errorf("FromGOOS(%q) = %s, want %s", goos, got, want)
		}
	}
	if !HostOS().PC() {
		t.Errorf("HostOS() = %s", HostOS())
	}
	if Lookup(Unknown, Android) != Lookup(Linux, Android) || Lookup(Android, IOS) != Lookup(Linux, IOS) {
		t.Error("a host that isn't Windows or Mac should be Linux")
	}
	if ForDevice("phone", "android") != For(Android) {
		t.Error("ForDevice")
	}
}
