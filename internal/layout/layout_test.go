package layout

import (
	"reflect"
	"testing"
)

func fill() Size                    { return Size{Kind: Fill} }
func abs(n int) Size                { return Size{Kind: Abs, N: n} }
func pct(p float64) Size            { return Size{Kind: Pct, Pct: p} }
func sp(s Size, mn, mx, c int) spec { return spec{size: s, min: mn, max: mx, collapse: c} }

func TestAllocate(t *testing.T) {
	cases := []struct {
		name  string
		specs []spec
		L     int
		want  []int
	}{
		{"fills share, remainder to last", []spec{sp(fill(), 0, 0, 0), sp(fill(), 0, 0, 0)}, 21, []int{10, 11}},
		{"abs + pct + fill", []spec{sp(abs(7), 0, 0, 0), sp(pct(0.2), 0, 0, 0), sp(fill(), 0, 0, 0)}, 50, []int{7, 10, 33}},
		{"pct clamped by min and max", []spec{sp(fill(), 0, 0, 0), sp(pct(0.36), 36, 64, 0)}, 100, []int{64, 36}},
		{"max leaves leftover to the fill", []spec{sp(fill(), 0, 0, 0), sp(pct(0.36), 36, 64, 0)}, 300, []int{236, 64}},
		{"no fill: leftover to the last child", []spec{sp(abs(5), 0, 0, 0), sp(abs(5), 0, 0, 0)}, 20, []int{5, 15}},
		{"lone child takes everything", []spec{sp(abs(5), 0, 0, 0)}, 40, []int{40}},
		{"collapse 1 goes before 2", []spec{sp(fill(), 8, 0, 0), sp(pct(0.2), 5, 0, 2), sp(pct(0.2), 5, 0, 1)}, 16, []int{11, 5, 0}},
		{"then collapse 2", []spec{sp(fill(), 8, 0, 0), sp(pct(0.2), 5, 0, 2), sp(pct(0.2), 5, 0, 1)}, 10, []int{10, 0, 0}},
		{"nothing collapsible: squeezed, last first", []spec{sp(abs(8), 0, 0, 0), sp(abs(8), 0, 0, 0)}, 10, []int{7, 3}},
		{"squeezed to the bone, then dropped", []spec{sp(abs(8), 0, 0, 0), sp(abs(8), 0, 0, 0)}, 5, []int{5, 0}},
		{"fills shrink to their floor before dropping", []spec{sp(fill(), 4, 0, 0), sp(fill(), 4, 0, 0), sp(abs(6), 0, 0, 0)}, 14, []int{4, 4, 6}},
	}
	for _, c := range cases {
		got := allocate(c.specs, c.L)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
		sum := 0
		for _, v := range got {
			sum += v
		}
		if sum != c.L {
			t.Errorf("%s: sums to %d, not %d", c.name, sum, c.L)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[any]string{"fill": "fill", "": "fill", nil: "fill", "36%": "36%", " 20 % ": "20%", int64(7): "7", "12": "12", 3.0: "3"} {
		s, err := ParseSize(in)
		if err != nil || s.String() != want {
			t.Errorf("ParseSize(%v) = %v, %v; want %s", in, s, err, want)
		}
	}
	for _, bad := range []any{"x", "0", "150%", int64(0), "-3", true} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%v): expected error", bad)
		}
	}
}

func sample() *Tree {
	return &Tree{
		Root: "root",
		Nodes: map[string]*Node{
			"root":      {Direction: "column", Children: []string{"main", "activity"}},
			"main":      {Direction: "row", Children: []string{"left", "right"}},
			"left":      {Direction: "column", Children: []string{"shell", "git"}},
			"right":     {Direction: "column", Size: pct(0.36), Min: 36, Max: 64, Children: []string{"herd", "inbox", "artifacts"}},
			"narrow":    {Direction: "column", Children: []string{"herd", "inbox", "artifacts", "activity"}},
			"shell":     {Size: fill(), Min: 5, Enabled: true},
			"git":       {Size: abs(6), Enabled: true},
			"herd":      {Size: fill(), Min: 8, Enabled: true},
			"inbox":     {Size: pct(0.2), Min: 5, Collapse: 2, Enabled: true},
			"artifacts": {Size: pct(0.2), Min: 5, Collapse: 1, Enabled: true},
			"activity":  {Size: abs(7), Enabled: true},
		},
		When: []Variant{{MaxWidth: 99, Root: "narrow"}},
	}
}

