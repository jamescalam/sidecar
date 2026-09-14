package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jamescalam/neo-herd-sidecar/internal/gitinfo"
	"github.com/jamescalam/neo-herd-sidecar/internal/herdr"
	"github.com/jamescalam/neo-herd-sidecar/internal/launch"
	"github.com/jamescalam/neo-herd-sidecar/internal/presence"
	"github.com/jamescalam/neo-herd-sidecar/internal/state"
)

// ── Messages ─────────────────────────────────────────────────────────────────

type tickMsg time.Time
type pushMsg struct{}
type snapshotMsg struct {
	snap *herdr.Snapshot
	err  error
}
type eventsMsg struct{ events []herdr.Event }
type subStatusMsg struct{ st herdr.SubStatus }
type subClosedMsg struct{}
type herdrWindowMsg struct {
	pid    int
	opened bool
	err    error
}
type outputMsg struct {
	pane string
	text string
	err  error
}
type actionMsg struct {
	what   string
	target string
	err    error
	level  state.Level
	// follow-ups
	refresh bool
	selectP string
}
type execDoneMsg struct {
	kind   string
	target string
	err    error
}
type presenceMsg struct {
	conn *presence.Conn
	msg  presence.Message
}
type presenceErrMsg struct{ err error }
type serverUpMsg struct{ err error }
type agentStartedMsg struct {
	pane string
	name string
	err  error
	// set when the agent was started in a workspace auto-created for Neovim
	autoRoot  string
	autoLabel string
}

// ── Pumps ────────────────────────────────────────────────────────────────────

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func pushCmd() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return pushMsg{} })
}

// waitEvents blocks for one event then drains whatever else is queued so a
// burst becomes one redraw.
func waitEvents(ch <-chan herdr.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return subClosedMsg{}
		}
		out := []herdr.Event{e}
		for len(out) < 256 {
			select {
			case e, ok := <-ch:
				if !ok {
					return eventsMsg{events: out}
				}
				out = append(out, e)
			default:
				return eventsMsg{events: out}
			}
		}
		return eventsMsg{events: out}
	}
}

func waitSubStatus(ch <-chan herdr.SubStatus) tea.Cmd {
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return nil
		}
		return subStatusMsg{st: s}
	}
}

// ── herdr calls ──────────────────────────────────────────────────────────────

func (m *Model) refreshCmd() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		s, err := c.Snapshot(ctx)
		return snapshotMsg{snap: s, err: err}
	}
}

func (m *Model) readOutputCmd(pane string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		txt, err := c.ReadPane(ctx, pane, herdr.ReadOptions{Source: "recent_unwrapped", Lines: 600, ANSI: true})
		return outputMsg{pane: pane, text: txt, err: err}
	}
}

func (m *Model) promptCmd(target, text string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := c.Prompt(ctx, target, text, nil)
		return actionMsg{what: "prompt", target: target, err: err, level: state.LevelNvim}
	}
}

func (m *Model) keysCmd(target string, keys []string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		err := c.SendKeys(ctx, target, keys)
		return actionMsg{what: "keys " + strings.Join(keys, " "), target: target, err: err, level: state.LevelInfo}
	}
}

func (m *Model) renameCmd(target, name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		err := c.RenameAgent(ctx, target, name)
		return actionMsg{what: "rename to " + name, target: target, err: err, level: state.LevelInfo, refresh: true}
	}
}

func (m *Model) closeCmd(pane string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		err := c.ClosePane(ctx, pane)
		return actionMsg{what: "close", target: pane, err: err, level: state.LevelWarn, refresh: true}
	}
}

func (m *Model) focusCmd(pane, ws string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		var err error
		if pane != "" {
			err = c.FocusPane(ctx, pane)
		} else if ws != "" {
			err = c.FocusWorkspace(ctx, ws)
		}
		t := pane
		if t == "" {
			t = ws
		}
		return actionMsg{what: "focus in herdr", target: t, err: err, level: state.LevelInfo}
	}
}

// steerCmd points herdr's window at a pane: workspace, then tab, then pane
// (agent.focus alone does not cross workspaces on 0.9.0).
func (m *Model) steerCmd(p *state.PaneState) tea.Cmd {
	c := m.client
	ws, tab, pane := p.WorkspaceID, p.TabID, p.PaneID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		err := c.FocusWorkspace(ctx, ws)
		if err == nil && tab != "" {
			err = c.FocusTab(ctx, tab)
		}
		if err == nil {
			err = c.FocusPane(ctx, pane)
		}
		return actionMsg{what: "shown in herdr", target: pane, err: err, level: state.LevelInfo}
	}
}

// findHerdrCmd looks for a running herdr client window for this session and,
// when none exists and open is set (or the window mode is automatic), opens one.
func (m *Model) findHerdrCmd(open bool) tea.Cmd {
	bin, session, term := m.client.Bin, m.client.Session, m.cfg.Terminal
	auto := m.cfg.HerdrWindow == "auto" || m.cfg.HerdrWindow == "on"
	return func() tea.Msg {
		if pid := launch.FindHerdrClient(bin, session); pid != 0 {
			return herdrWindowMsg{pid: pid}
		}
		if !open && !auto {
			return herdrWindowMsg{}
		}
		pid, err := launch.OpenHerdrClient(bin, session, launch.Options{Terminal: term})
		return herdrWindowMsg{pid: pid, opened: err == nil, err: err}
	}
}

