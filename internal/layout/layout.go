// Package layout sizes a tree of splits into rectangles. A tree has named
// nodes: leaves are panels, the rest are splits with a direction and children.
// Each node carries a size ("fill", a percentage of the parent, or absolute
// rows/columns), a min/max clamp, and a collapse priority that says which
// children give way first when the space runs out. Resolve walks the tree for
// a window and hands back an outer rectangle per visible node, plus the
// visible leaves in reading order — which the UI uses for focus cycling and
// mouse hit-testing. Nothing here knows what a panel draws.
package layout

import (
	"fmt"
	"strconv"
	"strings"
)

// Rect is an outer rectangle in screen cells.
type Rect struct{ X, Y, W, H int }

// Inner is the drawable area inside a panel's border and one-cell padding.
func (r Rect) Inner() Rect {
	return Rect{X: r.X + 2, Y: r.Y + 1, W: max(0, r.W-4), H: max(0, r.H-2)}
}

func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// SizeKind says how a Size is measured.
type SizeKind int

const (
	Fill SizeKind = iota // share what the fixed siblings leave
	Abs                  // rows or columns
	Pct                  // fraction of the parent
)

// Size is a node's requested extent along its parent's axis.
type Size struct {
	Kind SizeKind
	N    int     // Abs
	Pct  float64 // Pct, 0..1
}

func (s Size) String() string {
	switch s.Kind {
	case Abs:
		return strconv.Itoa(s.N)
	case Pct:
		return fmt.Sprintf("%g%%", s.Pct*100)
	}
	return "fill"
}

// ParseSize reads a size as it appears in TOML: "fill", "36%", 7 or "7".
func ParseSize(v any) (Size, error) {
	switch t := v.(type) {
	case nil:
		return Size{Kind: Fill}, nil
	case int:
		return absSize(t)
	case int64:
		return absSize(int(t))
	case float64:
		return absSize(int(t))
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		if s == "" || s == "fill" {
			return Size{Kind: Fill}, nil
		}
		if strings.HasSuffix(s, "%") {
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 64)
			if err != nil || f <= 0 || f > 100 {
				return Size{}, fmt.Errorf("bad percentage %q (want e.g. \"36%%\")", t)
			}
			return Size{Kind: Pct, Pct: f / 100}, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return Size{}, fmt.Errorf("bad size %q (want \"fill\", \"36%%\" or a number)", t)
		}
		return absSize(n)
	}
	return Size{}, fmt.Errorf("bad size %v (want \"fill\", \"36%%\" or a number)", v)
}

func absSize(n int) (Size, error) {
	if n <= 0 {
		return Size{}, fmt.Errorf("bad size %d (must be positive)", n)
	}
	return Size{Kind: Abs, N: n}, nil
}

// Node is a split (Direction set, Children named) or a leaf panel.
type Node struct {
	Direction string // "row" | "column"; "" for a leaf
	Size      Size
	Min, Max  int
	Collapse  int // >0: hidden when space runs out, lowest number first
	Children  []string
	Enabled   bool // leaves only; a disabled leaf takes no space
}

func (n *Node) Leaf() bool { return n.Direction == "" }

// Variant swaps the root for windows matching its bounds (0 = unbounded).
type Variant struct {
	MinWidth, MaxWidth, MinHeight, MaxHeight int
	Root                                     string
}

func (v Variant) matches(w, h int) bool {
	return (v.MinWidth == 0 || w >= v.MinWidth) && (v.MaxWidth == 0 || w <= v.MaxWidth) &&
		(v.MinHeight == 0 || h >= v.MinHeight) && (v.MaxHeight == 0 || h <= v.MaxHeight)
}

// Tree is the whole layout: every node by name, the default root, and the
// variants tried (in order) before it.
type Tree struct {
	Nodes map[string]*Node
	Root  string
	When  []Variant
}

func (t *Tree) Clone() *Tree {
	c := &Tree{Nodes: make(map[string]*Node, len(t.Nodes)), Root: t.Root, When: append([]Variant(nil), t.When...)}
	for k, n := range t.Nodes {
		cp := *n
		cp.Children = append([]string(nil), n.Children...)
		c.Nodes[k] = &cp
	}
	return c
}

