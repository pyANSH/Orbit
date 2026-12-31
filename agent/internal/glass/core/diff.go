// SPDX-License-Identifier: GPL-3.0-or-later

package core

import "strconv"

// Item is one node of a tree laid out flat, parents before kids and kids in drawing order.
type Item struct {
	Key    string // Node.ID, made unique when a scene forgot to
	Parent string // Key of the parent ("" for the root)
	Node   *Node
}

// Flatten lists a tree. A node without an ID is known by its place, a second node with a taken ID by its number.
func Flatten(root *Node) []Item {
	var out []Item
	seen := map[string]int{}
	var walk func(n *Node, parent string, i int)
	walk = func(n *Node, parent string, i int) {
		if n == nil {
			return
		}
		key := n.ID
		if key == "" {
			key = parent + "/" + strconv.Itoa(i)
		}
		if k := seen[key]; k > 0 {
			seen[key] = k + 1
			key += "#" + strconv.Itoa(k+1)
		}
		seen[key]++
		out = append(out, Item{key, parent, n})
		for i, k := range n.Kids {
			walk(k, key, i)
		}
	}
	walk(root, "", 0)
	return out
}

// Change says what differs about one node between two trees.
type Change uint8

const (
	Added   Change = 1 << iota // new; also set for all below it
	Moved                      // R.X, R.Y
	Sized                      // R.W, R.H or Radius
	Painted                    // what it looks like
	Faded                      // Opacity
	Order                      // its kids come in another order, or others came or went
)

// Edit is one node to touch. Top marks the topmost node of a new part: only that one plays the entrance.
type Edit struct {
	Item
	Change
	Top bool
}

// Diff compares two flat trees: the nodes to touch, parents first, and the keys that are gone (only the topmost of
// a removed part). A node whose parent or kind changed is gone and new again. Equal nodes aren't mentioned.
func Diff(old, next []Item) (edits []Edit, gone []string) {
	was := make(map[string]Item, len(old))
	for _, it := range old {
		was[it.Key] = it
	}
	kept := make(map[string]bool, len(next))
	fresh := map[string]bool{}
	for _, it := range next {
		o, had := was[it.Key]
		if !had || o.Parent != it.Parent || o.Node.Kind != it.Node.Kind || fresh[it.Parent] {
			fresh[it.Key] = true
			edits = append(edits, Edit{it, Added, !fresh[it.Parent]})
			continue
		}
		kept[it.Key] = true
		if c := compare(o.Node, it.Node); c != 0 {
			edits = append(edits, Edit{it, c, false})
		}
	}
	for _, it := range old {
		if !kept[it.Key] && (it.Parent == "" || kept[it.Parent]) {
			gone = append(gone, it.Key)
		}
	}
	return edits, gone
}

func compare(a, b *Node) Change {
	if a == b {
		return 0
	}
	var c Change
	if a.R.X != b.R.X || a.R.Y != b.R.Y {
		c |= Moved
	}
	if a.R.W != b.R.W || a.R.H != b.R.H || a.Radius != b.Radius {
		c |= Sized
	}
	if alpha(a) != alpha(b) {
		c |= Faded
	}
	if a.Mat != b.Mat || a.Color != b.Color || a.Color2 != b.Color2 || a.Text != b.Text || a.Size != b.Size ||
		a.Weight != b.Weight || a.Align != b.Align || a.Lines != b.Lines || a.Spacing != b.Spacing ||
		a.Caret != b.Caret || a.Icon != b.Icon || a.HWND != b.HWND || a.Clip != b.Clip || a.Scroll != b.Scroll ||
		!SameImage(a.Img, b.Img) {
		c |= Painted
	}
	if len(a.Kids) != len(b.Kids) {
		c |= Order
	} else {
		for i, k := range a.Kids {
			if k != b.Kids[i] && (k == nil || b.Kids[i] == nil || k.ID != b.Kids[i].ID || k.Kind != b.Kids[i].Kind) {
				c |= Order
				break
			}
		}
	}
	return c
}

func alpha(n *Node) float64 {
	if n.Opacity == 0 {
		return 1
	}
	return n.Opacity
}

// SameImage says whether two images are the same picture.
func SameImage(a, b *Image) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a == b || a.Key != "" && a.Key == b.Key && a.W == b.W && a.H == b.H
}
