// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"orbit/internal/auth"
)

var crmPaths = []string{
	"CRM/People/_database.json", "CRM/People/People.base",
	"CRM/Companies/_database.json", "CRM/Companies/Companies.base",
	"CRM/Deals/_database.json", "CRM/Deals/Deals.base",
	"CRM/Projects/_database.json", "CRM/Projects/Projects.base",
	"CRM/Follow-ups/_database.json", "CRM/Follow-ups/Follow-ups.base",
}

type crmSetup struct{ Created, Kept []string }

func crmAnswer(t *testing.T, code int, body string) crmSetup {
	t.Helper()
	var a crmSetup
	if err := json.Unmarshal([]byte(body), &a); err != nil || code != 200 {
		t.Fatalf("setup: %d %s", code, body)
	}
	if a.Created == nil || a.Kept == nil {
		t.Fatalf("a list is missing: %s", body)
	}
	return a
}

// vaultFiles is every file under the vault, hidden ones left out, by path.
func vaultFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVaultCRMSetup(t *testing.T) {
	e := vaultEnv(t, nil)
	v, err := e.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	before := vaultFiles(t, v.Root())
	w := e.req("POST", "/api/vault/crm/setup", local, testKey, "")
	a := crmAnswer(t, w.Code, w.Body.String())
	if !reflect.DeepEqual(a.Created, crmPaths) || len(a.Kept) != 0 {
		t.Fatalf("fresh vault: %+v", a)
	}
	after := vaultFiles(t, v.Root())
	for p, c := range before {
		if after[p] != c {
			t.Errorf("%s changed", p)
		}
	}
	// byte for byte the files of the sample vault
	for _, p := range crmPaths {
		want, err := os.ReadFile(filepath.Join("..", "..", "..", "demo", "crm-vault", filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		if after[p] != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("%s is\n%s", p, after[p])
		}
	}
	// again: nothing to do, nothing changes
	w = e.req("POST", "/api/vault/crm/setup", local, testKey, "")
	a = crmAnswer(t, w.Code, w.Body.String())
	if len(a.Created) != 0 || !reflect.DeepEqual(a.Kept, crmPaths) {
		t.Fatalf("twice: %+v", a)
	}
	if !reflect.DeepEqual(vaultFiles(t, v.Root()), after) {
		t.Fatal("the second setup changed a file")
	}

	// rows that don't name type or status get the defaults, through both routes
	w = e.req("POST", "/api/vault/rows", local, testKey, `{"db":"CRM/Follow-ups","title":"Call Ada","props":{"due":"2027-01-05"}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"follow-up"`) || !strings.Contains(w.Body.String(), `"status":"open"`) {
		t.Fatalf("row: %d %s", w.Code, w.Body)
	}
	w = e.req("POST", "/api/vault/base/row", local, testKey, `{"path":"CRM/Deals/Deals.base","view":"Pipeline","title":"New site"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"path":"CRM/Deals/New site.md"`) || !strings.Contains(w.Body.String(), `"type":"deal"`) ||
		!strings.Contains(w.Body.String(), `"stage":"lead"`) {
		t.Fatalf("base row: %d %s", w.Code, w.Body)
	}
	w = e.req("POST", "/api/vault/base/query", local, testKey, `{"path":"CRM/Deals/Deals.base","view":"Pipeline"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"kanban"`) ||
		!strings.Contains(w.Body.String(), `"groups":[{"key":"lead","rows":[0]},{"key":"talking","rows":[]},{"key":"proposal","rows":[]},{"key":"won","rows":[]},{"key":"lost","rows":[]}]`) {
		t.Fatalf("pipeline: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/vault/dbs", local, testKey, ""); !strings.Contains(w.Body.String(), `"default":"lead"`) {
		t.Fatalf("dbs without the defaults: %s", w.Body)
	}
}

func TestVaultCRMSetupKeepsFiles(t *testing.T) {
	e := vaultEnv(t, nil)
	v, err := e.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	e.req("GET", "/api/vault/tree", local, testKey, "") // indexed before the files below are made outside Orbit
	own := map[string]string{
		"CRM/People/_database.json":    `{"name":"My people","fields":[{"name":"nick","type":"text"}]}`,
		"CRM/Companies/companies.BASE": "views: []\n",
		"CRM/People/Ada.md":            "---\r\ntype: person\r\n---\r\nhello\r\n",
	}
	for p, c := range own {
		fp := filepath.Join(v.Root(), filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fp, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := e.req("POST", "/api/vault/crm/setup", local, testKey, "")
	a := crmAnswer(t, w.Code, w.Body.String())
	if !reflect.DeepEqual(a.Kept, []string{"CRM/People/_database.json", "CRM/Companies/Companies.base"}) || len(a.Created) != 8 {
		t.Fatalf("%+v", a)
	}
	files := vaultFiles(t, v.Root())
	for p, c := range own {
		if files[p] != c {
			t.Errorf("%s is now %q", p, files[p])
		}
	}
	if _, twice := files["CRM/Companies/Companies.base"]; twice && files["CRM/Companies/companies.BASE"] != "" {
		t.Error("a second Companies.base beside the user's")
	}
}

func TestVaultCRMSetupPeers(t *testing.T) {
	e := vaultEnv(t, nil)
	v, err := e.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	tok := e.pair(t, "phone1", "phone", "100.64.1.9")
	e.setPerm("phone1", auth.PermFiles, auth.Deny)
	if w := e.req("POST", "/api/vault/crm/setup", "100.64.1.9:5000", tok, ""); w.Code != 403 {
		t.Fatalf("without files: %d", w.Code)
	}
	if w := e.req("POST", "/api/vault/crm/setup", "100.64.1.9:5000", "wrong", ""); w.Code != 401 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(v.Root(), "CRM")); !os.IsNotExist(err) {
		t.Fatalf("a refused setup wrote: %v", err)
	}
	e.setPerm("phone1", auth.PermFiles, auth.Allow)
	w := e.req("POST", "/api/vault/crm/setup", "100.64.1.9:5000", tok, "")
	if a := crmAnswer(t, w.Code, w.Body.String()); len(a.Created) != 10 {
		t.Fatalf("phone: %+v", a)
	}
	// the agents' mount
	if w := e.xreq("POST", "/api/x/v1/vault/crm/setup", "", ""); w.Code != 401 {
		t.Fatalf("agents without a token: %d", w.Code)
	}
	if w := e.req("DELETE", "/api/vault/entry?path="+url.QueryEscape("CRM/Deals/Deals.base"), local, testKey, ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	w = e.xreq("POST", "/api/x/v1/vault/crm/setup", connectAgent(t, e), "")
	if a := crmAnswer(t, w.Code, w.Body.String()); !reflect.DeepEqual(a.Created, []string{"CRM/Deals/Deals.base"}) || len(a.Kept) != 9 {
		t.Fatalf("agent: %+v", a)
	}
}
