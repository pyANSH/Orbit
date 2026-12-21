// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"orbit/internal/platform"
)

// A note's "Download as PDF" in Orbit's own window on Windows (docs/NOTES.md 1): the page asks, the window saves
// itself as a PDF (WebView2's PrintToPdf; the page's print stylesheet shows only the note). The page names the
// note, never a path: the file is named after the title and goes to the user's Downloads folder. Local dashboard
// only. Elsewhere the page prints itself (window.print()).

// printWindowPDF / pdfFolder / pdfShow are the window's; tests replace them.
var (
	printWindowPDF = platform.PrintWindowPDF
	pdfFolder      = platform.PDFFolder
	pdfShow        = platform.ShowInFolder
)

// lastPDF is the file the last "Download as PDF" saved: "Show in folder" shows it.
var lastPDF struct {
	sync.Mutex
	path string
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/app/pdf", s.localOnly(s.appPDF))
	})
}

// appPDF: POST /api/app/pdf (local dashboard)
//
//	{"title"} → {"ok":true,"native":true,"name"}: the Orbit window saved its page as Downloads\<name> (named after
//	  the title, " (2)" when taken); {"ok":true,"native":false}: no window here that does it (the page prints).
//	{"show":true} → {"ok":true}: shows the last saved PDF in its folder.
//
// Anything else (a path or folder) is refused: the window chooses where the file goes.
func (s *Server) appPDF(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title string `json:"title"`
		Show  bool   `json:"show"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, `send {"title"} or {"show":true}; Orbithread chooses where the file goes`)
		return
	}
	if in.Show {
		lastPDF.Lock()
		p := lastPDF.path
		lastPDF.Unlock()
		if p == "" {
			writeErr(w, http.StatusNotFound, "No PDF saved yet")
			return
		}
		if _, err := os.Stat(p); err != nil {
			writeErr(w, http.StatusNotFound, "The PDF isn’t in Downloads anymore")
			return
		}
		if err := pdfShow(p); err != nil {
			writeErr(w, http.StatusInternalServerError, "Couldn’t show the PDF in its folder")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	dir := pdfFolder()
	if dir == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "native": false})
		return
	}
	tmp := filepath.Join(dir, "~Orbit PDF "+rand.Text()[:12]+".tmp")
	err := printWindowPDF(tmp)
	if errors.Is(err, platform.ErrNoWindowPDF) {
		os.Remove(tmp)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "native": false})
		return
	}
	if err == nil {
		err = checkPDF(tmp)
	}
	var saved string
	if err == nil {
		saved, err = placePDF(tmp, dir, pdfName(in.Title))
	}
	if err != nil {
		os.Remove(tmp) // nothing half-written stays behind
		writeErr(w, http.StatusInternalServerError, "Couldn’t save the PDF: "+err.Error())
		return
	}
	lastPDF.Lock()
	lastPDF.path = saved
	lastPDF.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "native": true, "name": filepath.Base(saved)})
}

// checkPDF: the file the window wrote is a PDF.
func checkPDF(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return errors.New("the window wrote no file")
	}
	defer f.Close()
	head := make([]byte, 5)
	if _, err := io.ReadFull(f, head); err != nil || !bytes.Equal(head, []byte("%PDF-")) {
		return errors.New("the window wrote no PDF")
	}
	return nil
}

// pdfName: the file name for a note's PDF, from its title (a file name only: / \ and : become dashes, nothing
// Windows refuses). "Note.pdf" when nothing is left.
func pdfName(title string) string {
	t := strings.NewReplacer("/", "-", `\`, "-", ": ", " - ", ":", "-").Replace(strings.TrimSpace(title))
	for _, ext := range []string{".md", ".pdf"} {
		if strings.HasSuffix(strings.ToLower(t), ext) {
			t = t[:len(t)-len(ext)]
		}
	}
	n := cleanName(t)
	if n == "file" && !strings.EqualFold(strings.TrimSpace(t), "file") {
		n = "Note"
	}
	if len(n) > 120 {
		n = cleanName(n[:120])
	}
	return n + ".pdf"
}

// placePDF moves the finished file tmp to dir/name, or "name (2).pdf", "name (3).pdf", … when taken. A hard link
// never replaces a file that is there; where links aren't possible (some drives), a name that is free is renamed
// to.
func placePDF(tmp, dir, name string) (string, error) {
	stem := strings.TrimSuffix(name, ".pdf")
	for i := 1; i < 1000; i++ {
		n := name
		if i > 1 {
			n = stem + " (" + strconv.Itoa(i) + ").pdf"
		}
		p := filepath.Join(dir, n)
		err := os.Link(tmp, p)
		if err == nil {
			os.Remove(tmp)
			return p, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if _, e := os.Lstat(p); e == nil {
			continue
		}
		if err := os.Rename(tmp, p); err != nil {
			return "", errors.New("couldn’t write to Downloads")
		}
		return p, nil
	}
	return "", errors.New("too many PDFs with that name in Downloads")
}
