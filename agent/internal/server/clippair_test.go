// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"testing"

	"orbit/internal/compat"
	"orbit/internal/config"
	"orbit/internal/model"
)

// usePair changes the clipboard part of one pair for a test.
func usePair(t *testing.T, host, peer compat.OS, mod func(*compat.Clipboard)) {
	t.Helper()
	old := lookupPair
	lookupPair = func(h, p compat.OS) compat.Profile {
		pr := old(h, p)
		if h == host && p == peer {
			mod(&pr.Clipboard)
		}
		return pr
	}
	t.Cleanup(func() { lookupPair = old })
}

// clipGoes is what of a clipboard goes to one device of each system.
type clipGoes struct{ text, image, big, mouse, mouseFiles bool }

func clipMatrix(t *testing.T, f *feat) map[compat.OS]clipGoes {
	t.Helper()
	msg := func(b model.ClipboardBody) model.Msg {
		raw, _ := json.Marshal(b)
		return model.Msg{Type: model.MsgClipboard, To: model.MsgToAll, Body: raw}
	}
	text := f.srv.clipTaker(msg(model.ClipboardBody{Text: "hi"}))
	image := f.srv.clipTaker(msg(model.ClipboardBody{Image: &model.ClipImage{Size: 1000}}))
	big := f.srv.clipTaker(msg(model.ClipboardBody{Image: &model.ClipImage{Size: clipImageMax}}))
	out := map[compat.OS]clipGoes{}
	for os, d := range map[compat.OS]model.Device{
		compat.Windows: {Kind: "pc", OS: "windows"}, compat.Mac: {Kind: "laptop", OS: "darwin"},
		compat.Linux: {Kind: "pc", OS: "linux"}, compat.Android: {Kind: "phone", OS: "android"},
		compat.IOS: {ID: "ios1", Kind: "phone", OS: "ios"}, compat.Unknown: {Kind: "pc"},
	} {
		out[os] = clipGoes{text(d), image(d), big(d), f.srv.shareClipOn(d, false), f.srv.shareClipOn(d, true)}
	}
	return out
}

// Changing one pair's clipboard changes what goes to that pair's devices and to no other's.
func TestClipboardPerPair(t *testing.T) {
	f := newFeat(t, nil)
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Clipboard = true; return nil })
	f.srv.reg.AddReport(model.Report{ID: "ios1", OS: "ios", ClipImages: true})
	old := goos
	t.Cleanup(func() { goos = old })
	hosts := map[string]compat.OS{"windows": compat.Windows, "darwin": compat.Mac, "linux": compat.Linux}
	before := map[string]map[compat.OS]clipGoes{}
	for name := range hosts {
		goos = name
		before[name] = clipMatrix(t, f)
		for os, g := range before[name] {
			want := clipGoes{true, true, true, os != compat.IOS, os.PC() || os == compat.Unknown}
			if g != want {
				t.Errorf("%s with %s: %+v, want %+v", name, os, g, want)
			}
		}
	}
	for _, host := range compat.Hosts {
		for _, peer := range compat.Peers {
			t.Run(compat.Pair{Host: host, Peer: peer}.String(), func(t *testing.T) {
				usePair(t, host, peer, func(c *compat.Clipboard) {
					*c = compat.Clipboard{Images: true, ImageMax: 1000, MouseFiles: !c.MouseFiles}
				})
				for name, h := range hosts {
					goos = name
					for os, got := range clipMatrix(t, f) {
						want := before[name][os]
						if h == host && os == peer {
							want = clipGoes{image: true, mouseFiles: !want.mouseFiles}
						}
						if got != want {
							t.Errorf("%s with %s: %+v, want %+v", h, os, got, want)
						}
					}
				}
			})
		}
	}
}

// A broadcast clip is still one message to "*"; a phone whose pair doesn't take it has none waiting, the other does.
func TestClipboardPairBroadcast(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone", OS: "android"})
	f.cfg.Update(func(c *config.Config) error {
		d := c.Devices[0]
		d.ID, d.Name, d.OS, d.TokenHash = "ios1", "iPhone", "ios", "x"
		c.Devices = append(c.Devices, d)
		return nil
	})
	f.srv.reg.AddReport(model.Report{ID: "ios1", Name: "iPhone", Kind: "phone", OS: "ios"})
	usePair(t, compat.FromGOOS(goos), compat.IOS, func(c *compat.Clipboard) { c.Text = false })
	got := func(id string) (n int, to string) {
		for _, m := range msgsFor(f, id, model.MsgClipboard) {
			n, to = n+1, m.To
		}
		return n, to
	}
	copyNow := func(text string) {
		f.desk.mu.Lock()
		f.desk.snap = text
		f.desk.mu.Unlock()
		f.srv.syncClipboard()
	}
	copyNow("for the Android phone")
	if n, to := got("phone1"); n != 1 || to != model.MsgToAll {
		t.Fatalf("Android: %d clips, to %q", n, to)
	}
	if n, _ := got("ios1"); n != 0 {
		t.Fatalf("iPhone: %d clips with text off for its pair", n)
	}
	lookupPair = compat.Lookup
	copyNow("for both")
	if a, _ := got("phone1"); a != 2 {
		t.Fatalf("Android: %d clips", a)
	}
	if i, _ := got("ios1"); i != 1 {
		t.Fatalf("iPhone: %d clips", i)
	}
}

func TestIOSClipboardWithoutRegistry(t *testing.T) {
	c := new(Server).clipboardFor(model.Device{Kind: "phone", OS: "ios"})
	if c.Images || !c.Text {
		t.Fatalf("without a report, only text should be available: %+v", c)
	}
}
