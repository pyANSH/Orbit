// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/runcmd"
)

// Agents' jobs on another paired PC (PROTOCOL 64): an AI agent on this computer has a test suite or a build run on a
// stronger one. It rides on the saved commands (PROTOCOL 57) and on heavy work's way between two PCs (PROTOCOL 61).
//
// What a job is: a command the person saved on the PC that runs it, with a project folder of their choice, and marked
// "Agents on your other computers can run this". The agent names it and nothing else: no text, no arguments, no
// folder and no environment go over. Code gets there by the project's own git remote ("Get the newest code first") or
// is there already; no files are sent.
//
// A start needs, on the PC that runs it: Commands on, the command's own switch, and the asking PC's "agent_jobs"
// permission (off for every device until the person allows it there; ask shows the prompt naming the command, each
// time). It comes over the home network or Tailscale only (workDevFor), and the asking side sends by the same two ways
// (workTransport), Tailscale's relays refused for the output too.
//
// A job is started once. When the connection fails the agent is told so; Orbit never runs it again by itself.
//
//	GET  /api/work/jobs                    the commands the caller may start, and how busy this computer is (jobsOffer)
//	POST /api/work/jobs/{id}               start one (no body is read) → runcmd.Run
//	GET  /api/work/jobs/runs/{run}         the run with its output so far, for the PC that started it only
//	POST /api/work/jobs/runs/{run}/stop
//
// and for the agents on this computer (its link's token, never an agent machine):
//
//	GET  /api/x/v1/jobs                    {"devices":[jobsPeer]}, the one to use first in front
//	POST /api/x/v1/jobs                    {"command","device"?,"wait"?} → jobView
//	GET  /api/x/v1/jobs/run?id=&wait=      jobView
//	POST /api/x/v1/jobs/stop?id=           jobView

const (
	jobsPath    = workPath + "/jobs"
	jobsRate    = 20               // starts a minute
	jobsMaxWait = 50 * time.Second // an answer waits this long at most for the job to end
)

// The parts tests replace.
var (
	jobsPoll = time.Second
	jobsLook = 8 * time.Second // one question to the other PC

	jobsStartWait = 3 * time.Minute // the person may be asked there first
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+jobsPath, s.workDevFor(auth.PermJobs, s.jobsList))
		s.mux.Handle("POST "+jobsPath+"/{id}", s.workDevFor(auth.PermJobs, s.jobsStart))
		s.mux.Handle("GET "+jobsPath+"/runs/{run}", s.workDevFor(auth.PermJobs, s.jobsRun))
		s.mux.Handle("POST "+jobsPath+"/runs/{run}/stop", s.workDevFor(auth.PermJobs, s.jobsStop))

		s.mux.Handle("GET /api/x/v1/jobs", s.linkAuth(s.linkJobs))
		s.mux.Handle("POST /api/x/v1/jobs", s.linkAuth(s.linkJobStart))
		s.mux.Handle("GET /api/x/v1/jobs/run", s.linkAuth(s.linkJobRun))
		s.mux.Handle("POST /api/x/v1/jobs/stop", s.linkAuth(s.linkJobStop))
	})
}

// ---- the PC that runs them -----------------------------------------------------------------------------------------

// jobsCommand is a saved command as an agent on another PC sees it. Never the text, the shell or the whole folder.
type jobsCommand struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"` // the folder's own name
	Pull    bool   `json:"pull,omitempty"`
	Limit   int    `json:"limit"` // seconds
	Running bool   `json:"running,omitempty"`
}

type jobsOffer struct {
	workOffer
	Commands []jobsCommand `json:"commands"`
}

