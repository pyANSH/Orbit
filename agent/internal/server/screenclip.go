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
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Copy on one PC, paste on the other during a screen session (PROTOCOL 20.7). Text already travels with the paste
// event; this moves files, folders and images. The viewing PC pushes its clipboard to the shared PC when you paste
// into the viewer (the shared PC puts the files on its clipboard and presses Ctrl+V) and pulls the shared PC's
// clipboard when you copy there or leave the viewer (the files land in a staging folder and on this PC's clipboard).
// Only a control session can do either; nothing moves while the clipboard is a password manager's.

const (
	clipMaxFiles = 5000
	maxClipFile  = 512 << 20 // one file of a paste or copy (PROTOCOL 20.7)
	clipMaxTotal = 2 << 30   // a paste or copy brings at most this much
	clipAutoMax  = 256 << 20 // entering or leaving the viewer brings at most this much (?auto=1)
	clipKeep     = 24 * time.Hour
)

// Clipboard access; tests replace these.
var (
	clipSeq      = platform.ClipboardSeq
	clipFiles    = platform.ClipboardFiles
	setClipFiles = platform.SetClipboardFiles
	clipImage    = platform.ClipboardImage
	setClipImage = platform.SetClipboardImage
	clipDir      = func() string { return filepath.Join(os.TempDir(), "Orbit-clip") }
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// the shared PC (the session's device, control only)
		s.mux.Handle("GET /api/screen/clip", s.devSoft(auth.PermScreenControl, s.clipInfo))
		s.mux.Handle("GET /api/screen/clip/file", s.devSoft(auth.PermScreenControl, s.clipFileOut))
		s.mux.Handle("GET /api/screen/clip/image", s.devSoft(auth.PermScreenControl, s.clipImageOut))
		s.mux.Handle("POST /api/screen/clip/file", s.devSoft(auth.PermScreenControl, s.clipFileIn))
		s.mux.Handle("POST /api/screen/clip/put", s.devSoft(auth.PermScreenControl, s.clipPut))
		s.mux.Handle("POST /api/screen/clip/image", s.devSoft(auth.PermScreenControl, s.clipImageIn))
		// the viewing PC's dashboard
		s.mux.Handle("POST /api/devices/{id}/screen/clip/push", s.localOnly(s.clipPush))
		s.mux.Handle("POST /api/devices/{id}/screen/clip/pull", s.localOnly(s.clipPull))
	})
}

type clipEntry struct {
	Rel  string `json:"rel"` // "Folder/sub/file.txt", forward slashes
	Size int64  `json:"size"`
	abs  string
	mod  time.Time // modified (sharefiles.go sends it along)
}

// clipInfoBody is GET /api/screen/clip.
type clipInfoBody struct {
	Seq   uint32      `json:"seq"`
	Kind  string      `json:"kind"` // files | image | text | own (what we pasted here) | none
	Files []clipEntry `json:"files,omitempty"`
	Total int64       `json:"total,omitempty"`
	Text  string      `json:"text,omitempty"`
}

type clipShare struct {
	mu      sync.Mutex
	out     map[string]clipOut // session hash → the clipboard as last listed for it
	batches map[string]string  // upload batch → its staging folder
	own     uint32             // clipboard sequence after our own write (a pasted push, a pull)
	pulled  map[string]uint32  // device id → the shared PC's sequence we pulled last
	pushed  map[string]uint32  // device id → this PC's sequence we pushed there last
	// files that follow the mouse (sharefiles.go)
	sharePushed map[string]uint32 // device id → this PC's sequence put on that PC's clipboard last
	shareBusy   map[string]bool   // device id → files are on their way there now
}

type clipOut struct {
	seq   uint32
	files []clipEntry
	image []byte
}

var clipShares sync.Map // *Server → *clipShare

func (s *Server) clipState() *clipShare {
	v, _ := clipShares.LoadOrStore(s, &clipShare{out: map[string]clipOut{}, batches: map[string]string{}, pulled: map[string]uint32{}, pushed: map[string]uint32{},
		sharePushed: map[string]uint32{}, shareBusy: map[string]bool{}})
	return v.(*clipShare)
}

// clipSession: the request's ?session= is a control session of its peer.
func (s *Server) clipSession(r *http.Request) (string, *apiError) {
	tok := r.URL.Query().Get("session")
	s.screenMu.Lock()
	ss, aerr := s.sessionFor(peerOf(r), tok)
	if aerr == nil && !ss.control {
		aerr = &apiError{http.StatusForbidden, "this screen session is view-only"}
	}
	s.screenMu.Unlock()
	return tok, aerr
}

