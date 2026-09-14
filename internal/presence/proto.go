// Package presence is the sidecar's own Unix socket: the way Neovim (or any
// script) notices that a sidecar is open, tells it what it is doing, mirrors
// comment batches into the inbox, and receives a compact state summary.
//
// Wire format: NDJSON, one Message per line, both directions. The sidecar
// answers every "hello" with "welcome" + "state", pushes "state" whenever
// something changes (debounced), and answers "ping" with "pong".
package presence

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Message is the flat envelope used in both directions. Only Type is always
// set; the rest depends on the type.
type Message struct {
	Type string `json:"type"`
	// Correlation id; the sidecar echoes it as Ref on acks.
	ID  string `json:"id,omitempty"`
	Ref string `json:"ref,omitempty"`

	// hello / welcome
	Client  string `json:"client,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Version string `json:"version,omitempty"`
	Session string `json:"session,omitempty"`

	// Kind is the client's default agent kind (hello), used when the sidecar
	// creates workspaces on the client's behalf.
	Kind string `json:"kind,omitempty"`

	// view — what the client is looking at
	Cwd     string `json:"cwd,omitempty"`
	Root    string `json:"root,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Project string `json:"project,omitempty"`

	// sent — a comment batch that was fired at an agent
	Target     string    `json:"target,omitempty"`
	TargetName string    `json:"target_name,omitempty"`
	Count      int       `json:"count,omitempty"`
	Comments   []Comment `json:"comments,omitempty"`
	Preview    string    `json:"preview,omitempty"`
	OK         *bool     `json:"ok,omitempty"`
	Error      string    `json:"error,omitempty"`

	// attach / focus / select — requests to the sidecar
	// (Target names the agent for attach/select; Cwd names the dir for focus.)

	// state — the summary pushed by the sidecar
	State *Summary `json:"state,omitempty"`

	// generic text (errors, notices)
	Text string `json:"text,omitempty"`
}

// Comment mirrors neo-herdr's comment shape.
type Comment struct {
	File string `json:"file"`
	S    int    `json:"s"`
	E    int    `json:"e"`
	Note string `json:"note"`
}

// AgentSummary is one agent row in the state summary.
type AgentSummary struct {
	PaneID      string `json:"pane_id"`
	WorkspaceID string `json:"workspace_id"`
	Workspace   string `json:"workspace"`
	Name        string `json:"name"`
	Program     string `json:"program"`
	Status      string `json:"status"`
	Title       string `json:"title,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	SinceUnix   int64  `json:"since_unix,omitempty"`
	Tab         string `json:"tab,omitempty"`
	Focused     bool   `json:"focused,omitempty"`
}

// Focus describes a selection or a focus target.
type Focus struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	PaneID      string `json:"pane_id,omitempty"`
	Name        string `json:"name,omitempty"`
	Status      string `json:"status,omitempty"`
}

// InboxSummary is the last fired batch, for status lines.
type InboxSummary struct {
	TimeUnix   int64    `json:"time_unix"`
	Target     string   `json:"target"`
	TargetName string   `json:"target_name"`
	Count      int      `json:"count"`
	OK         bool     `json:"ok"`
	Error      string   `json:"error,omitempty"`
	Timeline   []string `json:"timeline,omitempty"`
}

// Summary is the compact state the sidecar pushes to clients.
type Summary struct {
	PID         int            `json:"pid"`
	Session     string         `json:"session"`
	Version     string         `json:"version"`
	Herdr       HerdrSummary   `json:"herdr"`
	Counts      map[string]int `json:"counts"`
	Selected    *Focus         `json:"selected,omitempty"`
	HerdrFocus  *Focus         `json:"herdr_focus,omitempty"`
	Mode        string         `json:"mode"` // "list" | "attach" | "herdr"
	Agents      []AgentSummary `json:"agents"`
	Blocked     []string       `json:"blocked,omitempty"`
	NvimWS      string         `json:"nvim_workspace,omitempty"`
	NvimWSLabel string         `json:"nvim_workspace_label,omitempty"`
	Inbox       int            `json:"inbox"`
	LastSent    *InboxSummary  `json:"last_sent,omitempty"`
	Clients     int            `json:"clients"`
}

// HerdrSummary is the herdr connection state.
type HerdrSummary struct {
	Connected bool   `json:"connected"`
	Live      bool   `json:"live"`
	Version   string `json:"version,omitempty"`
	Socket    string `json:"socket,omitempty"`
}

// Info is what the sidecar writes to its state file while running.
type Info struct {
	PID         int    `json:"pid"`
	Session     string `json:"session"`
	Socket      string `json:"socket"`
	StartedUnix int64  `json:"started_unix"`
	Version     string `json:"version"`
	HerdrSocket string `json:"herdr_socket"`
}

// Dir is the sidecar's state directory ($XDG_STATE_HOME or ~/.local/state).
func Dir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "herd-sidecar")
}

// SocketPath is the presence socket for a herdr session ("" = default).
func SocketPath(session string) string {
	name := session
	if name == "" {
		name = "default"
	}
	return filepath.Join(Dir(), name+".sock")
}

// InfoPath is the state file for a herdr session.
func InfoPath(session string) string {
	name := session
	if name == "" {
		name = "default"
	}
	return filepath.Join(Dir(), name+".json")
}

// Encode renders a message as one NDJSON line.
func Encode(m Message) []byte {
	b, _ := json.Marshal(m)
	return append(b, '\n')
}
