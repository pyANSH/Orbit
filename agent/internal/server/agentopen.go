// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// "Open in T3 Code" (PROTOCOL 42.6): an agent message (or a live session) remembers the app the agent runs in and its
// chat, as ids only ({kind, env, thread}). The agent never sends a link: this PC builds it from openKinds, its own
// table, so a message or a notification can't make it open any other address. The dashboard, the island, the toast
// and paired phones ask this PC to open it (POST /api/agent/messages/{id}/open): the screen is woken and the app's
// own link goes to the system (ShellExecute, open, xdg-open). A locked PC isn't unlocked: the app is there after the
// user signs in. On Windows with the agent in WSL, the Windows Orbit opens it (T3 Code's desktop app runs there).

// AgentOpen is a message's "open" (model.AgentOpen): what the agent sent (kind, env, thread), and what this PC adds
// for the apps (label, web: the hosted app's address, for a phone that would rather open it there).
type AgentOpen = model.AgentOpen

// openKind is one app Orbit may open: its button, its link on this PC, its hosted web app ("" = none).
type openKind struct {
	label string
	env   bool // env is required
	app   func(env, thread string) string
	web   func(env, thread string) string
}

// openKinds is the allow-list. Only these kinds are ever opened, and only through these links.
//
//	TODO(later): "cursor" (Cursor) and "vscode" (VS Code) go here as rows of their own, with the agent's side in
//	cmd/orbit/hook_open.go (openSources). Not built yet: a message of another kind carries no "open".
var openKinds = map[string]openKind{
	"t3code": {
		label: "Open in T3 Code",
		env:   true,
		app: func(env, thread string) string {
			return "t3code://threads/" + url.PathEscape(env) + "/" + url.PathEscape(thread)
		},
		web: func(env, thread string) string {
			return "https://app.t3.codes/threads/" + url.PathEscape(env) + "/" + url.PathEscape(thread)
		},
	},
}

// openIDRe: one id of an app's link (T3 Code: UUIDs, "thread:subagent:<hex>").
var openIDRe = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)

// cleanOpen checks what an agent sent: nil, nil for nothing; an error for a kind not in openKinds or an id that isn't
// one. The result carries this PC's label and web address.
func cleanOpen(in *AgentOpen) (*AgentOpen, error) {
	if in == nil || in.Kind == "" && in.Env == "" && in.Thread == "" {
		return nil, nil
	}
	k, ok := openKinds[in.Kind]
	if !ok {
		return nil, fmt.Errorf("unknown open kind %q", platform.CleanDisplay(in.Kind, 40))
	}
	if !openIDRe.MatchString(in.Thread) {
		return nil, errors.New("open: thread isn't an id")
	}
	if k.env && !openIDRe.MatchString(in.Env) || !k.env && in.Env != "" && !openIDRe.MatchString(in.Env) {
		return nil, errors.New("open: env isn't an id")
	}
	out := &AgentOpen{Kind: in.Kind, Env: in.Env, Thread: in.Thread, Label: k.label}
	if k.web != nil {
		out.Web = k.web(in.Env, in.Thread)
	}
	return out, nil
}

// openAppURL is the link this PC opens for o, checked again (o may come from the saved list).
func openAppURL(o *AgentOpen) (string, error) {
	if o == nil {
		return "", errors.New("nothing to open")
	}
	c, err := cleanOpen(&AgentOpen{Kind: o.Kind, Env: o.Env, Thread: o.Thread})
	if err != nil || c == nil {
		return "", cmpErr(err, errors.New("nothing to open"))
	}
	return openKinds[c.Kind].app(c.Env, c.Thread), nil
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// agentOpenOf is what a post's or a hook event's "open" becomes: dropped (and logged) when it isn't valid, so the
// message itself still goes out.
func agentOpenOf(in *AgentOpen, agent string) *AgentOpen {
	o, err := cleanOpen(in)
	if err != nil {
		logf("agents: %s sent an app to open that Orbithread doesn't open: %v", platform.CleanDisplay(agent, 60), err)
		return nil
	}
	return o
}

// agentOpenResult is the answer to an open.
type agentOpenResult struct {
	OK     bool   `json:"ok"`
	Locked bool   `json:"locked,omitempty"` // the PC is locked: the app opens behind the lock screen
	Text   string `json:"text"`             // one line for the user
}

// openAgentApp wakes the screen and opens o's link with the system's handler. No bypass of the lock screen.
func (s *Server) openAgentApp(o *AgentOpen) (agentOpenResult, error) {
	u, err := openAppURL(o)
	if err != nil {
		return agentOpenResult{}, err
	}
	label := strings.TrimPrefix(openKinds[o.Kind].label, "Open in ")
	if s.opt.Demo {
		return agentOpenResult{OK: true, Text: "Opened in " + label}, nil
	}
	locked := screenLocked()
	if err := wakeDisplay(); err != nil && !errors.Is(err, platform.ErrUnsupported) {
		logf("agents: open in %s: the screen couldn't be turned on: %v", label, err)
	}
	if err := s.opt.Desktop.OpenURL(u); err != nil {
		return agentOpenResult{}, fmt.Errorf("%s didn't open: %v", label, err)
	}
	logf("agents: opened a chat in %s", label)
	if locked {
		return agentOpenResult{OK: true, Locked: true, Text: "Opens after you sign in"}, nil
	}
	return agentOpenResult{OK: true, Text: "Opened in " + label}, nil
}

// agentOpenMsg opens message id's app; used by the endpoint, the island and the toast.
func (s *Server) agentOpenMsg(id string) (agentOpenResult, error) {
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(id)
	var o *AgentOpen
	if m != nil && m.Open != nil {
		c := *m.Open
		o = &c
	}
	s.amsg.mu.Unlock()
	switch {
	case m == nil:
		return agentOpenResult{}, errAgentGone
	case o == nil:
		return agentOpenResult{}, errNoOpen
	}
	return s.openAgentApp(o)
}

var errNoOpen = errors.New("this message has no app to open")

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// the same permission as answering the question (notify): the dashboard, and paired phones and PCs
		s.mux.Handle("POST /api/agent/messages/{id}/open", s.dev(auth.PermNotify, s.agentOpenPost))
		// … and a notification's or an alert's (notify, checklists, a session's news): the ids it carried
		s.mux.Handle("POST /api/agent/open", s.dev(auth.PermNotify, s.agentOpenRefPost))
	})
}

