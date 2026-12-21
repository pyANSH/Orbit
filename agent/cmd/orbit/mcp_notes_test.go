// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// serveVault is a tiny /api/x/v1/vault for the fake Orbit; f.mu is held.
func (f *fakeOrbit) serveVault(w http.ResponseWriter, r *http.Request, tok string, write func(int, any)) {
	p := r.URL.Query().Get("path")
	switch strings.TrimPrefix(r.URL.Path, "/api/x/v1/vault") {
	case "/search":
		var hits []map[string]any
		for k, v := range f.vault {
			if strings.Contains(string(v), r.URL.Query().Get("q")) {
				hits = append(hits, map[string]any{"path": k, "kind": "note", "title": strings.TrimSuffix(k, ".md"), "snippet": string(v), "mtime": 0})
			}
		}
		write(200, map[string]any{"hits": hits})
	case "/note":
		if r.Method == "PUT" {
			var in struct{ Content, IfHash string }
			json.NewDecoder(r.Body).Decode(&in)
			if _, ok := f.vault[p]; ok && in.IfHash == "new" {
				write(409, map[string]string{"error": "that name is taken"})
				return
			}
			f.vault[p] = []byte(in.Content)
			write(200, map[string]any{"path": p, "title": "T"})
			return
		}
		c, ok := f.vault[p]
		if !ok {
			write(404, map[string]string{"error": "not found"})
			return
		}
		write(200, map[string]any{"path": p, "title": "T", "content": string(c), "tags": []string{"x"}, "mtime": 0,
			"links": []map[string]string{{"target": "Other", "path": ""}}, "backlinks": []map[string]string{{"path": "Home.md"}}})
	case "/checklist": // the request is kept as the note "_checklist" for the test to read
		b, _ := io.ReadAll(r.Body)
		f.vault["_checklist"] = b
		var in struct{ Title string }
		json.Unmarshal(b, &in)
		write(200, map[string]any{"path": "Checklists/" + in.Title + ".md", "title": in.Title, "steps": 2, "keep": 7})
	case "/append":
		var in struct{ Text string }
		json.NewDecoder(r.Body).Decode(&in)
		f.vault[p] = append(f.vault[p], []byte(in.Text+"\n")...)
		write(200, map[string]any{"path": p, "title": "T"})
	case "/upload":
		b, _ := io.ReadAll(r.Body)
		n, _ := url.PathUnescape(r.Header.Get("X-Orbit-Name"))
		name := cmpOr(r.URL.Query().Get("folder"), "Files") + "/" + n
		f.vault[name] = b
		write(200, map[string]any{"path": name, "size": len(b)})
	case "/file":
		if r.Method == "PUT" {
			b, _ := io.ReadAll(r.Body)
			f.vault[p] = b
			write(200, map[string]any{"path": p, "size": len(b)})
			return
		}
		w.WriteHeader(200)
		w.Write(f.vault[p])
	case "/bases":
		write(200, map[string]any{"bases": []map[string]any{{"path": "Tasks.base", "name": "Tasks", "views": []map[string]string{{"name": "All", "type": "table"}}}}})
	case "/base": // the request is kept as the file, for the test to read
		b, _ := io.ReadAll(r.Body)
		if _, ok := f.vault[p]; ok {
			write(409, map[string]string{"error": "that name is taken"})
			return
		}
		f.vault[p] = b
		write(200, map[string]any{"path": p, "name": "x", "hash": "h", "base": map[string]any{}})
	case "/base/query":
		b, _ := io.ReadAll(r.Body)
		f.vault["_query"] = b
		write(200, map[string]any{"view": map[string]any{"name": "All", "type": "table", "index": 0}, "rows": []map[string]any{{"path": "T/a.md"}}, "total": 7, "errors": []any{}})
	default:
		write(404, map[string]string{"error": "not found"})
	}
}

