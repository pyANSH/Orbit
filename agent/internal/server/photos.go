// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Your phone's photos on this PC (PROTOCOL 45). The phone is only ever an HTTP client, so the dashboard's request
// becomes a photos_req message to the phone (origin "local": the user at this PC asked) and the handler waits for
// the phone to post the answer to POST /api/phone/photos/{req} (a page of items with their thumbnails, or an error)
// or /api/phone/photos/{req}/file (one photo's bytes, streamed straight through to the dashboard or into
// Downloads\Orbit). A request id is single use, bound to the phone it was sent to, and only lives while someone here
// waits for it: nothing reaches this PC that the user at this PC didn't ask for. Whether the phone shares at all,
// and with which PCs, is the phone's own setting ("Share photos with", default off).

// Waits and limits (vars: tests shorten them).
var (
	photoListWait   = 25 * time.Second // a page: the phone gets the message (inbox long poll), reads MediaStore, posts
	photoGetWait    = 30 * time.Second // until the phone starts sending one photo
	photoDeleteWait = 3 * time.Minute  // the user confirms on the phone
	photoShow       = platform.ShowInFolder
)

const (
	maxPhotoPage    = 8 << 20   // one page's JSON, thumbnails inline (base64)
	maxPhotoThumb   = 256 << 10 // one thumbnail
	maxPhotoView    = 256 << 20 // a photo or video shown in the dashboard (saving goes up to maxFile)
	photoPageMax    = 100
	photoPageDef    = 60
	photoCacheBytes = 48 << 20 // thumbnails kept for the dashboard, all phones together
	maxPhotoReqs    = 8        // requests waiting for one phone at a time
	maxPhotoDelete  = 100
	photoIOLimit    = 30 * time.Minute // one photo or video through this PC
)

var (
	photoIDRe     = regexp.MustCompile(`^[iv][0-9]{1,19}$`)
	photoCursorRe = regexp.MustCompile(`^[0-9A-Za-z_.:-]{0,64}$`)
	photoReqRe    = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func validPhotoID(id string) bool { return photoIDRe.MatchString(id) }

// errPhotoTooBig / errPhotoGone: why the dashboard side stopped taking a photo's bytes (the phone's upload hears it).
var (
	errPhotoTooBig = errors.New("too big to show here; save it to this PC instead")
	errPhotoGone   = errors.New("nobody is waiting for this photo any more")
)

// photoFile is one photo's upload, handed from the phone's request to the dashboard's.
type photoFile struct {
	name, mime string
	size       int64 // -1 = unknown
	body       io.Reader
	done       chan error // the dashboard side's result (cap 1)
}

type photoAnswer struct {
	reply *model.PhotosReply
	file  *photoFile
}

type photoReq struct {
	id, phone, op string
	exp           time.Time
	ans           chan photoAnswer // cap 1
	quit          chan struct{}    // closed when the dashboard side stops waiting
	once          sync.Once
}

type photoHub struct {
	mu     sync.Mutex
	reqs   map[string]*photoReq
	thumbs thumbCache
}

var photoHubs sync.Map // *Server → *photoHub

func (s *Server) photos() *photoHub {
	v, _ := photoHubs.LoadOrStore(s, &photoHub{reqs: map[string]*photoReq{}})
	return v.(*photoHub)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m := s.mux
		// The phone's answers (any paired phone; each request is bound to the phone it went to).
		m.Handle("POST /api/phone/photos/{req}", s.dev("", s.postPhonePhotos))
		m.Handle("POST /api/phone/photos/{req}/file", s.dev("", s.postPhonePhotoFile))
		// This PC's dashboard.
		m.Handle("GET /api/devices/{id}/photos", s.localOnly(s.getDevicePhotos))
		m.Handle("GET /api/devices/{id}/photos/{mid}", s.localOnly(s.getDevicePhoto))
		m.Handle("GET /api/devices/{id}/photos/{mid}/thumb", s.localOnly(s.getDevicePhotoThumb))
		m.Handle("POST /api/devices/{id}/photos/{mid}/save", s.localOnly(s.saveDevicePhoto))
		m.Handle("POST /api/devices/{id}/photos/delete", s.localOnly(s.deleteDevicePhotos))
		m.Handle("POST /api/photos/show", s.localOnly(s.showSavedPhoto))
		s.cfg.Watch(s.photosConfig)
	})
}