// ---- the shared PC ---------------------------------------------------------------------------------------

func (s *Server) clipInfo(w http.ResponseWriter, r *http.Request) {
	tok, aerr := s.clipSession(r)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	st := s.clipState()
	seq := clipSeq()
	st.mu.Lock()
	own := seq != 0 && seq == st.own
	st.mu.Unlock()
	info := clipInfoBody{Seq: seq, Kind: "none"}
	out := clipOut{seq: seq}
	switch {
	case own:
		info.Kind = "own"
	default:
		if paths, _ := clipFiles(); len(paths) > 0 {
			files, total, err := walkClip(paths)
			if err != nil {
				writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
				return
			}
			info.Kind, info.Files, info.Total, out.files = "files", files, total, files
		} else if img, _ := clipImage(); len(img) > 0 {
			info.Kind, info.Total, out.image = "image", int64(len(img)), img
		} else if text, sensitive, err := s.opt.Desktop.ClipboardSnapshot(); err == nil && !sensitive && text != "" && len(text) <= maxClipboard {
			info.Kind, info.Text = "text", text
		}
	}
	st.mu.Lock()
	st.out[auth.HashToken(tok)] = out
	st.mu.Unlock()
	writeJSON(w, http.StatusOK, info)
}

// walkClip lists the copied files, folders expanded (symlinks skipped), with paths relative to their parent.
func walkClip(paths []string) ([]clipEntry, int64, error) {
	var out []clipEntry
	var total int64
	for _, root := range paths {
		base := filepath.Dir(root)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && p != root && crossJunk(d.Name(), true) {
				return fs.SkipDir // a drive's trash or index (crossfs.go)
			}
			if err != nil || d.Type()&fs.ModeSymlink != 0 || d.IsDir() || !d.Type().IsRegular() {
				return nil // unreadable entries and links are left out
			}
			if p != root && crossJunk(d.Name(), false) {
				return nil // what a system leaves in folders for itself (crossfs.go)
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(base, p)
			if err != nil {
				return nil
			}
			if len(out) >= clipMaxFiles {
				return fmt.Errorf("more than %d files copied", clipMaxFiles)
			}
			total += fi.Size()
			out = append(out, clipEntry{Rel: filepath.ToSlash(rel), Size: fi.Size(), abs: p, mod: fi.ModTime()})
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// walkClipDirs lists the folders among paths that walkClip found no file under: the empty ones, which no file
// would bring along. Paths relative like walkClip's.
func walkClipDirs(paths []string, files []clipEntry) []clipEntry {
	has := map[string]bool{} // every folder a listed file lies in
	for _, f := range files {
		for d := path.Dir(f.Rel); d != "." && d != "/" && !has[d]; d = path.Dir(d) {
			has[d] = true
		}
	}
	var out []clipEntry
	for _, root := range paths {
		base := filepath.Dir(root)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if p != root && crossJunk(d.Name(), true) {
				return fs.SkipDir
			}
			rel, rerr := filepath.Rel(base, p)
			if rerr != nil {
				return nil
			}
			if rel = filepath.ToSlash(rel); has[rel] {
				return nil
			}
			if len(out) >= clipMaxFiles {
				return fs.SkipAll
			}
			out = append(out, clipEntry{Rel: rel, abs: p})
			return nil
		})
	}
	return out
}

func (s *Server) clipFileOut(w http.ResponseWriter, r *http.Request) {
	tok, aerr := s.clipSession(r)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	st := s.clipState()
	st.mu.Lock()
	out := st.out[auth.HashToken(tok)]
	st.mu.Unlock()
	if err != nil || i < 0 || i >= len(out.files) || r.URL.Query().Get("seq") != strconv.FormatUint(uint64(out.seq), 10) {
		writeErr(w, http.StatusNotFound, "that file isn't on the clipboard any more")
		return
	}
	f, err := os.Open(out.files[i].abs)
	if err != nil {
		writeErr(w, http.StatusNotFound, "couldn't read "+path.Base(out.files[i].Rel))
		return
	}
	defer f.Close()
	longTransfer(w)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(out.files[i].Size, 10))
	io.CopyN(w, f, out.files[i].Size)
}

