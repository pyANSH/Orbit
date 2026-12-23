// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"orbit/assets"
	"orbit/internal/notices"
)

// defaultEpoch is the build time when SOURCE_DATE_EPOCH isn't set (matches agent/build.sh).
const defaultEpoch = 1767225600 // 2026-01-01T00:00:00Z

// bundleFile is one file of the zipped app bundle.
type bundleFile struct {
	name string
	mode fs.FileMode
	data []byte
}

// macapp writes out (Orbithread-mac.zip): Orbit.app with a universal binary made of the two thin darwin builds, its
// Info.plist and icon, and Orbit's licence and the third-party notices in Resources (the copies embedded in the agent,
// internal/notices). The zip is reproducible: same inputs and mtime, same bytes. Unsigned; agent/mac/sign.sh
// signs and notarizes it on a Mac.
func macapp(arm64Path, amd64Path, version, out string, mtime time.Time) error {
	num := numericVersion(version)
	if num == "" {
		return fmt.Errorf("version %q: want digits and dots (with an optional -suffix)", version)
	}
	arm, err := readSlice(arm64Path, macho.CpuArm64)
	if err != nil {
		return err
	}
	amd, err := readSlice(amd64Path, macho.CpuAmd64)
	if err != nil {
		return err
	}
	exe, err := universal(amd, arm)
	if err != nil {
		return err
	}
	icns, err := makeICNS(assets.MacIconPNG)
	if err != nil {
		return err
	}
	files := []bundleFile{
		{"Orbit.app/Contents/Info.plist", 0o644, infoPlist(num, os.Getenv("ORBIT_URL"))},
		{"Orbit.app/Contents/MacOS/Orbit", 0o755, exe},
		{"Orbit.app/Contents/Resources/Orbit.icns", 0o644, icns},
		{"Orbit.app/Contents/Resources/en.lproj/InfoPlist.strings", 0o644, []byte(infoStrings)},
		{"Orbit.app/Contents/Resources/LICENSE", 0o644, []byte(notices.Licence)},
		{"Orbit.app/Contents/Resources/THIRD_PARTY_NOTICES.md", 0o644, []byte(notices.ThirdParty)},
	}
	z, err := zipBundle(files, mtime)
	if err != nil {
		return err
	}
	if err := writeFile(out, z); err != nil {
		return err
	}
	fmt.Printf("%s: Orbit.app %s (universal arm64+x86_64, %d bytes)\n", out, num, len(z))
	return nil
}

// zipapp writes out from the bundle directory app (an Orbit.app that mac/build.sh signed ad hoc after macapp):
// the same reproducible zip as macapp, with every file of the bundle (the signature in _CodeSignature too).
// Executable files keep 0755, the rest are 0644. Symbolic links aren't expected in Orbit.app and are refused.
func zipapp(app, out string, mtime time.Time) error {
	base := filepath.Base(filepath.Clean(app))
	var files []bundleFile
	err := filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file", p)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(app, p)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		files = append(files, bundleFile{name: path.Join(base, filepath.ToSlash(rel)), mode: mode, data: data})
		return nil
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("%s: no files", app)
	}
	z, err := zipBundle(files, mtime)
	if err != nil {
		return err
	}
	return writeFile(out, z)
}