// photoUpload: a photo's bytes from the phone; the body limit doesn't apply (the handler bounds what it copies).
func photoUpload(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/phone/photos/") && strings.HasSuffix(r.URL.Path, "/file")
}

// photosConfig forgets what an unpaired phone left here (waiting requests, thumbnails).
func (s *Server) photosConfig(old, new config.Config) {
	for _, od := range old.Devices {
		if _, ok := new.Device(od.ID); ok || !isPhoneKind(od.Kind) {
			continue
		}
		h := s.photos()
		h.mu.Lock()
		for id, q := range h.reqs {
			if q.phone == od.ID {
				delete(h.reqs, id)
			}
		}
		h.mu.Unlock()
		h.thumbs.dropPhone(od.ID)
	}
}

// ---- requests -----------------------------------------------------------------------------------------

// open registers a request to phone; 429 when too many already wait for it.
func (h *photoHub) open(phone, op string, ttl time.Duration, now time.Time) (*photoReq, *apiError) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for id, q := range h.reqs {
		if now.After(q.exp) {
			delete(h.reqs, id)
			continue
		}
		if q.phone == phone {
			n++
		}
	}
	if n >= maxPhotoReqs {
		return nil, &apiError{http.StatusTooManyRequests, "too many photo requests are waiting for this phone; try again in a moment"}
	}
	q := &photoReq{id: config.RandomHex(8), phone: phone, op: op, exp: now.Add(ttl), ans: make(chan photoAnswer, 1), quit: make(chan struct{})}
	h.reqs[q.id] = q
	return q, nil
}

// take hands request id to the phone answering it, once: unknown, expired, for another phone, or (file) not a get →
// nil.
func (h *photoHub) take(id, phone string, file bool, now time.Time) *photoReq {
	if !photoReqRe.MatchString(id) {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	q, ok := h.reqs[id]
	if !ok || q.phone != phone || now.After(q.exp) || file && q.op != model.PhotosGet {
		return nil
	}
	delete(h.reqs, id)
	return q
}

// finish: the dashboard side stopped waiting (answered, gave up or went away).
func (h *photoHub) finish(q *photoReq) {
	h.mu.Lock()
	delete(h.reqs, q.id)
	h.mu.Unlock()
	q.once.Do(func() { close(q.quit) })
}

// ask sends body to phone and waits up to wait for its answer. The caller must h.finish(q) when done with it (a
// file's bytes are read after ask returns).
func (s *Server) askPhone(ctx context.Context, phone config.Device, body model.PhotosReqBody, wait time.Duration) (*photoReq, photoAnswer, *apiError) {
	h := s.photos()
	q, aerr := h.open(phone.ID, body.Op, wait+5*time.Second, s.opt.Now())
	if aerr != nil {
		return nil, photoAnswer{}, aerr
	}
	body.Req = q.id
	s.send(withOrigin(s.newMsg(model.MsgPhotosReq, phone.ID, body), model.OriginLocal))
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case a := <-q.ans:
		if a.reply != nil && a.reply.Error != "" {
			return q, a, replyError(a.reply)
		}
		return q, a, nil
	case <-t.C:
		return q, photoAnswer{}, &apiError{http.StatusGatewayTimeout,
			cleanLabel(phone.Name, 48) + " didn't answer. Check that it's online and that Orbithread on it is up to date."}
	case <-ctx.Done():
		return q, photoAnswer{}, &apiError{http.StatusRequestTimeout, "cancelled"}
	}
}

// replyError is a phone's refusal as this PC's answer to the dashboard.
func replyError(r *model.PhotosReply) *apiError {
	code := r.Status
	switch code {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType, http.StatusNotImplemented, http.StatusServiceUnavailable:
	default:
		code = http.StatusBadGateway
	}
	return &apiError{code, cleanLabel(r.Error, 200)}
}

// ---- the phone's side -----------------------------------------------------------------------------------