func (s *Server) clipImageOut(w http.ResponseWriter, r *http.Request) {
	tok, aerr := s.clipSession(r)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	st := s.clipState()
	st.mu.Lock()
	out := st.out[auth.HashToken(tok)]
	st.mu.Unlock()
	if len(out.image) == 0 || r.URL.Query().Get("seq") != strconv.FormatUint(uint64(out.seq), 10) {
		writeErr(w, http.StatusNotFound, "that image isn't on the clipboard any more")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(out.image)
}

// clipRel checks an uploaded relative path: plain names only, cleaned like received files' names.
func clipRel(rel string) (string, bool) {
	parts := strings.Split(rel, "/")
	if rel == "" || len(parts) > 32 {
		return "", false
	}
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", false
		}
		name := cleanName(p)
		if strings.HasPrefix(p, ".") && !strings.HasPrefix(name, ".") && name != "file" { // a dot file stays one
			name = "." + name
		}
		parts[i] = crossNameHere(name) // a name made fit for Windows is the Mac's own again (crossfs.go)
	}
	if rel = filepath.Join(parts...); !filepath.IsLocal(rel) {
		return "", false
	}
	return rel, true
}

// clipBatch is the batch's staging folder name: 16 hex digits (config.RandomHex(8) on the sending PC), never a
// path ("" otherwise).
func clipBatch(batch string) string {
	if !validFileID(batch) {
		return ""
	}
	return plainName(batch)
}

// clipFileIn: POST /api/screen/clip/file?session=&batch=&rel= — one pushed file into the batch's staging folder.
func (s *Server) clipFileIn(w http.ResponseWriter, r *http.Request) {
	if _, aerr := s.clipSession(r); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	s.clipStage(w, r)
}

// clipStage saves the request's body as ?rel= in ?batch='s staging folder.
func (s *Server) clipStage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	batch := clipBatch(q.Get("batch"))
	rel, okRel := clipRel(q.Get("rel"))
	if batch == "" || !okRel {
		writeErr(w, http.StatusBadRequest, "bad batch or path")
		return
	}
	longTransfer(w)
	st := s.clipState()
	st.mu.Lock()
	dir, have := st.batches[batch]
	if !have {
		if len(st.batches) >= 64 {
			clear(st.batches)
		}
		dir = filepath.Join(clipDir(), batch)
		st.batches[batch] = dir
	}
	st.mu.Unlock()
	if !have {
		pruneClipDir(s.now())
	}
	dst := filepath.Join(dir, rel)
	if q.Get("dir") == "1" { // a folder no file lies in (sharefiles.go): files bring theirs along
		if err := os.MkdirAll(dst, 0o700); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't create the folder")
			return
		}
		if q.Get("h") == "1" {
			platform.SetFileHidden(dst)
		}
		ok(w)
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't create the staging folder")
		return
	}
	if err := writeClipFile(dst, r.Body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if ms, err := strconv.ParseInt(q.Get("mt"), 10, 64); err == nil && ms > 0 { // as the other PC has it (crossfs.go)
		t := time.UnixMilli(ms)
		os.Chtimes(dst, t, t)
	}
	if q.Get("h") == "1" {
		platform.SetFileHidden(dst)
	}
	ok(w)
}

func writeClipFile(dst string, body io.Reader) error {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("couldn't save " + filepath.Base(dst))
	}
	_, err = io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return errors.New("the file didn't arrive in full")
	}
	markDownloaded(dst)
	return nil
}

// pruneClipDir drops staging folders older than clipKeep (pasted copies live wherever they were pasted).
func pruneClipDir(now time.Time) {
	ents, _ := os.ReadDir(clipDir())
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > clipKeep {
			os.RemoveAll(filepath.Join(clipDir(), e.Name()))
		}
	}
}

// clipPut: POST /api/screen/clip/put?session= {"batch","roots"} — the batch's top-level files and folders onto the
// clipboard, then Ctrl+V where the pointer is.
func (s *Server) clipPut(w http.ResponseWriter, r *http.Request) {
	tok, aerr := s.clipSession(r)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	var in struct {
		Batch string   `json:"batch"`
		Roots []string `json:"roots"`
		Paste *bool    `json:"paste"` // false: only onto the clipboard (absent = paste)
	}
	if !decode(w, r, &in) {
		return
	}
	paths, aerr := s.clipBatchPaths(in.Batch, in.Roots)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if err := setClipFiles(paths); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't put the files on the clipboard: "+err.Error())
		return
	}
	s.pasteHere(r, tok, in.Paste == nil || *in.Paste)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "n": len(paths)})
}

