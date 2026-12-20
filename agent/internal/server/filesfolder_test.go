// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"orbit/internal/config"
	"orbit/internal/registry"
)

func TestFilesFolder(t *testing.T) {
	def, pics, own, all := t.TempDir(), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "saved")
	old := shotPictures
	shotPictures = func() string { return pics }
	t.Cleanup(func() { shotPictures = old })
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.DownloadsDir = def })
	s := e.srv
	call := func(method, body string) folderView {
		t.Helper()
		w := e.req(method, "/api/files/folder", local, testKey, body)
		var v folderView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("%s %s: %d %s", method, body, w.Code, w.Body)
		}
		return v
	}
	shots := func() string { return s.shotFolder(s.cfg.Get().Screenshots) }

	// a screenshots folder chosen earlier keeps working
	if _, err := e.cfg.Update(func(c *config.Config) error { c.Screenshots.Folder = own; return nil }); err != nil {
		t.Fatal(err)
	}
	if v := call("GET", ""); v.Folder != def || v.DefaultFolder != def || s.downloadsDir() != def || shots() != own {
		t.Fatalf("before: %+v, shots %s", v, shots())
	}
	// one folder for both
	b, _ := json.Marshal(map[string]string{"folder": " " + all + string(filepath.Separator)})
	if v := call("PUT", string(b)); v.Folder != all || v.DefaultFolder != def || s.downloadsDir() != all || shots() != all {
		t.Fatalf("set: %+v, files %s, shots %s", v, s.downloadsDir(), shots())
	}
	if st, err := os.Stat(all); err != nil || !st.IsDir() {
		t.Fatalf("not made: %v", err)
	}
	for _, bad := range []string{`{"folder":"relative/x"}`, `{"folder":"\\\\server\\share"}`, `{"folder":"/a\u0000b"}`, `{}`} {
		if w := e.req("PUT", "/api/files/folder", local, testKey, bad); w.Code != 400 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if s.downloadsDir() != all {
		t.Error("a refused folder changed it")
	}
	// a folder that can't be made (a drive that is gone): the default, the choice kept
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	b, _ = json.Marshal(map[string]string{"folder": filepath.Join(file, "x")})
	if v := call("PUT", string(b)); v.Folder != filepath.Join(file, "x") || s.downloadsDir() != def {
		t.Errorf("unusable: %+v, files %s", v, s.downloadsDir())
	}
	// "" and the default's own path are the default
	b, _ = json.Marshal(map[string]string{"folder": def})
	for _, body := range []string{string(b), `{"folder":""}`} {
		if v := call("PUT", body); v.Folder != def || e.cfg.Get().FilesFolder != "" || shots() != filepath.Join(pics, shotFolderDir) {
			t.Errorf("%s: %+v, shots %s", body, v, shots())
		}
	}
	// this PC's dashboard only
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	for _, m := range []string{"GET", "PUT"} {
		if w := e.req(m, "/api/files/folder", "100.64.5.5:1", tok, `{"folder":""}`); w.Code != 403 {
			t.Errorf("a phone's %s: %d", m, w.Code)
		}
	}
}