// postPhonePhotos: POST /api/phone/photos/{req} (the phone it was sent to) — PhotosReply JSON for a list or delete
// request, or a refusal of any request.
func (s *Server) postPhonePhotos(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones answer photo requests")
		return
	}
	q := s.photos().take(r.PathValue("req"), p.DeviceID, false, s.opt.Now())
	if q == nil {
		writeErr(w, http.StatusNotFound, "no such photo request (it may have expired)")
		return
	}
	var rep model.PhotosReply
	if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
		rep = model.PhotosReply{Error: "The phone's answer couldn't be read", Status: http.StatusBadGateway}
		q.ans <- photoAnswer{reply: &rep}
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if rep.Error == "" && q.op == model.PhotosGet {
		rep = model.PhotosReply{Error: "The phone answered without the photo", Status: http.StatusBadGateway}
	}
	q.ans <- photoAnswer{reply: &rep}
	ok(w)
}

// postPhonePhotoFile: POST /api/phone/photos/{req}/file — one photo's bytes for a get request, X-Orbit-Name and
// Content-Type from the phone. Answers once the dashboard side has taken them all (or stopped).
func (s *Server) postPhonePhotoFile(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones answer photo requests")
		return
	}
	q := s.photos().take(r.PathValue("req"), p.DeviceID, true, s.opt.Now())
	if q == nil {
		writeErr(w, http.StatusNotFound, "no such photo request (it may have expired)")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(photoIOLimit))
	name, err := url.QueryUnescape(r.Header.Get(nameHeader))
	if err != nil {
		name = ""
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	f := &photoFile{name: name, mime: strings.ToLower(mt), size: r.ContentLength,
		body: &rateReader{r: r.Body, rc: rc, start: time.Now()}, done: make(chan error, 1)}
	select {
	case q.ans <- photoAnswer{file: f}:
	case <-q.quit:
		writeErr(w, http.StatusGone, errPhotoGone.Error())
		return
	}
	var res error
	select {
	case res = <-f.done:
	case <-q.quit:
		select {
		case res = <-f.done:
		default:
			res = errPhotoGone
		}
	case <-r.Context().Done():
		return
	}
	switch {
	case res == nil:
		ok(w)
	case errors.Is(res, errPhotoTooBig), errors.Is(res, errOverQuota):
		writeErr(w, http.StatusRequestEntityTooLarge, res.Error())
	case errors.Is(res, errTooSlow):
		writeErr(w, http.StatusRequestTimeout, "the upload was too slow")
	default:
		writeErr(w, http.StatusGone, res.Error())
	}
}

// ---- this PC's dashboard ----------------------------------------------------------------------------------

