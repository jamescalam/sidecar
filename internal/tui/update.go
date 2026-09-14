package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jamescalam/sidecar/internal/herdr"
	"github.com/jamescalam/sidecar/internal/launch"
	"github.com/jamescalam/sidecar/internal/presence"
	"github.com/jamescalam/sidecar/internal/state"
	"github.com/jamescalam/sidecar/internal/term"
)

// Update is the Bubble Tea message loop. It wraps update so a state change
// made anywhere schedules one debounced presence push.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	if m.dirty && !m.pushPending {
		m.pushPending = true
		cmd = tea.Batch(cmd, pushCmd())
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.ready = true
		m.dense = m.h < 30
		m.layout()
		return m, nil

	case tickMsg:
		m.now = time.Time(msg)
		m.blink = !m.blink
		var cmds []tea.Cmd
		cmds = append(cmds, tickCmd())
		// Git summary for the active directory: every 5s, sooner on a change.
		if dir := m.activeDir(); dir != m.gitDir {
			m.gitDir, m.gitInfo, m.gitErr = dir, nil, nil
			m.gitAt = time.Time{}
		}
		if m.gitDir != "" && !m.gitBusy && m.now.Sub(m.gitAt) >= 5*time.Second {
			m.gitBusy = true
			cmds = append(cmds, m.gitCmd(m.gitDir))
		}
		// Artifacts: scan one changed agent per tick.
		if m.herdrOn() && m.st.Connected && !m.artBusy && !m.inExec {
			if p := m.nextArtScan(); p != nil {
				m.artBusy = true
				m.artScanAt[p.PaneID] = m.now
				cmds = append(cmds, m.artScanCmd(p))
			}
		}
		m.syncTerm()
		m.syncPrograms()
		if m.termSel != nil && !m.termSelActive && m.now.After(m.termSelUntil) {
			m.termSel = nil
		}
		// Backstop snapshot every 30s, and a reconnect probe when down.
		if m.herdrOn() && !m.refreshing && !m.inExec {
			if !m.st.Connected && m.now.Second()%3 == 0 {
				cmds = append(cmds, m.refreshCmd())
				m.refreshing = true
			} else if m.st.Connected && m.now.Sub(m.lastSnapshotAt()) > 30*time.Second {
				cmds = append(cmds, m.refreshCmd())
				m.refreshing = true
			}
		}
		return m, tea.Batch(cmds...)

	case pushMsg:
		m.pushPending = false
		if m.dirty {
			m.dirty = false
			m.pushSummary()
		}
		return m, nil

	case snapshotMsg:
		m.refreshing = false
		m.snapAt = m.now
		if msg.err != nil {
			wasConnected := m.st.Connected
			m.st.SetDisconnected(msg.err)
			if wasConnected {
				m.flashMsg("herdr server unreachable", state.LevelBad)
			}
			m.rebuildRows()
			m.markDirty()
			return m, nil
		}
		wasDown := !m.st.Connected
		m.st.ApplySnapshot(msg.snap)
		if wasDown {
			m.st.Log(state.LevelGood, fmt.Sprintf("connected to herdr %s (%d agents)", msg.snap.Version, len(msg.snap.Agents)), "", "")
		}
		m.rebuildRows()
		selected := false
		if m.pendingSelect != "" && m.selectPane(m.pendingSelect) {
			m.pendingSelect = ""
			selected = true
		}
		var follow tea.Cmd
		if m.st.Nvim.Connected && !selected {
			follow = m.afterNvimView() // a new workspace may now match Neovim's project
		} else if m.st.Nvim.Connected && m.st.Nvim.Workspace != "" {
			m.st.Pinned = m.st.Nvim.Workspace
			m.rebuildRows()
			m.selectPane(m.cursorPaneID())
		}
		m.syncTerm()
		m.syncPrograms()
		m.markDirty()
		return m, tea.Batch(m.titleCmd(), follow)

	case inboxMsg:
		m.st.AddInbox(msg.item)
		if msg.item.OK {
			m.flashMsg(fmt.Sprintf("%d comment(s) from %s → %s", msg.item.Count, msg.item.Source, m.nameOf(msg.item.Target)), state.LevelNvim)
		} else {
			m.flashMsg("send failed: "+msg.item.Err, state.LevelBad)
		}
		m.markDirty()
		return m, nil

	case eventsMsg:
		var cmds []tea.Cmd
		cmds = append(cmds, waitEvents(m.events))
		for _, e := range msg.events {
			m.st.ApplyEvent(e)
		}
		m.rebuildRows()
		m.syncTerm()
		m.syncPrograms()
		m.markDirty()
		cmds = append(cmds, m.titleCmd())
		return m, tea.Batch(cmds...)

	case subStatusMsg:
		m.st.Live = msg.st.Live
		if msg.st.Live {
			m.st.Log(state.LevelGood, "live events subscribed", "", "")
			// Events start live (never replayed): snapshot after subscribing.
			m.refreshing = true
			m.markDirty()
			return m, tea.Batch(waitSubStatus(m.subStatus), m.refreshCmd())
		}
		if msg.st.Err != nil && m.st.Connected {
			m.st.Log(state.LevelWarn, "events dropped: "+msg.st.Err.Error(), "", "")
		}
		m.markDirty()
		return m, waitSubStatus(m.subStatus)

	case subClosedMsg:
		m.st.Live = false
		m.st.Log(state.LevelBad, "event subscription closed", "", "")
		return m, nil

	case termMsg:
		return m, nil

	case gitMsg:
		m.gitBusy = false
		m.gitAt = m.now
		if msg.dir != m.gitDir {
			return m, nil
		}
		m.gitInfo, m.gitErr = msg.info, msg.err
		return m, nil

	case artMsg:
		m.artBusy = false
		if msg.err != nil {
			return m, nil
		}
		m.artRev[msg.pane] = msg.rev
		ps := m.st.Find(msg.pane)
		ws, agent := "", ""
		if ps != nil {
			ws, agent = ps.WorkspaceID, ps.Program()
		}
		for _, a := range m.arts.Scan(msg.text, msg.pane, ws, agent) {
			m.st.Log(state.LevelGood, m.st.WorkspaceLabel(ws)+" › artifact "+artifactTitle(a), msg.pane, ws)
		}
		return m, nil

	case herdrWindowMsg:
		m.herdrBusy = false
		if msg.opened || (msg.err != nil && msg.pid == 0) {
			m.herdrOpenedAt = time.Now()
		}
		if msg.err != nil {
			m.flashMsg("herdr window: "+msg.err.Error(), state.LevelBad)
			m.st.Log(state.LevelBad, "herdr window: "+msg.err.Error(), "", "")
			return m, nil
		}
		m.herdrPID = msg.pid
		switch {
		case msg.opened:
			m.st.Log(state.LevelGood, fmt.Sprintf("opened a herdr window (pid %d)", msg.pid), "", "")
			m.flashMsg("herdr window opened", state.LevelGood)
		case msg.pid != 0:
			m.st.Log(state.LevelInfo, fmt.Sprintf("herdr window found (pid %d)", msg.pid), "", "")
		}
		m.markDirty()
		return m, nil

	case outputMsg:
		m.outputBusy = false
		if msg.err != nil {
			m.flashMsg("read failed: "+msg.err.Error(), state.LevelBad)
			return m, nil
		}
		m.outputPane = msg.pane
		lines := resetLines(trimTrailingBlank(splitLines(sanitizeANSI(msg.text))))
		for i, l := range lines {
			lines[i] = truncate(l, m.outputVP.Width)
		}
		m.outputVP.SetContent(joinLines(lines))
		m.outputVP.GotoBottom()
		return m, nil

	case actionMsg:
		var cmds []tea.Cmd
		wsOf := ""
		if ps := m.st.Find(msg.target); ps != nil {
			wsOf = ps.WorkspaceID
		}
		if msg.err != nil {
			m.flashMsg(msg.what+" failed: "+msg.err.Error(), state.LevelBad)
			m.st.Log(state.LevelBad, msg.what+" failed for "+m.whereOf(msg.target)+": "+msg.err.Error(), msg.target, wsOf)
		} else {
			m.flashMsg(msg.what+" → "+m.nameOf(msg.target), msg.level)
			m.st.Log(msg.level, msg.what+" → "+m.whereOf(msg.target), msg.target, wsOf)
			if msg.what == "prompt" {
				m.st.AddInbox(state.InboxItem{Source: "sidecar", Target: msg.target, Count: 0, OK: true, Preview: m.lastPrompt})
			}
		}
		if msg.refresh {
			cmds = append(cmds, m.refreshCmd())
		}
		m.markDirty()
		return m, tea.Batch(cmds...)

	case agentStartedMsg:
		m.serverBusy = false
		if msg.autoRoot != "" {
			m.autoWSBusy = false
		}
		if msg.err != nil {
			what := "start agent failed: "
			if msg.autoRoot != "" {
				what = "workspace for " + filepath.Base(msg.autoRoot) + ": "
			}
			m.flashMsg(what+msg.err.Error(), state.LevelBad)
			m.st.Log(state.LevelBad, what+msg.err.Error(), msg.pane, "")
			return m, m.refreshCmd()
		}
		if msg.autoRoot != "" {
			m.flashMsg("workspace "+filepath.Base(msg.autoRoot)+" ready · "+msg.name, state.LevelGood)
			m.st.Log(state.LevelGood, "created workspace "+filepath.Base(msg.autoRoot)+" for nvim · started "+msg.name, msg.pane, msg.autoLabel)
		} else {
			m.flashMsg("started "+msg.name+" in "+msg.pane, state.LevelGood)
			m.st.Log(state.LevelGood, "started "+msg.name+" in "+m.whereOf(msg.pane), msg.pane, "")
		}
		m.pendingSelect = msg.pane
		m.refreshing = true
		return m, m.refreshCmd()

	case serverUpMsg:
		m.serverBusy = false
		if msg.err != nil {
			m.flashMsg("server start failed: "+msg.err.Error(), state.LevelBad)
			return m, nil
		}
		m.flashMsg("herdr server started", state.LevelGood)
		m.refreshing = true
		return m, m.refreshCmd()

	case execDoneMsg:
		m.inExec = false
		m.refreshing = true
		what := "herdr"
		if msg.kind == "attach" {
			what = m.whereOf(msg.target)
		}
		if msg.err != nil {
			m.st.Log(state.LevelWarn, "back from "+what+" ("+msg.err.Error()+")", msg.target, "")
		} else {
			m.st.Log(state.LevelInfo, "back from "+what, msg.target, "")
		}
		m.markDirty()
		m.lastTitle = ""
		return m, m.refreshCmd()

	case presenceMsg:
		return m, m.handlePresence(msg)

	case presenceErrMsg:
		m.st.Log(state.LevelBad, "presence socket: "+msg.err.Error(), "", "")
		m.flashMsg("presence: "+msg.err.Error(), state.LevelBad)
		return m, nil

	case tea.MouseMsg:
		return m, m.handleMouse(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// titleCmd keeps the terminal title in step with what needs attention, so a
// Ghostty tab or window title shows it even when the sidecar is not in front.
func (m *Model) titleCmd() tea.Cmd {
	if m.inExec {
		return nil
	}
	title := "sidecar"
	c := m.st.Counts()
	if n := c[herdr.StatusBlocked]; n > 0 {
		title = fmt.Sprintf("◉ %d needs you · sidecar", n)
	} else if n := c[herdr.StatusWorking]; n > 0 {
		title = fmt.Sprintf("● %d working · sidecar", n)
	}
	if title == m.lastTitle {
		return nil
	}
	m.lastTitle = title
	return tea.SetWindowTitle(title)
}

func (m *Model) lastSnapshotAt() time.Time { return m.snapAt }

func (m *Model) nameOf(target string) string {
	if ps := m.st.Find(target); ps != nil {
		return ps.DisplayName()
	}
	if target == "" {
		return "herdr"
	}
	return target
}

// whereOf names a target with its workspace ("acta › planner"); workspace ids
// resolve to their label.
func (m *Model) whereOf(target string) string {
	if ps := m.st.Find(target); ps != nil {
		return m.st.WorkspaceLabel(ps.WorkspaceID) + " › " + ps.DisplayName()
	}
	if _, ok := m.st.Workspace(target); ok {
		return m.st.WorkspaceLabel(target)
	}
	return m.nameOf(target)
}

// ── Presence ─────────────────────────────────────────────────────────────────

func (m *Model) handlePresence(pm presenceMsg) tea.Cmd {
	msg := pm.msg
	k := pm.conn
	var cmds []tea.Cmd
	switch msg.Type {
	case "state?":
		_ = k.Send(presence.Message{Type: "state", State: m.summary(), Ref: msg.ID})
	case "herdr":
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
		cmds = append(cmds, m.herdrWindowCmd(true))
	case "quit":
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
		m.st.Log(state.LevelNvim, "quit requested by "+nz(k.Client, "client"), "", "")
		cmds = append(cmds, tea.Quit)
	case "refresh":
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
		m.refreshing = true
		cmds = append(cmds, m.refreshCmd())
	case "reload":
		m.reloadConfig()
		m.rebuildRows()
		m.syncTerm()
		m.syncPrograms()
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
	case "hello":
		m.nvimConns = m.srvClients("nvim")
		m.st.Log(state.LevelNvim, fmt.Sprintf("%s connected (pid %d)", nz(msg.Client, "client"), msg.PID), "", "")
		if msg.Client == "nvim" {
			if msg.Kind != "" {
				m.nvimKind = msg.Kind
			}
			v := m.st.Nvim
			v.Connected = true
			v.Clients = m.nvimConns
			v.PID = msg.PID
			if v.Since.IsZero() {
				v.Since = m.now
			}
			if msg.Cwd != "" {
				v.Cwd = msg.Cwd
			}
			if msg.Root != "" {
				v.Root = msg.Root
			}
			m.st.SetNvim(v)
			cmds = append(cmds, m.afterNvimView())
		}
		_ = k.Send(presence.Message{Type: "welcome", PID: os.Getpid(), Session: m.cfg.Session, Version: m.cfg.Version, Ref: msg.ID})
		_ = k.Send(presence.Message{Type: "state", State: m.summary()})
	case "bye":
		m.nvimConns = m.srvClients("nvim")
		if msg.Client != "" {
			m.st.Log(state.LevelNvim, fmt.Sprintf("%s disconnected", msg.Client), "", "")
		}
		if msg.Client == "nvim" && m.nvimConns == 0 {
			v := m.st.Nvim
			v.Connected = false
			v.Clients = 0
			m.st.SetNvim(v)
		}
	case "view", "sent", "send", "attach", "select", "focus":
		if !m.nvimOn() {
			_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID, Error: "neoherdr extension not installed (sidecar install neoherdr)"})
			if msg.Type == "send" {
				_ = k.Send(presence.Message{Type: "sent_result", Ref: msg.ID, OK: boolp(false), Error: "neoherdr extension not installed"})
			}
			break
		}
		cmds = append(cmds, m.handleNvimMessage(k, msg)...)
	}
	m.rebuildRows()
	m.markDirty()
	return tea.Batch(cmds...)
}