// agentOpenPost: POST /api/agent/messages/{id}/open {} → agentOpenResult. 404 no such message, 409 no app to open,
// 500 the system couldn't open it.
func (s *Server) agentOpenPost(w http.ResponseWriter, r *http.Request) {
	res, err := s.agentOpenMsg(r.PathValue("id"))
	switch {
	case errors.Is(err, errAgentGone):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errNoOpen):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		if by := peerName(r); by != "" {
			logf("agents: %s asked to open %s's chat", by, r.PathValue("id"))
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// agentOpenToast handles "orbit:agent-open:<id>" (the toast's Open in … button); false = not ours.
func (s *Server) agentOpenToast(rest string) bool {
	id, ok := strings.CutPrefix(rest, "agent-open:")
	if ok {
		if _, err := s.agentOpenMsg(id); err != nil {
			logf("agents: open from the toast: %v", err)
		}
	}
	return ok
}

// agentOpenButtons: the toast's "Open in T3 Code" button, for a message that has an app to open.
func agentOpenButtons(m *AgentMsg) []platform.NoteButton {
	if m == nil || m.Open == nil {
		return nil
	}
	return []platform.NoteButton{{Label: m.Open.Label, Args: platform.ToastPrefix + "agent-open:" + m.ID}}
}

// agentOpenRefPost: POST /api/agent/open {kind, env, thread} → agentOpenResult: for alerts that have no message
// here (an agent's notify, a checklist, a session's news on the phones). The ids are checked like an agent's; the
// link comes from openKinds only. 400 an unknown kind or a bad id.
func (s *Server) agentOpenRefPost(w http.ResponseWriter, r *http.Request) {
	var in AgentOpen
	if !decode(w, r, &in) {
		return
	}
	o, err := cleanOpen(&AgentOpen{Kind: in.Kind, Env: in.Env, Thread: in.Thread})
	if err != nil || o == nil {
		writeErr(w, http.StatusBadRequest, cmpErr(err, errors.New("kind and thread are required")).Error())
		return
	}
	res, err := s.openAgentApp(o)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// openRefButtons: a toast's "Open in T3 Code" button for what has no message here; the ids go in the button's
// arguments ("orbit:agent-app:<kind>/<env>/<thread>": ids never hold a "/") and are checked again when pressed.
func openRefButtons(o *AgentOpen) []platform.NoteButton {
	if o == nil {
		return nil
	}
	return []platform.NoteButton{{Label: o.Label, Args: platform.ToastPrefix + "agent-app:" + o.Kind + "/" + o.Env + "/" + o.Thread}}
}

// agentAppToast handles "orbit:agent-app:<kind>/<env>/<thread>"; false = not ours.
func (s *Server) agentAppToast(rest string) bool {
	ref, ok := strings.CutPrefix(rest, "agent-app:")
	if !ok {
		return false
	}
	parts := strings.Split(ref, "/")
	if len(parts) != 3 {
		return true
	}
	o, err := cleanOpen(&AgentOpen{Kind: parts[0], Env: parts[1], Thread: parts[2]})
	if err == nil && o != nil {
		_, err = s.openAgentApp(o)
	}
	if err != nil {
		logf("agents: open from the toast: %v", err)
	}
	return true
}