// clipBatchPaths: the uploaded batch's top-level files and folders named by roots, as they lie in its staging folder.
func (s *Server) clipBatchPaths(batch string, roots []string) ([]string, *apiError) {
	nothing := &apiError{http.StatusBadRequest, "nothing was uploaded for that paste"}
	st := s.clipState()
	st.mu.Lock()
	dir, have := st.batches[batch]
	st.mu.Unlock()
	if !have || len(roots) == 0 || len(roots) > clipMaxFiles {
		return nil, nothing
	}
	var paths []string
	for _, root := range roots {
		rel, okRel := clipRel(root)
		if !okRel || strings.ContainsRune(rel, filepath.Separator) {
			return nil, &apiError{http.StatusBadRequest, "bad root"}
		}
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			paths = append(paths, filepath.Join(dir, rel))
		}
	}
	if len(paths) == 0 {
		return nil, nothing
	}
	return paths, nil
}

// clipImageIn: POST /api/screen/clip/image?session= (PNG) — onto the clipboard, then Ctrl+V.
func (s *Server) clipImageIn(w http.ResponseWriter, r *http.Request) {
	tok, aerr := s.clipSession(r)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	longTransfer(w)
	data, err := io.ReadAll(r.Body)
	if err != nil || sniffImage(data) != "png" {
		writeErr(w, http.StatusBadRequest, "send a PNG image")
		return
	}
	if err := setClipImage(data); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't put the image on the clipboard: "+err.Error())
		return
	}
	s.pasteHere(r, tok, r.URL.Query().Get("paste") != "0")
	ok(w)
}

// pasteHere remembers the clipboard as ours (a pull must not bring it straight back) and presses Ctrl+V.
func (s *Server) pasteHere(r *http.Request, tok string, paste bool) {
	st := s.clipState()
	st.mu.Lock()
	st.own = clipSeq()
	st.mu.Unlock()
	if !paste {
		return
	}
	if aerr := s.applyInput(peerOf(r), tok, []rawEvent{{T: "key", K: pasteCombo(goos)}}); aerr != nil {
		logf("screen clipboard: paste: %s", aerr.msg)
	}
}

func pasteCombo(goos string) string {
	if goos == "darwin" {
		return "cmd+v"
	}
	return "ctrl+v"
}

// ---- the viewing PC --------------------------------------------------------------------------------------

// clipResult is what push and pull answer the dashboard.
type clipResult struct {
	Kind  string   `json:"kind"` // files | image | text | none | own | same | big
	N     int      `json:"n,omitempty"`
	Names []string `json:"names,omitempty"`
	Total int64    `json:"total,omitempty"`
}

// clipPeer resolves {id} to another PC running Orbit.
func (s *Server) clipPeer(w http.ResponseWriter, r *http.Request) (model.Device, bool) {
	dev, found := s.reg.Device(r.PathValue("id"))
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
	case dev.Source == "self":
		writeJSON(w, http.StatusOK, clipResult{Kind: "none"}) // one clipboard already
	case !dev.Agent:
		writeErr(w, http.StatusBadRequest, "only PCs share their screen")
	case dev.Host == "":
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
	default:
		return dev, true
	}
	return dev, false
}

// clipCall makes one request to dev's /api/screen/clip<sub> for the session; the caller closes the body.
func (s *Server) clipCall(ctx context.Context, dev model.Device, method, sub string, q url.Values, body io.Reader, size int64) (*http.Response, *apiError) {
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))),
		Path: "/api/screen/clip" + sub, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, err.Error()}
	}
	if size >= 0 && body != nil {
		req.ContentLength = size
	}
	if sub == "/put" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, "Couldn't reach " + dev.Name}
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, &apiError{http.StatusBadGateway, "this PC isn't paired with " + dev.Name + " — pair them first"}
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		if sub == "" {
			return nil, &apiError{http.StatusNotImplemented, "Update Orbithread on " + dev.Name + " to copy files"}
		}
	}
	var e struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
	code := resp.StatusCode
	if code < 400 || code > 599 {
		code = http.StatusBadGateway
	}
	return nil, &apiError{code, cmp.Or(cleanLabel(e.Error, 200), dev.Name+" refused")}
}

