// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// File transfer (PROTOCOL 10, 19.6, 43): uploads are streamed to FilesDir as "<fileId>-<name>" (so they survive a
// restart without an index), with their SHA-256 beside them (".<fileId>.sha256"), and deleted after 24 h; a file
// this PC sends from its own disk is announced by reference ("<fileId>.ref", files_resume.go) instead of a copy.
// Nothing is ever held in memory as a whole. Files saved into Downloads\Orbit get a sanitised name (dangerous
// extensions defused) and the Mark of the Web. Every device may send 16 GB per 2 h, all devices together 32 GB,
// and at least 2 GB must stay free on the disk.

const (
	maxFile     = 8 << 30
	fileTTL     = 24 * time.Hour // uploads stay this long, so a receiver can resume (PROTOCOL 43)
	fileIOLimit = 8 * time.Hour  // read/write deadline of one request (a stalled one ends sooner: rateReader)
	nameHeader  = "X-Orbit-Name"
	shaHeader   = "X-Orbit-SHA256" // GET /api/files/{id}: the file's SHA-256 when known (PROTOCOL 43)
	toHeader    = "X-Orbit-To"     // POST /api/files: the device the upload is for ("*" = all; PROTOCOL 43.2)

	quotaDevice = 16 << 30 // bytes per device per quotaWindow
	quotaTotal  = 32 << 30 // bytes of all devices per quotaWindow
	quotaWindow = 2 * time.Hour
	minFree     = 2 << 30 // bytes that must stay free on the target volume

	maxDeviceUploads = 4 // uploads of one device at once (the user at this PC: no limit)
)

// Injectable for tests.
var (
	freeSpace      = platform.FreeSpace
	markDownloaded = platform.MarkDownloaded
)

func (s *Server) filesDir() string {
	if s.opt.FilesDir != "" {
		return s.opt.FilesDir
	}
	return filepath.Join(platform.DataDir(), "files")
}

// downloadsDir is where received files are saved: the folder the user chose, unless it can't be used now (a drive
// that is gone), else the default.
func (s *Server) downloadsDir() string {
	if dir := s.filesFolder(); dir != "" && os.MkdirAll(dir, 0o700) == nil {
		return dir
	}
	return s.defaultDownloadsDir()
}

func (s *Server) defaultDownloadsDir() string {
	if s.opt.DownloadsDir != "" {
		return s.opt.DownloadsDir
	}
	return platform.DownloadsDir()
}

func validFileID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// longTransfer lifts the server's 30 s read/write timeouts for this request.
func longTransfer(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(fileIOLimit))
	rc.SetWriteDeadline(time.Now().Add(fileIOLimit))
}

// ---- quotas --------------------------------------------------------------------------------------------

type quotaEntry struct {
	dev string
	at  time.Time
	n   int64
}

// fileQuota remembers the bytes each device stored here during the last quotaWindow. A transfer reserves
// what it may write before it starts and settles to what it really wrote, so parallel uploads can't overshoot.
type fileQuota struct {
	mu      sync.Mutex
	entries []*quotaEntry
	active  map[string]int // device → uploads in progress
}

// begin takes one of dev's maxDeviceUploads upload slots (perDevice false: no limit); done gives it back.
func (q *fileQuota) begin(dev string, perDevice bool) (done func(), ok bool) {
	if !perDevice {
		return func() {}, true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active[dev] >= maxDeviceUploads {
		return nil, false
	}
	if q.active == nil {
		q.active = map[string]int{}
	}
	q.active[dev]++
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.active[dev]--; q.active[dev] <= 0 {
			delete(q.active, dev)
		}
	}, true
}

func (q *fileQuota) prune(now time.Time) {
	keep := q.entries[:0]
	for _, e := range q.entries {
		if now.Sub(e.at) < quotaWindow {
			keep = append(keep, e)
		}
	}
	clear(q.entries[len(keep):])
	q.entries = keep
}

