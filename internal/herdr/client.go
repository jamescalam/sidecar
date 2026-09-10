package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"
)

// Client talks to one herdr server over its Unix socket.
type Client struct {
	// SocketPath is the resolved socket path.
	SocketPath string
	// Session is the herdr session name ("" = herdr's default session).
	Session string
	// Bin is the herdr binary used for PTY handoffs (attach / full client).
	Bin string
	// Timeout bounds one request/response round trip.
	Timeout time.Duration

	seq atomic.Uint64
}

// ResolveSocket follows herdr's documented precedence: an explicit path, then
// $HERDR_SOCKET_PATH, then the session's socket under the config dir.
// Session "" means the default session.
func ResolveSocket(explicit, session string) string {
	if explicit != "" {
		return explicit
	}
	if env := os.Getenv("HERDR_SOCKET_PATH"); env != "" && session == "" {
		return env
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home, _ := os.UserHomeDir()
		cfg = filepath.Join(home, ".config")
	}
	base := filepath.Join(cfg, "herdr")
	if session != "" {
		return filepath.Join(base, "sessions", session, "herdr.sock")
	}
	return filepath.Join(base, "herdr.sock")
}

// ResolveBin finds the herdr binary as an absolute path: PATH first, then the
// usual install locations. Windows the sidecar opens through `open` start
// with the login environment, whose PATH rarely includes ~/.local/bin, so a
// bare "herdr" would fail there.
func ResolveBin(bin string) string {
	if bin == "" {
		bin = "herdr"
	}
	if filepath.IsAbs(bin) {
		return bin
	}
	if p, err := exec.LookPath(bin); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".cargo", "bin")} {
		cand := filepath.Join(dir, bin)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return bin
}

// New builds a client. session "" with $HERDR_SESSION set adopts that session.
func New(socket, session, bin string) *Client {
	if session == "" && socket == "" {
		session = os.Getenv("HERDR_SESSION")
	}
	bin = ResolveBin(bin)
	return &Client{
		SocketPath: ResolveSocket(socket, session),
		Session:    session,
		Bin:        bin,
		Timeout:    4 * time.Second,
	}
}

// Argv returns the herdr argv for a subcommand, with the session selector.
func (c *Client) Argv(args ...string) []string {
	out := []string{c.Bin}
	if c.Session != "" {
		out = append(out, "--session", c.Session)
	}
	return append(out, args...)
}

type request struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

// ErrNotRunning is returned when the socket is absent or refuses connections.
var ErrNotRunning = errors.New("herdr server not running")

