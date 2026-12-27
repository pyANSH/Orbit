// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DetectMachine reads the firmware's names the kernel shows everyone (the serial numbers beside them are root's only,
// and never opened).
func DetectMachine() Machine {
	read := func(name string) string {
		b, _ := os.ReadFile("/sys/class/dmi/id/" + name)
		return strings.TrimSpace(string(b))
	}
	b := boardNames{maker: read("sys_vendor"), product: read("product_name"), version: read("product_version"), family: read("product_family")}
	b.chassis, _ = strconv.Atoi(read("chassis_type"))
	return b.machine()
}

// WallpaperFiles knows GNOME's settings and Plasma's config file. Other desktops: none.
func WallpaperFiles() ([]string, bool) {
	importSessionEnv()
	path := ""
	switch desktop() {
	case "gnome":
		get := func(schema, key string) (string, error) {
			out, err := tool(2*time.Second, "gsettings", "get", "org.gnome.desktop."+schema, key)
			return gsettingsText(out), err
		}
		options, err := get("background", "picture-options")
		if err != nil {
			return nil, false
		}
		if options == "none" { // a colour
			return nil, true
		}
		if must(get("interface", "color-scheme")) == "prefer-dark" { // an older GNOME has neither this nor the next
			path = wallpaperURI(must(get("background", "picture-uri-dark")))
		}
		if path == "" {
			uri, err := get("background", "picture-uri")
			if err != nil {
				return nil, false
			}
			path = wallpaperURI(uri)
		}
	case "kde":
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, false
		}
		b, err := os.ReadFile(filepath.Join(dir, "plasma-org.kde.plasma.desktop-appletsrc"))
		if err != nil {
			return nil, false
		}
		now, _ := os.ReadFile(filepath.Join(dir, "kactivitymanagerdrc"))
		path = kdeWallpaper(string(b), kdeActivity(string(now)))
	}
	if path == "" {
		return nil, true
	}
	return []string{packageImage(path)}, true
}

// ReadWallpaper: PNG and JPEG are used; an SVG, WebP or JPEG XL (some distributions' own) is refused by the decoder.
func ReadWallpaper(path string) ([]byte, error) { return readWallpaperFile(path) }