// left returns what dev (perDevice: subject to the per-device limit) and everyone together may still store.
func (q *fileQuota) left(dev string, perDevice bool, now time.Time) (devLeft, totalLeft int64) {
	q.prune(now)
	var mine, all int64
	for _, e := range q.entries {
		all += e.n
		if e.dev == dev {
			mine += e.n
		}
	}
	devLeft = int64(1) << 62
	if perDevice {
		devLeft = quotaDevice - mine
	}
	return devLeft, quotaTotal - all
}

// reservation is a granted transfer: write at most limit bytes, then settle.
type reservation struct {
	limit int64
	q     *fileQuota
	e     *quotaEntry
}

// settle records the bytes actually stored (0 when the transfer failed).
func (r *reservation) settle(n int64) {
	r.q.mu.Lock()
	r.e.n = max(n, 0)
	r.q.mu.Unlock()
}

// reserve grants a transfer of size bytes (-1 = unknown: as much as allowed) from dev into dir.
func (q *fileQuota) reserve(dev string, perDevice bool, dir string, size int64, now time.Time) (*reservation, *apiError) {
	q.mu.Lock()
	defer q.mu.Unlock()
	devLeft, totalLeft := q.left(dev, perDevice, now)
	limit := int64(maxFile)
	if free, err := freeSpace(dir); err == nil {
		limit = min(limit, int64(min(free, 1<<62))-minFree)
	}
	need := max(size, 1)
	switch {
	case limit < need:
		return nil, &apiError{http.StatusInsufficientStorage, "not enough free disk space on this PC"}
	case devLeft < need:
		return nil, &apiError{http.StatusTooManyRequests, "this device has sent 16 GB of files in the last 2 hours — try again later"}
	case totalLeft < need:
		return nil, &apiError{http.StatusInsufficientStorage, "this PC received 32 GB of files in the last 2 hours — try again later"}
	}
	limit = min(limit, devLeft, totalLeft)
	if size >= 0 {
		limit = size
	}
	e := &quotaEntry{dev: dev, at: now, n: limit}
	q.entries = append(q.entries, e)
	return &reservation{limit: limit, q: q, e: e}, nil
}

// extras is feature state of a Server kept outside its struct (screen sessions, file quotas).
type extras struct {
	quota  fileQuota
	screen screenState
	mic    micState
	webcam webcamState // another device's camera as this PC's webcam (webcam.go)
	camera cameraState // this PC's camera as another PC's webcam (webcam_send.go)
	remote remoteInput
	mirror mirrorState // phone mirrors over adb (mirror.go)
	adb    adbUse      // Orbit's own adb server, stopped when unused (adb_idle.go)
	cards  islandCards // island cards (island_cards.go)
	share  shareState  // shared mouse and keyboard (sharemouse.go)
	ctrl   ctrlHub     // phones controlled through the Orbit app (control.go)
}

var extrasOf sync.Map // *Server → *extras

func (s *Server) ext() *extras {
	v, _ := extrasOf.LoadOrStore(s, &extras{})
	return v.(*extras)
}

func (s *Server) quota() *fileQuota { return &s.ext().quota }

// quotaKey is the device a transfer counts against; the user at this PC has no per-device limit.
func quotaKey(p *auth.Peer) (string, bool) {
	if p == nil {
		return "", true
	}
	return p.DeviceID, !p.Local
}

// errOverQuota: a transfer of unknown length went past its reservation.
var errOverQuota = errors.New("over quota")

// limitedCopy copies at most limit bytes; more is errOverQuota.
func limitedCopy(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err == nil && n > limit {
		err = errOverQuota
	}
	return n, err
}

