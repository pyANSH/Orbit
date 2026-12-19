// SPDX-License-Identifier: GPL-3.0-or-later

package server

// Checklists (docs/NOTES.md 8): an AI agent makes a short-lived checklist in Orbit Notes (POST
// /api/x/v1/vault/checklist, the MCP tool `checklist`), the user follows it in a full-page view and ticks the
// steps. A notification on this PC and the phones opens it. Expired checklists go to the vault's trash: a sweep
// when Orbit starts, about hourly after that, and when the notes list is loaded.

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/vault"
)

const (
	checklistMaxBody  = 256 << 10
	checklistMaxTitle = 100
	checklistMaxStep  = 300  // characters of a step
	checklistMaxNote  = 1000 // of a step's note
	checklistMaxIntro = 2000
	checklistSweepGap = time.Minute // a list load sweeps at most this often
	checklistSweepAt  = time.Hour   // the background sweep
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/x/v1/vault/checklist", s.linkAuth(s.linkChecklist)) // Notes gate and agent machines: vault rules
	})
}

// checklistStep reads one item: "text" or {"text", "note"}.
func checklistStep(raw json.RawMessage) (vault.ChecklistStep, bool) {
	var t string
	if json.Unmarshal(raw, &t) == nil {
		return vault.ChecklistStep{Text: t}, true
	}
	var o struct {
		Text string `json:"text"`
		Note string `json:"note"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return vault.ChecklistStep{}, false
	}
	return vault.ChecklistStep{Text: o.Text, Note: o.Note}, true
}

// linkChecklist: POST /api/x/v1/vault/checklist {title, items: [text | {text, note?}], intro?, keepDays?, agent?} →
// the new note's {path, title, steps, keep, made} (+ quiet, until when the notification was held back).
func (s *Server) linkChecklist(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Agent    string            `json:"agent"`
		Title    string            `json:"title"`
		Items    []json.RawMessage `json:"items"`
		Intro    string            `json:"intro"`
		KeepDays *int              `json:"keepDays"`
		Open     *AgentOpen        `json:"open"` // the agent's chat to go back to (PROTOCOL 42.6), ids only
	}
	r.Body = http.MaxBytesReader(w, r.Body, checklistMaxBody)
	if !decode(w, r, &in) {
		return
	}
	title := platform.CleanDisplay(in.Title, checklistMaxTitle)
	var steps []vault.ChecklistStep
	for _, raw := range in.Items {
		st, ok := checklistStep(raw)
		if !ok {
			writeErr(w, http.StatusBadRequest, `each item is a text or {"text", "note"}`)
			return
		}
		st.Text = platform.CleanDisplay(st.Text, checklistMaxStep)
		st.Note = cleanText(st.Note, checklistMaxNote)
		if st.Text != "" {
			steps = append(steps, st)
		}
	}
	switch {
	case title == "":
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	case len(steps) == 0 || len(steps) > vault.ChecklistMaxSteps:
		writeErr(w, http.StatusBadRequest, "items: 1 to 50 steps, each with text")
		return
	case in.KeepDays != nil && (*in.KeepDays < 1 || *in.KeepDays > vault.ChecklistMaxKeep):
		writeErr(w, http.StatusBadRequest, "keepDays is 1 to 30")
		return
	}
	if !s.linkRate(w, r, "notify", linkRateNotify) {
		return
	}
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	caller := s.callerOf(r)
	agent := cleanText(in.Agent, 60)
	by := cmpOrStr(agent, caller.name)
	keep := s.cfg.Get().Vault.KeepChecklists()
	if in.KeepDays != nil {
		keep = *in.KeepDays
	}
	now := s.now()
	n, err := v.WriteChecklist(vault.NewChecklist{Title: title, Intro: cleanText(in.Intro, checklistMaxIntro), Steps: steps,
		By: by, Made: now, Keep: keep})
	if err != nil {
		vaultErr(w, err)
		return
	}
	hushed, _, until := s.agentHush(agent, caller.name, s.opt.Now())
	s.checklistAnnounce(caller.ext, by, n.Path, title, len(steps), hushed, agentOpenOf(in.Open, by))
	out := map[string]any{"path": n.Path, "title": title, "steps": len(steps), "keep": keep, "made": now.UTC().Format(time.RFC3339)}
	if hushed {
		out["quiet"] = true
		if !until.IsZero() {
			out["until"] = until.UTC()
			if r := s.quietReason(); r != "" {
				out["reason"] = r
			}
		}
		if s.isOff() {
			out["off"] = true
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// vaultChecklists: GET /api/vault/checklists (and /api/x/v1/vault/checklists) → {"checklists": [Entry]}: the live
// checklists, newest first, each with its progress (Entry.Checklist). Expired ones are swept first.
func (s *Server) vaultChecklists(w http.ResponseWriter, r *http.Request) {
	s.sweepChecklists(false)
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checklists": liveChecklists(v.List(), s.now())})
}

// liveChecklists picks the checklists that haven't expired at now, newest first.
func liveChecklists(es []vault.Entry, now time.Time) []vault.Entry {
	out := []vault.Entry{}
	for _, e := range es {
		if e.Checklist != nil && !e.Checklist.Expired(now) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b vault.Entry) int { return cmp.Compare(b.Checklist.Made, a.Checklist.Made) })
	return out
}

// checklistAlertTitle is what the notification says: "Checklist from Claude Code: Deploy".
func checklistAlertTitle(by, title string) string { return "Checklist from " + by + ": " + title }

// checklistAnnounce tells the user a checklist arrived, like an agent's notify: an entry in the notification list,
// a toast here (clicked: the checklist opens) and an alert on every phone and PC carrying the note's path. Quiet
// (hushed): the list entry only; Do Not Disturb: no toast here.
func (s *Server) checklistAnnounce(ext, by, p, title string, steps int, hushed bool, open *AgentOpen) {
	head := checklistAlertTitle(by, title)
	text := "1 step"
	if steps != 1 {
		text = strconv.Itoa(steps) + " steps"
	}
	it := s.addFeed(model.Msg{From: "x:" + ext, FromName: by, Time: s.now()},
		model.NotificationBody{Key: "checklist:" + config.RandomHex(6), App: by, Title: head, Text: text})
	s.events.PublishLocal("notify", it)
	if hushed {
		return
	}
	if !s.dndOn() {
		s.notify(platform.Note{Device: by, Title: head, Text: text, Args: platform.ToastPrefix + "checklist:" + url.PathEscape(p),
			Buttons: openRefButtons(open)})
	}
	s.send(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: head, Text: text, DeviceID: s.cfg.ID(),
		Kind: model.AlertApp, App: by, Note: p, Open: open}))
}

// checklistToast handles "orbit:checklist:<escaped path>" toast clicks: Notes opens on it. false = not ours.
func (s *Server) checklistToast(rest string) bool {
	esc, ok := strings.CutPrefix(rest, "checklist:")
	if !ok {
		return false
	}
	if p, err := url.PathUnescape(esc); err == nil && p != "" {
		s.want("note:" + p)
	}
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
	return true
}

// sweepChecklists removes the expired checklists (to the vault's trash); force = even if one ran a moment ago.
// Nothing while Orbit Notes is off.
func (s *Server) sweepChecklists(force bool) {
	now := s.now()
	if last := s.vlt.swept.Load(); !force && last != 0 && now.Sub(time.Unix(0, last)) < checklistSweepGap {
		return
	}
	s.vlt.swept.Store(now.UnixNano())
	if !s.featureOn("notes") {
		return
	}
	v, err := s.vaultOpen()
	if err != nil {
		return
	}
	if gone := v.SweepChecklists(now); len(gone) > 0 {
		logf("notes: %d expired checklist(s) moved to the trash", len(gone))
	}
}

// watchChecklists sweeps when Orbit starts, then hourly.
func (s *Server) watchChecklists(ctx context.Context) {
	s.sweepChecklists(true)
	t := time.NewTicker(checklistSweepAt)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweepChecklists(true)
		}
	}
}
