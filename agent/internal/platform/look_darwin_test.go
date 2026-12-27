// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

// The wallpaper agent's list: the newest choice that applies to the main display counts, never the screen saver's
// (Idle) or another display's.
func TestMacWallpaperChoice(t *testing.T) {
	const head = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0">`
	place := func(key, provider, asset, set string) string {
		conf := base64.StdEncoding.EncodeToString([]byte(head + `<dict><key>assetID</key><string>` + asset + `</string></dict></plist>`))
		return `<key>` + key + `</key><dict><key>Content</key><dict><key>Choices</key><array><dict><key>Provider</key><string>` + provider +
			`</string><key>Configuration</key><data>` + conf + `</data></dict></array></dict><key>LastSet</key><date>` + set + `</date></dict>`
	}
	list := func(displays string) string {
		p := filepath.Join(t.TempDir(), "Index.plist")
		body := head + `<dict><key>AllSpacesAndDisplays</key><dict>` + place("Desktop", "com.apple.wallpaper.choice.image", "", "2026-01-01T00:00:00Z") +
			`</dict><key>Displays</key><dict>` + displays + `</dict></dict></plist>`
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	aerial := place("Linked", "com.apple.wallpaper.choice.aerials", "ASSET-1", "2026-02-01T00:00:00Z")
	idle := place("Idle", "com.apple.wallpaper.choice.aerials", "ASSET-2", "2026-03-01T00:00:00Z")
	for _, c := range []struct{ name, displays, kind, aerial string }{
		{"the main display's", `<key>MAIN</key><dict>` + aerial + `</dict>`, "aerials", "ASSET-1"},
		{"another display's", `<key>OTHER</key><dict>` + aerial + `</dict>`, "image", ""},
		{"a screen saver", `<key>MAIN</key><dict>` + idle + `</dict>`, "image", ""},
	} {
		if kind, id := macWallpaperChoice(list(c.displays), "MAIN"); kind != c.kind || id != c.aerial {
			t.Errorf("%s: %q %q", c.name, kind, id)
		}
	}
	if kind, id := macWallpaperChoice(filepath.Join(t.TempDir(), "none"), "MAIN"); kind != "" || id != "" {
		t.Errorf("no list: %q %q", kind, id)
	}
}
