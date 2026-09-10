package artifacts

import (
	"testing"
	"time"
)

const sample = "⏺ Artifact(/private/tmp/claude/scratchpad\n          /spark-login-prd.html)\n  ⎿  Published ⧉ https://claude.ai/code/artifact/ce148b84-fe36-45cb-a52d-a90f17a6f90e\n\n⏺ The PRD is published: ⧉ https://claude.ai/code/artifact/ce148b84-fe36-45cb-a52d-a90f17a6f90e\n  Published to https://example.com/report.pdf.\n"

func TestScanFindsArtifactsOnce(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	fresh := s.Scan(sample, "w1:pB", "w1", "claude")
	if len(fresh) != 2 {
		t.Fatalf("fresh = %d, want 2 (claude artifact + published url)", len(fresh))
	}
	list := s.List()
	var claude *Artifact
	for i := range list {
		if list[i].URL == "https://claude.ai/code/artifact/ce148b84-fe36-45cb-a52d-a90f17a6f90e" {
			claude = &list[i]
		}
	}
	if claude == nil || claude.Title != "spark-login-prd" || claude.WorkspaceID != "w1" {
		t.Fatalf("claude artifact: %+v", claude)
	}
	for _, a := range list {
		if a.URL == "https://example.com/report.pdf" {
			return
		}
	}
	t.Fatal("published non-claude URL not captured (trailing period must be trimmed)")
}

func TestRescanUpdatesLastSeen(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	s.Scan(sample, "w1:pB", "w1", "claude")
	now = now.Add(time.Hour)
	if fresh := s.Scan(sample, "w1:pB", "w1", "claude"); len(fresh) != 0 {
		t.Fatalf("rescan should add nothing, got %d", len(fresh))
	}
	if s.List()[0].LastSeen != now || s.List()[0].FirstSeen == now {
		t.Fatal("rescan must bump LastSeen only")
	}
}
