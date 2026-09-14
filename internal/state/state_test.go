package state

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jamescalam/neo-herd-sidecar/internal/herdr"
)

func fixture() *herdr.Snapshot {
	return &herdr.Snapshot{
		Version: "0.8.0", Protocol: 19,
		FocusedWorkspaceID: "w1", FocusedTabID: "w1:t1", FocusedPaneID: "w1:p1",
		Workspaces: []herdr.Workspace{
			{WorkspaceID: "w1", Number: 1, Label: "spark", Focused: true},
			{WorkspaceID: "w2", Number: 2, Label: "acta", Worktree: &herdr.Worktree{CheckoutPath: "/Users/me/code/acta", Branch: "main"}},
		},
		Tabs: []herdr.Tab{{TabID: "w1:t1", WorkspaceID: "w1", Number: 1, Label: "1"}, {TabID: "w2:t1", WorkspaceID: "w2", Number: 1, Label: "1"}},
		Panes: []herdr.Pane{
			{PaneID: "w1:p1", TabID: "w1:t1", WorkspaceID: "w1", Agent: "claude", AgentStatus: "working", Cwd: "/Users/me/code/spark/main", TerminalTitleStripped: "Spark login"},
			{PaneID: "w1:p2", TabID: "w1:t1", WorkspaceID: "w1", Cwd: "/Users/me/code/spark/main"},
			{PaneID: "w2:p1", TabID: "w2:t1", WorkspaceID: "w2", Agent: "codex", AgentStatus: "idle", Cwd: "/Users/me/code/acta"},
		},
		Agents: []herdr.Pane{{PaneID: "w2:p1", Name: "reviewer"}},
	}
}

func ev(kind string, data any) herdr.Event {
	b, _ := json.Marshal(data)
	return herdr.Event{Kind: kind, Data: b}
}

func TestSnapshotAndGrouping(t *testing.T) {
	m := New()
	m.ApplySnapshot(fixture())
	if !m.Connected {
		t.Fatal("expected connected")
	}
	g := m.Grouped()
	if len(g) != 2 || g[0].Workspace.Label != "spark" {
		t.Fatalf("groups: %+v", g)
	}
	if len(g[0].Panes) != 2 || !g[0].Panes[0].IsAgent() || g[0].Panes[1].IsAgent() {
		t.Fatalf("agents should sort before shells: %+v", g[0].Panes)
	}
	if m.Panes["w2:p1"].Name != "reviewer" {
		t.Fatalf("agent names must merge from the agents list, got %q", m.Panes["w2:p1"].Name)
	}
	if m.Panes["w2:p1"].DisplayName() != "reviewer" || m.Panes["w1:p1"].DisplayName() != "Spark login" || m.Panes["w1:p2"].DisplayName() != "shell" {
		t.Fatalf("display names wrong")
	}
	c := m.Counts()
	if c["working"] != 1 || c["idle"] != 1 {
		t.Fatalf("counts: %v", c)
	}
}

func TestStatusEventsAndTiming(t *testing.T) {
	m := New()
	now := time.Date(2026, 9, 9, 22, 0, 0, 0, time.UTC)
	m.SetClock(func() time.Time { return now })
	m.ApplySnapshot(fixture())
	if !m.Panes["w1:p1"].SinceApprox || !m.Panes["w1:p1"].Since.Equal(now) {
		t.Fatal("snapshot panes start with an approximate Since at snapshot time")
	}
	now = now.Add(time.Minute)
	pane := fixture().Panes[0]
	pane.AgentStatus = "blocked"
	pane.Revision = 7
	entries := m.ApplyEvent(ev("pane_updated", map[string]any{"type": "pane_updated", "pane": pane}))
	if len(entries) != 1 || entries[0].Level != LevelBad {
		t.Fatalf("expected one bad entry, got %+v", entries)
	}
	ps := m.Panes["w1:p1"]
	if ps.AgentStatus != "blocked" || ps.PrevStatus != "working" || !ps.Since.Equal(now) || !ps.LastOutput.Equal(now) || ps.SinceApprox {
		t.Fatalf("transition bookkeeping wrong: %+v", ps)
	}
	if len(m.Blocked()) != 1 {
		t.Fatal("blocked list")
	}
	// A pane.list-shaped update never carries the name; it must survive.
	p2 := fixture().Panes[2]
	p2.AgentStatus = "working"
	m.ApplyEvent(ev("pane_updated", map[string]any{"type": "pane_updated", "pane": p2}))
	if m.Panes["w2:p1"].Name != "reviewer" {
		t.Fatal("name lost on pane_updated")
	}
	// Close.
	m.ApplyEvent(ev("pane_closed", map[string]any{"type": "pane_closed", "pane_id": "w1:p2", "workspace_id": "w1"}))
	if _, ok := m.Panes["w1:p2"]; ok {
		t.Fatal("pane should be gone")
	}
	// Workspace focus + reorder.
	m.ApplyEvent(ev("workspace_focused", map[string]any{"type": "workspace_focused", "workspace_id": "w2"}))
	if m.FocusedWorkspaceID != "w2" {
		t.Fatal("focus")
	}
	m.ApplyEvent(ev("workspace_reordered", map[string]any{"type": "workspace_reordered", "workspace_ids": []string{"w2", "w1"}, "workspaces": []herdr.Workspace{{WorkspaceID: "w2", Number: 2, Label: "acta"}, {WorkspaceID: "w1", Number: 1, Label: "spark"}}}))
	if m.Workspaces[0].WorkspaceID != "w2" {
		t.Fatal("reorder")
	}
}

