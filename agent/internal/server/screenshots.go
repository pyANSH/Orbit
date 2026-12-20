// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Screenshots from phones (PROTOCOL 29.2, 29.3): a paired phone posts each new screenshot; this PC checks that the
// bytes are a PNG, JPEG or WebP (by signature, never by name), counts them against the file quota (19.6), saves
// them into the screenshots folder under a cleaned name with the image's own extension (marked as downloaded),
// optionally copies them to the clipboard, and shows an island card "Screenshot from <phone>" with Copy / Open / Show.
// Paired PCs send theirs the same way to POST /api/shots/in (PROTOCOL 31.4), handled by the same settings.

const (
	maxShot       = 25 << 20
	shotIOLimit   = 10 * time.Minute // 25 MB over Bluetooth
	shotCardTTL   = 2 * time.Minute
	shotFolderDir = "Orbit Screenshots"
)

// Injectable for tests.
var (
	shotClipboard = platform.SetClipboardImagePrivate // never in clipboard history or sync (PROTOCOL 31.4)
	shotOpen      = platform.OpenPath
	shotPictures  = platform.PicturesDir
)

// shotSem lets two screenshots be read at a time (each is held in memory, ≤ 25 MB).
var shotSem = make(chan struct{}, 2)

// A slow upload can't hold a slot: after shotGrace it must have averaged shotMinRate, and no read may wait longer
// than shotIdle (vars for tests). A legitimate 25 MB over Bluetooth (≥ 100 KB/s) is far above both.
var (
	shotGrace   = 20 * time.Second
	shotIdle    = 20 * time.Second
	shotMinRate = int64(16 << 10)  // bytes per second
	shotWait    = 30 * time.Second // waiting for a slot
)

// maxHeldShots: unsaved screenshots kept in memory for their card's Copy (newest first; the rest drop their bytes).
const maxHeldShots = 3

// heldShots keeps the bytes of unsaved screenshots for Copy, at most maxHeldShots, each until its card expires.
type heldShots struct {
	mu   sync.Mutex
	ids  []string // oldest first
	data map[string][]byte
}

var shotsHeld = &heldShots{data: map[string][]byte{}}

func (h *heldShots) put(id string, b []byte, ttl time.Duration) {
	h.mu.Lock()
	h.ids = append(h.ids, id)
	h.data[id] = b
	for len(h.ids) > maxHeldShots {
		delete(h.data, h.ids[0])
		h.ids = h.ids[1:]
	}
	h.mu.Unlock()
	time.AfterFunc(ttl, func() { h.drop(id) })
}

func (h *heldShots) get(id string) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.data[id]
}

func (h *heldShots) drop(id string) {
	h.mu.Lock()
	delete(h.data, id)
	h.ids = slices.DeleteFunc(h.ids, func(x string) bool { return x == id })
	h.mu.Unlock()
}

// rateReader fails a body that stalls (each read gets shotIdle) or trickles below shotMinRate after shotGrace.
type rateReader struct {
	r     io.Reader
	rc    *http.ResponseController
	start time.Time
	n     int64
}

var errTooSlow = errors.New("upload too slow")

func (x *rateReader) Read(p []byte) (int, error) {
	if el := time.Since(x.start); el > shotGrace && x.n < int64((el-shotGrace).Seconds()*float64(shotMinRate)) {
		return 0, errTooSlow
	}
	x.rc.SetReadDeadline(time.Now().Add(shotIdle))
	n, err := x.r.Read(p)
	x.n += int64(n)
	return n, err
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/phone/screenshot", s.devSoft(auth.PermFiles, s.postScreenshot)) // "ask" prompts inside, phones only
		s.mux.Handle("POST /api/shots/in", s.devSoft(auth.PermFiles, s.postShotIn))             // the same from paired PCs
		s.mux.Handle("GET /api/phone/screenshots", s.localOnly(s.getScreenshots))
		s.mux.Handle("PUT /api/phone/screenshots", s.localOnly(s.putScreenshots))
	})
}

