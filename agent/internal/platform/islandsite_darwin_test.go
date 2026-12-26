// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"orbit/internal/cocoa"
)

func TestIslandSiteInterrupted(t *testing.T) {
	ordinary := IslandCard{Kind: "info", ID: "site:prompt"}
	if siteInterrupted([]IslandCard{ordinary}) {
		t.Fatal("normal reminders cannot displace an open site")
	}
	for _, c := range []IslandCard{{Kind: "info", ID: "grab:1"}, {Kind: "otp"}, {Kind: "meeting"}, {Kind: "alert"}} {
		if !siteInterrupted([]IslandCard{ordinary, c}) {
			t.Errorf("priority card hidden: %s %s", c.Kind, c.ID)
		}
	}
}

func TestIslandSiteFrame(t *testing.T) {
	screen := cocoa.Rect{X: -1440, Y: 50, W: 1440, H: 875}
	compact := siteFrame(screen, &IslandSiteWindow{Width: 480, Height: 410}, false)
	if compact.W != 492 || compact.H != 458 || compact.X != -966 || compact.Y+compact.H != 920 {
		t.Errorf("compact frame %+v", compact)
	}
	large := siteFrame(screen, nil, true)
	if large.W <= compact.W || large.Y+large.H != compact.Y+compact.H {
		t.Errorf("expanded frame %+v", large)
	}
	screen = cocoa.Rect{X: 60, Y: -100, W: 700, H: 530}
	f := siteFrame(screen, nil, true)
	if f.X < screen.X || f.Y < screen.Y || f.X+f.W > screen.X+screen.W || f.Y+f.H > screen.Y+screen.H {
		t.Errorf("expanded view left the visible frame %+v", f)
	}
}

func TestIslandSiteNavigation(t *testing.T) {
	u, _ := url.Parse("https://board.example.org/projects")
	s := islandSitePanel{entry: u, spec: IslandSiteSpec{LoginHosts: []string{"Login.example.org"}}}
	cocoa.Pool(func() {
		cocoa.Load("Foundation")
		for _, raw := range []string{u.String(), "https://BOARD.example.org:443/other", "https://login.example.org/sign-in"} {
			if !s.allows(cocoa.URL(raw)) {
				t.Errorf("blocked allowed destination %s", raw)
			}
		}
		for _, raw := range []string{"", "about:blank", "http://board.example.org/", "file:///tmp/file", "https://board.example.org.example.net",
			"https://unlisted.example.org", "https://board.example.org:1234/", "https://name@board.example.org",
			"https://login.example.org@other.example.org", "https://127.0.0.1/", "orbit://board.example.org/"} {
			if s.allows(cocoa.URL(raw)) {
				t.Errorf("allowed destination %s", raw)
			}
		}
	})
}

// Run before creating a WKWebView. A user can remove an extension from a
// previous session before opening any of the site's pages in this process.
func TestIslandSiteColdRemoval(t *testing.T) {
	if os.Getenv("ORBIT_TEST_SITE_WEBKIT") == "" {
		t.Skip("needs AppKit")
	}
	id := fmt.Sprintf("example.cold-%d", time.Now().UnixNano())
	cocoa.Main(func() { siteProfile(id, true) })
	if err := RemoveIslandSite(id); err != nil {
		t.Fatal(err)
	}
	var exists bool
	cocoa.Main(func() { exists = siteProfile(id, false) != 0 })
	if exists {
		t.Fatal("profile identifier survived removal")
	}
}

// This fixture needs the AppKit main loop, but never shows a window, sends
// input or fetches a remote page. Only the local test HTML reads test data.
func TestIslandSiteWebKit(t *testing.T) {
	if os.Getenv("ORBIT_TEST_SITE_WEBKIT") == "" {
		t.Skip("ORBIT_TEST_SITE_WEBKIT=1 runs the offscreen WebKit fixture")
	}
	id := fmt.Sprintf("example.board-%d", time.Now().UnixNano())
	defer func() {
		if err := RemoveIslandSite(id); err != nil {
			t.Error(err)
		}
		if err := RemoveIslandSite(id + "-other"); err != nil {
			t.Error(err)
		}
	}()
	check := func(key string, seed bool, want string) {
		t.Helper()
		spec := IslandSiteSpec{Version: 1, ID: "board", Name: "Board", Title: "Open board", URL: "https://board.example.org/projects", Window: &IslandSiteWindow{Width: 480, Height: 410}}
		entry, _ := url.Parse(spec.URL)
		panel := &islandSitePanel{instance: key, spec: spec, entry: entry, screen: cocoa.Rect{W: 1440, H: 900}}
		ok := false
		cocoa.Main(func() {
			setupApp()
			if currentSite != nil {
				currentSite.free()
			}
			if !panel.create() {
				return
			}
			currentSite = panel
			panel.layout()
			cfg := cocoa.Send(panel.web, "configuration")
			store := cocoa.Send(cfg, "websiteDataStore")
			if cocoa.Get[bool](panel.panel, "isVisible") || cocoa.Send(store, "identifier") == 0 ||
				store == cocoa.Send(cocoa.Class("WKWebsiteDataStore"), "defaultDataStore") ||
				cocoa.Send(panel.web, "navigationDelegate") == mac.delegate {
				return
			}
			f := cocoa.Get[cocoa.Rect](panel.web, "frame")
			if f.W != 480 || f.H != 410 {
				return
			}
			panel.action(panel.size)
			if cocoa.Get[cocoa.Rect](panel.web, "frame").W <= f.W {
				return
			}
			script := "document.title=localStorage.getItem('fixture')||'empty'"
			if seed {
				script = "localStorage.setItem('fixture','saved');" + script
			}
			html := "<!doctype html><title>starting</title><script>" + script + "</script>"
			cocoa.Send(panel.web, "loadHTMLString:baseURL:", cocoa.String(html), cocoa.URL(spec.URL))
			ok = true
		})
		if !ok {
			t.Fatal("could not create isolated page and controls")
		}
		var title string
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
			cocoa.Main(func() { title = cocoa.GoString(cocoa.Send(panel.web, "title")) })
			if title == want {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("fixture did not reach %q (title %q)", want, title)
	}
	check(id, true, "saved")
	check(id+"-other", false, "empty")
	check(id, false, "saved")
	if err := RemoveIslandSite(id); err != nil {
		t.Fatal(err)
	}
	check(id, false, "empty")
}
