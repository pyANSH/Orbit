// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/runcmd"
)

// Commands (PROTOCOL 57): commands the person saved on this PC, started from a phone they allowed.
//
// Who may do what:
//   - Saving, changing, ordering and deleting a command, and turning the feature on, are this PC's own dashboard only
//     (localOnly: loopback with the dashboard's session). No device token reaches those routes, over any listener, and
//     neither do the agent tools or an agent's hook.
//   - A paired phone may ask for the list (names, icons, last result: never the text), start a command by its id, read
//     the run it started and stop a run. It sends nothing else: no text, no arguments, no folder, no environment.
//   - A start needs all of: the feature on (off until the person turns it on here), the command's own "Phones can run
//     this" switch, and the phone's own "run_saved" permission as it is saved here (deny refuses, ask shows this PC's
//     consent prompt naming the command, allow runs). "Everything on the home network" never turns an ask into an
//     allow for this.
//
// Every start and end is logged with who asked; the text and the output never are.

const (
	runLocalPath  = "/api/savedcommands" // this PC's dashboard
	runDevicePath = "/api/run"           // paired phones; the feature's switch gates this prefix (features.go)
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+runLocalPath, s.localOnly(s.savedCommands))
		s.mux.Handle("GET "+runLocalPath+"/shells", s.localOnly(s.savedShells))
		s.mux.Handle("PUT "+runLocalPath+"/on", s.localOnly(s.savedOn))
		s.mux.Handle("PUT "+runLocalPath+"/order", s.localOnly(s.savedOrder))
		s.mux.Handle("POST "+runLocalPath, s.localOnly(s.savedCreate))
		s.mux.Handle("PUT "+runLocalPath+"/{id}", s.localOnly(s.savedUpdate))
		s.mux.Handle("DELETE "+runLocalPath+"/{id}", s.localOnly(s.savedDelete))
		s.mux.Handle("POST "+runLocalPath+"/{id}/run", s.localOnly(s.savedTest))
		s.mux.Handle("GET "+runLocalPath+"/runs/{run}", s.localOnly(s.savedRun))
		s.mux.Handle("POST "+runLocalPath+"/runs/{run}/stop", s.localOnly(s.savedStop))

		s.mux.Handle("GET "+runDevicePath+"/commands", s.devSoft(auth.PermRunSaved, s.phoneCommands))
		s.mux.Handle("POST "+runDevicePath+"/commands/{id}", s.dev("", s.phoneRun)) // its permission is checked inside: the prompt names the command
		s.mux.Handle("GET "+runDevicePath+"/runs/{run}", s.dev("", s.phoneRunState))
		s.mux.Handle("POST "+runDevicePath+"/runs/{run}/stop", s.dev("", s.phoneStop))
		s.cfg.Watch(s.runCommandsConfig)
	})
}

var runManagers sync.Map // *Server → *runcmd.Manager

// runs is this server's saved-command runs.
func (s *Server) runs() *runcmd.Manager {
	if v, ok := runManagers.Load(s); ok {
		return v.(*runcmd.Manager)
	}
	m := &runcmd.Manager{Start: s.opt.RunCommand, OnEnd: s.runEnded}
	if s.opt.Demo || s.opt.DryRun { // nothing is started in a demo or a dry run
		m.Start = func(c config.SavedCommand, out io.Writer) (runcmd.Proc, error) {
			fmt.Fprintf(out, "%s: “%s” would run here\n", map[bool]string{true: "demo", false: "dry run"}[s.opt.Demo], c.Name)
			return donePretend{}, nil
		}
	}
	v, _ := runManagers.LoadOrStore(s, m)
	return v.(*runcmd.Manager)
}

type donePretend struct{}

func (donePretend) Wait() int { return 0 }
func (donePretend) Kill()     {}

// runEnded logs a run's end and takes its card off the island. Never the output, never the text.
func (s *Server) runEnded(r runcmd.Run) {
	s.HideCard(runCardID(r.ID))
	switch {
	case r.Error != "":
		logf("commands: “%s” (%s) couldn't start for %s: %s", r.Name, r.Command, r.By, r.Error)
	default:
		logf("commands: “%s” (%s) started by %s ended: %s, exit %d, %d ms", r.Name, r.Command, r.By, r.State, r.Exit, r.Ms)
	}
}

