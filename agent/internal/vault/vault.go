// SPDX-License-Identifier: GPL-3.0-or-later

// Package vault is Orbit Notes: a folder of Markdown notes and files (Obsidian compatible) that the dashboard,
// paired devices and AI agents read and write, and that paired PCs keep in sync (docs/NOTES.md).
//
// Everything lives as plain files under the vault folder, so Obsidian, an editor or an agent with file access can
// work on it directly; the index is rebuilt from the disk (changed files only) before each read. Names starting with
// "." are Orbit's or another app's own (.orbit, .obsidian, .trash, .git) and are never listed, searched or synced.
package vault

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNote     = 4 << 20   // bytes of one note written through the API
	MaxFile     = 512 << 20 // bytes of one file (upload, sync)
	maxIndexed  = 2 << 20   // a bigger .md file is listed but its text isn't indexed
	maxPath     = 240
	maxSegment  = 120
	rescanEvery = 1500 * time.Millisecond
	TrashDir    = ".trash"
	metaDir     = ".orbit"
)

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	ErrConflict = errors.New("changed since it was read")
	ErrBadPath  = errors.New("invalid path")
	ErrTooBig   = errors.New("too big")
	ErrIsDir    = errors.New("is a folder")
	ErrNotNote  = errors.New("not a note (.md)")
	ErrRefused  = errors.New("that name isn't taken from other devices")
	// ErrTrashFull: a write or delete from another device, an agent or sync would need a copy in .trash, and Orbit's
	// part of it is at trashMax. Nothing is evicted for it: the user's own trash isn't the peer's to push out.
	ErrTrashFull = errors.New("the notes trash is full")
)

// Origin is who a write comes from (docs/NOTES.md 2).
type Origin int

const (
	// ByUser: the user on this PC (the dashboard) or Orbit itself. A replaced file is simply replaced, so an editor
	// that saves as you type doesn't fill the trash.
	ByUser Origin = iota
	// ByPeer: another device, an AI agent or a sync peer. A file it replaces with other bytes is moved to .trash
	// first (as Delete does), so one device can't wipe what the others wrote.
	ByPeer
)

// PeerRules is what Orbit does with a ByPeer write (SetPeerRules): Refuse names it may not write anywhere in the
// vault (desktop.ini…), Mark runs on each file it wrote (vault path p, disk path fp), to give a name that runs code
// the mark of the web. Names are never changed: sync matches files by name.
type PeerRules struct {
	Refuse func(p string) bool
	Mark   func(p, fp string)
}

const (
	trashKeep         = 30 * 24 * time.Hour // .trash keeps what Orbit put there this long
	trashPruneEvery   = 10 * time.Minute
	trashMeasureEvery = time.Minute // Orbit's part of .trash is measured again after this long
	// trashSinceFile, in .trash, holds when this Orbit (5.1.1 or later) first pruned it (RFC 3339): the 30 days count
	// from then at the earliest, so what a user had in the trash before (kept for ever until 5.1.0) isn't lost at once.
	trashSinceFile = ".orbit-kept-since"
)

// trashMax is the most Orbit's part of .trash holds (a variable for tests). At it, a write from a peer that needs a
// copy there is refused (ErrTrashFull); the user's own deletes go on, and the oldest dated folders make room.
var trashMax int64 = 2 << 30

// Entry is one file or folder of the vault.
type Entry struct {
	Path  string   `json:"path"`
	Kind  string   `json:"kind"` // note | file | folder
	Size  int64    `json:"size,omitempty"`
	Mtime int64    `json:"mtime,omitempty"` // unix ms
	Title string   `json:"title,omitempty"` // notes
	Tags  []string `json:"tags,omitempty"`  // notes
	// Checklist: the note is a checklist (type: checklist, checklist.go): who made it, when, how long it is kept, progress
	Checklist *ChecklistInfo `json:"checklist,omitempty"`
}

// Note is a note as read: its whole content plus what Orbit understood of it.
type Note struct {
	Path      string         `json:"path"`
	Title     string         `json:"title"`
	Content   string         `json:"content"`
	Props     map[string]any `json:"props"`
	PropOrder []string       `json:"propOrder"`
	Tags      []string       `json:"tags"`
	Links     []Link         `json:"links"`
	Backlinks []Ref          `json:"backlinks"`
	Hash      string         `json:"hash"`
	Size      int64          `json:"size"`
	Mtime     int64          `json:"mtime"`
}

// Link is an outgoing link and the vault path it resolves to ("" = no such note yet).
type Link struct {
	Target string `json:"target"`
	Path   string `json:"path,omitempty"`
}

// Ref is a note that links here.
type Ref struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

type item struct {
	path  string
	dir   bool
	size  int64
	mtime time.Time
	hash  string // sha256 hex; "" = not computed yet (files are hashed lazily)
	doc   *doc   // .md files
}

type doc struct {
	title string
	fm    frontMatter
	body  string
	tags  []string
	links []string
	terms map[string]float64 // weighted term frequencies (search.go)
	n     float64            // weighted length
	check *ChecklistInfo     // a checklist (checklist.go); nil = not one
}

