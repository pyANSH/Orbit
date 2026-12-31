// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// How this PC looks on the owner's other devices (PROTOCOL 69): its form and model, its desktop's wallpaper, and a
// picture someone chose for it. Status.look carries ids; the images are fetched when an id is new. The wallpaper is
// looked at once a minute, apart from any request, and only while a device is paired and sharing is on; it is kept in
// memory. The picture is a file, <DataDir>/Look/<id>.

const (
	lookPictureMax = 12 << 20 // bytes of a picture sent here
	lookAgentRate  = 20       // changes and reads by AI agents a minute
)

// Injectable for tests.
var (
	lookEvery     = time.Minute
	lookMachine   = platform.DetectMachine
	lookWallpaper = platform.WallpaperFiles
	lookRead      = platform.ReadWallpaper
)

type lookState struct {
	detect  sync.Once
	work    sync.Mutex // one image decoded at a time: it takes memory; also held while the picture changes
	mu      sync.Mutex
	machine platform.Machine
	stop    context.CancelFunc // the wallpaper watch; nil = off
	wall    []byte             // the wallpaper as sent, nil = none
	wallID  string
	seen    string // the wallpaper file looked at last: path, size and time
	tries   int    // reads of it that failed

	peers lookPeers // what paired PCs keep about devices that aren't PCs (lookdevices.go)
}

var lookOf sync.Map // *Server → *lookState

func (s *Server) lookSt() *lookState {
	v, _ := lookOf.LoadOrStore(s, &lookState{})
	return v.(*lookState)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m := s.mux
		m.Handle("GET /api/look/wallpaper", s.dev("", s.getLookWallpaper))
		m.Handle("GET /api/look/picture", s.dev("", s.getLookPicture))
		// this PC's dashboard, and its paired devices with the permission "files"
		change := func(h http.HandlerFunc) http.Handler {
			return s.lookChange("change how this PC looks on your devices", h)
		}
		m.Handle("PUT /api/look", change(s.putLook))
		m.Handle("PUT /api/look/picture", change(s.putLookPicture))
		m.Handle("DELETE /api/look/picture", change(s.deleteLookPicture))
		m.Handle("GET /api/look", s.localOnly(s.getLook))
		m.Handle("GET /api/x/v1/look", s.lookAgent("look", s.getLook))
		m.Handle("PUT /api/x/v1/look", s.lookAgent("look", s.putLook))
		m.Handle("PUT /api/x/v1/look/picture", s.lookAgent("look", s.putLookPicture))
		m.Handle("DELETE /api/x/v1/look/picture", s.lookAgent("look", s.deleteLookPicture))
	})
}

// lookChange lets this PC's dashboard and the paired devices with the permission "files" through to h.
func (s *Server) lookChange(what string, h http.HandlerFunc) http.Handler {
	return s.devSoft(auth.PermFiles, func(w http.ResponseWriter, r *http.Request) {
		lookDeadline(w) // an "ask" prompt (30 s), then 12 MB over Bluetooth
		if s.permit(w, r, auth.PermFiles, what) {
			h(w, r)
		}
	})
}

// lookAgent lets AI agents on this PC through to h (agentlink.go): the user allowed them once; agents on other machines
// can't. kind has its own count of calls a minute.
func (s *Server) lookAgent(kind string, h http.HandlerFunc) http.Handler {
	return s.linkAuth(func(w http.ResponseWriter, r *http.Request) {
		if s.linkRate(w, r, kind, lookAgentRate) {
			h(w, r)
		}
	})
}

// startLook finds out how this PC looks and follows its wallpaper until ctx ends.
func (s *Server) startLook(ctx context.Context) {
	s.cfg.Watch(func(old, new config.Config) {
		if len(old.Devices) != len(new.Devices) || old.Look.NoWallpaper != new.Look.NoWallpaper {
			s.syncLook(ctx)
		}
	})
	s.syncLook(ctx)
}

// syncLook runs the wallpaper watch while there is someone to show it to, and forgets the wallpaper otherwise.
func (s *Server) syncLook(ctx context.Context) {
	c := s.cfg.Get()
	paired := len(c.Devices) > 0
	st := s.lookSt()
	st.mu.Lock()
	defer st.mu.Unlock()
	if paired {
		go s.detectLook()
	}
	switch want := paired && !c.Look.NoWallpaper; {
	case want && st.stop == nil:
		ctx, cancel := context.WithCancel(ctx)
		st.stop = cancel
		go s.watchWallpaper(ctx)
	case !want && st.stop != nil:
		st.stop()
		st.stop, st.wall, st.wallID, st.seen = nil, nil, "", ""
		s.devicesChanged()
	}
}

// detectLook finds out once what this computer is.
func (s *Server) detectLook() {
	st := s.lookSt()
	st.detect.Do(func() {
		if s.opt.Demo {
			return
		}
		m := lookMachine()
		st.mu.Lock()
		st.machine = m
		st.mu.Unlock()
		s.devicesChanged()
	})
}

