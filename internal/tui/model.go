// Package tui is the sidecar's Bubble Tea front-end: a management console
// for a herdr session that lives in its own terminal window. Agents are never
// rendered here; Enter hands the terminal to herdr's own attach client and
// takes it back on detach.
package tui

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jamescalam/sidecar/internal/artifacts"
	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/gitinfo"
	"github.com/jamescalam/sidecar/internal/herdr"
	"github.com/jamescalam/sidecar/internal/launch"
	"github.com/jamescalam/sidecar/internal/layout"
	"github.com/jamescalam/sidecar/internal/presence"
	"github.com/jamescalam/sidecar/internal/state"
	"github.com/jamescalam/sidecar/internal/term"
)

// Mode is the input mode (which overlay, if any, owns the keyboard).
type Mode int

const (
	modeList Mode = iota
	modeFilter
	modePrompt
	modeKeys
	modeRename
	modeConfirmClose
	modeNewChatKind
	modeNewChatName
	modeNewWorkspace
	modeOutput
	modeHelp
	modeInboxItem
)

// Panel is one of the focusable regions.
type Panel int

const (
	panelList Panel = iota
	panelInbox
	panelArtifacts
	panelActivity
	panelTerm
	panelProgram // a user program panel; progID says which
	panelCount
)

type rowKind int

const (
	rowWorkspace rowKind = iota
	rowPane
)

// row is one entry of the flattened herd list.
type row struct {
	kind      rowKind
	ws        herdr.Workspace
	pinned    bool
	collapsed bool
	agents    int
	counts    map[herdr.AgentStatus]int
	pane      *state.PaneState
}

// Config is everything the CLI decides for the TUI.
type Config struct {
	Session    string
	Socket     string
	HerdrBin   string
	CwdSync    string // focus | reorder | both | off
	Presence   bool
	Terminal   string
	ShowShells bool
	Version    string
	Kinds      []string
	// HerdrWindow: "auto" opens a herdr client window at startup when none is
	// running, "on" always opens one, "off" never does.
	HerdrWindow string
	// Shell enables the terminal panel (one shell per workspace).
	Shell bool
	// AutoWorkspace creates a herdr workspace (and starts AgentKind in it)
	// when Neovim reports a git project that has no workspace yet.
	AutoWorkspace bool
	AgentKind     string
	// UI is the layout configuration (bars + panel tree); nil = built-in default.
	UI *config.Config
}

// geometry remembers where panels were drawn, for mouse hit-testing and
// focus cycling: the layout result of the last View.
type geometry struct {
	res layout.Result
}

// rect is a visible panel's inner (drawable) area.
func (g geometry) rect(id string) (layout.Rect, bool) {
	r, ok := g.res.Rects[id]
	if !ok {
		return layout.Rect{}, false
	}
	return r.Inner(), true
}

func (g geometry) has(id string) bool { _, ok := g.res.Rects[id]; return ok }

// innerH is a visible panel's inner height (0 when hidden).
func (g geometry) innerH(id string) int {
	r, _ := g.rect(id)
	return r.H
}

// at is the panel whose inner area holds the cell, or "".
func (g geometry) at(x, y int) string {
	for _, id := range g.res.Order {
		if r, ok := g.rect(id); ok && r.Contains(x, y) {
			return id
		}
	}
	return ""
}

