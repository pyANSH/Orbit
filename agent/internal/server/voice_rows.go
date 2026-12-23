// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"orbit/internal/vault"
)

// A recorded meeting's notes as a row of the Meetings database (PROTOCOL 49.9). While a meeting is recorded its
// folder is Meetings/<date> <time> <title>; when Claude's notes come, the folder is renamed "<date> — <title>" (the
// notes' first "# " line) and the notes are written beside it as "<date> — <title>.md": a note directly in Meetings,
// so a row of its database (vault.QueryDB), with the properties date, with and summary, and the screenshots Claude
// placed shown inside them, linked into the folder. Notes that can't be placed so stay notes.md inside the folder,
// as earlier builds wrote them; recMoveOld moves those to the new layout once after Orbit starts.

const (
	recSep        = " — " // between the date and the title in a name, as the owner's own rows have it
	recTitleMax   = 80    // characters of a title in a name
	recTitleBytes = 95    // and bytes (a vault name is at most 120 bytes, with the date, " 2" and ".md")
	recSummaryMax = 1000  // characters of the summary property
	recWithMax    = 20    // names in the with property
)

// recMeetingsDB is the Meetings database Orbit makes when the vault has none (one that exists is never changed).
var recMeetingsDB = vault.Schema{Name: "Meetings", Description: "Your meetings, one note each: when, who with, and a short summary.",
	Fields: []vault.Field{{Name: "date", Type: vault.FDate}, {Name: "with", Type: vault.FMulti}, {Name: "summary", Type: vault.FText}}}

// recFile is a file of a recording, to open: its path in the vault ("" = not in it) and on disk.
type recFile struct{ note, disk string }

// file is the file name in the meeting's folder.
func (d *recDone) file(name string) recFile {
	f := recFile{disk: filepath.Join(d.dir, name)}
	if d.note != "" {
		f.note = d.note + "/" + name
	}
	return f
}

// begin is when the meeting started (its row's date and name), else when recording did.
func (d *recDone) begin() time.Time {
	if d.start.IsZero() {
		return d.at
	}
	return d.start
}

// ---- Claude's reply ------------------------------------------------------------------------------------------------

// notesParts is Claude's reply taken apart.
type notesParts struct {
	title   string   // the first "# " line's text ("" = none)
	with    []string // the people or companies on the "With:" line (none: unknown or no line)
	summary string   // the first paragraph after them, as one line of plain text
	body    string   // the reply without the With: line
}

var (
	notesWithRe     = regexp.MustCompile(`(?i)^[*_\s]*with[*_\s]*:[*_\s]*(.*?)[*_\s]*$`)
	notesOldTitleRe = regexp.MustCompile(`^.+, \d{1,2} \p{L}+ \d{4} \d{1,2}:\d{2}$`) // recDone.title(): no title of Claude's
	plainImageRe    = regexp.MustCompile(`!\[[^\]\n]*\]\([^)\n]*\)`)
	plainLinkRe     = regexp.MustCompile(`\[([^\]\n]*)\]\([^)\n]*\)`)
	plainWikiRe     = regexp.MustCompile(`(!?)\[\[([^\]|\n]*)(?:\|([^\]\n]*))?\]\]`)
	plainListRe     = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)
)

// notesSplit takes the title, the With: line and the summary out of Claude's reply: line 1 "# title", then
// "With: A, B" (the first line with text after the title), then the summary paragraph.
func notesSplit(reply string) notesParts {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(reply, "\r\n", "\n")), "\n")
	var p notesParts
	i := 0
	if strings.HasPrefix(lines[0], "# ") {
		p.title = plainText(strings.TrimRight(lines[0][2:], "# "))
		i = 1
	}
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) {
		if m := notesWithRe.FindStringSubmatch(lines[i]); m != nil { // it goes, with the blank lines after it
			p.with = notesWith(m[1])
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			head := append([]string(nil), lines[:i]...)
			if i > 0 && strings.TrimSpace(head[i-1]) != "" {
				head = append(head, "") // one blank line after the title
			}
			lines, i = append(head, lines[j:]...), len(head)
		}
	}
	var para []string
	for ; i < len(lines) && strings.TrimSpace(lines[i]) != "" && !strings.HasPrefix(strings.TrimSpace(lines[i]), "#"); i++ {
		para = append(para, lines[i])
	}
	p.summary = cutText(plainText(strings.Join(para, "\n")), recSummaryMax)
	p.body = strings.Join(lines, "\n")
	return p
}