// handleNvimMessage handles the neoherdr extension's messages from Neovim.
func (m *Model) handleNvimMessage(k *presence.Conn, msg presence.Message) []tea.Cmd {
	var cmds []tea.Cmd
	switch msg.Type {
	case "view":
		v := m.st.Nvim
		v.Connected = true
		v.Clients = max(1, m.srvClients("nvim"))
		if msg.PID != 0 {
			v.PID = msg.PID
		}
		v.Cwd, v.Root, v.File, v.Line, v.Project = msg.Cwd, msg.Root, msg.File, msg.Line, msg.Project
		m.st.SetNvim(v)
		cmds = append(cmds, m.afterNvimView())
	case "sent":
		ok := msg.OK == nil || *msg.OK
		it := state.InboxItem{
			Source: nz(msg.Client, "nvim"), Target: msg.Target, TargetName: msg.TargetName,
			Count: msg.Count, Preview: msg.Preview, OK: ok, Err: msg.Error,
		}
		for _, c := range msg.Comments {
			it.Comments = append(it.Comments, state.Comment{File: c.File, S: c.S, E: c.E, Note: c.Note})
		}
		if it.Count == 0 {
			it.Count = len(it.Comments)
		}
		m.st.AddInbox(it)
		if ok {
			m.flashMsg(fmt.Sprintf("%d comment(s) from nvim → %s", it.Count, m.nameOf(it.Target)), state.LevelNvim)
		} else {
			m.flashMsg("nvim send failed: "+msg.Error, state.LevelBad)
		}
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
	case "send":
		// Fire a prompt on behalf of the client, then report back.
		target, text := msg.Target, msg.Text
		if target == "" || text == "" {
			_ = k.Send(presence.Message{Type: "sent_result", Ref: msg.ID, OK: boolp(false), Error: "target and text are required"})
			break
		}
		it := state.InboxItem{Source: nz(msg.Client, "cli"), Target: target, Count: msg.Count, Preview: msg.Preview}
		for _, c := range msg.Comments {
			it.Comments = append(it.Comments, state.Comment{File: c.File, S: c.S, E: c.E, Note: c.Note})
		}
		if it.Count == 0 {
			it.Count = max(1, len(it.Comments))
		}
		if it.Preview == "" {
			it.Preview = truncate(strings.SplitN(text, "\n", 2)[0], 80)
		}
		c := m.client
		id := msg.ID
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := contextTimeout(8 * time.Second)
			defer cancel()
			err := c.Prompt(ctx, target, text, nil)
			res := presence.Message{Type: "sent_result", Ref: id, OK: boolp(err == nil)}
			if err != nil {
				res.Error = err.Error()
			}
			_ = k.Send(res)
			it.OK = err == nil
			if err != nil {
				it.Err = err.Error()
			}
			return inboxMsg{item: it}
		})
	case "attach":
		// Show the agent in the herdr window and bring that window forward.
		if !m.selectPane(msg.Target) {
			_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID, Error: "no such agent: " + msg.Target})
			break
		}
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
		if p := m.cursorPane(); p != nil {
			cmds = append(cmds, m.steerCmd(p), m.herdrWindowCmd(true))
		}
	case "select":
		m.selectPane(msg.Target)
		_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID})
	case "focus":
		ws := msg.Target
		if ws == "" && (msg.Cwd != "" || msg.Root != "") {
			ws, _ = m.st.WorkspaceForDir(msg.Root, msg.Cwd)
		}
		if ws != "" {
			cmds = append(cmds, m.syncCwdCmd(ws))
			_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID, Target: ws})
		} else {
			_ = k.Send(presence.Message{Type: "ack", Ref: msg.ID, Error: "no workspace matches"})
		}
	}
	return cmds
}