func (s *Server) watchWallpaper(ctx context.Context) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		s.checkWallpaper(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// checkWallpaper reads the wallpaper when its file isn't the one seen last.
func (s *Server) checkWallpaper(ctx context.Context) {
	files, ok := lookWallpaper()
	if !ok {
		return
	}
	seen := ""
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			seen += fmt.Sprintf("%s\x00%d\x00%d\x00", f, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	st := s.lookSt()
	st.mu.Lock()
	same := seen == st.seen
	st.mu.Unlock()
	if same {
		return
	}
	var img []byte
	var err error
	unread := false
	for _, f := range files {
		var b []byte
		if b, err = lookRead(f); err != nil {
			unread = true
			continue
		}
		st.work.Lock()
		img, err = lookImage(b, false)
		st.work.Unlock()
		if err == nil {
			break
		}
	}
	if img == nil && err != nil { // never its name: it may be personal
		logf("look: the wallpaper can't be used: %v", withoutPath(err))
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil { // sharing went off meanwhile
		return
	}
	if img == nil && unread && st.tries < 2 { // perhaps only for now: again at the next look
		st.tries++
		return
	}
	st.tries = 0
	st.seen, st.wall, st.wallID = seen, img, ""
	if img != nil {
		st.wallID = lookID(img)
	}
	s.devicesChanged()
}

// withoutPath is a file error without the file's name.
func withoutPath(err error) error {
	if pe, ok := errors.AsType[*os.PathError](err); ok {
		return pe.Err
	}
	return err
}

// look is Status.look: memory only, so a status costs nothing.
func (s *Server) look() *model.Look {
	c := s.cfg.Get()
	st := s.lookSt()
	st.mu.Lock()
	defer st.mu.Unlock()
	kind := "tower" // the chassis says nothing useful: what the PC is set up as
	if c.Kind == "laptop" || c.Kind == "server" {
		kind = c.Kind
	}
	return &model.Look{Form: cmp.Or(c.Look.Form, st.machine.Form, kind), Finish: cmp.Or(c.Look.Finish, st.machine.Finish),
		Model: st.machine.Model, Maker: st.machine.Maker, Wallpaper: st.wallID, Picture: c.Look.Picture, Devices: true, PhoneWallpapers: true}
}

// getLook: GET /api/look (this PC's dashboard) and /api/x/v1/look (its AI agents) → the look, detected if it wasn't yet.
func (s *Server) getLook(w http.ResponseWriter, r *http.Request) {
	s.detectLook()
	writeJSON(w, http.StatusOK, s.look())
}

// putLook: PUT /api/look {"form"?,"finish"?} → the new look. "" = as the PC finds it.
func (s *Server) putLook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Form   *string `json:"form"`
		Finish *string `json:"finish"`
	}
	if !decode(w, r, &in) {
		return
	}
	switch {
	case in.Form != nil && *in.Form != "" && !slices.Contains(model.LookForms, *in.Form):
		writeErr(w, http.StatusBadRequest, "form must be one of "+strings.Join(model.LookForms, ", ")+`, or "" for what the PC finds`)
		return
	case in.Finish != nil && *in.Finish != "" && !slices.Contains(model.LookFinishes, *in.Finish):
		writeErr(w, http.StatusBadRequest, "finish must be one of "+strings.Join(model.LookFinishes, ", ")+`, or "" for what the PC finds`)
		return
	}
	s.setLook(w, r, func(l *config.Look) {
		if in.Form != nil {
			l.Form = *in.Form
		}
		if in.Finish != nil {
			l.Finish = *in.Finish
		}
	})
}

// setLook saves a change and answers with the new look; false = the error is written.
func (s *Server) setLook(w http.ResponseWriter, r *http.Request, change func(l *config.Look)) bool {
	if _, err := s.cfg.Update(func(c *config.Config) error { change(&c.Look); return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save the setting")
		return false
	}
	s.devicesChanged()
	s.getLook(w, r)
	return true
}

// lookPut is "look" in PUT /api/config: sharing the wallpaper and full album covers, which only this PC's own dashboard
// changes.
type lookPut struct {
	Wallpaper *bool `json:"wallpaper"`
	Covers    *bool `json:"covers"`
}

func (p *lookPut) apply(l *config.Look) {
	if p != nil && p.Wallpaper != nil {
		l.NoWallpaper = !*p.Wallpaper
	}
	if p != nil && p.Covers != nil {
		l.Covers = *p.Covers
	}
}

// ---- images ------------------------------------------------------------------------------------------------------

func lookDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(shotIOLimit))
	rc.SetWriteDeadline(time.Now().Add(shotIOLimit))
}

func (s *Server) getLookWallpaper(w http.ResponseWriter, r *http.Request) {
	st := s.lookSt()
	st.mu.Lock()
	b, id := st.wall, st.wallID
	st.mu.Unlock()
	serveLook(w, r, b, id)
}