func runCardID(run string) string { return "run-" + run }

// runCommandsConfig stops what should no longer run: everything when the feature is turned off, a device's runs when
// it is unpaired, re-paired or denied, a command's runs when it is deleted or no longer for phones (a computer's: for agents).
func (s *Server) runCommandsConfig(old, new config.Config) {
	if _, ok := runManagers.Load(s); !ok {
		return // nothing ever ran
	}
	m := s.runs()
	if old.RunCommands.On && !new.RunCommands.On {
		m.StopWhere(func(runcmd.Run) bool { return true })
		return
	}
	gone := map[string]bool{}
	for _, od := range old.Devices {
		nd, ok := new.Device(od.ID)
		perm := auth.PermRunSaved
		if od.Agent() { // its agents' jobs (work_jobs.go)
			perm = auth.PermJobs
		}
		if !ok || nd.TokenHash != od.TokenHash || nd.Perms[perm] == auth.Deny {
			gone[od.ID] = true
		}
	}
	m.StopWhere(func(r runcmd.Run) bool {
		if r.ByID == "" {
			return false
		}
		c, ok := new.RunCommands.Command(r.Command)
		may := c.Phones
		if d, found := new.Device(r.ByID); found && d.Agent() {
			may = c.Agents
		}
		return gone[r.ByID] || !ok || !may
	})
	for _, oc := range old.RunCommands.List {
		if _, ok := new.RunCommands.Command(oc.ID); !ok {
			m.Forget(oc.ID)
		}
	}
}

// ---- this PC's dashboard -------------------------------------------------------------------------------------

// savedView is a saved command as this PC's dashboard sees it: all of it, with its last run (without output).
type savedView struct {
	config.SavedCommand
	TimeoutSec int         `json:"timeoutSec"` // always the limit in force
	Running    bool        `json:"running"`
	Last       *runcmd.Run `json:"last,omitempty"`
}

type savedList struct {
	On       bool        `json:"on"`
	Warned   bool        `json:"warned"`
	Commands []savedView `json:"commands"`
	// Shells this computer can run a command in, and the limits the editor shows.
	Shells     []string `json:"shells"`
	OS         string   `json:"os"`
	MaxText    int      `json:"maxText"`
	MaxName    int      `json:"maxName"`
	MaxCount   int      `json:"maxCount"`
	MaxTimeout int      `json:"maxTimeout"`
	// Allowed are the paired phones that may start commands now ("allow"), and Asking those this PC asks about first.
	Allowed []string `json:"allowed"`
	Asking  []string `json:"asking"`
	// The paired computers whose AI agents may start the ones marked for agents (PROTOCOL 64), likewise.
	AllowedPCs []string `json:"allowedPCs"`
	AskingPCs  []string `json:"askingPCs"`
}

var runShells = runcmd.Shells // a variable for tests

func (s *Server) savedListNow() savedList {
	c := s.cfg.Get()
	m := s.runs()
	out := savedList{On: c.RunCommands.On, Warned: c.RunCommands.Warned, Commands: []savedView{}, Shells: runShells(),
		OS: runtime.GOOS, MaxText: config.MaxRunText, MaxName: config.MaxRunName, MaxCount: config.MaxRunCommands,
		MaxTimeout: config.MaxRunTimeout, Allowed: []string{}, Asking: []string{},
		AllowedPCs: []string{}, AskingPCs: []string{}}
	for _, sc := range c.RunCommands.List {
		v := savedView{SavedCommand: sc, TimeoutSec: sc.Timeout()}
		if last, ok := m.Last(sc.ID); ok {
			v.Last, v.Running = &last, last.State == runcmd.Running
		}
		out.Commands = append(out.Commands, v)
	}
	for _, d := range c.Devices {
		if d.Agent() {
			switch d.Perms[auth.PermJobs] {
			case auth.Allow:
				out.AllowedPCs = append(out.AllowedPCs, d.Name)
			case auth.Ask:
				out.AskingPCs = append(out.AskingPCs, d.Name)
			}
			continue
		}
		switch d.Perms[auth.PermRunSaved] {
		case auth.Allow:
			out.Allowed = append(out.Allowed, d.Name)
		case auth.Ask:
			out.Asking = append(out.Asking, d.Name)
		}
	}
	return out
}

