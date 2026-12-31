// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"os"
	"path/filepath"

	"orbit/internal/config"
	"orbit/internal/model"
)

// Only a paired PC's own authenticated status supplies its drawing and image ids.
// Keep the ids across restarts, like the iPhone, without saving on every poll.
func (s *Server) rememberPC(pc config.Device, look *model.Look) {
	var next model.Look
	if look != nil {
		next = *look
	}
	if pc.LastLook == next {
		return
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		for i, d := range c.Devices {
			if d.ID == pc.ID && d.OutToken == pc.OutToken {
				c.Devices[i].LastLook = next
				break
			}
		}
		return nil
	})
	if err != nil {
		logf("look: couldn't save a PC's drawing: %v", withoutPath(err))
	}
}

func pcImageID(l model.Look, image string) string {
	switch image {
	case "picture":
		return l.Picture
	case "wallpaper":
		return l.Wallpaper
	}
	return ""
}

// Peer-supplied ids never become paths. A change or unpairing retires both
// the permission to read through this route and the corresponding disk copy.
func (s *Server) pcImageFile(pc, image, id string) string {
	return filepath.Join(s.lookDir(), "Peers", lookID([]byte(pc+"\x00"+image+"\x00"+id)))
}

func (s *Server) dropPCImages(old, next config.Config) {
	for _, p := range old.Devices {
		if p.LastLook == (model.Look{}) {
			continue
		}
		d, ok := next.Device(p.ID)
		for _, kind := range []string{"picture", "wallpaper"} {
			id := pcImageID(p.LastLook, kind)
			if id != "" && (!ok || d.OutToken == "" || id != pcImageID(d.LastLook, kind)) {
				os.Remove(s.pcImageFile(p.ID, kind, id))
			}
		}
	}
}

// pcImage is local to the dashboard. Neither a path nor a peer address comes from the request.
func (s *Server) pcImage(w http.ResponseWriter, r *http.Request) {
	id, kind, want := r.PathValue("id"), r.PathValue("image"), r.URL.Query().Get("v")
	current := func() (model.Device, bool) {
		if want == "" || s.paused() {
			return model.Device{}, false
		}
		p, paired := s.cfg.Get().Device(id)
		if !paired || !p.Agent() || p.OutToken == "" || pcImageID(p.LastLook, kind) != want {
			return model.Device{}, false
		}
		d, ok := s.reg.Device(id)
		return d, ok && d.Source == "agent" && d.Look != nil && pcImageID(*d.Look, kind) == want
	}
	d, ok := current()
	if !ok {
		http.NotFound(w, r)
		return
	}
	file := s.pcImageFile(id, kind, want)
	if b, err := os.ReadFile(file); err == nil {
		serveLook(w, r, b, want)
		return
	}
	if !d.Online {
		http.NotFound(w, r)
		return
	}
	if _, _, err := s.workWay(r.Context(), id, d.Host); err != nil {
		http.NotFound(w, r)
		return
	}
	raw, err := s.fetchPicture(d.Host, d.Port, "/api/look/"+kind, want)
	if err != nil {
		writeErr(w, 502, "couldn't read the device picture")
		return
	}
	st := s.lookSt()
	st.work.Lock()
	b, err := lookImage(raw, kind == "picture")
	st.work.Unlock()
	if err != nil {
		writeErr(w, 502, "invalid device picture")
		return
	}
	if err := config.WriteAtomic(file, b); err != nil {
		logf("look: couldn't keep a PC's picture: %v", withoutPath(err))
	}
	if _, ok := current(); !ok {
		os.Remove(file)
		http.NotFound(w, r)
		return
	}
	serveLook(w, r, b, want)
}
