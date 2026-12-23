// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Receiving files from another agent with resume (PROTOCOL 43.2). The bytes go to "<FilesDir>/in/<job>.part" (a
// private folder) with the job beside them ("<job>.json"), so a dropped connection, a switch between Tailscale and
// the home network or a restart of Orbit carries on from the bytes already here (a Range request) for up to 24 h.
// When all bytes are here the SHA-256 is checked (from the share, the sender's X-Orbit-SHA256 header or GET
// /api/files/{id}/sha256; an older sender knows none and the check is skipped) and the file moves into
// Downloads\Orbit, or into its folder there for a folder send.

const (
	inDirName     = "in"
	inKeep        = 24 * time.Hour // a transfer that hasn't finished by then is given up
	inFirstTries  = 3              // tries before a transfer goes on in the background
	maxBatchFiles = 10000          // files of one folder send this PC takes
	maxRelLen     = 1024
	maxRelDepth   = 32
	inParallel    = 4 // files fetched at once (a folder send is many files)
)

// errPaused: the transfer didn't finish yet and goes on in the background.
var errPaused = errors.New("paused; it carries on when the sender is back")

// renameFile is os.Rename (tests make it fail, as across volumes).
var renameFile = os.Rename

// errCancelled: the user cancelled the transfer (Transfers card); nothing more is written for it.
var errCancelled = errors.New("cancelled")

// retryDelays between tries of an interrupted transfer (the last one repeats).
var retryDelays = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

// inJob is one file being received, persisted as "in/<ID>.json".
type inJob struct {
	ID        string          `json:"id"`
	Share     model.ShareBody `json:"share"`
	Sender    string          `json:"sender"`
	RelayedBy string          `json:"relayedBy,omitempty"`
	Payer     string          `json:"payer"` // the paired device whose permission and quota apply
	Started   time.Time       `json:"started"`
	Tries     int             `json:"tries"`
	BadHash   int             `json:"badHash,omitempty"`
	Next      time.Time       `json:"next"`
	SHA256    string          `json:"sha256,omitempty"` // expected
	Err       string          `json:"err,omitempty"`
}

// permanent: an error retrying won't fix.
type permanent struct{ error }

// inRun is a job in memory: progress for the dashboard, and how to stop it.
type inRun struct {
	job       *inJob
	done      int64
	running   bool
	cancelled bool // set by cancelIncoming: no retry, no pause, no save, no placing
	cancel    context.CancelFunc
}

type incoming struct {
	mu      sync.Mutex
	runs    map[string]*inRun
	batches map[string]*batchDir // sender + "/" + batch
	loaded  bool
	ctx     context.Context
	slots   chan struct{}
}

// batchDir is where a folder send's files go here.
type batchDir struct {
	Dir     string    `json:"dir"`
	Name    string    `json:"name"`
	Count   int       `json:"count"` // files the sender announced
	Got     int       `json:"got"`   // files saved
	Taken   int       `json:"taken"` // files admitted (being received or saved)
	Bytes   int64     `json:"bytes"` // their announced bytes
	Allowed bool      `json:"allowed"`
	At      time.Time `json:"at"`
}

var incomingOf sync.Map // *Server → *incoming

func (s *Server) in() *incoming {
	v, _ := incomingOf.LoadOrStore(s, &incoming{runs: map[string]*inRun{}, batches: map[string]*batchDir{}, ctx: context.Background(),
		slots: make(chan struct{}, inParallel)})
	return v.(*incoming)
}

func (s *Server) inDir() string { return filepath.Join(s.filesDir(), inDirName) }

func (s *Server) inPaths(id string) (meta, part string) {
	d := s.inDir()
	return filepath.Join(d, id+".json"), filepath.Join(d, id+".part")
}

// inJobID names the transfer of fileId from via (the same share twice is one transfer).
func inJobID(via, fileID string) string {
	h := sha256.Sum256([]byte(via + "\x00" + fileID))
	return hex.EncodeToString(h[:8])
}

