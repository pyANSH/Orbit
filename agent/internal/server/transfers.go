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
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Sending (PROTOCOL 43.3–43.5): folders, the offline queue and what the dashboard shows.
//
//   - A folder goes as one share Msg per file, each with the folder's name, the file's path inside it, the send's
//     id and its file count. An older receiver saves the files side by side; a newer one rebuilds the folder.
//     Links are left out, at most 10,000 files and 16 GB per folder.
//   - Sending to a device that is offline queues the send ("<FilesDir>/queue/queue.json"): files on this PC by
//     their path (nothing is copied until it goes), the dashboard's uploads by their id (kept while queued). It goes
//     when the device comes back while Orbit runs, survives restarts, and is dropped after 7 days.
//   - GET /api/transfers lists what is being received, what waits in the queue and what other devices are
//     fetching from here; DELETE /api/transfers/{id} cancels one.

const (
	maxFolderFiles = 10000
	maxFolderBytes = quotaDevice // what one device may send a PC in one quota window
	queueKeep      = 7 * 24 * time.Hour
	maxQueue       = 100
	phoneInboxPace = 100 // a folder for a phone waits while its inbox here holds this many messages
	outKeep        = 2 * time.Minute
)

// queueItem is a send waiting for its device.
type queueItem struct {
	ID      string            `json:"id"`
	To      string            `json:"to"`
	Created time.Time         `json:"created"`
	Paths   []string          `json:"paths,omitempty"`  // files and folders on this PC
	Bodies  []model.ShareBody `json:"bodies,omitempty"` // ready share bodies (the dashboard's uploads)
	Name    string            `json:"name"`             // what the list shows
	Count   int               `json:"count"`
	Size    int64             `json:"size"`
	sending bool
}

type sendQueue struct {
	mu     sync.Mutex
	items  []*queueItem
	loaded bool
	kick   chan struct{}
}

// outFile is a file another device is fetching from here.
type outFile struct {
	ID     string    `json:"id"` // the file id
	To     string    `json:"to"`
	Name   string    `json:"name"`
	Size   int64     `json:"size"`
	Done   int64     `json:"done"`
	Active bool      `json:"active"`
	At     time.Time `json:"-"`
	stop   bool      // cancelled: the next write fails, which ends the response
}

type outgoing struct {
	mu    sync.Mutex
	files map[string]*outFile // file id + "/" + device
}

var (
	queueOf    sync.Map // *Server → *sendQueue
	outgoingOf sync.Map // *Server → *outgoing
)

func (s *Server) queue() *sendQueue {
	v, _ := queueOf.LoadOrStore(s, &sendQueue{kick: make(chan struct{}, 1)})
	q := v.(*sendQueue)
	q.mu.Lock()
	if !q.loaded {
		q.loaded = true
		s.loadQueueLocked(q)
	}
	q.mu.Unlock()
	return q
}

func (s *Server) out() *outgoing {
	v, _ := outgoingOf.LoadOrStore(s, &outgoing{files: map[string]*outFile{}})
	return v.(*outgoing)
}

func (s *Server) queuePath() string { return filepath.Join(s.filesDir(), "queue", "queue.json") }

func (s *Server) loadQueueLocked(q *sendQueue) {
	b, err := os.ReadFile(s.queuePath())
	if err != nil {
		return
	}
	var items []*queueItem
	if json.Unmarshal(b, &items) != nil {
		// never overwritten silently: kept for a look, and the user is told
		os.Rename(s.queuePath(), s.queuePath()+".bad")
		logf("send: queue.json unreadable, kept as queue.json.bad")
		s.notify(platform.Note{Title: "Files waiting to send were lost", Text: "Orbithread couldn't read the list of files waiting for offline devices (it is kept as queue.json.bad). Send them again."})
		return
	}
	for _, it := range items {
		if it != nil && validFileID(it.ID) && validID(it.To) {
			q.items = append(q.items, it)
		}
	}
}

