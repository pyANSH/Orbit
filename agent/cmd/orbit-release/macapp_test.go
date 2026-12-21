// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/binary"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/assets"
)

// thinMachO is a minimal 64-bit Mach-O executable (header only) for cpu, followed by n payload bytes.
func thinMachO(cpu macho.Cpu, sub uint32, n int) []byte {
	b := make([]byte, 0, 32+n)
	for _, v := range []uint32{macho.Magic64, uint32(cpu), sub, uint32(macho.TypeExec), 0, 0, 0, 0} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	for i := range n {
		b = append(b, byte(i*7+int(cpu)))
	}
	return b
}

func TestUniversal(t *testing.T) {
	amd := thinMachO(macho.CpuAmd64, 3, 40000)
	arm := thinMachO(macho.CpuArm64, 0, 20001)
	fat, err := universal(amd, arm)
	if err != nil {
		t.Fatal(err)
	}
	ff, err := macho.NewFatFile(bytes.NewReader(fat))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		cpu  macho.Cpu
		sub  uint32
		data []byte
	}{{macho.CpuAmd64, 3, amd}, {macho.CpuArm64, 0, arm}}
	if ff.Magic != macho.MagicFat || len(ff.Arches) != len(want) {
		t.Fatalf("magic %x, %d arches", ff.Magic, len(ff.Arches))
	}
	for i, a := range ff.Arches {
		w := want[i]
		if a.Cpu != w.cpu || a.SubCpu != w.sub || a.Align != fatAlign || a.Offset%(1<<fatAlign) != 0 {
			t.Errorf("arch %d: %+v", i, a.FatArchHeader)
		}
		if !bytes.Equal(fat[a.Offset:a.Offset+a.Size], w.data) {
			t.Errorf("arch %d: slice bytes differ", i)
		}
	}
	if _, err := universal(arm, arm); err == nil {
		t.Error("duplicate CPU accepted")
	}
	if _, err := universal(fat); err == nil {
		t.Error("fat input accepted as a slice")
	}
}

// readICNS splits an icns container into its entries, checking the lengths add up.
func readICNS(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	if string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:])) != len(b) {
		t.Fatalf("bad icns header % x (len %d)", b[:8], len(b))
	}
	out := map[string][]byte{}
	for p := b[8:]; len(p) > 0; {
		n := int(binary.BigEndian.Uint32(p[4:]))
		if n < 8 || n > len(p) {
			t.Fatalf("entry %q: length %d of %d", p[:4], n, len(p))
		}
		out[string(p[:4])] = p[8:n]
		p = p[n:]
	}
	return out
}