// SetEnabled shows or hides a leaf (no-op for unknown names and splits).
func (t *Tree) SetEnabled(id string, on bool) {
	if n := t.Nodes[id]; n != nil && n.Leaf() {
		n.Enabled = on
	}
}

// RootFor picks the root for a window: the first matching variant, else Root.
func (t *Tree) RootFor(w, h int) string {
	for _, v := range t.When {
		if v.matches(w, h) {
			return v.Root
		}
	}
	return t.Root
}

// Result of a Resolve.
type Result struct {
	Root   string
	Rects  map[string]Rect // outer rect of every placed node (splits and leaves)
	Order  []string        // visible leaves in reading order
	Hidden []string        // nodes dropped for lack of space
}

// Resolve lays the tree out over area.
func (t *Tree) Resolve(area Rect) Result {
	res := Result{Root: t.RootFor(area.W, area.H), Rects: map[string]Rect{}}
	t.place(res.Root, area, &res)
	return res
}

// visible: a leaf that is enabled, or a split with a visible child.
func (t *Tree) visible(name string) bool {
	n := t.Nodes[name]
	if n == nil {
		return false
	}
	if n.Leaf() {
		return n.Enabled
	}
	for _, c := range n.Children {
		if t.visible(c) {
			return true
		}
	}
	return false
}

func (t *Tree) place(name string, r Rect, res *Result) {
	n := t.Nodes[name]
	if n == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	res.Rects[name] = r
	if n.Leaf() {
		res.Order = append(res.Order, name)
		return
	}
	var kids []string
	for _, c := range n.Children {
		if t.visible(c) {
			kids = append(kids, c)
		}
	}
	if len(kids) == 0 {
		return
	}
	specs := make([]spec, len(kids))
	for i, c := range kids {
		k := t.Nodes[c]
		specs[i] = spec{size: k.Size, min: k.Min, max: k.Max, collapse: k.Collapse}
	}
	L := r.H
	if n.Direction == "row" {
		L = r.W
	}
	lens := allocate(specs, L)
	off := 0
	for i, c := range kids {
		if lens[i] <= 0 {
			res.Hidden = append(res.Hidden, c)
			continue
		}
		sub := Rect{X: r.X, Y: r.Y + off, W: r.W, H: lens[i]}
		if n.Direction == "row" {
			sub = Rect{X: r.X + off, Y: r.Y, W: lens[i], H: r.H}
		}
		off += lens[i]
		t.place(c, sub, res)
	}
}

// ── Allocation ───────────────────────────────────────────────────────────────

const defaultMin = 3 // a border plus one line

type spec struct {
	size     Size
	min, max int
	collapse int
}

func (s spec) floor() int {
	if s.min > 0 {
		return s.min
	}
	return defaultMin
}

func (s spec) cap(v int) int {
	if s.max > 0 && v > s.max {
		return s.max
	}
	return v
}