func jobsProject(dir string) string {
	return cleanLabel(path.Base(strings.ReplaceAll(dir, `\`, "/")), 60)
}

// jobsPerm is the asking device's saved decision ("Everything on the home network" never raises it).
func (s *Server) jobsPerm(p *auth.Peer) auth.Decision {
	d, ok := s.cfg.Get().Device(p.DeviceID)
	if got := d.Perms[auth.PermJobs]; ok && d.Agent() && (got == auth.Allow || got == auth.Ask) {
		return got
	}
	return auth.Deny
}

func (s *Server) jobsList(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	perm := s.jobsPerm(p)
	if perm == auth.Deny {
		s.deny(w, p, auth.PermJobs)
		return
	}
	m := s.runs()
	o := jobsOffer{workOffer: s.workHere(), Commands: []jobsCommand{}}
	o.Allowed, o.Asks, o.Claude = true, perm == auth.Ask, false
	o.Jobs += m.Running()
	if why := s.workRest(); why != "" {
		o.Allowed, o.Why = false, why
	}
	for _, c := range s.cfg.Get().RunCommands.List {
		if !c.Agents {
			continue
		}
		last, _ := m.Last(c.ID)
		o.Commands = append(o.Commands, jobsCommand{ID: c.ID, Name: c.Name, Project: jobsProject(c.Dir), Pull: c.Pull, Limit: c.Timeout(),
			Running: last.State == runcmd.Running})
	}
	writeJSON(w, http.StatusOK, o)
}

// jobsStart starts a command for the asking PC's agents. 410 for one that isn't there or isn't for agents (the two
// look the same from outside).
func (s *Server) jobsStart(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	find := func() (c config.SavedCommand, perm auth.Decision, ok bool) {
		if perm = s.jobsPerm(p); perm == auth.Deny {
			s.deny(w, p, auth.PermJobs)
			return c, perm, false
		}
		if why := s.workRest(); why != "" {
			writeErr(w, http.StatusServiceUnavailable, why)
			return c, perm, false
		}
		c, ok = s.cfg.Get().RunCommands.Command(r.PathValue("id"))
		if !ok || !c.Agents || !s.featureOn("commands") {
			writeErr(w, http.StatusGone, "that command isn't on "+s.cfg.Name()+" any more")
			return c, perm, false
		}
		return c, perm, true
	}
	c, perm, ok := find()
	if !ok {
		return
	}
	if perm == auth.Ask {
		longTransfer(w)
		asked := c
		asker := *p
		asker.Perms = map[string]auth.Decision{auth.PermJobs: auth.Ask}
		if !s.allowed(&asker, auth.PermJobs, "Run “"+cleanLabel(c.Name, 60)+"” in "+jobsProject(c.Dir)) {
			logf("commands: “%s” (%s) asked for by an agent on %s: refused at this PC", c.Name, c.ID, p.Name)
			writeErr(w, http.StatusForbidden, "It wasn't allowed on "+s.cfg.Name()+".")
			return
		}
		if r.Context().Err() != nil { // the asking PC stopped waiting: it was told that nothing is known to run
			return
		}
		// what is allowed may have changed while this PC was asking
		if s.paused() {
			s.refusePaused(w)
			return
		}
		if c, _, ok = find(); !ok {
			return
		}
		if c != asked {
			writeErr(w, http.StatusConflict, "“"+c.Name+"” was changed there meanwhile. Start it again.")
			return
		}
	}
	s.startRun(w, c, "an agent on "+cmp.Or(cleanLabel(p.Name, 48), "a computer"), p.DeviceID)
}

func (s *Server) jobsRun(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	run, ok := s.runs().Get(r.PathValue("run"))
	if !ok || run.ByID != p.DeviceID || s.jobsPerm(p) == auth.Deny {
		writeErr(w, http.StatusGone, "that run isn't kept any more")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) jobsStop(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if s.jobsPerm(p) == auth.Deny || !s.runs().Stop(r.PathValue("run"), func(run runcmd.Run) bool { return run.ByID == p.DeviceID }) {
		writeErr(w, http.StatusGone, "that command isn't running")
		return
	}
	logf("commands: run %s stopped by an agent on %s", r.PathValue("run"), p.Name)
	ok(w)
}

// ---- the PC the agent is on ----------------------------------------------------------------------------------------

// jobsPeer is a paired PC as an agent here sees it.
type jobsPeer struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Ready    bool          `json:"ready"`
	Why      string        `json:"why,omitempty"` // … why not
	Asks     bool          `json:"asks,omitempty"`
	Cores    int           `json:"cores,omitempty"`
	CPU      float64       `json:"cpu"` // in use, 0..1 (-1: not known)
	MemFree  int64         `json:"memFree,omitempty"`
	Battery  *workPower    `json:"battery,omitempty"`
	Commands []jobsCommand `json:"commands"`

	offer workOffer
	rtt   time.Duration
}

// jobView is a job as the agent sees it. State is a run's state, or "lost": the PC can't be reached now (it may still
// be running), or "unknown": started or not, ended or not, nobody can say.
type jobView struct {
	ID     string `json:"id,omitempty"`
	Device string `json:"device"`
	Name   string `json:"name,omitempty"`
	State  string `json:"state"`
	Exit   int    `json:"exit"`
	Ms     int64  `json:"ms,omitempty"`
	Output string `json:"output,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
	Error  string `json:"error,omitempty"`
	Why    string `json:"why,omitempty"` // of lost and unknown
}

const (
	jobLost    = "lost"
	jobUnknown = "unknown"
)

func jobsWhy(err error) string {
	if e, ok := errors.AsType[workRefused](err); ok {
		if e.why == "module off" {
			return "Commands are off there (Settings → Features)"
		}
		return e.why
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errWorkSilent.Error()
	}
	if errors.Is(err, errWorkAddr) || errors.Is(err, errWorkRelay) || errors.Is(err, errWorkOff) {
		return err.Error()
	}
	return "it can't be reached" // the network's own words name addresses
}

// jobsPeers asks every paired PC what it runs for this one's agents, side by side: the one to use first in front.
func (s *Server) jobsPeers(ctx context.Context) []jobsPeer {
	devs := s.workPaired()
	out := make([]jobsPeer, len(devs))
	var wg sync.WaitGroup
	for i, d := range devs {
		wg.Go(func() {
			p := jobsPeer{ID: d.ID, Name: d.Name, CPU: -1, Commands: []jobsCommand{}}
			defer func() { out[i] = p }()
			if !workOnline(s, d.ID) {
				p.Why = "off or away"
				return
			}
			ctx, cancel := context.WithTimeout(ctx, jobsLook)
			defer cancel()
			var o jobsOffer
			t0 := time.Now()
			if err := s.workDo(ctx, http.MethodGet, d.ID, jobsPath, "", nil, 256<<10, &o); err != nil {
				p.Why = jobsWhy(err)
				return
			}
			p.rtt = max(time.Millisecond, time.Since(t0)-workLoadTook)
			p.offer = o.workOffer
			p.Asks, p.Cores, p.CPU, p.MemFree, p.Battery = o.Asks, o.Cores, o.CPU, o.MemFree, o.Battery
			if o.Commands != nil {
				p.Commands = o.Commands
			}
			switch {
			case !o.Allowed:
				p.Why = nonEmpty(o.Why, "it takes no work now")
			case len(p.Commands) == 0:
				p.Why = "no saved command there is marked for agents"
			default:
				p.Ready = true
			}
		})
	}
	wg.Wait()
	return s.jobsRanked(out)
}

// jobsRanked puts the strongest PC in front, as Automatic does for heavy work (work_rank.go): the person's order
// first, the ones they left out last and not ready, then the time a fixed amount of work would take there now. That is
// measured with the same speech model where every PC has one timed, else guessed from the number of cores.
func (s *Server) jobsRanked(devs []jobsPeer) []jobsPeer {
	c := s.cfg.Get().Voice.Work
	same, first := map[string]int{}, true // model → 1 on every ready PC so far
	for _, d := range devs {
		if !d.Ready {
			continue
		}
		has := map[string]int{}
		for _, m := range d.offer.Models {
			if m.Ms > 0 && (first || same[m.ID] > 0) {
				has[m.ID] = 1
			}
		}
		same, first = has, false
	}
	est := func(d jobsPeer) float64 {
		o := d.offer
		ms := 16000 / max(1, o.Cores)
		for _, m := range o.Models {
			if same[m.ID] > 0 {
				ms = m.Ms
				break
			}
		}
		o.Models = []workModel{{ID: "job", Ms: max(1, ms)}}
		return workEstimate(o, "job", false, 0)
	}
	type rank struct {
		off, place int
		est        float64
	}
	ranks := map[string]rank{}
	for i := range devs {
		d := &devs[i]
		if d.Ready && slices.Contains(c.Out, d.ID) {
			d.Why = "left out of Automatic here (Settings → Processing device): name it to use it"
		}
		k := rank{place: slices.Index(c.Order, d.ID), est: est(*d)}
		if k.place < 0 {
			k.place = len(c.Order)
		}
		switch {
		case !d.Ready:
			k.off = 3
		case slices.Contains(c.Out, d.ID):
			k.off = 2
		case k.est == 0:
			k.off, d.Why = 1, "low on battery or memory: name it to use it"
		}
		ranks[d.ID] = k
	}
	slices.SortStableFunc(devs, func(x, y jobsPeer) int {
		a, b := ranks[x.ID], ranks[y.ID]
		return cmp.Or(cmp.Compare(a.off, b.off), cmp.Compare(a.place, b.place), cmp.Compare(a.est, b.est))
	})
	return devs
}

// jobsHere: only an agent on this computer may use the others; an agent machine (PROTOCOL 46) may not.
func (s *Server) jobsHere(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case codingRemote(r):
		writeErr(w, http.StatusForbidden, "only agents on "+s.cfg.Name()+" itself can run jobs on its paired computers")
	case s.opt.Demo:
		writeErr(w, http.StatusForbidden, "not in the demo")
	case s.paused():
		s.refusePaused(w)
	default:
		return true
	}
	return false
}

func (s *Server) linkJobs(w http.ResponseWriter, r *http.Request) {
	if s.jobsHere(w, r) {
		writeJSON(w, http.StatusOK, map[string]any{"devices": s.jobsPeers(r.Context())})
	}
}

// jobsFind is the command an agent named, by id or by name, on device d.
func jobsFind(d jobsPeer, want string) (jobsCommand, bool) {
	for _, c := range d.Commands {
		if c.ID == want || strings.EqualFold(c.Name, want) {
			return c, true
		}
	}
	return jobsCommand{}, false
}

// linkJobStart starts a job on the computer the agent named; not named, on the Processing device chosen for agents'
// jobs (Settings → Processing device) when that is a paired computer that has the command, else on the strongest that
// has it. Only a computer that answered that it didn't start it is passed over for the next one. Agents' jobs kept on
// this computer by hand ("here") go to no other unless the agent names it.
func (s *Server) linkJobStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Command string `json:"command"`
		Device  string `json:"device"`
		Wait    int    `json:"wait"`
	}
	if !s.jobsHere(w, r) || !decode(w, r, &in) {
		return
	}
	in.Command, in.Device = strings.TrimSpace(in.Command), strings.TrimSpace(in.Device)
	if in.Command == "" {
		writeErr(w, http.StatusBadRequest, "command is required: a saved command's name or id")
		return
	}
	if !s.linkRate(w, r, "jobs", jobsRate) {
		return
	}
	longTransfer(w)
	pick := ""
	if work := s.cfg.Get().Voice.Work; in.Device == "" {
		if work.Jobs == config.WorkThis {
			writeErr(w, http.StatusConflict, "not started. The user keeps agents' jobs on "+s.cfg.Name()+
				" (Settings → Processing device): run it here yourself, or name a device they asked for")
			return
		}
		pick = work.Effective(config.WorkJobs)
	}
	devs := s.jobsPeers(r.Context())
	if i := slices.IndexFunc(devs, func(d jobsPeer) bool { return d.ID == pick }); pick != "" && i > 0 { // in front of the strongest
		d := devs[i]
		devs = slices.Insert(slices.Delete(devs, i, i+1), 0, d)
	}
	var try []jobsPeer
	var not []string
	named := false
	for _, d := range devs {
		if in.Device != "" && d.ID != in.Device && !strings.EqualFold(d.Name, in.Device) {
			continue
		}
		named = true
		if !d.Ready || in.Device == "" && d.ID != pick && d.Why != "" { // the chosen one also when Automatic wouldn't
			not = append(not, d.Name+": "+d.Why)
			continue
		}
		if _, ok := jobsFind(d, in.Command); !ok {
			not = append(not, d.Name+": it has no command “"+cleanLabel(in.Command, 60)+"” for agents")
			continue
		}
		try = append(try, d)
	}
	switch {
	case len(devs) == 0:
		writeErr(w, http.StatusConflict, "no computer is paired with "+s.cfg.Name())
		return
	case !named:
		writeErr(w, http.StatusConflict, "no paired computer is called “"+cleanLabel(in.Device, 60)+"”")
		return
	}
	for _, d := range try {
		c, _ := jobsFind(d, in.Command)
		ctx, cancel := context.WithTimeout(r.Context(), jobsStartWait)
		var run runcmd.Run
		err := s.workDo(ctx, http.MethodPost, d.ID, jobsPath+"/"+c.ID, "", []byte{}, 1<<20, &run)
		cancel()
		if e, ok := errors.AsType[workRefused](err); ok {
			not = append(not, d.Name+": "+jobsWhy(err))
			if e.code == http.StatusForbidden { // someone said no: that isn't for another PC to get round
				break
			}
			continue
		}
		if err != nil && jobsNotSent(err) {
			not = append(not, d.Name+": "+jobsWhy(err))
			continue
		}
		if err != nil { // sent, and no answer: it may be running
			logf("jobs: “%s” on %s: no answer to the start: %v", c.Name, d.Name, err)
			writeJSON(w, http.StatusOK, jobView{Device: d.Name, Name: c.Name, State: jobUnknown, Exit: -1,
				Why: "the connection to " + d.Name + " failed while it was started, so it may or may not be running there"})
			return
		}
		logf("jobs: an agent here started “%s” on %s, run %s", c.Name, d.Name, run.ID)
		s.linkJobAnswer(w, r, d.ID, run.ID, &run, in.Wait)
		return
	}
	writeErr(w, http.StatusConflict, "not started. "+strings.Join(not, "; "))
}

