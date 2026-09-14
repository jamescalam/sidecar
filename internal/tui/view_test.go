package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/herdr"
	"github.com/jamescalam/sidecar/internal/state"
)

func fakeSnapshot() *herdr.Snapshot {
	return &herdr.Snapshot{
		Version: "0.8.0", Protocol: 19, FocusedWorkspaceID: "w1", FocusedTabID: "w1:t1", FocusedPaneID: "w1:p1",
		Workspaces: []herdr.Workspace{
			{WorkspaceID: "w1", Number: 1, Label: "spark", Focused: true, TabCount: 2, PaneCount: 3},
			{WorkspaceID: "w2", Number: 2, Label: "acta", Worktree: &herdr.Worktree{CheckoutPath: "/Users/me/code/acta", Branch: "feat/docs"}},
			{WorkspaceID: "w3", Number: 3, Label: "neo-herdr.nvim"},
		},
		Tabs: []herdr.Tab{{TabID: "w1:t1", WorkspaceID: "w1", Number: 1, Label: "1"}, {TabID: "w1:t2", WorkspaceID: "w1", Number: 2, Label: "2"}, {TabID: "w2:t1", WorkspaceID: "w2", Number: 1, Label: "1"}, {TabID: "w3:t1", WorkspaceID: "w3", Number: 1, Label: "1"}},
		Panes: []herdr.Pane{
			{PaneID: "w1:p1", TabID: "w1:t1", WorkspaceID: "w1", Agent: "claude", AgentStatus: "working", Cwd: "/Users/me/code/spark/main", TerminalTitleStripped: "Spark custom login screen without authress", Focused: true},
			{PaneID: "w1:p2", TabID: "w1:t2", WorkspaceID: "w1", Agent: "codex", AgentStatus: "blocked", Cwd: "/Users/me/code/spark/main", TerminalTitleStripped: "Graph node redesign"},
			{PaneID: "w1:p3", TabID: "w1:t2", WorkspaceID: "w1", Cwd: "/Users/me/code/spark/main"},
			{PaneID: "w2:p1", TabID: "w2:t1", WorkspaceID: "w2", Agent: "claude", AgentStatus: "done", Cwd: "/Users/me/code/acta", TerminalTitleStripped: "Docs site migration"},
			{PaneID: "w3:p1", TabID: "w3:t1", WorkspaceID: "w3", Agent: "claude", AgentStatus: "idle", Cwd: "/Users/me/code/neo-herdr.nvim", TerminalTitleStripped: "Auto-copy on highlight"},
		},
		Agents: []herdr.Pane{{PaneID: "w1:p2", Name: "reviewer"}, {PaneID: "w3:p1", Name: "planner"}},
	}
}

// testUI is a config with both extensions installed, as the classic layout.
func testUI() *config.Config {
	c, err := config.Parse("[extensions.neoherdr]\nenabled = true\n")
	if err != nil {
		panic(err)
	}
	return c
}

func newTestModel(w, h int) *Model {
	m := New(Config{Session: "test", Presence: false, Version: "test", UI: testUI()})
	m.cancel()
	m.st.ApplySnapshot(fakeSnapshot())
	m.st.SetNvim(state.NvimView{Connected: true, Clients: 1, Cwd: "/Users/me/code/acta/docs", File: "/Users/me/code/acta/docs/index.md", Line: 12})
	m.st.Pinned = m.st.Nvim.Workspace
	m.st.AddInbox(state.InboxItem{Source: "nvim", Target: "w1:p2", Count: 3, OK: true})
	m.st.AddInbox(state.InboxItem{Source: "nvim", Target: "w2:p1", Count: 1, OK: false, Err: "agent_not_found"})
	m.st.Log(state.LevelGood, "connected to herdr 0.8.0 (4 agents)", "", "")
	m.st.Log(state.LevelBad, "reviewer → blocked", "w1:p2", "w1")
	m.rebuildRows()
	m.w, m.h, m.ready = w, h, true
	m.dense = h < 30
	m.cursor = m.findRow("w1:p1", "")
	return m
}

func checkFrame(t *testing.T, name, frame string, w, h int) {
	t.Helper()
	lines := strings.Split(frame, "\n")
	if len(lines) != h {
		t.Errorf("%s: %d lines, want %d", name, len(lines), h)
	}
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw > w {
			t.Errorf("%s: line %d is %d cells wide (> %d): %q", name, i, lw, w, ansi.Strip(l))
		}
	}
}

