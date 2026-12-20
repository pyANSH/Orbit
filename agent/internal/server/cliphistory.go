// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Clipboard history (PROTOCOL 27.1): the last 50 text clips of every device — this PC's own copies (read by the
// clipboard listener, never private ones) and clips received from paired devices — newest first, deduplicated,
// each at most 64 KB, with the device it came from. Up to 10 pinned clips are kept beyond the 50. Stored
// encrypted for this user (DPAPI on Windows, the Keychain key on macOS: platform.ProtectSecret) in
// DataDir/clips.bin; elsewhere only in memory. Turning the history off forgets everything.
//
// Image clips (PROTOCOL 41): a thumbnail in the list, the PNG (≤ 8 MB) beside it in DataDir/clips/<id>.bin, sealed
// the same way (memory only where the list is). At most 10 images and 40 MB of them in all: pinning one past that
// is refused, and the oldest unpinned ones go first.

const (
	clipHistMax   = 50       // unpinned clips kept
	clipPinMax    = 10       // pinned clips (on top of the 50)
	clipItemMax   = 64 << 10 // bytes of one clip; bigger ones aren't kept
	clipListText  = 4 << 10  // bytes of a clip's text in GET /api/clips (copy and send go by id)
	clipSaveDelay = 2 * time.Second
	clipFile      = "clips.bin"
	clipFileMax   = 16 << 20
	clipBlobDir   = "clips"  // the PNGs of image clips, next to clipFile
	clipImageKeep = 10       // image clips kept, pinned ones included (pinning past it is refused)
	clipImageAll  = 40 << 20 // bytes of all image clips together (likewise)
	clipThumbMax  = 64 << 10 // bytes of a thumbnail's data: URL
	clipKindImage = "image"
)

// ClipItem is one clip of the history.
type ClipItem struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	From     string    `json:"from,omitempty"` // device id ("" when unknown)
	FromName string    `json:"fromName"`
	Time     time.Time `json:"time"`
	Pinned   bool      `json:"pinned,omitempty"`
	// An image clip (PROTOCOL 41): Text is "", the PNG is kept apart (clipHistory.blob).
	Kind  string `json:"kind,omitempty"`  // "" = text | "image"
	Thumb string `json:"thumb,omitempty"` // data:image/png;base64,… ≤ 160 px a side
	Key   string `json:"key,omitempty"`   // pixel key: equal images are one clip
	W     int    `json:"w,omitempty"`
	H     int    `json:"h,omitempty"`
	Bytes int    `json:"bytes,omitempty"` // of the PNG
}

func (it ClipItem) image() bool { return it.Kind == clipKindImage }

// same: x and it are the same clip (equal text, or equal pixels).
func (it ClipItem) same(x ClipItem) bool {
	if it.image() || x.image() {
		return it.image() && x.image() && it.Key == x.Key
	}
	return it.Text == x.Text
}

// clipVault encrypts the history file; nil = memory only.
type clipVault interface {
	Protect(plain []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)
}

type platformVault struct{}

func (platformVault) Protect(b []byte) ([]byte, error)   { return platform.ProtectSecret(b) }
func (platformVault) Unprotect(b []byte) ([]byte, error) { return platform.UnprotectSecret(b) }

// clipStorage says where the history of s is kept: a file and its vault, or ("", nil) = memory only. Windows, macOS
// and Linux protect secrets for the user; other builds' ProtectSecret is a no-op, so they keep nothing on disk.
// Tests replace it.
var clipStorage = func(s *Server) (string, clipVault) {
	if s.opt.Demo || (runtime.GOOS != "windows" && runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		return "", nil
	}
	return filepath.Join(platform.DataDir(), clipFile), platformVault{}
}

var (
	errPinsFull      = errors.New("at most 10 clips can be pinned")
	errImagePinsFull = errors.New("pinned images are limited to 10 and 40 MB together: unpin one first")
)

// clipList is the history itself (pure: no I/O; tested on its own).
type clipList struct {
	items []ClipItem // newest first, pinned ones among them
}