type inboxMsg struct{ item state.InboxItem }

// cursorPaneID is the pane under the cursor, or "".
func (m *Model) cursorPaneID() string {
	if p := m.cursorPane(); p != nil {
		return p.PaneID
	}
	return ""
}

func (m *Model) srvClients(kind string) int {
	if m.srv == nil {
		return 0
	}
	return m.srv.Clients(kind)
}

// afterNvimView pins Neovim's workspace, moves the cursor there when it
// changed, and syncs herdr's focus per the cwd-sync mode.
func (m *Model) afterNvimView() tea.Cmd {
	ws := m.st.Nvim.Workspace
	if ws == "" {
		return m.maybeAutoWorkspace()
	}
	changed := m.st.Pinned != ws
	m.st.Pinned = ws
	m.rebuildRows()
	if !changed {
		return nil
	}
	// Follow Neovim into that workspace; herdr's window follows via cwd-sync.
	m.cursorToWorkspace(ws)
	var cmds []tea.Cmd
	if m.lastSync != ws && m.st.FocusedWorkspaceID != ws {
		m.lastSync = ws
		cmds = append(cmds, m.syncCwdCmd(ws))
	}
	return tea.Batch(cmds...)
}

// maybeAutoWorkspace creates a workspace + agent for the git project Neovim
// is in when no workspace matches it. Once per root; failures are not
// retried for ten minutes.
func (m *Model) maybeAutoWorkspace() tea.Cmd {
	if !m.cfg.AutoWorkspace || !m.st.Connected || m.autoWSBusy || !m.st.Nvim.Connected {
		return nil
	}
	root := m.st.Nvim.Root
	if root == "" || root == "/" {
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil && (root == home || !strings.HasPrefix(root, home+"/")) {
		return nil // only projects under $HOME, never $HOME itself
	}
	if strings.Count(strings.Trim(root, "/"), "/") < 2 {
		return nil // too shallow to be a project (~/x)
	}
	if last, ok := m.autoWSAt[root]; ok && m.now.Sub(last) < 10*time.Minute {
		return nil
	}
	kind := m.nvimKind
	if kind == "" {
		kind = m.cfg.AgentKind
	}
	m.autoWSAt[root] = m.now
	m.autoWSBusy = true
	label := filepath.Base(root)
	m.flashMsg("creating workspace "+label+" with "+kind+"…", state.LevelNvim)
	m.st.Log(state.LevelNvim, "nvim opened "+label+" — creating a workspace and starting "+kind, "", "")
	return m.autoWorkspaceCmd(root, kind, m.uniqueName(kind))
}

func (m *Model) pushSummary() {
	if m.srv == nil {
		return
	}
	m.srv.Broadcast(presence.Message{Type: "state", State: m.summary()})
}

// ── Keys ─────────────────────────────────────────────────────────────────────

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.mode == modeList && (m.panel == panelTerm || m.panel == panelProgram) {
		return m.keyTerm(msg)
	}
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.mode {
	case modeFilter:
		return m.keyFilter(msg)
	case modePrompt:
		return m.keyPrompt(msg)
	case modeKeys, modeRename, modeNewWorkspace, modeNewChatName:
		return m.keyInput(msg)
	case modeConfirmClose:
		return m.keyConfirm(msg)
	case modeNewChatKind:
		return m.keyKindPicker(msg)
	case modeOutput:
		return m.keyOutput(msg)
	case modeHelp, modeInboxItem:
		switch key {
		case "q", "esc", "?", "enter":
			m.mode = modeList
		}
		return m, nil
	}
	return m.keyList(msg)
}