func TestResolveDefaultShape(t *testing.T) {
	tr := sample()
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	res := tr.Resolve(Rect{0, 2, 120, 40})
	want := map[string]Rect{
		"shell":     {0, 2, 77, 27},
		"git":       {0, 29, 77, 6},
		"herd":      {77, 2, 43, 21},
		"inbox":     {77, 23, 43, 6},
		"artifacts": {77, 29, 43, 6},
		"activity":  {0, 35, 120, 7},
	}
	for id, r := range want {
		if res.Rects[id] != r {
			t.Errorf("%s: got %+v want %+v", id, res.Rects[id], r)
		}
	}
	if got := res.Order; !reflect.DeepEqual(got, []string{"shell", "git", "herd", "inbox", "artifacts", "activity"}) {
		t.Errorf("order %v", got)
	}
	// Every row of the body is covered exactly once by leaves.
	cover := map[[2]int]int{}
	for _, id := range res.Order {
		r := res.Rects[id]
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				cover[[2]int{x, y}]++
			}
		}
	}
	if len(cover) != 120*40 {
		t.Errorf("leaves cover %d cells, want %d", len(cover), 120*40)
	}
	for c, n := range cover {
		if n != 1 {
			t.Fatalf("cell %v covered %d times", c, n)
		}
	}
}

func TestResolveVariantAndCollapse(t *testing.T) {
	tr := sample()
	res := tr.Resolve(Rect{0, 0, 80, 30})
	if res.Root != "narrow" {
		t.Fatalf("root %q, want narrow", res.Root)
	}
	if _, ok := res.Rects["shell"]; ok {
		t.Error("shell should not be placed in the narrow variant")
	}
	// Short and narrow: artifacts go first, then inbox.
	res = tr.Resolve(Rect{0, 0, 80, 21})
	if _, ok := res.Rects["artifacts"]; ok {
		t.Error("artifacts should be dropped at 21 rows")
	}
	if _, ok := res.Rects["inbox"]; !ok {
		t.Error("inbox should survive at 21 rows")
	}
	res = tr.Resolve(Rect{0, 0, 80, 16})
	if _, ok := res.Rects["inbox"]; ok {
		t.Error("inbox should be dropped at 16 rows")
	}
	if res.Rects["herd"].H < 8 {
		t.Errorf("herd squeezed to %d rows", res.Rects["herd"].H)
	}
}

func TestDisabledLeafReflows(t *testing.T) {
	tr := sample()
	tr.SetEnabled("shell", false)
	tr.SetEnabled("git", false)
	res := tr.Resolve(Rect{0, 0, 120, 40})
	if r := res.Rects["herd"]; r.X != 0 || r.W != 120 {
		t.Errorf("with the left column gone the herd column should span the width: %+v", r)
	}
}

func TestValidate(t *testing.T) {
	bad := func(mut func(*Tree), want string) {
		tr := sample()
		mut(tr)
		err := tr.Validate()
		if err == nil || !contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
	bad(func(tr *Tree) { tr.Nodes["main"].Children = []string{"left", "nope"} }, "unknown child")
	bad(func(tr *Tree) { tr.Nodes["left"].Children = []string{"shell", "root"} }, "contains itself")
	bad(func(tr *Tree) { tr.Nodes["left"].Children = []string{"shell", "herd"} }, "appears 2 times")
	bad(func(tr *Tree) { tr.Nodes["main"].Direction = "grid" }, "direction")
	bad(func(tr *Tree) { tr.When[0].Root = "missing" }, "not defined")
	bad(func(tr *Tree) { tr.Root = "herd" }, "must be a split")
	bad(func(tr *Tree) { tr.Nodes["left"].Children = nil }, "no children")
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