// getDevicePhotos: GET /api/devices/{id}/photos?before=&filter=&limit= → {"items":[PhotoItem…],"next"}. Each item's
// thumbnail stays here (GET …/{mid}/thumb); hasThumb says whether there is one.
func (s *Server) getDevicePhotos(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	qv := r.URL.Query()
	body := model.PhotosReqBody{Op: model.PhotosList, Before: qv.Get("before"), Filter: qv.Get("filter"), Limit: photoPageDef}
	if body.Filter == "" {
		body.Filter = "all"
	}
	if n := qv.Get("limit"); n != "" {
		v, err := strconv.Atoi(n)
		if err != nil || v < 1 || v > photoPageMax {
			writeErr(w, http.StatusBadRequest, "limit is 1 to 100")
			return
		}
		body.Limit = v
	}
	if !slices.Contains(model.PhotoFilters, body.Filter) {
		writeErr(w, http.StatusBadRequest, "filter is all, camera, screenshots or videos")
		return
	}
	if !photoCursorRe.MatchString(body.Before) {
		writeErr(w, http.StatusBadRequest, "invalid before")
		return
	}
	if s.readsPhone(d) {
		s.listPhonePhotos(w, r, d, body)
		return
	}
	h := s.photos()
	q, a, aerr := s.askPhone(r.Context(), d, body, photoListWait)
	if q != nil {
		defer h.finish(q)
	}
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if a.reply == nil { // a file for a list request can't happen (take refuses it); be safe
		writeErr(w, http.StatusBadGateway, "unexpected answer from the phone")
		return
	}
	items, next := s.cleanPage(d.ID, a.reply, body.Limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

// cleanPage keeps a page's valid items (at most limit, ids unique), cleans their text, keeps their thumbnails here.
func (s *Server) cleanPage(phone string, rep *model.PhotosReply, limit int) ([]model.PhotoItem, string) {
	items := make([]model.PhotoItem, 0, min(len(rep.Items), limit))
	seen := map[string]bool{}
	for _, it := range rep.Items {
		if len(items) >= limit {
			break
		}
		if !validPhotoID(it.ID) || seen[it.ID] {
			continue
		}
		seen[it.ID] = true
		it.Name = cleanName(it.Name)
		it.Mime = cleanMime(it.Mime)
		it.Album = cleanLabel(it.Album, 64)
		it.Video = it.ID[0] == 'v'
		it.W, it.H = max(it.W, 0), max(it.H, 0)
		it.Size, it.DurMs = max(it.Size, 0), max(it.DurMs, 0)
		if !it.Video {
			it.DurMs = 0
		}
		it.HasTh = false
		if len(it.Thumb) > 0 && len(it.Thumb) <= maxPhotoThumb && sniffImage(it.Thumb) != "" {
			s.photos().thumbs.put(phone, it.ID, it.Thumb)
			it.HasTh = true
		}
		it.Thumb = nil
		items = append(items, it)
	}
	next := rep.Next
	if !photoCursorRe.MatchString(next) || len(items) == 0 {
		next = ""
	}
	return items, next
}

// cleanMime is a type/subtype of image or video, else "".
func cleanMime(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	t, sub, ok := strings.Cut(m, "/")
	if !ok || (t != "image" && t != "video") || sub == "" || len(m) > 64 {
		return ""
	}
	for _, c := range sub {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || strings.ContainsRune("+-.", c)) {
			return ""
		}
	}
	return m
}

// viewTypes are the types the dashboard shows (anything else goes out as a download).
var viewTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true,
	"image/avif": true, "image/bmp": true, "video/mp4": true, "video/webm": true}

// photoTarget is the paired phone {id} and a valid photo id {mid} (404 / 400 otherwise).
func (s *Server) photoTarget(w http.ResponseWriter, r *http.Request) (config.Device, string, bool) {
	d, found := s.linkTarget(w, r)
	if !found {
		return d, "", false
	}
	mid := r.PathValue("mid")
	if !validPhotoID(mid) {
		writeErr(w, http.StatusBadRequest, "invalid photo id")
		return d, "", false
	}
	return d, mid, true
}

// fetchPhoto asks the phone for one photo and waits for its bytes to start. The caller reads f.body, sends its
// result on f.done and calls h.finish(q).
func (s *Server) fetchPhoto(w http.ResponseWriter, r *http.Request, d config.Device, mid string, view bool) (*photoReq, *photoFile, bool) {
	q, a, aerr := s.askPhone(r.Context(), d, model.PhotosReqBody{Op: model.PhotosGet, ID: mid, View: view}, photoGetWait)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return q, nil, false
	}
	if a.file == nil {
		writeErr(w, http.StatusBadGateway, "the phone answered without the photo")
		return q, nil, false
	}
	return q, a.file, true
}

// getDevicePhoto: GET /api/devices/{id}/photos/{mid}[?original=1] → the photo (a copy a browser can show; the
// original with original=1, as an attachment: a tile dragged out of the dashboard) or video, streamed from the
// phone. ≤ 256 MB.
func (s *Server) getDevicePhoto(w http.ResponseWriter, r *http.Request) {
	d, mid, ok := s.photoTarget(w, r)
	if !ok {
		return
	}
	original := r.URL.Query().Get("original") == "1"
	if s.readsPhone(d) {
		s.showPhonePhoto(w, r, d, mid, original)
		return
	}
	q, f, ok := s.fetchPhoto(w, r, d, mid, !original)
	if q != nil {
		defer s.photos().finish(q)
	}
	if !ok {
		return
	}
	if f.size > maxPhotoView {
		f.done <- errPhotoTooBig
		writeErr(w, http.StatusRequestEntityTooLarge, errPhotoTooBig.Error())
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(photoIOLimit))
	ct := f.mime
	if !viewTypes[ct] {
		ct = "application/octet-stream"
	}
	hd := w.Header()
	hd.Set("Content-Type", ct)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, max-age=600")
	disp := "inline"
	if original {
		disp = "attachment"
	}
	hd.Set("Content-Disposition", disp+"; filename*=UTF-8''"+rfc5987(photoName(f.name, f.mime, mid)))
	if f.size >= 0 {
		hd.Set("Content-Length", strconv.FormatInt(f.size, 10))
	}
	_, err := limitedCopy(w, f.body, maxPhotoView)
	if errors.Is(err, errOverQuota) {
		err = errPhotoTooBig
	}
	f.done <- err
}