// add puts text first (an equal clip moves up and keeps its pin); false when it isn't kept (blank or too big).
func (l *clipList) add(it ClipItem) bool {
	switch {
	case it.image():
		if it.Key == "" || it.Bytes <= 0 || it.Bytes > clipImageMax || len(it.Thumb) > clipThumbMax ||
			!strings.HasPrefix(it.Thumb, "data:image/png;base64,") {
			return false
		}
		it.Text = ""
	case it.Kind != "":
		return false
	case strings.TrimSpace(it.Text) == "" || len(it.Text) > clipItemMax:
		return false
	}
	if i := slices.IndexFunc(l.items, it.same); i >= 0 {
		it.ID, it.Pinned = l.items[i].ID, l.items[i].Pinned
		l.items = slices.Delete(l.items, i, i+1)
	}
	if it.ID == "" {
		it.ID = config.RandomHex(8)
	}
	l.items = slices.Insert(l.items, 0, it)
	l.trim()
	return true
}

// trim keeps every pin (at most clipPinMax) and the newest clipHistMax others, of which only the newest images
// while all images together stay within clipImageKeep and clipImageAll.
func (l *clipList) trim() {
	n, pins := 0, 0
	l.items = slices.DeleteFunc(l.items, func(x ClipItem) bool {
		if x.Pinned {
			pins++
			return pins > clipPinMax
		}
		n++
		return n > clipHistMax
	})
	// Pinned images first (pin refuses more than the budget; a file holding more loses the oldest), then the newest
	// unpinned ones in the room left.
	imgs, size := 0, 0
	l.items = slices.DeleteFunc(l.items, func(x ClipItem) bool {
		if !x.Pinned || !x.image() {
			return false
		}
		if imgs+1 > clipImageKeep || size+x.Bytes > clipImageAll {
			return true
		}
		imgs, size = imgs+1, size+x.Bytes
		return false
	})
	l.items = slices.DeleteFunc(l.items, func(x ClipItem) bool {
		if x.Pinned || !x.image() {
			return false
		}
		if imgs+1 > clipImageKeep || size+x.Bytes > clipImageAll {
			return true
		}
		imgs, size = imgs+1, size+x.Bytes
		return false
	})
}

func (l *clipList) index(id string) int {
	return slices.IndexFunc(l.items, func(x ClipItem) bool { return x.ID == id })
}

func (l *clipList) get(id string) (ClipItem, bool) {
	if i := l.index(id); i >= 0 {
		return l.items[i], true
	}
	return ClipItem{}, false
}

// pin pins or unpins a clip; errPinsFull past clipPinMax, false for an unknown id.
func (l *clipList) pin(id string, on bool) (ClipItem, bool, error) {
	i := l.index(id)
	if i < 0 {
		return ClipItem{}, false, nil
	}
	if on && !l.items[i].Pinned && l.pins() >= clipPinMax {
		return l.items[i], true, errPinsFull
	}
	if on && !l.items[i].Pinned && l.items[i].image() {
		n, size := l.pinnedImages()
		if n+1 > clipImageKeep || size+l.items[i].Bytes > clipImageAll {
			return l.items[i], true, errImagePinsFull
		}
	}
	l.items[i].Pinned = on
	it := l.items[i]
	l.trim() // an unpinned clip counts against the 50 again
	return it, true, nil
}

// pinnedImages counts the pinned image clips and their bytes.
func (l *clipList) pinnedImages() (n, size int) {
	for _, x := range l.items {
		if x.Pinned && x.image() {
			n, size = n+1, size+x.Bytes
		}
	}
	return n, size
}

func (l *clipList) pins() int {
	n := 0
	for _, x := range l.items {
		if x.Pinned {
			n++
		}
	}
	return n
}

func (l *clipList) remove(id string) bool {
	n := len(l.items)
	l.items = slices.DeleteFunc(l.items, func(x ClipItem) bool { return x.ID == id })
	return len(l.items) != n
}

// clear drops every clip, or every unpinned one.
func (l *clipList) clear(pinsToo bool) {
	l.items = slices.DeleteFunc(l.items, func(x ClipItem) bool { return pinsToo || !x.Pinned })
}

