// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Images in clipboard sync (PROTOCOL 41). A copied image (no text on the clipboard: text wins) goes out as PNG:
// the bytes are staged in this agent's uploads like a shared file (files/<id>-Clipboard.png, deleted after 15 min)
// and the `clipboard` Msg carries only a reference ({fileId, via, size, sha256, width, height}); receivers fetch it
// with GET /api/files/{fileId} from `via`. Only devices whose clipboard permission here is "allow" get it, each its
// own Msg, and only they may download that staged file (clipGrants). Images over 8 MB as PNG are halved (up to three
// times) until they fit; over 16 megapixels, or with 16 bits a channel, they aren't sent. Echo suppression uses the "px:" pixel key (SHA-256 of the size and RGB
// pixels, the screenshot dedupe key) in the same last-clip slot as text hashes.

const (
	clipImageMax     = 8 << 20  // bytes of the PNG sent
	clipImagePixels  = 16 << 20 // decoded pixels (width × height) of an image clip: ≤ 64 MB as 8-bit RGBA
	clipImageHalves  = 3        // times a too-big image is halved before it is skipped
	clipImageName    = "Clipboard.png"
	clipThumbSide    = 160 // px, the history's thumbnail
	clipImageFetches = 2   // image clips fetched at once (more are dropped: a newer one would win anyway)
)

// Injectable for tests.
var (
	clipImageTTL   = 15 * time.Minute // a staged image clip waits this long for its receivers (phone inboxes: 10 min)
	clipImageFetch = 2 * time.Minute  // one fetch of an image clip from `via`
)

// ImageClipboard is the image side of the clipboard (PROTOCOL 41); the platform Desktop has it, tests' fakes may.
type ImageClipboard interface {
	ClipboardImage() ([]byte, error) // PNG; nil = no image (or a private clip, never read)
	SetClipboardImage(png []byte) error
}

func (platformDesktop) ClipboardImage() ([]byte, error)  { return platform.ClipboardImage() }
func (platformDesktop) SetClipboardImage(b []byte) error { return platform.SetClipboardImage(b) }

// imageClip is this server's image clipboard; nil when the Desktop has none.
func (s *Server) imageClip() ImageClipboard {
	ic, _ := s.opt.Desktop.(ImageClipboard)
	return ic
}

// decodeClipImage decodes a PNG within clipImagePixels; 16-bit PNGs (8 bytes a pixel decoded) are refused.
func decodeClipImage(b []byte) (image.Image, error) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("not a PNG image")
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width*c.Height > clipImagePixels {
		return nil, fmt.Errorf("image too large (%d×%d)", c.Width, c.Height)
	}
	switch c.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		return nil, errors.New("16-bit images aren't sent")
	}
	return png.Decode(bytes.NewReader(b))
}

// fitClipImage keeps data when it is at most clipImageMax bytes, else halves the image (best compression) until it
// fits, at most clipImageHalves times.
func fitClipImage(data []byte, img image.Image) ([]byte, image.Image, error) {
	for range clipImageHalves {
		if len(data) <= clipImageMax {
			return data, img, nil
		}
		b := img.Bounds()
		if b.Dx() < 2 || b.Dy() < 2 {
			break
		}
		img = scaleImage(img, b.Dx()/2, b.Dy()/2)
		var out bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img); err != nil {
			return nil, nil, err
		}
		data = out.Bytes()
	}
	if len(data) <= clipImageMax {
		return data, img, nil
	}
	return nil, nil, errors.New("image too large, even halved")
}

// scaleImage shrinks img to w×h (both ≥ 1, at most its own size) by averaging the source pixels each one covers.
// RGBA and NRGBA images (what PNGs and bitmaps decode to) are read in place, keeping their kind; anything else is
// converted to NRGBA first.
func scaleImage(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	var pix []byte
	var stride int
	var dst image.Image
	var dpix []byte
	var dstride int
	sw, sh := b.Dx(), b.Dy()
	w, h = max(1, min(w, sw)), max(1, min(h, sh))
	switch m := img.(type) {
	case *image.RGBA:
		pix, stride = m.Pix[m.PixOffset(b.Min.X, b.Min.Y):], m.Stride
		d := image.NewRGBA(image.Rect(0, 0, w, h))
		dst, dpix, dstride = d, d.Pix, d.Stride
	case *image.NRGBA:
		pix, stride = m.Pix[m.PixOffset(b.Min.X, b.Min.Y):], m.Stride
		d := image.NewNRGBA(image.Rect(0, 0, w, h))
		dst, dpix, dstride = d, d.Pix, d.Stride
	default:
		src := image.NewNRGBA(image.Rect(0, 0, sw, sh))
		draw.Draw(src, src.Rect, img, b.Min, draw.Src)
		return scaleImage(src, w, h)
	}
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				row := pix[sy*stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4]
					sum[0] += int(p[0])
					sum[1] += int(p[1])
					sum[2] += int(p[2])
					sum[3] += int(p[3])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			d := dpix[y*dstride+x*4:]
			d[0], d[1], d[2], d[3] = byte(sum[0]/n), byte(sum[1]/n), byte(sum[2]/n), byte(sum[3]/n)
		}
	}
	return dst
}