// photoName is the name a photo is saved under: the phone's name cleaned and made safe, else "<id>.<ext>".
func photoName(raw, mimeType, mid string) string {
	name := safeName(raw)
	if strings.TrimSpace(raw) == "" || name == "file" {
		ext := ""
		if exts, _ := mime.ExtensionsByType(mimeType); len(exts) > 0 {
			ext = exts[0]
		}
		switch mimeType {
		case "image/jpeg":
			ext = ".jpg"
		case "video/mp4":
			ext = ".mp4"
		}
		name = safeName("Photo " + mid + ext)
	}
	return name
}

// saveDevicePhoto: POST /api/devices/{id}/photos/{mid}/save → the original saved into Downloads\Orbit (never
// overwriting) → {"ok":true,"name","path"}.
func (s *Server) saveDevicePhoto(w http.ResponseWriter, r *http.Request) {
	d, mid, ok := s.photoTarget(w, r)
	if !ok {
		return
	}
	if s.opt.Demo {
		writeErr(w, http.StatusConflict, "not in demo mode")
		return
	}
	dir := s.downloadsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't create the Downloads folder")
		return
	}
	if s.readsPhone(d) {
		s.savePhonePhoto(w, r, d, mid, dir)
		return
	}
	q, f, ok := s.fetchPhoto(w, r, d, mid, false)
	if q != nil {
		defer s.photos().finish(q)
	}
	if !ok {
		return
	}
	res, aerr := s.quota().reserve(d.ID, false, dir, f.size, s.opt.Now()) // the user here asked: no per-device cap
	if aerr != nil {
		f.done <- errors.New(aerr.msg)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	settled := false
	defer func() {
		if !settled {
			res.settle(0)
		}
	}()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(photoIOLimit))
	dst, out, err := createUnique(dir, photoName(f.name, f.mime, mid))
	if err != nil {
		f.done <- errPhotoGone
		writeErr(w, http.StatusInternalServerError, "couldn't save it")
		return
	}
	n, err := limitedCopy(out, f.body, res.limit)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = markDownloaded(dst)
	}
	f.done <- err
	if err != nil {
		os.Remove(dst)
		logf("photos: save from %s: %v", d.Name, err)
		switch {
		case errors.Is(err, errOverQuota):
			writeErr(w, http.StatusInsufficientStorage, "the file is larger than this PC accepts right now")
		case errors.Is(err, errTooSlow):
			writeErr(w, http.StatusRequestTimeout, "the transfer from the phone was too slow")
		default:
			writeErr(w, http.StatusBadGateway, "the transfer from the phone failed")
		}
		return
	}
	res.settle(n)
	settled = true
	logf("photos: saved one from %s (%d bytes)", d.Name, n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": filepath.Base(dst), "path": dst})
}

// getDevicePhotoThumb: GET /api/devices/{id}/photos/{mid}/thumb → the thumbnail from the last page that had it
// (404 when it isn't kept any more: list again).
func (s *Server) getDevicePhotoThumb(w http.ResponseWriter, r *http.Request) {
	d, mid, ok := s.photoTarget(w, r)
	if !ok {
		return
	}
	b := s.photos().thumbs.get(d.ID, mid)
	if b == nil {
		writeErr(w, http.StatusNotFound, "no thumbnail")
		return
	}
	ct := map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}[sniffImage(b)]
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(b)
}

