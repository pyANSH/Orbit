// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Books (docs/NOTES.md 10): any folder of notes reads as one book, its folders the units and its notes the chapters.
// _book.json in the folder holds what the notes themselves don't say: the title, an order other than by name, and the
// reader's bookmarks and highlights. The notes are never changed. A mark names its note relative to its _book.json, so
// a book can be moved whole.

const BookFile = "_book.json"

// bookFiles matches _book.json and the copies sync keeps of it (ConflictName): the marks of all of them count, so none
// is lost when two PCs marked the book at the same time.
var bookFiles = regexp.MustCompile(`(?i)^_book( \(conflict .*\).*)?\.json$`)

// IsBookFile: p is a book's own file, not something to show.
func IsBookFile(p string) bool { return bookFiles.MatchString(path.Base(p)) }

const (
	MarkBookmark  = "bookmark"
	MarkHighlight = "highlight"

	maxMarks     = 5000 // in one book
	maxMarkQuote = 4000 // characters
	maxMarkNote  = 5000
	maxBookFile  = 32 << 20
)

var markColors = []string{"yellow", "green", "blue", "pink"}

// Mark is a bookmark or a highlight: a place in a note's text as the reader shows it. Quote finds it again when the
// note was edited.
type Mark struct {
	ID    string `json:"id"`
	Path  string `json:"path"` // the note
	Kind  string `json:"kind"`
	At    int    `json:"at"` // characters before it (UTF-16, as the reader counts)
	Len   int    `json:"len,omitempty"`
	Quote string `json:"quote,omitempty"`
	Color string `json:"color,omitempty"`
	Note  string `json:"note,omitempty"`
	Made  int64  `json:"made"`
	Edit  int64  `json:"edited,omitempty"`
}

type bookData struct {
	Title       string   `json:"title,omitempty"` // "" = the file only keeps marks: not listed as a book
	Description string   `json:"description,omitempty"`
	Order       []string `json:"order,omitempty"` // notes and folders that come first, relative to the book
	Marks       []Mark   `json:"marks,omitempty"`
}

// Book is a book as listed.
type Book struct {
	Path        string   `json:"path"` // its folder
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Order       []string `json:"order,omitempty"`
	Chapters    int      `json:"chapters"`
	Marks       int      `json:"marks"`
}

// under: p is dir or inside it ("" = the vault), in any case.
func under(p, dir string) bool {
	p, dir = strings.ToLower(p), strings.ToLower(dir)
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}

func folderOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func joinIn(dir, p string) string { return strings.TrimPrefix(dir+"/"+p, "/") }

// bookPaths: every book file in the vault, _book.json before its conflict copies.
func (v *Vault) bookPaths() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	var out []string
	for k, it := range v.items {
		if !it.dir && IsBookFile(k) {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		if c := strings.Compare(folderOf(a), folderOf(b)); c != 0 {
			return c
		}
		if am, bm := strings.EqualFold(path.Base(a), BookFile), strings.EqualFold(path.Base(b), BookFile); am != bm {
			if am {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return out
}

func (v *Vault) readBook(p string) (bookData, error) {
	var d bookData
	f, _, err := v.OpenFile(p)
	if err != nil {
		return d, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBookFile))
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("%s can't be read: %v", p, err)
	}
	return d, nil
}

func (v *Vault) writeBook(p string, d bookData, o Origin) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	_, err = v.PutFileBy(p, bytes.NewReader(append(b, '\n')), false, o)
	return err
}