// jobsNotSent: the start never left this computer.
func jobsNotSent(err error) bool {
	if e, ok := errors.AsType[*net.OpError](err); ok && e.Op == "dial" {
		return true
	}
	return errors.Is(err, errWorkAddr) || errors.Is(err, errWorkRelay) || errors.Is(err, errWorkOff)
}

// jobRef reads a job's id: the run's, a dot, and the PC's. Nothing about a job is kept here, so an agent can ask about
// one after this Orbit restarted too.
func (s *Server) jobRef(w http.ResponseWriter, r *http.Request) (dev config.Device, run string, ok bool) {
	run, id, _ := strings.Cut(r.URL.Query().Get("id"), ".")
	if len(run) == 16 && strings.Trim(run, "0123456789abcdef") == "" {
		if d, found := s.cfg.Get().Device(id); found && d.Agent() {
			return d, run, true
		}
	}
	writeErr(w, http.StatusNotFound, "no such job")
	return dev, "", false
}

func (s *Server) linkJobRun(w http.ResponseWriter, r *http.Request) {
	if !s.jobsHere(w, r) {
		return
	}
	d, run, ok := s.jobRef(w, r)
	if !ok {
		return
	}
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	longTransfer(w)
	s.linkJobAnswer(w, r, d.ID, run, nil, wait)
}

