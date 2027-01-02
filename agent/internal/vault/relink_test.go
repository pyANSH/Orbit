// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"strings"
	"testing"
)

func vaultWith(t *testing.T, notes map[string]string) *Vault {
	t.Helper()
	v := open(t)
	for p, c := range notes {
		if _, err := v.Write(p, c, IfNew); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	return v
}

func content(t *testing.T, v *Vault, p string) string {
	t.Helper()
	n, err := v.Read(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return n.Content
}

func TestPropertyLinks(t *testing.T) {
	v := vaultWith(t, map[string]string{
		"CRM/Companies/Acme.md":    "---\ntype: company\n---\n",
		"CRM/Companies/Cal.com.md": "---\ntype: company\n---\n",
		"CRM/People/Ada.md":        "---\ncompany: \"[[Acme|the shop]]\"\nalso: ['[[Cal.com]]', plain]\n---\n[[Body]] and [[Acme]]\n",
		"CRM/People/Ben.md":        "---\ncompany: see [[Acme#Team]] too # [[Body]]\n---\n",
		"Body.md":                  "",
	})
	n, err := v.Read("CRM/People/Ada.md")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range n.Links {
		got = append(got, l.Target+">"+l.Path)
	}
	if s := strings.Join(got, " "); s != "Acme>CRM/Companies/Acme.md Cal.com>CRM/Companies/Cal.com.md Body>Body.md" {
		t.Errorf("links: %s", s)
	}
	back := func(p string) string {
		n, _ := v.Read(p)
		var out []string
		for _, r := range n.Backlinks {
			out = append(out, r.Title)
		}
		return strings.Join(out, " ")
	}
	if back("CRM/Companies/Acme.md") != "Ada Ben" || back("CRM/Companies/Cal.com.md") != "Ada" || back("Body.md") != "Ada" {
		t.Errorf("backlinks: %q %q %q", back("CRM/Companies/Acme.md"), back("CRM/Companies/Cal.com.md"), back("Body.md"))
	}
	r, err := v.QueryBase(BaseQuery{Base: []byte(`{"filters":"file.hasLink(\"Acme\")","views":[{"type":"table","name":"x","order":["file.links"]}]}`)})
	if err != nil || len(r.Errors) > 0 || r.Total != 2 {
		t.Errorf("hasLink: %+v %v", r, err)
	}
	// a file of that name comes before the note
	if _, err := v.PutFile("Cal.com", strings.NewReader("x"), true); err != nil {
		t.Fatal(err)
	}
	if got := v.resolve("Cal.com", "Body.md"); got != "Cal.com" {
		t.Errorf("Cal.com → %q", got)
	}
}

func TestRenameKeepsLinks(t *testing.T) {
	const before = "---\n" +
		"# who [[Acme]] is\n" +
		"company: \"[[Acme]]\"\n" +
		"single: '[[Acme|it''s theirs]]' # [[Acme]] stays\n" +
		"path: \"[[CRM/Companies/Acme]]\"\n" +
		"ext: \"[[CRM/Companies/Acme.md#Team|team]]\"\n" +
		"version: 1.10\n" +
		"inline: [ 1.10, \"[[Acme]]\", '[[Other]]' ]\n" +
		"list:\n" +
		"  - \"[[Acme#Team|team]]\"   # first\n" +
		"  - 0.50\n" +
		"  - '[[Other]]'\n" +
		"flat:\n- '[[acme]]'\n" +
		"nested:\n  who: '[[Acme]]'\n  n: 1.0\n" +
		"text: |\n  One [[Acme]]\n    two\n" +
		"---\n" +
		"\n# About [[Acme]]\n\n" +
		"[[Acme|label]] ![[Acme#Team]] [[ Acme ]] [[Other]] [[CRM/Companies/Acme]] [md](../Companies/Acme.md)\n" +
		"| [[Acme\\|cell]] | [[CRM/Companies/Acme\\|cell]] |\n" +
		"`[[Acme]]` and\r\n" +
		"```\n[[Acme]]\n```\n" +
		"end [[Acme]]"
	const after = "---\n" +
		"# who [[Acme]] is\n" +
		"company: \"[[Bob's & Co]]\"\n" +
		"single: \"[[Bob's & Co|it's theirs]]\" # [[Acme]] stays\n" +
		"path: \"[[CRM/Companies/Bob's & Co]]\"\n" +
		"ext: \"[[CRM/Companies/Bob's & Co.md#Team|team]]\"\n" +
		"version: 1.10\n" +
		"inline: [ 1.10, \"[[Bob's & Co]]\", '[[Other]]' ]\n" +
		"list:\n" +
		"  - \"[[Bob's & Co#Team|team]]\"   # first\n" +
		"  - 0.50\n" +
		"  - '[[Other]]'\n" +
		"flat:\n- \"[[Bob's & Co]]\"\n" +
		"nested:\n  who: '[[Bob''s & Co]]'\n  n: 1.0\n" +
		"text: |\n  One [[Bob's & Co]]\n    two\n" +
		"---\n" +
		"\n# About [[Bob's & Co]]\n\n" +
		"[[Bob's & Co|label]] ![[Bob's & Co#Team]] [[Bob's & Co]] [[Other]] [[CRM/Companies/Bob's & Co]] [md](../Companies/Acme.md)\n" +
		"| [[Bob's & Co\\|cell]] | [[CRM/Companies/Bob's & Co\\|cell]] |\n" +
		"`[[Acme]]` and\r\n" +
		"```\n[[Acme]]\n```\n" +
		"end [[Bob's & Co]]"
	v := vaultWith(t, map[string]string{
		"CRM/Companies/Acme.md": "---\ntype: company\n---\nAbout [[Acme]] itself.\n",
		"Other.md":              "no links\n",
		"Code only.md":          "`[[Acme]]`\n",
		"CRM/People/Ada.md":     before,
		"CRM/People/Win.md":     "\ufeff---\r\ncompany: \"[[Acme]]\"\r\nrole: x\r\n---\r\nText [[Acme]]\r\n",
	})
	if err := v.Move("CRM/Companies/Acme.md", "CRM/Companies/Bob's & Co.md"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "CRM/People/Ada.md"); got != after {
		t.Errorf("got\n%s\nwant\n%s", got, after)
	}
	if got := content(t, v, "CRM/People/Win.md"); got != "\ufeff---\r\ncompany: \"[[Bob's & Co]]\"\r\nrole: x\r\n---\r\nText [[Bob's & Co]]\r\n" {
		t.Errorf("Windows line ends: %q", got)
	}
	if got := content(t, v, "CRM/Companies/Bob's & Co.md"); got != "---\ntype: company\n---\nAbout [[Bob's & Co]] itself.\n" {
		t.Errorf("itself: %q", got)
	}
	if got := content(t, v, "Code only.md"); got != "`[[Acme]]`\n" {
		t.Errorf("code: %q", got)
	}
	n, _ := v.Read("CRM/People/Ada.md")
	if n.Props["single"] != "[[Bob's & Co|it's theirs]]" || n.Props["nested"] != "who: '[[Bob''s & Co]]'\nn: 1.0" {
		t.Errorf("props: %#v", n.Props)
	}
	co, _ := v.Read("CRM/Companies/Bob's & Co.md")
	if len(co.Backlinks) != 2 {
		t.Errorf("backlinks: %+v", co.Backlinks)
	}
	// and back again
	if err := v.Move("CRM/Companies/Bob's & Co.md", "CRM/Companies/Acme.md"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "CRM/People/Win.md"); got != "\ufeff---\r\ncompany: \"[[Acme]]\"\r\nrole: x\r\n---\r\nText [[Acme]]\r\n" {
		t.Errorf("back: %q", got)
	}
}

func TestRenameToATakenName(t *testing.T) {
	v := vaultWith(t, map[string]string{
		"CRM/Companies/Acme.md": "x",
		"Twin.md":               "another note of that name",
		"CRM/People/Ada.md":     "---\ncompany: \"[[Acme|shop]]\"\n---\n[[Acme#Team]]\n",
		"CRM/Companies/Near.md": "[[Acme]]\n", // next to it, the name alone finds it
	})
	if err := v.Move("CRM/Companies/Acme.md", "CRM/Companies/Twin.md"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "CRM/People/Ada.md"); got != "---\ncompany: \"[[CRM/Companies/Twin|shop]]\"\n---\n[[CRM/Companies/Twin#Team]]\n" {
		t.Errorf("%q", got)
	}
	if got := content(t, v, "CRM/Companies/Near.md"); got != "[[Twin]]\n" {
		t.Errorf("near: %q", got)
	}
}

func TestMoveFolderKeepsShortLinks(t *testing.T) {
	const ada = "---\ncompany: '[[Acme]]'\n---\n[[Acme]] [[CRM/Companies/Acme|a]] [[../Companies/Acme]] [[Companies/Acme]]\n"
	v := vaultWith(t, map[string]string{
		"CRM/Companies/Acme.md": "[[Acme]]\n",
		"CRM/People/Ada.md":     ada,
		"Index.md":              "[[Ada]] [[CRM/People/Ada.md]]\n",
	})
	if err := v.Move("CRM/Companies", "Clients"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "CRM/People/Ada.md"); got != "---\ncompany: '[[Acme]]'\n---\n[[Acme]] [[Clients/Acme|a]] [[Clients/Acme]] [[Clients/Acme]]\n" {
		t.Errorf("%q", got)
	}
	// the linking note moves too: links that still find their note stay as they are
	v = vaultWith(t, map[string]string{"CRM/Companies/Acme.md": "x", "CRM/People/Ada.md": ada, "Index.md": "[[Ada]] [[CRM/People/Ada.md]]\n"})
	if err := v.Move("CRM", "Work"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "Work/People/Ada.md"); got != "---\ncompany: '[[Acme]]'\n---\n[[Acme]] [[Work/Companies/Acme|a]] [[../Companies/Acme]] [[Companies/Acme]]\n" {
		t.Errorf("%q", got)
	}
	if got := content(t, v, "Index.md"); got != "[[Ada]] [[Work/People/Ada.md]]\n" {
		t.Errorf("%q", got)
	}
}

// A YAML anchor or tag in front of a value is kept: other lines may point to it.
func TestRenameKeepsAnchors(t *testing.T) {
	v := vaultWith(t, map[string]string{
		"Acme.md": "x",
		"L.md":    "---\nj: &a \"[[Acme]]\"\nk: *a\nt: !!str '[[Acme]]'\nlist: [&b \"[[Acme]]\", *b]\npic: \"![[Acme]]\"\n---\n",
	})
	if err := v.Move("Acme.md", "New.md"); err != nil {
		t.Fatal(err)
	}
	want := "---\nj: &a \"[[New]]\"\nk: *a\nt: !!str \"[[New]]\"\nlist: [&b \"[[New]]\", *b]\npic: \"![[New]]\"\n---\n"
	if got := content(t, v, "L.md"); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
}

func TestRenameOddNames(t *testing.T) {
	v := vaultWith(t, map[string]string{
		"A.md":   "x",
		"Cal.md": "x",
		"L.md":   "---\nlist: [see [[A]], \"[[Cal]]\"]\n---\n[[A]] [[Cal]] [[Cal.md]]\n",
	})
	// a name no wikilink can hold: the link stays as it was written
	if err := v.Move("A.md", "A #1.md"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "L.md"); !strings.HasSuffix(got, "\n[[A]] [[Cal]] [[Cal.md]]\n") {
		t.Errorf("%q", got)
	}
	if err := v.Move("A #1.md", "A.md"); err != nil {
		t.Fatal(err)
	}
	// a comma in an inline list needs quotes; a name with a dot
	if err := v.Move("A.md", "B, C.md"); err != nil {
		t.Fatal(err)
	}
	if err := v.Move("Cal.md", "Cal.com.md"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, v, "L.md"); got != "---\nlist: [\"see [[B, C]]\", \"[[Cal.com]]\"]\n---\n[[B, C]] [[Cal.com]] [[Cal.com]]\n" {
		t.Errorf("%q", got)
	}
	n, _ := v.Read("L.md")
	for _, l := range n.Links {
		if l.Path == "" {
			t.Errorf("[[%s]] is broken", l.Target)
		}
	}
}