// Model is the Bubble Tea model.
type Model struct {
	cfg    Config
	client *herdr.Client
	st     *state.Model
	srv    *presence.Server
	prog   *tea.Program

	w, h  int
	ready bool
	mode  Mode
	panel Panel
	geom  geometry
	ui    *config.Config
	tree  *layout.Tree // ui.Tree with the runtime enable/disable applied

	rows       []row
	rowStart   []int
	cursor     int
	collapsed  map[string]bool // workspace id → folded
	listOffset int
	dense      bool
	filter     string
	showShells bool
	blink      bool
	now        time.Time
	started    time.Time

	input  textinput.Model
	area   textarea.Model
	kinds  []string
	kindIx int

	pendingTarget string // pane id the current overlay acts on
	pendingWS     string // workspace id for new-chat flows
	pendingCwd    string
	pendingKind   string

	// The herdr client window this sidecar steers (0 = none known).
	herdrPID      int
	herdrBusy     bool
	herdrOpenedAt time.Time // last time we launched one; no second launch for a while

	// Left column: one shell per workspace, and the git summary for the
	// active directory.
	// Program panels from the config: sessions by key, per-panel errors.
	progs       *term.Manager
	progID      string            // focused program panel
	progKeys    map[string]string // panel id → session key shown
	progErr     map[string]string
	progRestart map[string]bool // session key → restart on next ensure

	terms       *term.Manager
	termKey     string
	termDir     string
	termErr     string
	termPending atomic.Bool
	// Drag-to-copy selection in the shell panel.
	termSel       *term.Selection
	termSelActive bool
	termSelUntil  time.Time
	gitInfo       *gitinfo.Info
	gitErr        error
	gitDir        string
	gitAt         time.Time
	gitBusy       bool

	// Auto-created workspaces for Neovim projects: root → last attempt.
	autoWSAt   map[string]time.Time
	autoWSBusy bool
	nvimKind   string // agent kind Neovim asked for (hello), else cfg.AgentKind

	// Artifacts agents published, scanned from their recent output.
	arts      *artifacts.Store
	artCursor int
	artScanAt map[string]time.Time
	artRev    map[string]uint64
	artBusy   bool

	outputVP   viewport.Model
	outputPane string
	outputBusy bool

	inboxCursor int
	actOffset   int // lines scrolled up from the bottom

	ctx        context.Context
	cancel     context.CancelFunc
	events     chan herdr.Event
	subStatus  chan herdr.SubStatus
	refreshing bool
	lastSync   string // last workspace we synced herdr to for nvim
	serverBusy bool

	dirty       bool
	pushPending bool
	nvimConns   int

	flash      string
	flashLevel state.Level
	flashUntil time.Time

	execKind   string
	execTarget string
	inExec     bool

	snapAt        time.Time
	lastPrompt    string
	pendingSelect string
	lastTitle     string
}

// New builds the model and starts the herdr event subscription.
func New(cfg Config) *Model {
	if cfg.HerdrBin == "" {
		cfg.HerdrBin = "herdr"
	}
	if cfg.CwdSync == "" {
		cfg.CwdSync = "focus"
	}
	if cfg.HerdrWindow == "" {
		cfg.HerdrWindow = "auto"
	}
	if cfg.AgentKind == "" {
		cfg.AgentKind = "claude"
	}
	if cfg.UI == nil {
		cfg.UI = config.Default()
	}
	kinds := cfg.Kinds
	if len(kinds) == 0 {
		kinds = defaultKinds
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Model{
		cfg:        cfg,
		client:     herdr.New(cfg.Socket, cfg.Session, cfg.HerdrBin),
		st:         state.New(),
		mode:       modeList,
		showShells: cfg.ShowShells,
		now:        time.Now(),
		started:    time.Now(),
		kinds:      kinds,
		ctx:        ctx,
		cancel:     cancel,
		events:     make(chan herdr.Event, 512),
		subStatus:  make(chan herdr.SubStatus, 16),
		collapsed:  map[string]bool{},
		arts:       artifacts.NewStore(),
		artScanAt:  map[string]time.Time{},
		artRev:     map[string]uint64{},
		autoWSAt:   map[string]time.Time{},
	}
	if cfg.Shell {
		m.terms = term.NewManager(m.termNotify)
	}
	m.progs = term.NewManager(m.termNotify)
	m.progKeys = map[string]string{}
	m.progErr = map[string]string{}
	m.progRestart = map[string]bool{}
	m.useConfig(cfg.UI)
	m.input = textinput.New()
	m.input.Prompt = "› "
	m.input.CharLimit = 512
	m.area = textarea.New()
	m.area.ShowLineNumbers = false
	m.area.Prompt = "┃ "
	m.area.CharLimit = 0
	m.outputVP = viewport.New(80, 20)
	if cfg.UI.Enabled("herdr") {
		go m.client.Subscribe(ctx, herdr.AllSessionSubscriptions(), m.events, m.subStatus)
	}
	return m
}

var defaultKinds = []string{
	"claude", "codex", "gemini", "opencode", "copilot", "cursor", "droid",
	"kimi", "amp", "pi", "omp", "devin", "kilo", "hermes", "qodercli",
	"mastracode", "antigravity-cli", "grok", "aider",
}

// Client exposes the herdr client (CLI helpers reuse it).
func (m *Model) Client() *herdr.Client { return m.client }

// Session is the herdr session name.
func (m *Model) Session() string { return m.cfg.Session }

// StartPresence binds the presence socket once the program exists. It
// returns presence.ErrAlreadyRunning (with the running pid) when another
// sidecar owns this session, so the caller can focus that one and exit
// instead of leaving a second window around. Other errors are reported into
// the activity log rather than failing the TUI.
func (m *Model) StartPresence(p *tea.Program) (existingPID int, err error) {
	m.prog = p
	if !m.cfg.Presence {
		return 0, nil
	}
	info := presence.Info{Version: m.cfg.Version, HerdrSocket: m.client.SocketPath}
	srv, err := presence.Listen(m.cfg.Session, info, func(k *presence.Conn, msg presence.Message) {
		p.Send(presenceMsg{conn: k, msg: msg})
	})
	if err != nil {
		if errors.Is(err, presence.ErrAlreadyRunning) {
			if st, running := presence.Status(m.cfg.Session); running {
				return st.PID, err
			}
			return 0, err
		}
		p.Send(presenceErrMsg{err: err})
		return 0, nil
	}
	m.srv = srv
	return 0, nil
}

// Close releases the subscription, the presence socket and every shell.
func (m *Model) Close() {
	m.cancel()
	if m.srv != nil {
		m.srv.Close()
	}
	if m.terms != nil {
		m.terms.Close()
	}
	if m.progs != nil {
		m.progs.Close()
	}
}

// Init starts the pumps.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.SetWindowTitle("sidecar"), tickCmd()}
	if m.herdrOn() {
		cmds = append(cmds, m.refreshCmd(), waitEvents(m.events), waitSubStatus(m.subStatus))
		if m.cfg.HerdrWindow != "off" {
			m.herdrBusy = true
			cmds = append(cmds, m.findHerdrCmd(m.cfg.HerdrWindow == "on"))
		}
	} else {
		m.st.Log(state.LevelInfo, "herdr extension not installed — sidecar install herdr", "", "")
	}
	for _, w := range m.ui.Warnings {
		m.st.Log(state.LevelWarn, w, "", "")
	}
	// Ghostty may restore a stray default-shell window beside ours; close it.
	go launch.PruneDefaultShells(launch.WindowTitle(m.cfg.Session), 10*time.Second)
	return tea.Batch(cmds...)
}

