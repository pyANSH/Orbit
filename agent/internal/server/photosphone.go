// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"errors"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/iphone"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// An iPhone's app can't answer photo requests while it is closed, which is nearly always. This computer reads the
// photos itself when the iPhone trusts it (package iphone), the way Finder and Image Capture do (PROTOCOL 45.5). The
// phone is only read: deleting stays on the phone.

const (
	phonePhotosWait = 45 * time.Second
	photoRoot       = "/DCIM"
	thumbRoot       = "/PhotoData/Thumbnails/V2/DCIM"
	photoKeep       = 10 * time.Minute // a photo opened here is kept so a video can seek
)

// phoneFiles is what photosphone.go needs of *iphone.Files (tests replace it).
type phoneFiles interface {
	List(path string) ([]string, error)
	Infos(paths []string) ([]iphone.FileInfo, error)
	Copy(w io.Writer, path string, max int64) error
	Close()
}

// openPhoneFiles opens the only reachable phone (or tablet) that trusts this computer. A variable for tests.
var openPhoneFiles = func(ctx context.Context, tablet bool) (phoneFiles, error) {
	var found []iphone.Phone
	for _, p := range iphone.Phones(ctx) {
		if p.Tablet == tablet {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		return nil, errNoPhoneLink
	}
	return found[0].OpenFiles(ctx)
}

var (
	errNoPhoneLink = errors.New("no phone that trusts this computer")
	errManyPhones  = errors.New("more than one iPhone is paired")
)

type phonePhoto struct {
	id, path, folder, name string
	size                   int64
	made                   time.Time
}

// phoneLibrary remembers what was read from one phone, so paging and opening don't start over.
type phoneLibrary struct {
	mu     sync.Mutex // one request at a time: they share the phone's Wi-Fi
	files  map[string]phonePhoto
	byID   map[string]string // photo id → path
	opened string            // the photo in temp
	temp   string
	timer  *time.Timer
}

type libraryKey struct {
	s      *Server
	device string
}

var phoneLibraries sync.Map // libraryKey → *phoneLibrary

func (s *Server) phoneLibrary(device string) *phoneLibrary {
	v, _ := phoneLibraries.LoadOrStore(libraryKey{s, device}, &phoneLibrary{files: map[string]phonePhoto{}, byID: map[string]string{}})
	return v.(*phoneLibrary)
}

// readsPhone: d's photos are read by this computer, not asked of the app.
func (s *Server) readsPhone(d config.Device) bool {
	for _, v := range s.reg.Snapshot(false) {
		if v.ID == d.ID {
			return v.OS == "ios"
		}
	}
	return d.OS == "ios"
}

// openPhone opens d's photos. Nothing tells which phone in Orbithread is which one here, so with two there is no way to
// be sure they are d's.
func (s *Server) openPhone(ctx context.Context, d config.Device) (phoneFiles, error) {
	kind, n := cmp.Or(d.Kind, "phone"), 0
	for _, v := range s.reg.Snapshot(false) {
		if v.OS == "ios" && cmp.Or(v.Kind, "phone") == kind && v.Source == "report" {
			n++
		}
	}
	if n > 1 {
		return nil, errManyPhones
	}
	return openPhoneFiles(ctx, kind == "tablet")
}

func (s *Server) phoneLinkHelp(d config.Device, err error) *apiError {
	name := cleanLabel(d.Name, 48)
	if errors.Is(err, errNoPhoneLink) {
		app := "Finder"
		if runtime.GOOS == "windows" {
			app = "the Apple Devices app"
		}
		return &apiError{http.StatusConflict, "To see " + name + "’s photos, connect it with its cable once, tap Trust on it, then turn on “Show this iPhone when on Wi-Fi” in " + app + "."}
	}
	if errors.Is(err, errManyPhones) {
		return &apiError{http.StatusConflict, "Photos works with one paired iPhone and one paired iPad. Orbithread can’t tell yours apart."}
	}
	logf("photos: reading %s: %v", name, withoutPath(err))
	return &apiError{http.StatusBadGateway, name + " stopped answering. Keep it unlocked and on the same Wi-Fi, then try again."}
}

func photoIDOf(p string) string {
	h := fnv.New64a()
	h.Write([]byte(p))
	kind := "i"
	if photoVideo(p) {
		kind = "v"
	}
	return kind + strconv.FormatUint(h.Sum64()>>1, 10)
}

func photoVideo(name string) bool {
	return slices.Contains([]string{".mov", ".mp4", ".m4v"}, strings.ToLower(path.Ext(name)))
}

var phoneTypes = map[string]string{".heic": "image/heic", ".heif": "image/heif", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".dng": "image/x-adobe-dng", ".tiff": "image/tiff",
	".mov": "video/quicktime", ".mp4": "video/mp4", ".m4v": "video/mp4"}

// photoNames keeps what Photos would show of a folder: no side files, and a Live Photo's or an edit's pair once.
func photoNames(all []string) []string {
	has := map[string]bool{}
	for _, n := range all {
		if !photoVideo(n) {
			has[strings.TrimSuffix(n, path.Ext(n))] = true
		}
	}
	out := []string{}
	for _, n := range all {
		stem := strings.TrimSuffix(n, path.Ext(n))
		if phoneTypes[strings.ToLower(path.Ext(n))] == "" || photoVideo(n) && has[stem] {
			continue
		}
		if s, edit := strings.CutPrefix(stem, "IMG_E"); edit && has["IMG_"+s] {
			continue
		}
		out = append(out, n)
	}
	return out
}

func photoMatches(name, filter string) bool {
	switch filter {
	case "videos":
		return photoVideo(name)
	case "screenshots": // iOS keeps the camera's pictures as HEIC or JPEG
		return strings.EqualFold(path.Ext(name), ".png")
	case "camera":
		return strings.HasPrefix(name, "IMG_") && !strings.EqualFold(path.Ext(name), ".png")
	}
	return true
}

// page is limit photos older than the photo before ("" = the newest), folder by folder: iOS numbers them in order.
func (l *phoneLibrary) page(f phoneFiles, before, filter string, limit int) (out []phonePhoto, next string, err error) {
	folders, err := f.List(photoRoot)
	if err != nil {
		return nil, "", err
	}
	folders = slices.DeleteFunc(folders, func(n string) bool { return len(n) < 4 || n[0] < '1' || n[0] > '9' })
	slices.SortFunc(folders, func(a, b string) int { return cmp.Compare(b, a) })
	last, paging := l.files[l.byID[before]]
	for _, folder := range folders {
		if paging && folder > last.folder {
			continue
		}
		all, err := f.List(photoRoot + "/" + folder)
		if err != nil {
			return nil, "", err
		}
		var ps []phonePhoto
		var fresh []string
		for _, n := range photoNames(all) {
			if !photoMatches(n, filter) {
				continue
			}
			p := photoRoot + "/" + folder + "/" + n
			if known, ok := l.files[p]; ok {
				ps = append(ps, known)
			} else {
				fresh = append(fresh, p)
			}
		}
		infos, err := f.Infos(fresh)
		if err != nil {
			return nil, "", err
		}
		for i, p := range fresh {
			if infos[i].Size == 0 {
				continue
			}
			ph := phonePhoto{id: photoIDOf(p), path: p, folder: folder, name: path.Base(p), size: infos[i].Size, made: infos[i].Made}
			l.files[p], l.byID[ph.id] = ph, p
			ps = append(ps, ph)
		}
		slices.SortFunc(ps, func(a, b phonePhoto) int {
			return cmp.Or(b.made.Compare(a.made), cmp.Compare(b.name, a.name))
		})
		if paging && folder == last.folder {
			if i := slices.IndexFunc(ps, func(p phonePhoto) bool { return p.id == before }); i >= 0 {
				ps = ps[i+1:]
			}
		}
		out = append(out, ps...)
		if len(out) > limit {
			return out[:limit], out[limit-1].id, nil
		}
	}
	return out, "", nil
}

// phoneThumb is iOS's own small picture of a photo.
func phoneThumb(f phoneFiles, p phonePhoto) []byte {
	dir := thumbRoot + "/" + p.folder + "/" + p.name
	names, err := f.List(dir)
	if err != nil {
		return nil
	}
	for _, n := range names {
		if strings.EqualFold(path.Ext(n), ".jpg") {
			var b limitedBuffer
			if f.Copy(&b, dir+"/"+n, maxPhotoThumb) == nil {
				return b.b
			}
		}
	}
	return nil
}

type limitedBuffer struct{ b []byte }

func (b *limitedBuffer) Write(p []byte) (int, error) { b.b = append(b.b, p...); return len(p), nil }

func (s *Server) listPhonePhotos(w http.ResponseWriter, r *http.Request, d config.Device, body model.PhotosReqBody) {
	ctx, cancel := context.WithTimeout(r.Context(), phonePhotosWait)
	defer cancel()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(phonePhotosWait + 5*time.Second))
	l := s.phoneLibrary(d.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if body.Before != "" && l.byID[body.Before] == "" {
		writeErr(w, http.StatusConflict, "This list is out of date. Open Photos again.")
		return
	}
	f, err := s.openPhone(ctx, d)
	if err != nil {
		aerr := s.phoneLinkHelp(d, err)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	defer f.Close()
	ps, next, err := l.page(f, body.Before, body.Filter, body.Limit)
	if err != nil {
		aerr := s.phoneLinkHelp(d, err)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	rep := &model.PhotosReply{Next: next}
	for _, p := range ps {
		it := model.PhotoItem{ID: p.id, Name: p.name, Mime: phoneTypes[strings.ToLower(path.Ext(p.name))], Size: p.size, Taken: p.made}
		if it.Thumb = s.photos().thumbs.get(d.ID, p.id); it.Thumb == nil {
			it.Thumb = phoneThumb(f, p)
		}
		rep.Items = append(rep.Items, it)
	}
	items, next := s.cleanPage(d.ID, rep, body.Limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

// fetchPhonePhoto copies one photo here and gives its file. The caller holds l.mu.
func (s *Server) fetchPhonePhoto(ctx context.Context, d config.Device, l *phoneLibrary, mid string) (phonePhoto, *apiError) {
	p, ok := l.files[l.byID[mid]]
	if !ok {
		return p, &apiError{http.StatusNotFound, "This photo isn’t in the list any more. Open Photos again."}
	}
	if l.opened == mid {
		return p, nil
	}
	f, err := s.openPhone(ctx, d)
	if err != nil {
		return p, s.phoneLinkHelp(d, err)
	}
	defer f.Close()
	l.drop()
	out, err := os.CreateTemp("", "orbit-photo-*"+strings.ToLower(path.Ext(p.name)))
	if err != nil {
		return p, &apiError{http.StatusInternalServerError, "couldn’t keep the photo here"}
	}
	l.temp = out.Name()
	err = f.Copy(out, p.path, maxFile)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		l.drop()
		if errors.Is(err, iphone.ErrNoFile) {
			return p, &apiError{http.StatusNotFound, "This photo isn’t on the phone any more."}
		}
		return p, s.phoneLinkHelp(d, err)
	}
	l.opened = mid
	l.timer = time.AfterFunc(photoKeep, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.opened == mid {
			l.drop()
		}
	})
	return p, nil
}

func (l *phoneLibrary) drop() {
	if l.timer != nil {
		l.timer.Stop()
	}
	if l.temp != "" {
		os.Remove(l.temp)
	}
	l.opened, l.temp = "", ""
}

func (s *Server) showPhonePhoto(w http.ResponseWriter, r *http.Request, d config.Device, mid string, original bool) {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(photoIOLimit))
	l := s.phoneLibrary(d.ID)
	l.mu.Lock()
	ctx, cancel := context.WithTimeout(r.Context(), photoIOLimit)
	defer cancel()
	p, aerr := s.fetchPhonePhoto(ctx, d, l, mid)
	if aerr != nil {
		l.mu.Unlock()
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	file, name, mimeType := l.temp, p.name, phoneTypes[strings.ToLower(path.Ext(p.name))]
	var converted []byte
	if !original && !photoVideo(p.name) && !viewTypes[mimeType] {
		// A browser may not know HEIC: a JPEG of it, or else the phone's own small picture.
		if converted = platform.PictureJPEG(ctx, file); converted == nil {
			converted = s.photos().thumbs.get(d.ID, mid)
		}
	}
	in, err := os.Open(file)
	l.mu.Unlock() // a video is read from the open file while the next photo is fetched
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn’t open the photo")
		return
	}
	defer in.Close()
	hd := w.Header()
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Cache-Control", "private, max-age=600")
	if original {
		hd.Set("Content-Type", "application/octet-stream")
		hd.Set("Content-Disposition", "attachment; filename*=UTF-8''"+rfc5987(photoName(name, mimeType, mid)))
	} else if photoVideo(name) {
		hd.Set("Content-Type", "video/mp4") // the same container for a player, and Chromium won't try video/quicktime
	} else if converted != nil {
		hd.Set("Content-Type", "image/jpeg")
		hd.Set("Content-Length", strconv.Itoa(len(converted)))
		w.Write(converted)
		return
	} else if viewTypes[mimeType] {
		hd.Set("Content-Type", mimeType)
	} else {
		hd.Set("Content-Type", "application/octet-stream")
	}
	http.ServeContent(w, r, "", p.made, in)
}

func (s *Server) savePhonePhoto(w http.ResponseWriter, r *http.Request, d config.Device, mid, dir string) {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(photoIOLimit))
	ctx, cancel := context.WithTimeout(r.Context(), photoIOLimit)
	defer cancel()
	l := s.phoneLibrary(d.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	p, aerr := s.fetchPhonePhoto(ctx, d, l, mid)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	in, err := os.Open(l.temp)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn’t open the photo")
		return
	}
	defer in.Close()
	dst, out, err := createUnique(dir, photoName(p.name, phoneTypes[strings.ToLower(path.Ext(p.name))], mid))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn’t save it")
		return
	}
	n, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = markDownloaded(dst)
	}
	if err != nil {
		os.Remove(dst)
		writeErr(w, http.StatusInternalServerError, "couldn’t save it")
		return
	}
	logf("photos: saved one from %s (%d bytes)", d.Name, n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": filepath.Base(dst), "path": dst})
}