func (s *Server) saveQueueLocked(q *sendQueue) {
	p := s.queuePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	b, _ := json.Marshal(q.items)
	writeFileSync(p, b)
}

// queuePinned: upload ids the queue still needs (cleanFiles keeps them).
func (s *Server) queuePinned() map[string]bool {
	q := s.queue()
	q.mu.Lock()
	defer q.mu.Unlock()
	m := map[string]bool{}
	for _, it := range q.items {
		for _, b := range it.Bodies {
			m[b.FileID] = true
		}
	}
	return m
}

func (s *Server) kickQueue() {
	select {
	case s.queue().kick <- struct{}{}:
	default:
	}
}

// enqueue adds a send for a device that is offline.
func (s *Server) enqueue(it *queueItem) error {
	q := s.queue()
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= maxQueue {
		return errors.New("too many sends are waiting already")
	}
	it.ID, it.Created = config.RandomHex(8), s.opt.Now()
	q.items = append(q.items, it)
	s.saveQueueLocked(q)
	logf("send: queued %d files for an offline device", it.Count)
	return nil
}

// ---- what to send -----------------------------------------------------------------------------------------

// expandPaths turns files and folders on this PC into share bodies, by reference: a folder becomes one body per
// file inside it (links and special files left out), all with the same batch.
func (s *Server) expandPaths(paths []string) ([]model.ShareBody, []error) {
	var out []model.ShareBody
	var errs []error
	for _, p := range paths {
		name := filepath.Base(p)
		if !filepath.IsAbs(p) {
			errs = append(errs, fmt.Errorf("%s: not a full path", name))
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: can't be read", name))
			continue
		}
		if !st.IsDir() {
			b, err := s.refFile(p, name, nil)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			out = append(out, b)
			continue
		}
		files, err := walkFolder(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if len(files) == 0 {
			errs = append(errs, fmt.Errorf("%s: the folder has no files", name))
			continue
		}
		batch, folder := config.RandomHex(8), cleanName(name)
		var bodies []model.ShareBody
		for _, f := range files {
			b, err := s.refFile(f.abs, path.Base(f.rel), f.info) // a link or a swapped file is refused
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", f.rel, err))
				continue
			}
			b.Folder, b.Rel, b.Batch = folder, f.rel, batch
			bodies = append(bodies, b)
		}
		var total int64
		for _, b := range bodies {
			total += b.Size
		}
		for i := range bodies {
			bodies[i].Count, bodies[i].Total = len(bodies), total
		}
		out = append(out, bodies...)
	}
	return out, errs
}

type folderFile struct {
	abs, rel string
	size     int64
	info     fs.FileInfo // what the walk saw (Lstat)
}

