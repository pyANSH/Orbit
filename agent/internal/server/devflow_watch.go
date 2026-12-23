// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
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

// Watch a long job (PROTOCOL 28.3): tell your phones when something on this PC finishes — a command run with
// `Orbit.exe done -- …`, a text from `Orbit.exe notify …`, a download in the Downloads folder (setting, default
// off), or a process picked in the dashboard. Phones get an "alert" message (their notification); this PC shows a
// job card on its island.

const (
	maxProcWatches = 8
	minDownload    = 30 * time.Second // shorter downloads aren't worth a notification
	doneCardFor    = 10 * time.Minute
)

var (
	procPoll     = 3 * time.Second
	downloadPoll = 5 * time.Second
	listProcsFn  = listProcs                                                      // tests replace it
	downloadsDir = func() string { return filepath.Dir(platform.DownloadsDir()) } // DownloadsDir is …\Downloads\Orbit
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/procs", s.localOnly(s.getProcs))
		s.mux.Handle("GET /api/procs/watch", s.localOnly(s.getProcWatches))
		s.mux.Handle("POST /api/procs/watch", s.localOnly(s.postProcWatch))
		s.mux.Handle("DELETE /api/procs/watch/{id}", s.localOnly(s.deleteProcWatch))
		if !s.opt.Demo {
			s.cfg.Watch(func(old, new config.Config) {
				if old.WatchDownloads != new.WatchDownloads {
					s.watchDownloads(new.WatchDownloads)
				}
			})
			s.watchDownloads(s.cfg.Get().WatchDownloads)
		}
	})
}

// alertAppOrbit names NotifyPhones' alerts in a phone's "In Orbit only" allowlist (PROTOCOL 33).
const alertAppOrbit = "Orbit"

// NotifyPhones sends title/text to every paired phone as a notification; it returns how many got it.
func (s *Server) NotifyPhones(title, text string) int {
	title, text = cleanLabel(title, 120), cleanLabel(text, 400)
	if title == "" {
		title = s.cfg.Name()
	}
	if s.opt.Demo {
		return 0
	}
	ps := s.phones()
	for _, d := range ps {
		s.send(s.newMsg(model.MsgAlert, d.ID, model.AlertBody{Title: title, Text: text, DeviceID: s.cfg.ID(),
			Kind: model.AlertApp, App: alertAppOrbit})) // a job's news: "In Orbit only" applies (PROTOCOL 33)
	}
	return len(ps)
}

// JobDone tells the phones (and this PC's island) that a job ended: `Orbit.exe done -- …` and watched processes.
// exit < 0 = unknown (a process that was only watched).
func (s *Server) JobDone(name string, exit int, took time.Duration) {
	name = cmp0(cleanLabel(name, 80), "A job")
	title := "Finished: " + name
	accent := ""
	if exit > 0 {
		title, accent = fmt.Sprintf("Failed: %s (exit %d)", name, exit), "bad"
	}
	text := "after " + humanDur(took) + " on " + s.cfg.Name()
	s.NotifyPhones(title, text)
	s.ShowCard(platform.IslandCard{ID: "jobdone:" + name, Kind: "job", Icon: map[bool]string{true: "close", false: "check"}[exit > 0],
		Title: title, Text: text, Accent: accent, Until: time.Now().Add(doneCardFor)}, nil)
	logf("job done: exit %d after %s", exit, humanDur(took))
}