// clipThumb is a small PNG of img (≤ clipThumbSide px a side) as a data: URL for the history list.
func clipThumb(img image.Image) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > clipThumbSide || h > clipThumbSide {
		if w >= h {
			w, h = clipThumbSide, max(1, h*clipThumbSide/w)
		} else {
			w, h = max(1, w*clipThumbSide/h), clipThumbSide
		}
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, scaleImage(img, w, h)); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}

// clipRecipients are the paired phones and PCs whose clipboard permission here is "allow": "*" for an image clip.
func clipRecipients(c config.Config) []string {
	var out []string
	for _, d := range c.Devices {
		if (d.Agent() || isPhoneKind(d.Kind)) && peerFor(d).Can(auth.PermClipboard) == auth.Allow {
			out = append(out, d.ID)
		}
	}
	return out
}

// ---- staged image clips: who may download them (PROTOCOL 41) ----

const uploadOwnersMax = 4096

// clipGrants: for each image clip staged here, the devices that may fetch it (GET /api/files/{id} refuses everyone
// else, files permission or not) until it expires; and who uploaded what (a phone's image clip names its own
// upload, never someone else's).
type clipGrants struct {
	mu     sync.Mutex
	staged map[string]clipGrant
	owners map[string]uploadOwner
}

type clipGrant struct {
	to  map[string]bool
	exp time.Time
}

type uploadOwner struct {
	dev string
	at  time.Time
}

var clipGrantsOf sync.Map // *Server → *clipGrants

func (s *Server) grants() *clipGrants {
	v, _ := clipGrantsOf.LoadOrStore(s, &clipGrants{staged: map[string]clipGrant{}, owners: map[string]uploadOwner{}})
	return v.(*clipGrants)
}

// grantClip makes upload id an image clip only the devices to may download, until clipImageTTL.
func (s *Server) grantClip(id string, to []string) {
	g := s.grants()
	set := make(map[string]bool, len(to))
	for _, d := range to {
		set[d] = true
	}
	g.mu.Lock()
	g.staged[id] = clipGrant{to: set, exp: s.opt.Now().Add(clipImageTTL)}
	g.mu.Unlock()
}

// peerID is the authenticated device of r ("" for none).
func peerID(r *http.Request) string {
	if p := peerOf(r); p != nil {
		return p.DeviceID
	}
	return ""
}

// clipDownloadOK: upload id may go to device dev — always for a plain upload, for an image clip only to its
// recipients and before it expires.
func (s *Server) clipDownloadOK(id, dev string) bool {
	g := s.grants()
	g.mu.Lock()
	defer g.mu.Unlock()
	c, isClip := g.staged[id]
	return !isClip || c.to[dev] && s.opt.Now().Before(c.exp)
}

// noteUpload remembers that device dev uploaded id (POST /api/files).
func (s *Server) noteUpload(id, dev string) {
	g := s.grants()
	now := s.opt.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, o := range g.owners {
		if now.Sub(o.at) > fileTTL || len(g.owners) >= uploadOwnersMax {
			delete(g.owners, k)
		}
	}
	g.owners[id] = uploadOwner{dev, now}
}

// uploadedBy is the device that uploaded id here ("" when unknown).
func (s *Server) uploadedBy(id string) string {
	g := s.grants()
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.owners[id].dev
}

