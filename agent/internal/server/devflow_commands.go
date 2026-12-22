// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Run on PC with output (PROTOCOL 28.1): a command saved in THIS PC's config.json (`commands`) can be run from a
// paired device with its output streamed back. Only names from the config are accepted — never a program, an
// argument or any other text from the network. A command marked "output": true runs hidden with pipes; the others
// start visibly, as custom actions always did. While it runs, this PC's island shows "Running <name> for <device>"
// with Stop.

const (
	maxCmdOutput = 1 << 20 // output bytes passed on per run; the rest is dropped (the command keeps running)
	maxCmdJobs   = 4       // output commands running at once
	cmdTextType  = "text/plain; charset=utf-8"
	cmdWriteWait = 30 * time.Second // one chunk to a stalled viewer
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/commands/{name}/run", s.dev("", s.runCommand)) // commands, checked inside (prompt names it)
		s.mux.Handle("POST /api/devices/{id}/commands/{name}/run", s.localOnly(s.runDeviceCommand))
		s.mux.Handle("POST /api/commands/jobs/{job}/stop", s.dev("", s.stopCommand)) // only the device that started it
		s.mux.Handle("POST /api/devices/{id}/commands/jobs/{job}/stop", s.localOnly(s.stopDeviceCommand))
		s.cfg.Watch(s.commandsConfig)
	})
}

const jobHeader = "X-Orbit-Job" // the run's job id, for Stop

type cmdJob struct {
	id, label, viewer string
	viewerID          string // the device that started it ("" = this PC's dashboard)
	cmd               *exec.Cmd
	stopped           atomic.Bool
	cut               chan struct{} // closed when its viewer may no longer see it (commandsConfig)
	cutOnce           sync.Once
}

// commandsConfig ends the output of the commands a device runs when it is unpaired or re-paired, or loses "commands"
// (allow → ask or deny): its stream closes as if it had gone away (a command set to stop then stops).
func (s *Server) commandsConfig(old, new config.Config) {
	gone := map[string]bool{}
	for _, od := range old.Devices {
		nd, ok := new.Device(od.ID)
		p := auth.PermCommands
		if !ok || nd.TokenHash != od.TokenHash || od.Perms[p] != nd.Perms[p] && nd.Perms[p] != auth.Allow {
			gone[od.ID] = true
		}
	}
	if len(gone) == 0 {
		return
	}
	jobs := s.cmdJobs()
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	for _, j := range jobs.list {
		if j.viewerID != "" && gone[j.viewerID] {
			j.cutOnce.Do(func() { close(j.cut) })
			logf("command %s: output to %s ended (device unpaired or its permission changed)", j.id, j.viewer)
		}
	}
}

type cmdJobs struct {
	mu   sync.Mutex
	seq  int
	list map[string]*cmdJob
}

var cmdJobsOf sync.Map // *Server → *cmdJobs

func (s *Server) cmdJobs() *cmdJobs {
	v, _ := cmdJobsOf.LoadOrStore(s, &cmdJobs{list: map[string]*cmdJob{}})
	return v.(*cmdJobs)
}

// cmdLabel is what a command is called on screen.
func cmdLabel(c config.Command) string { return cmp.Or(strings.TrimSpace(c.Label), c.ID) }

// runCommand: POST /api/commands/{name}/run?stream=1 → text/plain, the output as it comes, then one last line
// {"exit":N} (or {"started":true} for a command without "output": true, which starts visibly as before).
func (s *Server) runCommand(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("stream") != "1" {
		writeErr(w, http.StatusBadRequest, "stream=1 is required")
		return
	}
	p := peerOf(r)
	if !p.Local && !auth.IsPC(p.Kind) { // PC ↔ PC (Tailscale, or the pinned home network) or the dashboard only (PROTOCOL 28): no phones or Bluetooth
		writeErr(w, http.StatusForbidden, "only paired PCs can run commands with output")
		return
	}
	cmd, found := s.cfg.Get().Command(r.PathValue("name"))
	if !found || cmd.ID == "" {
		writeErr(w, http.StatusNotFound, "no such command on "+s.cfg.Name())
		return
	}
	if !s.permit(w, r, auth.PermCommands, "Run “"+cleanLabel(cmdLabel(cmd), 60)+"” and send its output back") {
		return
	}
	viewer, viewerID := cmp.Or(cleanLabel(p.Name, 48), "a device"), p.DeviceID
	if p.Local {
		viewer, viewerID = s.cfg.Name(), ""
	}
	s.streamCommand(w, r, cmd, viewer, viewerID)
}