func TestWorkspaceForDir(t *testing.T) {
	m := New()
	m.ApplySnapshot(fixture())
	cases := []struct {
		root, cwd, want string
	}{
		{"/Users/me/code/spark/main", "/Users/me/code/spark/main/src", "w1"},
		{"", "/Users/me/code/spark", "w1"}, // nvim above the agent's dir
		{"/Users/me/code/acta", "/Users/me/code/acta/docs", "w2"},
		{"", "/Users/me", ""},            // too shallow
		{"", "/Users/me/code/other", ""}, // unrelated sibling
	}
	for _, c := range cases {
		got, _ := m.WorkspaceForDir(c.root, c.cwd)
		if got != c.want {
			t.Errorf("WorkspaceForDir(%q,%q)=%q want %q", c.root, c.cwd, got, c.want)
		}
	}
	m.SetNvim(NvimView{Connected: true, Cwd: "/Users/me/code/acta/x"})
	if m.Nvim.Workspace != "w2" {
		t.Fatalf("nvim match: %q", m.Nvim.Workspace)
	}
	m.Pinned = "w2"
	if g := m.Grouped(); g[0].Workspace.WorkspaceID != "w2" || !g[0].Pinned {
		t.Fatal("pinned workspace must come first")
	}
	// The match is sticky: a shell cd-ing away from the project must not drop it.
	m.Workspaces[1].Worktree = nil
	m.Panes["w2:p1"].Cwd = "/tmp/elsewhere"
	m.ApplyEvent(ev("pane_updated", map[string]any{"type": "pane_updated", "pane": m.Panes["w2:p1"].Pane}))
	m.SetNvim(NvimView{Connected: true, Cwd: "/Users/me/code/acta/x"})
	if m.Nvim.Workspace != "w2" {
		t.Fatalf("sticky match lost: %q", m.Nvim.Workspace)
	}
	// Moving to a different project is never sticky.
	m.SetNvim(NvimView{Connected: true, Root: "/Users/me/code/brand-new", Cwd: "/Users/me/code/brand-new"})
	if m.Nvim.Workspace != "" {
		t.Fatalf("a new project must not inherit the previous match: %q", m.Nvim.Workspace)
	}
	m.SetNvim(NvimView{Connected: true, Cwd: "/Users/me/code/acta/x"})
	m.ApplyEvent(ev("workspace_closed", map[string]any{"type": "workspace_closed", "workspace_id": "w2"}))
	if m.Nvim.Workspace != "" {
		t.Fatalf("match must clear when the workspace closes: %q", m.Nvim.Workspace)
	}
}

func TestInboxWatch(t *testing.T) {
	m := New()
	m.ApplySnapshot(fixture())
	m.AddInbox(InboxItem{Source: "nvim", Target: "reviewer", Count: 2, OK: true})
	it := m.Inbox[0]
	if it.TargetName != "reviewer" || !it.Watch {
		t.Fatalf("inbox item: %+v", it)
	}
	p := fixture().Panes[2]
	for _, st := range []herdr.AgentStatus{"working", "idle"} {
		p.AgentStatus = st
		m.ApplyEvent(ev("pane_updated", map[string]any{"type": "pane_updated", "pane": p}))
	}
	it = m.Inbox[0]
	if len(it.Timeline) != 2 || it.Watch {
		t.Fatalf("timeline should be working→idle and settled: %+v", it)
	}
}
