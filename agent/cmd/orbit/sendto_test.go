// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"orbit/internal/platform"
	"orbit/internal/server"
)

// memSendTo is a SendTo folder in memory: file name → link arguments ("" = not a link of ours).
type memSendTo struct {
	files  map[string]string
	state  map[string][]byte
	writes int
}

const memDir = "SendTo"

func (m *memSendTo) Dir() (string, error) { return memDir, nil }
func (m *memSendTo) Names(string) ([]string, error) {
	var out []string
	for n := range m.files {
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}
func (m *memSendTo) Args(p string) (string, error) {
	a, ok := m.files[filepath.Base(p)]
	if !ok {
		return "", os.ErrNotExist
	}
	return a, nil
}
func (m *memSendTo) Write(p, args, desc string) error {
	if !strings.HasPrefix(desc, "Send to ") {
		return errors.New("bad desc")
	}
	m.files[filepath.Base(p)] = args
	m.writes++
	return nil
}
func (m *memSendTo) Remove(p string) error { delete(m.files, filepath.Base(p)); return nil }
func (m *memSendTo) Load(p string) ([]byte, error) {
	if d, ok := m.state[p]; ok {
		return d, nil
	}
	return nil, os.ErrNotExist
}
func (m *memSendTo) Save(p string, d []byte) error { m.state[p] = d; return nil }

// One entry per paired device; renamed and unpaired devices follow; other programs' links and look-alikes are
// never touched; an entry the user deleted isn't added back while the device stays paired.
func TestSendToEntries(t *testing.T) {
	fs := &memSendTo{files: map[string]string{
		"Mail recipient.MAPIMail":    "",                       // Windows' own
		"Fax (Orbithread).lnk":       "--some-other-program",   // a look-alike that isn't ours
		"Old phone (Orbithread).lnk": sendToArgs("gone-phone"), // ours, device no longer paired
	}, state: map[string][]byte{}}
	m := newSendToMgr(fs, "state.json")
	targets := []server.SendTarget{{ID: "phone1", Name: "Pixel 8"}, {ID: "pc2", Name: `Desk: "big"/PC`}, {ID: "pc3", Name: "Pixel 8"}}
	m.refresh(targets)
	want := map[string]string{
		"Mail recipient.MAPIMail": "", "Fax (Orbithread).lnk": "--some-other-program",
		"Pixel 8 (Orbithread).lnk": sendToArgs("phone1"), "Desk bigPC (Orbithread).lnk": sendToArgs("pc2"), "Pixel 8 2 (Orbithread).lnk": sendToArgs("pc3"),
	}
	if !mapsEqual(fs.files, want) {
		t.Fatalf("files %v", fs.files)
	}
	// Unchanged targets: nothing rewritten.
	w := fs.writes
	m.refresh(targets)
	if fs.writes != w {
		t.Fatal("rewrote unchanged entries")
	}
	// The user deletes one; a rename and an unpair come in: the deleted one stays deleted.
	delete(fs.files, "Desk bigPC (Orbithread).lnk")
	m.refresh([]server.SendTarget{{ID: "phone1", Name: "Pixel 9"}, {ID: "pc2", Name: "Desk"}})
	want = map[string]string{"Mail recipient.MAPIMail": "", "Fax (Orbithread).lnk": "--some-other-program", "Pixel 9 (Orbithread).lnk": sendToArgs("phone1")}
	if !mapsEqual(fs.files, want) {
		t.Fatalf("after rename/delete: %v", fs.files)
	}
	// Remembered across restarts; forgotten once the device is unpaired (pairing again brings it back).
	m2 := newSendToMgr(fs, "state.json")
	m2.refresh([]server.SendTarget{{ID: "phone1", Name: "Pixel 9"}, {ID: "pc2", Name: "Desk"}})
	if _, ok := fs.files["Desk (Orbithread).lnk"]; ok {
		t.Fatal("re-added an entry the user deleted")
	}
	m2.refresh([]server.SendTarget{{ID: "phone1", Name: "Pixel 9"}})
	m2.refresh([]server.SendTarget{{ID: "phone1", Name: "Pixel 9"}, {ID: "pc2", Name: "Desk"}})
	if fs.files["Desk (Orbithread).lnk"] != sendToArgs("pc2") {
		t.Fatalf("re-paired device: %v", fs.files)
	}
	// No devices: only our entries go.
	m2.refresh(nil)
	if !mapsEqual(fs.files, map[string]string{"Mail recipient.MAPIMail": "", "Fax (Orbithread).lnk": "--some-other-program"}) {
		t.Fatalf("no devices: %v", fs.files)
	}
}

// Entries written as "(Orbit)", the product's name up to 5.1, get the new name; one the user deleted stays deleted.
func TestSendToRenamed(t *testing.T) {
	fs := &memSendTo{files: map[string]string{
		"Pixel 8 (Orbit).lnk": sendToArgs("phone1"),
		"Fax (Orbit).lnk":     "--some-other-program",
	}, state: map[string][]byte{"state.json": []byte(`{"written":{"Pixel 8 (Orbit).lnk":"phone1","Desk (Orbit).lnk":"pc2"}}`)}}
	newSendToMgr(fs, "state.json").refresh([]server.SendTarget{{ID: "phone1", Name: "Pixel 8"}, {ID: "pc2", Name: "Desk"}})
	want := map[string]string{"Pixel 8 (Orbithread).lnk": sendToArgs("phone1"), "Fax (Orbit).lnk": "--some-other-program"}
	if !mapsEqual(fs.files, want) {
		t.Fatalf("files %v", fs.files)
	}
}

func TestSendToName(t *testing.T) {
	for in, want := range map[string]string{
		"Pixel 8": "Pixel 8", `a<b>c:d"e/f\g|h?i*j`: "abcdefghij", "  ...  ": "Device", "Laptop.": "Laptop",
		"bidi‮exe.txt": "bidiexe.txt", strings.Repeat("x", 80): strings.Repeat("x", 47) + "…",
	} {
		if got := sendToName(in); got != want+platform.SendToSuffix {
			t.Errorf("sendToName(%q) = %q, want %q", in, got, want+platform.SendToSuffix)
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}