// streamCommand runs cmd for viewer and writes its output to w until it ends or the viewer goes away.
func (s *Server) streamCommand(w http.ResponseWriter, r *http.Request, cmd config.Command, viewer, viewerID string) {
	label := cmdLabel(cmd)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // the server's ReadTimeout would cancel the request context mid-run
	start := func() {
		h := w.Header()
		h.Set("Content-Type", cmdTextType)
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	}
	switch {
	case s.opt.Demo || s.opt.DryRun:
		start()
		fmt.Fprintf(w, "%s: %s would run here\n{\"exit\":0}\n", map[bool]string{true: "demo", false: "dry-run"}[s.opt.Demo], label)
		return
	case !cmd.Output: // as before: started visibly, nothing to stream
		if err := s.opt.Exec.Run(cmd.Run, cmd.Args); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't start "+label+": "+err.Error())
			return
		}
		logf("command %s started (visible)", cmd.ID)
		start()
		fmt.Fprintf(w, "Started %s on %s (its output stays there)\n{\"started\":true}\n", label, s.cfg.Name())
		return
	}

	jobs := s.cmdJobs()
	jobs.mu.Lock()
	if len(jobs.list) >= maxCmdJobs {
		jobs.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("%d commands are already running on %s", maxCmdJobs, s.cfg.Name()))
		return
	}
	jobs.seq++
	job := &cmdJob{id: fmt.Sprintf("cmd%d", jobs.seq), label: label, viewer: viewer, viewerID: viewerID, cmd: exec.Command(cmd.Run, cmd.Args...),
		cut: make(chan struct{})}
	jobs.list[job.id] = job
	jobs.mu.Unlock()

	out := &cmdStream{w: w, rc: rc}
	c := job.cmd
	c.Stdout, c.Stderr = out, out
	c.WaitDelay = 2 * time.Second // children still holding the pipe don't keep Wait (and the card) forever
	hideCmd(c)
	out.mu.Lock() // its first output waits for the headers
	if err := c.Start(); err != nil {
		out.mu.Unlock()
		jobs.mu.Lock()
		delete(jobs.list, job.id)
		jobs.mu.Unlock()
		writeErr(w, http.StatusInternalServerError, "couldn't start "+label+": "+err.Error())
		return
	}
	logf("command %s running with output", cmd.ID)
	w.Header().Set(jobHeader, job.id)
	start()
	rc.Flush()
	out.mu.Unlock()
	s.ShowCard(platform.IslandCard{ID: job.id, Kind: "job", Icon: "terminal", Title: "Running " + label,
		Text: "for " + viewer, Accent: "live", Buttons: []platform.IslandButton{{ID: "stop", Label: "Stop"}}},
		func(b string) {
			if b == "stop" {
				job.stop()
			}
		})
	done := make(chan int, 1)
	go func() {
		err := c.Wait()
		code := 0
		if c.ProcessState != nil {
			code = c.ProcessState.ExitCode()
		} else if err != nil {
			code = -1
		}
		jobs.mu.Lock()
		delete(jobs.list, job.id)
		jobs.mu.Unlock()
		s.HideCard(job.id)
		logf("command %s ended: exit %d", cmd.ID, code)
		done <- code
	}()
	select {
	case code := <-done:
		out.end(code, job.stopped.Load())
	case <-r.Context().Done():
		out.detach() // the viewer went away: its output goes nowhere from now on
		if cmd.KillOnClose {
			job.stop()
		}
	case <-job.cut: // the viewer was unpaired or lost "commands": as if it went away
		out.detach()
		if cmd.KillOnClose {
			job.stop()
		}
	}
}

func (j *cmdJob) stop() {
	j.stopped.Store(true)
	if err := killTree(j.cmd); err != nil {
		logf("command stop: %v", err)
	}
}

// cmdStream passes a command's output to the viewer: chunks as they come (stdout and stderr together), at most
// maxCmdOutput bytes, nothing once the viewer is gone.
type cmdStream struct {
	mu       sync.Mutex
	w        io.Writer
	rc       *http.ResponseController
	n        int
	gone     bool
	lastNL   bool
	cut      bool
	anything bool
}

func (o *cmdStream) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.gone || o.cut {
		return len(p), nil
	}
	b := p
	if left := maxCmdOutput - o.n; len(b) > left {
		b = b[:left]
	}
	if len(b) > 0 {
		o.write(b)
	}
	if len(b) < len(p) && !o.gone {
		o.cut = true
		o.write([]byte(nlIf(!o.lastNL) + "[Orbithread: output stopped at 1 MB; the command keeps running]\n"))
	}
	return len(p), nil
}

// write sends b on (mu held); a viewer that can't take it in cmdWriteWait is treated as gone.
func (o *cmdStream) write(b []byte) {
	o.rc.SetWriteDeadline(time.Now().Add(cmdWriteWait))
	if _, err := o.w.Write(b); err != nil || o.rc.Flush() != nil {
		o.gone = true
		return
	}
	o.n += len(b)
	o.anything = true
	o.lastNL = b[len(b)-1] == '\n'
}

func (o *cmdStream) detach() {
	o.mu.Lock()
	o.gone = true
	o.mu.Unlock()
}

