// Package artifacts finds artifacts agents publish (Claude Code's
// claude.ai/code/artifact links, and other URLs marked as published) in
// terminal output, keyed by URL so repeats collapse into one entry.
package artifacts

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Artifact is one link an agent produced.
type Artifact struct {
	URL         string
	Title       string
	PaneID      string
	WorkspaceID string
	Agent       string
	FirstSeen   time.Time
	LastSeen    time.Time
}

var (
	reArtifactURL  = regexp.MustCompile(`https://claude\.ai/code/artifact/[0-9a-fA-F-]{8,}`)
	reArtifactCall = regexp.MustCompile(`Artifact\(([^)\s]+)`)
	reAnyURL       = regexp.MustCompile(`https?://[^\s'"<>\x60)\]]+`)
	rePublished    = regexp.MustCompile(`(?i)\b(published|artifact)\b`)
)

// Store keeps every artifact seen, newest first.
type Store struct {
	byURL map[string]*Artifact
	now   func() time.Time
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{byURL: map[string]*Artifact{}, now: time.Now}
}

// SetClock overrides the clock (tests).
func (s *Store) SetClock(f func() time.Time) { s.now = f }

// Scan finds artifacts in text produced by a pane and records them. It returns
// the artifacts that were new.
func (s *Store) Scan(text, paneID, workspaceID, agent string) []Artifact {
	lines := strings.Split(text, "\n")
	var fresh []Artifact
	now := s.now()
	for i, line := range lines {
		urls := reArtifactURL.FindAllString(line, -1)
		if len(urls) == 0 && rePublished.MatchString(line) {
			// "Published https://…" for non-Claude hosts.
			for _, u := range reAnyURL.FindAllString(line, -1) {
				urls = append(urls, strings.TrimRight(u, ".,;:"))
			}
		}
		for _, u := range urls {
			title := titleNear(lines, i)
			if a, ok := s.byURL[u]; ok {
				a.LastSeen = now
				if a.Title == "" && title != "" {
					a.Title = title
				}
				continue
			}
			a := &Artifact{URL: u, Title: title, PaneID: paneID, WorkspaceID: workspaceID, Agent: agent, FirstSeen: now, LastSeen: now}
			s.byURL[u] = a
			fresh = append(fresh, *a)
		}
	}
	return fresh
}

// titleNear looks a few lines above a link for "Artifact(/path/file.html)"
// and returns the file's base name, else "". The terminal may wrap the path
// over several lines, so continuation lines are joined until the ")".
func titleNear(lines []string, i int) string {
	for j := i; j >= 0 && j >= i-8; j-- {
		idx := strings.Index(lines[j], "Artifact(")
		if idx < 0 {
			continue
		}
		joined := strings.TrimSpace(lines[j][idx+len("Artifact("):])
		for k := j + 1; k <= i && k < len(lines) && !strings.Contains(joined, ")"); k++ {
			joined += strings.TrimSpace(lines[k])
		}
		if end := strings.Index(joined, ")"); end >= 0 {
			joined = joined[:end]
		}
		p := strings.TrimSpace(strings.Fields(joined + " ")[0])
		if p == "" {
			continue
		}
		return strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	}
	return ""
}

// List returns every artifact, most recently seen first.
func (s *Store) List() []Artifact {
	out := make([]Artifact, 0, len(s.byURL))
	for _, a := range s.byURL {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].LastSeen.After(out[j].LastSeen)
		}
		return out[i].URL < out[j].URL
	})
	return out
}

// Len is the number of distinct artifacts.
func (s *Store) Len() int { return len(s.byURL) }

// Forget drops artifacts from a pane that no longer exists? No: artifacts
// outlive panes; nothing is ever dropped while the sidecar runs.
