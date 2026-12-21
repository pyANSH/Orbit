// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Files follow the mouse between two PCs (PROTOCOL 51.9), like copied text does (sharemouse.go, "copy and paste
// follows the mouse"). Copy files on one PC, move the mouse to the other, paste there: as the mouse leaves, the PC it
// leaves uploads what it copied into a staging folder on the other one and puts those copies on that PC's clipboard.
// It works both ways: the PC whose mouse it is pushes on the way out, the visited PC pushes when the mouse goes back
// (the "clipget" line). The uploads are the remote screen's (screenclip.go), without a screen session:
//
//	POST /api/sharemouse/files/file?batch=&rel=   one file into the batch's staging folder
//	POST /api/sharemouse/files/put {"batch","roots"}   the batch onto the clipboard
//
// Both take only a paired PC that this PC shares a mouse with (either way round), and only while "Share the
// clipboard" is on here and that PC may set this PC's clipboard.

const (
	// shareFilesAuto: what a crossing carries without being asked: nobody said "send this", they only copied it.
	shareFilesAuto = clipAutoMax
	// shareFilesTimeout: one upload, however slow the link is.
	shareFilesTimeout = 15 * time.Minute
	// shareFilesTell: an upload that took longer says when it is done (a short one is there before the hand is).
	shareFilesTell = 2 * time.Second
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/sharemouse/files/file", s.devSoft(auth.PermClipboard, s.shareFileIn))
		s.mux.Handle("POST /api/sharemouse/files/put", s.devSoft(auth.PermClipboard, s.shareFilesPut))
	})
}

// ---- the PC the mouse leaves ----------------------------------------------------------------------------------

// errShareBig: more was copied than a crossing carries.
type errShareBig struct {
	total int64
	n     int
	limit int64 // what a crossing carries: in all, or for one file when one is bigger
}

func (e errShareBig) Error() string {
	return fmt.Sprintf("%d file(s) of %s are more than a crossing carries", e.n, humanSize(e.total))
}

// shareFilesOut puts this PC's copied files on dev's clipboard as the mouse goes there. files: the clipboard holds
// files (whether or not they went), so its text, their names, isn't sent in their place.
func (s *Server) shareFilesOut(dev model.Device) (files bool) {
	if !s.cfg.Get().ShareMouse.Clipboard || s.opt.Demo {
		return false
	}
	if !s.shareClipOn(dev, true) { // not for this pair of systems: nor are the files' names
		return shareHasFiles()
	}
	seq := clipSeq()
	paths, _ := clipFiles()
	if len(paths) == 0 {
		return false
	}
	st := s.clipState()
	st.mu.Lock()
	skip := (st.own != 0 && st.own == seq) || (seq != 0 && st.sharePushed[dev.ID] == seq) || st.shareBusy[dev.ID]
	if !skip {
		st.shareBusy[dev.ID] = true
	}
	st.mu.Unlock()
	if skip { // they came from there, they are there already, or they are on their way
		return true
	}
	done := func(went bool) {
		st.mu.Lock()
		delete(st.shareBusy, dev.ID)
		if went && seq != 0 {
			st.sharePushed[dev.ID] = seq
		}
		st.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), shareFilesTimeout)
	defer cancel()
	start := time.Now()
	n, total, names, err := s.shareFilesSend(ctx, dev, paths, shareFilesAuto, maxClipFile, false)
	var big errShareBig
	switch {
	case errors.As(err, &big):
		done(true) // said once for this copy, not at every crossing
		logf("sharemouse: the copied files stay here: %v", err)
		s.notify(platform.Note{Title: "Too much to paste on " + dev.Name, Silent: true,
			Text: fmt.Sprintf("You copied %s. Copy and paste between PCs carries up to %s. Drag the files across instead.",
				humanSize(big.total), humanSize(big.limit))})
	case err != nil:
		done(false)
		logf("sharemouse: the copied files didn't reach %s: %v", dev.Name, err)
	default:
		done(true)
		took := time.Since(start)
		logf("sharemouse: %d copied file(s) (%s) are on %s's clipboard after %s", n, humanSize(total), dev.Name, took.Round(time.Millisecond))
		if took > shareFilesTell {
			s.notify(platform.Note{Title: "Ready to paste on " + dev.Name, Text: shareFilesNames(names), Silent: true})
		}
	}
	return true
}