func (m *Model) keyList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if !m.herdrOn() {
		switch key {
		case "H", "A", "S", "R", "n", "w", "N", "f", "p", "a", "y", "e", "r", "c", "x", "]", "[", "enter", "j", "k", "g", "G", "/":
			m.flashMsg("herdr extension not installed — sidecar install herdr", state.LevelWarn)
			return m, nil
		}
	}
	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = modeHelp
		return m, nil
	case "tab":
		m.cyclePanel(1)
		return m, nil
	case "shift+tab":
		m.cyclePanel(-1)
		return m, nil
	case "ctrl+r":
		m.reloadConfig()
		return m, nil
	case "i":
		m.panel = panelInbox
		return m, nil
	case "L":
		m.panel = panelActivity
		return m, nil
	case "b":
		m.panel = panelArtifacts
		return m, nil
	case "t":
		if m.terms == nil {
			m.flashMsg("shell panel is off (--no-shell)", state.LevelWarn)
			return m, nil
		}
		if !m.geom.has("shell") {
			m.flashMsg("the shell panel is hidden in this layout", state.LevelWarn)
			return m, nil
		}
		if s := m.terms.Get(m.termKey); s != nil && s.Exited() {
			m.terms.Drop(m.termKey)
			m.termKey = ""
		}
		m.syncTerm()
		if m.termKey == "" {
			m.flashMsg("no workspace to open a shell in", state.LevelWarn)
			return m, nil
		}
		m.panel = panelTerm
		return m, nil
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.rebuildRows()
			return m, nil
		}
		m.panel = panelList
		return m, nil
	case "/":
		m.mode = modeFilter
		m.panel = panelList
		m.input.SetValue(m.filter)
		m.input.Placeholder = "filter agents"
		m.input.Focus()
		return m, nil
	case "R":
		m.refreshing = true
		m.flashMsg("refreshing", state.LevelInfo)
		return m, m.refreshCmd()
	case "S":
		if m.st.Connected {
			m.flashMsg("server already running", state.LevelInfo)
			return m, nil
		}
		if m.serverBusy {
			return m, nil
		}
		m.serverBusy = true
		m.flashMsg("starting herdr server…", state.LevelInfo)
		return m, m.startServerCmd()
	case "s":
		m.showShells = !m.showShells
		m.rebuildRows()
		return m, nil
	case "z":
		m.dense = !m.dense
		return m, nil
	case "H":
		return m, m.herdrWindowCmd(true)
	case "w":
		m.mode = modeNewWorkspace
		m.input.SetValue("")
		m.input.Placeholder = "~/path/to/project"
		m.input.Focus()
		return m, nil
	}
	// Panel-scoped movement.
	switch m.panel {
	case panelInbox:
		return m.keyInbox(msg)
	case panelArtifacts:
		return m.keyArtifacts(msg)
	case panelActivity:
		return m.keyActivity(msg)
	}
	// List panel.
	switch key {
	case "j", "down":
		m.moveCursor(1)
		return m, nil
	case "k", "up":
		m.moveCursor(-1)
		return m, nil
	case "g", "home":
		m.cursor = 0
		return m, nil
	case "G", "end":
		m.cursor = len(m.rows) - 1
		m.clampCursor()
		return m, nil
	case "ctrl+d", "pgdown":
		m.moveCursor(6)
		return m, nil
	case "ctrl+u", "pgup":
		m.moveCursor(-6)
		return m, nil
	case "]":
		m.jumpWorkspace(1)
		return m, nil
	case "[":
		m.jumpWorkspace(-1)
		return m, nil
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		n := int(key[0] - '0')
		count := 0
		for i, r := range m.rows {
			if r.kind == rowWorkspace {
				count++
				if count == n {
					m.cursor = i
					m.cursorToWorkspace(r.ws.WorkspaceID)
					return m, nil
				}
			}
		}
		return m, nil
	case "h", "left":
		if r := m.selected(); r != nil {
			m.setCollapsed(r.ws.WorkspaceID, true)
		}
		return m, nil
	case "l", "right":
		if r := m.selected(); r != nil && r.kind == rowWorkspace && r.collapsed {
			m.setCollapsed(r.ws.WorkspaceID, false)
		}
		return m, nil
	case "enter":
		r := m.selected()
		if r == nil {
			return m, nil
		}
		if r.kind == rowWorkspace {
			m.toggleCollapse(r.ws.WorkspaceID)
			return m, nil
		}
		if !r.pane.IsAgent() {
			// A shell: offer to start an agent in it.
			m.pendingTarget = r.pane.PaneID
			m.pendingWS = r.pane.WorkspaceID
			m.pendingCwd = ""
			m.mode = modeNewChatKind
			m.kindIx = 0
			return m, nil
		}
		// Open the chat: show it in the herdr window and bring that window
		// to the front.
		return m, tea.Batch(m.steerCmd(r.pane), m.herdrWindowCmd(true))
	case "A":
		p := m.selectedPane()
		if p == nil || !p.IsAgent() {
			m.flashMsg("select an agent to attach to", state.LevelWarn)
			return m, nil
		}
		return m, m.startAttach(p)
	case "f":
		r := m.selected()
		if r == nil {
			return m, nil
		}
		if r.kind == rowWorkspace {
			return m, m.focusCmd("", r.ws.WorkspaceID)
		}
		return m, m.focusCmd(r.pane.PaneID, r.pane.WorkspaceID)
	case "p":
		p := m.selectedPane()
		if p == nil || !p.IsAgent() {
			m.flashMsg("select an agent to prompt", state.LevelWarn)
			return m, nil
		}
		m.pendingTarget = p.PaneID
		m.mode = modePrompt
		m.area.Reset()
		m.area.Placeholder = "message for " + p.DisplayName() + "  (enter sends · ctrl+j newline · esc cancels)"
		return m, m.area.Focus()
	case "a":
		p := m.selectedPane()
		if p == nil || !p.IsAgent() {
			m.flashMsg("select an agent to send keys to", state.LevelWarn)
			return m, nil
		}
		m.pendingTarget = p.PaneID
		m.mode = modeKeys
		m.input.SetValue("")
		m.input.Placeholder = "enter · esc · ctrl+c · y · n  (space-separated)"
		m.input.Focus()
		return m, nil
	case "y":
		if p := m.selectedPane(); p != nil && p.IsAgent() {
			return m, m.keysCmd(p.PaneID, []string{"enter"})
		}
		return m, nil
	case "e":
		if p := m.selectedPane(); p != nil && p.IsAgent() {
			return m, m.keysCmd(p.PaneID, []string{"esc"})
		}
		return m, nil
	case "r":
		p := m.selectedPane()
		if p == nil {
			return m, nil
		}
		m.mode = modeOutput
		m.outputBusy = true
		m.outputVP.SetContent(stDim.Render("reading " + p.DisplayName() + "…"))
		return m, m.readOutputCmd(p.PaneID)
	case "c":
		p := m.selectedPane()
		if p == nil || !p.IsAgent() {
			m.flashMsg("select an agent to rename", state.LevelWarn)
			return m, nil
		}
		m.pendingTarget = p.PaneID
		m.mode = modeRename
		m.input.SetValue(p.Name)
		m.input.Placeholder = "name ([a-z][a-z0-9_-]*), empty clears"
		m.input.Focus()
		return m, nil
	case "x":
		p := m.selectedPane()
		if p == nil {
			return m, nil
		}
		m.pendingTarget = p.PaneID
		m.mode = modeConfirmClose
		return m, nil
	case "n":
		r := m.selected()
		if r == nil {
			return m, nil
		}
		m.pendingWS = r.ws.WorkspaceID
		m.pendingTarget = ""
		m.pendingCwd = m.workspaceDir(r.ws.WorkspaceID)
		m.mode = modeNewChatKind
		m.kindIx = 0
		return m, nil
	case "N":
		if ws := m.st.Nvim.Workspace; ws != "" {
			m.cursorToWorkspace(ws)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) moveCursor(d int) {
	m.cursor += d
	m.clampCursor()
}

func (m *Model) jumpWorkspace(dir int) {
	if len(m.rows) == 0 {
		return
	}
	i := m.cursor
	for {
		i += dir
		if i < 0 || i >= len(m.rows) {
			return
		}
		if m.rows[i].kind == rowWorkspace {
			ws := m.rows[i].ws.WorkspaceID
			m.cursor = i
			if !m.rows[i].collapsed {
				m.cursorToWorkspace(ws)
			}
			return
		}
	}
}

// workspaceDir guesses a workspace's directory from its worktree or panes.
func (m *Model) workspaceDir(ws string) string {
	if w, ok := m.st.Workspace(ws); ok && w.Worktree != nil && w.Worktree.CheckoutPath != "" {
		return w.Worktree.CheckoutPath
	}
	for _, g := range m.st.Grouped() {
		if g.Workspace.WorkspaceID != ws {
			continue
		}
		for _, p := range g.Panes {
			if d := p.Dir(); d != "" {
				return d
			}
		}
	}
	return ""
}

func (m *Model) startAttach(p *state.PaneState) tea.Cmd {
	if m.inExec {
		return nil
	}
	m.inExec = true
	m.execKind, m.execTarget = "attach", p.PaneID
	m.st.Log(state.LevelInfo, "attached to "+m.whereOf(p.PaneID), p.PaneID, p.WorkspaceID)
	m.markDirty()
	m.pushSummary()
	return tea.Batch(tea.SetWindowTitle("herdr · "+p.DisplayName()), m.attachCmd(p.PaneID))
}

// herdrWindowCmd focuses the herdr window this sidecar knows about, opening
// one when none is running.
func (m *Model) herdrWindowCmd(focus bool) tea.Cmd {
	if m.herdrBusy {
		return nil
	}
	if m.herdrPID != 0 && !launch.Alive(m.herdrPID) {
		m.herdrPID = 0
	}
	if m.herdrPID == 0 {
		if pid := launch.FindHerdrClient(m.client.Bin, m.client.Session); pid != 0 {
			m.herdrPID = pid
		}
	}
	if m.herdrPID != 0 {
		if !focus {
			return nil
		}
		return m.focusHerdrCmd(m.herdrPID)
	}
	if !m.st.Connected {
		m.flashMsg("herdr server is down (S to start it)", state.LevelWarn)
		return nil
	}
	// A window launched moments ago may still be starting its login shell:
	// never stack a second one on top of it.
	if !m.herdrOpenedAt.IsZero() && time.Since(m.herdrOpenedAt) < 20*time.Second {
		m.flashMsg("herdr window is still starting…", state.LevelInfo)
		return nil
	}
	m.herdrOpenedAt = time.Now()
	m.herdrBusy = true
	m.flashMsg("opening a herdr window…", state.LevelInfo)
	return m.openHerdrCmd()
}

func (m *Model) startHerdr() tea.Cmd {
	if m.inExec {
		return nil
	}
	if !m.st.Connected {
		m.flashMsg("herdr server is down (S to start it)", state.LevelWarn)
		return nil
	}
	m.inExec = true
	m.execKind, m.execTarget = "herdr", ""
	m.st.Log(state.LevelInfo, "handed off to herdr", "", "")
	m.markDirty()
	m.pushSummary()
	return tea.Batch(tea.SetWindowTitle("herdr"), m.herdrCmd())
}

func (m *Model) keyFilter(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.filter = ""
		m.mode = modeList
		m.input.Blur()
		m.rebuildRows()
		return m, nil
	case "enter":
		m.mode = modeList
		m.input.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.filter = m.input.Value()
	m.rebuildRows()
	return m, cmd
}

func (m *Model) keyPrompt(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeList
		m.area.Blur()
		return m, nil
	case "ctrl+j":
		m.area.InsertRune('\n')
		return m, nil
	case "enter":
		text := strings.TrimSpace(m.area.Value())
		if text == "" {
			return m, nil
		}
		m.mode = modeList
		m.area.Blur()
		m.lastPrompt = truncate(strings.SplitN(text, "\n", 2)[0], 80)
		return m, m.promptCmd(m.pendingTarget, text)
	}
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	return m, cmd
}