// savedCommands: GET /api/savedcommands (local) → the feature's switch, every saved command and what this computer
// can run them in.
func (s *Server) savedCommands(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.savedListNow())
}

var wslDistrosForRun = claudecode.WSLDistros // a variable for tests

// savedShells: GET /api/savedcommands/shells (local) → {"shells":[…],"distros":[{"name","default"}]}: the WSL
// distributions installed here, for the picker (asked of wsl.exe, so only when the editor opens).
func (s *Server) savedShells(w http.ResponseWriter, r *http.Request) {
	type distro struct {
		Name    string `json:"name"`
		Default bool   `json:"default"`
	}
	shells := runShells()
	distros := []distro{}
	if slices.Contains(shells, config.ShellWSL) && !s.opt.Demo {
		list, _ := wslDistrosForRun()
		for _, d := range list {
			distros = append(distros, distro{Name: d.Name, Default: d.Default})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"shells": shells, "distros": distros})
}

// savedOn: PUT /api/savedcommands/on {"on":bool,"understood":bool} (local). Turning it on the first time needs
// "understood": the person read that anyone holding an allowed phone can run these commands here.
func (s *Server) savedOn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On         *bool `json:"on"`
		Understood bool  `json:"understood"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	}
	if *in.On && !in.Understood && !s.cfg.Get().RunCommands.Warned {
		writeErr(w, http.StatusConflict, "Read what turning this on means first.")
		return
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		c.RunCommands.On = *in.On
		c.RunCommands.Warned = c.RunCommands.Warned || *in.On
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	logf("commands: turned %s on this PC", map[bool]string{true: "on", false: "off"}[*in.On])
	writeJSON(w, http.StatusOK, s.savedListNow())
}

// savedIn is what the editor sends for one command. An id is kept only when it is new here (undoing a delete puts
// the command back under the id the phones know).
type savedIn struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	Text       string `json:"text"`
	Shell      string `json:"shell"`
	Distro     string `json:"distro"`
	Dir        string `json:"dir"`
	TimeoutSec int    `json:"timeoutSec"`
	Phones     bool   `json:"phones"`
	OneTap     bool   `json:"oneTap"`
	Several    bool   `json:"several"`
	Agents     bool   `json:"agents"`
	Pull       bool   `json:"pull"`
	At         *int   `json:"at"` // where in the list a new one goes (the end when absent)
}

func (in savedIn) command(id string) (config.SavedCommand, error) {
	c := config.SavedCommand{ID: id, Name: strings.TrimSpace(in.Name), Icon: in.Icon, Text: in.Text, Shell: in.Shell,
		Distro: strings.TrimSpace(in.Distro), Dir: strings.TrimSpace(in.Dir), TimeoutSec: in.TimeoutSec,
		Phones: in.Phones, OneTap: in.OneTap, Several: in.Several, Agents: in.Agents, Pull: in.Pull}
	if c.Shell != config.ShellWSL {
		c.Distro = ""
	}
	if err := c.Valid(); err != nil {
		return c, err
	}
	if !slices.Contains(config.ShellsFor(runtime.GOOS), c.Shell) {
		return c, errors.New("This computer can't run that kind of command.")
	}
	return c, nil
}

// savedCreate: POST /api/savedcommands (local) → the list. Orbit makes the id.
func (s *Server) savedCreate(w http.ResponseWriter, r *http.Request) {
	var in savedIn
	if !decode(w, r, &in) {
		return
	}
	id := "c" + config.RandomHex(4)
	if in.ID != "" {
		if !config.ValidRunID(in.ID) {
			writeErr(w, http.StatusBadRequest, "that id can't be used")
			return
		}
		id = in.ID
	}
	c, err := in.command(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	code, msg := http.StatusOK, ""
	_, err = s.cfg.Update(func(cfg *config.Config) error {
		list := cfg.RunCommands.List
		if _, taken := cfg.RunCommands.Command(c.ID); taken {
			code, msg = http.StatusConflict, "a command with that id is saved already"
			return errors.New(msg)
		}
		if len(list) >= config.MaxRunCommands {
			code, msg = http.StatusBadRequest, fmt.Sprintf("Orbithread keeps %d commands at most. Delete one first.", config.MaxRunCommands)
			return errors.New(msg)
		}
		at := len(list)
		if in.At != nil && *in.At >= 0 && *in.At < at {
			at = *in.At
		}
		cfg.RunCommands.List = slices.Insert(slices.Clone(list), at, c)
		return nil
	})
	if s.savedFailed(w, err, code, msg) {
		return
	}
	logf("commands: “%s” (%s) saved", c.Name, c.ID)
	writeJSON(w, http.StatusOK, s.savedListNow())
}

func (s *Server) savedFailed(w http.ResponseWriter, err error, code int, msg string) bool {
	switch {
	case err == nil:
		return false
	case msg != "":
		writeErr(w, code, msg)
	default:
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
	}
	return true
}

// savedUpdate: PUT /api/savedcommands/{id} (local) → the list. The whole command is replaced.
func (s *Server) savedUpdate(w http.ResponseWriter, r *http.Request) {
	var in savedIn
	if !decode(w, r, &in) {
		return
	}
	c, err := in.command(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	code, msg := http.StatusOK, ""
	_, err = s.cfg.Update(func(cfg *config.Config) error {
		list := slices.Clone(cfg.RunCommands.List)
		i := slices.IndexFunc(list, func(x config.SavedCommand) bool { return x.ID == c.ID })
		if i < 0 {
			code, msg = http.StatusNotFound, "that command isn't saved here any more"
			return errors.New(msg)
		}
		list[i] = c
		cfg.RunCommands.List = list
		return nil
	})
	if s.savedFailed(w, err, code, msg) {
		return
	}
	logf("commands: “%s” (%s) changed", c.Name, c.ID)
	writeJSON(w, http.StatusOK, s.savedListNow())
}

// savedDelete: DELETE /api/savedcommands/{id} (local) → the list. A run of it is stopped.
func (s *Server) savedDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	found := false
	_, err := s.cfg.Update(func(cfg *config.Config) error {
		n := len(cfg.RunCommands.List)
		cfg.RunCommands.List = slices.DeleteFunc(slices.Clone(cfg.RunCommands.List), func(x config.SavedCommand) bool { return x.ID == id })
		found = len(cfg.RunCommands.List) != n
		return nil
	})
	if s.savedFailed(w, err, 0, "") {
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "that command isn't saved here any more")
		return
	}
	s.runs().Forget(id)
	logf("commands: %s deleted", id)
	writeJSON(w, http.StatusOK, s.savedListNow())
}

// savedOrder: PUT /api/savedcommands/order {"ids":[…]} (local) → the list, in that order (ids it doesn't name keep
// their order after the named ones).
func (s *Server) savedOrder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.IDs) > config.MaxRunCommands {
		writeErr(w, http.StatusBadRequest, "too many ids")
		return
	}
	_, err := s.cfg.Update(func(cfg *config.Config) error {
		list := slices.Clone(cfg.RunCommands.List)
		pos := func(id string) int {
			if i := slices.Index(in.IDs, id); i >= 0 {
				return i
			}
			return len(in.IDs)
		}
		slices.SortStableFunc(list, func(a, b config.SavedCommand) int { return cmp.Compare(pos(a.ID), pos(b.ID)) })
		cfg.RunCommands.List = list
		return nil
	})
	if s.savedFailed(w, err, 0, "") {
		return
	}
	writeJSON(w, http.StatusOK, s.savedListNow())
}

// savedTest: POST /api/savedcommands/{id}/run (local) → the run. "Test run" on this PC: it works with the feature
// off too, since the person at the PC could run the same text in a terminal.
func (s *Server) savedTest(w http.ResponseWriter, r *http.Request) {
	c, ok := s.cfg.Get().RunCommands.Command(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "that command isn't saved here any more")
		return
	}
	s.startRun(w, c, s.cfg.Name(), "")
}

// startRun starts c and answers with the run, or says why it didn't start.
func (s *Server) startRun(w http.ResponseWriter, c config.SavedCommand, by, byID string) {
	run, err := s.runs().Run(c, by, byID)
	switch {
	case errors.Is(err, runcmd.ErrBusy):
		writeErr(w, http.StatusConflict, "“"+c.Name+"” is still running.")
		return
	case errors.Is(err, runcmd.ErrFull):
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("%d commands are running on %s already. Try again when one has ended.", runcmd.MaxRunning, s.cfg.Name()))
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if run.State == runcmd.Running {
		logf("commands: “%s” (%s) started by %s, run %s", c.Name, c.ID, by, run.ID)
		if byID != "" { // someone not at this PC started it: show it here, with Stop
			id := run.ID
			s.ShowCard(platform.IslandCard{ID: runCardID(id), Kind: "job", Icon: "terminal", Title: "Running " + cleanLabel(c.Name, 40),
				Text: "for " + by, Accent: "live", Buttons: []platform.IslandButton{{ID: "stop", Label: "Stop"}}},
				func(b string) {
					if b == "stop" {
						s.runs().Stop(id, nil)
					}
				})
			if got, ok := s.runs().Get(id); ok && got.State != runcmd.Running { // it ended before its card showed
				s.HideCard(runCardID(id))
			}
		}
	}
	writeJSON(w, http.StatusOK, run)
}

// savedRun: GET /api/savedcommands/runs/{run} (local) → the run with its output so far.
func (s *Server) savedRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runs().Get(r.PathValue("run"))
	if !ok {
		writeErr(w, http.StatusNotFound, "that run isn't kept any more")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// savedStop: POST /api/savedcommands/runs/{run}/stop (local).
func (s *Server) savedStop(w http.ResponseWriter, r *http.Request) {
	if !s.runs().Stop(r.PathValue("run"), nil) {
		writeErr(w, http.StatusNotFound, "that command isn't running")
		return
	}
	ok(w)
}

// ---- paired phones -------------------------------------------------------------------------------------------

// phoneCommand is a saved command as a phone sees it: what to draw and its last result. Never the text, the shell or
// the folder.
type phoneCommand struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Icon    string    `json:"icon,omitempty"`
	OneTap  bool      `json:"oneTap,omitempty"`
	Running bool      `json:"running,omitempty"`
	Last    *phoneRun `json:"last,omitempty"`
}

// phoneRun is a run's result without its output.
type phoneRun struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Exit      int    `json:"exit"`
	Ms        int64  `json:"ms"`
	StartedAt string `json:"startedAt"`
	Mine      bool   `json:"mine,omitempty"` // this phone started it: it may read its output
}

// runPeer checks who is asking on a phone route: phones only (a PC has its own keyboard), and their "run_saved"
// permission as it is saved here, which "Everything on the home network" doesn't raise. It writes the refusal.
func (s *Server) runPeer(w http.ResponseWriter, r *http.Request) (*auth.Peer, auth.Decision, bool) {
	p := peerOf(r)
	if p.Local {
		return p, auth.Allow, true
	}
	if auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only paired phones can run saved commands")
		return nil, auth.Deny, false
	}
	d, found := s.cfg.Get().Device(p.DeviceID)
	saved := d.Perms[auth.PermRunSaved]
	if !found || saved != auth.Allow && saved != auth.Ask {
		writeErr(w, http.StatusForbidden, permMessage(p, auth.PermRunSaved))
		return nil, auth.Deny, false
	}
	return p, saved, true
}

// phoneCommands: GET /api/run/commands (a paired phone whose permission isn't deny) → {"commands":[…],"ask":bool}:
// the commands marked "Phones can run this", in the PC's order. ask: this PC asks at its screen before each run.
func (s *Server) phoneCommands(w http.ResponseWriter, r *http.Request) {
	p, perm, allowed := s.runPeer(w, r)
	if !allowed {
		return
	}
	m := s.runs()
	out := []phoneCommand{}
	for _, c := range s.cfg.Get().RunCommands.List {
		if !c.Phones && !p.Local {
			continue
		}
		v := phoneCommand{ID: c.ID, Name: c.Name, Icon: c.Icon, OneTap: c.OneTap}
		if last, ok := m.Last(c.ID); ok {
			v.Running = last.State == runcmd.Running
			v.Last = &phoneRun{ID: last.ID, State: last.State, Exit: last.Exit, Ms: last.Ms,
				StartedAt: last.StartedAt.Format("2006-01-02T15:04:05Z"), Mine: last.ByID == p.DeviceID && !p.Local}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": out, "ask": perm == auth.Ask})
}

// phoneRun: POST /api/run/commands/{id} (a paired phone; no body is read) → the run. 404 for a command that isn't
// there or isn't for phones (the two look the same from outside), 403 when the phone isn't allowed or the person at
// the PC said no, 409 while it runs already, 429 when too many run.
func (s *Server) phoneRun(w http.ResponseWriter, r *http.Request) {
	p, perm, allowed := s.runPeer(w, r)
	if !allowed {
		return
	}
	c, found := s.cfg.Get().RunCommands.Command(r.PathValue("id"))
	if !found || !c.Phones && !p.Local {
		writeErr(w, http.StatusNotFound, "that command isn't on "+s.cfg.Name()+" any more")
		return
	}
	if perm == auth.Ask {
		asker := *p // the saved decision, not one the home network raised
		asker.Perms = map[string]auth.Decision{auth.PermRunSaved: auth.Ask}
		if !s.allowed(&asker, auth.PermRunSaved, "Run “"+cleanLabel(c.Name, 60)+"”") {
			logf("commands: “%s” (%s) asked for by %s: refused at this PC", c.Name, c.ID, p.Name)
			writeErr(w, http.StatusForbidden, "It wasn't allowed on "+s.cfg.Name()+".")
			return
		}
		// what is allowed may have changed while this PC was asking: the phone unpaired or denied, Orbit paused …
		if p, _, allowed = s.runPeer(w, r); !allowed {
			return
		}
		if s.paused() {
			s.refusePaused(w)
			return
		}
		// … and so may the list
		if c, found = s.cfg.Get().RunCommands.Command(c.ID); !found || !c.Phones || !s.featureOn("commands") {
			writeErr(w, http.StatusNotFound, "that command isn't on "+s.cfg.Name()+" any more")
			return
		}
	}
	by, byID := cmp.Or(cleanLabel(p.Name, 48), "a device"), p.DeviceID
	if p.Local {
		by, byID = s.cfg.Name(), ""
	}
	s.startRun(w, c, by, byID)
}

// phoneRunState: GET /api/run/runs/{run} → the run with its output so far, for the phone that started it only.
func (s *Server) phoneRunState(w http.ResponseWriter, r *http.Request) {
	p, _, allowed := s.runPeer(w, r)
	if !allowed {
		return
	}
	run, ok := s.runs().Get(r.PathValue("run"))
	if !ok || !p.Local && run.ByID != p.DeviceID {
		writeErr(w, http.StatusNotFound, "that run isn't kept any more")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// phoneStop: POST /api/run/runs/{run}/stop → {"ok"}. The phone that started the run may stop it, and so may a phone
// that is allowed (not ask) to start that command.
func (s *Server) phoneStop(w http.ResponseWriter, r *http.Request) {
	p, perm, allowed := s.runPeer(w, r)
	if !allowed {
		return
	}
	cfg := s.cfg.Get()
	may := func(run runcmd.Run) bool {
		if p.Local || run.ByID == p.DeviceID {
			return true
		}
		c, found := cfg.RunCommands.Command(run.Command)
		return found && c.Phones && perm == auth.Allow
	}
	if !s.runs().Stop(r.PathValue("run"), may) {
		writeErr(w, http.StatusNotFound, "that command isn't running")
		return
	}
	logf("commands: run %s stopped by %s", r.PathValue("run"), p.Name)
	ok(w)
}
