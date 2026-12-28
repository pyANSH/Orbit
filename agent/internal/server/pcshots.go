// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/compat"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// PC screenshots (PROTOCOL 31.1, 31.3): screenshots taken on this PC go onto the clipboard of every paired device, as
// an image clip (PROTOCOL 41, clipimages.go): nothing is saved there unless it is pasted. They are part of "Files and
// photos": off with the files feature, and with clipboard sync or its images off. The folder watch finds the saved
// ones (new files in the system's screenshots folder); one only copied (Win+Shift+S) is a copied image like any
// other. The latest screenshot received here (from a phone or a PC, or grabbed from another PC) is one click away:
// GET /api/phone/screenshots/latest and …/open.

const (
	pcShotMax      = 25 << 20
	pcShotAge      = 60 * time.Second
	pcShotDedupe   = 10 * time.Minute
	maxShotListing = 4096 // files looked at per listing (a Desktop full of files)
)

// Injectable for tests.
var (
	pcShotPoll     = time.Second
	pcShotDirs     = platform.ScreenshotDirs
	pcShotIsSystem = platform.IsSystemScreenshot
	shotShow       = platform.ShowInFolder
	shotPin        = platform.PinFolder
	pinOS          = runtime.GOOS == "windows" // Explorer's Quick Access (macOS: the menu bar item instead)
)

type latestShot struct {
	path, from string
	at         time.Time
}

type pcShotState struct {
	mu     sync.Mutex
	stop   context.CancelFunc // the folder watchers; nil = off
	latest *latestShot
	pinMu  sync.Mutex
	dedupe shotDedupe
	grabs  auth.Limiter // POST /api/screen/shot per device (screengrab.go)
}

var pcShotsOf sync.Map // *Server → *pcShotState

func (s *Server) pcs() *pcShotState {
	v, _ := pcShotsOf.LoadOrStore(s, &pcShotState{grabs: auth.Limiter{Window: time.Minute}})
	return v.(*pcShotState)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/pc/screenshots", s.localOnly(s.getPCShots))
		s.mux.Handle("PUT /api/pc/screenshots", s.localOnly(s.putPCShots))
		s.mux.Handle("GET /api/phone/screenshots/latest", s.localOnly(s.getLatestShot))
		s.mux.Handle("POST /api/phone/screenshots/latest/open", s.localOnly(s.openLatestShot))
		if !s.opt.Demo {
			s.cfg.Watch(func(old, new config.Config) {
				if pcShotsGo(old) != pcShotsGo(new) {
					s.syncPCShots()
				}
			})
			s.syncPCShots()
		}
	})
}

// shotTargetKind: screenshots go to paired phones (and tablets) and paired PCs.
func shotTargetKind(d config.Device) bool { return isPhoneKind(d.Kind) || d.Agent() }

// pcShotsOn: the setting is on, and so is "Files and photos", which it is part of.
func pcShotsOn(c config.Config) bool {
	return c.PCShots.On && !slices.Contains(c.FeaturesOff, "files")
}

// pcShotsGo: new screenshots go somewhere: the setting is on, this PC shares copied images, and a paired device takes
// them.
func pcShotsGo(c config.Config) bool {
	return pcShotsOn(c) && c.ClipboardSync && !c.ClipImagesOff && len(clipRecipients(c)) > 0
}

// syncPCShots runs the folder watchers while screenshots go somewhere.
func (s *Server) syncPCShots() {
	cfg := s.cfg.Get()
	want := pcShotsGo(cfg) && !s.opt.Demo && !s.saverOn() // Orbit power saver: none sent by themselves (orbitsaver.go)
	st := s.pcs()
	st.mu.Lock()
	defer st.mu.Unlock()
	switch {
	case want && st.stop == nil:
		ctx, cancel := context.WithCancel(context.Background())
		st.stop = cancel
		for _, dir := range pcShotDirs() {
			go s.runShotWatch(ctx, dir)
		}
		logf("pc screenshots: watching")
	case !want && st.stop != nil:
		st.stop()
		st.stop = nil
		logf("pc screenshots: stopped")
	}
}