// Call performs one request on a fresh connection and returns the raw result.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	timeout := c.Timeout
	if dl, ok := ctx.Deadline(); ok {
		if until := time.Until(dl); until > 0 {
			timeout = until
		}
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "unix", c.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotRunning, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	id := "sc:" + strconv.FormatUint(c.seq.Add(1), 10)
	line, err := json.Marshal(request{ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	rd := bufio.NewReaderSize(conn, 1<<20)
	raw, err := readLine(rd)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	var resp response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", method, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	return resp.Result, nil
}

// CallInto performs Call and decodes the result into out.
func (c *Client) CallInto(ctx context.Context, method string, params any, out any) error {
	raw, err := c.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func readLine(rd *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := rd.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, chunk...)
		if !isPrefix {
			return buf, nil
		}
	}
}

// Running reports whether the socket accepts a connection right now.
func (c *Client) Running() bool {
	conn, err := net.DialTimeout("unix", c.SocketPath, 500*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// ── Typed calls ──────────────────────────────────────────────────────────────

// Snapshot reads the whole session (session.snapshot). Accepts both the
// wrapped ({"snapshot":{…}}) and inline result shapes.
func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	raw, err := c.Call(ctx, "session.snapshot", nil)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Snapshot *Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Snapshot != nil && wrapped.Snapshot.Panes != nil {
		return wrapped.Snapshot, nil
	}
	var inline Snapshot
	if err := json.Unmarshal(raw, &inline); err != nil {
		return nil, fmt.Errorf("session.snapshot: decode: %w", err)
	}
	return &inline, nil
}

// Workspaces lists workspaces in herdr's order.
func (c *Client) Workspaces(ctx context.Context) ([]Workspace, error) {
	var res struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	err := c.CallInto(ctx, "workspace.list", nil, &res)
	return res.Workspaces, err
}

// Panes lists panes, optionally for one workspace.
func (c *Client) Panes(ctx context.Context, workspaceID string) ([]Pane, error) {
	params := map[string]any{}
	if workspaceID != "" {
		params["workspace_id"] = workspaceID
	}
	var res struct {
		Panes []Pane `json:"panes"`
	}
	err := c.CallInto(ctx, "pane.list", params, &res)
	return res.Panes, err
}

// Agents lists live agent panes (with names, when set).
func (c *Client) Agents(ctx context.Context) ([]Pane, error) {
	var res struct {
		Agents []Pane `json:"agents"`
	}
	err := c.CallInto(ctx, "agent.list", nil, &res)
	return res.Agents, err
}

// Tabs lists tabs, optionally for one workspace.
func (c *Client) Tabs(ctx context.Context, workspaceID string) ([]Tab, error) {
	params := map[string]any{}
	if workspaceID != "" {
		params["workspace_id"] = workspaceID
	}
	var res struct {
		Tabs []Tab `json:"tabs"`
	}
	err := c.CallInto(ctx, "tab.list", params, &res)
	return res.Tabs, err
}

// FocusWorkspace makes a workspace the focused one.
func (c *Client) FocusWorkspace(ctx context.Context, id string) error {
	return c.CallInto(ctx, "workspace.focus", map[string]any{"workspace_id": id}, nil)
}

// MoveWorkspace reorders a workspace to insert_index (0-based).
func (c *Client) MoveWorkspace(ctx context.Context, id string, index int) error {
	return c.CallInto(ctx, "workspace.move", map[string]any{"workspace_id": id, "insert_index": index}, nil)
}

// FocusTab focuses a tab (and its workspace).
func (c *Client) FocusTab(ctx context.Context, id string) error {
	return c.CallInto(ctx, "tab.focus", map[string]any{"tab_id": id}, nil)
}

// FocusPane focuses a pane.
func (c *Client) FocusPane(ctx context.Context, id string) error {
	return c.CallInto(ctx, "pane.focus", map[string]any{"pane_id": id}, nil)
}

// FocusAgent focuses an agent by name or pane id.
func (c *Client) FocusAgent(ctx context.Context, target string) error {
	return c.CallInto(ctx, "agent.focus", map[string]any{"target": target}, nil)
}

// PromptWait configures agent.prompt's optional wait.
type PromptWait struct {
	Until     []AgentStatus `json:"until,omitempty"`
	TimeoutMS *uint64       `json:"timeout_ms,omitempty"`
}

// Prompt submits text plus Enter to an agent (name or pane id).
func (c *Client) Prompt(ctx context.Context, target, text string, wait *PromptWait) error {
	params := map[string]any{"target": target, "text": text}
	if wait != nil {
		params["wait"] = wait
	}
	return c.CallInto(ctx, "agent.prompt", params, nil)
}

// SendKeys sends logical keys ("enter", "esc", "ctrl+c") to an agent.
func (c *Client) SendKeys(ctx context.Context, target string, keys []string) error {
	return c.CallInto(ctx, "agent.send_keys", map[string]any{"target": target, "keys": keys}, nil)
}

// SendText writes literal text to a pane without Enter.
func (c *Client) SendText(ctx context.Context, paneID, text string) error {
	return c.CallInto(ctx, "pane.send_text", map[string]any{"pane_id": paneID, "text": text}, nil)
}

// ReadOptions selects what part of a pane's terminal to read.
type ReadOptions struct {
	Source string // visible | recent | recent_unwrapped | detection
	Lines  int    // 0 = herdr's default
	ANSI   bool   // keep colours
}

// ReadPane reads a pane's terminal output.
func (c *Client) ReadPane(ctx context.Context, paneID string, o ReadOptions) (string, error) {
	if o.Source == "" {
		o.Source = "recent"
	}
	params := map[string]any{"pane_id": paneID, "source": o.Source}
	if o.Lines > 0 {
		params["lines"] = o.Lines
	}
	if o.ANSI {
		params["format"] = "ansi"
		params["strip_ansi"] = false
	}
	var res struct {
		Read struct {
			Text string `json:"text"`
		} `json:"read"`
		Text string `json:"text"`
	}
	if err := c.CallInto(ctx, "pane.read", params, &res); err != nil {
		return "", err
	}
	if res.Read.Text != "" {
		return res.Read.Text, nil
	}
	return res.Text, nil
}

// RenameAgent sets (or clears, with "") an agent's name.
func (c *Client) RenameAgent(ctx context.Context, target, name string) error {
	params := map[string]any{"target": target}
	if name != "" {
		params["name"] = name
	} else {
		params["name"] = nil
	}
	return c.CallInto(ctx, "agent.rename", params, nil)
}

// ClosePane closes a pane (and its process).
func (c *Client) ClosePane(ctx context.Context, paneID string) error {
	return c.CallInto(ctx, "pane.close", map[string]any{"pane_id": paneID}, nil)
}

// CreateTab creates a tab (with a root shell pane). Returns tab + root pane ids.
func (c *Client) CreateTab(ctx context.Context, workspaceID, cwd string, focus bool) (tabID, paneID string, err error) {
	params := map[string]any{"focus": focus}
	if workspaceID != "" {
		params["workspace_id"] = workspaceID
	}
	if cwd != "" {
		params["cwd"] = cwd
	}
	var res struct {
		Tab      *Tab  `json:"tab"`
		RootPane *Pane `json:"root_pane"`
	}
	if err := c.CallInto(ctx, "tab.create", params, &res); err != nil {
		return "", "", err
	}
	if res.Tab != nil {
		tabID = res.Tab.TabID
	}
	if res.RootPane != nil {
		paneID = res.RootPane.PaneID
	}
	return tabID, paneID, nil
}

// CreateWorkspace creates a workspace rooted at cwd. Returns ids.
func (c *Client) CreateWorkspace(ctx context.Context, cwd string, focus bool) (workspaceID, tabID, paneID string, err error) {
	params := map[string]any{"focus": focus}
	if cwd != "" {
		params["cwd"] = cwd
	}
	var res struct {
		Workspace *Workspace `json:"workspace"`
		Tab       *Tab       `json:"tab"`
		RootPane  *Pane      `json:"root_pane"`
	}
	if err := c.CallInto(ctx, "workspace.create", params, &res); err != nil {
		return "", "", "", err
	}
	if res.Workspace != nil {
		workspaceID = res.Workspace.WorkspaceID
	}
	if res.Tab != nil {
		tabID = res.Tab.TabID
	}
	if res.RootPane != nil {
		paneID = res.RootPane.PaneID
	}
	return
}

// StartAgent starts a supported agent in an existing shell pane.
func (c *Client) StartAgent(ctx context.Context, paneID, kind, name string, timeoutMS uint64, args []string) error {
	params := map[string]any{"pane_id": paneID, "kind": kind, "name": name}
	if timeoutMS > 3000 {
		params["timeout_ms"] = timeoutMS
	}
	if len(args) > 0 {
		params["args"] = args
	}
	return c.CallInto(ctx, "agent.start", params, nil)
}

// Notify shows a toast in herdr's UI.
func (c *Client) Notify(ctx context.Context, title, body string) error {
	params := map[string]any{"title": title}
	if body != "" {
		params["body"] = body
	}
	return c.CallInto(ctx, "notification.show", params, nil)
}

// ReportWorkspaceMetadata publishes display-only sidebar tokens.
func (c *Client) ReportWorkspaceMetadata(ctx context.Context, workspaceID, source string, tokens map[string]*string, ttlMS uint64) error {
	params := map[string]any{"workspace_id": workspaceID, "source": source, "tokens": tokens}
	if ttlMS > 0 {
		params["ttl_ms"] = ttlMS
	}
	return c.CallInto(ctx, "workspace.report_metadata", params, nil)
}

// StopServer asks the server to stop (kills every pane process).
func (c *Client) StopServer(ctx context.Context) error {
	return c.CallInto(ctx, "server.stop", nil, nil)
}
