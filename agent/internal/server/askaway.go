// SPDX-License-Identifier: GPL-3.0-or-later

package server

// An agent's question on the computer in use, answered there (PROTOCOL 40). The alert that brings the question to
// another of the user's computers (sendToComputer) carries its answers too (AlertBody.ask): that computer shows an
// island card with them, and a press goes back as POST /api/agent/messages/{id}/answer, as a phone's does. A form goes
// one question after another. Once the question is closed, wherever that happened, a second alert with only ask.done
// takes the card away. An older Orbithread shows the plain notification and ignores the rest. A tool's permission
// request and a watchdog's question carry no answers: those are for a device that may approve or run commands.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

const (
	askAwayWait    = 15 * time.Second // to bring an answer back
	askAwayLongest = 24 * time.Hour   // a card stays no longer, whatever the other computer says
	askAwayButtons = 4                // what an island card has room for
	askAwayForm    = 8                // questions in a form
)

// askAwayOf: the questions other computers show now: question id → their device ids.
var askAwayOf sync.Map // *Server → *askAway

type askAway struct {
	mu sync.Mutex
	at map[string][]string
}

func (s *Server) askAway() *askAway {
	v, _ := askAwayOf.LoadOrStore(s, &askAway{at: map[string][]string{}})
	return v.(*askAway)
}

// askFor is what m's alert says for answering it on another computer; nil: it can't be answered there.
func (s *Server) askFor(m *AgentMsg) *model.AlertAsk {
	if m.Kind != "question" || m.Tool != "" || s.codingQuestion(m.ID) {
		return nil
	}
	a := &model.AlertAsk{ID: m.ID, Agent: m.Agent, Until: m.Expires.UnixMilli()}
	if m.Questions == nil {
		a.Questions = []model.AlertQuestion{{Question: m.Title, Options: m.Options}}
	}
	for _, q := range m.Questions {
		a.Questions = append(a.Questions, model.AlertQuestion{Question: q.Question, Options: q.Options})
	}
	return a
}

// askShown: device took question id. Closed meanwhile: its card goes at once.
func (s *Server) askShown(id, device string) {
	a := s.askAway()
	a.mu.Lock()
	a.at[id] = append(a.at[id], device)
	a.mu.Unlock()
	if !s.agentStillOpen(id) {
		s.askClosed(id)
	}
}

// askClosed takes question id's card away on the computers that show it.
func (s *Server) askClosed(id string) {
	a := s.askAway()
	a.mu.Lock()
	on := a.at[id]
	delete(a.at, id)
	a.mu.Unlock()
	for _, dev := range on {
		s.goBG(func() {
			if d, ok := s.reg.Device(dev); ok && !s.paused() {
				s.forwardMsg(d, s.newMsg(model.MsgAlert, dev, model.AlertBody{DeviceID: s.cfg.ID(), Ask: &model.AlertAsk{ID: id, Done: true}}), 0)
			}
		})
	}
}

// closeCard hides message id's card, here and on the computers it was sent to.
func (s *Server) closeCard(id string) {
	s.HideCard("agent:" + id)
	s.askClosed(id)
}

// onAlertAsk handles the question in an alert from computer m.From; false: the alert shows as any other. from is
// that computer's name.
func (s *Server) onAlertAsk(m model.Msg, a *model.AlertAsk, from string) (done bool) {
	d, ok := s.cfg.Get().Device(m.From)
	if a == nil || !ok || !d.Agent() || m.RelayedBy != "" || !validID(a.ID) || len(a.ID) > 64 {
		return false
	}
	card := "ask:" + d.ID + ":" + a.ID
	if a.Done {
		s.HideCard(card)
		return true
	}
	until := time.UnixMilli(a.Until)
	left := min(until.Sub(s.now()), askAwayLongest)
	if left <= 0 || len(a.Questions) == 0 || len(a.Questions) > askAwayForm {
		return false
	}
	agent := platform.CleanDisplay(a.Agent, maxDeviceLen)
	c := platform.IslandCard{ID: card, Kind: "alert", Accent: "warn", Icon: "sparkles", Title: "Urgent · " + agent + " · " + from,
		Sticky: true, Until: time.Now().Add(left)}
	s.askStep(c, d.ID, from, a, nil)
	return false
}

// askStep shows a's next question, after answers, or sends them when it was the last.
func (s *Server) askStep(c platform.IslandCard, device, from string, a *model.AlertAsk, answers []string) {
	q := a.Questions[len(answers)]
	c.Text, c.Note, c.Buttons = "asks: "+cleanText(strings.Join(strings.Fields(q.Question), " "), 200), "", nil
	if len(a.Questions) > 1 {
		c.Text = fmt.Sprintf("%d of %d: %s", len(answers)+1, len(a.Questions), strings.TrimPrefix(c.Text, "asks: "))
	}
	// Every question of a form needs an answer: without buttons for one of them it can't be finished here.
	whole := !slices.ContainsFunc(a.Questions, func(q model.AlertQuestion) bool { return len(q.Options) == 0 })
	opts := slices.Clone(q.Options)
	if !whole {
		opts = nil
		c.Text += " · Answer on your phone or on " + from
	} else if len(opts) > askAwayButtons {
		opts = opts[:askAwayButtons]
		c.Text += " · More answers on your phone or on " + from
	}
	for i, o := range opts {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: fmt.Sprintf("a%d", i), Label: cleanText(o, 100)})
	}
	s.ShowCard(c, func(b string) {
		var i int
		if _, err := fmt.Sscanf(b, "a%d", &i); err != nil || i < 0 || i >= len(opts) {
			return
		}
		all := append(slices.Clone(answers), opts[i])
		if len(all) < len(a.Questions) {
			s.askStep(c, device, from, a, all)
			return
		}
		s.HideCard(c.ID)
		s.goBG(func() {
			if err := s.askSend(device, a.ID, all); err != nil {
				logf("agents: the answer didn't reach %s: %v", from, err)
				s.notify(platform.Note{Device: from, Title: "Your answer wasn't sent", Text: cleanText(err.Error(), 200)})
				var no workRefused
				if !errors.As(err, &no) && time.Now().Before(c.Until) { // not refused, only not reached: try again
					s.askStep(c, device, from, a, answers)
				}
			}
		})
	})
}

// askSend brings the answers to question id back to device.
func (s *Server) askSend(device, id string, answers []string) error {
	d, ok := s.reg.Device(device)
	if !ok || d.Host == "" {
		return errWorkAddr
	}
	in := map[string]any{"answer": answers[0]}
	if len(answers) > 1 {
		in["answers"] = answers
	}
	body, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), askAwayWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.peerURL(d, "/api/agent/messages/"+id+"/answer"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%s can't be reached", d.Name)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
	if e.Error == "" {
		e.Error = fmt.Sprintf("%s said no (%d)", d.Name, resp.StatusCode)
	}
	return workRefused{code: resp.StatusCode, why: e.Error}
}