// notesWith is the names of a With: line ("unknown", "none" or nothing: none).
func notesWith(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		n = cutText(plainText(n), 80)
		k := strings.ToLower(n)
		switch k {
		case "", "unknown", "none", "n/a", "-", "nobody", "no one":
			continue
		}
		if !seen[k] && len(out) < recWithMax {
			seen[k] = true
			out = append(out, n)
		}
	}
	return out
}

// plainText is Markdown as one line of plain text: images left out, links as their words, no emphasis, code,
// heading, quote or list marks.
func plainText(s string) string {
	s = plainWikiRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := plainWikiRe.FindStringSubmatch(m)
		switch {
		case sub[1] != "":
			return ""
		case sub[3] != "":
			return sub[3]
		}
		return sub[2]
	})
	s = plainImageRe.ReplaceAllString(s, "")
	s = plainLinkRe.ReplaceAllString(s, "$1")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), ">"))
		l = strings.TrimSpace(strings.TrimLeft(l, "#"))
		lines[i] = plainListRe.ReplaceAllString(l, "")
	}
	s = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(strings.Join(lines, " "))
	rs := []rune(s)
	word := func(i int) bool { return i >= 0 && i < len(rs) && (unicode.IsLetter(rs[i]) || unicode.IsDigit(rs[i])) }
	var b strings.Builder
	for i, r := range rs {
		if (r == '*' || r == '_') && !(word(i-1) && word(i+1)) { // emphasis; inside a word (snake_case) it stays
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// cutText shortens s to at most n characters: at the end of a sentence when one ends in its last two thirds, else at
// a word, with "…".
func cutText(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	head := string(rs[:n])
	for i := len(head); i > len(head)/3; i-- {
		if strings.ContainsRune(".!?", rune(head[i-1])) && (i == len(head) || head[i] == ' ') {
			return head[:i]
		}
	}
	head = string(rs[:n-1])
	if i := strings.LastIndexByte(head, ' '); i > 0 && rs[n-1] != ' ' {
		head = head[:i]
	}
	return strings.TrimRight(head, " ,;:—-") + "…"
}

// ---- names ---------------------------------------------------------------------------------------------------------

// recTitle is a title as it goes in a name: a safe file name of at most recTitleMax characters (and recTitleBytes
// bytes), cut at a word, no dot or space at the end; "" when nothing usable is left.
func recTitle(title string) string {
	t := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, title)
	t = vault.SafeName(t)
	if strings.HasPrefix(t, "Untitled") && !strings.Contains(strings.ToLower(title), "untitled") {
		return "" // nothing of the title was left
	}
	if rs := []rune(t); len(rs) > recTitleMax || len(t) > recTitleBytes {
		n, size := 0, 0
		for n < len(rs) && n < recTitleMax && size+len(string(rs[n])) <= recTitleBytes {
			size += len(string(rs[n]))
			n++
		}
		cut := string(rs[:n])
		if i := strings.LastIndexByte(cut, ' '); i > 0 && rs[n] != ' ' {
			cut = cut[:i]
		}
		t = cut
	}
	return strings.TrimRight(t, ". ")
}

// recRowName is a meeting's name: "<date> — <title>", or "<date> — <App> call HH-MM" / "<date> — Meeting HH-MM" when
// Claude gave no title.
func recRowName(start time.Time, title, call string) string {
	date := start.Format("2006-01-02")
	if t := recTitle(title); t != "" {
		if n, err := vault.CleanPath(date + recSep + t); err == nil && !strings.Contains(n, "/") {
			return n
		}
	}
	what := "Meeting"
	if call != "" {
		what = vault.SafeName(call + " call")
	}
	return date + recSep + what + " " + start.Format("15-04")
}

// linkPath is a path as a Markdown link's target: its parts joined with "/", and in each a space, brackets, "%",
// "#", "?", "<", ">" and '"' written %XX (every other character as it is). The notes viewer reads them so.
func linkPath(parts ...string) string {
	for i, p := range parts {
		parts[i] = linkEsc.Replace(p)
	}
	return strings.Join(parts, "/")
}

var linkEsc = strings.NewReplacer("%", "%25", " ", "%20", "(", "%28", ")", "%29", "#", "%23", "?", "%3F", "<", "%3C",
	">", "%3E", `"`, "%22")

// recNotesPath is where the notes of Orbit's recording in dir are: the row beside the folder, else notes.md in it
// (earlier builds, or a folder that couldn't be renamed); "" = none.
func recNotesPath(dir string) string {
	for _, p := range []string{dir + ".md", filepath.Join(dir, recNotes)} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// recInVault is the vault and dir's path in it, when dir is in the vault (nil, "" when not, or when there's no vault
// folder: it's never made here).
func (v *voiceState) recInVault(dir string) (*vault.Vault, string) {
	if v.notesDir() == "" {
		return nil, ""
	}
	vt, err := v.s.vaultOpen()
	if err != nil {
		return nil, ""
	}
	rel, err := filepath.Rel(vt.Root(), dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, ""
	}
	p, err := vault.CleanPath(filepath.ToSlash(rel))
	if err != nil || p == "" {
		return nil, ""
	}
	return vt, p
}

// recRename renames the recording's folder dir to name (" 2", " 3"… while the folder name or name.md is taken),
// through the vault when it's in it (so the index and the sync follow), and returns its new path.
func (v *voiceState) recRename(dir, name string) (string, error) {
	parent, self := filepath.Dir(dir), filepath.Base(dir)
	vt, rel := v.recInVault(dir)
	for i := 1; i < 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s %d", name, i)
		}
		if recTaken(parent, n, self) {
			continue
		}
		if n == self {
			return dir, nil
		}
		var err error
		if vt != nil {
			to := path.Join(path.Dir(rel), n)
			if err = vt.Move(rel, to); errors.Is(err, vault.ErrNotFound) { // made a moment ago: not in the index yet
				vt.Rescan()
				err = vt.Move(rel, to)
			}
		} else {
			err = os.Rename(dir, filepath.Join(parent, n))
		}
		switch {
		case errors.Is(err, vault.ErrExists):
			continue
		case err != nil:
			return "", err
		}
		return filepath.Join(parent, n), nil
	}
	return "", errors.New("no free name")
}