func (m *Model) keyInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeList
		m.input.Blur()
		return m, nil
	case "enter":
		val := strings.TrimSpace(m.input.Value())
		mode := m.mode
		m.mode = modeList
		m.input.Blur()
		switch mode {
		case modeKeys:
			keys := strings.Fields(val)
			if len(keys) == 0 {
				keys = []string{"enter"}
			}
			return m, m.keysCmd(m.pendingTarget, keys)
		case modeRename:
			return m, m.renameCmd(m.pendingTarget, val)
		case modeNewWorkspace:
			if val == "" {
				return m, nil
			}
			dir := expandHome(val)
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				m.flashMsg("not a directory: "+dir, state.LevelBad)
				return m, nil
			}
			m.pendingCwd = dir
			m.pendingWS = ""
			m.pendingTarget = ""
			m.mode = modeNewChatKind
			m.kindIx = 0
			return m, nil
		case modeNewChatName:
			name := val
			if name == "" {
				name = m.uniqueName(m.pendingKind)
			}
			m.serverBusy = true
			m.flashMsg("starting "+m.pendingKind+" as "+name+"…", state.LevelInfo)
			switch {
			case m.pendingTarget != "":
				return m, m.startAgentCmd(m.pendingTarget, m.pendingKind, name)
			case m.pendingWS != "":
				return m, m.newChatCmd(m.pendingWS, m.pendingCwd, m.pendingKind, name)
			default:
				return m, m.newWorkspaceCmd(m.pendingCwd, m.pendingKind, name)
			}
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *Model) keyConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		m.mode = modeList
		return m, m.closeCmd(m.pendingTarget)
	case "n", "N", "esc", "q":
		m.mode = modeList
	}
	return m, nil
}