func TestMCPNotes(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.vault["Inbox/Idea.md"] = []byte("rocket idea")
	saveToken(t, o, "orbx_ok")
	got := session(t, o, initLine,
		callLine(1, "notes_search", `{"query":"rocket"}`),
		callLine(2, "notes_read", `{"path":"Inbox/Idea"}`),
		callLine(3, "notes_write", `{"path":"Inbox/Idea.md","content":"x"}`),
		callLine(4, "notes_write", `{"path":"Log","content":"- one","mode":"append"}`),
		callLine(5, "notes_write", `{"path":"pic.png","content":"x"}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || !strings.HasPrefix(text, notesUntrusted+"\n") || !strings.Contains(text, "Inbox/Idea.md") || !strings.Contains(text, "rocket idea") {
		t.Errorf("search: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.HasPrefix(text, notesUntrusted+"\n") || !strings.Contains(text, "----- content -----\nrocket idea") || !strings.Contains(text, "Other (no such note yet)") ||
		!strings.Contains(text, "linked from: Home.md") {
		t.Errorf("read: %q", text)
	}
	if text, isErr := toolText(t, got["3"]); !isErr || !strings.Contains(text, "already exists") {
		t.Errorf("create over existing: %q", text)
	}
	if _, isErr := toolText(t, got["4"]); isErr || string(f.vault["Log.md"]) != "- one\n" {
		t.Errorf("append: %q", f.vault["Log.md"])
	}
	if _, isErr := toolText(t, got["5"]); !isErr {
		t.Error("a .png note was written")
	}
}

func TestMCPBases(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.vault["Bases/Taken.base"] = []byte("views: []")
	saveToken(t, o, "orbx_ok")
	got := session(t, o, initLine, // calls run concurrently
		callLine(1, "base_list", `{}`),
		callLine(2, "base_create", `{"path":"Bases/Open","filters":{"and":["status != \"done\"","file.inFolder(\"Tasks\")"]},"formulas":{"late":"due < today()"}}`),
		callLine(3, "db_query", `{"path":"Bases/Open.base","view":"All"}`),
		callLine(4, "base_create", `{"path":"Bases/Taken","filters":"x"}`),
		callLine(5, "base_create", `{"filters":"x"}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, `"Tasks.base"`) {
		t.Errorf("list: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "Bases/Open.base") {
		t.Errorf("create: %q", text)
	}
	want := `{"base":{"filters":{"and":["status != \"done\"","file.inFolder(\"Tasks\")"]},"formulas":{"late":"due \u003c today()"},"views":[{"type":"table","name":"Table"}]},"ifHash":"new"}`
	if string(f.vault["Bases/Open.base"]) != want {
		t.Errorf("sent %s", f.vault["Bases/Open.base"])
	}
	if text, isErr := toolText(t, got["3"]); isErr || !strings.HasPrefix(text, "1 row(s) of 7: ") {
		t.Errorf("query: %q", text)
	}
	if q := string(f.vault["_query"]); q != `{"path":"Bases/Open.base","view":"All"}` {
		t.Errorf("query sent %s", q)
	}
	if text, isErr := toolText(t, got["4"]); !isErr || !strings.Contains(text, "taken") {
		t.Errorf("create over existing: %q", text)
	}
	if _, isErr := toolText(t, got["5"]); !isErr {
		t.Error("no path accepted")
	}
}

func TestMCPFiles(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	dir := t.TempDir()
	src := filepath.Join(dir, "report.pdf")
	os.WriteFile(src, []byte("%PDF-1"), 0o600)
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o700)
	b, _ := json.Marshal(map[string]any{"local_path": src})
	got := session(t, o, initLine, callLine(1, "files_put", string(b)))
	if text, isErr := toolText(t, got["1"]); isErr || string(f.vault["Files/report.pdf"]) != "%PDF-1" {
		t.Fatalf("put: %q %q", text, f.vault)
	}
	b, _ = json.Marshal(map[string]any{"path": "Files/report.pdf", "local_path": out})
	b2, _ := json.Marshal(map[string]any{"path": "Files/report.pdf", "local_path": "relative/x"})
	got = session(t, o, initLine, callLine(2, "files_get", string(b)), callLine(3, "files_get", string(b2)))
	if text, isErr := toolText(t, got["2"]); isErr || !strings.HasSuffix(text, "\n"+untrustedFile) {
		t.Fatalf("get: %q", text)
	}
	if c, _ := os.ReadFile(filepath.Join(out, "report.pdf")); string(c) != "%PDF-1" {
		t.Fatalf("got %q", c)
	}
	if _, isErr := toolText(t, got["3"]); !isErr {
		t.Error("relative local_path accepted")
	}
	got = session(t, o, initLine, callLine(4, "files_get", string(b)))
	if text, _ := toolText(t, got["4"]); !strings.Contains(text, "exists") {
		t.Errorf("overwrote without asking: %q", text)
	}
}

func TestMCPFilesGetDestinations(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".ssh", "authorized_keys"), filepath.Join(home, ".bashrc"), "/etc/x", home + "/x"} {
		if getAllowed(p) {
			t.Errorf("allowed %s", p)
		}
	}
	for _, p := range []string{filepath.Join(home, "Downloads", "a.pdf"), filepath.Join(os.TempDir(), "a.txt")} {
		if !getAllowed(p) {
			t.Errorf("refused %s", p)
		}
	}
	if !hiddenPath("/home/u/.gnupg/key") || hiddenPath("/home/u/Docs/a.txt") {
		t.Error("hiddenPath")
	}
}

