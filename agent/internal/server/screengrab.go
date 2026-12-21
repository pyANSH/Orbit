// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Grab a PC's screen (PROTOCOL 31.2): POST /api/screen/shot for paired phones and PCs with screen_view ("ask"
// prompts here), refused while this PC is locked or on a secure desktop, at most 6 a minute per device, always
// shown on the island and logged. POST /api/devices/{id}/screen/shot (local) asks another PC for one and saves it
// in the screenshots folder (PROTOCOL 29.3) with an island card.

const (
	maxGrab       = 40 << 20
	grabsPerMin   = 6
	grabCardTTL   = 8 * time.Second
	grabTransfer  = 5 * time.Minute // 40 MB over Bluetooth
	maxGrabPixels = 128 << 20       // "all" displays together

	grabCardPrefix = "grab:" // "Screenshot taken by …": ahead of other cards (island_cards.go)
)

// screenLocked is injectable for tests.
var screenLocked = platform.ScreenLocked

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/screen/shot", s.devSoft(auth.PermScreenView, s.screenShot)) // "ask" prompts inside
		s.mux.Handle("POST /api/devices/{id}/screen/shot", s.localOnly(s.deviceShot))
	})
}

type shotReq struct {
	Display string `json:"display"` // primary | all | a display index
	Format  string `json:"format"`  // png | jpeg
}

func parseShotReq(r *http.Request) (shotReq, error) {
	var in shotReq
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			return in, errors.New("invalid JSON")
		}
	}
	in.Display, in.Format = cmp.Or(strings.TrimSpace(in.Display), "primary"), cmp.Or(strings.ToLower(in.Format), "png")
	if in.Format == "jpg" {
		in.Format = "jpeg"
	}
	if in.Format != "png" && in.Format != "jpeg" {
		return in, errors.New(`format must be "png" or "jpeg"`)
	}
	if in.Display != "primary" && in.Display != "all" {
		if n, err := strconv.Atoi(in.Display); err != nil || n < 0 || n > 64 {
			return in, errors.New(`display must be "primary", "all" or a display id`)
		}
	}
	return in, nil
}

func (s *Server) lockedErr() *apiError {
	return &apiError{http.StatusConflict, s.cfg.Name() + " is locked"}
}

// screenShot: POST /api/screen/shot {"display","format"} → the image.
func (s *Server) screenShot(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	p := peerOf(r)
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	in, err := parseShotReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	who := p.DeviceID
	if p.Local {
		who = "local"
	}
	if !s.pcs().grabs.Allow(who, grabsPerMin, s.opt.Now()) { // before any prompt: a device can't flood the dialog
		writeErr(w, http.StatusTooManyRequests, "at most 6 screenshots a minute")
		return
	}
	if !s.opt.Demo && screenLocked() {
		e := s.lockedErr()
		writeErr(w, e.code, e.msg)
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(consentWait + grabTransfer))
	if !p.Local && !s.allowed(p, auth.PermScreenView, "take a screenshot of this screen") {
		writeErr(w, http.StatusForbidden, permMessage(p, auth.PermScreenView))
		return
	}
	data, ct, aerr := s.grabEncoded(in)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	name := "this PC"
	if !p.Local {
		name = cleanLabel(p.Name, 32)
	}
	s.ShowCard(platform.IslandCard{ID: grabCardPrefix + config.RandomHex(4), Kind: "info", Icon: "monitor",
		Title: "Screenshot taken by " + name, Until: time.Now().Add(grabCardTTL)}, nil)
	logf("screen: screenshot taken by %s (%d bytes)", name, len(data))
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// grabEncoded captures the displays and encodes them (PNG over 40 MB falls back to JPEG).
func (s *Server) grabEncoded(in shotReq) ([]byte, string, *apiError) {
	img, aerr := s.grabDisplays(in.Display)
	if aerr != nil {
		return nil, "", aerr
	}
	var b bytes.Buffer
	if in.Format == "png" {
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err == nil && b.Len() <= maxGrab {
			return b.Bytes(), "image/png", nil
		}
		b.Reset()
	}
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, "", &apiError{http.StatusInternalServerError, "couldn't encode the screenshot"}
	}
	if b.Len() > maxGrab {
		return nil, "", &apiError{http.StatusRequestEntityTooLarge, "the screenshot is larger than 40 MB"}
	}
	return b.Bytes(), "image/jpeg", nil
}

