// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"

	"orbit/internal/platform"
	"orbit/internal/server"
	"orbit/internal/tray"
)

// Explorer "Send to" entries (docs/PROTOCOL.md 27.3): one shortcut per paired phone or PC in the user's SendTo
// folder, "<device> (Orbithread).lnk" → `Orbit.exe send --device <id>`, kept in step with the paired devices (checked
// with the tray tooltip, every 30 s, rewritten only when the list changed). An entry the user deletes isn't
// added again while that device stays paired (DataDir\sendto.json). Only the installed copy writes entries;
// Uninstall removes them. Orbit never touches another program's links: only "* (Orbithread).lnk" files (and "* (Orbit).lnk", their name up to 5.1) whose
// arguments start with "send --device ".

// sendToFS is what managing the entries touches; tests fake it.
type sendToFS interface {
	Dir() (string, error)
	Names(dir string) ([]string, error)  // file names in dir
	Args(path string) (string, error)    // a link's arguments
	Write(path, args, desc string) error // a link to Orbit.exe
	Remove(path string) error
	Load(path string) ([]byte, error) // the state file
	Save(path string, data []byte) error
}

// sendToState is DataDir\sendto.json.
type sendToState struct {
	Written map[string]string `json:"written,omitempty"` // file name → device id, as last written
	Removed []string          `json:"removed,omitempty"` // device ids whose entry the user deleted
}

const maxSendToEntries = 16

type sendToMgr struct {
	mu        sync.Mutex
	fs        sendToFS
	statePath string
	st        sendToState
	sig       string // the targets last applied
}

func newSendToMgr(fs sendToFS, statePath string) *sendToMgr {
	m := &sendToMgr{fs: fs, statePath: statePath}
	if data, err := fs.Load(statePath); err == nil {
		if err := json.Unmarshal(data, &m.st); err != nil {
			log.Printf("send to: %s: %v", filepath.Base(statePath), err)
		}
	}
	return m
}

func sendToArgs(id string) string { return platform.SendToArgsPrefix + id }

// sendToName is a device's entry file name: its name without characters Windows refuses in file names (or that
// read as something else), at most 48 characters, then " (Orbithread).lnk".
func sendToName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return -1
		}
		return r
	}, platform.CleanDisplay(name, 48))
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" {
		name = "Device"
	}
	return name + platform.SendToSuffix
}

