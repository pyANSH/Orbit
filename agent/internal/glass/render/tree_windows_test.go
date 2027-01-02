// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

// count is how many visuals are in one.
func (v *visual) count() (n int32) {
	call(v.children(), 6, uintptr(unsafe.Pointer(&n)))
	return n
}

// Real content comes, goes, moves from one part of a panel to another and changes its kind, all in one step. The compositor
// refuses a visual that is in two places, and that closes the shell.
func TestTreeTakesAnyChange(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	r := rand.New(rand.NewPCG(1, 2))
	tree := func() *core.Node {
		root := &core.Node{ID: "root", Mat: core.DarkGlass, Radius: 20, R: core.Rect{W: 300, H: 300}}
		at := []*core.Node{root}
		for i := range 4 + r.IntN(3) {
			n := &core.Node{ID: fmt.Sprintf("group%d", r.IntN(7)), R: core.Rect{Y: float64(i * 10), W: 100 + float64(r.IntN(3)), H: 40}, Scroll: r.IntN(4) == 0, Mat: core.Mat(r.IntN(2) * int(core.Cell))}
			root.Kids = append(root.Kids, n)
			at = append(at, n)
		}
		for range 14 {
			to := at[r.IntN(len(at))]
			n := &core.Node{ID: fmt.Sprintf("row%d", r.IntN(12)), Kind: []core.Kind{core.Box, core.Text, core.Fill}[r.IntN(3)], Text: fmt.Sprint(r.IntN(3)), R: core.Rect{X: float64(r.IntN(3)), W: 50, H: 12}}
			to.Kids = append(to.Kids, n)
			if r.IntN(3) == 0 && len(at) < 9 {
				at = append(at, n)
			}
		}
		return root
	}
	whole := false
	s.wait(func() {
		s.k.jump = true
		defer func() { s.k.jump = false }()
		st := newStage(s.k, s.i, &s.pace.Work, 1, look{})
		defer st.free()
		s.i.until = 0
		for round := range 1500 {
			st.apply(tree(), round == 0)
			if round%3 == 0 {
				st.sweep(time.Duration(1<<62 - 1))
				for _, v := range st.views {
					want := len(v.mat) + len(v.cont)
					in := v.base
					if v.clip != nil {
						want, in = 0, v.inner
					}
					for _, it := range st.items {
						if it.Parent == v.key {
							want++
						}
					}
					if n := int(in.count()); n != want {
						t.Errorf("round %d: %s has %d visuals, not %d", round, v.key, n, want)
						return
					}
				}
			}
		}
		whole = true
	})
	if !whole && !t.Failed() {
		t.Fatal("the shell closed")
	}
}