// files_get never writes a file that runs later: nothing in a PowerShell folder, no auto-run names, only documents
// in Documents, and a name that runs on a double-click gets ".download" (ai-agents 5, files-vault 2).
func TestMCPFilesGetTarget(t *testing.T) {
	home, _ := os.UserHomeDir()
	wd, _ := os.Getwd()
	docs, dl := filepath.Join(home, "Documents"), filepath.Join(home, "Downloads")
	for _, p := range []string{
		filepath.Join(docs, "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1"),
		filepath.Join(docs, "PowerShell", "Microsoft.PowerShell_profile.ps1"),
		filepath.Join(docs, "WindowsPowerShell", "notes.txt"),
		filepath.Join(docs, "Microsoft.VSCode_profile.ps1"),
		filepath.Join(docs, "run.bat"),
		filepath.Join(docs, "tool.exe"),
		filepath.Join(docs, "archive.zip"),
		filepath.Join(wd, "conftest.py"),
		filepath.Join(wd, "sub", "sitecustomize.py"),
		filepath.Join(wd, "Directory.Build.props"),
		filepath.Join(dl, "desktop.ini"),
		filepath.Join(wd, ".envrc"),
		filepath.Join(home, ".bashrc"),
		// Windows strips a trailing dot or space on create; "~" can be an 8.3 short name (WINDOW~1 = WindowsPowerShell)
		filepath.Join(wd, "conftest.py."),
		filepath.Join(wd, "conftest.py "),
		filepath.Join(wd, "sub.", "a.txt"),
		filepath.Join(docs, "WINDOW~1", "profile.txt"),
		filepath.Join(dl, "a~b.zip"),
	} {
		if got, err := getTarget(p); err == nil {
			t.Errorf("allowed %s as %s", p, got)
		}
	}
	for p, want := range map[string]string{
		filepath.Join(docs, "report.pdf"):  filepath.Join(docs, "report.pdf"),
		filepath.Join(dl, "a.zip"):         filepath.Join(dl, "a.zip"),
		filepath.Join(dl, "setup.exe"):     filepath.Join(dl, "setup.exe.download"),
		filepath.Join(dl, "p.PS1"):         filepath.Join(dl, "p.PS1.download"),
		filepath.Join(dl, "m.psm1"):        filepath.Join(dl, "m.psm1.download"),
		filepath.Join(dl, "x.lnk"):         filepath.Join(dl, "x.lnk.download"),
		filepath.Join(wd, "tool.py"):       filepath.Join(wd, "tool.py.download"),
		filepath.Join(wd, "Makefile"):      filepath.Join(wd, "Makefile"),
		filepath.Join(os.TempDir(), "a.c"): filepath.Join(os.TempDir(), "a.c"),
	} {
		if got, err := getTarget(p); err != nil || got != want {
			t.Errorf("%s: got %q %v, want %q", p, got, err, want)
		}
	}
}