// shareHasFiles: the clipboard here holds files.
func shareHasFiles() bool {
	paths, _ := clipFiles()
	return len(paths) > 0
}

// shareFilesNames is the top-level names of a transfer as one line: "a.pdf", "a.pdf and b.png", "a.pdf and 4 more".
func shareFilesNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return fmt.Sprintf("%s and %d more", names[0], len(names)-1)
}

// shareFilesSend uploads paths (files and folders; at most limit bytes, each file at most each) to dev and has it put
// them on its clipboard, or, with drag, hold them under the mouse there. n files of total bytes went; names are the
// top-level ones.
func (s *Server) shareFilesSend(ctx context.Context, dev model.Device, paths []string, limit, each int64, drag bool) (n int, total int64, names []string, err error) {
	files, total, err := walkClip(paths)
	var dirs []clipEntry
	if err == nil {
		dirs = walkClipDirs(paths, files) // empty folders go too: no file would bring them
	}
	switch {
	case err != nil:
		return 0, 0, nil, err
	case len(files) == 0 && len(dirs) == 0:
		return 0, 0, nil, errors.New("there is no file in what was copied")
	case total > limit:
		return 0, 0, nil, errShareBig{total: total, n: len(files), limit: limit}
	}
	for _, f := range files {
		if f.Size > each {
			return 0, 0, nil, errShareBig{total: f.Size, n: 1, limit: each}
		}
	}
	batch := config.RandomHex(8)
	to := peerProfile(dev.Kind, dev.OS).Files // each file as that system has its own (crossfs.go)
	sent := make([]clipEntry, 0, len(files)+len(dirs))
	for _, d := range dirs {
		rel := crossRelTo(d.Rel, to)
		q := url.Values{"batch": {batch}, "rel": {rel}, "dir": {"1"}}
		if platform.FileHidden(d.abs) {
			q.Set("h", "1")
		}
		if err := s.shareFilesCall(ctx, dev, "/file", q, http.NoBody, 0); err != nil {
			return 0, 0, nil, err
		}
		sent = append(sent, clipEntry{Rel: rel})
	}
	for _, f := range files {
		fh, err := os.Open(f.abs)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("couldn't read %s: %w", path.Base(f.Rel), err)
		}
		rel, body, size := crossRelTo(f.Rel, to), io.Reader(io.LimitReader(fh, f.Size)), f.Size
		if ext := strings.ToLower(path.Ext(f.Rel)); f.Size <= crossLinkMax && (ext == ".webloc" || ext == ".url") {
			if b, rerr := io.ReadAll(body); rerr == nil {
				body, size = bytes.NewReader(b), int64(len(b))
				if r2, b2, ok := crossLink(f.Rel, b, to); ok {
					rel, body, size = crossRelTo(r2, to), bytes.NewReader(b2), int64(len(b2))
				}
			}
		}
		q := url.Values{"batch": {batch}, "rel": {rel}}
		if !f.mod.IsZero() {
			q.Set("mt", strconv.FormatInt(f.mod.UnixMilli(), 10))
		}
		if platform.FileHidden(f.abs) {
			q.Set("h", "1")
		}
		err = s.shareFilesCall(ctx, dev, "/file", q, body, size)
		fh.Close()
		if err != nil {
			return 0, 0, nil, err
		}
		sent = append(sent, clipEntry{Rel: rel})
	}
	names = clipRoots(sent)
	body, _ := json.Marshal(map[string]any{"batch": batch, "roots": names, "drag": drag})
	if err := s.shareFilesCall(ctx, dev, "/put", nil, bytes.NewReader(body), int64(len(body))); err != nil {
		return 0, 0, nil, err
	}
	return len(files), total, names, nil
}