// sniffImage names the image type by its signature: "png", "jpg", "webp", or "" for anything else.
func sniffImage(b []byte) string {
	switch {
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "jpg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

// shotName is the saved file name: the phone's name cleaned (no folders, control or bidi characters, reserved
// names), its extension replaced by the sniffed one; no name → "Screenshot <date time>".
func shotName(raw, ext string, now time.Time) string {
	name, err := url.QueryUnescape(raw)
	if err != nil {
		name = raw
	}
	name = cleanName(name)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	stem = strings.TrimRight(stem, " .")
	if strings.TrimSpace(raw) == "" || stem == "" || stem == "file" || stem == "_" {
		stem = "Screenshot " + now.Local().Format("2006-01-02 15.04.05")
	}
	return cleanName(stem + "." + ext)
}

func (s *Server) defaultShotFolder() string { return filepath.Join(shotPictures(), shotFolderDir) }

// shotFolder is where screenshots go: their own folder (chosen before there was one for all files), else the one files
// are saved to (PROTOCOL 60.4), else the default.
func (s *Server) shotFolder(c config.Screenshots) string {
	if c.Folder != "" && config.ValidScreenshotsFolder(c.Folder) { // a hand-edited UNC path falls back too
		return c.Folder
	}
	if dir := s.filesFolder(); dir != "" {
		return dir
	}
	return s.defaultShotFolder()
}

// clipPNG is the image as PNG for the clipboard (nil: WebP, or not decodable within the size limit).
func clipPNG(data []byte, ext string) []byte {
	var cfg image.Config
	var err error
	switch ext {
	case "png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "jpg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	default:
		return nil
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > platform.MaxClipboardPixels {
		return nil
	}
	if ext == "png" {
		return data
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return nil
	}
	return b.Bytes()
}

// postScreenshot: POST /api/phone/screenshot (perm files, phones only), X-Orbit-Name, body = the image →
// {"ok":true,"saved":"<name>"|"","clipboard":bool}.
func (s *Server) postScreenshot(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones send screenshots")
		return
	}
	s.receiveShot(w, r, p, "phone")
}

// postShotIn: POST /api/shots/in (perm files, paired PCs only) — a screenshot taken on another PC (PROTOCOL 31.4),
// exactly like a phone's.
func (s *Server) postShotIn(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p == nil || p.Local || !auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only paired PCs send screenshots here")
		return
	}
	s.receiveShot(w, r, p, "monitor")
}

// receiveShot reads, checks and keeps a screenshot from a paired device per the §29.3 settings.
func (s *Server) receiveShot(w http.ResponseWriter, r *http.Request, p *auth.Peer, icon string) {
	rc := http.NewResponseController(w) // 25 MB over Bluetooth, and an "ask" prompt (30 s)
	rc.SetReadDeadline(time.Now().Add(shotIOLimit))
	rc.SetWriteDeadline(time.Now().Add(shotIOLimit))
	sc := s.cfg.Get().Screenshots
	switch {
	case sc.Off:
		writeErr(w, http.StatusConflict, "Screenshots from phones is off on "+s.cfg.Name())
		return
	case r.ContentLength > maxShot:
		writeErr(w, http.StatusRequestEntityTooLarge, "screenshots are limited to 25 MB")
		return
	case !s.permit(w, r, auth.PermFiles, "send a screenshot to this PC"):
		return
	}
	wait := time.NewTimer(shotWait)
	defer wait.Stop()
	select {
	case shotSem <- struct{}{}:
		defer func() { <-shotSem }()
	case <-wait.C:
		writeErr(w, http.StatusServiceUnavailable, "busy receiving other screenshots; try again")
		return
	case <-r.Context().Done():
		return
	}
	dir := s.filesDir()
	if !sc.NoSave {
		dir = s.shotFolder(sc)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		// The screenshots folder can't be made (Pictures moved to a drive that is gone, a folder setting that no
		// longer exists): the screenshot still arrives, next to the received files, instead of being refused.
		fb := s.filesDir()
		if fb == dir || os.MkdirAll(fb, 0o700) != nil {
			logf("screenshot: folder: %v", err)
			writeErr(w, http.StatusInternalServerError, "couldn't create the screenshots folder")
			return
		}
		logf("screenshot: folder: %v; saving to %s instead", err, fb)
		dir = fb
	}
	now := s.opt.Now()
	dev, perDevice := quotaKey(p)
	res, aerr := s.quota().reserve(dev, perDevice, dir, r.ContentLength, now)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	settled := false
	defer func() {
		if !settled {
			res.settle(0)
		}
	}()
	limit := min(res.limit, maxShot)
	data, err := io.ReadAll(io.LimitReader(&rateReader{r: r.Body, rc: rc, start: time.Now()}, limit+1))
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig || len(data) > maxShot {
		writeErr(w, http.StatusRequestEntityTooLarge, "screenshots are limited to 25 MB")
		return
	}
	switch {
	case errors.Is(err, errTooSlow):
		writeErr(w, http.StatusRequestTimeout, "the upload was too slow")
		return
	case err != nil:
		writeErr(w, http.StatusBadRequest, "upload failed")
		return
	case int64(len(data)) > limit:
		writeErr(w, http.StatusInsufficientStorage, "the screenshot is larger than this PC accepts right now (quota or free space)")
		return
	}
	ext := sniffImage(data)
	if ext == "" {
		writeErr(w, http.StatusUnsupportedMediaType, "not a PNG, JPEG or WebP image")
		return
	}
	res.settle(int64(len(data)))
	settled = true
	name := shotName(r.Header.Get(nameHeader), ext, now)
	path, saved := "", ""
	if !sc.NoSave {
		var err error
		if path, err = writeShot(dir, name, data); err != nil {
			logf("screenshot: save: %v", err)
			writeErr(w, http.StatusInternalServerError, "couldn't save the screenshot")
			return
		}
		saved = filepath.Base(path)
		s.noteLatestShot(path, p.Name) // GET /api/phone/screenshots/latest (PROTOCOL 31.3)
		s.syncShotPin(dir)             // pinned to Quick Access once (Windows)
	}
	clip := false
	if !sc.NoClipboard && p.Can(auth.PermClipboard) == auth.Allow {
		if img := clipPNG(data, ext); img != nil {
			if err := shotClipboard(img); err != nil {
				logf("screenshot: clipboard: %v", err)
			} else {
				clip = true
			}
		}
	}
	s.imageCard("Screenshot from "+cleanLabel(p.Name, 32), icon, path, data, ext)
	logf("screenshot from %s received (%d bytes)", p.Name, len(data))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "saved": saved, "clipboard": clip})
}