// deleteDevicePhotos: POST /api/devices/{id}/photos/delete {"ids":[…]} → the phone asks its user (Android's own
// confirmation) → {"deleted":[…]} once they decided (up to 3 min).
func (s *Server) deleteDevicePhotos(w http.ResponseWriter, r *http.Request) {
	d, found := s.linkTarget(w, r)
	if !found {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs)))
	if len(ids) == 0 || len(ids) > maxPhotoDelete || !allOf(ids, validPhotoID) {
		writeErr(w, http.StatusBadRequest, "ids: 1 to 100 photo ids")
		return
	}
	if s.readsPhone(d) {
		writeErr(w, http.StatusNotImplemented, "Photos on an iPhone can only be deleted on the iPhone")
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(photoDeleteWait + 30*time.Second))
	q, a, aerr := s.askPhone(r.Context(), d, model.PhotosReqBody{Op: model.PhotosDelete, IDs: ids}, photoDeleteWait)
	if q != nil {
		defer s.photos().finish(q)
	}
	if aerr != nil {
		if aerr.code == http.StatusGatewayTimeout {
			aerr.msg = "Not deleted: nobody confirmed it on " + cleanLabel(d.Name, 48) + " in time"
		}
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	deleted := []string{}
	if a.reply != nil {
		for _, id := range a.reply.Deleted {
			if slices.Contains(ids, id) && !slices.Contains(deleted, id) {
				deleted = append(deleted, id)
				s.photos().thumbs.drop(d.ID, id)
			}
		}
	}
	logf("photos: %d deleted on %s", len(deleted), d.Name)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func allOf[T any](xs []T, f func(T) bool) bool {
	for _, x := range xs {
		if !f(x) {
			return false
		}
	}
	return true
}

// showSavedPhoto: POST /api/photos/show {"name"} → shows a saved photo in its folder (Explorer / Finder). Only a
// plain file name directly in Downloads\Orbit; links and folders are refused.
func (s *Server) showSavedPhoto(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, found := savedPhotoPath(s.downloadsDir(), in.Name)
	if !found {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if !s.opt.Demo {
		if err := photoShow(p); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't open the folder")
			return
		}
	}
	ok(w)
}

// savedPhotoPath is dir/name when name is a plain, safe file name of a regular file directly in dir.
func savedPhotoPath(dir, name string) (string, bool) {
	if name = plainName(name); name == "" || name != safeName(name) {
		return "", false
	}
	p := filepath.Join(dir, name)
	if filepath.Dir(p) != filepath.Clean(dir) {
		return "", false
	}
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	return p, true
}

// ---- thumbnails ---------------------------------------------------------------------------------------------

// thumbCache keeps the newest thumbnails of every phone, photoCacheBytes in all (least recently used dropped).
type thumbCache struct {
	mu    sync.Mutex
	ll    *list.List // front = newest
	m     map[string]*list.Element
	bytes int
}

type thumbEntry struct {
	key  string
	data []byte
}

func thumbKey(phone, id string) string { return phone + "\x00" + id }

func (c *thumbCache) put(phone, id string, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m, c.ll = map[string]*list.Element{}, list.New()
	}
	k := thumbKey(phone, id)
	if e, ok := c.m[k]; ok {
		c.bytes -= len(e.Value.(*thumbEntry).data)
		c.ll.Remove(e)
	}
	c.m[k] = c.ll.PushFront(&thumbEntry{k, b})
	c.bytes += len(b)
	for c.bytes > photoCacheBytes && c.ll.Len() > 0 {
		e := c.ll.Back()
		c.removeLocked(e)
	}
}

func (c *thumbCache) removeLocked(e *list.Element) {
	t := e.Value.(*thumbEntry)
	c.bytes -= len(t.data)
	delete(c.m, t.key)
	c.ll.Remove(e)
}

func (c *thumbCache) get(phone, id string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[thumbKey(phone, id)]
	if !ok {
		return nil
	}
	c.ll.MoveToFront(e)
	return e.Value.(*thumbEntry).data
}

func (c *thumbCache) drop(phone, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[thumbKey(phone, id)]; ok {
		c.removeLocked(e)
	}
}

func (c *thumbCache) dropPhone(phone string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.m {
		if strings.HasPrefix(k, phone+"\x00") {
			c.removeLocked(e)
		}
	}
}