// syncClipImage is syncClipboard for a clip without text: the image (if any) goes to every device and into the
// history, unless it is our own write echoing back.
func (s *Server) syncClipImage(cfg config.Config) {
	ic := s.imageClip()
	if ic == nil || cfg.ClipImagesOff {
		return
	}
	raw, err := ic.ClipboardImage()
	if err != nil {
		if !errors.Is(err, platform.ErrUnsupported) {
			logf("clipboard sync: image: %v", err)
		}
		return
	}
	if len(raw) == 0 {
		return
	}
	img, err := decodeClipImage(raw)
	if err != nil {
		logf("clipboard sync: image skipped: %v", err)
		return
	}
	key := pixelKey(img)
	if !cfg.ClipboardSync { // history only
		if !s.clip.takeOwn(key) {
			if data, fit, err := fitClipImage(raw, img); err == nil {
				s.recordClipImage(data, fit, cfg.ID, cfg.Name)
			}
		}
		return
	}
	if !s.clip.remember(key) {
		return
	}
	s.clip.bump()
	data, fit, err := fitClipImage(raw, img)
	if err != nil {
		logf("clipboard sync: image skipped: %v", err)
		return
	}
	s.recordClipImage(data, fit, cfg.ID, cfg.Name)
	to := s.clipImageTakers(cfg, int64(len(data)))
	if len(to) == 0 { // nobody may take it: nothing staged
		return
	}
	if err := s.sendClipImage("", to, data, fit, true); err != nil {
		logf("clipboard sync: image: %v", err)
	}
}

// sendClipImage stages data (a PNG of img) once and sends it as an image clip to each device of to ("*" = every
// clipRecipients), one Msg each: only they may download it. origin as in withOrigin ("" = remote: this agent).
func (s *Server) sendClipImage(origin string, to []string, data []byte, img image.Image, auto bool) error {
	var ids []string
	for _, t := range to {
		if t == model.MsgToAll {
			ids = append(ids, s.clipImageTakers(s.cfg.Get(), int64(len(data)))...)
		} else if c := s.clipPair(t); c.Images && int64(len(data)) <= c.ImageMax {
			ids = append(ids, t)
		}
	}
	slices.Sort(ids)
	if ids = slices.Compact(ids); len(ids) == 0 {
		return errors.New("no device may receive clipboard images from this PC (clipboard permission)")
	}
	id, n, err := s.stageBytes(clipImageName, data)
	if err != nil {
		return fmt.Errorf("couldn't keep the image for sending: %w", err)
	}
	s.grantClip(id, ids)
	s.opt.After(clipImageTTL, func() { s.dropStaged(id) })
	sum := sha256.Sum256(data)
	b := img.Bounds()
	body := model.ClipboardBody{Auto: auto, Hash: pixelKey(img), Image: &model.ClipImage{FileID: id, Via: s.cfg.ID(),
		Size: n, SHA256: hex.EncodeToString(sum[:]), Width: b.Dx(), Height: b.Dy()}}
	for _, t := range ids {
		s.send(withOrigin(s.newMsg(model.MsgClipboard, t, body), origin))
	}
	return nil
}

// startFetch takes one of the clipImageFetches slots; false when all are busy. endFetch gives it back.
func (c *clipState) startFetch() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fetch >= clipImageFetches {
		return false
	}
	c.fetch++
	return true
}

func (c *clipState) endFetch() {
	c.mu.Lock()
	c.fetch--
	c.mu.Unlock()
}

// dropStaged deletes a staged upload early (an image clip whose receivers had their time) and its grant.
func (s *Server) dropStaged(id string) {
	if p, _, found := s.findFile(id); found {
		os.Remove(p)
	}
	g := s.grants()
	g.mu.Lock()
	delete(g.staged, id)
	g.mu.Unlock()
}

// clipboardImage is this PC's clipboard image ready to send (fitted); nil when it holds none.
func (s *Server) clipboardImage() ([]byte, image.Image, error) {
	ic := s.imageClip()
	if ic == nil || s.cfg.Get().ClipImagesOff {
		return nil, nil, nil
	}
	raw, err := ic.ClipboardImage()
	if err != nil || len(raw) == 0 {
		if errors.Is(err, platform.ErrUnsupported) {
			err = nil
		}
		return nil, nil, err
	}
	img, err := decodeClipImage(raw)
	if err != nil {
		return nil, nil, err
	}
	return fitClipImage(raw, img)
}

// sendClipboardImageTo sends this PC's clipboard image on purpose (tray, Ctrl+K, dashboard) to each of to; false
// when the clipboard holds no image (err then says why not, if it had one).
func (s *Server) sendClipboardImageTo(origin string, to ...string) (bool, error) {
	data, img, err := s.clipboardImage()
	if err != nil || data == nil || len(to) == 0 {
		return false, err
	}
	return true, s.sendClipImage(origin, to, data, img, false)
}