// Vault is one vault folder. Safe for concurrent use.
type Vault struct {
	root string
	id   string

	mu      sync.Mutex
	items   map[string]*item
	scanned time.Time
	dirty   bool
	gen     uint64 // bumps on every change seen (ETag of the manifest)
	nonce   string // this process: with gen, the manifest's ETag never repeats across restarts
	nidx    *nameIndex
	onWrite func(path string)
	now     func() time.Time
	pruned  time.Time      // last PruneTrash started by trashLocked
	pruning sync.WaitGroup // that PruneTrash while it runs (tests wait for it before removing the folder)
	peer    PeerRules
	bookMu  sync.Mutex // held over a change of a _book.json (book.go); taken before mu
	// trashBytes is Orbit's part of .trash (its dated folders), measured at trashAt (zero: not yet) plus what was moved
	// there since.
	trashBytes int64
	trashAt    time.Time
}

// SetPeerRules sets what is done with writes from other devices, agents and sync peers (ByPeer).
func (v *Vault) SetPeerRules(r PeerRules) { v.mu.Lock(); v.peer = r; v.mu.Unlock() }

// PeerRefused: a ByPeer write may not create p.
func (v *Vault) PeerRefused(p string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.refusedLocked(ByPeer, p)
}

// refusedLocked: o may not write p; v.mu is held.
func (v *Vault) refusedLocked(o Origin, p string) bool {
	return o == ByPeer && v.peer.Refuse != nil && v.peer.Refuse(p)
}

// markLocked runs the Mark rule on p, a file o just wrote; v.mu is held.
func (v *Vault) markLocked(o Origin, p string) {
	if o != ByPeer || v.peer.Mark == nil {
		return
	}
	if fp, err := v.abs(p); err == nil {
		v.peer.Mark(p, fp)
	}
}

// Open opens (creating it if needed) the vault at root.
func Open(root string) (*Vault, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	v := &Vault{root: root, items: map[string]*item{}, dirty: true, now: time.Now, nonce: randomHex(4)}
	if v.id, err = v.loadID(); err != nil {
		return nil, err
	}
	return v, nil
}

// Root is the vault folder on disk.
func (v *Vault) Root() string { return v.root }

// ID identifies this vault folder (kept in .orbit/vault.json): sync state belongs to one vault, never to whatever
// folder is configured later.
func (v *Vault) ID() string { return v.id }

// OnWrite is called (outside the lock) after every change made through this Vault.
func (v *Vault) OnWrite(f func(path string)) { v.mu.Lock(); v.onWrite = f; v.mu.Unlock() }

func (v *Vault) loadID() (string, error) {
	p := filepath.Join(v.root, metaDir, "vault.json")
	var m struct {
		ID string `json:"id"`
	}
	if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &m) == nil && len(m.ID) >= 16 {
		return m.ID, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	m.ID = randomHex(16)
	b, _ := json.Marshal(m)
	return m.ID, os.WriteFile(p, b, 0o644)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- paths ------------------------------------------------------------------------------------------------

var reserved = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true, "clock$": true, "conin$": true,
	"conout$": true}

// reservedName: base (a name before its first dot, lower case) is a Windows device name, which Windows also finds
// with spaces after it ("nul .md") and COM / LPT with a superscript digit.
func reservedName(base string) bool {
	base = strings.TrimRight(base, " ")
	if reserved[base] {
		return true
	}
	for _, dev := range []string{"com", "lpt"} {
		if n, ok := strings.CutPrefix(base, dev); ok && (len(n) == 1 && n[0] >= '0' && n[0] <= '9' || n == "¹" || n == "²" || n == "³") {
			return true
		}
	}
	return false
}

// CleanPath checks and normalises a vault path: slash separated, relative, no "." or ".." segments, no hidden
// (dot) segments, nothing Windows or macOS can't store. "" is the vault root.
func CleanPath(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	if len(p) > maxPath || !utf8.ValidString(p) {
		return "", ErrBadPath
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." || strings.HasPrefix(s, ".") || len(s) > maxSegment {
			return "", ErrBadPath
		}
		if strings.TrimRight(s, " .") != s || strings.TrimLeft(s, " ") != s {
			return "", ErrBadPath
		}
		for _, r := range s {
			// bidi controls make a name show other than it is ("invoice<U+202E>fdp.exe" shows as "invoiceexe.pdf")
			if r < 0x20 || r == 0x7f || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune(`<>:"|?*`, r) {
				return "", ErrBadPath
			}
		}
		base := strings.ToLower(s)
		if j := strings.IndexByte(base, '.'); j >= 0 {
			base = base[:j]
		}
		if reservedName(base) {
			return "", ErrBadPath
		}
		segs[i] = s
	}
	// the checks above already keep p inside the vault; filepath.IsLocal says so in one place (and to code scanners)
	p = strings.Join(segs, "/")
	if !filepath.IsLocal(p) {
		return "", ErrBadPath
	}
	return p, nil
}