// ---- upload / download ---------------------------------------------------------------------------------

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxFile {
		writeErr(w, http.StatusRequestEntityTooLarge, "files are limited to 8 GB")
		return
	}
	dir := s.filesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.cleanFiles()
	dev, perDevice := quotaKey(peerOf(r))
	done, free := s.quota().begin(dev, perDevice)
	if !free {
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("this device is already sending %d files — try again when one is done", maxDeviceUploads))
		return
	}
	defer done()
	res, aerr := s.quota().reserve(dev, perDevice, dir, r.ContentLength, s.opt.Now())
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	longTransfer(w)
	name, err := url.QueryUnescape(r.Header.Get(nameHeader))
	if err != nil {
		name = r.Header.Get(nameHeader)
	}
	name = cleanName(name)
	id := config.RandomHex(8)
	tmp := filepath.Join(dir, "."+id+".part")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		res.settle(0)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// A stalled or trickling upload can't hold its slot for fileIOLimit: like a screenshot, after shotGrace it must
	// have averaged shotMinRate, and no read may wait longer than shotIdle.
	h := sha256.New()
	n, err := limitedCopy(io.MultiWriter(f, h), &rateReader{r: r.Body, rc: http.NewResponseController(w), start: time.Now()}, res.limit)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err == nil {
		s.writeSHA(id, sum)
		err = os.Rename(tmp, filepath.Join(dir, id+"-"+name))
	}
	if err != nil {
		res.settle(0)
		os.Remove(tmp)
		_, tooBig := errors.AsType[*http.MaxBytesError](err)
		switch {
		case tooBig:
			writeErr(w, http.StatusRequestEntityTooLarge, "files are limited to 8 GB")
		case errors.Is(err, errOverQuota):
			writeErr(w, http.StatusInsufficientStorage, "the file is larger than this PC accepts right now (quota or free space)")
		case errors.Is(err, errTooSlow) || errors.Is(err, os.ErrDeadlineExceeded):
			writeErr(w, http.StatusRequestTimeout, "upload too slow")
		default:
			writeErr(w, http.StatusBadRequest, "upload failed")
		}
		return
	}
	res.settle(max(n, 1))       // an empty file counts as a byte
	s.noteUpload(id, peerID(r)) // a phone's image clip may name only its own upload (PROTOCOL 41)
	if perDevice {              // another device's upload: it, and the device it names, may fetch it (PROTOCOL 43.2)
		s.allowFetch(id, dev, uploadTargets(r.Header.Get(toHeader))...)
	}
	logf("file %s received (%d bytes)", id, n)
	writeJSON(w, http.StatusOK, model.FileInfo{FileID: id, Name: name, Size: n, SHA256: sum})
}

// findFile locates an upload by id.
func (s *Server) findFile(id string) (path, name string, ok bool) {
	if !validFileID(id) {
		return "", "", false
	}
	entries, err := os.ReadDir(s.filesDir())
	if err != nil {
		return "", "", false
	}
	for _, e := range entries {
		if n, found := strings.CutPrefix(e.Name(), id+"-"); found && e.Type().IsRegular() {
			return filepath.Join(s.filesDir(), e.Name()), n, true
		}
	}
	return "", "", false
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("fileId")
	// An image clip: its recipients only (PROTOCOL 41); any other file: the devices it was sent to (PROTOCOL 43.2).
	if !s.clipDownloadOK(id, peerID(r)) || !s.fetchAllowed(r, id) {
		sharedErr(w, os.ErrNotExist)
		return
	}
	sf, err := s.openShared(id)
	if err != nil {
		sharedErr(w, err)
		return
	}
	defer sf.f.Close()
	longTransfer(w)
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+rfc5987(sf.name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if sf.sha != "" {
		h.Set(shaHeader, sf.sha)
	}
	// Range requests are answered (206): a receiver resumes where its connection dropped (PROTOCOL 43).
	cw, done := s.serving(w, r, r.PathValue("fileId"), sf.name, sf.size)
	defer done()
	http.ServeContent(cw, r, "", sf.mod, sf.f)
}

// cleanFiles deletes uploads, references and broken partial ones older than fileTTL (not those the offline queue
// still needs), and resumable uploads nobody wrote to for as long.
func (s *Server) cleanFiles() {
	dir := s.filesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := s.opt.Now().Add(-fileTTL)
	pinned := s.queuePinned()
	for _, e := range entries {
		if pinned[fileIDOf(e.Name())] {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	s.cleanUploads()
}

// fileIDOf is the upload id in a FilesDir entry's name ("<id>-name", ".<id>.sha256", "<id>.ref"), else "".
func fileIDOf(name string) string {
	name = strings.TrimPrefix(name, ".")
	if len(name) > 16 && validFileID(name[:16]) && (name[16] == '-' || name[16] == '.') {
		return name[:16]
	}
	return ""
}

// janitor runs cleanFiles every 15 min until ctx ends.
func (s *Server) janitor(ctx context.Context) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.cleanFiles()
		}
	}
}