// receiveClipImage applies a received image clip (PROTOCOL 41): like a text clip (permission, sync switch, echo),
// fetched in the background from `via`, which must be the sender, the PC that relayed the message, or this PC
// holding the sender's own upload (a phone's image: it then becomes an image clip only this PC's clipboard
// recipients may download, like one copied here). The SHA-256 is required.
func (s *Server) receiveClipImage(b model.ClipboardBody, fromID, relayedBy, fromName string) {
	cfg := s.cfg.Get()
	ref := b.Image
	if !validFileID(ref.FileID) || ref.Size <= 0 || ref.Size > clipImageMax || ref.Via == "" || !sha256Hex(ref.SHA256) ||
		ref.Via == cfg.ID && s.uploadedBy(ref.FileID) != fromID ||
		ref.Via != cfg.ID && ref.Via != fromID && ref.Via != relayedBy {
		logf("clipboard: refused an image clip with a bad reference")
		return
	}
	if ref.Via == cfg.ID { // the PCs this message is relayed to fetch it here
		s.grantClip(ref.FileID, slices.DeleteFunc(s.clipImageTakers(cfg, ref.Size), func(d string) bool { return d == fromID }))
		s.opt.After(clipImageTTL, func() { s.dropStaged(ref.FileID) })
	}
	if s.opt.Demo || cfg.ClipImagesOff || s.imageClip() == nil || b.Auto && !cfg.ClipboardSync {
		return
	}
	if !s.clipAllowed(fromID, !b.Auto) {
		logf("clipboard: refused an image from a device without the clipboard permission")
		return
	}
	if b.Hash != "" && s.clip.isLast(b.Hash) {
		return // already on this clipboard
	}
	if !s.clip.startFetch() {
		logf("clipboard: an image from %s skipped: %d images already on their way", fromName, clipImageFetches)
		return
	}
	gen := s.clip.bump()
	go func() {
		defer s.clip.endFetch()
		data, err := s.fetchClipImage(*ref)
		var img image.Image
		if err == nil {
			img, err = decodeClipImage(data)
		}
		if err != nil {
			logf("clipboard: an image from %s: %v", fromName, err)
			if !b.Auto {
				s.notify(platform.Note{Device: fromName, Title: "Couldn't copy the image", Text: err.Error(), Silent: true})
			}
			return
		}
		s.applyClipImage(data, img, gen, fromID, fromName, !b.Auto, !b.Sensitive)
	}()
}

// applyClipImage puts a received image on the clipboard unless a newer clip came in meanwhile (gen) or it is there
// already; toast: name the sender in a notification; history: keep it in the clipboard history.
func (s *Server) applyClipImage(data []byte, img image.Image, gen uint64, fromID, fromName string, toast, history bool) {
	key := pixelKey(img)
	if !s.clip.rememberIf(key, gen) {
		return
	}
	if err := s.imageClip().SetClipboardImage(data); err != nil {
		logf("clipboard: image: %v", err)
		return
	}
	if history {
		s.recordClipImage(data, img, fromID, fromName)
	}
	if toast {
		b := img.Bounds()
		s.notify(platform.Note{Device: fromName, Title: "Image copied to the clipboard", Text: fmt.Sprintf("%d × %d", b.Dx(), b.Dy()), Silent: true})
	}
}

// fetchClipImage reads an image clip's PNG from our own uploads or GET /api/files/{id} on `via`, checking its size
// and SHA-256.
func (s *Server) fetchClipImage(ref model.ClipImage) ([]byte, error) {
	var src io.Reader
	if ref.Via == s.cfg.ID() {
		p, _, found := s.findFile(ref.FileID)
		if !found {
			return nil, errors.New("the image is gone")
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		src = f
	} else {
		dev, found := s.reg.Device(ref.Via)
		if !found || !dev.Agent || dev.Host == "" {
			return nil, errors.New("the PC holding the image isn't reachable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), clipImageFetch)
		defer cancel()
		port := cmp.Or(dev.Port, model.DefaultPort)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"http://"+net.JoinHostPort(dev.Host, strconv.Itoa(port))+"/api/files/"+ref.FileID, nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.opt.Client.Do(req) // the agent transport adds our token for that agent
		if err != nil {
			return nil, fmt.Errorf("couldn't reach %s", dev.Name)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s answered HTTP %d", dev.Name, resp.StatusCode)
		}
		src = resp.Body
	}
	data, err := io.ReadAll(io.LimitReader(src, clipImageMax+1))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != ref.Size || !strings.EqualFold(hex.EncodeToString(sum[:]), ref.SHA256) {
		return nil, errors.New("not the announced image")
	}
	return data, nil
}

// sha256Hex: 64 hex digits.
func sha256Hex(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}
