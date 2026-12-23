// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestVaultBookRoutes(t *testing.T) {
	e := vaultEnv(t, nil)
	for _, p := range []string{"Prep/01 — One/01.1 — A.md", "Prep/02 — Two/02.1 — B.md"} {
		if w := e.req("PUT", "/api/vault/note?path="+url.QueryEscape(p), local, testKey, `{"content":"# A\n\nwords here"}`); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	if w := e.req("POST", "/api/vault/books", local, testKey, `{"path":"Prep","title":"Prep book"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"chapters":2`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/vault/books", local, testKey, `{"path":"Nope"}`); w.Code != 404 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := e.req("POST", "/api/vault/marks", local, testKey, `{"book":"Prep","set":[{"path":"Prep/01 — One/01.1 — A.md","kind":"highlight","at":2,"len":5,"quote":"words","color":"blue"}]}`)
	var r struct{ Marks []struct{ ID string } }
	json.Unmarshal(w.Body.Bytes(), &r)
	if w.Code != 200 || len(r.Marks) != 1 || r.Marks[0].ID == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/vault/move", local, testKey, `{"from":"Prep/01 — One","to":"Prep/01 — First"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := e.req("GET", "/api/vault/marks?path=Prep", local, testKey, ""); !strings.Contains(w.Body.String(), `"Prep/01 — First/01.1 — A.md"`) {
		t.Fatalf("the highlight didn't follow: %s", w.Body)
	}
	if w := e.req("POST", "/api/vault/marks", local, testKey, `{"del":["`+r.Marks[0].ID+`"]}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := e.req("GET", "/api/vault/books", local, testKey, ""); !strings.Contains(w.Body.String(), `"title":"Prep book"`) || !strings.Contains(w.Body.String(), `"marks":0`) {
		t.Fatalf("%s", w.Body)
	}
}
