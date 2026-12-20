// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestVaultBases(t *testing.T) {
	e := vaultEnv(t, nil)
	// the seeded Tasks database becomes a base
	w := e.req("POST", "/api/vault/base/from-db?path=Databases/Tasks", local, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"path":"Databases/Tasks/Tasks.base"`) {
		t.Fatalf("from-db: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/vault/base/from-db?path=Databases/Tasks", local, testKey, ""); w.Code != 409 {
		t.Fatalf("from-db again: %d", w.Code)
	}
	if w := e.req("POST", "/api/vault/base/from-db?path=Inbox", local, testKey, ""); w.Code != 404 {
		t.Fatalf("from-db, not a database: %d", w.Code)
	}
	w = e.req("GET", "/api/vault/bases", local, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `{"path":"Databases/Tasks/Tasks.base","name":"Tasks","views":[{"name":"Table","type":"table"},{"name":"Board","type":"board"},{"name":"Calendar","type":"calendar"}]}`) {
		t.Fatalf("bases: %d %s", w.Code, w.Body)
	}
	w = e.req("GET", "/api/vault/base?path="+url.QueryEscape("Databases/Tasks/Tasks.base"), local, testKey, "")
	var f struct {
		Path, Name, Hash string
		Base             json.RawMessage
	}
	json.Unmarshal(w.Body.Bytes(), &f)
	if w.Code != 200 || f.Hash == "" || f.Name != "Tasks" || !strings.HasPrefix(string(f.Base), `{"filters":{"and":["file.inFolder(\"Databases/Tasks\")"`) {
		t.Fatalf("base: %d %s", w.Code, w.Body)
	}

	// edit: add an Obsidian-only key and a view; stale hashes are refused
	edited := strings.Replace(string(f.Base), `{"filters"`, `{"obsidian":{"columnSize":{"file.name":200}},"filters"`, 1)
	body, _ := json.Marshal(map[string]any{"base": json.RawMessage(edited), "ifHash": f.Hash})
	w = e.req("PUT", "/api/vault/base?path=Databases/Tasks/Tasks.base", local, testKey, string(body))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"base":{"obsidian":{"columnSize":{"file.name":200}},"filters"`) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/vault/base?path=Databases/Tasks/Tasks.base", local, testKey, string(body)); w.Code != 409 {
		t.Fatalf("stale put: %d", w.Code)
	}
	if w := e.req("PUT", "/api/vault/base?path=Databases/Tasks/Tasks.base", local, testKey, `{"ifHash":""}`); w.Code != 400 {
		t.Fatalf("no base: %d", w.Code)
	}
	if w := e.req("PUT", "/api/vault/base?path=../x.base", local, testKey, `{"base":{}}`); w.Code != 400 {
		t.Fatalf("bad path: %d", w.Code)
	}
	if w := e.req("PUT", "/api/vault/base?path=x.md", local, testKey, `{"base":{}}`); w.Code != 400 {
		t.Fatalf("not a .base: %d", w.Code)
	}
	if w := e.req("PUT", "/api/vault/base?path=New.base", local, testKey, `{"base":{"views":[{"type":"table","name":"T"}]},"ifHash":"new"}`); w.Code != 200 {
		t.Fatalf("new base: %d %s", w.Code, w.Body)
	}

	// a row from the board view, then the query sees it in its group
	w = e.req("POST", "/api/vault/base/row", local, testKey, `{"path":"Databases/Tasks/Tasks.base","view":"Board","title":"Write docs","props":{"status":"doing","priority":"2"}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"path":"Databases/Tasks/Write docs.md"`) || !strings.Contains(w.Body.String(), `"priority":2`) {
		t.Fatalf("row: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/vault/base/row", local, testKey, `{"path":"Databases/Tasks/Tasks.base"}`); w.Code != 400 {
		t.Fatalf("row without title: %d", w.Code)
	}
	w = e.req("POST", "/api/vault/base/query", local, testKey, `{"path":"Databases/Tasks/Tasks.base","view":"Board"}`)
	var res struct {
		View    struct{ Name, Type string }
		Columns []struct {
			ID, Name, Type string
			Options        []string
			Editable       bool
		}
		GroupBy string
		Groups  []struct {
			Key  string
			Rows []int
		}
		Rows []struct {
			Path   string
			Values map[string]any
		}
		Total  int
		Errors []any
	}
	json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.View.Type != "board" || res.GroupBy != "status" || res.Total != 1 || len(res.Groups) != 3 ||
		res.Groups[1].Key != "doing" || len(res.Groups[1].Rows) != 1 || res.Errors == nil {
		t.Fatalf("query: %d %s", w.Code, w.Body)
	}
	if c := res.Columns[1]; c.ID != "status" || c.Type != "select" || !c.Editable || len(c.Options) != 3 || res.Columns[0].Editable {
		t.Fatalf("columns %+v", res.Columns)
	}
	// inline (a ```base block in a note), YAML text
	w = e.req("POST", "/api/vault/base/query", local, testKey, `{"base":"filters: status == \"doing\"\nviews:\n  - type: table\n    name: X\n","from":"Welcome.md"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Databases/Tasks/Write docs.md"`) {
		t.Fatalf("inline: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/vault/base/query", local, testKey, `{"path":"Databases/Tasks/Tasks.base","view":"Nope"}`); w.Code != 400 {
		t.Fatalf("unknown view: %d", w.Code)
	}
	if w := e.req("POST", "/api/vault/base/query", local, testKey, `{"path":"Missing.base"}`); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}

	// the agents' mount answers the same
	tok := connectAgent(t, e)
	if w := e.xreq("GET", "/api/x/v1/vault/bases", tok, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"New.base"`) {
		t.Fatalf("agents' bases: %d %s", w.Code, w.Body)
	}
	if w := e.xreq("POST", "/api/x/v1/vault/base/query", tok, `{"path":"Databases/Tasks/Tasks.base"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"Write docs"`) {
		t.Fatalf("agents' query: %d %s", w.Code, w.Body)
	}
	if w := e.xreq("GET", "/api/x/v1/vault/bases", "", ""); w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
}
