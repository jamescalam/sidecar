package term

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
)

// Point addresses a cell by column and ABSOLUTE line: scrollback lines come
// first (0 … history-1), then the live screen rows. Absolute indices stay
// valid while output scrolls, because a screen row that moves into history
// keeps the same index.
type Point struct{ X, Line int }

// Selection is a drag from A to B (either order).
type Selection struct{ A, B Point }

func (p Point) before(q Point) bool { return p.Line < q.Line || (p.Line == q.Line && p.X < q.X) }

// ordered returns the selection's ends in reading order.
func (s Selection) ordered() (Point, Point) {
	if s.B.before(s.A) {
		return s.B, s.A
	}
	return s.A, s.B
}

// Contains reports whether the cell at (x, line) is inside the selection.
func (s Selection) Contains(x, line int) bool {
	a, b := s.ordered()
	p := Point{X: x, Line: line}
	return !p.before(a) && !b.before(p)
}

// Empty reports a click with no drag.
func (s Selection) Empty() bool { return s.A == s.B }

// Scroll moves the view into history (delta > 0) or back toward the live
// screen (delta < 0), clamped to what exists.
func (s *Session) Scroll(delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setOffset(s.offset + delta)
}

// ScrollTo sets the history offset (0 = live screen).
func (s *Session) ScrollTo(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setOffset(n)
}

func (s *Session) setOffset(n int) {
	max := s.em.ScrollbackLen()
	if n > max {
		n = max
	}
	if n < 0 {
		n = 0
	}
	s.offset = n
}

// Offset is how many lines the view is scrolled into history.
func (s *Session) Offset() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offset
}

// HistoryLen is the number of scrollback lines available.
func (s *Session) HistoryLen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.ScrollbackLen()
}

// AbsLine converts a visible row (0 = top of the panel) to an absolute line.
func (s *Session) AbsLine(y int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.ScrollbackLen() - s.offset + y
}

// cellAbs fetches a cell by absolute line; caller holds mu.
func (s *Session) cellAbs(x, line int) *uv.Cell {
	sb := s.em.ScrollbackLen()
	if line < 0 || x < 0 || x >= s.w {
		return nil
	}
	if line < sb {
		return s.em.ScrollbackCellAt(x, line)
	}
	y := line - sb
	if y >= s.h {
		return nil
	}
	return s.em.CellAt(x, y)
}

// renderCells draws every visible row from cells, honouring the history
// offset, an optional selection (reverse video) and the cursor.
func (s *Session) renderCells(cursor bool, sel *Selection) []string {
	sb := s.em.ScrollbackLen()
	cur := s.em.CursorPosition()
	lines := make([]string, s.h)
	for y := 0; y < s.h; y++ {
		line := sb - s.offset + y
		var b strings.Builder
		var runStyle uv.Style
		var run strings.Builder
		flush := func() {
			if run.Len() == 0 {
				return
			}
			if runStyle.IsZero() {
				b.WriteString(run.String())
			} else {
				b.WriteString(runStyle.String())
				b.WriteString(run.String())
				b.WriteString("\x1b[0m")
			}
			run.Reset()
		}
		for x := 0; x < s.w; x++ {
			c := s.cellAbs(x, line)
			if c == nil {
				break
			}
			if c.Width == 0 {
				continue // continuation of a wide glyph
			}
			content := c.Content
			if content == "" {
				content = " "
			}
			st := c.Style
			invert := sel != nil && sel.Contains(x, line)
			if cursor && !s.exited && s.offset == 0 && line-sb == cur.Y && x == cur.X {
				invert = !invert
			}
			if invert {
				st.Attrs ^= uv.AttrReverse
			}
			if !st.Equal(&runStyle) {
				flush()
				runStyle = st
			}
			run.WriteString(content)
		}
		flush()
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// SelLine is one selected row: its text and whether the row is full to the
// last column (so the next row is a soft-wrap continuation).
type SelLine struct {
	Text string
	Full bool
}

// Extract returns the selected rows' text.
func (s *Session) Extract(sel Selection) []SelLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, b := sel.ordered()
	var out []SelLine
	for line := a.Line; line <= b.Line; line++ {
		x0, x1 := 0, s.w-1
		if line == a.Line {
			x0 = a.X
		}
		if line == b.Line {
			x1 = b.X
		}
		var t strings.Builder
		for x := x0; x <= x1; x++ {
			c := s.cellAbs(x, line)
			if c == nil {
				break
			}
			if c.Width == 0 {
				continue
			}
			if c.Content == "" {
				t.WriteString(" ")
			} else {
				t.WriteString(c.Content)
			}
		}
		full := false
		if last := s.cellAbs(s.w-1, line); last != nil && strings.TrimSpace(last.Content) != "" {
			full = true
		}
		out = append(out, SelLine{Text: t.String(), Full: full})
	}
	return out
}

// CleanSelection turns selected rows into clipboard text: trailing spaces go,
// rows that were soft-wrapped by the terminal are joined back into one line,
// and surrounding whitespace is trimmed.
func CleanSelection(rows []SelLine) string {
	var b strings.Builder
	for i, r := range rows {
		text := strings.TrimRight(r.Text, " ")
		b.WriteString(text)
		if i == len(rows)-1 {
			break
		}
		if r.Full {
			continue // wrapped: the next row continues this line
		}
		b.WriteString("\n")
	}
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