func cmp0(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// humanDur: "12 s", "3 min 12 s", "1 h 5 min".
func humanDur(d time.Duration) string {
	sec := int(d.Round(time.Second) / time.Second)
	switch {
	case sec < 60:
		return fmt.Sprintf("%d s", sec)
	case sec < 3600:
		if sec%60 == 0 {
			return fmt.Sprintf("%d min", sec/60)
		}
		return fmt.Sprintf("%d min %d s", sec/60, sec%60)
	}
	return fmt.Sprintf("%d h %d min", sec/3600, sec%3600/60)
}

// ---- processes (dashboard "Notify me when this finishes") ----

type procInfo struct {
	PID, PPID int
	Name      string
}

// topLevel groups processes by name, leaving out those started by a process of the same name (a browser's
// helpers) and Orbit itself: name → process ids.
func topLevel(ps []procInfo, self int) map[string][]int {
	by := make(map[int]procInfo, len(ps))
	for _, p := range ps {
		by[p.PID] = p
	}
	out := map[string][]int{}
	for _, p := range ps {
		if p.PID == self || p.Name == "" {
			continue
		}
		if parent, ok := by[p.PPID]; ok && parent.PID != p.PID && strings.EqualFold(parent.Name, p.Name) {
			continue
		}
		out[p.Name] = append(out[p.Name], p.PID)
	}
	return out
}

// parsePS reads `ps -o pid=,ppid=,comm=` (macOS and Linux).
func parsePS(data []byte) []procInfo {
	var out []procInfo
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, procInfo{PID: pid, PPID: ppid, Name: filepath.Base(strings.Join(f[2:], " "))})
	}
	return out
}

type procWatch struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
	pids  []int
	stop  context.CancelFunc
}

type procWatches struct {
	mu   sync.Mutex
	seq  int
	list []*procWatch
}

var procWatchesOf sync.Map // *Server → *procWatches

func (s *Server) procWatches() *procWatches {
	v, _ := procWatchesOf.LoadOrStore(s, &procWatches{})
	return v.(*procWatches)
}

// getProcs: GET /api/procs → {"procs":[{"name","count"}]} — this PC's top-level processes by name, nothing else.
func (s *Server) getProcs(w http.ResponseWriter, r *http.Request) {
	ps, err := listProcsFn()
	if err != nil {
		writeErr(w, http.StatusNotImplemented, "can't list processes here")
		return
	}
	type row struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	out := []row{}
	for name, pids := range topLevel(ps, os.Getpid()) {
		out = append(out, row{name, len(pids)})
	}
	slices.SortFunc(out, func(a, b row) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	writeJSON(w, http.StatusOK, map[string]any{"procs": out})
}

func (s *Server) getProcWatches(w http.ResponseWriter, r *http.Request) {
	pw := s.procWatches()
	pw.mu.Lock()
	out := make([]procWatch, 0, len(pw.list))
	for _, x := range pw.list {
		out = append(out, *x)
	}
	pw.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"watches": out})
}

// postProcWatch: POST /api/procs/watch {"name"} → the watch; the phones hear when those processes have all exited.
func (s *Server) postProcWatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	ps, err := listProcsFn()
	if err != nil {
		writeErr(w, http.StatusNotImplemented, "can't list processes here")
		return
	}
	pids := topLevel(ps, os.Getpid())[in.Name]
	if in.Name == "" || len(pids) == 0 {
		writeErr(w, http.StatusNotFound, "that program isn't running")
		return
	}
	pw := s.procWatches()
	pw.mu.Lock()
	if len(pw.list) >= maxProcWatches {
		pw.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("Orbithread watches at most %d programs at once", maxProcWatches))
		return
	}
	pw.seq++
	ctx, cancel := context.WithCancel(context.Background())
	x := &procWatch{ID: strconv.Itoa(pw.seq), Name: in.Name, Since: s.now(), pids: pids, stop: cancel}
	pw.list = append(pw.list, x)
	pw.mu.Unlock()
	go s.runProcWatch(ctx, x)
	writeJSON(w, http.StatusOK, x)
}

func (s *Server) deleteProcWatch(w http.ResponseWriter, r *http.Request) {
	if x := s.dropProcWatch(r.PathValue("id")); x != nil {
		x.stop()
	}
	ok(w)
}

func (s *Server) dropProcWatch(id string) *procWatch {
	pw := s.procWatches()
	pw.mu.Lock()
	defer pw.mu.Unlock()
	i := slices.IndexFunc(pw.list, func(x *procWatch) bool { return x.ID == id })
	if i < 0 {
		return nil
	}
	x := pw.list[i]
	pw.list = slices.Delete(pw.list, i, i+1)
	return x
}