// receiveFile saves a shared file into Downloads\Orbit (a folder send's files into their folder there, incoming.go):
// copied from our own uploads when we are `via`, else streamed from that agent's GET /api/files/{id} (it must be
// paired here with the files permission), resuming where a dropped connection stopped (PROTOCOL 43). The saved
// file is marked as downloaded from the internet. Returns the saved path, or errPaused when the transfer goes on in
// the background (the user is told when it ends). sender is the device that shared it (its quota pays for a second
// copy of the same upload), relayedBy the PC that passed its message on ("" = it came straight from sender).
func (s *Server) receiveFile(b model.ShareBody, sender, relayedBy string) (string, error) {
	if !validFileID(b.FileID) {
		return "", errors.New("invalid file id")
	}
	if s.opt.Demo {
		return "", errors.New("demo mode")
	}
	if b.Via != "" && b.Via != s.cfg.ID() {
		return s.receiveRemote(b, sender, relayedBy)
	}
	dir := s.downloadsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var res *reservation
	now := s.opt.Now()
	// Copy rather than move: the same upload may be shared to several devices at once. Its bytes were
	// counted when they were uploaded: the first copy here only checks the free space again.
	sf, err := s.openShared(b.FileID)
	if errors.Is(err, errChanged) {
		return "", err
	} else if err != nil {
		return "", errors.New("the file is gone (files are kept for 24 h)")
	}
	defer sf.f.Close()
	name := cmp.Or(b.Name, sf.name)
	if !s.firstSave(b.FileID, now) { // a second copy counts against the sender, or N shares fill the disk
		var aerr *apiError
		if res, aerr = s.quota().reserve(sender, true, dir, sf.size, now); aerr != nil {
			return "", errors.New(aerr.msg)
		}
		defer func() {
			if res != nil {
				res.settle(0)
			}
		}()
	} else if free, err := freeSpace(dir); err == nil && int64(min(free, 1<<62))-minFree < sf.size {
		return "", errors.New("not enough free disk space")
	}
	limit := int64(maxFile)
	if res != nil {
		limit = res.limit
	}
	if err := s.admitBatch(sender, b); err != nil {
		return "", err
	}
	d, err := s.destFor(b, name, sender)
	if err != nil {
		return "", err
	}
	defer d.root.Close()
	dn, f, err := createUniqueIn(d.root, d.name)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(d.dir, dn)
	n, err := limitedCopy(f, sf.f, limit)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if errors.Is(err, errOverQuota) {
		err = errors.New("the file is larger than this PC accepts right now")
	}
	if err != nil {
		d.root.Remove(dn) // a partial copy; the upload itself stays
		return "", err
	}
	markSaved(dst) // a drive without the mark keeps the file (incoming.go)
	if res != nil {
		res.settle(max(n, 1))
		res = nil
	}
	return dst, nil
}

// savedUploads: the uploads (file ids) already copied into Downloads here, each counted once against its quota.
type savedUploads struct {
	mu sync.Mutex
	m  map[string]time.Time
}

var savedUploadsOf sync.Map // *Server → *savedUploads

