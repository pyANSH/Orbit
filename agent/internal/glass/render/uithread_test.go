// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A t.Fatal or t.Skip ends the goroutine it is called on. Inside s.wait or s.do that is the shell's own thread: the shell ends, and the test
// is not told. So what runs there only reads, or says t.Error, and the test judges outside. This looks at the source, and so works on every
// system: also through the test's own helpers, and through those that hand a function on to s.wait.

var endsTest = []string{"Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow", "Goexit"}

// uiRule is what of the package's test functions matters here. They are known by their declaration: many closures share a name.
type uiRule struct {
	fset  *token.FileSet
	funcs map[string]*ast.FuncDecl
	ends  map[ast.Node]string // a function that ends the test when it is called: by what
	onUI  map[ast.Node]bool   // a function that runs one of its parameters on the shell's thread
}

// body is what an identifier that is called stands for: a function of the package or a closure in a variable.
func (u *uiRule) body(e ast.Expr) (decl ast.Node, typ *ast.FuncType, body *ast.BlockStmt) {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		if lit, ok := ast.Unparen(e).(*ast.FuncLit); ok {
			return lit, lit.Type, lit.Body
		}
		return nil, nil, nil
	}
	if id.Obj == nil {
		if f := u.funcs[id.Name]; f != nil {
			return f, f.Type, f.Body
		}
		return nil, nil, nil
	}
	var is ast.Expr
	switch d := id.Obj.Decl.(type) {
	case *ast.FuncDecl:
		return d, d.Type, d.Body
	case *ast.AssignStmt:
		for i, l := range d.Lhs {
			if x, ok := l.(*ast.Ident); ok && x.Name == id.Name && len(d.Rhs) == len(d.Lhs) {
				is = d.Rhs[i]
			}
		}
	case *ast.ValueSpec:
		for i, x := range d.Names {
			if x.Name == id.Name && i < len(d.Values) {
				is = d.Values[i]
			}
		}
	}
	if lit, ok := is.(*ast.FuncLit); ok {
		return lit, lit.Type, lit.Body
	}
	return nil, nil, nil
}

// ender says by what a call ends the test, "" when it doesn't.
func (u *uiRule) ender(c *ast.CallExpr) string {
	if x, ok := c.Fun.(*ast.SelectorExpr); ok {
		if slices.Contains(endsTest, x.Sel.Name) {
			return x.Sel.Name
		}
		return ""
	}
	id, ok := c.Fun.(*ast.Ident)
	if !ok { // a closure that is called where it stands: what is in it is seen anyway
		return ""
	}
	if decl, _, _ := u.body(id); decl != nil && u.ends[decl] != "" {
		return id.Name + ", which calls " + u.ends[decl]
	}
	return ""
}

// hands says whether a call runs the functions it is given on the shell's thread.
func (u *uiRule) hands(c *ast.CallExpr) bool {
	if x, ok := c.Fun.(*ast.SelectorExpr); ok {
		return x.Sel.Name == "wait" || x.Sel.Name == "do"
	}
	decl, _, _ := u.body(c.Fun)
	return decl != nil && u.onUI[decl]
}

func calls(n ast.Node, f func(*ast.CallExpr)) {
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			f(c)
		}
		return true
	})
}

