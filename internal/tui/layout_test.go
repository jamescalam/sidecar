package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/jamescalam/neo-herd-sidecar/internal/config"
	"github.com/jamescalam/neo-herd-sidecar/internal/term"
)

// rowOf is the screen row holding a panel's title in its top border (-1 if none).
func rowOf(frame, title string) int {
	for i, l := range strings.Split(ansi.Strip(frame), "\n") {
		if strings.Contains(l, "╭─ "+title+" ") || strings.Contains(l, "╭─ "+title+" ·") {
			return i
		}
	}
	return -1
}

func TestCustomLayoutOrderAndBars(t *testing.T) {
	ui, err := config.Parse(`
[bars]
header = false

[layout.root]
direction = "column"
children = ["herdr.activity", "body"]

[layout.body]
direction = "row"
children = ["herdr.agents", "right"]

[layout.right]
direction = "column"
size = "50%"
children = ["shell", "herdr.review"]

[panels."herdr.activity"]
size = 5
`)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(120, 40)
	m.terms = term.NewManager(m.termNotify)
	defer m.terms.Close()
	m.useConfig(ui)
	frame := m.View()
	checkFrame(t, "custom", frame, 120, 40)
	if rowOf(frame, "activity") != 0 {
		t.Errorf("activity should be the first row with the header off, got row %d", rowOf(frame, "activity"))
	}
	if rowOf(frame, "herd") != 5 || rowOf(frame, "shell") != 5 {
		t.Errorf("herd and shell should share the row under activity: %d %d", rowOf(frame, "herd"), rowOf(frame, "shell"))
	}
	if m.geom.has("git") || m.geom.has("herdr.artifacts") {
		t.Error("panels left out of the tree must not be drawn")
	}
	// tab cycles in reading order over the visible, focusable panels
	m.panel = panelList
	m.cyclePanel(1)
	if m.panel != panelTerm {
		t.Errorf("after herd comes shell, got %v", m.panel)
	}
	m.cyclePanel(1)
	if m.panel != panelInbox {
		t.Errorf("then inbox, got %v", m.panel)
	}
	m.cyclePanel(1)
	if m.panel != panelActivity {
		t.Errorf("then activity, got %v", m.panel)
	}
	m.cyclePanel(1)
	if m.panel != panelList {
		t.Errorf("then back to herd, got %v", m.panel)
	}
	// focus on a hidden panel falls back to the herd
	m.panel = panelArtifacts
	m.View()
	if m.panel != panelList {
		t.Errorf("focus on a hidden panel should fall back, got %v", m.panel)
	}
	// mouse hit-testing follows the rects
	r, _ := m.geom.rect("herdr.review")
	if got := m.geom.at(r.X, r.Y); got != "herdr.review" {
		t.Errorf("hit-test at inbox origin: %q", got)
	}
	if got := m.geom.at(2, 1); got != "herdr.activity" {
		t.Errorf("hit-test inside the top-left panel: %q", got)
	}
}

func TestNoShellHidesLeftColumn(t *testing.T) {
	m := newTestModel(120, 40)
	m.terms = nil
	m.useConfig(config.Default())
	frame := m.View()
	checkFrame(t, "no-shell", frame, 120, 40)
	if m.geom.has("shell") || m.geom.has("git") {
		t.Error("--no-shell should hide shell and git")
	}
	if r, _ := m.geom.rect("herdr.agents"); r.X != 2 || r.W != 120-4 {
		t.Errorf("herd should span the width: %+v", r)
	}
}

func TestReloadConfig(t *testing.T) {
	m := newTestModel(120, 40)
	p := t.TempDir() + "/config.toml"
	m.ui.Path = p
	m.View()
	if m.geom.has("herdr.review") == false {
		t.Fatal("default layout should show the inbox")
	}
	os.WriteFile(p, []byte("[layout.root]\ndirection = \"column\"\nchildren = [\"herdr.agents\", \"herdr.activity\"]\n"), 0o644)
	m.reloadConfig()
	m.View()
	if m.geom.has("herdr.review") {
		t.Error("reloaded layout has no inbox")
	}
	os.WriteFile(p, []byte("[layout.root]\nchildren = [\"nope\"]\n"), 0o644)
	m.reloadConfig()
	m.View()
	if m.geom.has("herdr.review") || !m.geom.has("herdr.agents") {
		t.Error("a broken file must keep the previous layout")
	}
	if !strings.Contains(m.flash, "config:") {
		t.Errorf("error should be flashed, got %q", m.flash)
	}
}