// allocate splits L cells among specs, in order. Absolute and percentage
// children take their size (clamped), fills share the rest; leftover goes to
// the last unbounded fill (else the last child) so the sum is exactly L. When
// that does not fit, fills shrink to their floor, then percentages, then a
// collapsible child is hidden (lowest collapse number first) and the pass
// runs again. With nothing left to collapse, children are squeezed below
// their floor to a single line, last first, and only then does the last
// child go. A lone child always gets L.
func allocate(specs []spec, L int) []int {
	n := len(specs)
	lens := make([]int, n)
	if n == 0 || L <= 0 {
		return lens
	}
	active := make([]bool, n)
	for i := range active {
		active[i] = true
	}
	for {
		count, last := 0, -1
		for i := range active {
			if active[i] {
				count++
				last = i
			}
		}
		for i := range lens {
			lens[i] = 0
		}
		if count == 0 {
			return lens
		}
		if count == 1 {
			lens[last] = L
			return lens
		}
		fixed := 0
		var fills []int
		for i, s := range specs {
			if !active[i] {
				continue
			}
			switch s.size.Kind {
			case Fill:
				fills = append(fills, i)
			case Abs:
				lens[i] = s.cap(max(s.size.N, s.floor()))
				fixed += lens[i]
			case Pct:
				lens[i] = s.cap(max(int(float64(L)*s.size.Pct), s.floor()))
				fixed += lens[i]
			}
		}
		rem := L - fixed
		if len(fills) > 0 {
			each := rem / len(fills)
			extra := rem - each*len(fills)
			for j, i := range fills {
				v := each
				if j == len(fills)-1 {
					v += extra
				}
				lens[i] = specs[i].cap(max(v, specs[i].floor()))
			}
		}
		total := 0
		for _, v := range lens {
			total += v
		}
		if total <= L {
			if total < L {
				tgt := last
				for j := len(fills) - 1; j >= 0; j-- {
					if specs[fills[j]].max == 0 {
						tgt = fills[j]
						break
					}
				}
				lens[tgt] += L - total
			}
			return lens
		}
		over := total - L
		shrink := func(i int) {
			if over <= 0 {
				return
			}
			if can := lens[i] - specs[i].floor(); can > 0 {
				d := min(can, over)
				lens[i] -= d
				over -= d
			}
		}
		for j := len(fills) - 1; j >= 0; j-- {
			shrink(fills[j])
		}
		for i := n - 1; i >= 0 && over > 0; i-- {
			if active[i] && specs[i].size.Kind == Pct {
				shrink(i)
			}
		}
		if over <= 0 {
			return lens
		}
		drop := -1
		for i, s := range specs {
			if active[i] && s.collapse > 0 && (drop < 0 || s.collapse < specs[drop].collapse) {
				drop = i
			}
		}
		if drop < 0 {
			// Nothing to collapse: squeeze to the hard minimum, last child first.
			for i := n - 1; i >= 0 && over > 0; i-- {
				if !active[i] {
					continue
				}
				if can := lens[i] - defaultMin; can > 0 {
					d := min(can, over)
					lens[i] -= d
					over -= d
				}
			}
			if over <= 0 {
				return lens
			}
			drop = last
		}
		active[drop] = false
	}
}

// ── Validation ───────────────────────────────────────────────────────────────

// Validate checks that every root and child exists, directions are sane,
// there are no cycles, and no panel appears twice under one root.
func (t *Tree) Validate() error {
	if t.Root == "" {
		return fmt.Errorf("no root split (define [layout.root])")
	}
	for name, n := range t.Nodes {
		if n.Leaf() {
			if len(n.Children) > 0 {
				return fmt.Errorf("%s: a panel cannot have children", name)
			}
			continue
		}
		if n.Direction != "row" && n.Direction != "column" {
			return fmt.Errorf("layout.%s: direction must be \"row\" or \"column\", not %q", name, n.Direction)
		}
		if len(n.Children) == 0 {
			return fmt.Errorf("layout.%s: no children", name)
		}
		for _, c := range n.Children {
			if _, ok := t.Nodes[c]; !ok {
				return fmt.Errorf("layout.%s: unknown child %q (not a split or a panel)", name, c)
			}
		}
	}
	roots := []string{t.Root}
	for _, v := range t.When {
		roots = append(roots, v.Root)
	}
	for _, root := range roots {
		n, ok := t.Nodes[root]
		if !ok {
			return fmt.Errorf("root %q is not defined (add [layout.%s])", root, root)
		}
		if n.Leaf() {
			return fmt.Errorf("root %q must be a split, not a panel", root)
		}
		seen := map[string]int{}
		if err := t.walk(root, map[string]bool{}, seen); err != nil {
			return err
		}
		for id, c := range seen {
			if c > 1 && t.Nodes[id].Leaf() {
				return fmt.Errorf("panel %q appears %d times under %s", id, c, root)
			}
		}
	}
	return nil
}

func (t *Tree) walk(name string, stack map[string]bool, seen map[string]int) error {
	if stack[name] {
		return fmt.Errorf("layout.%s contains itself", name)
	}
	seen[name]++
	n := t.Nodes[name]
	if n == nil || n.Leaf() {
		return nil
	}
	stack[name] = true
	defer delete(stack, name)
	for _, c := range n.Children {
		if err := t.walk(c, stack, seen); err != nil {
			return err
		}
	}
	return nil
}

// Leaves lists the panels reachable from root, in reading order, whether or
// not they are enabled.
func (t *Tree) Leaves(root string) []string {
	var out []string
	var rec func(string)
	rec = func(name string) {
		n := t.Nodes[name]
		if n == nil {
			return
		}
		if n.Leaf() {
			out = append(out, name)
			return
		}
		for _, c := range n.Children {
			rec(c)
		}
	}
	rec(root)
	return out
}