// find returns the clips matching q (case-insensitive, in the text or the device name): pinned first, then
// the rest, each newest first.
func (l *clipList) find(q string) []ClipItem {
	q = strings.ToLower(strings.TrimSpace(q))
	var pinned, rest []ClipItem
	for _, x := range l.items {
		text := x.Text
		if x.image() {
			text = "image picture screenshot"
		}
		if q != "" && !strings.Contains(strings.ToLower(text), q) && !strings.Contains(strings.ToLower(x.FromName), q) {
			continue
		}
		if x.Pinned {
			pinned = append(pinned, x)
		} else {
			rest = append(rest, x)
		}
	}
	return append(pinned, rest...)
}

// ---- persistence ---------------------------------------------------------------------------------------

type clipFileBody struct {
	V     int        `json:"v"`
	Items []ClipItem `json:"items"`
}

// sealClips is the history file's content: the clips as JSON, protected by v.
func sealClips(items []ClipItem, v clipVault) ([]byte, error) {
	plain, err := json.Marshal(clipFileBody{V: 1, Items: items})
	if err != nil {
		return nil, err
	}
	return v.Protect(plain)
}

// openClips reads what sealClips wrote; clips that break the rules are dropped.
func openClips(data []byte, v clipVault) ([]ClipItem, error) {
	plain, err := v.Unprotect(data)
	if err != nil {
		return nil, err
	}
	var body clipFileBody
	if err := json.Unmarshal(plain, &body); err != nil {
		return nil, err
	}
	var l clipList
	for i := len(body.Items) - 1; i >= 0; i-- { // oldest first, so add keeps the order
		it := body.Items[i]
		if !validID(it.ID) || len(it.ID) > 64 {
			it.ID = ""
		}
		if it.image() && !blobID(it.ID) { // its PNG is a file named by the id
			continue
		}
		it.FromName = capText(it.FromName, maxFeedApp)
		l.add(it) // keeps it.Pinned
	}
	return l.items, nil
}

// clipHistory is a server's history and its file.
type clipHistory struct {
	mu     sync.Mutex
	list   clipList
	loaded bool
	path   string // "" = memory only
	vault  clipVault
	save   func() bool       // pending save
	mem    map[string][]byte // image clips' PNGs while memory only
}

// blobID: an id that names an image clip's file (config.RandomHex(8)).
func blobID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (h *clipHistory) blobDir() string { return filepath.Join(filepath.Dir(h.path), clipBlobDir) }

// putBlobLocked keeps an image clip's PNG (sealed in its file, or in memory). Caller holds h.mu.
func (h *clipHistory) putBlobLocked(id string, png []byte) error {
	if !blobID(id) {
		return errors.New("bad clip id")
	}
	if h.path == "" {
		if h.mem == nil {
			h.mem = map[string][]byte{}
		}
		h.mem[id] = png
		return nil
	}
	p := filepath.Join(h.blobDir(), id+".bin")
	if _, err := os.Stat(p); err == nil {
		return nil // the same image again: its PNG is there
	}
	data, err := h.vault.Protect(png)
	if err == nil {
		err = os.MkdirAll(h.blobDir(), 0o700)
	}
	if err == nil {
		tmp := p + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			if err = os.Rename(tmp, p); err != nil {
				os.Remove(tmp)
			}
		}
	}
	return err
}

