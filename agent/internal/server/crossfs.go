// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/xml"
	"html"
	"net/url"
	"path"
	"runtime"
	"strings"
)

// Files and folders that go from a Mac to Windows or back, with the mouse or a paste, land as that system's own:
//
//   - What one system leaves in every folder for itself stays behind (crossJunk): the Mac's .DS_Store, AppleDouble
//     "._" files, the custom-icon file "Icon\r" and .localized; Windows' Thumbs.db and desktop.ini; the trash and
//     index folders of a drive.
//   - Characters Windows doesn't allow in a name are swapped for their full-width twins on the way to Windows
//     (crossNameTo: `Plan "B"?` → `Plan ＂B＂？`), and swapped back on a Mac (crossNameHere). Finder's "/" in a name is
//     a ":" underneath, so "A/B test" in Finder is "A／B test" on Windows, and "A/B test" again when it comes back.
//     A last dot, which Windows drops, is a full-width one there.
//   - A web link file becomes the other system's (crossLink): a Mac's .webloc is a Windows .url, and back.
//   - The modified time goes along, and a hidden file stays hidden (a Mac's dot files on Windows; a Windows hidden
//     file is hidden in Finder).
//
// What a file holds is never changed, apart from a link file turned into the other kind.

// crossJunkFiles are files a system leaves for itself in folders, lower case.
var crossJunkFiles = map[string]bool{".ds_store": true, ".localized": true, "icon\r": true, "thumbs.db": true,
	"ehthumbs.db": true, "ehthumbs_vista.db": true, "desktop.ini": true, ".directory": true}

// crossJunkDirs are folders of a drive's own, never a person's.
var crossJunkDirs = map[string]bool{".spotlight-v100": true, ".trashes": true, ".fseventsd": true, ".temporaryitems": true,
	".documentrevisions-v100": true, "$recycle.bin": true, "system volume information": true}

// crossJunk: name (one element of a path) is left out of files that cross. dir: it is a folder.
func crossJunk(name string, dir bool) bool {
	l := strings.ToLower(name)
	if dir {
		return crossJunkDirs[l]
	}
	return crossJunkFiles[l] || strings.HasPrefix(name, "._")
}

// crossTwins: a character Windows forbids in a name, and its full-width twin. ':' is the '/' Finder shows.
var crossTwins = [][2]rune{{':', '／'}, {'<', '＜'}, {'>', '＞'}, {'"', '＂'}, {'|', '｜'}, {'?', '？'}, {'*', '＊'}, {'\\', '＼'}}

// crossNameTo is the name one element of a path should have on goos's PC ("windows": no forbidden characters, and
// no dot at the end, which Windows drops).
func crossNameTo(name, goos string) string {
	if goos != "windows" {
		return name
	}
	name = strings.Map(func(r rune) rune {
		for _, t := range crossTwins {
			if r == t[0] {
				return t[1]
			}
		}
		return r
	}, name)
	if strings.HasSuffix(name, ".") && strings.Trim(name, ".") != "" { // Windows drops a name's last dot
		name = strings.TrimSuffix(name, ".") + "．"
	}
	return name
}

// crossNameHere is a name that came from Windows as it should be on this PC: on a Mac the full-width twins are the
// characters again.
func crossNameHere(name string) string {
	if runtime.GOOS != "darwin" {
		return name
	}
	if n, ok := strings.CutSuffix(name, "．"); ok {
		name = n + "."
	}
	return strings.Map(func(r rune) rune {
		for _, t := range crossTwins {
			if r == t[1] {
				return t[0]
			}
		}
		return r
	}, name)
}

// crossRelTo is a relative path ("Folder/sub/file") with each element named for goos's PC.
func crossRelTo(rel, goos string) string {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		parts[i] = crossNameTo(p, goos)
	}
	return strings.Join(parts, "/")
}

// crossLinkMax: a link file bigger than this is no link file.
const crossLinkMax = 64 << 10

// crossLink turns a web link file named rel into goos's kind: the new name and what it holds, or ok false when it
// isn't one (or is already that system's).
func crossLink(rel string, b []byte, goos string) (string, []byte, bool) {
	ext := strings.ToLower(path.Ext(rel))
	stem := strings.TrimSuffix(rel, path.Ext(rel))
	switch {
	case ext == ".webloc" && goos == "windows":
		if u := weblocURL(b); u != "" {
			return stem + ".url", []byte("[InternetShortcut]\r\nURL=" + u + "\r\n"), true
		}
	case ext == ".url" && goos == "darwin":
		if u := urlFileURL(b); u != "" {
			return stem + ".webloc", []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>URL</key>
	<string>` + html.EscapeString(u) + `</string>
</dict>
</plist>
`), true
		}
	}
	return "", nil, false
}

// crossOS is a device's system as runtime.GOOS names it.
func crossOS(os string) string {
	switch strings.ToLower(os) {
	case "macos", "mac", "darwin":
		return "darwin"
	}
	return strings.ToLower(os)
}

// weblocURL is the URL of a .webloc (an XML property list; a binary one isn't read).
func weblocURL(b []byte) string {
	d := xml.NewDecoder(bytes.NewReader(b))
	key, inKey, inString := "", false, false
	for {
		tok, err := d.Token()
		if err != nil {
			return ""
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inKey, inString = t.Name.Local == "key", t.Name.Local == "string"
		case xml.EndElement:
			inKey, inString = false, false
		case xml.CharData:
			switch {
			case inKey:
				key = strings.TrimSpace(string(t))
			case inString && key == "URL":
				return linkOK(strings.TrimSpace(string(t)))
			}
		}
	}
}

// urlFileURL is the URL= line of a Windows .url file.
func urlFileURL(b []byte) string {
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "URL="); ok {
			return linkOK(strings.TrimSpace(v))
		}
	}
	return ""
}

// linkOK is u when it is a web or mail link with no line break; "" otherwise (a link file that runs something is
// not turned into one that runs it on the other system).
func linkOK(u string) string {
	p, err := url.Parse(u)
	if err != nil || strings.ContainsAny(u, "\r\n") {
		return ""
	}
	switch strings.ToLower(p.Scheme) {
	case "http", "https", "mailto", "ftp":
		return u
	}
	return ""
}