func TestViewSizes(t *testing.T) {
	for _, sz := range [][2]int{{120, 40}, {100, 30}, {80, 24}, {60, 20}, {44, 30}, {40, 14}, {160, 50}} {
		m := newTestModel(sz[0], sz[1])
		frame := m.View()
		checkFrame(t, "list", frame, sz[0], sz[1])
		plain := ansi.Strip(frame)
		wants := []string{"herd", "spark", "reviewer", "needs you", "activity"}
		if m.geom.has("neoherdr.inbox") {
			wants = append(wants, "inbox")
		}
		for _, want := range wants {
			if !strings.Contains(plain, want) {
				t.Errorf("%dx%d: frame lacks %q", sz[0], sz[1], want)
			}
		}
		// Every overlay must also fit.
		for _, mode := range []Mode{modeHelp, modePrompt, modeKeys, modeRename, modeConfirmClose, modeNewChatKind, modeNewWorkspace, modeNewChatName, modeOutput, modeInboxItem} {
			m.mode = mode
			m.pendingTarget = "w1:p2"
			m.pendingKind = "claude"
			checkFrame(t, "overlay", m.View(), sz[0], sz[1])
		}
	}
}

func TestPinnedWorkspaceFirstAndNvimTag(t *testing.T) {
	m := newTestModel(120, 40)
	if m.rows[0].kind != rowWorkspace || m.rows[0].ws.WorkspaceID != "w2" {
		t.Fatalf("nvim's workspace should be pinned first, got %+v", m.rows[0].ws)
	}
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "nvim") || !strings.Contains(plain, "feat/docs") {
		t.Fatal("expected the nvim tag and the worktree branch on the pinned workspace row")
	}
}

func TestFilterAndSelect(t *testing.T) {
	m := newTestModel(120, 40)
	m.filter = "plan"
	m.rebuildRows()
	if len(m.rows) != 2 || m.rows[1].pane.Name != "planner" {
		t.Fatalf("filter rows: %d", len(m.rows))
	}
	m.filter = ""
	m.rebuildRows()
	if !m.selectPane("reviewer") || m.selectedPane().PaneID != "w1:p2" {
		t.Fatal("selectPane by name")
	}
	if !m.selectPane("w1:p3") || !m.showShells {
		t.Fatal("selecting a hidden shell should reveal shells")
	}
}

func TestTwoColumnLayout(t *testing.T) {
	m := newTestModel(150, 45)
	m.cfg.Shell = true
	m.terms = nil // keep shells out of tests; the layout still switches
	frame := m.View()
	checkFrame(t, "single-without-terms", frame, 150, 45)
	// With a manager present (no sessions spawned) the two-column layout is used.
	m2 := New(Config{Session: "test", Presence: false, Version: "test", Shell: true, UI: testUI()})
	m2.cancel()
	m2.st.ApplySnapshot(fakeSnapshot())
	m2.rebuildRows()
	m2.w, m2.h, m2.ready = 150, 45, true
	frame = m2.View()
	checkFrame(t, "two-col", frame, 150, 45)
	plain := ansi.Strip(frame)
	for _, want := range []string{"shell", "git", "herd", "inbox", "artifacts", "activity"} {
		if !strings.Contains(plain, want) {
			t.Errorf("two-column frame lacks %q", want)
		}
	}
	if r, ok := m2.geom.rect("shell"); !ok || r.W < 40 {
		t.Errorf("geometry: %+v", m2.geom.res.Rects)
	}
	m2.Close()
}

func TestShownBarFollowsHerdrFocus(t *testing.T) {
	m := newTestModel(60, 30)
	m.st.FocusedPaneID = "w2:p1"
	m.cursor = m.findRow("w1:p1", "")
	lines, starts := m.listLines(50)
	shownRow := m.findRow("w2:p1", "")
	if !strings.Contains(lines[starts[shownRow]], "▎") {
		t.Fatal("the pane herdr shows must carry the bar")
	}
	if !strings.Contains(lines[starts[m.cursor]], "›") {
		t.Fatal("the cursor row must carry the › marker")
	}
}

// TestLiveRender renders the real session (when a server is up) to a file so
// the frame can be inspected by eye.
func TestLiveRender(t *testing.T) {
	c := herdr.New("", "nvim", "herdr")
	if !c.Running() {
		t.Skip("no live server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{Session: "nvim", Presence: false, Version: "test", UI: testUI()})
	m.cancel()
	m.st.ApplySnapshot(snap)
	m.st.SetNvim(state.NvimView{Connected: true, Clients: 1, Cwd: "/Users/jamesbriggs/Documents/aurelio/sidecar", File: "/Users/jamesbriggs/Documents/aurelio/sidecar/PLAN-FOR-THE-PLAN.md", Line: 40})
	m.st.Pinned = m.st.Nvim.Workspace
	m.rebuildRows()
	m.w, m.h, m.ready = 130, 42, true
	m.cursor = m.firstAgentRow(m.st.Pinned)
	m.w, m.h = 60, 42
	frame := m.View()
	checkFrame(t, "live", frame, 60, 42)
	_ = os.WriteFile(os.Getenv("SIDECAR_FRAME_OUT"), []byte(frame), 0o644)
}