// shareFilesCall makes one POST to dev's /api/sharemouse/files<sub>.
func (s *Server) shareFilesCall(ctx context.Context, dev model.Device, sub string, q url.Values, body io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/sharemouse/files"+sub, q), body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	if sub == "/put" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach %s: %w", dev.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return fmt.Errorf("%s runs an Orbithread that takes no files with the mouse yet", dev.Name)
	}
	var e struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
	return fmt.Errorf("%s said %d: %s", dev.Name, resp.StatusCode, cmp.Or(cleanLabel(e.Error, 200), "no"))
}

// ---- the PC the mouse arrives on ------------------------------------------------------------------------------

// shareFilesPeer: the request comes from a paired PC this PC shares a mouse with, and it may set the clipboard here.
func (s *Server) shareFilesPeer(w http.ResponseWriter, r *http.Request) (*auth.Peer, bool) {
	p := peerOf(r)
	cfg := s.cfg.Get()
	d, paired := cfg.Device(cmp.Or(p, &auth.Peer{}).DeviceID)
	if p == nil || p.Local || !paired || !auth.IsPC(d.Kind) {
		writeErr(w, http.StatusForbidden, "only another of your PCs can bring files with its mouse")
		return nil, false
	}
	st := s.smState()
	st.mu.Lock()
	_, in := st.ins[p.DeviceID]
	_, out := st.links[p.DeviceID]
	st.mu.Unlock()
	switch {
	case !in && !out:
		writeErr(w, http.StatusForbidden, "these two PCs share no mouse")
	case !cfg.ShareMouse.Clipboard || !s.clipPair(p.DeviceID).MouseFiles:
		writeErr(w, http.StatusForbidden, "this PC doesn't share its clipboard with the mouse")
	case !s.clipAllowed(p.DeviceID, false):
		writeErr(w, http.StatusForbidden, permMessage(p, auth.PermClipboard))
	default:
		return p, true
	}
	return nil, false
}

// shareFileIn: POST /api/sharemouse/files/file?batch=&rel= — one file into the batch's staging folder.
func (s *Server) shareFileIn(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.shareFilesPeer(w, r); !ok {
		return
	}
	s.clipStage(w, r)
}

// shareFilesPut: POST /api/sharemouse/files/put {"batch","roots","drag"?} — the batch's top-level files and folders
// onto this PC's clipboard; with drag, under the mouse that PC holds here (sharedrag.go), or onto the clipboard when
// this PC can't.
func (s *Server) shareFilesPut(w http.ResponseWriter, r *http.Request) {
	p, okPeer := s.shareFilesPeer(w, r)
	if !okPeer {
		return
	}
	var in struct {
		Batch string   `json:"batch"`
		Roots []string `json:"roots"`
		Drag  bool     `json:"drag"`
	}
	if !decode(w, r, &in) {
		return
	}
	paths, aerr := s.clipBatchPaths(in.Batch, in.Roots)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if in.Drag && (s.shareDragHome(p, paths) || s.shareDragTake(p, paths)) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "n": len(paths), "how": "drag"})
		return
	}
	if err := setClipFiles(paths); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't put the files on the clipboard: "+err.Error())
		return
	}
	st := s.clipState()
	st.mu.Lock()
	st.own = clipSeq() // they came from there: the mouse going back doesn't bring them along again
	st.mu.Unlock()
	logf("sharemouse: %d file(s) or folder(s) from %s are on the clipboard here", len(paths), p.Name)
	if in.Drag {
		s.notify(platform.Note{Device: p.Name, Title: "The files are on the clipboard", Silent: true,
			Text: "They couldn't be dropped where you let go. Paste them where they should go."})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "n": len(paths), "how": "clipboard"})
}

// humanSize is n bytes as a person reads them: "812 KB", "3.4 MB", "1.2 GB".
func humanSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+(1<<9))>>10)
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}