// readSlice reads a thin Mach-O executable and checks it is built for cpu.
func readSlice(p string, cpu macho.Cpu) ([]byte, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	got, err := machoCPU(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if got != cpu {
		return nil, fmt.Errorf("%s: built for %v, want %v", p, got, cpu)
	}
	return b, nil
}

// numericVersion is the version without its -/+ suffix ("3.1.0-dev" → "3.1.0"), or "" if that isn't dotted digits.
func numericVersion(v string) string {
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for _, p := range strings.Split(v, ".") {
		if _, err := strconv.ParseUint(p, 10, 32); err != nil {
			return ""
		}
	}
	return v
}

// sourceDateEpoch is the reproducible build time (SOURCE_DATE_EPOCH, else defaultEpoch).
func sourceDateEpoch() (time.Time, error) {
	s := os.Getenv("SOURCE_DATE_EPOCH")
	if s == "" {
		return time.Unix(defaultEpoch, 0).UTC(), nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 315532800 { // zip (DOS) times start in 1980
		return time.Time{}, fmt.Errorf("SOURCE_DATE_EPOCH=%q: want Unix seconds from 1980 on", s)
	}
	return time.Unix(n, 0).UTC(), nil
}

// zipBundle zips files plus their parent directories, sorted, with a fixed mtime and Unix modes (made by Unix,
// so Archive Utility and ditto keep the executable bit).
func zipBundle(files []bundleFile, mtime time.Time) ([]byte, error) {
	entries := map[string]bundleFile{}
	for _, f := range files {
		entries[f.name] = f
		for d := path.Dir(f.name); d != "."; d = path.Dir(d) {
			entries[d+"/"] = bundleFile{name: d + "/", mode: fs.ModeDir | 0o755}
		}
	}
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		f := entries[n]
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: mtime}
		if f.mode.IsDir() {
			h.Method = zip.Store
		}
		h.SetMode(f.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// infoPlist is Contents/Info.plist for version (numeric) and the project URL shown in the copyright line.
func infoPlist(version, url string) []byte {
	if url == "" {
		url = "https://github.com/pyANSH/Orbit"
	}
	return fmt.Appendf(nil, infoPlistTmpl, esc(version), esc(version),
		esc("Copyright (c) Ayan Shrivastava (@pyANSH) and the Orbithread contributors. Open source, see "+url))
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// infoStrings is the name people see (Finder, Dock, Launchpad, System Settings, the menu bar): Orbithread. The bundle on
// disk stays Orbit.app, as every version since 3.1 installed it, so an update replaces it in place and keeps its Open at
// Login entry, its permissions and the paths that agents' hooks and MCP settings hold. macOS shows this name only when
// LSHasLocalizedDisplayName is set and Info.plist's own CFBundleDisplayName is the bundle's file name.
const infoStrings = `"CFBundleDisplayName" = "Orbithread";
"CFBundleName" = "Orbithread";
`

// LSUIElement: Orbit lives in the menu bar; it turns into a regular app (Dock icon) while its window is open.
const infoPlistTmpl = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleDisplayName</key>
	<string>Orbit</string>
	<key>CFBundleExecutable</key>
	<string>Orbit</string>
	<key>CFBundleIconFile</key>
	<string>Orbit</string>
	<key>CFBundleIdentifier</key>
	<string>dev.orbit.mac</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>Orbit</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>%s</string>
	<key>CFBundleVersion</key>
	<string>%s</string>
	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleURLName</key>
			<string>Phone number</string>
			<key>CFBundleTypeRole</key>
			<string>Viewer</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>tel</string>
			</array>
		</dict>
	</array>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.utilities</string>
	<key>LSHasLocalizedDisplayName</key>
	<true/>
	<key>LSMinimumSystemVersion</key>
	<string>14.0</string>
	<key>LSUIElement</key>
	<true/>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSHumanReadableCopyright</key>
	<string>%s</string>
	<key>NSAppleEventsUsageDescription</key>
	<string>Orbithread reads and controls what Music or Spotify is playing, and asks System Events to shut down or restart when you choose that from your phone.</string>
	<key>NSBluetoothAlwaysUsageDescription</key>
	<string>Orbithread reaches your phone over Bluetooth when there is no network, and shows which of your Bluetooth accessories are connected to this Mac.</string>
	<key>NSLocalNetworkUsageDescription</key>
	<string>Orbithread finds your phone and talks to it over your local network.</string>
	<key>NSMicrophoneUsageDescription</key>
	<string>Orbithread uses your microphone only for voice commands and meetings when you turn them on, and when you send it to another computer as a remote mic.</string>
	<key>NSLocationUsageDescription</key>
	<string>Orbithread records where your Mac is when you turn on Location in Orbithread's settings, so you can find it from your other devices.</string>
	<key>NSLocationWhenInUseUsageDescription</key>
	<string>Orbithread records where your Mac is when you turn on Location in Orbithread's settings, so you can find it from your other devices.</string>
	<key>NSLocationAlwaysAndWhenInUseUsageDescription</key>
	<string>Orbithread records where your Mac is when you turn on Location in Orbithread's settings, so you can find it from your other devices.</string>
</dict>
</plist>
`
