// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultReveal(t *testing.T) {
	e := vaultEnv(t, nil)
	var shown string
	old := vaultShow
	vaultShow = func(p string) error { shown = p; return nil }
	t.Cleanup(func() { vaultShow = old })

	if w := e.req("POST", "/api/vault/reveal", local, testKey, `{"path":"Welcome.md"}`); w.Code != 200 {
		t.Fatalf("reveal: %d %s", w.Code, w.Body)
	}
	if !filepath.IsAbs(shown) || !strings.HasSuffix(shown, "Welcome.md") {
		t.Fatalf("showed %q", shown)
	}
	shown = ""
	for body, code := range map[string]int{`{"path":""}`: 400, `{"path":"../x.md"}`: 400, `{"path":"Nope.md"}`: 404} {
		if w := e.req("POST", "/api/vault/reveal", local, testKey, body); w.Code != code {
			t.Errorf("%s: %d, want %d", body, w.Code, code)
		}
	}
	if w := e.req("POST", "/api/vault/reveal", local, "", `{"path":"Welcome.md"}`); w.Code < 400 {
		t.Errorf("without the key: %d", w.Code)
	}
	if shown != "" {
		t.Errorf("a refused request showed %q", shown)
	}
}