func TestICNS(t *testing.T) {
	icns, err := makeICNS(assets.IconPNG)
	if err != nil {
		t.Fatal(err)
	}
	src, _ := png.DecodeConfig(bytes.NewReader(assets.IconPNG))
	entries := readICNS(t, icns)
	for _, it := range icnsTypes {
		data, ok := entries[it.typ]
		if it.px > src.Width {
			if ok {
				t.Errorf("%s: upscaled to %d from %d", it.typ, it.px, src.Width)
			}
			continue
		}
		if !ok {
			t.Errorf("%s missing", it.typ)
			continue
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != it.px || cfg.Height != it.px {
			t.Errorf("%s: %dx%d, %v; want %d px", it.typ, cfg.Width, cfg.Height, err, it.px)
		}
	}
}

func TestShrink(t *testing.T) {
	// Opaque 3×3 checkerboard (white corners) down to 2×2: each output pixel covers 1 + 2·½ + ¼ source pixels.
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for y := range 3 {
		for x := range 3 {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 255
			}
			src.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	got := shrink(src, 2).RGBAAt(0, 0)
	// weights: white (0,0) 4/9, black (1,0),(0,1) 2/9 each, white (1,1) 1/9 → 5/9 white = 142.
	if want := uint8(142); got.R != want || got.A != 255 {
		t.Errorf("got %v, want R=%d A=255", got, want)
	}
	for _, w := range boxWeights(256, 3) {
		var sum float64
		for _, tp := range w {
			sum += tp.w
		}
		if sum < 0.999999 || sum > 1.000001 {
			t.Errorf("weights sum to %v", sum)
		}
	}
}

func TestMacappZip(t *testing.T) {
	dir := t.TempDir()
	arm, amd := filepath.Join(dir, "arm64"), filepath.Join(dir, "amd64")
	os.WriteFile(arm, thinMachO(macho.CpuArm64, 0, 5000), 0o755)
	os.WriteFile(amd, thinMachO(macho.CpuAmd64, 3, 6000), 0o755)
	mtime := time.Unix(defaultEpoch, 0).UTC()
	outs := []string{filepath.Join(dir, "a.zip"), filepath.Join(dir, "b.zip")}
	for _, o := range outs {
		if err := macapp(arm, amd, "3.1.0-dev", o, mtime); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := os.ReadFile(outs[0])
	b, _ := os.ReadFile(outs[1])
	if !bytes.Equal(a, b) {
		t.Fatal("two runs differ")
	}
	if err := macapp(amd, arm, "3.1.0", outs[0], mtime); err == nil {
		t.Error("swapped architectures accepted")
	}

	zr, err := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		files[f.Name] = f
		if f.CreatorVersion>>8 != 3 {
			t.Errorf("%s: created by %d, want 3 (Unix)", f.Name, f.CreatorVersion>>8)
		}
		if !f.Modified.Equal(mtime) {
			t.Errorf("%s: mtime %v", f.Name, f.Modified)
		}
		want := os.FileMode(0o644)
		if strings.HasSuffix(f.Name, "/") {
			want = os.ModeDir | 0o755
		} else if f.Name == "Orbit.app/Contents/MacOS/Orbit" {
			want = 0o755
		}
		if f.Mode() != want {
			t.Errorf("%s: mode %v, want %v", f.Name, f.Mode(), want)
		}
	}
	wantNames := []string{"Orbit.app/", "Orbit.app/Contents/", "Orbit.app/Contents/Info.plist",
		"Orbit.app/Contents/MacOS/", "Orbit.app/Contents/MacOS/Orbit",
		"Orbit.app/Contents/Resources/", "Orbit.app/Contents/Resources/LICENSE", "Orbit.app/Contents/Resources/Orbit.icns",
		"Orbit.app/Contents/Resources/THIRD_PARTY_NOTICES.md", "Orbit.app/Contents/Resources/en.lproj/",
		"Orbit.app/Contents/Resources/en.lproj/InfoPlist.strings"}
	if strings.Join(names, " ") != strings.Join(wantNames, " ") {
		t.Errorf("entries %v\nwant    %v", names, wantNames)
	}
	exe := readZip(t, files["Orbit.app/Contents/MacOS/Orbit"])
	if ff, err := macho.NewFatFile(bytes.NewReader(exe)); err != nil || len(ff.Arches) != 2 {
		t.Errorf("executable is not a 2-arch universal binary: %v", err)
	}
	readICNS(t, readZip(t, files["Orbit.app/Contents/Resources/Orbit.icns"]))
	if b := readZip(t, files["Orbit.app/Contents/Resources/THIRD_PARTY_NOTICES.md"]); !bytes.HasPrefix(b, []byte("# Third-party notices")) {
		t.Errorf("THIRD_PARTY_NOTICES.md starts %.30q", b)
	}
	if b := readZip(t, files["Orbit.app/Contents/Resources/LICENSE"]); !bytes.Contains(b, []byte("GNU GENERAL PUBLIC LICENSE")) {
		t.Errorf("LICENSE starts %.30q", b)
	}

	if b := readZip(t, files["Orbit.app/Contents/Resources/en.lproj/InfoPlist.strings"]); !bytes.Contains(b, []byte(`"CFBundleDisplayName" = "Orbithread";`)) {
		t.Errorf("InfoPlist.strings = %q", b)
	}

	plist := plistDict(t, readZip(t, files["Orbit.app/Contents/Info.plist"]))
	for k, v := range map[string]string{
		"CFBundleIdentifier": "dev.orbit.mac", "CFBundleExecutable": "Orbit", "CFBundleIconFile": "Orbit",
		"CFBundleShortVersionString": "3.1.0", "CFBundleVersion": "3.1.0", "LSMinimumSystemVersion": "14.0",
		// people see Orbithread (en.lproj/InfoPlist.strings); macOS wants the file name here for that
		"CFBundleDisplayName": "Orbit", "LSHasLocalizedDisplayName": "true",
		"LSUIElement": "true", "NSHighResolutionCapable": "true", "CFBundlePackageType": "APPL",
	} {
		if plist[k] != v {
			t.Errorf("Info.plist %s = %q, want %q", k, plist[k], v)
		}
	}
	for _, k := range []string{"NSBluetoothAlwaysUsageDescription", "NSAppleEventsUsageDescription",
		"NSLocalNetworkUsageDescription", "NSMicrophoneUsageDescription", "NSHumanReadableCopyright", "CFBundleURLTypes"} {
		if plist[k] == "" {
			t.Errorf("Info.plist: %s missing", k)
		}
	}
	if !strings.Contains(plist["CFBundleURLTypes"], "tel") {
		t.Errorf("CFBundleURLTypes = %q, want the tel scheme", plist["CFBundleURLTypes"])
	}
}

func readZip(t *testing.T, f *zip.File) []byte {
	t.Helper()
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// plistDict parses the top-level dict of an XML plist: each key maps to its string value, "true"/"false", or
// (for arrays and dicts) the concatenated text inside them.
func plistDict(t *testing.T, b []byte) map[string]string {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(b))
	out := map[string]string{}
	var key string
	depth, inKey := 0, false
	var text strings.Builder
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("Info.plist: %v", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 3 { // plist > dict > value
				if el.Name.Local == "key" {
					inKey = true
				}
				text.Reset()
			}
			if depth == 3 && (el.Name.Local == "true" || el.Name.Local == "false") {
				text.WriteString(el.Name.Local)
			}
		case xml.CharData:
			if depth >= 3 {
				text.Write(bytes.TrimSpace(el))
			}
		case xml.EndElement:
			if depth == 3 {
				if inKey {
					key, inKey = text.String(), false
				} else {
					out[key] = text.String()
				}
			}
			depth--
		}
	}
}

// zipapp zips a bundle directory (the signed app) the way macapp zips the unsigned one: reproducible, modes kept.
func TestZipapp(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "Orbit.app")
	for name, mode := range map[string]os.FileMode{"Contents/Info.plist": 0o600, "Contents/MacOS/Orbit": 0o700,
		"Contents/_CodeSignature/CodeResources": 0o644} {
		p := filepath.Join(app, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	mtime := time.Unix(defaultEpoch, 0).UTC()
	a, b := filepath.Join(dir, "a.zip"), filepath.Join(dir, "b.zip")
	for _, o := range []string{a, b} {
		if err := zipapp(app, o, mtime); err != nil {
			t.Fatal(err)
		}
	}
	za, _ := os.ReadFile(a)
	zb, _ := os.ReadFile(b)
	if !bytes.Equal(za, zb) {
		t.Fatal("two runs differ")
	}
	zr, err := zip.NewReader(bytes.NewReader(za), int64(len(za)))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]os.FileMode{}
	for _, f := range zr.File {
		got[f.Name] = f.Mode()
		if !f.Modified.Equal(mtime) {
			t.Errorf("%s: mtime %v", f.Name, f.Modified)
		}
	}
	want := map[string]os.FileMode{"Orbit.app/": os.ModeDir | 0o755, "Orbit.app/Contents/": os.ModeDir | 0o755,
		"Orbit.app/Contents/Info.plist": 0o644, "Orbit.app/Contents/MacOS/": os.ModeDir | 0o755,
		"Orbit.app/Contents/MacOS/Orbit": 0o755, "Orbit.app/Contents/_CodeSignature/": os.ModeDir | 0o755,
		"Orbit.app/Contents/_CodeSignature/CodeResources": 0o644}
	if len(got) != len(want) {
		t.Fatalf("entries %v\nwant %v", got, want)
	}
	for n, m := range want {
		if got[n] != m {
			t.Errorf("%s: mode %v, want %v", n, got[n], m)
		}
	}
	os.Symlink("MacOS/Orbit", filepath.Join(app, "Contents/link"))
	if err := zipapp(app, a, mtime); err == nil {
		t.Error("a symbolic link was zipped")
	}
}