// walkFolder lists the regular files under root (links, junctions and special files left out), with their '/'
// path inside it; more than maxFolderFiles files, maxFolderBytes or maxRelDepth levels is an error.
func walkFolder(root string) ([]folderFile, error) {
	var out []folderFile
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable entries are left out
		}
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 && p != root {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		// '/'-separated; a backslash in a name (allowed on macOS and Linux) becomes '_': receivers refuse backslashes
		rel = strings.ReplaceAll(filepath.ToSlash(rel), `\`, "_")
		if strings.Count(rel, "/")+1 > maxRelDepth || len(rel) > maxRelLen {
			return fmt.Errorf("folders more than %d levels deep can't be sent", maxRelDepth)
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if len(out) >= maxFolderFiles {
			return fmt.Errorf("more than %d files: zip it first", maxFolderFiles)
		}
		if total += fi.Size(); total > maxFolderBytes {
			return errors.New("larger than 16 GB: send it in parts")
		}
		out = append(out, folderFile{abs: p, rel: rel, size: fi.Size(), info: fi})
		return nil
	})
	return out, err
}

// ---- sending ----------------------------------------------------------------------------------------------

// online: the device can be sent to now (an agent: its status answered lately; a phone: seen lately).
func (s *Server) online(id string) bool {
	d, ok := s.reg.Device(id)
	if d.IOS != nil {
		// Keep files in the durable queue while the app can't pick them up.
		return !s.iPhoneFilesDenied(id) && (d.IOS.Foreground || s.canAlertIPhone(d))
	}
	return ok && d.Online
}

// sendBodies sends share bodies to a paired device now; the ones not sent come back (with why).
func (s *Server) sendBodies(to string, bodies []model.ShareBody) ([]model.ShareBody, error) {
	d, ok := s.reg.Device(to)
	if !ok {
		return bodies, errUnknownTarget
	}
	for i, b := range bodies {
		s.allowFetch(b.FileID, "", to) // only `to` may fetch it (PROTOCOL 43.2)
		m := withOrigin(s.newMsg(model.MsgShare, to, b), model.OriginLocal)
		if d.Source == "agent" {
			if err := s.forwardNow(d, m); err != nil {
				return bodies[i:], err
			}
			continue
		}
		// a phone: its inbox here holds 200 messages, so a big folder goes in steps as the phone picks them up
		if b.Batch != "" && !s.waitInbox(to) {
			return bodies[i:], errors.New("the phone stopped picking up messages")
		}
		s.send(m)
	}
	return nil, nil
}

// waitInbox waits (up to 2 min) until the phone's inbox here has room for more of a folder.
func (s *Server) waitInbox(id string) bool {
	for i := 0; i < 240; i++ {
		if s.inbox.count(id, s.now()) < phoneInboxPace {
			return true
		}
		s.opt.Sleep(500 * time.Millisecond)
	}
	return false
}

// forwardNow posts m to agent d and reports whether it got there.
func (s *Server) forwardNow(d model.Device, m model.Msg) error {
	if d.Host == "" {
		return errors.New("not reachable")
	}
	if s.isOff() { // Orbit off (PROTOCOL 48.2): nothing goes out; the queue keeps it until Orbit is on
		return errors.New(s.pausedWord())
	}
	port := cmp.Or(d.Port, model.DefaultPort)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+net.JoinHostPort(d.Host, strconv.Itoa(port))+"/api/msg",
		bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(hopHeader, "1") // for that agent only, as forwardMsg
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach %s", d.Name)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		if no, ok := refusalOf(resp.StatusCode, b); ok {
			return errors.New(no.Error)
		}
		return fmt.Errorf("%s answered HTTP %d", d.Name, resp.StatusCode)
	}
	return nil
}

func describe(bodies []model.ShareBody) (name string, count int, size int64) {
	for _, b := range bodies {
		size += b.Size
	}
	count = len(bodies)
	switch {
	case count == 0:
	case bodies[0].Folder != "" && bodies[0].Count == count:
		name = bodies[0].Folder
	case count == 1:
		name = bodies[0].Name
	default:
		name = fmt.Sprintf("%s + %d more", cmp.Or(bodies[0].Folder, bodies[0].Name), count-1)
	}
	return name, count, size
}

// SendFilesTo sends files and folders (absolute paths, at most 32) on this PC to one paired device: by reference,
// nothing copied. An offline device gets them when it is back (queued). sent counts the paths that went out or
// were queued, err says what went wrong with the others.
func (s *Server) SendFilesTo(id string, paths []string) (t SendTarget, sent int, err error) {
	t, sent, _, err = s.SendPaths(id, paths)
	return t, sent, err
}

// SendPaths is SendFilesTo that also reports whether the send waits for the device (queued).
func (s *Server) SendPaths(id string, paths []string) (t SendTarget, sent int, queued bool, err error) {
	t, err = s.sendTarget(id)
	if err != nil {
		return t, 0, false, err
	}
	if s.iPhoneFilesDenied(id) {
		return t, 0, false, errors.New(allowIPhoneFiles)
	}
	if len(paths) > maxSendFiles {
		return t, 0, false, fmt.Errorf("at most %d files at a time", maxSendFiles)
	}
	if !s.online(id) {
		var ok []string
		var errs []error
		for _, p := range paths {
			if st, err := os.Stat(p); err != nil || !filepath.IsAbs(p) || !st.IsDir() && !st.Mode().IsRegular() {
				errs = append(errs, fmt.Errorf("%s: can't be read", filepath.Base(p)))
				continue
			}
			ok = append(ok, p)
		}
		if len(ok) > 0 {
			name := filepath.Base(ok[0])
			if len(ok) > 1 {
				name = fmt.Sprintf("%s + %d more", name, len(ok)-1)
			}
			if err := s.enqueue(&queueItem{To: id, Paths: ok, Name: name, Count: len(ok)}); err != nil {
				return t, 0, false, err
			}
		}
		return t, len(ok), true, errors.Join(errs...)
	}
	bodies, errs := s.expandPaths(paths)
	left, serr := s.sendBodies(id, bodies)
	if len(left) > 0 {
		name, n, size := describe(left)
		if err := s.enqueue(&queueItem{To: id, Bodies: left, Name: name, Count: n, Size: size}); err != nil {
			errs = append(errs, serr)
		} else {
			queued = true
		}
	}
	logf("send: %d paths to a paired device (%d share messages, %d queued)", len(paths), len(bodies)-len(left), len(left)) // no names or ids
	sent = len(paths) - len(errs)
	return t, max(sent, 0), queued, errors.Join(errs...)
}

// runQueue sends what waits for devices that are back; items older than queueKeep are dropped with a notice.
func (s *Server) runQueue() {
	q := s.queue()
	now := s.opt.Now()
	q.mu.Lock()
	var due []*queueItem
	var expired []*queueItem
	keep := q.items[:0]
	for _, it := range q.items {
		switch {
		case it.sending:
			keep = append(keep, it)
		case now.Sub(it.Created) > queueKeep:
			expired = append(expired, it)
		default:
			keep = append(keep, it)
			if s.online(it.To) {
				it.sending = true
				due = append(due, it)
			}
		}
	}
	q.items = keep
	if len(expired) > 0 {
		s.saveQueueLocked(q)
	}
	q.mu.Unlock()
	for _, it := range expired {
		s.notify(platform.Note{Title: "Not sent", Text: fmt.Sprintf("%s: %s didn't come back within 7 days", it.Name, s.deviceName(it.To))})
	}
	for _, it := range due {
		s.goBG(func() { s.sendQueued(it) })
	}
}

// sendQueued sends one queued item; what didn't go stays queued.
func (s *Server) sendQueued(it *queueItem) {
	bodies := it.Bodies
	var errs []error
	if len(it.Paths) > 0 {
		var more []model.ShareBody
		more, errs = s.expandPaths(it.Paths)
		bodies = append(slices.Clone(bodies), more...)
	}
	left, err := s.sendBodies(it.To, bodies)
	q := s.queue()
	q.mu.Lock()
	it.sending = false
	idx := slices.Index(q.items, it)
	if idx >= 0 {
		if len(left) == 0 {
			q.items = slices.Delete(q.items, idx, idx+1)
		} else {
			it.Paths, it.Bodies = nil, left
			it.Name, it.Count, it.Size = describe(left)
		}
		s.saveQueueLocked(q)
	}
	q.mu.Unlock()
	to := s.deviceName(it.To)
	switch {
	case idx < 0: // cancelled meanwhile
	case len(left) == 0 && len(errs) == 0:
		logf("send: a queued send went out")
		s.notify(platform.Note{Title: "Sent to " + to, Text: it.Name, Silent: true})
	case len(left) == 0:
		s.notify(platform.Note{Title: "Sent to " + to + ", with problems", Text: errors.Join(errs...).Error(), Silent: true})
	default:
		logf("send: a queued send is still waiting: %v", err)
	}
}

// cancelQueued drops a waiting send (and the dashboard uploads only it needed).
func (s *Server) cancelQueued(id string) bool {
	q := s.queue()
	q.mu.Lock()
	idx := slices.IndexFunc(q.items, func(it *queueItem) bool { return it.ID == id })
	if idx < 0 {
		q.mu.Unlock()
		return false
	}
	it := q.items[idx]
	q.items = slices.Delete(q.items, idx, idx+1)
	s.saveQueueLocked(q)
	q.mu.Unlock()
	pinned := s.queuePinned() // still needed by another queued send
	for _, b := range it.Bodies {
		if pinned[b.FileID] {
			continue
		}
		if a, ok := s.readACL(b.FileID); ok && len(a.To) > 0 {
			continue // already shared with a device, which may still fetch it
		}
		if p, _, ok := s.findFile(b.FileID); ok {
			os.Remove(p)
			os.Remove(s.shaPath(b.FileID))
		}
		os.Remove(s.refPath(b.FileID))
		os.Remove(s.aclPath(b.FileID))
	}
	logf("send: a queued send was cancelled")
	return true
}

// transfersLoop resumes paused receives and sends the queue, every 10 s and when kicked.
func (s *Server) transfersLoop(ctx context.Context) {
	in := s.in()
	in.mu.Lock()
	in.ctx = ctx
	in.mu.Unlock()
	s.loadIncoming()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	kick := s.queue().kick
	for {
		s.resumeDue()
		s.runQueue()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

// ---- outgoing progress ------------------------------------------------------------------------------------

// serving tracks a GET /api/files/{id} for the list; the returned writer counts what went out.
func (s *Server) serving(w http.ResponseWriter, r *http.Request, id, name string, size int64) (http.ResponseWriter, func()) {
	to := "this PC"
	if p := peerOf(r); p != nil && !p.Local {
		to = p.Name
	}
	o := s.out()
	now := s.opt.Now()
	o.mu.Lock()
	for k, f := range o.files {
		if !f.Active && now.Sub(f.At) > outKeep {
			delete(o.files, k)
		}
	}
	f := &outFile{ID: id, To: to, Name: name, Size: size, Active: true, At: now}
	if rg := r.Header.Get("Range"); strings.HasPrefix(rg, "bytes=") {
		if n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"), 10, 64); err == nil && n >= 0 {
			f.Done = n
		}
	}
	o.files[id+"/"+to] = f
	o.mu.Unlock()
	return &countingResponse{ResponseWriter: w, o: o, f: f}, func() {
		o.mu.Lock()
		f.Active, f.At = false, s.opt.Now()
		o.mu.Unlock()
	}
}

type countingResponse struct {
	http.ResponseWriter
	o *outgoing
	f *outFile
}

var errStopped = errors.New("cancelled on this PC")

func (c *countingResponse) Write(p []byte) (int, error) {
	c.o.mu.Lock()
	stop := c.f.stop
	c.o.mu.Unlock()
	if stop {
		return 0, errStopped
	}
	n, err := c.ResponseWriter.Write(p)
	c.o.mu.Lock()
	c.f.Done += int64(n)
	c.o.mu.Unlock()
	return n, err
}

func (c *countingResponse) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// cancelOutgoing stops handing out a file: the file (or its reference) is removed, so receivers stop too.
func (s *Server) cancelOutgoing(id string) bool {
	if !validFileID(id) {
		return false
	}
	o := s.out()
	o.mu.Lock()
	found := false
	for k, f := range o.files {
		if f.ID == id {
			found = true
			f.stop = true
			delete(o.files, k)
		}
	}
	o.mu.Unlock()
	if p, _, ok := s.findFile(id); ok {
		os.Remove(p)
		os.Remove(s.shaPath(id))
		found = true
	}
	if fileExists(s.refPath(id)) {
		os.Remove(s.refPath(id))
		found = true
	}
	os.Remove(s.aclPath(id))
	return found
}

// ---- API (the dashboard, local only) ----------------------------------------------------------------------

type queueView struct {
	ID      string    `json:"id"`
	To      string    `json:"to"`
	ToName  string    `json:"toName"`
	Name    string    `json:"name"`
	Count   int       `json:"count"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	Sending bool      `json:"sending"`
}

// getTransfers: GET /api/transfers → {incoming, queue, outgoing}.
func (s *Server) getTransfers(w http.ResponseWriter, r *http.Request) {
	q := s.queue()
	q.mu.Lock()
	qs := make([]queueView, 0, len(q.items))
	for _, it := range q.items {
		qs = append(qs, queueView{ID: it.ID, To: it.To, Name: it.Name, Count: it.Count, Size: it.Size, Created: it.Created, Sending: it.sending})
	}
	q.mu.Unlock()
	for i := range qs {
		qs[i].ToName = s.deviceName(qs[i].To)
	}
	o := s.out()
	now := s.opt.Now()
	o.mu.Lock()
	outs := []outFile{}
	for _, f := range o.files {
		if f.Active || now.Sub(f.At) < outKeep {
			outs = append(outs, *f)
		}
	}
	o.mu.Unlock()
	slices.SortFunc(outs, func(a, b outFile) int { return strings.Compare(a.ID+a.To, b.ID+b.To) })
	writeJSON(w, http.StatusOK, map[string]any{"incoming": s.incomingList(), "queue": qs, "outgoing": outs})
}

// deleteTransfer: DELETE /api/transfers/{id} cancels a receive, a queued send or a file being handed out.
func (s *Server) deleteTransfer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cancelIncoming(id) || s.cancelQueued(id) || s.cancelOutgoing(id) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeErr(w, http.StatusNotFound, "no such transfer")
}