// Books lists the folders made a book (a _book.json with a title), by title.
func (v *Vault) Books() []Book {
	out := []Book{}
	for _, p := range v.bookPaths() {
		if !strings.EqualFold(path.Base(p), BookFile) {
			continue
		}
		if d, err := v.readBook(p); err == nil && d.Title != "" {
			out = append(out, v.book(folderOf(p), d))
		}
	}
	slices.SortFunc(out, func(a, b Book) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	return out
}

func (v *Vault) book(dir string, d bookData) Book {
	b := Book{Path: dir, Title: d.Title, Description: d.Description, Order: d.Order, Marks: len(v.Marks(dir))}
	v.mu.Lock()
	defer v.mu.Unlock()
	for k, it := range v.items {
		if it.doc != nil && under(k, dir) {
			b.Chapters++
		}
	}
	return b
}

// MakeBook makes folder p a book, or changes its title, description or order (nil keeps one; the marks always stay).
func (v *Vault) MakeBook(p string, title, desc *string, order []string, o Origin) (Book, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return Book{}, ErrBadPath
	}
	v.bookMu.Lock()
	defer v.bookMu.Unlock()
	v.mu.Lock()
	v.refresh()
	it, notes := v.lookup(p), 0
	if it != nil && it.dir {
		p = it.path
		for k, x := range v.items {
			if x.doc != nil && under(k, p) {
				notes++
			}
		}
		for i, s := range order {
			s = strings.Trim(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"), "/")
			x := v.lookup(p + "/" + s)
			if x == nil && s != "" {
				x = v.lookup(p + "/" + s + ".md")
			}
			if x == nil || s == "" {
				v.mu.Unlock()
				return Book{}, fmt.Errorf("order: %q isn't in %s", s, p)
			}
			order[i] = x.path[len(p)+1:]
		}
	}
	v.mu.Unlock()
	switch {
	case it == nil:
		return Book{}, ErrNotFound
	case !it.dir:
		return Book{}, errors.New("a book is a folder of notes, not one note")
	case notes == 0:
		return Book{}, errors.New("there are no notes in that folder")
	}
	d, err := v.readBook(p + "/" + BookFile)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Book{}, err // one that can't be read is never written over
	}
	if title != nil {
		d.Title = strings.TrimSpace(*title)
	}
	if d.Title == "" {
		d.Title = path.Base(p)
	}
	if desc != nil {
		d.Description = strings.TrimSpace(*desc)
	}
	if utf8.RuneCountInString(d.Title) > 200 || utf8.RuneCountInString(d.Description) > 2000 {
		return Book{}, errors.New("a book's title may have 200 characters, its description 2000")
	}
	if order != nil {
		d.Order = order
	}
	if err := v.writeBook(p+"/"+BookFile, d, o); err != nil {
		return Book{}, err
	}
	return v.book(p, d), nil
}