// clipPush: POST /api/devices/{id}/screen/clip/push?session=[&paste=0][&auto=1] — this PC's copied files or image
// onto the shared PC's clipboard, pasted there unless paste=0. "none": the clipboard holds neither (the dashboard
// pastes text itself); "own": it holds what we pulled from there; "same": already pushed — both are on that PC's
// clipboard (a paste just presses Ctrl+V there); "big": over the limit (auto=1: 256 MB, else 2 GB).
func (s *Server) clipPush(w http.ResponseWriter, r *http.Request) {
	dev, okDev := s.clipPeer(w, r)
	if !okDev {
		return
	}
	longTransfer(w)
	q := url.Values{"session": {r.URL.Query().Get("session")}}
	paste, limit := r.URL.Query().Get("paste") != "0", clipLimit(r)
	st := s.clipState()
	seq := clipSeq()
	st.mu.Lock()
	own, same := st.own != 0 && st.own == seq, seq != 0 && st.pushed[dev.ID] == seq
	st.mu.Unlock()
	switch {
	case own:
		writeJSON(w, http.StatusOK, clipResult{Kind: "own"})
		return
	case same:
		writeJSON(w, http.StatusOK, clipResult{Kind: "same"})
		return
	}
	pushed := func() {
		st.mu.Lock()
		st.pushed[dev.ID] = seq
		st.mu.Unlock()
	}
	ctx := r.Context()
	if paths, _ := clipFiles(); len(paths) > 0 {
		files, total, err := walkClip(paths)
		switch {
		case err != nil:
			writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		case total > limit:
			writeJSON(w, http.StatusOK, clipResult{Kind: "big", Total: total, N: len(files)})
			return
		}
		for _, f := range files {
			if f.Size > maxClipFile {
				writeErr(w, http.StatusRequestEntityTooLarge, path.Base(f.Rel)+" is over 512 MB")
				return
			}
		}
		batch := config.RandomHex(8)
		for _, f := range files {
			fh, err := os.Open(f.abs)
			if err != nil {
				writeErr(w, http.StatusConflict, "couldn't read "+path.Base(f.Rel))
				return
			}
			fq := url.Values{"session": q["session"], "batch": {batch}, "rel": {f.Rel}}
			resp, aerr := s.clipCall(ctx, dev, http.MethodPost, "/file", fq, io.LimitReader(fh, f.Size), f.Size)
			fh.Close()
			if aerr != nil {
				writeErr(w, aerr.code, aerr.msg)
				return
			}
			resp.Body.Close()
		}
		roots := clipRoots(files)
		body, _ := json.Marshal(map[string]any{"batch": batch, "roots": roots, "paste": paste})
		resp, aerr := s.clipCall(ctx, dev, http.MethodPost, "/put", q, bytes.NewReader(body), int64(len(body)))
		if aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		resp.Body.Close()
		pushed()
		logf("screen clipboard: %d file(s) onto %s's clipboard", len(files), dev.Name)
		writeJSON(w, http.StatusOK, clipResult{Kind: "files", N: len(files), Names: roots, Total: total})
		return
	}
	if img, _ := clipImage(); len(img) > 0 {
		if int64(len(img)) > min(limit, maxClipFile) {
			writeJSON(w, http.StatusOK, clipResult{Kind: "big", Total: int64(len(img)), N: 1})
			return
		}
		iq := url.Values{"session": q["session"]}
		if !paste {
			iq.Set("paste", "0")
		}
		resp, aerr := s.clipCall(ctx, dev, http.MethodPost, "/image", iq, bytes.NewReader(img), int64(len(img)))
		if aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		resp.Body.Close()
		pushed()
		writeJSON(w, http.StatusOK, clipResult{Kind: "image", N: 1})
		return
	}
	writeJSON(w, http.StatusOK, clipResult{Kind: "none"})
}

// clipLimit: how much one push or pull may move (?auto=1: entering or leaving the viewer).
func clipLimit(r *http.Request) int64 {
	if r.URL.Query().Get("auto") == "1" {
		return clipAutoMax
	}
	return clipMaxTotal
}