// runProcWatch polls until none of x's processes runs under its name any more.
func (s *Server) runProcWatch(ctx context.Context, x *procWatch) {
	t := time.NewTicker(procPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ps, err := listProcsFn()
		if err != nil {
			continue
		}
		alive := slices.ContainsFunc(ps, func(p procInfo) bool { return p.Name == x.Name && slices.Contains(x.pids, p.PID) })
		if alive {
			continue
		}
		if s.dropProcWatch(x.ID) != nil {
			s.JobDone(x.Name, -1, s.now().Sub(x.Since))
		}
		return
	}
}

// ---- Downloads ----

type downloadWatch struct {
	mu   sync.Mutex
	stop context.CancelFunc
}

var downloadWatchOf sync.Map // *Server → *downloadWatch

// watchDownloads starts or stops the Downloads folder watch (config watchDownloads).
func (s *Server) watchDownloads(on bool) {
	v, _ := downloadWatchOf.LoadOrStore(s, &downloadWatch{})
	dw := v.(*downloadWatch)
	dw.mu.Lock()
	defer dw.mu.Unlock()
	switch {
	case on && dw.stop == nil:
		ctx, cancel := context.WithCancel(context.Background())
		dw.stop = cancel
		go s.runDownloadWatch(ctx, downloadsDir())
		logf("downloads: watching")
	case !on && dw.stop != nil:
		dw.stop()
		dw.stop = nil
	}
}

func (s *Server) runDownloadWatch(ctx context.Context, dir string) {
	t := time.NewTicker(downloadPoll)
	defer t.Stop()
	var sc dlScan
	for {
		entries, err := os.ReadDir(dir)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			for _, f := range sc.step(names, time.Now()) {
				s.NotifyPhones("Downloaded "+f, "on "+s.cfg.Name())
				logf("downloads: one finished")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// isTempDownload: a browser's name for a download in progress (Chrome/Edge .crdownload, Firefox .part, Safari
// .download, others .partial/.tmp).
func isTempDownload(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".crdownload", ".part", ".partial", ".download", ".tmp":
		return true
	}
	return false
}

// dlScan follows the Downloads folder from one listing to the next.
type dlScan struct {
	started bool
	temps   map[string]time.Time // in-progress name → first seen
	files   map[string]bool      // finished names last time
}

// step takes the folder's names now and returns the downloads that finished since the last step after running
// at least minDownload: their temp name went away and the file is there (the same name without the temp
// extension, else a file that just appeared).
func (d *dlScan) step(names []string, now time.Time) []string {
	if d.temps == nil {
		d.temps, d.files = map[string]time.Time{}, map[string]bool{}
	}
	cur := make(map[string]bool, len(names))
	for _, n := range names {
		cur[n] = true
	}
	var fresh []string
	if d.started {
		for _, n := range names {
			if !isTempDownload(n) && !d.files[n] {
				fresh = append(fresh, n)
			}
		}
	}
	slices.Sort(fresh)
	var out []string
	gone := []string{}
	for t := range d.temps {
		if !cur[t] {
			gone = append(gone, t)
		}
	}
	slices.Sort(gone)
	var unnamed []string // finished under another name (Chrome's "Unconfirmed 123.crdownload")
	for _, t := range gone {
		first := d.temps[t]
		delete(d.temps, t)
		if now.Sub(first) < minDownload {
			continue
		}
		if final := strings.TrimSuffix(t, filepath.Ext(t)); cur[final] && !isTempDownload(final) {
			if !slices.Contains(out, final) {
				out = append(out, final)
			}
		} else {
			unnamed = append(unnamed, t)
		}
	}
	for range unnamed { // each takes a file that just appeared and isn't claimed yet
		if i := slices.IndexFunc(fresh, func(f string) bool { return !slices.Contains(out, f) }); i >= 0 {
			out = append(out, fresh[i])
		}
	}
	d.files = map[string]bool{}
	for _, n := range names {
		if isTempDownload(n) {
			if _, ok := d.temps[n]; !ok {
				d.temps[n] = now
			}
		} else {
			d.files[n] = true
		}
	}
	d.started = true
	return out
}
