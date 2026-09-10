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
		screen := ansi.Strip(strings.Join(s.Lines(false), "\n"))
		if strings.Contains(screen, "marker-ok") {
			if lines := s.Lines(true); len(lines) != 6 {
				t.Fatalf("Lines must return exactly h rows, got %d", len(lines))
			}
			return
		}
		select {
		case <-changed:
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("command output never appeared; screen:\n%s", ansi.Strip(strings.Join(s.Lines(false), "\n")))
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
