// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// Wake to coding (PROTOCOL 28.4): the shortcut code:<device>:<base64url app> wakes a PC when it is offline, waits
// for it (≤ 90 s), asks it to start the app through a command saved in ITS config.json whose name matches (none:
// nothing is started), and the dashboard then opens the app's window in the screen viewer. Progress shows on the
// shortcut and on this PC's island.

const codeWaitMax = 90 * time.Second

var (
	codeWait = codeWaitMax
	codePoll = 3 * time.Second
)

const ndjsonCT = "application/x-ndjson"

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/devices/{id}/code", s.localOnly(s.postCode))
	})
}

// codeStep is one progress line: {"step":"wake"|"wait"|"launch"|"screen","sec"?,"command"?}; the last line is
// {"ok":true,"launched":bool} or {"error"}.
type codeStep struct {
	Step     string `json:"step,omitempty"`
	Sec      int    `json:"sec,omitempty"`
	Command  string `json:"command,omitempty"`
	OK       bool   `json:"ok,omitempty"`
	Launched bool   `json:"launched,omitempty"`
	Error    string `json:"error,omitempty"`
}

// matchCommand finds the custom action named like app (label or id, case and spaces aside).
func matchCommand(list []model.CustomAction, app string) (model.CustomAction, bool) {
	norm := func(v string) string { return strings.Join(strings.Fields(strings.ToLower(v)), " ") }
	want := norm(app)
	for _, c := range list {
		if want != "" && (norm(c.Label) == want || norm(c.ID) == want) {
			return c, true
		}
	}
	return model.CustomAction{}, false
}

// postCode: POST /api/devices/{id}/code {"app"} → application/x-ndjson progress (codeStep lines).
func (s *Server) postCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		App string `json:"app"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.App = cleanLabel(in.App, 100)
	dev, found := s.reg.Device(r.PathValue("id"))
	switch {
	case in.App == "":
		writeErr(w, http.StatusBadRequest, "which app?")
		return
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case dev.Source != "self" && !dev.Agent:
		writeErr(w, http.StatusBadRequest, "only a PC with Orbithread can open an app")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{}) // up to 90 s of waiting
	w.Header().Set("Content-Type", ndjsonCT)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	var mu sync.Mutex
	line := func(st codeStep) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := json.Marshal(st)
		w.Write(append(b, '\n'))
		rc.Flush()
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cardID := "code:" + dev.ID
	card := func(title, text string) {
		s.ShowCard(platform.IslandCard{ID: cardID, Kind: "job", Icon: "wake", Title: title, Text: text, Accent: "live",
			Buttons: []platform.IslandButton{{ID: "cancel", Label: "Cancel"}}}, func(b string) {
			if b == "cancel" {
				cancel()
			}
		})
	}
	defer s.HideCard(cardID)
	launched, err := s.wakeToCode(ctx, dev, in.App, func(st codeStep) {
		line(st)
		switch st.Step {
		case "wake", "wait":
			text := "Then " + in.App
			if st.Sec > 0 {
				text += " · " + humanDur(time.Duration(st.Sec)*time.Second)
			}
			card("Waking "+dev.Name, text)
		case "launch":
			card("Opening "+in.App, "on "+dev.Name)
		}
	})
	if err != nil {
		line(codeStep{Error: err.Error()})
		return
	}
	line(codeStep{OK: true, Launched: launched})
}

// wakeToCode wakes dev if needed, waits for it and starts the command matching app there.
func (s *Server) wakeToCode(ctx context.Context, dev model.Device, app string, progress func(codeStep)) (bool, error) {
	if dev.Source != "self" && !dev.Online {
		if dev.Wake == nil {
			return false, errors.New(dev.Name + " is offline and has no wake-on-LAN address")
		}
		progress(codeStep{Step: "wake"})
		send := func() error {
			if s.opt.Demo || s.opt.DryRun {
				return nil
			}
			_, err := s.opt.WOL(dev.Wake.MAC, dev.Wake.Broadcast)
			return err
		}
		if err := send(); err != nil {
			return false, errors.New("couldn't send the magic packet: " + err.Error())
		}
		s.shareWoke(dev.ID)
		start := s.opt.Now()
		t := time.NewTicker(codePoll)
		defer t.Stop()
		resent := false
		for {
			select {
			case <-ctx.Done():
				return false, errors.New("cancelled")
			case <-t.C:
			}
			s.reg.RefreshNow(ctx)
			if d, ok := s.reg.Device(dev.ID); ok && d.Online && d.Host != "" {
				dev = d
				break
			}
			took := s.opt.Now().Sub(start)
			if took >= codeWait {
				return false, errors.New(dev.Name + " didn't come online in " + humanDur(codeWaitMax))
			}
			if !resent && took >= codeWait/3 { // one more packet, in case the first one got lost
				resent = true
				send()
			}
			progress(codeStep{Step: "wait", Sec: int(took / time.Second)})
		}
	}
	list := dev.CustomActions
	if dev.Source == "self" {
		list = list[:0:0]
		for _, c := range s.cfg.Get().Commands {
			list = append(list, model.CustomAction{ID: c.ID, Label: cmdLabel(c)})
		}
	}
	c, found := matchCommand(list, app)
	if !found {
		progress(codeStep{Step: "screen"})
		return false, nil
	}
	progress(codeStep{Step: "launch", Command: c.Label})
	req := model.ActionRequest{Action: model.CustomPrefix + c.ID}
	if dev.Source == "self" {
		_, then, aerr := s.runLocal(req)
		if aerr != nil {
			return false, errors.New(aerr.msg)
		}
		if then != nil {
			then()
		}
		return true, nil
	}
	return true, s.forwardAction(ctx, dev, req)
}

// forwardAction runs req on another agent (as this PC) and says why it didn't work.
func (s *Server) forwardAction(ctx context.Context, dev model.Device, req model.ActionRequest) error {
	ctx, cancel := s.askWait(ctx, nil, dev.ID, proxyRequest)
	defer cancel()
	body, _ := json.Marshal(req)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/action", nil), bytes.NewReader(body))
	if err != nil {
		return err
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := s.opt.Client.Do(hreq)
	if err != nil {
		return errors.New("Couldn't reach " + dev.Name)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	return errors.New(cmp.Or(cleanLabel(e.Error, 200), dev.Name+" refused"))
}