// grabDisplays captures one display ("primary", an index) or all of them side by side as on the desktop.
func (s *Server) grabDisplays(display string) (*image.RGBA, *apiError) {
	mons, err := s.opt.Screen.Monitors()
	if err != nil || len(mons) == 0 {
		return nil, &apiError{http.StatusServiceUnavailable, "this PC can't take screenshots"}
	}
	var pick []platform.Monitor
	switch display {
	case "primary":
		i := slices.IndexFunc(mons, func(m platform.Monitor) bool { return m.Primary })
		pick = []platform.Monitor{mons[max(i, 0)]}
	case "all":
		pick = mons
	default:
		n, _ := strconv.Atoi(display)
		i := slices.IndexFunc(mons, func(m platform.Monitor) bool { return m.Index == n })
		if i < 0 {
			return nil, &apiError{http.StatusBadRequest, "no such display"}
		}
		pick = []platform.Monitor{mons[i]}
	}
	runtime.LockOSThread() // GDI objects stay with the thread that made them
	defer runtime.UnlockOSThread()
	imgs := make([]*image.RGBA, 0, len(pick))
	for _, m := range pick {
		g, err := s.opt.Screen.Open(m, 1)
		if err != nil {
			return nil, s.grabErr(err)
		}
		img, err := g.Grab()
		if err == nil {
			img = cloneRGBA(img) // the grabber reuses its buffer
		}
		g.Close()
		if err != nil {
			return nil, s.grabErr(err)
		}
		imgs = append(imgs, img)
	}
	if len(imgs) == 1 {
		return imgs[0], nil
	}
	out := composeShots(imgs, pick, runtime.GOOS == "windows")
	if out == nil {
		return nil, &apiError{http.StatusRequestEntityTooLarge, "the displays together are too large"}
	}
	return out, nil
}

// grabErr: a capture that fails is the lock screen or a secure desktop when that is what's in front.
func (s *Server) grabErr(err error) *apiError {
	if !s.opt.Demo && screenLocked() {
		return s.lockedErr()
	}
	return &apiError{http.StatusConflict, "couldn't capture the screen (" + s.cfg.Name() + " may be locked)"}
}

func cloneRGBA(img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, img.Rect.Dx(), img.Rect.Dy()))
	draw.Draw(out, out.Rect, img, img.Rect.Min, draw.Src)
	return out
}

// composeShots puts the displays' pictures together: at their desktop positions when those are pixels (Windows),
// else left to right in desktop order, tops aligned (macOS positions are points, not pixels). nil = too large.
func composeShots(imgs []*image.RGBA, mons []platform.Monitor, atXY bool) *image.RGBA {
	rects := make([]image.Rectangle, len(imgs))
	if atXY {
		for i, im := range imgs {
			rects[i] = image.Rect(mons[i].X, mons[i].Y, mons[i].X+im.Rect.Dx(), mons[i].Y+im.Rect.Dy())
		}
	} else {
		order := make([]int, len(imgs))
		for i := range order {
			order[i] = i
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(mons[a].X, mons[b].X) })
		x := 0
		for _, i := range order {
			rects[i] = image.Rect(x, 0, x+imgs[i].Rect.Dx(), imgs[i].Rect.Dy())
			x += imgs[i].Rect.Dx()
		}
	}
	bound := rects[0]
	for _, r := range rects[1:] {
		bound = bound.Union(r)
	}
	if bound.Dx() <= 0 || bound.Dy() <= 0 || bound.Dx()*bound.Dy() > maxGrabPixels {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, bound.Dx(), bound.Dy()))
	for i, im := range imgs {
		draw.Draw(out, rects[i].Sub(bound.Min), im, im.Rect.Min, draw.Src)
	}
	return out
}

// ---- from this PC's dashboard: another PC's screen, saved here ----