// openHerdrCmd opens a herdr client window unconditionally.
func (m *Model) openHerdrCmd() tea.Cmd {
	bin, session, term := m.client.Bin, m.client.Session, m.cfg.Terminal
	return func() tea.Msg {
		pid, err := launch.OpenHerdrClient(bin, session, launch.Options{Terminal: term})
		return herdrWindowMsg{pid: pid, opened: err == nil, err: err}
	}
}

// focusHerdrCmd brings the herdr window to the front.
func (m *Model) focusHerdrCmd(pid int) tea.Cmd {
	return func() tea.Msg {
		err := launch.Focus(pid)
		return actionMsg{what: "herdr window", target: "", err: err, level: state.LevelInfo}
	}
}

// syncCwdCmd points herdr's UI at the workspace Neovim is in.
func (m *Model) syncCwdCmd(ws string) tea.Cmd {
	mode := m.cfg.CwdSync
	c := m.client
	if mode == "off" || ws == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		var err error
		if mode == "reorder" || mode == "both" {
			err = c.MoveWorkspace(ctx, ws, 0)
		}
		if err == nil && (mode == "focus" || mode == "both") {
			err = c.FocusWorkspace(ctx, ws)
		}
		return actionMsg{what: "herdr follows nvim", target: ws, err: err, level: state.LevelNvim}
	}
}

// notifyCmd shows a toast in herdr's own UI.
func (m *Model) notifyCmd(title, body string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = c.Notify(ctx, title, body)
		return nil
	}
}

// newChatCmd creates a tab in a workspace and starts an agent in its root
// pane, retrying agent_pane_busy while the fresh shell reaches its prompt.
func (m *Model) newChatCmd(ws, cwd, kind, name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_, pane, err := c.CreateTab(ctx, ws, cwd, false)
		if err != nil {
			return agentStartedMsg{err: fmt.Errorf("tab create: %w", err)}
		}
		if pane == "" {
			return agentStartedMsg{err: errors.New("tab create returned no root pane")}
		}
		return startAgentWithRetry(ctx, c, pane, kind, name)
	}
}

// newWorkspaceCmd creates a workspace rooted at dir and starts an agent in it.
func (m *Model) newWorkspaceCmd(dir, kind, name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_, _, pane, err := c.CreateWorkspace(ctx, dir, false)
		if err != nil {
			return agentStartedMsg{err: fmt.Errorf("workspace create: %w", err)}
		}
		if pane == "" {
			return agentStartedMsg{err: errors.New("workspace create returned no root pane")}
		}
		return startAgentWithRetry(ctx, c, pane, kind, name)
	}
}

// autoWorkspaceCmd creates a workspace for a Neovim project root and starts
// an agent in its root pane. The root must be a git worktree top level.
func (m *Model) autoWorkspaceCmd(root, kind, name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		top, ok := gitinfo.IsRepo(ctx, root)
		if !ok || top != root {
			return agentStartedMsg{err: fmt.Errorf("%s is not a git project root", root), autoRoot: root}
		}
		wsID, _, pane, err := c.CreateWorkspace(ctx, root, true)
		if err != nil {
			return agentStartedMsg{err: fmt.Errorf("workspace create: %w", err), autoRoot: root}
		}
		if pane == "" {
			return agentStartedMsg{err: errors.New("workspace create returned no root pane"), autoRoot: root}
		}
		msg := startAgentWithRetry(ctx, c, pane, kind, name).(agentStartedMsg)
		msg.autoRoot = root
		msg.autoLabel = wsID
		return msg
	}
}

// startAgentCmd starts an agent in an existing shell pane.
func (m *Model) startAgentCmd(pane, kind, name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return startAgentWithRetry(ctx, c, pane, kind, name)
	}
}

func startAgentWithRetry(ctx context.Context, c *herdr.Client, pane, kind, name string) tea.Msg {
	deadline := time.Now().Add(6 * time.Second)
	for {
		err := c.StartAgent(ctx, pane, kind, name, 60000, nil)
		var herr *herdr.Error
		if err != nil && errors.As(err, &herr) && herr.Code == "agent_pane_busy" && time.Now().Before(deadline) {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		return agentStartedMsg{pane: pane, name: name, err: err}
	}
}

// startServerCmd launches a detached headless server and waits for it.
func (m *Model) startServerCmd() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		argv := c.Argv("server")
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = launch.CleanEnv()
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		if err := cmd.Start(); err != nil {
			return serverUpMsg{err: err}
		}
		go func() { _ = cmd.Wait() }()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			if c.Running() {
				return serverUpMsg{}
			}
			time.Sleep(300 * time.Millisecond)
		}
		return serverUpMsg{err: errors.New("server did not answer within 12s")}
	}
}

// ── Handoffs ─────────────────────────────────────────────────────────────────

// attachCmd hands the terminal to `herdr agent attach` for one agent.
func (m *Model) attachCmd(target string) tea.Cmd {
	argv := m.client.Argv("agent", "attach", target, "--takeover")
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = launch.CleanEnv()
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return execDoneMsg{kind: "attach", target: target, err: err}
	})
}

// herdrCmd hands the terminal to the full herdr client for this session.
func (m *Model) herdrCmd() tea.Cmd {
	argv := m.client.Argv()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = launch.CleanEnv()
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return execDoneMsg{kind: "herdr", err: err}
	})
}
