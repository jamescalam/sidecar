package term

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestShellRoundTrip(t *testing.T) {
	changed := make(chan struct{}, 64)
	s, err := Start(t.TempDir(), 40, 6, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Skipf("cannot start a shell here: %v", err)
	}
	defer s.Close()
	// Give the shell a moment to print its prompt, then run a command.
	time.Sleep(400 * time.Millisecond)
	if err := s.Write([]byte("printf 'marker-%s\\n' ok\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		screen := ansi.Strip(strings.Join(s.Lines(false, nil), "\n"))
		if strings.Contains(screen, "marker-ok") {
			if lines := s.Lines(true, nil); len(lines) != 6 {
				t.Fatalf("Lines must return exactly h rows, got %d", len(lines))
			}
			return
		}
		select {
		case <-changed:
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("command output never appeared; screen:\n%s", ansi.Strip(strings.Join(s.Lines(false, nil), "\n")))
}

func TestCleanSelection(t *testing.T) {
	rows := []SelLine{
		{Text: "  echo this is a long line that the terminal wr", Full: true},
		{Text: "apped onto two rows   ", Full: false},
		{Text: "next line", Full: false},
		{Text: "   ", Full: false},
	}
	got := CleanSelection(rows)
	want := "echo this is a long line that the terminal wrapped onto two rows\nnext line"
	if got != want {
		t.Fatalf("CleanSelection =\n%q\nwant\n%q", got, want)
	}
}

func TestSelectionContains(t *testing.T) {
	sel := Selection{A: Point{X: 5, Line: 3}, B: Point{X: 2, Line: 1}} // dragged upward
	cases := map[Point]bool{{X: 2, Line: 1}: true, {X: 1, Line: 1}: false, {X: 0, Line: 2}: true, {X: 5, Line: 3}: true, {X: 6, Line: 3}: false}
	for p, want := range cases {
		if got := sel.Contains(p.X, p.Line); got != want {
			t.Errorf("Contains(%v) = %v want %v", p, got, want)
		}
	}
}

func TestScrollbackAndExtract(t *testing.T) {
	s, err := Start(t.TempDir(), 30, 5, nil)
	if err != nil {
		t.Skipf("cannot start a shell here: %v", err)
	}
	defer s.Close()
	time.Sleep(400 * time.Millisecond)
	// 12 numbered lines, then one line longer than the width so it wraps.
	if err := s.Write([]byte("for i in $(seq 1 12); do echo line-$i; done; printf '%s\\n' aaaaaaaaaabbbbbbbbbbccccccccccddddddddddeeeee\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && s.HistoryLen() < 8 {
		time.Sleep(100 * time.Millisecond)
	}
	if s.HistoryLen() < 8 {
		t.Fatalf("expected history after 13+ lines of output, got %d", s.HistoryLen())
	}
	s.Scroll(3)
	if s.Offset() != 3 {
		t.Fatalf("offset = %d", s.Offset())
	}
	scrolled := s.Lines(true, nil)
	if len(scrolled) != 5 {
		t.Fatalf("Lines must stay %d rows, got %d", 5, len(scrolled))
	}
	s.ScrollTo(0)
	// Find the wrapped line in absolute coordinates and extract it whole.
	total := s.HistoryLen() + 5
	start := -1
	for line := 0; line < total; line++ {
		rows := s.Extract(Selection{A: Point{0, line}, B: Point{29, line}})
		if len(rows) == 1 && strings.HasPrefix(rows[0].Text, "aaaaaaaaaa") {
			start = line
			break
		}
	}
	if start < 0 {
		t.Fatalf("wrapped line not found")
	}
	got := CleanSelection(s.Extract(Selection{A: Point{0, start}, B: Point{29, start + 1}}))
	if got != "aaaaaaaaaabbbbbbbbbbccccccccccddddddddddeeeee" {
		t.Fatalf("wrapped extract = %q", got)
	}
}

func TestEncode(t *testing.T) {
	cases := map[string][]byte{
		"a":      []byte("a"),
		"enter":  []byte("\r"),
		"ctrl+c": {3},
		"up":     []byte("\x1b[A"),
		"tab":    []byte("\t"),
	}
	keys := map[string]tea.KeyMsg{
		"a":      {Type: tea.KeyRunes, Runes: []rune("a")},
		"enter":  {Type: tea.KeyEnter},
		"ctrl+c": {Type: tea.KeyCtrlC},
		"up":     {Type: tea.KeyUp},
		"tab":    {Type: tea.KeyTab},
	}
	for name, want := range cases {
		got, ok := Encode(keys[name])
		if !ok || string(got) != string(want) {
			t.Errorf("%s: got %q ok=%v want %q", name, got, ok, want)
		}
	}
}