// Marks are the bookmarks and highlights in p (a note, a folder, or "" for all), whichever book file keeps them, with
// their notes' full paths.
func (v *Vault) Marks(p string) []Mark {
	out, at := []Mark{}, map[string]int{}
	for _, f := range v.bookPaths() {
		dir := folderOf(f)
		if !under(dir, p) && !under(p, dir) {
			continue
		}
		d, err := v.readBook(f)
		if err != nil {
			continue
		}
		for _, m := range d.Marks {
			if m.Path = joinIn(dir, m.Path); !under(m.Path, p) {
				continue
			}
			if i, ok := at[m.ID]; !ok {
				at[m.ID] = len(out)
				out = append(out, m)
			} else if m.Edit > out[i].Edit { // the same mark in a conflict copy: the last edit counts
				out[i] = m
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Mark) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.At - b.At
	})
	return out
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (v *Vault) cleanMark(m Mark) (Mark, error) {
	p, err := CleanPath(m.Path)
	if err != nil || p == "" || !isNote(p) {
		return m, ErrBadPath
	}
	m.Path = p
	if m.Kind != MarkBookmark && m.Kind != MarkHighlight {
		return m, errors.New("a mark is a bookmark or a highlight")
	}
	if m.At < 0 || m.Len < 0 || m.Kind == MarkHighlight && (m.Len == 0 || m.Quote == "") {
		return m, errors.New("a highlight needs its text and its place")
	}
	if m.Kind == MarkBookmark {
		m.Color, m.Len = "", 0
	} else if !slices.Contains(markColors, m.Color) {
		m.Color = markColors[0]
	}
	m.Quote, m.Note = cut(m.Quote, maxMarkQuote), cut(strings.TrimSpace(m.Note), maxMarkNote)
	if len(m.ID) > 40 {
		return m, errors.New("bad id")
	}
	return m, nil
}

// SetMarks adds or changes the marks in set (a new one has no id) and removes those in del. A new mark goes to the
// outermost book around its note; with none, a book file is made in folder book (which gets a title, so it is listed),
// or beside the note when book is "". It returns set as kept.
func (v *Vault) SetMarks(book string, set []Mark, del []string, o Origin) ([]Mark, error) {
	book, err := CleanPath(book)
	if err != nil {
		return nil, ErrBadPath
	}
	now := v.now().UnixMilli()
	for i := range set {
		if set[i], err = v.cleanMark(set[i]); err != nil {
			return nil, err
		}
	}
	v.bookMu.Lock()
	defer v.bookMu.Unlock()
	files, changed := map[string]*bookData{}, map[string]bool{}
	paths := v.bookPaths()
	for _, p := range paths {
		d, err := v.readBook(p)
		if err != nil {
			continue
		}
		files[p] = &d
		n := len(d.Marks)
		d.Marks = slices.DeleteFunc(d.Marks, func(m Mark) bool { return m.ID != "" && slices.Contains(del, m.ID) })
		changed[p] = len(d.Marks) != n
	}
	for i := range set {
		m := &set[i]
		known := false
		if m.ID != "" {
			for p, d := range files {
				for j := range d.Marks {
					if d.Marks[j].ID != m.ID {
						continue
					}
					known, changed[p] = true, true
					if m.Made == 0 {
						m.Made = d.Marks[j].Made
					}
					m.Edit = now
					in := *m
					if !under(m.Path, folderOf(p)) {
						return nil, ErrBadPath // a mark doesn't move to a note outside its book
					}
					in.Path = strings.TrimPrefix(m.Path[len(folderOf(p)):], "/")
					d.Marks[j] = in
				}
			}
		}
		if known {
			continue
		}
		if m.ID == "" {
			m.ID = randomHex(8)
		}
		if m.Made == 0 {
			m.Made = now
		}
		home := ""
		for _, p := range paths { // outermost first: a folder sorts before what is in it
			if strings.EqualFold(path.Base(p), BookFile) && under(m.Path, folderOf(p)) && (home == "" || len(p) < len(home)) {
				home = p
			}
		}
		if home == "" {
			d := &bookData{}
			dir := folderOf(m.Path)
			if book != "" && under(m.Path, book) {
				dir, d.Title = m.Path[:len(book)], path.Base(book) // in the vault's own spelling
			}
			home = joinIn(dir, BookFile)
			files[home], paths = d, append(paths, home)
		}
		d := files[home]
		if d == nil {
			return nil, fmt.Errorf("%s can't be read: fix or delete it, then try again", home)
		}
		if len(d.Marks) >= maxMarks {
			return nil, fmt.Errorf("a book keeps at most %d bookmarks and highlights", maxMarks)
		}
		in := *m
		in.Path = strings.TrimPrefix(m.Path[len(folderOf(home)):], "/")
		d.Marks, changed[home] = append(d.Marks, in), true
	}
	for p, d := range files {
		if changed[p] {
			if err := v.writeBook(p, *d, o); err != nil {
				return nil, err
			}
		}
	}
	return set, nil
}

// MoveMarks takes the marks of a note or folder along after it moved from → to. Those kept inside a moved folder
// moved with it.
func (v *Vault) MoveMarks(from, to string, o Origin) error {
	from, err1 := CleanPath(from)
	to, err2 := CleanPath(to)
	if err1 != nil || err2 != nil || from == "" || to == "" || strings.EqualFold(from, to) {
		return nil
	}
	ms := v.Marks(from)
	if len(ms) == 0 {
		return nil
	}
	del := make([]string, len(ms))
	for i := range ms {
		del[i] = ms[i].ID
		ms[i].Path = to + ms[i].Path[len(from):]
	}
	_, err := v.SetMarks("", ms, del, o)
	return err
}