// firstSave reports whether id hasn't been saved from our own uploads yet (and records it). Entries outlive the
// 2 h the upload itself is kept.
func (s *Server) firstSave(id string, now time.Time) bool {
	v, _ := savedUploadsOf.LoadOrStore(s, &savedUploads{m: map[string]time.Time{}})
	su := v.(*savedUploads)
	su.mu.Lock()
	defer su.mu.Unlock()
	for k, at := range su.m {
		if now.Sub(at) > 3*time.Hour {
			delete(su.m, k)
		}
	}
	if _, done := su.m[id]; done {
		return false
	}
	su.m[id] = now
	return true
}

// createUnique creates dir/name, or "name (1).ext", "name (2).ext", … if taken. O_EXCL never follows an
// existing link at the final component.
func createUnique(dir, name string) (string, *os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		p := filepath.Join(dir, n)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			return p, f, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("too many files with that name")
}

// ---- names ---------------------------------------------------------------------------------------------

// reservedNames are DOS device names; Windows reserves them before the first dot ("con.tar.gz") and with
// trailing spaces too.
var reservedNames = func() map[string]bool {
	m := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true, "CLOCK$": true}
	for _, d := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
		m["COM"+d], m["LPT"+d] = true, true
	}
	return m
}()

// dangerousExt are extensions that run code when opened (PROTOCOL 19.6, plus close relatives); saved files
// with them get ".download" appended. The second group runs code or leaks the Windows sign-in to a remote
// server on open (themes, RDP files); the last two lines are what macOS and Linux run on a double-click. One
// list for every OS: a file saved here may be opened from a synced or shared folder on another one.
var dangerousExt = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields(`exe msi bat cmd ps1 vbs js jse hta scr lnk url library-ms searchconnector-ms reg dll
		cpl msc jar appx msix com pif wsf wsh vbe msp psm1 appxbundle msixbundle appinstaller application appref-ms
		settingcontent-ms scf chm
		theme themepack rdp inf ps1xml psc1 psd1 xll diagcab gadget jnlp wsc ade adp mde website
		command terminal app workflow tool scpt
		desktop sh appimage deb rpm
		py pyw pyz pyzw wsb`) {
		m[e] = true
	}
	return m
}()

// cleanName makes a sender-supplied name safe as a Windows file name: no folders, no control, format or
// bidi characters, no reserved characters or device names, no trailing dots/spaces, at most 150 bytes.
// Empty → "file".
func cleanName(name string) string {
	name = path.Base(strings.ReplaceAll(strings.ToValidUTF8(name, ""), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f, unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Bidi_Control, r),
			r == ' ', r == ' ', r == utf8.RuneError, strings.ContainsRune(`<>:"/\|?*`, r):
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	for len(name) > 150 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		stem := strings.TrimSuffix(name, ext)
		_, size := utf8.DecodeLastRuneInString(stem)
		name = strings.TrimRight(stem[:len(stem)-size], " .") + ext
	}
	if first, _, _ := strings.Cut(name, "."); reservedNames[strings.ToUpper(strings.TrimRight(first, " "))] {
		name = "_" + name
	}
	if name == "" || !filepath.IsLocal(name) { // IsLocal: never a path, said in one place (and to code scanners)
		return "file"
	}
	return name
}

// plainName is name when it is one plain file or folder name, directly in whatever folder it's joined to: no folder
// part, not "." or "..", no drive ("" otherwise). Every name from a request goes through it (or cleanName) before
// it becomes a path.
func plainName(name string) string {
	if name == "" || name == "." || name == ".." || name != filepath.Base(name) || strings.ContainsAny(name, `/\:`) {
		return ""
	}
	if !filepath.IsLocal(name) {
		return ""
	}
	return name
}

// safeName is cleanName for a file saved into Downloads: an extension that runs code gets ".download"
// appended, so a double-click can't execute it.
func safeName(name string) string {
	name = cleanName(name)
	if dangerousExt[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))] {
		name += ".download"
	}
	return name
}

// rfc5987 percent-encodes everything but attr-char, for the Content-Disposition filename* parameter.
func rfc5987(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
