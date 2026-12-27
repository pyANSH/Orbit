// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// What this computer is and the picture on its desktop (PROTOCOL 69), without system calls, so every build tests it.
// Each system reads its own names in look_<system>.go:
//
//	DetectMachine() Machine                  // read once by the caller; a serial number is never read
//	WallpaperFiles() (files []string, ok bool) // the main screen's wallpaper, best first (none: a colour, a video, a
//	                                         // file Orbit may not read); ok false: couldn't tell this time
//	ReadWallpaper(path string) ([]byte, error) // that file as PNG or JPEG

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/model"
)

// maxWallpaper caps a wallpaper's file.
const maxWallpaper = 64 << 20

// Machine is this computer as it describes itself. Form is empty when the system doesn't say; Finish always has a value.
type Machine struct{ Form, Finish, Model, Maker string }

// boardNames are a PC's names from its firmware (SMBIOS), as Windows and Linux hand them out, and its chassis type.
type boardNames struct {
	maker, product, version, family string
	chassis                         int
}

// machine picks the names a person would know and the form.
func (b boardNames) machine() Machine {
	m := Machine{Form: chassisForm(b.chassis), Finish: "graphite", Maker: boardText(b.maker)}
	names := []string{b.product, b.family}
	if strings.EqualFold(m.Maker, "lenovo") { // its product name is an order code ("21CBCTO1WW")
		names = []string{b.version, b.family, b.product}
	}
	for _, n := range names {
		if m.Model = boardText(n); m.Model != "" {
			break
		}
	}
	if m.Form == "laptop" && gamingName(b.version+" "+b.family+" "+b.product) {
		m.Form = "gamingLaptop"
	}
	if strings.HasPrefix(strings.ToLower(m.Maker), "apple") { // Windows or Linux on a Mac
		mac := macMachine(m.Model, "")
		if m.Finish = mac.Finish; mac.Model != "" {
			m.Model, m.Form = mac.Model, mac.Form
		}
	}
	return m
}

// gamingNames are the names makers sell their gaming laptops under: thick ones, drawn as such.
var gamingNames = []string{"loq", "legion", "rog", "tuf", "predator", "nitro", "omen", "victus", "alienware", "aorus", "katana"}

// gamingName: one of them is a word of a laptop's firmware names.
func gamingName(names string) bool {
	return slices.ContainsFunc(strings.Fields(strings.ToLower(names)), func(w string) bool { return slices.Contains(gamingNames, w) })
}

// chassisForm is the form of an SMBIOS chassis type (DSP0134, 7.4.1); "" for those that say nothing (Other, Unknown,
// a docking station).
func chassisForm(t int) string {
	switch t {
	case 3, 4, 5, 6, 7, 24: // desktop, low profile, pizza box, mini tower, tower, sealed case
		return "tower"
	case 8, 9, 10, 11, 14, 30, 31, 32: // portable, laptop, notebook, hand held, sub notebook, tablet, convertible, detachable
		return "laptop"
	case 13:
		return "allInOne"
	case 15, 16, 35, 36: // space-saving, lunch box, mini PC, stick PC
		return "mini"
	case 17, 23, 25, 28, 29: // main server, rack mount, multi-system, blade, blade enclosure
		return "server"
	}
	return ""
}

// boardFiller are what makers leave in names they never filled in (compared in lower case, without a last dot).
var boardFiller = []string{"to be filled by o.e.m", "to be filled by oem", "system product name", "system manufacturer", "system version",
	"system family", "system name", "default string", "not specified", "not applicable", "not available", "none", "null", "n/a", "na",
	"unknown", "undefined", "empty", "invalid", "o.e.m", "oem", "product name", "lenovo product", "type1productconfigid", "type1family",
	"0123456789", "123456789", "x.x", "1.0", "0", "*"}

// boardText is a firmware name fit to show; "" for a placeholder.
func boardText(s string) string {
	s = CleanDisplay(s, model.MaxLookText)
	if slices.Contains(boardFiller, strings.TrimSuffix(strings.ToLower(s), ".")) {
		return ""
	}
	return s
}

// macModels are the Macs by the start of their identifier. Since 2022 the identifier says only "Mac16,1": then the
// name has to come from the Mac itself.
var macModels = []struct{ id, name string }{{"MacBookPro", "MacBook Pro"}, {"MacBookAir", "MacBook Air"}, {"MacBook", "MacBook"},
	{"iMacPro", "iMac Pro"}, {"iMac", "iMac"}, {"Macmini", "Mac mini"}, {"MacPro", "Mac Pro"}}