// blob reads an image clip's PNG.
func (h *clipHistory) blob(id string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !blobID(id) {
		return nil, os.ErrNotExist
	}
	if h.path == "" {
		if b, ok := h.mem[id]; ok {
			return b, nil
		}
		return nil, os.ErrNotExist
	}
	p := filepath.Join(h.blobDir(), id+".bin")
	if st, err := os.Stat(p); err != nil || st.Size() > 2*clipImageMax+(1<<20) {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return h.vault.Unprotect(data)
}

// pruneBlobsLocked forgets the PNGs of image clips no longer in the list. Caller holds h.mu.
func (h *clipHistory) pruneBlobsLocked() {
	keep := map[string]bool{}
	for _, x := range h.list.items {
		if x.image() {
			keep[x.ID] = true
		}
	}
	if h.path == "" {
		for id := range h.mem {
			if !keep[id] {
				delete(h.mem, id)
			}
		}
		return
	}
	entries, err := os.ReadDir(h.blobDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		id, isBlob := strings.CutSuffix(e.Name(), ".bin")
		if !isBlob || !keep[id] {
			os.Remove(filepath.Join(h.blobDir(), e.Name()))
		}
	}
}

var clipHistories sync.Map // *Server → *clipHistory

// clips is this server's history, read from its file the first time.
func (s *Server) clips() *clipHistory {
	if v, ok := clipHistories.Load(s); ok {
		return v.(*clipHistory)
	}
	path, vault := clipStorage(s)
	h := &clipHistory{path: path, vault: vault}
	if path == "" || vault == nil {
		h.path, h.vault = "", nil
	}
	v, _ := clipHistories.LoadOrStore(s, h)
	return v.(*clipHistory)
}

// loadLocked reads the file once. Caller holds h.mu.
func (h *clipHistory) loadLocked() {
	if h.loaded {
		return
	}
	h.loaded = true
	if h.path == "" {
		return
	}
	st, err := os.Stat(h.path)
	if err != nil || st.Size() > clipFileMax {
		return
	}
	data, err := os.ReadFile(h.path)
	if err != nil {
		return
	}
	items, err := openClips(data, h.vault)
	if err != nil {
		logf("clipboard history: %s can't be read (%v); starting a new one", clipFile, err)
		return
	}
	h.list.items = items
}

// clipsChangedLocked schedules a save. Caller holds h.mu.
func (s *Server) clipsChangedLocked(h *clipHistory) {
	if h.path == "" {
		h.pruneBlobsLocked()
		return
	}
	if h.save != nil {
		h.save()
	}
	h.save = s.opt.After(clipSaveDelay, func() { s.saveClips(h) })
}

// saveClips writes the history file (atomically; deleted when the history is empty).
func (s *Server) saveClips(h *clipHistory) {
	h.mu.Lock()
	h.save = nil
	items := slices.Clone(h.list.items)
	path, vault := h.path, h.vault
	h.pruneBlobsLocked()
	h.mu.Unlock()
	if path == "" {
		return
	}
	if len(items) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			logf("clipboard history: %v", err)
		}
		return
	}
	data, err := sealClips(items, vault)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		tmp := path + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			if err = os.Rename(tmp, path); err != nil {
				os.Remove(tmp)
			}
		}
	}
	if err != nil {
		logf("clipboard history: can't save: %v", err) // never the clips
	}
}

// clipHistoryOn: the setting (default on); never in demo mode.
func (s *Server) clipHistoryOn() bool { return !s.opt.Demo && !s.cfg.Get().ClipHistoryOff }

// recordClip adds a clip to the history: from this PC's clipboard listener (fromID = this PC) or received from a
// paired device. Callers have already left out private clips.
func (s *Server) recordClip(text, fromID, fromName string) {
	if !s.clipHistoryOn() || len(text) > clipItemMax {
		return
	}
	h := s.clips()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	if h.list.add(ClipItem{Text: text, From: fromID, FromName: capText(fromName, maxFeedApp), Time: s.now()}) {
		s.clipsChangedLocked(h)
	}
}

// recordClipImage adds an image clip (png: at most clipImageMax bytes, img: its pixels) to the history.
func (s *Server) recordClipImage(png []byte, img image.Image, fromID, fromName string) {
	if !s.clipHistoryOn() || s.cfg.Get().ClipImagesOff || len(png) > clipImageMax {
		return
	}
	thumb := clipThumb(img)
	b := img.Bounds()
	it := ClipItem{Kind: clipKindImage, Key: pixelKey(img), Thumb: thumb, W: b.Dx(), H: b.Dy(), Bytes: len(png),
		From: fromID, FromName: capText(fromName, maxFeedApp), Time: s.now()}
	h := s.clips()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	if !h.list.add(it) || len(h.list.items) == 0 || !h.list.items[0].same(it) { // not kept: pinned images fill the room
		return
	}
	if err := h.putBlobLocked(h.list.items[0].ID, png); err != nil {
		logf("clipboard history: can't keep an image: %v", err)
		h.list.remove(h.list.items[0].ID)
	}
	s.clipsChangedLocked(h)
}

