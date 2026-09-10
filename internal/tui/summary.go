package tui

import (
	"os"

	"github.com/jamescalam/neo-herd-sidecar/internal/presence"
)

// summary builds the compact state pushed to presence clients.
func (m *Model) summary() *presence.Summary {
	s := &presence.Summary{
		PID:     os.Getpid(),
		Session: m.cfg.Session,
		Version: m.cfg.Version,
		Herdr: presence.HerdrSummary{
			Connected: m.st.Connected, Live: m.st.Live, Version: m.st.Version, Socket: m.client.SocketPath,
		},
		Counts:  map[string]int{},
		Mode:    "list",
		Inbox:   len(m.st.Inbox),
		Clients: m.srvClients(""),
	}
	if m.inExec {
		s.Mode = m.execKind
	}
	for k, v := range m.st.Counts() {
		s.Counts[string(k)] = v
	}
	if p := m.cursorPane(); p != nil {
		s.Selected = &presence.Focus{
			WorkspaceID: p.WorkspaceID, Workspace: m.st.WorkspaceLabel(p.WorkspaceID),
			PaneID: p.PaneID, Name: p.DisplayName(), Status: string(p.Status()),
		}
	} else if ws, ok := m.selectedWS(); ok {
		s.Selected = &presence.Focus{WorkspaceID: ws.WorkspaceID, Workspace: ws.Label}
	}
	if m.st.FocusedWorkspaceID != "" {
		hf := &presence.Focus{WorkspaceID: m.st.FocusedWorkspaceID, Workspace: m.st.WorkspaceLabel(m.st.FocusedWorkspaceID), PaneID: m.st.FocusedPaneID}
		if p := m.st.Find(m.st.FocusedPaneID); p != nil {
			hf.Name = p.DisplayName()
			hf.Status = string(p.Status())
		}
		s.HerdrFocus = hf
	}
	for _, p := range m.st.Agents() {
		a := presence.AgentSummary{
			PaneID: p.PaneID, WorkspaceID: p.WorkspaceID, Workspace: m.st.WorkspaceLabel(p.WorkspaceID),
			Name: p.DisplayName(), Program: p.Program(), Status: string(p.Status()),
			Title: p.TerminalTitleStripped, Cwd: p.Dir(), Tab: m.st.TabLabel(p.TabID), Focused: p.PaneID == m.st.FocusedPaneID,
		}
		if !p.Since.IsZero() && !p.SinceApprox {
			a.SinceUnix = p.Since.Unix()
		}
		s.Agents = append(s.Agents, a)
		if p.Status() == "blocked" {
			s.Blocked = append(s.Blocked, p.DisplayName())
		}
	}
	if m.st.Nvim.Workspace != "" {
		s.NvimWS = m.st.Nvim.Workspace
		s.NvimWSLabel = m.st.WorkspaceLabel(m.st.Nvim.Workspace)
	}
	if n := len(m.st.Inbox); n > 0 {
		it := m.st.Inbox[n-1]
		ls := &presence.InboxSummary{TimeUnix: it.Time.Unix(), Target: it.Target, TargetName: it.TargetName, Count: it.Count, OK: it.OK, Error: it.Err}
		for _, t := range it.Timeline {
			ls.Timeline = append(ls.Timeline, string(t))
		}
		s.LastSent = ls
	}
	return s
}