// postTransferSend: POST /api/transfers/send {to, files:[{fileId, rel?}], folder?} — the dashboard's uploads to a
// device: sent now, or queued while it is offline → {sent, queued}.
func (s *Server) postTransferSend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To     string `json:"to"`
		Folder string `json:"folder"`
		Files  []struct {
			FileID string `json:"fileId"`
			Rel    string `json:"rel"`
		} `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if _, err := s.sendTarget(in.To); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if s.iPhoneFilesDenied(in.To) {
		writeErr(w, http.StatusConflict, allowIPhoneFiles)
		return
	}
	if len(in.Files) == 0 || len(in.Files) > maxFolderFiles {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("send 1 to %d files", maxFolderFiles))
		return
	}
	folder := cleanName(in.Folder)
	batch := ""
	if in.Folder != "" {
		batch = config.RandomHex(8)
	}
	var bodies []model.ShareBody
	for _, f := range in.Files {
		sf, err := s.openShared(f.FileID)
		if err != nil {
			writeErr(w, http.StatusNotFound, "an upload is gone; send it again")
			return
		}
		b := model.ShareBody{Kind: "file", Name: sf.name, Size: sf.size, FileID: f.FileID, Via: s.cfg.ID(), SHA256: sf.sha}
		sf.f.Close()
		if batch != "" {
			if _, ok := relParts(f.Rel); !ok {
				writeErr(w, http.StatusBadRequest, "a path in the folder isn't allowed")
				return
			}
			b.Folder, b.Rel, b.Batch, b.Count = folder, f.Rel, batch, len(in.Files)
		}
		bodies = append(bodies, b)
	}
	if batch != "" {
		var total int64
		for _, b := range bodies {
			total += b.Size
		}
		for i := range bodies {
			bodies[i].Total = total
		}
	}
	name, n, size := describe(bodies)
	if !s.online(in.To) {
		if err := s.enqueue(&queueItem{To: in.To, Bodies: bodies, Name: name, Count: n, Size: size}); err != nil {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"queued": true})
		return
	}
	left, err := s.sendBodies(in.To, bodies)
	if len(left) > 0 {
		name, n, size := describe(left)
		if qerr := s.enqueue(&queueItem{To: in.To, Bodies: left, Name: name, Count: n, Size: size}); qerr != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"queued": true, "sent": len(bodies) - len(left)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": len(bodies)})
}