// ── Selection helpers ────────────────────────────────────────────────────────

func (m *Model) selected() *row {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return nil
	}
	return &m.rows[m.cursor]
}

// cursorPane is the pane under the cursor, or nil on a workspace row.
func (m *Model) cursorPane() *state.PaneState {
	if r := m.selected(); r != nil && r.kind == rowPane {
		return r.pane
	}
	return nil
}

// shownPane is the pane herdr's window is showing (its focused pane).
func (m *Model) shownPane() *state.PaneState {
	if m.st.FocusedPaneID == "" {
		return nil
	}
	if ps, ok := m.st.Panes[m.st.FocusedPaneID]; ok {
		return ps
	}
	return nil
}

// selectedPane is what actions act on: the pane under the cursor, else the
// pane herdr is showing.
func (m *Model) selectedPane() *state.PaneState {
	if p := m.cursorPane(); p != nil {
		return p
	}
	return m.shownPane()
}

func (m *Model) selectedWS() (herdr.Workspace, bool) {
	if r := m.selected(); r != nil {
		return r.ws, true
	}
	return herdr.Workspace{}, false
}

// paneInWorkspace reports whether a pane belongs to a workspace.
func (m *Model) paneInWorkspace(paneID, wsID string) bool {
	ps, ok := m.st.Panes[paneID]
	return ok && ps.WorkspaceID == wsID
}

// toggleCollapse folds or unfolds a workspace group.
func (m *Model) toggleCollapse(wsID string) {
	if m.collapsed[wsID] {
		delete(m.collapsed, wsID)
	} else {
		m.collapsed[wsID] = true
	}
	m.rebuildRows()
}

func (m *Model) setCollapsed(wsID string, collapsed bool) {
	if collapsed {
		m.collapsed[wsID] = true
	} else {
		delete(m.collapsed, wsID)
	}
	m.rebuildRows()
}