func (s *Server) linkJobStop(w http.ResponseWriter, r *http.Request) {
	if !s.jobsHere(w, r) {
		return
	}
	d, run, ok := s.jobRef(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), jobsLook)
	err := s.workDo(ctx, http.MethodPost, d.ID, jobsPath+"/runs/"+run+"/stop", "", []byte{}, 0, nil)
	cancel()
	if _, refused := errors.AsType[workRefused](err); err != nil && !refused { // refused: it had ended, which the answer shows
		writeJSON(w, http.StatusOK, jobView{ID: run + "." + d.ID, Device: d.Name, State: jobLost, Exit: -1, Why: jobsWhy(err)})
		return
	}
	longTransfer(w)
	s.linkJobAnswer(w, r, d.ID, run, nil, 5)
}

// linkJobAnswer writes how run on device id is: once it ended, or after wait seconds.
func (s *Server) linkJobAnswer(w http.ResponseWriter, r *http.Request, id, run string, now *runcmd.Run, wait int) {
	d, _ := s.cfg.Get().Device(id)
	v := jobView{ID: run + "." + id, Device: d.Name, Exit: -1}
	end := time.Now().Add(min(time.Duration(max(0, wait))*time.Second, jobsMaxWait))
	misses := 0
	for {
		if now == nil {
			var got runcmd.Run
			ctx, cancel := context.WithTimeout(r.Context(), jobsLook)
			err := s.workDo(ctx, http.MethodGet, id, jobsPath+"/runs/"+run, "", nil, 1<<20, &got)
			cancel()
			if r.Context().Err() != nil {
				return // the agent went away
			}
			e, refused := errors.AsType[workRefused](err)
			switch {
			case err == nil:
				now, misses = &got, 0
			case refused && e.code == http.StatusGone:
				v.State, v.Why = jobUnknown, d.Name+" doesn't know this job any more (Orbithread restarted there, or it is an old one), so how it ended isn't known"
			case refused:
				v.State, v.Why = jobUnknown, jobsWhy(err)
			default:
				if misses++; misses >= workMisses || !time.Now().Before(end) {
					v.State, v.Why = jobLost, jobsWhy(err)
				}
			}
			if v.State != "" {
				writeJSON(w, http.StatusOK, v)
				return
			}
		}
		if now != nil && (now.State != runcmd.Running || !time.Now().Before(end)) {
			v.Name, v.State, v.Exit, v.Ms, v.Output, v.Cut, v.Error = now.Name, now.State, now.Exit, now.Ms, now.Output, now.Cut, now.Error
			writeJSON(w, http.StatusOK, v)
			return
		}
		now = nil
		select {
		case <-r.Context().Done():
			return
		case <-time.After(jobsPoll):
		}
	}
}