// macMachine is a Mac from its identifier (hw.model) and the name it gives itself ("" when it has none).
func macMachine(id, name string) Machine {
	m := Machine{Finish: "silver", Maker: "Apple", Model: CleanDisplay(name, model.MaxLookText)}
	for _, k := range macModels {
		if m.Model == "" && strings.HasPrefix(id, k.id) {
			m.Model = k.name
		}
	}
	for _, f := range []struct{ name, form string }{{"MacBook", "laptop"}, {"iMac", "allInOne"}, {"Mac mini", "mini"},
		{"Mac Studio", "mini"}, {"Mac Pro", "tower"}} {
		if strings.HasPrefix(m.Model, f.name) {
			m.Form = f.form
		}
	}
	return m
}

// ---- wallpaper ---------------------------------------------------------------------------------------------------

// wallpaperFile: path is a file of at most maxWallpaper.
func wallpaperFile(path string) error {
	fi, err := os.Stat(path)
	if err == nil && (!fi.Mode().IsRegular() || fi.Size() > maxWallpaper) {
		return errors.New("not a file, or too large")
	}
	return err
}

// readWallpaperFile reads a wallpaper's file, whatever its format.
func readWallpaperFile(path string) ([]byte, error) {
	if err := wallpaperFile(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxWallpaper))
}

// macMayRead: Orbit can open path without macOS asking the user first. granted says whether a privacy permission
// (kTCCService…) is already given; asking that never shows a prompt.
func macMayRead(path, home string, granted func(service string) bool) bool {
	path = strings.TrimPrefix(path, "/System/Volumes/Data") // the same place by its other name
	if granted("SystemPolicyAllFiles") {                    // Full Disk Access
		return true
	}
	in := func(dir string) bool { return strings.HasPrefix(strings.ToLower(path), strings.ToLower(dir)+"/") }
	switch {
	case in(home + "/Desktop"):
		return granted("SystemPolicyDesktopFolder")
	case in(home + "/Documents"):
		return granted("SystemPolicyDocumentsFolder")
	case in(home + "/Downloads"):
		return granted("SystemPolicyDownloadsFolder")
	case in("/Volumes"): // an external disk or a share: which of the two isn't worth finding out
		return granted("SystemPolicyRemovableVolumes") && granted("SystemPolicyNetworkVolumes")
	case strings.Contains(strings.ToLower(path), ".photoslibrary/"), in(home + "/Library/Mobile Documents"), in(home + "/Library/CloudStorage"),
		in(home + "/Library/Containers"), in(home + "/Library/Group Containers"): // Photos, cloud drives, other apps' data
		return false
	}
	return true
}

// wallpaperURI is the local path of a file: address or a plain path; "" for anything else.
func wallpaperURI(s string) string {
	if strings.HasPrefix(s, "/") {
		return s
	}
	if u, err := url.Parse(s); err == nil && u.Scheme == "file" {
		return u.Path
	}
	return ""
}

// gsettingsText is a string `gsettings get` prints ("'file:///a.jpg'\n").
func gsettingsText(out string) string {
	return strings.Trim(strings.TrimSpace(out), `'"`)
}

// kdeWallpaper finds the first screen's picture in Plasma's plasma-org.kde.plasma.desktop-appletsrc: a file, or the
// folder of a wallpaper package. Plasma keeps one desktop for each activity, and old ones: the current activity's is
// used, else the oldest. "" for a colour, a slideshow and any other wallpaper plugin.
func kdeWallpaper(conf, activity string) string {
	groups := map[string]map[string]string{}
	group := ""
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			group = line
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			if groups[group] == nil {
				groups[group] = map[string]string{}
			}
			k, _, _ = strings.Cut(k, "[") // "lastScreen[$i]"
			groups[group][k] = v
		}
	}
	best, number := "", 0
	for g, kv := range groups {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(g, "[Containments]["), "]"))
		if err != nil || kv["lastScreen"] != "0" {
			continue
		}
		if activity != "" && kv["activityId"] == activity {
			best = g
			break
		}
		if best == "" || n < number {
			best, number = g, n
		}
	}
	if groups[best]["wallpaperplugin"] != "org.kde.image" {
		return ""
	}
	return wallpaperURI(groups[best+"[Wallpaper][org.kde.image][General]"]["Image"])
}

// kdeActivity is the current activity's id in Plasma's kactivitymanagerdrc.
func kdeActivity(conf string) string {
	for _, line := range strings.Split(conf, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "currentActivity="); ok {
			return v
		}
	}
	return ""
}

// packageImage is the largest picture of a Plasma wallpaper package (contents/images/3840x2160.png); path itself when
// it isn't a folder.
func packageImage(path string) string {
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return path
	}
	dir := filepath.Join(path, "contents", "images")
	des, _ := os.ReadDir(dir)
	best, size := "", int64(0)
	for _, e := range des {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && fi.Size() > size {
			best, size = filepath.Join(dir, e.Name()), fi.Size()
		}
	}
	return best
}