// deviceShot: POST /api/devices/{id}/screen/shot {"display","format"} (local) → {"ok","name","path"}: the other PC's
// screenshot saved in the screenshots folder, shown as an island card with Open / Show / Copy.
func (s *Server) deviceShot(w http.ResponseWriter, r *http.Request) {
	in, err := parseShotReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dev, found := s.reg.Device(r.PathValue("id"))
	var data []byte
	var aerr *apiError
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
		return
	case dev.Source == "self", dev.Agent && s.opt.Demo: // demo: other PCs show this agent's fake screen
		if aerr = s.screenOn(); aerr == nil {
			data, _, aerr = s.grabEncoded(in)
		}
	case !dev.Agent:
		writeErr(w, http.StatusBadRequest, "only PCs share their screen")
		return
	case dev.Host == "":
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	default:
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + grabTransfer + 5*time.Second))
		data, aerr = s.fetchShot(r.Context(), dev, in)
	}
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	ext := sniffImage(data)
	if ext != "png" && ext != "jpg" {
		writeErr(w, http.StatusBadGateway, dev.Name+" didn't send an image")
		return
	}
	name := grabName(dev, ext, s.opt.Now())
	if s.opt.Demo {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "path": ""})
		return
	}
	dir := s.shotFolder(s.cfg.Get().Screenshots)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't create the screenshots folder")
		return
	}
	res, qerr := s.quota().reserve("", false, dir, int64(len(data)), s.opt.Now())
	if qerr != nil {
		writeErr(w, qerr.code, qerr.msg)
		return
	}
	if int64(len(data)) > res.limit {
		res.settle(0)
		writeErr(w, http.StatusInsufficientStorage, "not enough free space for the screenshot")
		return
	}
	path, err := writeShot(dir, name, data)
	if err != nil {
		res.settle(0)
		logf("screenshot: save: %v", err)
		writeErr(w, http.StatusInternalServerError, "couldn't save the screenshot")
		return
	}
	res.settle(int64(len(data)))
	s.noteLatestShot(path, devLabel(dev))
	s.imageCard("Screenshot of "+cleanLabel(devLabel(dev), 32), "monitor", path, data, ext)
	logf("screen: screenshot of another PC saved (%d bytes)", len(data))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": filepath.Base(path), "path": path})
}

// grabName is "<PC name> <yyyy-mm-dd HH.MM.SS>.<ext>" (PROTOCOL 31.2). Not shotName: that would take ".SS" for an
// extension and unescape a "%" in the PC's name.
func grabName(d model.Device, ext string, now time.Time) string {
	label := strings.NewReplacer("/", " ", `\`, " ").Replace(cleanLabel(devLabel(d), 40)) // a "/" isn't a folder here
	return cleanName(label + " " + now.Local().Format("2006-01-02 15.04.05") + "." + ext)
}

func devLabel(d model.Device) string { return cmp.Or(strings.TrimSpace(d.Name), d.ID) }

// fetchShot asks another agent for its screenshot as this PC (its pairing token).
func (s *Server) fetchShot(ctx context.Context, dev model.Device, in shotReq) ([]byte, *apiError) {
	ctx, cancel := context.WithTimeout(ctx, consentWait+grabTransfer)
	defer cancel()
	body, _ := json.Marshal(in)
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))), Path: "/api/screen/shot"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, "Couldn't reach " + dev.Name}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, &apiError{http.StatusBadGateway, "this PC isn't paired with " + dev.Name + " — pair them first"}
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, &apiError{http.StatusNotImplemented, "Update Orbithread on " + dev.Name + " to take screenshots"}
	default:
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
		code := resp.StatusCode
		if code < 400 || code > 599 {
			code = http.StatusBadGateway
		}
		return nil, &apiError{code, cmp.Or(cleanLabel(e.Error, 200), dev.Name+" refused the screenshot")}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGrab+1))
	if err != nil {
		return nil, &apiError{http.StatusBadGateway, "the screenshot didn't arrive"}
	}
	if len(data) > maxGrab {
		return nil, &apiError{http.StatusBadGateway, "the screenshot is larger than 40 MB"}
	}
	return data, nil
}
