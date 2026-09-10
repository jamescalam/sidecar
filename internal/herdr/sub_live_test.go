package herdr

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Does herdr accept pane.agent_status_changed without a pane_id (session-wide)?
func TestLiveStatusSubscriptionShape(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ev := make(chan Event, 64)
	st := make(chan SubStatus, 8)
	subs := []Subscription{{Type: "pane.agent_status_changed"}, {Type: "pane.updated"}}
	go c.Subscribe(ctx, subs, ev, st)
	live := false
	for {
		select {
		case e, ok := <-ev:
			if !ok {
				t.Logf("closed; live=%v", live)
				return
			}
			var d EventData
			_ = json.Unmarshal(e.Data, &d)
			if e.Kind == "pane_updated" && d.Pane != nil {
				t.Logf("pane_updated pane=%s rev=%d status=%s title=%q", d.Pane.PaneID, d.Pane.Revision, d.Pane.AgentStatus, d.Pane.TerminalTitleStripped)
				cancel()
			} else {
				t.Logf("event %s raw=%s", e.Kind, trunc(string(e.Data), 200))
			}
		case s, ok := <-st:
			if ok {
				t.Logf("status live=%v err=%v", s.Live, s.Err)
				if s.Live {
					live = true
				}
			}
		case <-ctx.Done():
			t.Logf("done live=%v", live)
			return
		}
	}
}