func (m *Model) keyKindPicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.mode = modeList
	case "j", "down":
		if m.kindIx < len(m.kinds)-1 {
			m.kindIx++
		}
	case "k", "up":
		if m.kindIx > 0 {
			m.kindIx--
		}
	case "enter":
		m.pendingKind = m.kinds[m.kindIx]
		m.mode = modeNewChatName
		m.input.SetValue("")
		m.input.Placeholder = m.uniqueName(m.pendingKind)
		m.input.Focus()
	}
	return m, nil
}

func (m *Model) keyOutput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc":
		m.mode = modeList
		return m, nil
	case "r":
		if p := m.selectedPane(); p != nil && !m.outputBusy {
			m.outputBusy = true
			return m, m.readOutputCmd(p.PaneID)
		}
		return m, nil
	case "j", "down":
		m.outputVP.LineDown(1)
	case "k", "up":
		m.outputVP.LineUp(1)
	case "ctrl+d", "pgdown", " ":
		m.outputVP.HalfViewDown()
	case "ctrl+u", "pgup":
		m.outputVP.HalfViewUp()
	case "g":
		m.outputVP.GotoTop()
	case "G":
		m.outputVP.GotoBottom()
	}
	return m, nil
}

// keyTerm forwards keys to the shell; ctrl+\ (or ctrl+]) returns to the herd.
func (m *Model) keyTerm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	sess, id := m.focusedSession()
	switch msg.String() {
	case "ctrl+\\", "ctrl+]":
		m.panel = panelList
		return m, nil
	case "shift+up", "shift+pgup":
		if sess != nil {
			n := 3
			if msg.String() == "shift+pgup" {
				n = max(3, m.geom.innerH(id))
			}
			sess.Scroll(n)
		}
		return m, nil
	case "shift+down", "shift+pgdown":
		if sess != nil {
			n := 3
			if msg.String() == "shift+pgdown" {
				n = max(3, m.geom.innerH(id))
			}
			sess.Scroll(-n)
		}
		return m, nil
	}
	if sess == nil || sess.Exited() {
		if m.panel == panelProgram {
			// An exited (or failed) program: enter starts it again.
			if msg.String() == "enter" {
				m.restartProgram(id)
			}
			return m, nil
		}
		m.panel = panelList
		return m, nil
	}
	// Typing returns to the live screen and drops any selection highlight.
	sess.ScrollTo(0)
	m.termSel, m.termSelActive = nil, false
	if b, ok := term.Encode(msg); ok {
		if err := sess.Write(b); err != nil {
			m.flashMsg(id+": "+err.Error(), state.LevelBad)
		}
	}
	return m, nil
}

