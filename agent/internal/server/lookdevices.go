// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// How the owner's other devices look (PROTOCOL 69.1): an accessory, a phone or a tablet can't say, so the PCs keep
// what was chosen for it, a drawing or a picture. config.json holds the entries, lookDir the pictures. Each PC takes
// newer entries out of the statuses it polls from the others anyway, so nothing is asked for while nothing changed.

// lookFetchLimit is how long one picture of another PC may take; lookRetry is the wait after one that couldn't be
// taken, doubled each time up to lookRetryMax (variables for tests).
var (
	lookFetchLimit = 2 * time.Minute
	lookRetry      = time.Minute
	lookRetryMax   = 6 * time.Hour
)

type lookPeers struct {
	mu     sync.Mutex
	taking map[string]bool          // by PC: its entries are being taken
	failed map[lookEntry]lookFailed // the pictures that couldn't be taken
}

// lookEntry is a picture as the PC pc names it for the device id.
type lookEntry struct{ pc, id, picture string }

type lookFailed struct {
	tries int
	next  time.Time
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m := s.mux
		m.Handle("GET /api/look/device/{id}/picture", s.dev("", s.getDevicePicture))
		change := func(h http.HandlerFunc) http.Handler { return s.lookChange("change how your devices look", h) }
		m.Handle("PUT /api/look/device/{id}", change(s.putDeviceLook))
		m.Handle("PUT /api/look/device/{id}/picture", change(s.putDevicePicture))
		m.Handle("DELETE /api/look/device/{id}/picture", change(s.deleteDevicePicture))
		m.Handle("GET /api/x/v1/look/devices", s.lookAgent("look-list", s.linkLookDevices))
		m.Handle("PUT /api/x/v1/look/device/{id}", s.lookAgent("look", s.putDeviceLook))
		m.Handle("PUT /api/x/v1/look/device/{id}/picture", s.lookAgent("look", s.putDevicePicture))
		m.Handle("DELETE /api/x/v1/look/device/{id}/picture", s.lookAgent("look", s.deleteDevicePicture))
	})
}

// lookPicturePath: a picture may come in the body of a request to path.
func lookPicturePath(path string) bool {
	path = strings.Replace(path, "/api/x/v1/", "/api/", 1)
	return path == "/api/look/picture" || strings.HasPrefix(path, "/api/look/device/") && strings.HasSuffix(path, "/picture")
}

// looksOf is Status.looks (nil = nothing was ever chosen).
func looksOf(c config.Config) model.Looks {
	if len(c.Looks) == 0 {
		return nil
	}
	out := make(model.Looks, len(c.Looks))
	for id, l := range c.Looks {
		out[id] = l.Look()
	}
	return out
}

// ---- the routes ----------------------------------------------------------------------------------------------------

// lookDevice is the device a route names; false = the error is written.
func (s *Server) lookDevice(w http.ResponseWriter, r *http.Request) (model.Device, bool) {
	d, ok := s.reg.Device(r.PathValue("id"))
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "this PC doesn't have that device in its list")
	case d.HasOwnLook():
		writeErr(w, http.StatusBadRequest, d.Name+" is a PC: how it looks is set on that PC")
		return d, false
	case len(d.ID) > model.MaxLookDevice:
		writeErr(w, http.StatusBadRequest, "that device's id is too long to keep a picture for it")
		return d, false
	}
	return d, ok
}

// putDeviceLook: PUT /api/look/device/{id} {"form"} → the device's new look. "" = by its name and kind.
func (s *Server) putDeviceLook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Form *string `json:"form"`
	}
	if !decode(w, r, &in) {
		return
	}
	d, ok := s.lookDevice(w, r)
	switch {
	case !ok:
		return
	case in.Form == nil:
		writeErr(w, http.StatusBadRequest, "form is missing")
		return
	case *in.Form != "" && d.Source != "accessory":
		writeErr(w, http.StatusBadRequest, d.Name+" can have a picture, not a drawing")
		return
	case *in.Form != "" && !slices.Contains(model.AccessoryForms, *in.Form):
		writeErr(w, http.StatusBadRequest, "form must be one of "+strings.Join(model.AccessoryForms, ", ")+`, or "" for the one that fits its name`)
		return
	}
	s.setDeviceLook(w, d.ID, func(l *config.DeviceLook) { l.Form = *in.Form })
}