// clipRoots: the top-level names of the copied files and folders, in order.
func clipRoots(files []clipEntry) []string {
	var roots []string
	for _, f := range files {
		root, _, _ := strings.Cut(f.Rel, "/")
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

// clipPull: POST /api/devices/{id}/screen/clip/pull?session=[&auto=1][&mark=1] — the shared PC's copied files, image or text onto this
// PC's clipboard (files via a staging folder). "same": nothing new was copied there since the last pull; mark=1
// only notes what is there now.
func (s *Server) clipPull(w http.ResponseWriter, r *http.Request) {
	dev, okDev := s.clipPeer(w, r)
	if !okDev {
		return
	}
	longTransfer(w)
	ctx := r.Context()
	q := url.Values{"session": {r.URL.Query().Get("session")}}
	resp, aerr := s.clipCall(ctx, dev, http.MethodGet, "", q, nil, -1)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	var info clipInfoBody
	err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&info)
	resp.Body.Close()
	if err != nil {
		writeErr(w, http.StatusBadGateway, dev.Name+" sent a bad clipboard list")
		return
	}
	st := s.clipState()
	st.mu.Lock()
	same := info.Seq != 0 && st.pulled[dev.ID] == info.Seq
	if r.URL.Query().Get("mark") == "1" { // the viewer opened: what was copied there before isn't news
		st.pulled[dev.ID], same = info.Seq, true
	}
	st.mu.Unlock()
	switch {
	case same:
		writeJSON(w, http.StatusOK, clipResult{Kind: "same"})
		return
	case info.Kind == "none", info.Kind == "own":
		writeJSON(w, http.StatusOK, clipResult{Kind: info.Kind})
		return
	}
	done := func(res clipResult) {
		st.mu.Lock()
		st.pulled[dev.ID], st.own = info.Seq, clipSeq()
		st.mu.Unlock()
		writeJSON(w, http.StatusOK, res)
	}
	seq := strconv.FormatUint(uint64(info.Seq), 10)
	switch info.Kind {
	case "text":
		s.setClipboard(info.Text, "")
		done(clipResult{Kind: "text"})
	case "image":
		resp, aerr := s.clipCall(ctx, dev, http.MethodGet, "/image", url.Values{"session": q["session"], "seq": {seq}}, nil, -1)
		if aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		if info.Total > clipLimit(r) {
			resp.Body.Close()
			writeJSON(w, http.StatusOK, clipResult{Kind: "big", Total: info.Total, N: 1})
			return
		}
		img, err := io.ReadAll(io.LimitReader(resp.Body, maxClipFile+1))
		resp.Body.Close()
		if err != nil || sniffImage(img) != "png" {
			writeErr(w, http.StatusBadGateway, dev.Name+" didn't send the image")
			return
		}
		if err := setClipImage(img); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't put the image on the clipboard: "+err.Error())
			return
		}
		done(clipResult{Kind: "image", N: 1})
	case "files":
		if info.Total > clipLimit(r) {
			writeJSON(w, http.StatusOK, clipResult{Kind: "big", Total: info.Total, N: len(info.Files)})
			return
		}
		dir := filepath.Join(clipDir(), config.RandomHex(8))
		pruneClipDir(s.now())
		for i, f := range info.Files {
			rel, okRel := clipRel(f.Rel)
			if !okRel || f.Size < 0 || f.Size > maxClipFile {
				writeErr(w, http.StatusBadGateway, dev.Name+" sent a bad file name")
				return
			}
			dst := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				writeErr(w, http.StatusInternalServerError, "couldn't create the staging folder")
				return
			}
			resp, aerr := s.clipCall(ctx, dev, http.MethodGet, "/file", url.Values{"session": q["session"], "seq": {seq}, "i": {strconv.Itoa(i)}}, nil, -1)
			if aerr != nil {
				writeErr(w, aerr.code, aerr.msg)
				return
			}
			err := writeClipFile(dst, io.LimitReader(resp.Body, f.Size))
			resp.Body.Close()
			if err != nil {
				writeErr(w, http.StatusBadGateway, err.Error())
				return
			}
		}
		roots := clipRoots(info.Files)
		var paths []string
		for _, root := range roots {
			if rel, okRel := clipRel(root); okRel {
				paths = append(paths, filepath.Join(dir, rel))
			}
		}
		if err := setClipFiles(paths); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't put the files on the clipboard: "+err.Error())
			return
		}
		logf("screen clipboard: copied %d file(s) from %s", len(info.Files), dev.Name)
		done(clipResult{Kind: "files", N: len(info.Files), Names: roots, Total: info.Total})
	default:
		writeJSON(w, http.StatusOK, clipResult{Kind: "none"})
	}
}
