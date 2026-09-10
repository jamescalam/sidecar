package herdr

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// On 0.9.0 clients view workspaces independently. Does an API workspace.focus
// still change the server's focused workspace and emit workspace_focused?
func TestLiveFocusSemantics(t *testing.T) {
	c := liveClient(t)
	ctx := context.Background()
	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	orig := snap.FocusedWorkspaceID
	var target string
	for _, w := range snap.Workspaces {
		if w.WorkspaceID != orig {
			target = w.WorkspaceID
			break
		}
	}
	if target == "" {
		t.Skip("need two workspaces")
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ev := make(chan Event, 64)
	st := make(chan SubStatus, 8)
	go c.Subscribe(sctx, []Subscription{{Type: "workspace.focused"}}, ev, st)
	for s := range st {
		if s.Live {
			break
		}
	}
	if err := c.FocusWorkspace(ctx, target); err != nil {
		t.Fatalf("focus: %v", err)
	}
	defer c.FocusWorkspace(ctx, orig)
	got := ""
	deadline := time.After(2 * time.Second)
loop:
	for {
		select {
		case e := <-ev:
			var d EventData
			_ = json.Unmarshal(e.Data, &d)
			if e.Kind == "workspace_focused" {
				got = d.WorkspaceID
				break loop
			}
		case <-deadline:
			break loop
		}
	}
	after, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("focus %s → event workspace_focused=%q snapshot.focused=%s (was %s)", target, got, after.FocusedWorkspaceID, orig)
	if after.FocusedWorkspaceID != target {
		t.Errorf("snapshot focus did not follow the API call")
	}
}