// cursorToWorkspace unfolds a workspace and puts the cursor on the pane herdr
// is showing there (else its first agent). Returns false when it has no rows.
func (m *Model) cursorToWorkspace(wsID string) bool {
	m.setCollapsed(wsID, false)
	if shown := m.shownPane(); shown != nil && shown.WorkspaceID == wsID {
		for i, r := range m.rows {
			if r.kind == rowPane && r.pane.PaneID == shown.PaneID {
				m.cursor = i
				return true
			}
		}
	}
	i := m.firstAgentRow(wsID)
	if i < 0 {
		return false
	}
	m.cursor = i
	return true
}

// rebuildRows re-flattens the grouped model into rows, keeping the cursor on
// the same pane (or workspace) when it still exists.
func (m *Model) rebuildRows() {
	var keepPane, keepWS string
	if r := m.selected(); r != nil {
		if r.kind == rowPane {
			keepPane = r.pane.PaneID
		}
		keepWS = r.ws.WorkspaceID
	}
	m.rows = m.rows[:0]
	for _, g := range m.st.Grouped() {
		var panes []*state.PaneState
		agents := 0
		counts := map[herdr.AgentStatus]int{}
		for _, p := range g.Panes {
			if p.IsAgent() {
				agents++
				counts[p.Status()]++
			}
			if !p.IsAgent() && !m.showShells {
				continue
			}
			if m.filter != "" {
				hay := p.DisplayName() + " " + p.Program() + " " + g.Workspace.Label + " " + p.TerminalTitleStripped + " " + p.PaneID
				if !fuzzyMatch(hay, m.filter) {
					continue
				}
			}
			panes = append(panes, p)
		}
		if len(panes) == 0 && m.filter != "" && !fuzzyMatch(g.Workspace.Label, m.filter) {
			continue
		}
		collapsed := m.collapsed[g.Workspace.WorkspaceID] && m.filter == ""
		m.rows = append(m.rows, row{kind: rowWorkspace, ws: g.Workspace, pinned: g.Pinned, agents: agents, counts: counts, collapsed: collapsed})
		if collapsed {
			continue
		}
		for _, p := range panes {
			m.rows = append(m.rows, row{kind: rowPane, pane: p, ws: g.Workspace, pinned: g.Pinned})
		}
	}
	m.cursor = m.findRow(keepPane, keepWS)
	m.clampCursor()
}

// findRow locates a pane row (or falls back to a workspace row).
func (m *Model) findRow(paneID, wsID string) int {
	if paneID != "" {
		for i, r := range m.rows {
			if r.kind == rowPane && r.pane.PaneID == paneID {
				return i
			}
		}
	}
	if wsID != "" {
		for i, r := range m.rows {
			if r.kind == rowWorkspace && r.ws.WorkspaceID == wsID {
				return i
			}
		}
	}
	if m.cursor < len(m.rows) {
		return m.cursor
	}
	return 0
}

func (m *Model) clampCursor() {
	if len(m.rows) == 0 {
		m.cursor = 0
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
}

// selectPane moves the cursor to a pane by id or agent name, unfolding its
// workspace and clearing filters if needed.
func (m *Model) selectPane(target string) bool {
	ps := m.st.Find(target)
	if ps == nil {
		return false
	}
	find := func() bool {
		for i, r := range m.rows {
			if r.kind == rowPane && r.pane.PaneID == ps.PaneID {
				m.cursor = i
				return true
			}
		}
		return false
	}
	if find() {
		return true
	}
	// Hidden by a fold, the filter or the shells toggle: undo those and retry.
	delete(m.collapsed, ps.WorkspaceID)
	m.filter = ""
	if !ps.IsAgent() {
		m.showShells = true
	}
	m.rebuildRows()
	return find()
}

// firstAgentRow returns the first agent row index in a workspace (or the
// workspace row itself).
func (m *Model) firstAgentRow(wsID string) int {
	wsRow := -1
	for i, r := range m.rows {
		if r.ws.WorkspaceID != wsID {
			continue
		}
		if r.kind == rowWorkspace {
			wsRow = i
			continue
		}
		if r.pane.IsAgent() {
			return i
		}
	}
	return wsRow
}

func (m *Model) flashMsg(text string, level state.Level) {
	m.flash = text
	m.flashLevel = level
	m.flashUntil = time.Now().Add(5 * time.Second)
}

func (m *Model) markDirty() {
	m.dirty = true
}