// files_put refuses the kernel's folders on Linux: a process's files there hold the agent's tokens (ai-agents 6).
func TestMCPFilesPutRefusesProc(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	for i, p := range []string{"/proc/self/" + "environ", "/proc/1/cmdline", "/sys/kernel/hostname", "/dev/null"} {
		b, _ := json.Marshal(map[string]any{"local_path": p})
		id := strconv.Itoa(i + 1)
		if text, isErr := toolText(t, session(t, o, initLine, callLine(i+1, "files_put", string(b)))[id]); !isErr {
			t.Errorf("%s: shared: %q", p, text)
		}
		b, _ = json.Marshal(map[string]any{"local_path": filepath.Dir(p)})
		id = strconv.Itoa(i + 11)
		if text, isErr := toolText(t, session(t, o, initLine, callLine(i+11, "notes_import", string(b)))[id]); !isErr {
			t.Errorf("%s: imported: %q", filepath.Dir(p), text)
		}
	}
	if len(f.vault) != 0 {
		t.Fatalf("something reached the vault: %v", f.vault)
	}
}

// files_put and notes_import check the real path: a link with a harmless name into a hidden folder or into Orbit's
// own folder is refused like its target, and an imported folder never takes Orbit's folder along.
// Application data folders hold other apps' secrets without a "." in the name (browser profiles, tokens): refused,
// while the temporary folder (inside AppData on Windows) stays usable for what the agent made.
func TestMCPFilesPutRefusesAppData(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, tmp := filepath.Join(dir, "AppConfig"), filepath.Join(dir, "AppConfig", "Temp")
	os.MkdirAll(filepath.Join(cfg, "Browser"), 0o700)
	os.MkdirAll(tmp, 0o700)
	os.WriteFile(filepath.Join(cfg, "Browser", "Login Data"), []byte("PASSWORDS"), 0o600)
	os.WriteFile(filepath.Join(tmp, "report.txt"), []byte("made by the agent"), 0o600)
	t.Setenv("XDG_CONFIG_HOME", cfg) // os.UserConfigDir on Linux
	t.Setenv("AppData", cfg)         // … on Windows
	t.Setenv("TMPDIR", tmp)          // os.TempDir
	t.Setenv("TMP", tmp)
	if runtime.GOOS == "darwin" {
		t.Skip("the Mac's application folder is ~/Library, not set by a variable")
	}
	put := func(id int, p string) (string, bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"local_path": p})
		return toolText(t, session(t, o, initLine, callLine(id, "files_put", string(b)))[strconv.Itoa(id)])
	}
	if text, isErr := put(1, filepath.Join(cfg, "Browser", "Login Data")); !isErr || !strings.Contains(text, "aren't shared") {
		t.Fatalf("a browser profile was shared: %q (error %v)", text, isErr)
	}
	if len(f.vault) != 0 {
		t.Fatalf("something reached the vault: %v", f.vault)
	}
	if text, isErr := put(2, filepath.Join(tmp, "report.txt")); isErr || string(f.vault["Files/report.txt"]) != "made by the agent" {
		t.Fatalf("a file in the temporary folder: %q %v", text, f.vault)
	}
}