// end writes the final line {"exit":N} (plus "stopped" when Stop or the viewer ended it).
func (o *cmdStream) end(code int, stopped bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.gone {
		return
	}
	res := map[string]any{"exit": code}
	if stopped {
		res["stopped"] = true
	}
	line, _ := json.Marshal(res)
	o.rc.SetWriteDeadline(time.Now().Add(cmdWriteWait))
	o.w.Write(append([]byte(nlIf(o.anything && !o.lastNL)), append(line, '\n')...))
	o.rc.Flush()
}

func nlIf(b bool) string {
	if b {
		return "\n"
	}
	return ""
}

// runDeviceCommand: POST /api/devices/{id}/commands/{name}/run (dashboard) — this PC's own command here, another
// PC's through that agent (as this PC), relayed chunk by chunk.
func (s *Server) runDeviceCommand(w http.ResponseWriter, r *http.Request) {
	dev, found := s.reg.Device(r.PathValue("id"))
	name := r.PathValue("name")
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case dev.Source == "self":
		cmd, ok := s.cfg.Get().Command(name)
		if !ok || cmd.ID == "" {
			writeErr(w, http.StatusNotFound, "no such command on "+s.cfg.Name())
			return
		}
		s.streamCommand(w, r, cmd, s.cfg.Name(), "")
		return
	case !dev.Agent:
		writeErr(w, http.StatusBadRequest, "device cannot run this action")
		return
	case dev.Host == "":
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	timer := time.AfterFunc(consentWait+5*time.Second, cancel) // until its answer starts: it may be asking first
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		agentURL(dev, "/api/commands/"+url.PathEscape(name)+"/run", url.Values{"stream": {"1"}}), nil)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
		return
	}
	defer resp.Body.Close()
	if !timer.Stop() {
		writeErr(w, http.StatusGatewayTimeout, dev.Name+" didn't answer in time")
		return
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		writeErr(w, http.StatusBadGateway, "this PC isn't paired with "+dev.Name+" — pair them first")
		return
	case http.StatusMethodNotAllowed:
		writeErr(w, http.StatusNotImplemented, "Update Orbithread on "+dev.Name+" to run commands with output")
		return
	default:
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if no, ok := refusalOf(resp.StatusCode, b); ok {
			writeJSON(w, resp.StatusCode, no)
			return
		}
		json.Unmarshal(b, &e)
		if e.Error == "" && resp.StatusCode == http.StatusNotFound {
			e.Error = "Update Orbithread on " + dev.Name + " to run commands with output"
		}
		writeErr(w, resp.StatusCode, cmp.Or(cleanLabel(e.Error, 200), dev.Name+" refused"))
		return
	}
	h := w.Header()
	if j := resp.Header.Get(jobHeader); validJobID(j) {
		h.Set(jobHeader, j)
	}
	h.Set("Content-Type", cmdTextType) // never the other PC's type: it is shown as text only
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.Flush()
	buf := make([]byte, 32<<10)
	total := 0
	for total < maxCmdOutput+4096 { // its output limit plus the last line
		n, err := resp.Body.Read(buf)
		if n > 0 {
			total += n
			rc.SetWriteDeadline(time.Now().Add(cmdWriteWait))
			if _, werr := w.Write(buf[:n]); werr != nil || rc.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func validJobID(j string) bool {
	n, ok := strings.CutPrefix(j, "cmd")
	return ok && n != "" && len(n) < 10 && strings.Trim(n, "0123456789") == ""
}

// stopCommand: POST /api/commands/jobs/{job}/stop — Stop in the output sheet; only the device that started the run
// (or this PC's dashboard) may stop it.
func (s *Server) stopCommand(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	jobs := s.cmdJobs()
	jobs.mu.Lock()
	job := jobs.list[r.PathValue("job")]
	jobs.mu.Unlock()
	if job == nil || !p.Local && job.viewerID != p.DeviceID {
		writeErr(w, http.StatusNotFound, "that command isn't running")
		return
	}
	job.stop()
	ok(w)
}

// stopDeviceCommand: POST /api/devices/{id}/commands/jobs/{job}/stop (dashboard) — here, or on that PC as this PC.
func (s *Server) stopDeviceCommand(w http.ResponseWriter, r *http.Request) {
	dev, found := s.reg.Device(r.PathValue("id"))
	job := r.PathValue("job")
	switch {
	case !found || !validJobID(job):
		writeErr(w, http.StatusNotFound, "that command isn't running")
	case dev.Source == "self":
		s.stopCommand(w, r)
	case !dev.Agent || dev.Host == "":
		writeErr(w, http.StatusBadRequest, "device cannot run this action")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), proxyRequest)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/commands/jobs/"+job+"/stop", nil), nil)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		resp, err := s.opt.Client.Do(req)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
			return
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			writeErr(w, http.StatusNotFound, "that command isn't running")
			return
		}
		ok(w)
	}
}