// recTaken: name n can't be used for the folder self in parent (n.md is there, or another folder or file n).
func recTaken(parent, n, self string) bool {
	if _, err := os.Lstat(filepath.Join(parent, n+".md")); err == nil {
		return true
	}
	if n == self {
		return false
	}
	_, err := os.Lstat(filepath.Join(parent, n))
	return err == nil
}

// recWriteRow writes the notes of the recording in dir beside it, as dir.md: through the vault when it's there (in
// the Meetings database, made when the vault has none), else as a file. It never overwrites a note.
func (v *voiceState) recWriteRow(dir, content string) (recFile, error) {
	f := recFile{disk: dir + ".md"}
	if vt, rel := v.recInVault(dir); vt != nil {
		recEnsureDB(vt, path.Dir(rel))
		f.note = rel + ".md"
		_, err := vt.Write(f.note, content, vault.IfNew)
		return f, err
	}
	w, err := os.OpenFile(f.disk, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return f, err
	}
	_, err = w.WriteString(content)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.disk)
	}
	return f, err
}

// recEnsureDB makes folder (the vault's Meetings) the Meetings database when it has no _database.json.
func recEnsureDB(vt *vault.Vault, folder string) {
	if folder != recMeetings {
		return
	}
	if _, err := os.Stat(filepath.Join(vt.Root(), folder, vault.SchemaFile)); !errors.Is(err, fs.ErrNotExist) {
		return // there (never changed), or can't tell
	}
	if _, err := vt.CreateDB(folder, recMeetingsDB); err != nil {
		logf("voice: couldn't make the Meetings database: %v", recErr(err))
	} else {
		logf("voice: made the Meetings database in Orbithread Notes")
	}
}