func TestMCPFilesPutResolvesLinks(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, ".keys"), 0o700)
	os.WriteFile(filepath.Join(dir, ".keys", "key.pem"), []byte("PRIVATE"), 0o600)
	os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("fine"), 0o600)
	link := func(target, name string) string {
		t.Helper()
		l := filepath.Join(dir, name)
		if err := os.Symlink(target, l); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
		return l
	}
	put := func(id int, p string) (string, bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"local_path": p})
		return toolText(t, session(t, o, initLine, callLine(id, "files_put", string(b)))[strconv.Itoa(id)])
	}
	for i, p := range []string{
		link(filepath.Join(dir, ".keys", "key.pem"), "notes.txt"),           // a file link into a hidden folder
		filepath.Join(link(filepath.Join(dir, ".keys"), "docs"), "key.pem"), // a folder link into it
		link(filepath.Join(o.dir, "mcp.json"), "settings.json"),             // Orbit's own token file
		filepath.Join(o.dir, "mcp.json"),                                    // and directly
	} {
		if text, isErr := put(i+1, p); !isErr || !strings.Contains(text, "aren't shared") {
			t.Errorf("files_put %s: %q (error %v)", p, text, isErr)
		}
	}
	if len(f.vault) != 0 {
		t.Fatalf("something reached the vault: %v", f.vault)
	}
	// a link to an ordinary file still works
	if text, isErr := put(9, link(filepath.Join(dir, "plain.txt"), "alias.txt")); isErr || string(f.vault["Files/alias.txt"]) != "fine" {
		t.Fatalf("link to a plain file: %q %v", text, f.vault)
	}

	// notes_import: a link to a hidden folder is refused; Orbit's folder inside an imported folder is skipped
	b, _ := json.Marshal(map[string]any{"local_path": filepath.Join(dir, "docs")})
	if text, isErr := toolText(t, session(t, o, initLine, callLine(20, "notes_import", string(b)))["20"]); !isErr {
		t.Errorf("notes_import through a link into a hidden folder: %q", text)
	}
	home := filepath.Join(dir, "home")
	os.MkdirAll(filepath.Join(home, "Notes"), 0o700)
	os.WriteFile(filepath.Join(home, "Notes", "a.md"), []byte("a"), 0o600)
	o.data = filepath.Join(home, "OrbitData")
	os.MkdirAll(o.data, 0o700)
	os.WriteFile(filepath.Join(o.data, "config.json"), []byte("{}"), 0o600)
	b, _ = json.Marshal(map[string]any{"local_path": home})
	if text, isErr := toolText(t, session(t, o, initLine, callLine(21, "notes_import", string(b)))["21"]); isErr || !strings.Contains(text, "Imported 1 of 1") {
		t.Fatalf("import of a folder that holds Orbithread's: %q", text)
	}
	if _, took := f.vault["Imported/home/OrbitData/config.json"]; took || string(f.vault["Imported/home/Notes/a.md"]) != "a" {
		t.Fatalf("vault %v", f.vault)
	}
}

func TestMCPNotesImportFolder(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Vault", "Sub"), 0o700)
	os.MkdirAll(filepath.Join(dir, "Vault", ".obsidian"), 0o700)
	os.WriteFile(filepath.Join(dir, "Vault", "a.md"), []byte("a"), 0o600)
	os.WriteFile(filepath.Join(dir, "Vault", "Sub", "b.md"), []byte("b"), 0o600)
	os.WriteFile(filepath.Join(dir, "Vault", ".obsidian", "app.json"), []byte("{}"), 0o600)
	b, _ := json.Marshal(map[string]any{"local_path": filepath.Join(dir, "Vault")})
	got := session(t, o, initLine, callLine(1, "notes_import", string(b)))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "Imported 2 of 2") {
		t.Fatalf("import: %q", text)
	}
	if string(f.vault["Imported/Vault/Sub/b.md"]) != "b" || len(f.vault) != 2 {
		t.Fatalf("vault %v", f.vault)
	}
}