func (s *Server) getLookPicture(w http.ResponseWriter, r *http.Request) {
	s.serveLookPicture(w, r, s.cfg.Get().Look.Picture)
}

// serveLookPicture answers with the picture in lookDir ("" = 404).
func (s *Server) serveLookPicture(w http.ResponseWriter, r *http.Request, id string) {
	if id == "" {
		serveLook(w, r, nil, "")
		return
	}
	b, err := os.ReadFile(filepath.Join(s.lookDir(), id))
	if err != nil {
		logf("look: the picture is gone: %v", withoutPath(err))
	}
	serveLook(w, r, b, id)
}

// serveLook writes an image of this PC's look (JPEG or PNG) with its id as the ETag; http.ServeContent answers 304.
func serveLook(w http.ResponseWriter, r *http.Request, b []byte, id string) {
	if len(b) == 0 {
		writeErr(w, http.StatusNotFound, "this PC has none")
		return
	}
	lookDeadline(w)
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	if sniffImage(b) == "png" {
		h.Set("Content-Type", "image/png")
	}
	h.Set("ETag", `"`+id+`"`)
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

// lookDir holds the pictures, beside the folder of received files (which is emptied by itself). The demo has its own: its
// settings name none of the real ones.
func (s *Server) lookDir() string {
	if s.opt.Demo && s.opt.FilesDir == "" {
		return filepath.Join(os.TempDir(), "orbithread-demo-look")
	}
	return filepath.Join(filepath.Dir(s.filesDir()), "Look")
}

// putLookPicture: PUT /api/look/picture, a PNG or JPEG → the new look.
func (s *Server) putLookPicture(w http.ResponseWriter, r *http.Request) {
	s.takeLookPicture(w, r, func(id string) bool {
		return s.setLook(w, r, func(l *config.Look) { l.Picture = id })
	})
}

// takeLookPicture reads the picture sent in r, saves it and hands its id to set, which keeps it and answers (false:
// it couldn't).
func (s *Server) takeLookPicture(w http.ResponseWriter, r *http.Request, set func(id string) bool) {
	const tooBig = "a picture can be 12 MB at most"
	if r.ContentLength > lookPictureMax {
		writeErr(w, http.StatusRequestEntityTooLarge, tooBig)
		return
	}
	lookDeadline(w)
	data, err := io.ReadAll(&rateReader{r: r.Body, rc: http.NewResponseController(w), start: time.Now()})
	if _, over := errors.AsType[*http.MaxBytesError](err); over || len(data) > lookPictureMax {
		writeErr(w, http.StatusRequestEntityTooLarge, tooBig)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "upload failed")
		return
	}
	st := s.lookSt() // locked only now: a slow upload holds up nobody
	st.work.Lock()
	defer st.work.Unlock()
	id, err := s.saveLookPicture(data, !strings.HasSuffix(r.URL.Path, "/wallpaper"))
	switch {
	case errors.Is(err, errLookPixels):
		writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	case errors.Is(err, errLookSave):
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, "not a PNG or JPEG picture")
		return
	}
	if set(id) {
		logf("look: new picture (%d bytes sent)", len(data))
	}
	s.cleanLookPictures()
}

var errLookSave = errors.New("couldn't save the picture")

// saveLookPicture draws a picture again from its pixels, so nothing else of the file stays, and saves it in lookDir.
// The caller holds lookState.work until the settings name it.
func (s *Server) saveLookPicture(data []byte, transparent bool) (id string, err error) {
	img, err := lookImage(data, transparent)
	if err != nil {
		return "", err
	}
	id = lookID(img)
	if err := config.WriteAtomic(filepath.Join(s.lookDir(), id), img); err != nil {
		logf("look: picture: %v", withoutPath(err))
		return "", errLookSave
	}
	return id, nil
}

// deleteLookPicture: DELETE /api/look/picture → the new look: the drawing again.
func (s *Server) deleteLookPicture(w http.ResponseWriter, r *http.Request) {
	st := s.lookSt()
	st.work.Lock()
	defer st.work.Unlock()
	if s.setLook(w, r, func(l *config.Look) { l.Picture = "" }) {
		s.cleanLookPictures()
	}
}

// cleanLookPictures deletes the pictures in lookDir that neither this PC's look nor a device's names. The caller holds
// lookState.work: one just saved isn't named yet.
func (s *Server) cleanLookPictures() {
	c := s.cfg.Get()
	keep := map[string]bool{c.Look.Picture: true}
	for _, l := range c.Looks {
		keep[l.Picture] = true
		keep[l.Wallpaper] = true
	}
	des, _ := os.ReadDir(s.lookDir())
	for _, e := range des {
		if n := e.Name(); !keep[n] && config.ValidLookPicture(n) {
			os.Remove(filepath.Join(s.lookDir(), n))
		}
	}
}