// refresh brings the entries in line with targets (the paired devices); cheap when nothing changed.
func (m *sendToMgr) refresh(targets []server.SendTarget) {
	if len(targets) > maxSendToEntries {
		targets = targets[:maxSendToEntries]
	}
	var sig strings.Builder
	for _, t := range targets {
		fmt.Fprintf(&sig, "%s\x00%s\x00", t.ID, t.Name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sig == sig.String() && m.sig != "" {
		return
	}
	if err := m.applyLocked(targets); err != nil {
		if !errors.Is(err, platform.ErrUnsupported) {
			log.Printf("send to: %v", err)
		}
		return
	}
	m.sig = sig.String()
}

func (m *sendToMgr) applyLocked(targets []server.SendTarget) error {
	dir, err := m.fs.Dir()
	if err != nil {
		return err
	}
	names, err := m.fs.Names(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	paired := map[string]bool{}
	for _, t := range targets {
		paired[t.ID] = true
	}
	// Ours: "* (Orbithread).lnk" (or the old suffix) with our arguments; file name → device id.
	ours := map[string]string{}
	for _, n := range names {
		if !platform.IsSendToName(n) {
			continue
		}
		if args, err := m.fs.Args(filepath.Join(dir, n)); err == nil {
			if id, ok := strings.CutPrefix(args, platform.SendToArgsPrefix); ok {
				ours[n] = id
			}
		}
	}
	// An entry written before and gone now, for a device still paired: the user deleted it.
	removed := slices.DeleteFunc(slices.Clone(m.st.Removed), func(id string) bool { return !paired[id] })
	for n, id := range m.st.Written {
		if _, ok := ours[n]; !ok && paired[id] && !slices.Contains(removed, id) {
			removed = append(removed, id)
		}
	}
	// What should be there.
	want := map[string]string{} // file name → device id
	descs := map[string]string{}
	for _, t := range targets {
		if slices.Contains(removed, t.ID) || !server.ValidDeviceArg(t.ID) {
			continue
		}
		n := sendToName(t.Name)
		for i := 2; want[n] != ""; i++ {
			n = strings.TrimSuffix(sendToName(t.Name), platform.SendToSuffix) + fmt.Sprintf(" %d", i) + platform.SendToSuffix
		}
		want[n], descs[n] = t.ID, "Send to "+platform.CleanDisplay(t.Name, 60)+" with Orbithread"
	}
	var errs []error
	for n, id := range ours {
		if want[n] != id {
			if err := m.fs.Remove(filepath.Join(dir, n)); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
			delete(ours, n)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(want)) {
		if _, ok := ours[n]; ok {
			continue
		}
		if err := m.fs.Write(filepath.Join(dir, n), sendToArgs(want[n]), descs[n]); err != nil {
			errs = append(errs, err)
			delete(want, n)
		}
	}
	st := sendToState{Written: want, Removed: removed}
	if len(st.Written) == 0 {
		st.Written = nil
	}
	if !maps.Equal(st.Written, m.st.Written) || !slices.Equal(st.Removed, m.st.Removed) {
		m.st = st
		data, _ := json.Marshal(m.st)
		if err := m.fs.Save(m.statePath, data); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// osSendTo is the real thing: links to exe in the user's SendTo folder.
type osSendTo struct{ exe string }

func (osSendTo) Dir() (string, error) { return platform.SendToDir() }
func (osSendTo) Names(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	return out, err
}
func (osSendTo) Args(path string) (string, error) {
	_, args, err := platform.ReadLinkArgs(path)
	return args, err
}
func (o osSendTo) Write(path, args, desc string) error {
	return platform.WriteSendToLink(path, o.exe, args, desc)
}
func (osSendTo) Remove(path string) error            { return os.Remove(path) }
func (osSendTo) Load(path string) ([]byte, error)    { return os.ReadFile(path) }
func (osSendTo) Save(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }

// ---- wiring (gui.go) -----------------------------------------------------------------------------------

// sendToEntries manages the "Send to" entries; nil = none (not Windows, demo, or not the installed copy: a
// portable or development copy never writes links to itself).
var sendToEntries *sendToMgr

func newSendToEntries(f flags) *sendToMgr {
	if f.demo || runtime.GOOS != "windows" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil || !samePath(exe, platform.InstalledExe()) {
		return nil
	}
	return newSendToMgr(osSendTo{exe: platform.InstalledExe()}, filepath.Join(platform.DataDir(), platform.SendToState))
}

// refreshSendTargets updates the tray's "Send clipboard to…" submenu and the "Send to" entries.
func refreshSendTargets(srv *server.Server) {
	targets := srv.SendTargets()
	list := make([]tray.Target, 0, len(targets))
	for _, t := range targets {
		if len(list) == maxSendToEntries {
			break
		}
		list = append(list, tray.Target{ID: t.ID, Name: platform.CleanDisplay(t.Name, 60)})
	}
	tray.SetSendTargets(list)
	if sendToEntries != nil {
		sendToEntries.refresh(targets)
	}
}

// sendClipboardTo sends this PC's clipboard to one device (tray), with a toast saying how it went.
func sendClipboardTo(srv *server.Server, id string) {
	t, err := srv.SendClipboardTo(id)
	if err != nil {
		platform.Notify(platform.Note{Title: "Clipboard not sent", Text: err.Error(), Silent: true})
		return
	}
	platform.Notify(platform.Note{Title: "Clipboard sent", Text: "to " + t.Name, Silent: true})
}