// endings lists the calls in files that would end the shell's thread.
func endings(fset *token.FileSet, files []*ast.File) []string {
	u := &uiRule{fset, map[string]*ast.FuncDecl{}, map[ast.Node]string{}, map[ast.Node]bool{}}
	type function struct {
		decl ast.Node
		typ  *ast.FuncType
		body *ast.BlockStmt
	}
	var all []function
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch d := n.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Body != nil {
					u.funcs[d.Name.Name] = d
					all = append(all, function{d, d.Type, d.Body})
				}
			case *ast.FuncLit:
				all = append(all, function{d, d.Type, d.Body})
			}
			return true
		})
	}
	for again := true; again; {
		again = false
		for _, f := range all {
			if u.ends[f.decl] == "" {
				calls(f.body, func(c *ast.CallExpr) {
					if by := u.ender(c); by != "" && u.ends[f.decl] == "" {
						u.ends[f.decl], again = by, true
					}
				})
			}
			if u.onUI[f.decl] {
				continue
			}
			params := map[*ast.Object]bool{}
			for _, p := range f.typ.Params.List {
				if _, ok := p.Type.(*ast.FuncType); ok {
					for _, name := range p.Names {
						params[name.Obj] = true
					}
				}
			}
			calls(f.body, func(c *ast.CallExpr) {
				if len(params) == 0 || !u.hands(c) {
					return
				}
				for _, a := range c.Args {
					ast.Inspect(a, func(n ast.Node) bool {
						if id, ok := n.(*ast.Ident); ok && id.Obj != nil && params[id.Obj] && !u.onUI[f.decl] {
							u.onUI[f.decl], again = true, true
						}
						return true
					})
				}
			})
		}
	}
	found := map[string]bool{}
	for _, f := range files {
		calls(f, func(c *ast.CallExpr) {
			if !u.hands(c) {
				return
			}
			for _, a := range c.Args {
				if x, ok := a.(*ast.SelectorExpr); ok && x.Sel.Name != "Goexit" && slices.Contains(endsTest, x.Sel.Name) { // s.do(t.FailNow); a test of the end itself hands on Goexit
					at := fset.Position(x.Pos())
					found[fmt.Sprintf("%s:%d: %s", filepath.Base(at.Filename), at.Line, x.Sel.Name)] = true
				}
				_, _, body := u.body(a)
				if body == nil {
					continue
				}
				calls(body, func(c *ast.CallExpr) {
					if by := u.ender(c); by != "" {
						at := fset.Position(c.Pos())
						found[fmt.Sprintf("%s:%d: %s", filepath.Base(at.Filename), at.Line, by)] = true
					}
				})
			}
		})
	}
	return slices.Sorted(maps.Keys(found))
}

func TestNothingEndsTheShellsThread(t *testing.T) {
	names, err := filepath.Glob("*_windows_test.go")
	if err != nil || len(names) < 10 {
		t.Fatalf("%d files: %v", len(names), err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	for _, at := range endings(fset, files) {
		t.Errorf("%s ends the shell's own thread: read it inside s.wait and judge it outside", at)
	}
}

// The look itself finds what it should.
func TestEndings(t *testing.T) {
	const head = "package x\nfunc helper(t *T) { t.Helper(); deeper(t) }\nfunc deeper(t *T) { t.Skip(1) }\nfunc TestX(t *T) {\n"
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"outside", `s.wait(func() { x = 1 }); if x == 0 { t.Fatal(1) }`, nil},
		{"an error is fine", `s.wait(func() { t.Error(1) })`, nil},
		{"fatal", `s.wait(func() { t.Fatal(1) })`, []string{"Fatal"}},
		{"skip in do", `s.do(func() { if x { t.Skipf("") } })`, []string{"Skipf"}},
		{"deep inside", `s.wait(func() { for { f(func() { t.FailNow() }) } })`, []string{"FailNow"}},
		{"a helper", `s.wait(func() { helper(t) })`, []string{"helper, which calls deeper, which calls Skip"}},
		{"a closure", `at := func() { t.Fatalf("") }; s.wait(func() { at() })`, []string{"at, which calls Fatalf"}},
		{"by name", `look := func() { t.SkipNow() }; s.wait(look)`, []string{"SkipNow"}},
		{"the method itself", `s.do(t.FailNow)`, []string{"FailNow"}},
		{"another closure of that name", "{ at := func() { t.Fatalf(``) }; at() }; at := func() {}; s.wait(func() { at() })", nil},
		{"handed on", `step := func(f func()) { s.wait(func() { f() }) }; step(func() { t.Skip(1) })`, []string{"Skip"}},
		{"handed on twice", `a := func(f func()) { s.do(f) }; b := func(f func()) { a(f) }; b(func() { t.Fatal(1) })`, []string{"Fatal"}},
		{"not handed on", `step := func(f func()) { f(); s.wait(func() {}) }; step(func() { t.Skip(1) })`, nil},
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "x.go", head+c.src+"\n}", 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := endings(fset, []*ast.File{f})
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], "x.go:5: ")
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