// writeFileSync writes data to path through a synced temp file: after a crash the old or the new file is there whole.
func writeFileSync(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// saveJob writes j while it is still the live, uncancelled run of its id: a dropped or cancelled transfer is never
// written again (it would come back after a restart).
func (s *Server) saveJob(j *inJob) {
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	if r := in.runs[j.ID]; r == nil || r.job != j || r.cancelled {
		return
	}
	meta, _ := s.inPaths(j.ID)
	b, _ := json.Marshal(j)
	writeFileSync(meta, b)
}

// removeJobFiles deletes a transfer's files (in.mu held, or no run).
func (s *Server) removeJobFiles(id string) {
	meta, part := s.inPaths(id)
	os.Remove(part)
	os.Remove(meta)
}

// dropRun ends run r: forgotten and its files deleted, unless a newer run of the same file took its place.
func (s *Server) dropRun(r *inRun) {
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	if cur := in.runs[r.job.ID]; cur == r {
		delete(in.runs, r.job.ID)
		s.removeJobFiles(r.job.ID)
	} else if cur == nil && r.cancelled {
		s.removeJobFiles(r.job.ID) // a part still open when it was cancelled (Windows can't delete open files)
	}
}

func (s *Server) isCancelled(r *inRun) bool {
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	return r.cancelled
}

// receiveRemote checks who may send and starts the transfer; it waits for the first tries.
func (s *Server) receiveRemote(b model.ShareBody, sender, relayedBy string) (string, error) {
	cfg := s.cfg.Get()
	paired, found := cfg.Device(b.Via)
	// `via` speaks for the file only when it is the sender itself or the PC that relayed the message. A sender
	// that names some other PC is checked (and asked about, and charged) under its own name: it can't make
	// this PC show a consent prompt as that PC, where "Always allow" would land on the wrong device.
	if found && b.Via != sender && b.Via != relayedBy {
		paired, found = cfg.Device(sender)
	}
	if !found || !s.mayReceive(peerFor(paired), b, sender) {
		return "", errors.New("the sender isn't allowed to send files to this PC")
	}
	if b.Size < 0 || b.Size > maxFile {
		return "", errors.New("larger than 8 GB")
	}
	if err := os.MkdirAll(s.inDir(), 0o700); err != nil {
		return "", err
	}
	if b.SHA256 = strings.ToLower(b.SHA256); !validSHA(b.SHA256) {
		b.SHA256 = ""
	}
	now := s.opt.Now()
	j := &inJob{ID: inJobID(b.Via, b.FileID), Share: b, Sender: sender, RelayedBy: relayedBy, Payer: paired.ID,
		Started: now, Next: now, SHA256: b.SHA256}
	in := s.in()
	in.mu.Lock()
	if r := in.runs[j.ID]; r != nil { // the same share again: a paused transfer tries again now
		r.job.Next = now
		in.mu.Unlock()
		s.kickQueue()
		return "", errPaused
	}
	in.mu.Unlock()
	if err := s.admitBatch(sender, b); err != nil {
		return "", err
	}
	in.mu.Lock()
	r := &inRun{job: j, running: true}
	in.runs[j.ID] = r
	in.mu.Unlock()
	s.saveJob(j)
	for {
		path, err := s.tryJob(r)
		if s.isCancelled(r) {
			s.dropRun(r)
			return "", errCancelled
		}
		if err == nil {
			s.dropRun(r)
			return path, nil
		}
		var p permanent
		if errors.As(err, &p) {
			s.dropRun(r)
			return "", p.error
		}
		if j.Tries >= inFirstTries || errors.Is(err, context.Canceled) {
			s.pauseJob(r, err)
			return "", errPaused
		}
		s.opt.Sleep(retryDelays[min(j.Tries-1, len(retryDelays)-1)])
	}
}

// mayReceive: the files permission, asked once per folder send ("ask"), never again on a retry.
func (s *Server) mayReceive(p *auth.Peer, b model.ShareBody, sender string) bool {
	if b.Batch == "" || !validFileID(b.Batch) {
		return s.allowed(p, auth.PermFiles, "send a file to this PC")
	}
	key := sender + "/" + b.Batch
	in := s.in()
	in.mu.Lock()
	bd := in.batches[key]
	in.mu.Unlock()
	if bd != nil && bd.Allowed {
		return p.Can(auth.PermFiles) != auth.Deny
	}
	if !s.allowed(p, auth.PermFiles, "send a folder ("+cleanName(b.Folder)+") to this PC") {
		return false
	}
	in.mu.Lock()
	if bd = in.batches[key]; bd == nil {
		bd = &batchDir{At: s.opt.Now()}
		in.batches[key] = bd
	}
	bd.Allowed = true
	in.mu.Unlock()
	return true
}

// pauseJob schedules the next try of an interrupted transfer.
func (s *Server) pauseJob(r *inRun, err error) {
	in := s.in()
	in.mu.Lock()
	if r.cancelled || in.runs[r.job.ID] != r {
		in.mu.Unlock()
		return
	}
	j := r.job
	r.running, r.cancel = false, nil
	j.Err = err.Error()
	j.Next = s.opt.Now().Add(retryDelays[min(max(j.Tries-1, 0), len(retryDelays)-1)])
	in.mu.Unlock()
	s.saveJob(j)
	logf("file %s: paused after %d tries: %v", j.Share.FileID, j.Tries, err)
}

// tryJob is one try: fetch the missing bytes, check them, save the file.
func (s *Server) tryJob(r *inRun) (string, error) {
	j := r.job
	in := s.in()
	ctx, cancel := context.WithCancel(in.ctx)
	defer cancel()
	in.mu.Lock()
	if r.cancelled {
		in.mu.Unlock()
		return "", errCancelled
	}
	j.Tries++
	r.running, r.cancel = true, cancel
	in.mu.Unlock()
	cfg := s.cfg.Get()
	if payer, ok := cfg.Device(j.Payer); !ok || peerFor(payer).Can(auth.PermFiles) == auth.Deny {
		return "", permanent{errors.New("the sender isn't allowed to send files to this PC")}
	}
	select { // a few files at a time
	case in.slots <- struct{}{}:
		defer func() { <-in.slots }()
	case <-ctx.Done():
		return "", context.Canceled
	}
	if err := s.fetchJob(ctx, r); err != nil {
		return "", err
	}
	return s.verifyAndPlace(ctx, r)
}

// fetchJob downloads what is missing of the job's file into its .part.
func (s *Server) fetchJob(ctx context.Context, r *inRun) error {
	j := r.job
	b := j.Share
	_, part := s.inPaths(j.ID)
	have := partSize(part)
	if b.Size > 0 && have > b.Size {
		os.Truncate(part, 0)
		have = 0
	}
	s.setDone(r, have)
	if b.Size > 0 && have == b.Size {
		return nil
	}
	if free, err := freeSpace(s.downloadsDir()); err == nil && have == 0 && int64(min(free, 1<<62))-minFree < b.Size {
		return permanent{errors.New("not enough free disk space")} // where the file goes in the end
	}
	dev, found := s.reg.Device(b.Via)
	if !found || !dev.Agent || dev.Host == "" {
		return errors.New("the sender isn't reachable")
	}
	want := int64(-1)
	if b.Size > 0 {
		want = b.Size - have
	}
	res, aerr := s.quota().reserve(j.Payer, true, s.inDir(), want, s.opt.Now())
	if aerr != nil {
		if aerr.code == http.StatusInsufficientStorage && want > 0 {
			return permanent{errors.New(aerr.msg)}
		}
		return errors.New(aerr.msg)
	}
	var wrote int64
	defer func() { res.settle(max(wrote, 1)) }() // an empty file counts as a byte: no free flood of empty files
	rctx, cancel := context.WithTimeout(ctx, fileIOLimit)
	defer cancel()
	port := cmp.Or(dev.Port, model.DefaultPort)
	req, err := http.NewRequestWithContext(rctx, http.MethodGet,
		"http://"+net.JoinHostPort(dev.Host, strconv.Itoa(port))+"/api/files/"+b.FileID, nil)
	if err != nil {
		return permanent{err}
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := s.opt.Client.Do(req) // the agent transport adds our token for that agent
	if err != nil {
		if ctx.Err() != nil {
			return context.Canceled
		}
		return fmt.Errorf("couldn't reach %s", dev.Name)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK: // the whole file (an older agent, or no Range sent)
		have = 0
	case http.StatusPartialContent:
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes "+strconv.FormatInt(have, 10)+"-") {
			os.Truncate(part, 0)
			return errors.New("the sender answered another range")
		}
	case http.StatusRequestedRangeNotSatisfiable:
		os.Truncate(part, 0)
		return errors.New("the sender's file is shorter than what arrived")
	case http.StatusNotFound:
		return permanent{fmt.Errorf("the file is gone from %s (files are kept for 24 h)", dev.Name)}
	case http.StatusGone:
		return permanent{errChanged}
	case http.StatusUnauthorized, http.StatusForbidden:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if no, ok := refusalOf(resp.StatusCode, b); ok {
			return permanent{errors.New(no.Error)}
		}
		return permanent{fmt.Errorf("%s doesn't let this PC fetch its files", dev.Name)}
	default:
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return fmt.Errorf("%s answered HTTP %d", dev.Name, resp.StatusCode)
		}
		return permanent{fmt.Errorf("%s answered HTTP %d", dev.Name, resp.StatusCode)}
	}
	if sum := strings.ToLower(resp.Header.Get(shaHeader)); j.SHA256 == "" && validSHA(sum) {
		j.SHA256 = sum
		s.saveJob(j)
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if have == 0 {
		flag = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(part, flag, 0o600)
	if err != nil {
		return permanent{err}
	}
	limit := res.limit
	if b.Size > 0 {
		limit = min(limit, b.Size-have) // never more than announced
	} else {
		limit = min(limit, maxFile-have)
	}
	pw := &progressWriter{w: f, s: s, r: r, base: have}
	n, err := limitedCopy(pw, resp.Body, limit)
	wrote = pw.n
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case errors.Is(err, errOverQuota):
		os.Remove(part)
		return permanent{errors.New("the file is larger than expected, or than this PC accepts right now")}
	case err != nil:
		if ctx.Err() != nil {
			return context.Canceled
		}
		return fmt.Errorf("the connection to %s dropped", dev.Name)
	case b.Size > 0 && have+n < b.Size:
		return fmt.Errorf("the connection to %s dropped", dev.Name)
	}
	return nil
}

// progressWriter counts what reached the .part for the dashboard.
type progressWriter struct {
	w    io.Writer
	s    *Server
	r    *inRun
	base int64
	n    int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.n += int64(n)
	p.s.setDone(p.r, p.base+p.n)
	return n, err
}

func (s *Server) setDone(r *inRun, n int64) {
	in := s.in()
	in.mu.Lock()
	r.done = n
	in.mu.Unlock()
}

// verifyAndPlace checks the SHA-256 of a complete .part and moves it to its place in Downloads.
func (s *Server) verifyAndPlace(ctx context.Context, r *inRun) (string, error) {
	j := r.job
	_, part := s.inPaths(j.ID)
	want := j.SHA256
	if want == "" {
		want = s.askSHA(ctx, j) // "" = an older sender: no check
	}
	if want != "" {
		h, err := hashFile(part, -1)
		if err != nil {
			return "", permanent{errors.New("couldn't read the received file")}
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			os.Remove(part)
			j.BadHash++
			s.saveJob(j)
			logf("file %s: SHA-256 mismatch (%d)", j.Share.FileID, j.BadHash)
			if j.BadHash >= 2 {
				return "", permanent{errors.New("the file arrived damaged twice")}
			}
			return "", errors.New("the file arrived damaged; fetching it again")
		}
	}
	b := j.Share
	d, err := s.destFor(b, b.Name, j.Sender)
	if err != nil {
		return "", permanent{err}
	}
	defer d.root.Close()
	if s.isCancelled(r) {
		return "", errCancelled
	}
	dst, err := placeFile(part, d)
	if err != nil {
		return "", permanent{err}
	}
	markSaved(dst)
	return dst, nil
}

// markSaved marks a received file as downloaded from the internet. A drive that can't hold the mark (FAT32,
// exFAT, some network shares) keeps the file without it: deleting it would lose the only copy.
func markSaved(dst string) {
	if err := markDownloaded(dst); err != nil {
		logf("received file kept without the downloaded-from-the-internet mark: %v", err)
	}
}

// askSHA asks the sender for the file's SHA-256 (it may have to read the file first); "" when it can't say.
func (s *Server) askSHA(ctx context.Context, j *inJob) string {
	dev, found := s.reg.Device(j.Share.Via)
	if !found || dev.Host == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	port := cmp.Or(dev.Port, model.DefaultPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+net.JoinHostPort(dev.Host, strconv.Itoa(port))+"/api/files/"+j.Share.FileID+"/sha256", nil)
	if err != nil {
		return ""
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		SHA256 string `json:"sha256"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out) != nil || !validSHA(out.SHA256) {
		return ""
	}
	return out.SHA256
}

// placeFile moves a finished .part into d (" (1)" etc. when taken). The name is reserved inside d's os.Root (O_EXCL,
// links can't lead out of it); after the rename the file must be that very entry of the root. Across volumes it is
// copied into a handle opened inside the root; the .part stays until the copy is whole.
func placeFile(part string, d dest) (string, error) {
	n, f, err := createUniqueIn(d.root, d.name)
	if err != nil {
		return "", err
	}
	f.Close()
	dst := filepath.Join(d.dir, n)
	if err := renameFile(part, dst); err == nil {
		a, e1 := d.root.Lstat(n)
		b, e2 := os.Lstat(dst)
		if e1 == nil && e2 == nil && os.SameFile(a, b) && a.Mode().IsRegular() {
			return dst, nil
		}
		return "", errors.New("the folder changed while the file was saved")
	}
	d.root.Remove(n) // the empty placeholder
	n, f, err = createUniqueIn(d.root, d.name)
	if err != nil {
		return "", err
	}
	src, err := os.Open(part)
	if err == nil {
		_, err = io.Copy(f, src)
		src.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		d.root.Remove(n)
		return "", err
	}
	os.Remove(part)
	return filepath.Join(d.dir, n), nil
}

// createUniqueIn creates name inside root, or "name (1).ext", "name (2).ext", … if taken (O_EXCL: an existing
// entry, link or not, is never opened). Returns the name used.
func createUniqueIn(root *os.Root, name string) (string, *os.File, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		f, err := root.OpenFile(n, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			return n, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("too many files with that name")
}

// ---- folders ----------------------------------------------------------------------------------------------

// relParts splits a folder send's path ("sub/dir/file.txt") into safe names, or false when it is not a plain
// relative path: no empty, "." or ".." parts, no backslashes, no drive or absolute paths, ≤ 32 levels, ≤ 1 KB.
func relParts(rel string) ([]string, bool) {
	if rel == "" || len(rel) > maxRelLen || strings.ContainsAny(rel, "\\\x00") {
		return nil, false
	}
	parts := strings.Split(rel, "/")
	if len(parts) > maxRelDepth {
		return nil, false
	}
	for i, p := range parts {
		if p == "" || p == "." || p == ".." || strings.Trim(p, " .") == "" {
			return nil, false
		}
		if i < len(parts)-1 {
			parts[i] = cleanName(p)
		} else {
			parts[i] = safeName(p)
		}
	}
	return parts, true
}

// dest is where a received file goes: its folder opened as an os.Root (nothing inside can lead out of it), the
// folder's path and the file's name.
type dest struct {
	root *os.Root
	dir  string
	name string
}

// destFor is the folder and name a shared file is saved as: Downloads\Orbit\<name>, or for a file of a folder send
// Downloads\Orbit\<folder>\<its path>, the folder made once per send (" (1)" when one by that name exists). Folders
// are made through an os.Root on Downloads\Orbit and each level must be a plain folder (no link or junction).
// The caller closes d.root.
func (s *Server) destFor(b model.ShareBody, name, sender string) (dest, error) {
	base := s.downloadsDir()
	if err := os.MkdirAll(base, 0o700); err != nil {
		return dest{}, err
	}
	broot, err := os.OpenRoot(base)
	if err != nil {
		return dest{}, err
	}
	if b.Folder == "" || !validFileID(b.Batch) {
		return dest{root: broot, dir: base, name: safeName(name)}, nil
	}
	defer broot.Close()
	parts, ok := relParts(b.Rel)
	if !ok {
		return dest{}, errors.New("the file's path in its folder isn't allowed")
	}
	top, err := s.batchRoot(broot, sender, b)
	if err != nil {
		return dest{}, err
	}
	rel := top
	for _, p := range parts[:len(parts)-1] {
		rel = filepath.Join(rel, p)
		if err := broot.Mkdir(rel, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return dest{}, err
		}
		if err := plainDir(broot, rel); err != nil {
			return dest{}, err
		}
	}
	droot, err := broot.OpenRoot(rel)
	if err != nil {
		return dest{}, errors.New("the file's folder isn't a plain folder")
	}
	return dest{root: droot, dir: filepath.Join(base, rel), name: parts[len(parts)-1]}, nil
}

// plainDir: rel inside root is a folder, not a link, junction or file.
func plainDir(root *os.Root, rel string) error {
	st, err := root.Lstat(rel)
	if err != nil || !st.IsDir() || st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return errors.New("the file's folder isn't a plain folder")
	}
	return nil
}

// batchCap is how many files a folder send may bring: what it announced, at most maxBatchFiles.
func batchCap(bd *batchDir) int {
	if bd.Count > 0 {
		return min(bd.Count, maxBatchFiles)
	}
	return maxBatchFiles
}

// admitBatch counts a file of a folder send before it is fetched: past the files it announced (≤ 10,000) or past
// 16 GB in all, the rest of the send is refused.
func (s *Server) admitBatch(sender string, b model.ShareBody) error {
	if b.Folder == "" || !validFileID(b.Batch) {
		return nil
	}
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	key := sender + "/" + b.Batch
	bd := in.batches[key]
	if bd == nil {
		bd = &batchDir{At: s.opt.Now()}
		in.batches[key] = bd
	}
	if bd.Count == 0 && b.Count > 0 {
		bd.Count = min(b.Count, maxBatchFiles)
	}
	switch {
	case bd.Taken >= batchCap(bd):
		return fmt.Errorf("the folder brings more files than it announced (at most %d)", batchCap(bd))
	case bd.Bytes+max(b.Size, 0) > maxFolderBytes:
		return errors.New("the folder is larger than 16 GB")
	}
	bd.Taken++
	bd.Bytes += max(b.Size, 0)
	bd.At = s.opt.Now()
	s.saveBatchesLocked()
	return nil
}

// batchRoot is the folder (inside root, Downloads\Orbit) a folder send's files go to here, made on its first file.
func (s *Server) batchRoot(root *os.Root, sender string, b model.ShareBody) (string, error) {
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	key := sender + "/" + b.Batch
	bd := in.batches[key]
	if bd == nil {
		bd = &batchDir{At: s.opt.Now()}
		in.batches[key] = bd
	}
	if bd.Count == 0 && b.Count > 0 {
		bd.Count = min(b.Count, maxBatchFiles)
	}
	if bd.Got >= batchCap(bd) {
		return "", fmt.Errorf("the folder brings more files than it announced (at most %d)", batchCap(bd))
	}
	if bd.Name != "" && plainDir(root, bd.Name) == nil {
		return bd.Name, nil
	}
	name := cleanName(b.Folder)
	for i := 0; i < 1000; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s (%d)", name, i)
		}
		err := root.Mkdir(n, 0o755)
		if err == nil {
			bd.Dir, bd.Name = filepath.Join(s.downloadsDir(), n), n
			s.saveBatchesLocked()
			return n, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("too many folders with that name")
}

// batchSaved counts a saved file of a folder send; done reports the folder once all announced files are there.
func (s *Server) batchSaved(sender string, b model.ShareBody) (dir, name string, n int, done bool) {
	if b.Folder == "" || !validFileID(b.Batch) {
		return "", "", 0, false
	}
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	bd := in.batches[sender+"/"+b.Batch]
	if bd == nil {
		return "", "", 0, false
	}
	bd.Got++
	bd.At = s.opt.Now()
	s.saveBatchesLocked()
	return bd.Dir, bd.Name, bd.Got, bd.Count > 0 && bd.Got == bd.Count
}

func (s *Server) batchesPath() string { return filepath.Join(s.inDir(), "folders.json") }

// saveBatchesLocked writes the folder sends of the last 48 h (in.mu held).
func (s *Server) saveBatchesLocked() {
	in := s.in()
	cutoff := s.opt.Now().Add(-2 * inKeep)
	for k, bd := range in.batches {
		if bd.At.Before(cutoff) {
			delete(in.batches, k)
		}
	}
	b, _ := json.Marshal(in.batches)
	os.MkdirAll(s.inDir(), 0o700)
	writeFileSync(s.batchesPath(), b)
}

// ---- background: resume after a drop or a restart ------------------------------------------------------

// loadIncoming reads the unfinished transfers and folder sends after a start.
func (s *Server) loadIncoming() {
	in := s.in()
	in.mu.Lock()
	if in.loaded {
		in.mu.Unlock()
		return
	}
	in.loaded = true
	if b, err := os.ReadFile(s.batchesPath()); err == nil {
		var m map[string]*batchDir
		if json.Unmarshal(b, &m) == nil {
			for k, v := range m {
				if v != nil {
					in.batches[k] = v
				}
			}
		}
	}
	in.mu.Unlock()
	ents, _ := os.ReadDir(s.inDir())
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validFileID(id) {
			continue
		}
		meta, _ := s.inPaths(id)
		var j inJob
		if b, err := os.ReadFile(meta); err != nil || json.Unmarshal(b, &j) != nil || j.ID != id {
			s.removeJobFiles(id)
			continue
		}
		in.mu.Lock()
		if in.runs[id] == nil {
			in.runs[id] = &inRun{job: &j}
		}
		in.mu.Unlock()
	}
	// .part files without a job
	for _, e := range ents {
		if id, ok := strings.CutSuffix(e.Name(), ".part"); ok {
			if meta, _ := s.inPaths(id); !fileExists(meta) {
				os.Remove(filepath.Join(s.inDir(), e.Name()))
			}
		}
	}
}

// resumeDue starts the paused transfers whose time has come and whose sender is online; too old ones are given up.
func (s *Server) resumeDue() {
	now := s.opt.Now()
	in := s.in()
	in.mu.Lock()
	var due, expired []*inRun
	for _, r := range in.runs {
		switch {
		case r.running:
		case now.Sub(r.job.Started) > inKeep:
			expired = append(expired, r)
		case !now.Before(r.job.Next):
			due = append(due, r)
		}
	}
	for _, r := range due {
		r.running = true
	}
	in.mu.Unlock()
	for _, r := range expired {
		s.dropRun(r)
		s.inFailed(r.job, errors.New("it didn't finish within 24 hours"))
	}
	for _, r := range due {
		if d, ok := s.reg.Device(r.job.Share.Via); ok && !d.Online {
			in.mu.Lock()
			r.running = false
			in.mu.Unlock()
			continue
		}
		s.goBG(func() { s.resumeJob(r) })
	}
}

// resumeJob is one background try; the user hears about the end, not about pauses.
func (s *Server) resumeJob(r *inRun) {
	path, err := s.tryJob(r)
	switch {
	case s.isCancelled(r):
		s.dropRun(r)
		return
	case err == nil:
		s.dropRun(r)
		s.inDone(r.job, path)
		return
	}
	var p permanent
	if errors.As(err, &p) {
		s.dropRun(r)
		s.inFailed(r.job, p.error)
		return
	}
	s.pauseJob(r, err) // nothing when it was dropped meanwhile
}

// inDone tells the user a file arrived (for a folder send: once, when all of it is there).
func (s *Server) inDone(j *inJob, path string) {
	s.savedNote(s.deviceName(j.Sender), j.Sender, j.Share, path)
}

func (s *Server) savedNote(from, sender string, b model.ShareBody, path string) {
	logf("share: saved a file from %s", from)
	if dir, name, n, all := s.batchSaved(sender, b); dir != "" {
		if all {
			s.notify(platform.Note{Device: from, Title: "Folder", Text: fmt.Sprintf("%s · %d files", name, n), Path: dir})
		}
		return
	}
	s.notify(platform.Note{Device: from, Title: "File", Text: filepath.Base(path), Path: s.downloadsDir()})
}

func (s *Server) inFailed(j *inJob, err error) {
	from := s.deviceName(j.Sender)
	logf("share: a file from %s: %v", from, err)
	s.notify(platform.Note{Device: from, Title: "Couldn't receive a file", Text: cleanName(j.Share.Name) + ": " + err.Error()})
}

// deviceName is the paired name of id, else id.
func (s *Server) deviceName(id string) string {
	if d, ok := s.cfg.Get().Device(id); ok {
		return d.Name
	}
	return id
}

// cancelIncoming stops a transfer and throws its bytes away.
func (s *Server) cancelIncoming(id string) bool {
	in := s.in()
	in.mu.Lock()
	r := in.runs[id]
	if r == nil {
		in.mu.Unlock()
		return false
	}
	r.cancelled = true
	if r.cancel != nil {
		r.cancel()
	}
	delete(in.runs, id)
	s.removeJobFiles(id) // a running try deletes what it still held open when it stops (dropRun)
	in.mu.Unlock()
	logf("file %s: receiving cancelled", r.job.Share.FileID)
	return true
}

// inTransfer is a transfer as GET /api/transfers lists it.
type inTransfer struct {
	ID     string `json:"id"`
	Dir    string `json:"dir"` // "in"
	From   string `json:"from"`
	FromID string `json:"fromId"`
	Name   string `json:"name"`
	Folder string `json:"folder,omitempty"`
	Size   int64  `json:"size"`
	Done   int64  `json:"done"`
	State  string `json:"state"` // receiving | paused
	Error  string `json:"error,omitempty"`
	Next   string `json:"next,omitempty"`
}

func (s *Server) incomingList() []inTransfer {
	in := s.in()
	in.mu.Lock()
	defer in.mu.Unlock()
	out := make([]inTransfer, 0, len(in.runs))
	for _, r := range in.runs {
		j := r.job
		t := inTransfer{ID: j.ID, Dir: "in", FromID: j.Sender, Name: cleanName(j.Share.Name), Folder: cleanName(j.Share.Folder),
			Size: j.Share.Size, Done: r.done, State: "receiving"}
		if j.Share.Folder == "" {
			t.Folder = ""
		}
		if !r.running {
			t.State, t.Error, t.Next = "paused", j.Err, j.Next.UTC().Format(time.RFC3339)
		}
		out = append(out, t)
	}
	for i := range out {
		out[i].From = s.deviceName(out[i].FromID)
	}
	slices.SortFunc(out, func(a, b inTransfer) int { return strings.Compare(a.ID, b.ID) })
	return out
}