// forgetClips empties the history and deletes its file (history turned off).
func (s *Server) forgetClips() {
	h := s.clips()
	h.mu.Lock()
	h.loaded = true
	h.list.items = nil
	h.mem = nil
	if h.save != nil {
		h.save()
		h.save = nil
	}
	path := h.path
	h.mu.Unlock()
	if path != "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			logf("clipboard history: %v", err)
		}
		if err := os.RemoveAll(h.blobDir()); err != nil {
			logf("clipboard history: %v", err)
		}
	}
}

// ---- endpoints (local dashboard only) ------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/clips", s.localOnly(s.getClips))
		s.mux.Handle("DELETE /api/clips", s.localOnly(s.clearClips))
		s.mux.Handle("PUT /api/clips/settings", s.localOnly(s.putClipSettings))
		s.mux.Handle("POST /api/clips/{id}/copy", s.localOnly(s.copyClip))
		s.mux.Handle("POST /api/clips/{id}/pin", s.localOnly(s.pinClip))
		s.mux.Handle("POST /api/clips/{id}/send", s.localOnly(s.sendClip))
		s.mux.Handle("DELETE /api/clips/{id}", s.localOnly(s.deleteClip))
	})
}

// clipView is a clip as GET /api/clips lists it: the text capped at clipListText bytes.
type clipView struct {
	ClipItem
	Size      int  `json:"size"`
	Truncated bool `json:"truncated,omitempty"`
	Self      bool `json:"self,omitempty"` // copied on this PC
}

func (s *Server) viewClip(it ClipItem) clipView {
	v := clipView{ClipItem: it, Size: len(it.Text), Self: it.From != "" && it.From == s.cfg.ID()}
	if it.image() {
		v.Size = it.Bytes
	}
	if len(it.Text) > clipListText {
		v.Text, v.Truncated = capText(it.Text, clipListText), true
	}
	return v
}

// getClips: GET /api/clips?q= → {"on","otpIsland","stored","max","pinMax","items":[…]}.
func (s *Server) getClips(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	h := s.clips()
	h.mu.Lock()
	h.loadLocked()
	found := h.list.find(capText(r.URL.Query().Get("q"), 256))
	stored := h.path != ""
	h.mu.Unlock()
	items := make([]clipView, len(found))
	for i, it := range found {
		items[i] = s.viewClip(it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"on": !cfg.ClipHistoryOff, "otpIsland": !cfg.OtpIslandOff, "stored": stored,
		"max": clipHistMax, "pinMax": clipPinMax, "images": !cfg.ClipImagesOff, "imageMax": clipImageKeep, "items": items})
}

// withClip is the clip named by the path (404 written when it's gone).
func (s *Server) withClip(w http.ResponseWriter, r *http.Request) (ClipItem, bool) {
	h := s.clips()
	h.mu.Lock()
	h.loadLocked()
	it, found := h.list.get(r.PathValue("id"))
	h.mu.Unlock()
	if !found {
		writeErr(w, http.StatusNotFound, "that clip is gone")
	}
	return it, found
}

// copyClip puts a clip on this PC's clipboard without syncing it again (its hash is remembered first, so the
// clipboard listener takes it for our own write).
func (s *Server) copyClip(w http.ResponseWriter, r *http.Request) {
	it, found := s.withClip(w, r)
	if !found {
		return
	}
	switch {
	case s.opt.Demo:
	case it.image():
		png, img, aerr := s.clipImageOf(it)
		if aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		s.clip.remember(pixelKey(img))
		if err := s.imageClip().SetClipboardImage(png); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't set the clipboard")
			return
		}
	default:
		s.clip.remember(clipHash(it.Text))
		if err := s.opt.Desktop.SetClipboard(it.Text); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't set the clipboard")
			return
		}
	}
	ok(w)
}

// pinClip: POST /api/clips/{id}/pin {"pinned":bool} (no body = pin).
func (s *Server) pinClip(w http.ResponseWriter, r *http.Request) {
	in := struct {
		Pinned *bool `json:"pinned"`
	}{}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	on := in.Pinned == nil || *in.Pinned
	h := s.clips()
	h.mu.Lock()
	h.loadLocked()
	it, found, err := h.list.pin(r.PathValue("id"), on)
	if found && err == nil {
		s.clipsChangedLocked(h)
	}
	h.mu.Unlock()
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "that clip is gone")
	case err != nil:
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": s.viewClip(it)})
	}
}