// recErr is err without the file names in it (they hold meetings' titles; the log never does).
func recErr(err error) error {
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// ---- placing the notes ---------------------------------------------------------------------------------------------

// recPlaceNotes renames the meeting's folder "<date> — <title>" and writes the notes beside it as a row of the
// Meetings database. When the folder can't be renamed (a file in use…) or the row can't be written, the notes go in
// the folder as notes.md, as before, and one line is logged. It returns the note written.
func (v *voiceState) recPlaceNotes(d *recDone, n notesParts) (recFile, error) {
	at := d.shotsAt // where the screenshots' paths given to Claude are
	if len(at) == 0 {
		at = []string{d.dir}
	}
	if dir, err := v.recRename(d.dir, recRowName(d.begin(), n.title, d.call)); err != nil {
		logf("voice: couldn't rename the meeting's folder, so its notes are in it as %s: %v", recNotes, recErr(err))
	} else {
		if d.note != "" {
			d.note = path.Join(path.Dir(d.note), filepath.Base(dir))
		}
		d.dir = dir
		f, err := v.recWriteRow(dir, notesFile(*d, n, at, linkPath(filepath.Base(dir))+"/"))
		if err == nil {
			return f, nil
		}
		logf("voice: couldn't write the meeting's notes beside its folder, so they are in it as %s: %v", recNotes, recErr(err))
	}
	if err := v.recWriteNote(d, recNotes, notesFile(*d, n, at, "")); err != nil {
		return recFile{}, err
	}
	return d.file(recNotes), nil
}

// ---- screenshots in the notes --------------------------------------------------------------------------------------

var (
	notesImgRe     = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^)\n]*)\)`)
	notesWikiImgRe = regexp.MustCompile(`!\[\[([^\]\n]*)\]\]`)
	notesHTMLRe    = regexp.MustCompile(`(?i)<\s*/?\s*(?:img|image|picture|source|video|audio|iframe|frame|embed|object|svg|link|meta|style|script|base|input)\b`)
)

// notesImages keeps in Claude's notes only images of this meeting's own screenshots (shots, whose paths Claude was
// given in one of dirs: the folder as Orbit and as Claude Code see it), each once, where Claude put them, rewritten
// to prefix + "shots/0007.jpg" (prefix: the meeting's folder as a link from where the note is; "" in it). Every other
// image (a web address, another path, one already shown) is left out, and its line too when nothing else is on it;
// a line with an image Orbit can't read (`![x][1]`) goes. HTML that could show something is written as text: words
// said in a meeting can't make Orbit show anything else.
func notesImages(body string, shots []recShot, dirs []string, prefix string) string {
	own, full := map[string]string{}, map[string]string{} // file name, full path (lower case) → "shots/0007.jpg"
	for _, s := range shots {
		own[strings.ToLower(path.Base(s.name))] = s.name
		for _, dir := range dirs {
			full[strings.ToLower(strings.ReplaceAll(filepath.Join(dir, filepath.FromSlash(s.name)), `\`, "/"))] = s.name
		}
	}
	used := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(body, "\x00", ""), "\n")
	out := lines[:0]
	for _, line := range lines {
		line = notesHTMLRe.ReplaceAllStringFunc(line, func(m string) string { return "&lt;" + m[1:] })
		if !strings.Contains(line, "![") {
			out = append(out, line)
			continue
		}
		bad := false
		var good, names []string
		keep := func(alt, target string) string {
			name := notesShot(target, own, full)
			if name == "" || used[name] || containsStr(names, name) {
				bad = true // left out
				return ""
			}
			names = append(names, name)
			good = append(good, "!["+notesCaption(alt)+"]("+prefix+linkPath(strings.Split(name, "/")...)+")")
			return "\x00" + strconv.Itoa(len(good)-1) + "\x00"
		}
		line = notesWikiImgRe.ReplaceAllStringFunc(line, func(m string) string {
			t, alt, _ := strings.Cut(notesWikiImgRe.FindStringSubmatch(m)[1], "|")
			return keep(alt, t)
		})
		line = notesImgRe.ReplaceAllStringFunc(line, func(m string) string {
			sub := notesImgRe.FindStringSubmatch(m)
			return keep(sub[1], sub[2])
		})
		if strings.Contains(line, "![") { // a picture Orbit can't read
			continue
		}
		if bad && len(good) == 0 && plainListRe.ReplaceAllString(strings.TrimSpace(line), "") == "" {
			continue // only pictures that aren't the meeting's own, or shown already
		}
		for i, g := range good {
			line = strings.Replace(line, "\x00"+strconv.Itoa(i)+"\x00", g, 1)
		}
		for _, n := range names {
			used[n] = true
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// notesShot is the screenshot an image's target names ("shots/0007.jpg"): its file name, shots/ and its file name, or
// the full path Claude was given; "" for anything else.
func notesShot(target string, own, full map[string]string) string {
	cands := []string{target}
	if i := strings.IndexAny(target, `"'`); i > 0 { // ![x](0007.jpg "a title")
		cands = append(cands, target[:i])
	}
	for _, t := range cands {
		t = strings.TrimSpace(t)
		t = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(t, "<"), ">"))
		if u, err := url.PathUnescape(t); err == nil {
			t = u
		}
		t = strings.ToLower(strings.ReplaceAll(t, `\`, "/"))
		if n, ok := full[t]; ok {
			return n
		}
		if strings.Contains(t, ":") || strings.HasPrefix(t, "/") {
			continue // a web address, another full path
		}
		c := path.Clean(t)
		if n, ok := own[c]; ok {
			return n
		}
		if b, ok := strings.CutPrefix(c, recShotsDir+"/"); ok {
			if n, ok := own[b]; ok {
				return n
			}
		}
	}
	return ""
}

// notesCaption is an image's words as they go between its brackets.
func notesCaption(alt string) string {
	c := cutText(strings.Join(strings.Fields(strings.NewReplacer("[", "", "]", "").Replace(alt)), " "), 120)
	if c == "" {
		return "Screenshot"
	}
	return c
}

// recShownShots are the screenshots (file names in shots/) the notes of the recording in dir show.
func recShownShots(dir string) map[string]bool {
	p := recNotesPath(dir)
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	shots := filepath.Join(dir, recShotsDir)
	out := map[string]bool{}
	for _, m := range notesImgRe.FindAllStringSubmatch(string(b), -1) {
		t := strings.TrimSpace(m[2])
		if i := strings.IndexByte(t, ' '); i > 0 {
			t = t[:i]
		}
		t = strings.TrimSuffix(strings.TrimPrefix(t, "<"), ">")
		if u, err := url.PathUnescape(t); err == nil {
			t = u
		}
		if t == "" || strings.Contains(t, ":") || strings.HasPrefix(t, "/") {
			continue
		}
		f := filepath.Join(filepath.Dir(p), filepath.FromSlash(t))
		if strings.EqualFold(filepath.Dir(f), shots) {
			out[filepath.Base(f)] = true
		}
	}
	return out
}

// recSweepShots deletes the screenshots in shots that aren't in keep; how many went.
func recSweepShots(shots string, keep map[string]bool) int {
	list, err := os.ReadDir(shots)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range list {
		if !keep[e.Name()] && os.RemoveAll(filepath.Join(shots, e.Name())) == nil {
			n++
		}
	}
	return n
}

// ---- folders made by earlier builds --------------------------------------------------------------------------------

// recMark is a recording's marker file.
type recMark struct {
	Start time.Time `json:"start"`
	Call  string    `json:"call"`
}

// recMarkOf reads dir's marker (false: not Orbit's recording).
func recMarkOf(dir string) (recMark, bool) {
	var m recMark
	b, err := os.ReadFile(filepath.Join(dir, recMarker))
	if err != nil {
		return m, false
	}
	_ = json.Unmarshal(b, &m)
	return m, true
}

// recMoveOld moves the recordings earlier builds left (Orbit's marker and notes.md in the folder) to the new layout,
// once after Orbit starts (recSweepLoop). A folder without the marker, or without notes.md, is left as it is, so a
// second run changes nothing.
func (v *voiceState) recMoveOld() {
	cur := v.recCur()
	for _, base := range v.recBases() {
		list, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range list {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || dir == cur {
				continue
			}
			mark, ok := recMarkOf(dir)
			if !ok {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, recNotes)); err != nil {
				continue
			}
			if err := v.recMoveOne(dir, mark); err != nil {
				logf("voice: couldn't move an earlier meeting's notes to Meetings: %v", recErr(err))
			}
		}
	}
}

// recMoveOne moves one: the folder renamed "<date> — <title>" (its first "# " line; the date from the marker, else
// the meeting property), the notes beside it with date and summary properties and their links to the folder's files
// rewritten, notes.md gone from the folder (to the vault's trash when it's in the vault).
func (v *voiceState) recMoveOne(dir string, mark recMark) error {
	b, err := os.ReadFile(filepath.Join(dir, recNotes))
	if err != nil {
		return err
	}
	props, body := vault.SplitProps(string(b))
	start := mark.Start.Local()
	if mark.Start.IsZero() {
		s, _ := props["meeting"].(string)
		if start, err = time.ParseInLocation("2006-01-02T15:04", s, time.Local); err != nil {
			return errors.New("its date isn't known")
		}
	}
	n := notesSplit(body)
	if notesOldTitleRe.MatchString(n.title) { // the title Orbit wrote when Claude gave none
		n.title = ""
	}
	nd, err := v.recRename(dir, recRowName(start, n.title, mark.Call))
	if err != nil {
		return err
	}
	p := map[string]any{"date": start.Format("2006-01-02T15:04")}
	if n.summary != "" {
		p["summary"] = n.summary
	}
	content := vault.SetProps(recRelink(string(b), nd, linkPath(filepath.Base(nd))+"/"), p)
	if _, err := v.recWriteRow(nd, content); err != nil {
		return err // notes.md stays: the next start tries again
	}
	if vt, rel := v.recInVault(nd); vt != nil {
		err = vt.Delete(rel + "/" + recNotes)
	} else {
		err = os.Remove(filepath.Join(nd, recNotes))
	}
	if err != nil {
		logf("voice: an earlier meeting's notes.md stayed in its folder: %v", recErr(err))
	}
	logf("voice: an earlier meeting's notes (%s) are now a row of Meetings", start.Format("2006-01-02"))
	return nil
}

var notesLinkRe = regexp.MustCompile(`\]\(<?([^)>\s]+)>?\)`)

// recRelink rewrites the links in notes.md to files of its folder dir (transcript.md, the audio, shots/…) for the
// note beside it: prefix (the folder as a link) before them.
func recRelink(content, dir, prefix string) string {
	return notesLinkRe.ReplaceAllStringFunc(content, func(m string) string {
		t := notesLinkRe.FindStringSubmatch(m)[1]
		u, err := url.PathUnescape(t)
		if err != nil || u == "" || strings.Contains(u, ":") || strings.HasPrefix(u, "/") || strings.HasPrefix(u, "#") {
			return m
		}
		c := path.Clean(u)
		if c == ".." || strings.HasPrefix(c, "../") {
			return m
		}
		known := c == recTranscript || c == recMeFile || c == recThemFile || strings.HasPrefix(c, recShotsDir+"/") // gone after the sweep
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(c))); err != nil && !known {
			return m
		}
		return "](" + prefix + linkPath(strings.Split(c, "/")...) + ")"
	})
}

// recBases are the folders recordings are in: the vault's Meetings (only when the vault folder exists) and Orbit's
// data folder's.
func (v *voiceState) recBases() []string {
	var bases []string
	if nd := v.notesDir(); nd != "" {
		bases = append(bases, filepath.Join(nd, recMeetings))
	}
	return append(bases, recDataDir())
}

// recCur is the folder of the meeting being recorded ("" = none).
func (v *voiceState) recCur() string {
	if r := v.meetNow(); r != nil && r.rec != nil {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		return r.rec.dir
	}
	return ""
}
