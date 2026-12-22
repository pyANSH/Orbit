// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func bookVault(t *testing.T) *Vault {
	t.Helper()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"Prep/00 — Start.md", "Prep/01 — One/01.1 — A.md", "Prep/01 — One/01.2 — B.md", "Prep/02 — Two/02.1 — C.md", "Loose.md"} {
		if _, err := v.Write(p, "# T\n\nsome words\n", "new"); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func hl(p string) Mark { return Mark{Path: p, Kind: MarkHighlight, At: 3, Len: 4, Quote: "some"} }

func TestBookMake(t *testing.T) {
	v := bookVault(t)
	b, err := v.MakeBook("prep", nil, nil, []string{"02 — Two", `01 — One\01.2 — B`}, ByUser)
	if err != nil || b.Path != "Prep" || b.Title != "Prep" || b.Chapters != 4 || !slices.Equal(b.Order, []string{"02 — Two", "01 — One/01.2 — B.md"}) {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := v.SetMarks("", []Mark{hl("Prep/00 — Start.md")}, nil, ByUser); err != nil {
		t.Fatal(err)
	}
	title := "Interview prep"
	if b, err = v.MakeBook("Prep", &title, nil, nil, ByUser); err != nil || b.Title != title || len(b.Order) != 2 || b.Marks != 1 {
		t.Fatalf("a new title lost something: %+v %v", b, err)
	}
	for _, p := range []string{"", "Nope", "Loose.md", "../x"} {
		if _, err := v.MakeBook(p, nil, nil, nil, ByUser); err == nil {
			t.Errorf("%q became a book", p)
		}
	}
	if _, err := v.MakeBook("Prep", nil, nil, []string{"nope"}, ByUser); err == nil {
		t.Error("an unknown chapter in order")
	}
}

func TestMarks(t *testing.T) {
	v := bookVault(t)
	note, _ := v.Read("Prep/01 — One/01.1 — A.md")
	// a note marked alone first, then the whole folder: both show in both
	one, err := v.SetMarks("", []Mark{hl("Prep/01 — One/01.1 — A.md")}, nil, ByUser)
	if err != nil || one[0].ID == "" || one[0].Color != "yellow" {
		t.Fatalf("%+v %v", one, err)
	}
	if len(v.Books()) != 0 {
		t.Error("a marked note isn't a book")
	}
	if _, err := v.SetMarks("Prep", []Mark{{Path: "Prep/02 — Two/02.1 — C.md", Kind: MarkBookmark, At: 1}}, nil, ByUser); err != nil {
		t.Fatal(err)
	}
	if b := v.Books(); len(b) != 1 || b[0].Path != "Prep" || b[0].Marks != 2 {
		t.Fatalf("books %+v", b)
	}
	if got := v.Marks("Prep/01 — One"); len(got) != 1 || got[0].Path != "Prep/01 — One/01.1 — A.md" {
		t.Fatalf("%+v", got)
	}
	// changed in place, then removed
	m := one[0]
	m.Color, m.Note = "green", "  ask about this "
	if _, err := v.SetMarks("Prep", []Mark{m}, nil, ByUser); err != nil {
		t.Fatal(err)
	}
	if got := v.Marks(m.Path); len(got) != 1 || got[0].Color != "green" || got[0].Note != "ask about this" || got[0].Made != one[0].Made {
		t.Fatalf("%+v", got)
	}
	if _, err := v.SetMarks("", nil, []string{m.ID}, ByUser); err != nil || len(v.Marks("")) != 1 {
		t.Fatalf("not removed: %+v %v", v.Marks(""), err)
	}
	for _, bad := range []Mark{{Path: "Prep", Kind: MarkBookmark}, {Path: "../x.md", Kind: MarkBookmark}, {Path: "Loose.md", Kind: "x"}, {Path: "Loose.md", Kind: MarkHighlight}} {
		if _, err := v.SetMarks("", []Mark{bad}, nil, ByUser); err == nil {
			t.Errorf("took %+v", bad)
		}
	}
	if now, _ := v.Read("Prep/01 — One/01.1 — A.md"); now.Hash != note.Hash {
		t.Error("the note was changed")
	}
}

func TestMarksFollowAMove(t *testing.T) {
	v := bookVault(t)
	if _, err := v.SetMarks("Prep", []Mark{hl("Prep/01 — One/01.1 — A.md"), hl("Prep/01 — One/01.2 — B.md")}, nil, ByUser); err != nil {
		t.Fatal(err)
	}
	move := func(from, to string) {
		t.Helper()
		if err := v.Move(from, to); err != nil {
			t.Fatal(err)
		}
		if err := v.MoveMarks(from, to, ByUser); err != nil {
			t.Fatal(err)
		}
	}
	move("Prep/01 — One/01.1 — A.md", "Prep/01 — One/01.1 — Again.md")
	move("Prep/01 — One", "Prep/03 — Three")
	move("Prep", "Books/Prep")
	got := v.Marks("Books/Prep")
	if len(got) != 2 || got[0].Path != "Books/Prep/03 — Three/01.1 — Again.md" || got[1].Path != "Books/Prep/03 — Three/01.2 — B.md" || len(v.Marks("")) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestMarksOfConflictCopies(t *testing.T) {
	v := bookVault(t)
	a, _ := v.SetMarks("Prep", []Mark{hl("Prep/00 — Start.md")}, nil, ByUser)
	other := `{"title":"Prep","marks":[{"id":"` + a[0].ID + `","path":"00 — Start.md","kind":"highlight","at":3,"len":4,"quote":"some","note":"later","edited":9999999999999},` +
		`{"id":"zz","path":"02 — Two/02.1 — C.md","kind":"bookmark","at":0}]}`
	if err := os.WriteFile(filepath.Join(v.Root(), "Prep", "_book (conflict 2026-12-22 0100 Laptop).json"), []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	v.Rescan()
	if got := v.Marks("Prep"); len(got) != 2 || got[0].Note != "later" {
		t.Fatalf("%+v", got)
	}
	if _, err := v.SetMarks("", nil, []string{a[0].ID, "zz"}, ByUser); err != nil || len(v.Marks("")) != 0 {
		t.Fatalf("came back: %+v %v", v.Marks(""), err)
	}
	if len(v.Books()) != 1 {
		t.Error("a conflict copy is listed as a book")
	}
	// a file edited into nonsense is never written over
	bad := filepath.Join(v.Root(), "Prep", BookFile)
	os.WriteFile(bad, []byte("{oops"), 0o600)
	v.Rescan()
	if _, err := v.SetMarks("Prep", []Mark{hl("Prep/00 — Start.md")}, nil, ByUser); err == nil || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("err %v", err)
	}
	if b, _ := os.ReadFile(bad); string(b) != "{oops" {
		t.Error("written over")
	}
}