func (m *Model) keyArtifacts(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := m.arts.Len()
	switch msg.String() {
	case "j", "down":
		if m.artCursor < n-1 {
			m.artCursor++
		}
	case "k", "up":
		if m.artCursor > 0 {
			m.artCursor--
		}
	case "g":
		m.artCursor = 0
	case "G":
		m.artCursor = max(0, n-1)
	case "enter":
		list := m.arts.List()
		if m.artCursor < len(list) {
			return m, openURLCmd(list[m.artCursor].URL)
		}
	case "o":
		list := m.arts.List()
		if m.artCursor < len(list) && m.selectPane(list[m.artCursor].PaneID) {
			m.panel = panelList
		}
	}
	return m, nil
}

func (m *Model) keyInbox(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := len(m.st.Inbox)
	switch msg.String() {
	case "j", "down":
		if m.inboxCursor < n-1 {
			m.inboxCursor++
		}
	case "k", "up":
		if m.inboxCursor > 0 {
			m.inboxCursor--
		}
	case "g":
		m.inboxCursor = 0
	case "G":
		m.inboxCursor = max(0, n-1)
	case "enter":
		if it := m.inboxAt(m.inboxCursor); it != nil {
			m.mode = modeInboxItem
		}
	case "o":
		if it := m.inboxAt(m.inboxCursor); it != nil && m.selectPane(it.Target) {
			m.panel = panelList
		}
	}
	return m, nil
}

// inboxAt returns the i-th newest inbox item.
func (m *Model) inboxAt(i int) *state.InboxItem {
	n := len(m.st.Inbox)
	if i < 0 || i >= n {
		return nil
	}
	return &m.st.Inbox[n-1-i]
}

func (m *Model) keyActivity(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	maxOff := max(0, len(m.st.Activity)-m.geom.innerH("activity"))
	switch msg.String() {
	case "j", "down":
		if m.actOffset > 0 {
			m.actOffset--
		}
	case "k", "up":
		if m.actOffset < maxOff {
			m.actOffset++
		}
	case "g":
		m.actOffset = maxOff
	case "G":
		m.actOffset = 0
	}
	return m, nil
}

