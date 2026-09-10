package herdr

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// liveClient returns a client for the session named by $HERD_SIDECAR_TEST_SESSION
// (default "nvim") or skips when no server answers.
func liveClient(t *testing.T) *Client {
	t.Helper()
	session := os.Getenv("HERD_SIDECAR_TEST_SESSION")
	if session == "" {
		session = "nvim"
	}
	c := New("", session, "herdr")
	if !c.Running() {
		t.Skipf("no herdr server at %s", c.SocketPath)
	}
	return c
}

func TestLiveSnapshot(t *testing.T) {
	c := liveClient(t)
	ctx := context.Background()
	raw, err := c.Call(ctx, "session.snapshot", nil)
	if err != nil {
		t.Fatalf("session.snapshot: %v", err)
	}
	head := string(raw)
	if len(head) > 160 {
		head = head[:160]
	}
	t.Logf("raw head: %s", head)
	s, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if s.Version == "" || len(s.Workspaces) == 0 || len(s.Panes) == 0 {
		t.Fatalf("snapshot looks empty: %+v", s)
	}
	t.Logf("v%s proto %d ws=%d tabs=%d panes=%d agents=%d focused=%s/%s/%s",
		s.Version, s.Protocol, len(s.Workspaces), len(s.Tabs), len(s.Panes), len(s.Agents),
		s.FocusedWorkspaceID, s.FocusedTabID, s.FocusedPaneID)
	for _, w := range s.Workspaces {
		t.Logf("  ws %s #%d %-20s %s worktree=%v tokens=%v", w.WorkspaceID, w.Number, w.Label, w.AgentStatus, w.Worktree != nil, w.Tokens)
	}
	for _, p := range s.Panes {
		t.Logf("  pane %-7s tab=%-7s agent=%-7s st=%-8s name=%q title=%q cwd=%s", p.PaneID, p.TabID, p.Agent, p.AgentStatus, p.Name, p.TerminalTitleStripped, p.Cwd)
	}
	ags, err := c.Agents(ctx)
	if err != nil {
		t.Fatalf("Agents: %v", err)
	}
	for _, a := range ags {
		t.Logf("  agent %s name=%q", a.PaneID, a.Name)
	}
	tabs, err := c.Tabs(ctx, "")
	if err != nil {
		t.Fatalf("Tabs(all): %v", err)
	}
	t.Logf("tabs(all)=%d", len(tabs))
}

func TestLiveSubscribe(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ev := make(chan Event, 64)
	st := make(chan SubStatus, 8)
	go c.Subscribe(ctx, AllSessionSubscriptions(), ev, st)
	live := false
	n := 0
	for {
		select {
		case e, ok := <-ev:
			if !ok {
				if !live {
					t.Fatalf("subscription never went live")
				}
				t.Logf("events: %d", n)
				return
			}
			n++
			var d EventData
			_ = json.Unmarshal(e.Data, &d)
			if n <= 8 {
				t.Logf("  event %s type=%s pane=%s ws=%s status=%s", e.Kind, d.Type, d.PaneID, d.WorkspaceID, d.AgentStatus)
			}
		case s, ok := <-st:
			if ok && s.Live {
				live = true
			}
			if ok && s.Err != nil && ctx.Err() == nil {
				t.Logf("status err: %v", s.Err)
			}
		case <-ctx.Done():
			if !live {
				t.Fatalf("subscription never went live")
			}
			t.Logf("events in window: %d", n)
			return
		}
	}
}

func TestLiveReadPane(t *testing.T) {
	c := liveClient(t)
	ctx := context.Background()
	ags, err := c.Agents(ctx)
	if err != nil || len(ags) == 0 {
		t.Skip("no agents")
	}
	txt, err := c.ReadPane(ctx, ags[0].PaneID, ReadOptions{Source: "visible", Lines: 5})
	if err != nil {
		t.Fatalf("ReadPane text: %v", err)
	}
	t.Logf("text (%d bytes): %q", len(txt), trunc(txt, 120))
	ansi, err := c.ReadPane(ctx, ags[0].PaneID, ReadOptions{Source: "visible", Lines: 5, ANSI: true})
	if err != nil {
		t.Fatalf("ReadPane ansi: %v", err)
	}
	t.Logf("ansi (%d bytes): %q", len(ansi), trunc(ansi, 120))
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