// writeShot saves data as dir/name (or "name (1).ext", …), marked as downloaded from the internet.
func writeShot(dir, name string, data []byte) (string, error) {
	path, f, err := createUnique(dir, name)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = markDownloaded(path)
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// imageCard shows an image card: Copy first (PNG / JPEG, PROTOCOL 31.4), then Open and Show (a saved file). Copy
// puts it on the clipboard as a private clip (not in clipboard history or sync).
func (s *Server) imageCard(title, icon, path string, data []byte, ext string) {
	var buttons []platform.IslandButton
	canCopy := ext == "png" || ext == "jpg"
	if canCopy {
		buttons = append(buttons, platform.IslandButton{ID: "copy", Label: "Copy", Primary: true})
	} else {
		data = nil
	}
	if path != "" {
		buttons = append(buttons, platform.IslandButton{ID: "open", Label: "Open", Primary: !canCopy},
			platform.IslandButton{ID: "show", Label: "Show"}) // PROTOCOL 31.3
	}
	id := "shot:" + config.RandomHex(6)
	if path == "" && data != nil { // Copy reads the saved file again; an unsaved one is held (bounded, until the card goes)
		shotsHeld.put(id, data, shotCardTTL)
	}
	data = nil
	text := filepath.Base(path)
	if path == "" {
		text = "Not saved (Settings → Clipboard & screenshots)"
	}
	s.ShowCard(platform.IslandCard{ID: id, Kind: "info", Icon: icon, Title: title, Text: text, Buttons: buttons, Until: time.Now().Add(shotCardTTL)},
		func(button string) {
			switch button {
			case "open":
				if err := shotOpen(path); err != nil {
					logf("screenshot: open: %v", err)
				}
			case "show":
				if err := shotShow(path); err != nil {
					logf("screenshot: show: %v", err)
				}
			case "copy":
				b := shotsHeld.get(id)
				if path != "" {
					var err error
					if b, err = readShot(path); err != nil {
						logf("screenshot: copy: %v", err)
						return
					}
				}
				if b == nil {
					return // dropped: newer unsaved screenshots, or the card expired
				}
				if img := clipPNG(b, sniffImage(b)); img != nil {
					if err := shotClipboard(img); err != nil {
						logf("screenshot: copy: %v", err)
					}
				}
			}
		})
}

// readShot reads a saved screenshot back (≤ maxShot).
func readShot(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxShot+1))
	if err == nil && len(b) > maxShot {
		err = errors.New("too large")
	}
	return b, err
}

type shotsView struct {
	On            bool   `json:"on"`
	Clipboard     bool   `json:"clipboard"`
	Save          bool   `json:"save"`
	Folder        string `json:"folder"`
	DefaultFolder string `json:"defaultFolder"`
}

func (s *Server) shotsView(c config.Screenshots) shotsView {
	return shotsView{On: !c.Off, Clipboard: !c.NoClipboard, Save: !c.NoSave, Folder: s.shotFolder(c),
		DefaultFolder: s.defaultShotFolder()}
}

// getScreenshots: GET /api/phone/screenshots (local) → the settings.
func (s *Server) getScreenshots(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.shotsView(s.cfg.Get().Screenshots))
}

// putScreenshots: PUT /api/phone/screenshots (local) with any subset of on / clipboard / save / folder ("" = the
// default; else an absolute path, created on first use).
func (s *Server) putScreenshots(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		On        *bool   `json:"on"`
		Clipboard *bool   `json:"clipboard"`
		Save      *bool   `json:"save"`
		Folder    *string `json:"folder"`
	}
	if !decode(w, r, &in) {
		return
	}
	folder := ""
	if in.Folder != nil {
		var good bool
		if folder, good = cleanSaveFolder(*in.Folder, s.defaultShotFolder()); !good {
			writeErr(w, http.StatusBadRequest, "the folder must be a full path")
			return
		}
	}
	c, err := st.Update(func(c *config.Config) error {
		sc := &c.Screenshots
		if in.On != nil {
			sc.Off = !*in.On
		}
		if in.Clipboard != nil {
			sc.NoClipboard = !*in.Clipboard
		}
		if in.Save != nil {
			sc.NoSave = !*in.Save
		}
		if in.Folder != nil {
			sc.Folder = folder
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.syncShotPin("") // saving off or another folder: Orbit's Quick Access pin goes (PROTOCOL 31.3)
	writeJSON(w, http.StatusOK, s.shotsView(c.Screenshots))
}