// ── Mouse ────────────────────────────────────────────────────────────────────

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if m.mode != modeList {
		if m.mode == modeOutput {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				m.outputVP.LineUp(3)
			case tea.MouseButtonWheelDown:
				m.outputVP.LineDown(3)
			}
		}
		return nil
	}
	hit := m.geom.at(msg.X, msg.Y)
	inList, inInbox, inArt, inTerm, inAct := hit == "herdr.list", hit == "neoherdr.inbox", hit == "herdr.artifacts", hit == "shell", hit == "activity"
	list, _ := m.geom.rect("herdr.list")
	inbox, _ := m.geom.rect("neoherdr.inbox")
	art, _ := m.geom.rect("herdr.artifacts")
	act, _ := m.geom.rect("activity")
	if cmd, handled := m.termMouse(msg, inTerm); handled {
		return cmd
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		switch {
		case inList:
			m.moveCursor(-1)
		case inInbox:
			if m.inboxCursor > 0 {
				m.inboxCursor--
			}
		case inArt:
			if m.artCursor > 0 {
				m.artCursor--
			}
		case inAct:
			if m.actOffset < max(0, len(m.st.Activity)-act.H) {
				m.actOffset++
			}
		}
	case tea.MouseButtonWheelDown:
		switch {
		case inList:
			m.moveCursor(1)
		case inInbox:
			if m.inboxCursor < len(m.st.Inbox)-1 {
				m.inboxCursor++
			}
		case inArt:
			if m.artCursor < m.arts.Len()-1 {
				m.artCursor++
			}
		case inAct:
			if m.actOffset > 0 {
				m.actOffset--
			}
		}
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return nil
		}
		switch {
		case inList:
			m.panel = panelList
			line := msg.Y - list.Y + m.listOffset
			for i := len(m.rowStart) - 1; i >= 0; i-- {
				if line >= m.rowStart[i] {
					m.cursor = i
					break
				}
			}
			m.clampCursor()
			r := m.selected()
			if r == nil {
				return nil
			}
			if r.kind == rowWorkspace {
				if msg.X < list.X+3 {
					m.toggleCollapse(r.ws.WorkspaceID)
				}
				return nil
			}
			// A click on a chat opens it like enter does: show it in the herdr
			// window and bring that window to the front.
			if r.pane.IsAgent() {
				return tea.Batch(m.steerCmd(r.pane), m.herdrWindowCmd(true))
			}
			return nil
		case inInbox:
			m.panel = panelInbox
			i := msg.Y - inbox.Y
			if i >= 0 && i < len(m.st.Inbox) {
				m.inboxCursor = i
			}
		case inArt:
			m.panel = panelArtifacts
			i := msg.Y - art.Y
			list := m.arts.List()
			if i >= 0 && i < len(list) {
				m.artCursor = i
				return openURLCmd(list[i].URL)
			}
		case inTerm:
			if m.terms != nil {
				m.syncTerm()
				if m.termKey != "" {
					m.panel = panelTerm
				}
			}
		case inAct:
			m.panel = panelActivity
		}
	}
	return nil
}

// termMouse handles the shell panel's mouse: wheel scrolls history, a left
// drag selects text and copies it (cleaned) to the clipboard on release.
func (m *Model) termMouse(msg tea.MouseMsg, inTerm bool) (tea.Cmd, bool) {
	// Which terminal-backed panel (shell or program) is under the mouse?
	hit := m.geom.at(msg.X, msg.Y)
	var hitSess *term.Session
	switch {
	case hit == "shell" && m.terms != nil:
		hitSess = m.terms.Get(m.termKey)
	case m.isProgram(hit):
		hitSess = m.programSession(hit)
	}
	// A drag in progress keeps talking to the focused session.
	focSess, focID := m.focusedSession()
	if m.termSelActive && focSess != nil {
		hit, hitSess = focID, focSess
	}
	if hitSess == nil {
		if m.isProgram(hit) && msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			m.setFocus(focusTarget{panel: panelProgram, id: hit})
			return nil, true
		}
		return nil, false
	}
	sess := hitSess
	tr, _ := m.geom.rect(hit)
	cell := func() term.Point {
		x := min(max(msg.X-tr.X, 0), max(tr.W-1, 0))
		y := min(max(msg.Y-tr.Y, 0), max(tr.H-1, 0))
		return term.Point{X: x, Line: sess.AbsLine(y)}
	}
	switch {
	case msg.Button == tea.MouseButtonWheelUp:
		sess.Scroll(3)
		return nil, true
	case msg.Button == tea.MouseButtonWheelDown:
		sess.Scroll(-3)
		return nil, true
	case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
		if hit == "shell" {
			m.setFocus(focusTarget{panel: panelTerm, id: "shell"})
		} else {
			m.setFocus(focusTarget{panel: panelProgram, id: hit})
		}
		p := cell()
		m.termSel = &term.Selection{A: p, B: p}
		m.termSelActive = true
		return nil, true
	case m.termSelActive && msg.Action == tea.MouseActionMotion:
		m.termSel.B = cell()
		return nil, true
	case m.termSelActive && msg.Action == tea.MouseActionRelease:
		m.termSelActive = false
		m.termSel.B = cell()
		if m.termSel.Empty() {
			m.termSel = nil
			return nil, true
		}
		text := term.CleanSelection(sess.Extract(*m.termSel))
		m.termSelUntil = time.Now().Add(1500 * time.Millisecond)
		if text == "" {
			m.termSel = nil
			return nil, true
		}
		if err := copyClipboard(text); err != nil {
			m.flashMsg("copy failed: "+err.Error(), state.LevelBad)
			return nil, true
		}
		lines := strings.Count(text, "\n") + 1
		if lines == 1 {
			m.flashMsg(fmt.Sprintf("copied %d chars", len([]rune(text))), state.LevelGood)
		} else {
			m.flashMsg(fmt.Sprintf("copied %d lines", lines), state.LevelGood)
		}
		return nil, true
	}
	return nil, false
}

// ── helpers ──────────────────────────────────────────────────────────────────

func (m *Model) uniqueName(kind string) string {
	taken := map[string]bool{}
	for _, p := range m.st.Agents() {
		if p.Name != "" {
			taken[p.Name] = true
		}
	}
	base := sanitizeName(kind)
	if !taken[base] {
		return base
	}
	for i := 2; i < 1000; i++ {
		n := fmt.Sprintf("%s-%d", base, i)
		if !taken[n] {
			return n
		}
	}
	return base
}

func sanitizeName(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "agent-" + out
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

func nz(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func boolp(b bool) *bool { return &b }