// sendClip: POST /api/clips/{id}/send {"to"} — the clip to a device (or "*") as a clipboard Msg, like
// POST /api/clipboard does with the clipboard.
func (s *Server) sendClip(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	if !decode(w, r, &in) {
		return
	}
	to := strings.TrimSpace(in.To)
	if to != model.MsgToAll {
		if _, found := s.reg.Device(to); !found || to == s.cfg.ID() {
			writeErr(w, http.StatusNotFound, "unknown device")
			return
		}
	}
	it, found := s.withClip(w, r)
	if !found {
		return
	}
	if it.image() {
		png, img, aerr := s.clipImageOf(it)
		if aerr == nil && s.sendClipImage(originOf(r), []string{to}, png, img, false) != nil {
			aerr = &apiError{http.StatusInsufficientStorage, "couldn't keep the image for sending"}
		}
		if aerr != nil {
			writeErr(w, aerr.code, aerr.msg)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Image sent"})
		return
	}
	s.send(s.newMsgFor(r, model.MsgClipboard, to, model.ClipboardBody{Text: it.Text, Sensitive: s.sensitiveClip(it.Text)}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Clip sent"})
}

func (s *Server) deleteClip(w http.ResponseWriter, r *http.Request) {
	h := s.clips()
	h.mu.Lock()
	h.loadLocked()
	gone := h.list.remove(r.PathValue("id"))
	if gone {
		s.clipsChangedLocked(h)
	}
	h.mu.Unlock()
	if !gone {
		writeErr(w, http.StatusNotFound, "that clip is gone")
		return
	}
	ok(w)
}

// clearClips: DELETE /api/clips — every clip but the pinned ones; ?pinned=1 those too.
func (s *Server) clearClips(w http.ResponseWriter, r *http.Request) {
	h := s.clips()
	h.mu.Lock()
	h.loadLocked()
	h.list.clear(r.URL.Query().Get("pinned") == "1")
	s.clipsChangedLocked(h)
	h.mu.Unlock()
	ok(w)
}

// putClipSettings: PUT /api/clips/settings {"history":bool,"otpIsland":bool} (absent = unchanged). History off
// forgets every clip at once and stops the clipboard listener unless clipboard sync needs it.
func (s *Server) putClipSettings(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		History   *bool `json:"history"`
		OtpIsland *bool `json:"otpIsland"`
		Images    *bool `json:"images"` // PROTOCOL 41
	}
	if !decode(w, r, &in) {
		return
	}
	cfg, err := st.Update(func(c *config.Config) error {
		if in.History != nil {
			c.ClipHistoryOff = !*in.History
		}
		if in.OtpIsland != nil {
			c.OtpIslandOff = !*in.OtpIsland
		}
		if in.Images != nil {
			c.ClipImagesOff = !*in.Images
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if in.History != nil {
		if !*in.History {
			s.forgetClips()
		}
		s.syncClipWatch()
	}
	if in.Images != nil && !*in.Images {
		s.forgetClipImages()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "on": !cfg.ClipHistoryOff, "otpIsland": !cfg.OtpIslandOff, "images": !cfg.ClipImagesOff})
}

// clipImageOf reads an image clip's PNG back (404 when it is gone).
func (s *Server) clipImageOf(it ClipItem) ([]byte, image.Image, *apiError) {
	if s.imageClip() == nil {
		return nil, nil, &apiError{http.StatusNotImplemented, "images aren't supported here"}
	}
	png, err := s.clips().blob(it.ID)
	if err != nil {
		return nil, nil, &apiError{http.StatusNotFound, "that image is gone"}
	}
	img, err := decodeClipImage(png)
	if err != nil {
		return nil, nil, &apiError{http.StatusNotFound, "that image is gone"}
	}
	return png, img, nil
}

// forgetClipImages drops every image clip (pinned ones too): images turned off.
func (s *Server) forgetClipImages() {
	h := s.clips()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	h.list.items = slices.DeleteFunc(h.list.items, ClipItem.image)
	s.clipsChangedLocked(h)
}