func isNote(p string) bool { return strings.EqualFold(path.Ext(p), ".md") }

// abs is the disk path of a clean vault path. Every existing component must be a real folder or file, never a
// link out of the vault.
func (v *Vault) abs(p string) (string, error) {
	cur := v.root
	if p == "" {
		return cur, nil
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		cur = filepath.Join(cur, s)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(append([]string{v.root}, segs...)...), nil
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink != 0 || st.Mode()&fs.ModeType != 0 && !st.IsDir() {
			return "", ErrBadPath
		}
		if i < len(segs)-1 && !st.IsDir() {
			return "", ErrBadPath
		}
	}
	return cur, nil
}

// ---- index ------------------------------------------------------------------------------------------------

// refresh rescans the disk when the index may be stale; v.mu is held.
func (v *Vault) refresh() {
	if !v.dirty && v.now().Sub(v.scanned) < rescanEvery {
		return
	}
	v.scan()
}

// Rescan rereads the disk now.
func (v *Vault) Rescan() { v.mu.Lock(); v.scan(); v.mu.Unlock() }

func (v *Vault) scan() {
	seen := make(map[string]bool, len(v.items))
	changed, aborted := false, false
	keepUnder := func(p string) { // a folder that can't be read right now: what we knew of it stays
		seen[p] = true
		for k := range v.items {
			if strings.HasPrefix(k, p+"/") {
				seen[k] = true
			}
		}
	}
	_ = filepath.WalkDir(v.root, func(fp string, d fs.DirEntry, err error) error {
		if fp == v.root {
			if err != nil {
				aborted = true // the vault itself is unreadable: change nothing
				return err
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || d.Type()&fs.ModeSymlink != 0 || d.Type()&fs.ModeType != 0 && !d.IsDir() {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(v.root, fp)
		if rerr != nil {
			return nil
		}
		p, cerr := CleanPath(filepath.ToSlash(rel))
		if cerr != nil || p == "" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err != nil {
			if d.IsDir() {
				keepUnder(p)
				return filepath.SkipDir
			}
			if v.items[p] != nil {
				seen[p] = true
			}
			return nil
		}
		seen[p] = true
		if d.IsDir() {
			if it := v.items[p]; it == nil || !it.dir {
				v.items[p] = &item{path: p, dir: true}
				changed = true
			}
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			if v.items[p] == nil {
				delete(seen, p)
			}
			return nil
		}
		if it := v.items[p]; it != nil && !it.dir && it.size == info.Size() && it.mtime.Equal(info.ModTime()) {
			return nil
		}
		it := &item{path: p, size: info.Size(), mtime: info.ModTime()}
		if isNote(p) {
			v.loadDoc(it, fp)
		}
		v.items[p] = it
		changed = true
		return nil
	})
	if aborted {
		v.scanned, v.dirty = v.now(), false
		return
	}
	for p := range v.items {
		if !seen[p] {
			delete(v.items, p)
			changed = true
		}
	}
	if changed {
		v.gen++
	}
	v.scanned, v.dirty = v.now(), false
}

func (v *Vault) loadDoc(it *item, fp string) {
	if it.size > maxIndexed {
		it.doc = &doc{title: strings.TrimSuffix(path.Base(it.path), path.Ext(it.path))}
		return
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return
	}
	it.size = int64(len(b))
	it.hash = hashBytes(b)
	it.doc = parseDoc(it.path, string(b))
}

func parseDoc(p, content string) *doc {
	lines, body := splitFrontMatter(content)
	d := &doc{fm: parseFrontMatter(lines), body: body}
	d.title = noteTitle(&d.fm, body, path.Base(p))
	d.tags = noteTags(&d.fm, body)
	d.links = noteLinks(body)
	d.check = docChecklist(d)
	d.index(p)
	return d
}

func hashBytes(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func hashFile(fp string) (string, error) {
	f, err := os.Open(fp)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (v *Vault) entry(it *item) Entry {
	e := Entry{Path: it.path, Kind: "file", Size: it.size, Mtime: it.mtime.UnixMilli()}
	switch {
	case it.dir:
		e = Entry{Path: it.path, Kind: "folder"}
	case it.doc != nil:
		e.Kind, e.Title, e.Tags, e.Checklist = "note", it.doc.title, it.doc.tags, it.doc.check
	}
	return e
}

// List is every folder, note and file, sorted by path.
func (v *Vault) List() []Entry {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	out := make([]Entry, 0, len(v.items))
	for _, it := range v.items {
		out = append(out, v.entry(it))
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return out
}

// Stats counts notes, files and folders.
func (v *Vault) Stats() (notes, files, folders int, bytes int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	for _, it := range v.items {
		switch {
		case it.dir:
			folders++
		case it.doc != nil:
			notes++
		default:
			files++
		}
		bytes += it.size
	}
	return
}

// ---- notes ------------------------------------------------------------------------------------------------

// Read reads a note with its properties, links and backlinks.
func (v *Vault) Read(p string) (Note, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return Note{}, ErrBadPath
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	it := v.lookup(p)
	if it == nil {
		return Note{}, ErrNotFound
	}
	if it.dir {
		return Note{}, ErrIsDir
	}
	if it.doc == nil {
		return Note{}, ErrNotNote
	}
	fp, err := v.abs(it.path)
	if err != nil {
		return Note{}, err
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return Note{}, ErrNotFound
	}
	if h := hashBytes(b); h != it.hash || int64(len(b)) != it.size { // changed since the scan
		it.size, it.hash, it.doc = int64(len(b)), h, parseDoc(it.path, string(b))
		if st, err := os.Stat(fp); err == nil {
			it.mtime = st.ModTime()
		}
		v.gen++
	}
	d := it.doc
	if int64(len(b)) > maxIndexed {
		d = parseDoc(it.path, string(b))
	}
	n := Note{Path: it.path, Title: d.title, Content: string(b), Props: d.fm.asMap(), PropOrder: d.fm.keys(),
		Tags: nonNil(d.tags), Hash: it.hash, Size: it.size, Mtime: it.mtime.UnixMilli()}
	n.Links = []Link{}
	for _, l := range d.links {
		n.Links = append(n.Links, Link{Target: l, Path: v.resolve(l, it.path)})
	}
	n.Backlinks = v.backlinks(it.path)
	return n, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// lookup finds p, case-insensitively when there is no exact match (Windows and macOS folders are).
func (v *Vault) lookup(p string) *item {
	if it := v.items[p]; it != nil {
		return it
	}
	if k, ok := v.names().lower[strings.ToLower(p)]; ok {
		return v.items[k]
	}
	return nil
}

// nameIndex maps lower-case paths and file names to paths; rebuilt when the vault changed (v.gen).
type nameIndex struct {
	gen   uint64
	n     int
	lower map[string]string   // lower-case path → path
	base  map[string][]string // lower-case file name → files with that name
}

func (v *Vault) names() *nameIndex {
	if x := v.nidx; x != nil && x.gen == v.gen && x.n == len(v.items) {
		return x
	}
	x := &nameIndex{gen: v.gen, n: len(v.items), lower: make(map[string]string, len(v.items)), base: map[string][]string{}}
	for k, it := range v.items {
		x.lower[strings.ToLower(k)] = k
		if !it.dir {
			b := strings.ToLower(path.Base(k))
			x.base[b] = append(x.base[b], k)
		}
	}
	v.nidx = x
	return x
}

// resolve finds the vault path a link target points at: a path relative to the linking note's folder, a path
// from the vault root, then (Obsidian style) the shortest path whose name matches. A target starting with ./ or
// ../ is relative only, and never leaves the vault. "" = not found.
func (v *Vault) resolve(target, from string) string {
	t := strings.TrimSpace(strings.ReplaceAll(target, "\\", "/"))
	rel := t == "." || t == ".." || strings.HasPrefix(t, "./") || strings.HasPrefix(t, "../")
	t = strings.Trim(t, "/")
	if t == "" {
		return ""
	}
	cands := []string{t}
	if path.Ext(t) == "" || !v.hasKnownExt(t) {
		cands = append(cands, t+".md")
	}
	for _, c := range cands {
		if p := inVault(path.Dir(from), c); p != "" {
			if it := v.lookup(p); it != nil && !it.dir {
				return it.path
			}
		}
		if rel {
			continue
		}
		if it := v.lookup(c); it != nil && !it.dir {
			return it.path
		}
	}
	if rel {
		return ""
	}
	best := ""
	idx := v.names()
	for _, c := range cands {
		suffix := "/" + strings.ToLower(c)
		for _, k := range idx.base[strings.ToLower(path.Base(c))] {
			if strings.HasSuffix("/"+strings.ToLower(k), suffix) {
				if best == "" || len(k) < len(best) || len(k) == len(best) && k < best {
					best = k
				}
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// inVault joins a relative link target to the linking note's folder ("." = the vault root), with ./ and ../;
// "" when it would leave the vault.
func inVault(dir, target string) string {
	p := path.Clean(dir + "/" + target)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

func (v *Vault) hasKnownExt(t string) bool {
	e := strings.ToLower(path.Ext(t))
	return e != "" && len(e) <= 6 && !strings.ContainsAny(e, " ")
}

func (v *Vault) backlinks(p string) []Ref {
	out := []Ref{}
	for k, it := range v.items {
		if it.doc == nil || k == p {
			continue
		}
		for _, l := range it.doc.links {
			if v.resolve(l, k) == p {
				out = append(out, Ref{Path: k, Title: it.doc.title})
				break
			}
		}
	}
	slices.SortFunc(out, func(a, b Ref) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// IfNew as Write's ifHash: the note must not exist yet.
const IfNew = "new"

// Write creates or replaces a note. ifHash "" overwrites whatever is there; IfNew fails with ErrExists when the
// path is taken; any other value must be the hash the caller read (ErrConflict otherwise).
func (v *Vault) Write(p, content, ifHash string) (Note, error) {
	return v.WriteBy(p, content, ifHash, ByUser)
}

// WriteBy is Write for a write from o: ByPeer keeps the replaced version in .trash.
func (v *Vault) WriteBy(p, content, ifHash string, o Origin) (Note, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return Note{}, ErrBadPath
	}
	if !isNote(p) {
		return Note{}, ErrNotNote
	}
	if len(content) > MaxNote {
		return Note{}, ErrTooBig
	}
	if !utf8.ValidString(content) {
		return Note{}, fmt.Errorf("%w: not UTF-8 text", ErrBadPath)
	}
	v.mu.Lock()
	if v.refusedLocked(o, p) {
		v.mu.Unlock()
		return Note{}, ErrRefused
	}
	v.refresh()
	if it := v.lookup(p); it != nil {
		if it.dir {
			v.mu.Unlock()
			return Note{}, ErrIsDir
		}
		p = it.path // keep the name's existing case
		switch {
		case ifHash == IfNew:
			v.mu.Unlock()
			return Note{}, ErrExists
		case ifHash != "" && ifHash != v.hashOf(it):
			v.mu.Unlock()
			return Note{}, ErrConflict
		}
	} else if ifHash != "" && ifHash != IfNew {
		v.mu.Unlock()
		return Note{}, ErrConflict // it was deleted meanwhile
	}
	undo, err := v.keepLocked(o, v.lookup(p), hashBytes([]byte(content)))
	if err == nil {
		if err = v.writeLocked(p, bytes.NewReader([]byte(content)), time.Time{}); err != nil {
			undo()
		} else {
			v.markLocked(o, p)
		}
	}
	v.mu.Unlock()
	if err != nil {
		return Note{}, err
	}
	v.wrote(p)
	return v.Read(p)
}

// Append adds text at the end of a note (creating it), on its own line(s).
func (v *Vault) Append(p, text string) (Note, error) {
	for range 5 {
		n, err := v.Read(p)
		var content, ifHash string
		switch {
		case errors.Is(err, ErrNotFound):
			content, ifHash = "", IfNew
		case err != nil:
			return Note{}, err
		default:
			content, ifHash = n.Content, n.Hash
		}
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		if content != "" && strings.TrimSpace(text) != "" && !strings.HasSuffix(content, "\n\n") && strings.HasPrefix(strings.TrimLeft(text, " "), "#") {
			content += "\n"
		}
		content += text
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		n, err = v.Write(p, content, ifHash)
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrExists) {
			continue
		}
		return n, err
	}
	return Note{}, ErrConflict
}

func (v *Vault) hashOf(it *item) string {
	if it.hash == "" && !it.dir {
		if fp, err := v.abs(it.path); err == nil {
			if h, err := hashFile(fp); err == nil {
				it.hash = h
			}
		}
	}
	return it.hash
}

// writeLocked writes r to p atomically (a temp file in the same folder, then rename); v.mu is held. mtime zero =
// now. Folders are created as needed.
func (v *Vault) writeLocked(p string, r io.Reader, mtime time.Time) error {
	fp, err := v.abs(p)
	if err != nil {
		return err
	}
	dir := filepath.Dir(fp)
	if err := v.mkdirLocked(path.Dir(p)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".orbit-tmp-*")
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, MaxFile+1))
	if err == nil && n > MaxFile {
		err = ErrTooBig
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && !mtime.IsZero() {
		err = os.Chtimes(tmp.Name(), mtime, mtime)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), fp)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	it := &item{path: p, size: n, hash: hex.EncodeToString(h.Sum(nil))}
	if st, err := os.Stat(fp); err == nil {
		it.mtime = st.ModTime()
	}
	if isNote(p) {
		if n <= maxIndexed {
			b, _ := os.ReadFile(fp)
			it.doc = parseDoc(p, string(b))
		} else {
			it.doc = &doc{title: strings.TrimSuffix(path.Base(p), path.Ext(p))}
		}
	}
	v.items[p] = it
	v.gen++
	return nil
}

func (v *Vault) mkdirLocked(p string) error {
	if p == "." || p == "" {
		return nil
	}
	fp, err := v.abs(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(fp, 0o755); err != nil {
		return err
	}
	for d := p; d != "." && d != ""; d = path.Dir(d) {
		if v.items[d] == nil {
			v.items[d] = &item{path: d, dir: true}
			v.gen++
		}
	}
	return nil
}

// Mkdir creates a folder (and its parents).
func (v *Vault) Mkdir(p string) error {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return ErrBadPath
	}
	v.mu.Lock()
	err = v.mkdirLocked(p)
	v.mu.Unlock()
	if err == nil {
		v.wrote(p)
	}
	return err
}

func (v *Vault) wrote(p string) {
	v.mu.Lock()
	f := v.onWrite
	v.mu.Unlock()
	if f != nil {
		f(p)
	}
}

// Delete moves a note, file or folder to the vault's .trash (kept, never synced).
func (v *Vault) Delete(p string) error { return v.DeleteBy(p, ByUser) }

// DeleteBy is Delete by o: ByPeer is refused when the trash is full (ErrTrashFull).
func (v *Vault) DeleteBy(p string, o Origin) error {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return ErrBadPath
	}
	v.mu.Lock()
	err = v.deleteLocked(p, "", o)
	v.mu.Unlock()
	if err == nil {
		v.wrote(p)
	}
	return err
}

// deleteLocked trashes p for o; ifHash non-empty: only while p still has that content.
func (v *Vault) deleteLocked(p, ifHash string, o Origin) error {
	v.refresh()
	it := v.lookup(p)
	if it == nil {
		return ErrNotFound
	}
	if ifHash != "" && v.hashOf(it) != ifHash {
		return ErrConflict
	}
	fp, err := v.abs(it.path)
	if err != nil {
		return err
	}
	if _, err := v.trashLocked(fp, it.path, o); err != nil {
		return err
	}
	pre := it.path + "/"
	for k := range v.items {
		if k == it.path || strings.HasPrefix(k, pre) {
			delete(v.items, k)
		}
	}
	v.gen++
	return nil
}

// trashLocked moves fp (vault path p) to .trash/<date time>/p for o and returns where it went; v.mu is held. A peer
// (ByPeer) is refused when that would take Orbit's part of .trash over trashMax; the user's own delete goes on, and
// the oldest dated folders are removed until it is back under. Now and then it starts PruneTrash.
func (v *Vault) trashLocked(fp, p string, o Origin) (string, error) {
	size := diskSize(fp)
	if o == ByPeer && v.trashUseLocked()+size > trashMax {
		return "", ErrTrashFull
	}
	stamp := v.now().Format(trashStamp)
	dst := filepath.Join(v.root, TrashDir, stamp, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if _, err := os.Lstat(dst); err == nil {
		dst += "." + randomHex(3)
	}
	if err := os.Rename(fp, dst); err != nil {
		return "", err
	}
	if !v.trashAt.IsZero() {
		v.trashBytes += size
	}
	if o == ByUser && v.trashUseLocked() > trashMax {
		v.evictOldestLocked(stamp)
	}
	if now := v.now(); now.Sub(v.pruned) >= trashPruneEvery {
		v.pruned = now
		v.pruning.Add(1)
		go func() {
			defer v.pruning.Done()
			v.PruneTrash()
		}()
	}
	return dst, nil
}

const trashStamp = "2006-01-02 150405"

// trashUseLocked is Orbit's part of .trash in bytes, measured again when older than trashMeasureEvery; v.mu is held.
func (v *Vault) trashUseLocked() int64 {
	now := v.now()
	if v.trashAt.IsZero() || now.Sub(v.trashAt) >= trashMeasureEvery || now.Before(v.trashAt) {
		var n int64
		for _, d := range v.trashDirs(now.Location()) {
			n += diskSize(d.path)
		}
		v.trashBytes, v.trashAt = n, now
	}
	return v.trashBytes
}

// evictOldestLocked removes Orbit's oldest dated folders in .trash, never keep (the one just written), until its
// part is back under trashMax; v.mu is held. Only for the user's own deletes on this PC.
func (v *Vault) evictOldestLocked(keep string) {
	for _, d := range v.trashDirs(v.now().Location()) {
		if v.trashBytes <= trashMax {
			return
		}
		if filepath.Base(d.path) == keep {
			continue
		}
		size := diskSize(d.path)
		if os.RemoveAll(d.path) == nil {
			v.trashBytes -= size
		}
	}
}

// trashDir is one of Orbit's dated folders in .trash.
type trashDir struct {
	path string
	at   time.Time
}

// trashDirs are Orbit's dated folders in .trash, oldest first (other apps' entries aren't among them).
func (v *Vault) trashDirs(loc *time.Location) []trashDir {
	root := filepath.Join(v.root, TrashDir)
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []trashDir
	for _, e := range ents {
		if at, err := time.ParseInLocation(trashStamp, e.Name(), loc); err == nil && e.IsDir() {
			out = append(out, trashDir{filepath.Join(root, e.Name()), at})
		}
	}
	slices.SortFunc(out, func(a, b trashDir) int { return a.at.Compare(b.at) })
	return out
}

// diskSize is the size of the file fp, or of every file in the folder fp (links not followed).
func diskSize(fp string) int64 {
	var n int64
	filepath.WalkDir(fp, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// keepLocked: before a write from o replaces it with bytes hashing to newHash, a ByPeer write moves the current
// version of it to .trash (it nil or a folder: nothing to keep); v.mu is held. undo puts it back if the write then
// fails.
func (v *Vault) keepLocked(o Origin, it *item, newHash string) (undo func(), err error) {
	if o != ByPeer || it == nil || it.dir || v.hashOf(it) == newHash {
		return func() {}, nil
	}
	fp, err := v.abs(it.path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(fp); errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil // gone from the disk meanwhile
	}
	dst, err := v.trashLocked(fp, it.path, o)
	if err != nil {
		return nil, err
	}
	return func() { _ = os.Rename(dst, fp) }, nil
}

// WaitPrune waits for the PruneTrash a delete started, if one runs (for tests, before they remove the folder).
func (v *Vault) WaitPrune() { v.pruning.Wait() }

// PruneTrash removes from .trash Orbit's dated folders older than trashKeep, counted from the time in trashSinceFile
// at the earliest (written the first time it runs: what an older Orbit kept for ever gets 30 days from the update).
// Entries that aren't Orbit's dated folders (another app's) are left alone. It lists without v.mu, so a long trash
// doesn't hold up saves, and removes each folder under v.mu, so a delete moving something into .trash at that moment
// can't lose its new folder. The size limit is kept as things are moved there (trashLocked).
func (v *Vault) PruneTrash() {
	now := v.now()
	since := v.trashSince(now)
	for _, d := range v.trashDirs(now.Location()) {
		at := d.at
		if at.Before(since) {
			at = since
		}
		if now.Sub(at) > trashKeep {
			v.mu.Lock()
			os.RemoveAll(d.path)
			v.trashAt = time.Time{} // measured again when next needed
			v.mu.Unlock()
		}
	}
}

// trashSince is the time in .trash's trashSinceFile; written as now when there is none (no .trash: now).
func (v *Vault) trashSince(now time.Time) time.Time {
	root := filepath.Join(v.root, TrashDir)
	if b, err := os.ReadFile(filepath.Join(root, trashSinceFile)); err == nil {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
			return t
		}
	}
	if st, err := os.Stat(root); err == nil && st.IsDir() {
		_ = os.WriteFile(filepath.Join(root, trashSinceFile), []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o644)
	}
	return now
}

// Move renames a note, file or folder. Links to a moved note keep working where they name it by file name;
// links written as a path are rewritten.
func (v *Vault) Move(from, to string) error { return v.MoveBy(from, to, ByUser) }

// MoveBy is Move by o: ByPeer may not move to a refused name, and a file it moves gets the Mark rule.
func (v *Vault) MoveBy(from, to string, o Origin) error {
	from, err := CleanPath(from)
	if err != nil || from == "" {
		return ErrBadPath
	}
	to, err = CleanPath(to)
	if err != nil || to == "" {
		return ErrBadPath
	}
	v.mu.Lock()
	if v.refusedLocked(o, to) {
		v.mu.Unlock()
		return ErrRefused
	}
	v.refresh()
	it := v.lookup(from)
	if it == nil {
		v.mu.Unlock()
		return ErrNotFound
	}
	from = it.path
	if strings.HasPrefix(to+"/", from+"/") && !strings.EqualFold(from, to) {
		v.mu.Unlock()
		return ErrBadPath // into itself
	}
	if o := v.lookup(to); o != nil && !strings.EqualFold(o.path, from) {
		v.mu.Unlock()
		return ErrExists
	}
	src, err := v.abs(from)
	if err == nil {
		err = v.mkdirLocked(path.Dir(to))
	}
	var dst string
	if err == nil {
		dst, err = v.abs(to)
	}
	if err == nil {
		err = os.Rename(src, dst)
	}
	if err != nil {
		v.mu.Unlock()
		return err
	}
	// rewrite path-style links to the moved notes
	moved := map[string]string{}
	for k, x := range v.items {
		if k == from || strings.HasPrefix(k, from+"/") {
			if x.doc != nil {
				moved[k] = to + strings.TrimPrefix(k, from)
			}
		}
	}
	var rewrite []string
	for k, x := range v.items {
		if x.doc == nil {
			continue
		}
		for _, l := range x.doc.links {
			if _, ok := moved[v.resolve(l, k)]; ok && strings.Contains(l, "/") {
				rewrite = append(rewrite, k)
				break
			}
		}
	}
	type change struct{ path, content string }
	var changes []change
	for _, k := range rewrite {
		cur := k
		if nk, ok := moved[k]; ok { // already renamed on disk with its folder
			cur = nk
		}
		fp, err := v.abs(cur)
		if err != nil {
			continue
		}
		b, err := os.ReadFile(fp)
		if err != nil {
			continue
		}
		c := string(b)
		for old, nu := range moved {
			c = replaceLinkPath(c, old, nu)
		}
		if c != string(b) {
			newK := k
			if nk, ok := moved[k]; ok {
				newK = nk
			}
			changes = append(changes, change{newK, c})
		}
	}
	v.dirty = true
	v.scan()
	for _, c := range changes {
		_ = v.writeLocked(c.path, strings.NewReader(c.content), time.Time{})
	}
	if !it.dir {
		v.markLocked(o, to)
	}
	v.mu.Unlock()
	v.wrote(to)
	return nil
}

// replaceLinkPath rewrites [[old]] / [[old.md]] style links (with or without .md) to nu.
func replaceLinkPath(c, old, nu string) string {
	oldNoExt, nuNoExt := strings.TrimSuffix(old, ".md"), strings.TrimSuffix(nu, ".md")
	return wikiRe.ReplaceAllStringFunc(c, func(m string) string {
		sub := wikiRe.FindStringSubmatch(m)
		t := strings.TrimSpace(sub[1])
		var repl string
		switch {
		case strings.EqualFold(t, old):
			repl = nu
		case strings.EqualFold(t, oldNoExt):
			repl = nuNoExt
		default:
			return m
		}
		return strings.Replace(m, sub[1], repl, 1)
	})
}

// ---- files ------------------------------------------------------------------------------------------------

// FileInfo is a file's entry.
func (v *Vault) FileInfo(p string) (Entry, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return Entry{}, ErrBadPath
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	it := v.lookup(p)
	if it == nil {
		return Entry{}, ErrNotFound
	}
	return v.entry(it), nil
}

// OpenFile opens a note or file for reading, with its size and modification time.
func (v *Vault) OpenFile(p string) (*os.File, Entry, error) {
	e, err := v.FileInfo(p)
	if err != nil {
		return nil, Entry{}, err
	}
	if e.Kind == "folder" {
		return nil, Entry{}, ErrIsDir
	}
	v.mu.Lock()
	fp, err := v.abs(e.Path)
	v.mu.Unlock()
	if err != nil {
		return nil, Entry{}, err
	}
	f, err := os.Open(fp)
	if err != nil {
		return nil, Entry{}, ErrNotFound
	}
	if st, err := f.Stat(); err == nil {
		e.Size, e.Mtime = st.Size(), st.ModTime().UnixMilli()
	}
	return f, e, nil
}

// PutFile stores r at p (any file type, notes included), replacing what is there unless ifNew. The bytes are
// received into a temp file first, so a slow upload never holds the vault.
func (v *Vault) PutFile(p string, r io.Reader, ifNew bool) (Entry, error) {
	return v.PutFileBy(p, r, ifNew, ByUser)
}

// PutFileBy is PutFile for a write from o: ByPeer keeps the replaced version in .trash.
func (v *Vault) PutFileBy(p string, r io.Reader, ifNew bool, o Origin) (Entry, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return Entry{}, ErrBadPath
	}
	tmp, hash, err := v.spool(r)
	if err != nil {
		return Entry{}, err
	}
	defer os.Remove(tmp) // gone already once placed
	v.mu.Lock()
	if v.refusedLocked(o, p) {
		v.mu.Unlock()
		return Entry{}, ErrRefused
	}
	v.refresh()
	if it := v.lookup(p); it != nil {
		if it.dir {
			v.mu.Unlock()
			return Entry{}, ErrIsDir
		}
		if ifNew {
			v.mu.Unlock()
			return Entry{}, ErrExists
		}
		p = it.path
	}
	undo, err := v.keepLocked(o, v.lookup(p), hash)
	if err == nil {
		if err = v.placeLocked(p, tmp, 0, hash); err != nil {
			undo()
		} else {
			v.markLocked(o, p)
		}
	}
	var e Entry
	if it := v.items[p]; err == nil && it != nil {
		e = v.entry(it)
	}
	v.mu.Unlock()
	if err != nil {
		return Entry{}, err
	}
	v.wrote(p)
	return e, nil
}

// spool receives r into a temp file inside the vault (.orbit/tmp: same volume, so placing it is a rename).
func (v *Vault) spool(r io.Reader) (string, string, error) {
	dir := filepath.Join(v.root, metaDir, "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(dir, "up-*")
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, MaxFile+1))
	if err == nil && n > MaxFile {
		err = ErrTooBig
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

// indexOne (re)reads one file into the index; v.mu is held. hash "" = compute it.
func (v *Vault) indexOne(p, hash string) {
	fp, err := v.abs(p)
	if err != nil {
		return
	}
	st, err := os.Stat(fp)
	if err != nil || st.IsDir() {
		delete(v.items, p)
		v.gen++
		return
	}
	it := &item{path: p, size: st.Size(), mtime: st.ModTime(), hash: hash}
	if isNote(p) {
		v.loadDoc(it, fp)
	}
	v.items[p] = it
	v.gen++
}

// FreeName returns p, or "name 2.ext", "name 3.ext"… when p is taken.
func (v *Vault) FreeName(p string) (string, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return "", ErrBadPath
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refresh()
	if v.lookup(p) == nil {
		return p, nil
	}
	ext := path.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i := 2; i < 10000; i++ {
		c := fmt.Sprintf("%s %d%s", stem, i, ext)
		if v.lookup(c) == nil {
			return c, nil
		}
	}
	return "", ErrExists
}

// SafeName turns any text into a usable file name (no extension added).
func SafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r):
			return ' '
		case r == '#' || r == '^' || r == '[' || r == ']':
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimLeft(s, ". ")
	s = strings.TrimRight(s, ". ")
	if r := []rune(s); len(r) > 100 {
		s = strings.TrimRight(string(r[:100]), ". ")
	}
	if s == "" {
		s = "Untitled"
	}
	if _, err := CleanPath(s); err != nil {
		s = "Untitled " + s
		if _, err := CleanPath(s); err != nil {
			s = "Untitled"
		}
	}
	return s
}
