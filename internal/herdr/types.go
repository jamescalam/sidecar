// Package herdr is a small client for herdr's Unix-socket API: NDJSON
// JSON-RPC, one request per connection, plus a streaming events.subscribe
// connection. Shapes are verified against herdr 0.8.0 (protocol 19).
package herdr

import "encoding/json"

// AgentStatus is herdr's agent lifecycle classification.
type AgentStatus string

const (
	StatusIdle    AgentStatus = "idle"
	StatusWorking AgentStatus = "working"
	StatusBlocked AgentStatus = "blocked"
	StatusDone    AgentStatus = "done"
	StatusUnknown AgentStatus = "unknown"
)

// Worktree describes the git worktree behind a workspace, when there is one.
type Worktree struct {
	RepoRoot     string `json:"repo_root"`
	RepoName     string `json:"repo_name"`
	CheckoutPath string `json:"checkout_path"`
	Branch       string `json:"branch"`
	Label        string `json:"label"`
}

// Workspace is one herdr workspace (a group of tabs, usually one project).
type Workspace struct {
	WorkspaceID string            `json:"workspace_id"`
	Number      int               `json:"number"`
	Label       string            `json:"label"`
	Focused     bool              `json:"focused"`
	PaneCount   int               `json:"pane_count"`
	TabCount    int               `json:"tab_count"`
	ActiveTabID string            `json:"active_tab_id"`
	AgentStatus AgentStatus       `json:"agent_status"`
	Tokens      map[string]string `json:"tokens,omitempty"`
	Worktree    *Worktree         `json:"worktree,omitempty"`
}

// Tab is one tab inside a workspace.
type Tab struct {
	TabID       string      `json:"tab_id"`
	WorkspaceID string      `json:"workspace_id"`
	Number      int         `json:"number"`
	Label       string      `json:"label"`
	Focused     bool        `json:"focused"`
	PaneCount   int         `json:"pane_count"`
	AgentStatus AgentStatus `json:"agent_status"`
}

// AgentSession is the agent's own session identity (a Claude session id, …).
type AgentSession struct {
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Value  string `json:"value"`
}

// Pane is one terminal pane. A pane with a non-empty Agent hosts a recognised
// coding agent; otherwise it is a plain shell.
type Pane struct {
	PaneID                string            `json:"pane_id"`
	TabID                 string            `json:"tab_id"`
	WorkspaceID           string            `json:"workspace_id"`
	Agent                 string            `json:"agent,omitempty"`
	DisplayAgent          string            `json:"display_agent,omitempty"`
	AgentStatus           AgentStatus       `json:"agent_status,omitempty"`
	AgentSession          *AgentSession     `json:"agent_session,omitempty"`
	Name                  string            `json:"name,omitempty"` // only on agent.list rows
	Cwd                   string            `json:"cwd,omitempty"`
	ForegroundCwd         string            `json:"foreground_cwd,omitempty"`
	Focused               bool              `json:"focused"`
	Label                 string            `json:"label,omitempty"`
	Title                 string            `json:"title,omitempty"`
	TerminalTitle         string            `json:"terminal_title,omitempty"`
	TerminalTitleStripped string            `json:"terminal_title_stripped,omitempty"`
	StateLabels           map[string]string `json:"state_labels,omitempty"`
	Tokens                map[string]string `json:"tokens,omitempty"`
	Revision              uint64            `json:"revision"`
	StateChangeSeq        uint64            `json:"state_change_seq"`
	TerminalID            string            `json:"terminal_id,omitempty"`
}

// IsAgent reports whether the pane currently hosts a recognised agent.
func (p Pane) IsAgent() bool { return p.Agent != "" }

// Snapshot is the whole live session in one read (session.snapshot).
type Snapshot struct {
	Version            string      `json:"version"`
	Protocol           int         `json:"protocol"`
	FocusedWorkspaceID string      `json:"focused_workspace_id"`
	FocusedTabID       string      `json:"focused_tab_id"`
	FocusedPaneID      string      `json:"focused_pane_id"`
	Workspaces         []Workspace `json:"workspaces"`
	Tabs               []Tab       `json:"tabs"`
	Panes              []Pane      `json:"panes"`
	Agents             []Pane      `json:"agents"`
}

// Event is one streamed event: Kind is the underscore form
// (pane_agent_status_changed); Data carries the typed payload.
type Event struct {
	Kind string          `json:"event"`
	Data json.RawMessage `json:"data"`
}

// EventData is the union of the payload fields the sidecar reads. Fields not
// present for a given kind are zero.
type EventData struct {
	Type              string            `json:"type"`
	WorkspaceID       string            `json:"workspace_id"`
	TabID             string            `json:"tab_id"`
	PaneID            string            `json:"pane_id"`
	Label             string            `json:"label"`
	Agent             string            `json:"agent"`
	DisplayAgent      string            `json:"display_agent"`
	AgentStatus       AgentStatus       `json:"agent_status"`
	FinalStatus       AgentStatus       `json:"final_status"`
	Title             string            `json:"title"`
	StateLabels       map[string]string `json:"state_labels"`
	Released          bool              `json:"released"`
	Revision          uint64            `json:"revision"`
	InsertIndex       int               `json:"insert_index"`
	WorkspaceIDs      []string          `json:"workspace_ids"`
	Workspace         *Workspace        `json:"workspace"`
	Workspaces        []Workspace       `json:"workspaces"`
	Tab               *Tab              `json:"tab"`
	Tabs              []Tab             `json:"tabs"`
	Pane              *Pane             `json:"pane"`
	PreviousPaneID    string            `json:"previous_pane_id"`
	ClosedWorkspaceID string            `json:"closed_workspace_id"`
	CreatedWorkspace  *Workspace        `json:"created_workspace"`
}

// Error is a herdr API error envelope.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// Subscription is one events.subscribe entry (dotted type names).
type Subscription struct {
	Type        string       `json:"type"`
	PaneID      string       `json:"pane_id,omitempty"`
	AgentStatus *AgentStatus `json:"agent_status,omitempty"`
}

// AllSessionSubscriptions lists every session-wide subscription type the
// sidecar cares about (no per-pane subscriptions, so nothing is ever rejected
// because a pane went away).
func AllSessionSubscriptions() []Subscription {
	types := []string{
		"workspace.created", "workspace.updated", "workspace.metadata_updated",
		"workspace.renamed", "workspace.moved", "workspace.reordered",
		"workspace.closed", "workspace.focused",
		"worktree.created", "worktree.opened", "worktree.removed",
		"tab.created", "tab.closed", "tab.focused", "tab.renamed", "tab.moved",
		"pane.created", "pane.closed", "pane.updated", "pane.focused",
		"pane.moved", "pane.exited", "pane.agent_detected",
	}
	out := make([]Subscription, 0, len(types))
	for _, t := range types {
		out = append(out, Subscription{Type: t})
	}
	return out
}