// listShots lists the regular image files in dir (links, folders and anything over the size cap left out).
func listShots(dir string) []shotEntry {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	des, _ := f.ReadDir(maxShotListing)
	out := make([]shotEntry, 0, len(des))
	for _, e := range des {
		if !e.Type().IsRegular() || !shotExt(e.Name()) {
			continue
		}
		fi, err := e.Info() // Lstat: never follows a link
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > pcShotMax {
			continue
		}
		out = append(out, shotEntry{Name: e.Name(), Size: fi.Size(), Mod: fi.ModTime()})
	}
	return out
}

func (s *Server) runShotWatch(ctx context.Context, dir string) {
	t := time.NewTicker(pcShotPoll)
	defer t.Stop()
	var sc shotScan
	for {
		for _, name := range sc.step(listShots(dir), time.Now(), pcShotAge) {
			if path := filepath.Join(dir, name); pcShotIsSystem(path) {
				s.sendShotFile(path)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// readImageFile reads a regular file (not a link) of at most max bytes.
func readImageFile(path string, max int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if fi.Size() > max {
		return nil, errors.New("too large")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = errors.New("too large")
	}
	return b, err
}

// sendShotFile sends a new screenshot file (PNG or JPEG by its bytes) to every device's clipboard, once: not again
// within 10 minutes, nor when it was just copied too (the Snipping Tool does both: clipboard sync carried it).
func (s *Server) sendShotFile(path string) {
	data, err := readImageFile(path, pcShotMax)
	if err != nil {
		logf("pc screenshots: skipped one (%v)", err)
		return
	}
	var img image.Image
	switch sniffImage(data) {
	case "png":
		img, err = decodeBounded(data, png.DecodeConfig, png.Decode)
	case "jpg":
		img, err = decodeBounded(data, jpeg.DecodeConfig, jpeg.Decode)
	default:
		return
	}
	if err != nil {
		logf("pc screenshots: skipped one (%v)", err)
		return
	}
	cfg, key := s.cfg.Get(), pixelKey(img)
	if !pcShotsGo(cfg) || !s.pcs().dedupe.first(key, s.opt.Now(), pcShotDedupe) {
		return
	}
	clips, phones := s.shotRecipients(cfg)
	if len(phones) > 0 {
		s.sendPhoneShot(phones, data)
	}
	if s.clip.isLast(key) {
		return
	}
	if _, err := decodeClipImage(data); err != nil { // a JPEG, or a PNG deeper than a clip may be: as a plain PNG
		b := img.Bounds()
		img = scaleImage(img, b.Dx(), b.Dy())
		var out bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img); err != nil {
			return
		}
		data = out.Bytes()
	}
	data, fit, err := fitClipImage(data, img)
	if err == nil {
		s.clip.remember(key) // the same picture coming back from a device, or copied here next, isn't new
		s.recordClipImage(data, fit, cfg.ID, cfg.Name)
		if len(clips) > 0 {
			err = s.sendClipImage(model.OriginLocal, clips, data, fit, true)
		}
	}
	if err != nil {
		logf("pc screenshots: one not sent: %v", err)
	}
}

// iPhones save a screenshot separately, even if the same snip was also copied.
func (s *Server) shotRecipients(c config.Config) (clips, phones []string) {
	for _, id := range s.clipImageTakers(c, 0) {
		rep, ok := s.reg.Report(id)
		if !ok || compat.PeerOS(rep.Kind, rep.OS) != compat.IOS {
			clips = append(clips, id)
			continue
		}
		if d, ok := c.Device(id); ok && rep.PCShots && peerFor(d).Can(auth.PermFiles) == auth.Allow {
			phones = append(phones, id)
		}
	}
	return
}

func (s *Server) sendPhoneShot(to []string, data []byte) {
	ext := sniffImage(data)
	mime := "image/png"
	if ext == "jpg" {
		mime = "image/jpeg"
	}
	name := "Screenshot " + s.now().Format("2006-01-02 150405") + "." + ext
	id, n, err := s.stageBytes(name, data)
	if err != nil {
		logf("pc screenshots: %v", err)
		return
	}
	s.grantClip(id, to)
	s.opt.After(clipImageTTL, func() { s.dropStaged(id) })
	sum := sha256.Sum256(data)
	b := model.PCShotBody{Name: name, Size: n, SHA256: hex.EncodeToString(sum[:]), Mime: mime, FileID: id, Via: s.cfg.ID()}
	for _, phone := range to {
		s.send(withOrigin(s.newMsg(model.MsgPCShot, phone, b), model.OriginLocal))
	}
}

// decodeBounded decodes an image only when it is within the clipboard's pixel limit.
func decodeBounded(b []byte, cfg func(io.Reader) (image.Config, error), dec func(io.Reader) (image.Image, error)) (image.Image, error) {
	c, err := cfg(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width*c.Height > platform.MaxClipboardPixels {
		return nil, errors.New("image too large")
	}
	return dec(bytes.NewReader(b))
}

// stageBytes stores data in this agent's uploads as POST /api/files would (files/<id>-<name>, 2 h, the total quota
// of 19.6 without a per-device limit: the user at this PC) → the file id and size.
func (s *Server) stageBytes(name string, data []byte) (string, int64, error) {
	dir := s.filesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	res, aerr := s.quota().reserve("", false, dir, int64(len(data)), s.opt.Now())
	if aerr != nil {
		return "", 0, errors.New(aerr.msg)
	}
	if int64(len(data)) > res.limit {
		res.settle(0)
		return "", 0, errors.New("over quota")
	}
	id := config.RandomHex(8)
	tmp := filepath.Join(dir, "."+id+".part")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		res.settle(0)
		return "", 0, err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, id+"-"+cleanName(name)))
	}
	if err != nil {
		res.settle(0)
		os.Remove(tmp)
		return "", 0, err
	}
	res.settle(int64(len(data)))
	return id, int64(len(data)), nil
}

// ---- settings (local) ----

type pcShotDevJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`   // phone | pc
	Status string `json:"status"` // always "" (who refused one, before 5.2)
	Error  string `json:"error"`  // always ""
}

type pcShotsView struct {
	On        bool            `json:"on"`
	Targets   []string        `json:"targets"`   // the paired devices whose clipboard they go to: all that take images
	Devices   []pcShotDevJSON `json:"devices"`   // the same, with their names
	Clipboard bool            `json:"clipboard"` // ones only copied go too, as a copied image (Windows)
	Folders   []string        `json:"folders"`   // where new screenshots are looked for
}

func (s *Server) pcShotsView(c config.Config) pcShotsView {
	v := pcShotsView{On: pcShotsOn(c), Targets: []string{}, Devices: []pcShotDevJSON{}, Clipboard: runtime.GOOS == "windows",
		Folders: []string{}}
	clips, phones := s.shotRecipients(c)
	for _, id := range append(clips, phones...) {
		d, _ := c.Device(id)
		kind := "phone"
		if d.Agent() {
			kind = "pc"
		}
		v.Targets = append(v.Targets, id)
		v.Devices = append(v.Devices, pcShotDevJSON{ID: id, Name: d.Name, Kind: kind})
	}
	if !s.opt.Demo {
		v.Folders = append(v.Folders, pcShotDirs()...)
	}
	return v
}

// getPCShots: GET /api/pc/screenshots (local).
func (s *Server) getPCShots(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pcShotsView(s.cfg.Get()))
}

// putPCShots: PUT /api/pc/screenshots {"on"} (local) → the GET body. "targets", the devices picked before 5.2, is
// taken and left alone: they go to every device.
func (s *Server) putPCShots(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		On      *bool     `json:"on"`
		Targets *[]string `json:"targets"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On != nil {
		if _, err := st.Update(func(c *config.Config) error { c.PCShots.On = *in.On; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
			return
		}
	}
	if trial(r) {
		ok(w)
		return
	}
	s.getPCShots(w, r)
}

// ---- latest received screenshot (local) ----

// noteLatestShot remembers a screenshot just saved into the folder (from a phone, or grabbed from a PC).
func (s *Server) noteLatestShot(path, from string) {
	st := s.pcs()
	st.mu.Lock()
	st.latest = &latestShot{path: path, from: from, at: s.opt.Now()}
	st.mu.Unlock()
}

// inFolder reports whether path is a regular file (not a link) directly inside dir.
func inFolder(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.ContainsAny(rel, `/\`) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular()
}

// latestShotNow is the newest screenshot in the folder: the one remembered if it is still there, else the newest
// image file in it (from "").
func (s *Server) latestShotNow() (latestShot, bool) {
	dir := s.shotFolder(s.cfg.Get().Screenshots)
	st := s.pcs()
	st.mu.Lock()
	l := st.latest
	st.mu.Unlock()
	if l != nil && inFolder(dir, l.path) {
		return *l, true
	}
	var best shotEntry
	for _, f := range listShots(dir) {
		if strings.HasPrefix(f.Name, ".") || !inFolder(dir, filepath.Join(dir, f.Name)) {
			continue
		}
		if best.Name == "" || f.Mod.After(best.Mod) {
			best = f
		}
	}
	if best.Name == "" {
		return latestShot{}, false
	}
	return latestShot{path: filepath.Join(dir, best.Name), at: best.Mod}, true
}

// getLatestShot: GET /api/phone/screenshots/latest (local) → {"name","path","from","at"} or 404.
func (s *Server) getLatestShot(w http.ResponseWriter, r *http.Request) {
	l, found := s.latestShotNow()
	if !found {
		writeErr(w, http.StatusNotFound, "no screenshots yet")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": filepath.Base(l.path), "path": l.path, "from": l.from, "at": l.at.UTC()})
}

// openLatestShot: POST /api/phone/screenshots/latest/open (local) opens it in the default viewer.
func (s *Server) openLatestShot(w http.ResponseWriter, r *http.Request) {
	l, found := s.latestShotNow()
	if !found {
		writeErr(w, http.StatusNotFound, "no screenshots yet")
		return
	}
	if !s.opt.Demo {
		if err := shotOpen(l.path); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't open it")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": filepath.Base(l.path)})
}

// OpenShotsFolder opens the received-screenshots folder (the macOS menu bar's "Open phone screenshots").
func (s *Server) OpenShotsFolder() error {
	dir := s.shotFolder(s.cfg.Get().Screenshots)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return shotOpen(dir)
}

// ---- Quick Access pin (Windows, PROTOCOL 31.3) ----

// syncShotPin pins the screenshots folder once a screenshot was saved there (saved = that folder) and unpins
// what Orbit pinned when saving is turned off or the folder changed (saved = ""). It runs in the background.
func (s *Server) syncShotPin(saved string) {
	if !pinOS || s.opt.Demo {
		return
	}
	s.goBG(func() {
		st := s.pcs()
		st.pinMu.Lock()
		defer st.pinMu.Unlock()
		sc := s.cfg.Get().Screenshots
		want := ""
		if !sc.Off && !sc.NoSave {
			want = s.shotFolder(sc)
		}
		pinned := sc.Pinned
		if pinned != "" && !strings.EqualFold(filepath.Clean(pinned), filepath.Clean(want)) {
			if err := shotPin(pinned, false); err != nil {
				logf("screenshots: unpin: %v", err)
			}
			pinned = ""
		}
		if pinned == "" && want != "" && saved != "" && strings.EqualFold(filepath.Clean(saved), filepath.Clean(want)) {
			if err := shotPin(want, true); err != nil {
				logf("screenshots: pin: %v", err)
			} else {
				pinned = want
			}
		}
		if pinned != sc.Pinned {
			s.cfg.Update(func(c *config.Config) error { c.Screenshots.Pinned = pinned; return nil })
		}
	})
}