// setDeviceLook saves a change and answers with the device's new look; false = the error is written.
func (s *Server) setDeviceLook(w http.ResponseWriter, id string, change func(l *config.DeviceLook)) bool {
	c, err := s.cfg.Update(func(c *config.Config) error {
		l := c.Looks[id].Changed(s.opt.Now())
		change(&l)
		c.SetLook(id, l)
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save the setting")
		return false
	}
	writeJSON(w, http.StatusOK, c.Looks[id].Look())
	return true
}

// getDevicePicture serves any picture kept here, also of a device only another PC lists: that PC may ask for it.
func (s *Server) getDevicePicture(w http.ResponseWriter, r *http.Request) {
	s.serveLookPicture(w, r, s.cfg.Get().Looks[r.PathValue("id")].Picture)
}

func (s *Server) putDevicePicture(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookDevice(w, r)
	if !ok {
		return
	}
	s.takeLookPicture(w, r, func(id string) bool {
		return s.setDeviceLook(w, d.ID, func(l *config.DeviceLook) { l.Picture = id })
	})
}

func (s *Server) deleteDevicePicture(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookDevice(w, r)
	if !ok {
		return
	}
	st := s.lookSt()
	st.work.Lock()
	defer st.work.Unlock()
	if s.setDeviceLook(w, d.ID, func(l *config.DeviceLook) { l.Picture = "" }) {
		s.cleanLookPictures()
	}
}

// lookDeviceView is a device as an AI agent picks it for its look; PC: it isn't one of those a picture is kept for.
type lookDeviceView struct {
	ID   string      `json:"id"`
	Name string      `json:"name"`
	Kind string      `json:"kind"`
	PC   bool        `json:"pc,omitempty"`
	Self bool        `json:"self,omitempty"`
	Look *model.Look `json:"look,omitempty"`
}

// linkLookDevices: GET /api/x/v1/look/devices → {"devices": [lookDeviceView]}, the devices the dashboard lists.
func (s *Server) linkLookDevices(w http.ResponseWriter, r *http.Request) {
	out := []lookDeviceView{}
	for _, d := range uniqueIDs(s.reg.Snapshot(false), func(d model.Device) string { return d.ID }) {
		out = append(out, lookDeviceView{ID: d.ID, Name: d.Name, Kind: d.Kind, PC: d.HasOwnLook(), Self: d.Source == "self", Look: d.Look})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// ---- what the other PCs keep -----------------------------------------------------------------------------------------

// peerLooks looks through what the paired PC at host keeps (registry.SetOnLooks: with each status it answers) and
// takes what is newer than this PC's own, in the background. With nothing new it only compares times.
func (s *Server) peerLooks(ctx context.Context, host string, port int, looks model.Looks) {
	pc, _, ok := s.lanPeerAt(host)
	if !ok {
		pc, ok = s.agentNode(ctx, host)
	}
	// a PC that may not change this one's files doesn't change its pictures by having newer ones either
	if !ok || s.paused() || peerFor(pc).Can(auth.PermFiles) == auth.Deny {
		return
	}
	now := s.opt.Now()
	s.looksNotAhead(now)
	c := s.cfg.Get()
	p := &s.lookSt().peers
	p.mu.Lock()
	defer p.mu.Unlock()
	p.forget(pc.ID, looks)
	var ids []string
	for id, l := range looks {
		if _, ok := takenLook(c, id, l, now); ok && !now.Before(p.failed[lookEntry{pc.ID, id, l.Picture}].next) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || p.taking[pc.ID] {
		return
	}
	if p.taking == nil {
		p.taking = map[string]bool{}
	}
	p.taking[pc.ID] = true
	if !s.goBG(func() {
		defer func() {
			p.mu.Lock()
			delete(p.taking, pc.ID)
			p.mu.Unlock()
		}()
		s.takeLooks(pc, host, port, looks, ids)
	}) {
		delete(p.taking, pc.ID)
	}
}

// looksNotAhead: an own entry of the future counts as now too, once this PC's clock is right again.
func (s *Server) looksNotAhead(now time.Time) {
	limit := model.LookTime(now.Add(config.LookAhead))
	ahead := func(l config.DeviceLook) bool { return l.At > limit }
	for _, l := range s.cfg.Get().Looks {
		if !ahead(l) {
			continue
		}
		s.cfg.Update(func(c *config.Config) error {
			for id, l := range c.Looks {
				if ahead(l) {
					l.At = model.LookTime(now)
					c.Looks[id] = l
				}
			}
			return nil
		})
		return
	}
}

// takenLook is l, another PC's look of the device id, as this PC would keep it; false: its own is as new, or the
// device keeps its own look. Every entry taken makes the kept time (or, of those in the future, Future) later, so PCs
// whose clocks disagree still settle.
func takenLook(c config.Config, id string, l model.Look, now time.Time) (config.DeviceLook, bool) {
	own, has := c.Looks[id]
	next := config.DeviceLook{Form: l.Form, Picture: l.Picture, At: l.At, Future: own.Future}
	if l.At > model.LookTime(now.Add(config.LookAhead)) {
		if l.At <= own.Future {
			return next, false
		}
		next.At = own.Changed(now).At
		next.Future = l.At
	} else if l.At <= own.At || l.At == own.Future {
		return next, false
	}
	if d, ok := c.Device(id); id == c.ID || ok && d.Agent() {
		return next, false
	}
	// with the store full, one older than all of it would go again at once
	return next, has || len(c.Looks) < model.MaxLooks || next.At > c.Looks[c.OldestLook()].At
}

// takeLooks takes the entries ids of looks: those without a picture in one go, then each of the others with its picture.
func (s *Server) takeLooks(pc config.Device, host string, port int, looks model.Looks, ids []string) {
	var plain, pictures []string
	for _, id := range ids {
		if looks[id].Picture == "" {
			plain = append(plain, id)
		} else {
			pictures = append(pictures, id)
		}
	}
	taken := 0
	if len(plain) > 0 {
		st := s.lookSt()
		st.work.Lock()
		n, err := s.keepLooks(looks, plain, "")
		s.cleanLookPictures()
		st.work.Unlock()
		if err != nil {
			logf("look: couldn't save what %s has: %v", pc.Name, withoutPath(err))
			return
		}
		taken += n
	}
	slices.SortFunc(pictures, func(a, b string) int { return cmp.Compare(looks[b].At, looks[a].At) }) // the newest first
	for _, id := range pictures {
		n, err := s.takePicture(host, port, looks, id)
		taken += n
		if err == nil {
			continue
		}
		wait := s.lookSt().peers.fail(lookEntry{pc.ID, id, looks[id].Picture}, s.opt.Now())
		logf("look: a picture of %s can't be taken, again in %s: %v", pc.Name, wait, withoutPath(err))
		if errors.Is(err, errLookReach) { // the PC is gone: the rest at a later status
			break
		}
	}
	if taken > 0 {
		logf("look: %d newer looks of devices from %s", taken, pc.Name)
	}
}

// keepLooks keeps the entries ids of looks that are still newer than this PC's own, with the picture saved here as
// picture. The caller holds lookState.work.
func (s *Server) keepLooks(looks model.Looks, ids []string, picture string) (n int, err error) {
	_, err = s.cfg.Update(func(c *config.Config) error {
		for _, id := range ids {
			if l, ok := takenLook(*c, id, looks[id], s.opt.Now()); ok {
				l.Picture = picture
				c.SetLook(id, l)
				n++
			}
		}
		return nil
	})
	return n, err
}

// takePicture takes the entry id with its picture.
func (s *Server) takePicture(host string, port int, looks model.Looks, id string) (int, error) {
	data, err := s.fetchPicture(host, port, id, looks[id].Picture)
	if err != nil {
		return 0, err
	}
	st := s.lookSt()
	st.work.Lock()
	defer st.work.Unlock()
	defer s.cleanLookPictures()
	pic, err := s.saveLookPicture(data) // drawn anew, as an upload: its id here is another one
	if err != nil {
		return 0, err
	}
	return s.keepLooks(looks, []string{id}, pic)
}

var errLookReach = errors.New("no answer")

// fetchPicture reads the picture want of the device id from the paired PC at host.
func (s *Server) fetchPicture(host string, port int, id, want string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lookFetchLimit)
	defer cancel()
	addr := "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/api/look/device/" + url.PathEscape(id) + "/picture"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, errors.New("its id can't be asked for")
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return nil, errLookReach // the error itself names the device
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("it answered %d", resp.StatusCode)
	case resp.Header.Get("ETag") != `"`+want+`"`:
		return nil, errors.New("it is another picture by now")
	case resp.ContentLength > lookPictureMax:
		return nil, errors.New("it is over 12 MB")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, lookPictureMax+1))
	switch {
	case err != nil:
		return nil, errors.New("it broke off")
	case len(data) > lookPictureMax:
		return nil, errors.New("it is over 12 MB")
	}
	return data, nil
}

// fail notes that e couldn't be taken and returns the wait until it is tried again.
func (p *lookPeers) fail(e lookEntry, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed == nil {
		p.failed = map[lookEntry]lookFailed{}
	}
	f := p.failed[e]
	wait := min(lookRetry<<min(f.tries, 16), lookRetryMax)
	p.failed[e] = lookFailed{f.tries + 1, now.Add(wait)}
	return wait
}

// forget drops the failures of pictures the PC pc no longer names. The caller holds p.mu.
func (p *lookPeers) forget(pc string, looks model.Looks) {
	for e := range p.failed {
		if e.pc == pc && looks[e.id].Picture != e.picture {
			delete(p.failed, e)
		}
	}
}
