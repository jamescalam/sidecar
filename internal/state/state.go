// Package state is the sidecar's in-memory model of a herdr session:
// workspaces, tabs, panes (agents and shells), what herdr's UI is focused on,
// what Neovim is looking at, the comment inbox, and an activity log. It is fed
// by one snapshot plus streamed events and is only ever touched from the TUI
// goroutine.
package state

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jamescalam/neo-herd-sidecar/internal/herdr"
)

// PaneState is a pane plus what the sidecar has observed about it over time.
type PaneState struct {
	herdr.Pane
	// Since is when the current agent status was first observed. For panes
	// that arrived in a snapshot the observation window starts then, and
	// SinceApprox marks the value as a lower bound.
	Since       time.Time
	SinceApprox bool
	// LastOutput is when output last changed (from pane_updated revisions).
	LastOutput time.Time
	// PrevStatus is the status before the current one.
	PrevStatus herdr.AgentStatus
}

// Level classifies activity entries for colouring.
type Level int

const (
	LevelInfo Level = iota
	LevelGood
	LevelWarn
	LevelBad
	LevelNvim
)

// Entry is one activity-log line.
type Entry struct {
	Time        time.Time
	Level       Level
	Text        string
	PaneID      string
	WorkspaceID string
}

// Comment is one review comment as Neovim captured it.
type Comment struct {
	File string `json:"file"`
	S    int    `json:"s"`
	E    int    `json:"e"`
	Note string `json:"note"`
}

// InboxItem is one comment batch fired from Neovim (or the CLI).
type InboxItem struct {
	ID         string
	Time       time.Time
	Source     string
	Target     string
	TargetName string
	Count      int
	Comments   []Comment
	Preview    string
	OK         bool
	Err        string
	// Timeline collects the agent statuses observed after delivery, in order.
	Timeline []herdr.AgentStatus
	Watch    bool // still watching for status transitions
}

// NvimView is what Neovim last reported about itself.
type NvimView struct {
	Connected  bool
	Clients    int
	PID        int
	Cwd        string
	Root       string
	File       string
	Line       int
	Project    string
	Since      time.Time
	Updated    time.Time
	Workspace  string // matched workspace id, "" when none
	Confidence int    // shared path depth of the match
}

// Model is the whole sidecar state.
type Model struct {
	Version   string
	Protocol  int
	Connected bool // socket answers
	Live      bool // events subscription acknowledged
	LastError string

	Workspaces []herdr.Workspace
	Tabs       map[string]herdr.Tab
	Panes      map[string]*PaneState

	FocusedWorkspaceID string
	FocusedTabID       string
	FocusedPaneID      string

	Activity []Entry
	Inbox    []InboxItem
	Nvim     NvimView

	// Pinned is the workspace kept at the top of the list (Neovim's project).
	Pinned string

	MaxActivity int
	MaxInbox    int
	now         func() time.Time
}

// New returns an empty model.
func New() *Model {
	return &Model{
		Tabs:        map[string]herdr.Tab{},
		Panes:       map[string]*PaneState{},
		MaxActivity: 300,
		MaxInbox:    100,
		now:         time.Now,
	}
}

// SetClock overrides the clock (tests).
func (m *Model) SetClock(f func() time.Time) { m.now = f }

// where prefixes text with the workspace label ("acta › text") when the
// workspace is known, so activity lines say which project they concern.
func (m *Model) where(wsID, text string) string {
	if wsID == "" {
		return text
	}
	label := m.WorkspaceLabel(wsID)
	if label == "" || label == wsID {
		return text
	}
	return label + " › " + text
}

// Log appends an activity entry.
func (m *Model) Log(level Level, text, paneID, wsID string) Entry {
	e := Entry{Time: m.now(), Level: level, Text: text, PaneID: paneID, WorkspaceID: wsID}
	m.Activity = append(m.Activity, e)
	if len(m.Activity) > m.MaxActivity {
		m.Activity = m.Activity[len(m.Activity)-m.MaxActivity:]
	}
	return e
}

// ApplySnapshot replaces the topology from a full snapshot, preserving
// observed timings for panes whose status did not change.
func (m *Model) ApplySnapshot(s *herdr.Snapshot) {
	m.Version = s.Version
	m.Protocol = s.Protocol
	m.Connected = true
	m.FocusedWorkspaceID = s.FocusedWorkspaceID
	m.FocusedTabID = s.FocusedTabID
	m.FocusedPaneID = s.FocusedPaneID
	m.Workspaces = append([]herdr.Workspace(nil), s.Workspaces...)
	m.Tabs = map[string]herdr.Tab{}
	for _, t := range s.Tabs {
		m.Tabs[t.TabID] = t
	}
	names := map[string]string{}
	for _, a := range s.Agents {
		if a.Name != "" {
			names[a.PaneID] = a.Name
		}
	}
	fresh := map[string]*PaneState{}
	for _, p := range s.Panes {
		if n, ok := names[p.PaneID]; ok {
			p.Name = n
		}
		ps := &PaneState{Pane: p, Since: m.now(), SinceApprox: true}
		if old, ok := m.Panes[p.PaneID]; ok {
			if old.AgentStatus == p.AgentStatus && old.Agent == p.Agent {
				ps.Since = old.Since
				ps.SinceApprox = old.SinceApprox
				ps.PrevStatus = old.PrevStatus
			} else {
				ps.Since = m.now()
				ps.SinceApprox = false
				ps.PrevStatus = old.AgentStatus
			}
			ps.LastOutput = old.LastOutput
			if old.Revision != p.Revision {
				ps.LastOutput = m.now()
			}
		}
		fresh[p.PaneID] = ps
	}
	m.Panes = fresh
	m.rematchNvim()
}

// SetDisconnected marks the server as unreachable.
func (m *Model) SetDisconnected(err error) {
	if m.Connected {
		m.Log(LevelBad, "herdr server unreachable", "", "")
	}
	m.Connected = false
	m.Live = false
	if err != nil {
		m.LastError = err.Error()
	}
}

// ApplyEvent folds one streamed event into the model and returns the activity
// entries it produced (already appended to the log).
func (m *Model) ApplyEvent(e herdr.Event) []Entry {
	var d herdr.EventData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return nil
	}
	var out []Entry
	add := func(level Level, text, pane, ws string) {
		out = append(out, m.Log(level, text, pane, ws))
	}
	switch e.Kind {
	case "workspace_created":
		if d.Workspace != nil {
			m.upsertWorkspace(*d.Workspace)
			add(LevelInfo, "workspace "+d.Workspace.Label+" created", "", d.Workspace.WorkspaceID)
		}
	case "workspace_updated", "workspace_metadata_updated":
		if d.Workspace != nil {
			m.upsertWorkspace(*d.Workspace)
		}
	case "workspace_renamed":
		for i := range m.Workspaces {
			if m.Workspaces[i].WorkspaceID == d.WorkspaceID {
				old := m.Workspaces[i].Label
				m.Workspaces[i].Label = d.Label
				add(LevelInfo, "workspace "+old+" renamed to "+d.Label, "", d.WorkspaceID)
			}
		}
	case "workspace_closed":
		label := m.WorkspaceLabel(d.WorkspaceID)
		m.removeWorkspace(d.WorkspaceID)
		add(LevelWarn, "workspace "+label+" closed", "", d.WorkspaceID)
	case "workspace_moved", "workspace_reordered":
		if len(d.Workspaces) > 0 {
			m.Workspaces = append([]herdr.Workspace(nil), d.Workspaces...)
		}
	case "workspace_focused":
		if m.FocusedWorkspaceID != d.WorkspaceID {
			m.FocusedWorkspaceID = d.WorkspaceID
			for i := range m.Workspaces {
				m.Workspaces[i].Focused = m.Workspaces[i].WorkspaceID == d.WorkspaceID
			}
		}
	case "worktree_created", "worktree_opened":
		if d.Workspace != nil {
			m.upsertWorkspace(*d.Workspace)
		}
	case "worktree_removed":
		if d.WorkspaceID != "" {
			label := m.WorkspaceLabel(d.WorkspaceID)
			m.removeWorkspace(d.WorkspaceID)
			add(LevelWarn, "worktree workspace "+label+" removed", "", d.WorkspaceID)
		}
	case "tab_created":
		if d.Tab != nil {
			m.Tabs[d.Tab.TabID] = *d.Tab
		}
	case "tab_closed":
		delete(m.Tabs, d.TabID)
	case "tab_renamed":
		if t, ok := m.Tabs[d.TabID]; ok {
			t.Label = d.Label
			m.Tabs[d.TabID] = t
		}
	case "tab_moved":
		for _, t := range d.Tabs {
			m.Tabs[t.TabID] = t
		}
	case "tab_focused":
		m.FocusedTabID = d.TabID
		if d.WorkspaceID != "" {
			m.FocusedWorkspaceID = d.WorkspaceID
		}
		for id, t := range m.Tabs {
			if t.WorkspaceID == d.WorkspaceID {
				t.Focused = id == d.TabID
				m.Tabs[id] = t
			}
		}
	case "pane_created":
		if d.Pane != nil {
			m.Panes[d.Pane.PaneID] = &PaneState{Pane: *d.Pane, Since: m.now()}
			add(LevelInfo, m.where(d.Pane.WorkspaceID, "pane "+d.Pane.PaneID+" opened"), d.Pane.PaneID, d.Pane.WorkspaceID)
		}
	case "pane_closed", "pane_exited":
		if ps, ok := m.Panes[d.PaneID]; ok {
			label := ps.DisplayName()
			delete(m.Panes, d.PaneID)
			verb := "closed"
			if e.Kind == "pane_exited" {
				verb = "exited"
			}
			add(LevelWarn, m.where(d.WorkspaceID, label+" "+verb), d.PaneID, d.WorkspaceID)
		}
	case "pane_updated":
		if d.Pane != nil {
			m.updatePane(*d.Pane, add)
		}
	case "pane_moved":
		if d.Pane != nil {
			if d.PreviousPaneID != "" && d.PreviousPaneID != d.Pane.PaneID {
				delete(m.Panes, d.PreviousPaneID)
			}
			m.updatePane(*d.Pane, add)
		}
	case "pane_focused":
		m.FocusedPaneID = d.PaneID
		if d.WorkspaceID != "" {
			m.FocusedWorkspaceID = d.WorkspaceID
		}
		for id, ps := range m.Panes {
			ps.Focused = id == d.PaneID
		}
	case "pane_agent_detected":
		if ps, ok := m.Panes[d.PaneID]; ok {
			if d.Released || d.Agent == "" {
				name := ps.DisplayName()
				ps.PrevStatus = ps.AgentStatus
				ps.Agent = ""
				ps.Name = ""
				ps.AgentStatus = ""
				ps.Since = m.now()
				ps.SinceApprox = false
				add(LevelWarn, m.where(d.WorkspaceID, name+" left its pane (now a shell)"), d.PaneID, d.WorkspaceID)
			} else {
				ps.Agent = d.Agent
				ps.Since = m.now()
				ps.SinceApprox = false
				add(LevelGood, m.where(d.WorkspaceID, d.Agent+" detected in "+d.PaneID), d.PaneID, d.WorkspaceID)
			}
		}
	case "pane_agent_status_changed":
		ps, ok := m.Panes[d.PaneID]
		if !ok {
			ps = &PaneState{Pane: herdr.Pane{PaneID: d.PaneID, WorkspaceID: d.WorkspaceID}}
			m.Panes[d.PaneID] = ps
		}
		if d.Agent != "" {
			ps.Agent = d.Agent
		}
		if d.Title != "" {
			ps.TerminalTitleStripped = d.Title
		}
		if d.StateLabels != nil {
			ps.StateLabels = d.StateLabels
		}
		m.setStatus(ps, d.AgentStatus, add)
	}
	if e.Kind == "workspace_created" || e.Kind == "workspace_closed" || e.Kind == "pane_created" || e.Kind == "pane_closed" || e.Kind == "worktree_created" || e.Kind == "worktree_removed" {
		m.rematchNvim()
	}
	return out
}

func (m *Model) updatePane(p herdr.Pane, add func(Level, string, string, string)) {
	ps, ok := m.Panes[p.PaneID]
	if !ok {
		m.Panes[p.PaneID] = &PaneState{Pane: p, Since: m.now()}
		return
	}
	prevStatus, prevAgent, prevRev, name := ps.AgentStatus, ps.Agent, ps.Revision, ps.Name
	ps.Pane = p
	if p.Name == "" {
		ps.Name = name // pane.list-shaped payloads never carry names
	}
	if p.Revision != prevRev {
		ps.LastOutput = m.now()
	}
	if prevAgent != p.Agent {
		ps.Since = m.now()
		ps.SinceApprox = false
		if p.Agent == "" {
			add(LevelWarn, m.where(p.WorkspaceID, ps.DisplayName()+" left its pane (now a shell)"), p.PaneID, p.WorkspaceID)
		} else {
			add(LevelGood, m.where(p.WorkspaceID, p.Agent+" started in "+ps.DisplayName()), p.PaneID, p.WorkspaceID)
		}
	}
	if prevStatus != p.AgentStatus {
		ps.AgentStatus = prevStatus // setStatus does the transition bookkeeping
		m.setStatus(ps, p.AgentStatus, add)
	}
}

func (m *Model) setStatus(ps *PaneState, st herdr.AgentStatus, add func(Level, string, string, string)) {
	if ps.AgentStatus == st {
		return
	}
	ps.PrevStatus = ps.AgentStatus
	ps.AgentStatus = st
	ps.Since = m.now()
	ps.SinceApprox = false
	level := LevelInfo
	switch st {
	case herdr.StatusBlocked:
		level = LevelBad
	case herdr.StatusDone:
		level = LevelGood
	case herdr.StatusWorking:
		level = LevelWarn
	}
	if ps.Agent != "" || st != "" {
		add(level, m.where(ps.WorkspaceID, ps.DisplayName()+" → "+string(st)), ps.PaneID, ps.WorkspaceID)
	}
	m.watchInbox(ps.PaneID, st)
}

func (m *Model) upsertWorkspace(w herdr.Workspace) {
	for i := range m.Workspaces {
		if m.Workspaces[i].WorkspaceID == w.WorkspaceID {
			m.Workspaces[i] = w
			return
		}
	}
	m.Workspaces = append(m.Workspaces, w)
	sort.SliceStable(m.Workspaces, func(i, j int) bool { return m.Workspaces[i].Number < m.Workspaces[j].Number })
}

func (m *Model) removeWorkspace(id string) {
	out := m.Workspaces[:0]
	for _, w := range m.Workspaces {
		if w.WorkspaceID != id {
			out = append(out, w)
		}
	}
	m.Workspaces = out
	for pid, ps := range m.Panes {
		if ps.WorkspaceID == id {
			delete(m.Panes, pid)
		}
	}
	for tid, t := range m.Tabs {
		if t.WorkspaceID == id {
			delete(m.Tabs, tid)
		}
	}
}

// ── Derived views ────────────────────────────────────────────────────────────

// DisplayName is the row label: agent name, else the live terminal title,
// else the program, else a shell label.
func (p *PaneState) DisplayName() string {
	if p.Name != "" {
		return p.Name
	}
	if !p.IsAgent() {
		if p.Label != "" {
			return p.Label
		}
		return "shell"
	}
	if t := strings.TrimSpace(p.TerminalTitleStripped); t != "" {
		return t
	}
	if p.Agent != "" {
		return p.Agent
	}
	return p.PaneID
}

// Program is the agent program (claude, codex, …) or "shell".
func (p *PaneState) Program() string {
	if p.DisplayAgent != "" {
		return p.DisplayAgent
	}
	if p.Agent != "" {
		return p.Agent
	}
	return "shell"
}

// Status is the effective status: shells report "" and unknown agents "unknown".
func (p *PaneState) Status() herdr.AgentStatus {
	if !p.IsAgent() {
		return ""
	}
	if p.AgentStatus == "" {
		return herdr.StatusUnknown
	}
	return p.AgentStatus
}

// Dir is the pane's working directory.
func (p *PaneState) Dir() string {
	if p.ForegroundCwd != "" {
		return p.ForegroundCwd
	}
	return p.Cwd
}

// Group is one workspace with its panes in display order.
type Group struct {
	Workspace herdr.Workspace
	Panes     []*PaneState
	Pinned    bool
}

// Grouped returns workspaces in herdr order (the pinned one first), each with
// agents before shells and tabs in order.
func (m *Model) Grouped() []Group {
	byWS := map[string][]*PaneState{}
	for _, ps := range m.Panes {
		byWS[ps.WorkspaceID] = append(byWS[ps.WorkspaceID], ps)
	}
	var groups []Group
	seen := map[string]bool{}
	for _, w := range m.Workspaces {
		seen[w.WorkspaceID] = true
		g := Group{Workspace: w, Panes: byWS[w.WorkspaceID], Pinned: w.WorkspaceID == m.Pinned && m.Pinned != ""}
		m.sortPanes(g.Panes)
		groups = append(groups, g)
	}
	// Panes whose workspace we have not seen (events raced a snapshot).
	var orphan []string
	for id := range byWS {
		if !seen[id] {
			orphan = append(orphan, id)
		}
	}
	sort.Strings(orphan)
	for _, id := range orphan {
		g := Group{Workspace: herdr.Workspace{WorkspaceID: id, Label: id}, Panes: byWS[id]}
		m.sortPanes(g.Panes)
		groups = append(groups, g)
	}
	if m.Pinned != "" {
		sort.SliceStable(groups, func(i, j int) bool { return groups[i].Pinned && !groups[j].Pinned })
	}
	return groups
}

func (m *Model) sortPanes(ps []*PaneState) {
	tabNo := func(id string) int {
		if t, ok := m.Tabs[id]; ok {
			return t.Number
		}
		return 1 << 30
	}
	sort.SliceStable(ps, func(i, j int) bool {
		ai, aj := ps[i].IsAgent(), ps[j].IsAgent()
		if ai != aj {
			return ai
		}
		ti, tj := tabNo(ps[i].TabID), tabNo(ps[j].TabID)
		if ti != tj {
			return ti < tj
		}
		return ps[i].PaneID < ps[j].PaneID
	})
}

// Counts tallies agents by status.
func (m *Model) Counts() map[herdr.AgentStatus]int {
	out := map[herdr.AgentStatus]int{}
	for _, ps := range m.Panes {
		if ps.IsAgent() {
			out[ps.Status()]++
		}
	}
	return out
}

// Agents returns every agent pane, sorted by workspace then tab.
func (m *Model) Agents() []*PaneState {
	var out []*PaneState
	for _, g := range m.Grouped() {
		for _, p := range g.Panes {
			if p.IsAgent() {
				out = append(out, p)
			}
		}
	}
	return out
}

// Blocked returns the agents waiting on a human.
func (m *Model) Blocked() []*PaneState {
	var out []*PaneState
	for _, p := range m.Agents() {
		if p.Status() == herdr.StatusBlocked {
			out = append(out, p)
		}
	}
	return out
}

// WorkspaceLabel resolves a workspace id to its label (or the id).
func (m *Model) WorkspaceLabel(id string) string {
	for _, w := range m.Workspaces {
		if w.WorkspaceID == id {
			return w.Label
		}
	}
	return id
}

// Workspace looks a workspace up by id.
func (m *Model) Workspace(id string) (herdr.Workspace, bool) {
	for _, w := range m.Workspaces {
		if w.WorkspaceID == id {
			return w, true
		}
	}
	return herdr.Workspace{}, false
}

// TabLabel resolves a tab id to its display label.
func (m *Model) TabLabel(id string) string {
	if t, ok := m.Tabs[id]; ok {
		if t.Label != "" {
			return t.Label
		}
	}
	if i := strings.LastIndex(id, ":"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// Find returns a pane by id, or by live agent name.
func (m *Model) Find(target string) *PaneState {
	if ps, ok := m.Panes[target]; ok {
		return ps
	}
	for _, ps := range m.Panes {
		if ps.Name != "" && ps.Name == target {
			return ps
		}
	}
	return nil
}

// ── Neovim + cwd matching ────────────────────────────────────────────────────

// SetNvim records Neovim's view and re-matches its workspace. A match is only
// sticky while Neovim stays in the same place; moving to another directory
// always re-matches from scratch (so a brand-new project can be detected).
func (m *Model) SetNvim(v NvimView) {
	prevWS := m.Nvim.Workspace
	moved := v.Root != m.Nvim.Root || v.Cwd != m.Nvim.Cwd
	v.Updated = m.now()
	if v.Since.IsZero() {
		v.Since = m.Nvim.Since
	}
	v.Workspace, v.Confidence = m.Nvim.Workspace, m.Nvim.Confidence
	m.Nvim = v
	m.rematch(!moved)
	if m.Nvim.Workspace != prevWS && m.Nvim.Workspace != "" {
		m.Log(LevelNvim, "nvim is in "+m.WorkspaceLabel(m.Nvim.Workspace), "", m.Nvim.Workspace)
	}
}

// rematchNvim re-matches after a topology change (sticky).
func (m *Model) rematchNvim() { m.rematch(true) }

func (m *Model) rematch(sticky bool) {
	if m.Nvim.Cwd == "" && m.Nvim.Root == "" {
		m.Nvim.Workspace, m.Nvim.Confidence = "", 0
		return
	}
	id, conf := m.WorkspaceForDir(m.Nvim.Root, m.Nvim.Cwd)
	// Pane directories move as shells cd around; when nothing matches any
	// more, keep the previous match while that workspace still exists rather
	// than flapping.
	if sticky && id == "" && m.Nvim.Workspace != "" {
		if _, ok := m.Workspace(m.Nvim.Workspace); ok {
			return
		}
	}
	m.Nvim.Workspace, m.Nvim.Confidence = id, conf
}

// WorkspaceForDir finds the workspace whose worktree or pane directories are
// closest to root (the project root) or cwd. The score is the shared path
// depth; matches shallower than 3 components are rejected.
func (m *Model) WorkspaceForDir(root, cwd string) (string, int) {
	targets := []string{}
	for _, t := range []string{root, cwd} {
		if t != "" {
			targets = append(targets, filepath.Clean(t))
		}
	}
	if len(targets) == 0 {
		return "", 0
	}
	best, bestScore := "", 0
	consider := func(wsID, candidate string, bonus int) {
		if candidate == "" {
			return
		}
		candidate = filepath.Clean(candidate)
		for _, t := range targets {
			score := sharedDepth(t, candidate)
			if score < 3 {
				continue
			}
			if t == candidate {
				score += 100
			}
			score += bonus
			if score > bestScore {
				best, bestScore = wsID, score
			}
		}
	}
	for _, w := range m.Workspaces {
		if w.Worktree != nil {
			consider(w.WorkspaceID, w.Worktree.CheckoutPath, 10)
			consider(w.WorkspaceID, w.Worktree.RepoRoot, 5)
		}
	}
	for _, ps := range m.Panes {
		consider(ps.WorkspaceID, ps.Cwd, 0)
		consider(ps.WorkspaceID, ps.ForegroundCwd, 0)
	}
	return best, bestScore
}

// sharedDepth returns the number of leading path components a and b share
// when one is an ancestor of (or equal to) the other, else 0.
func sharedDepth(a, b string) int {
	as := strings.Split(strings.Trim(a, "/"), "/")
	bs := strings.Split(strings.Trim(b, "/"), "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	if n == len(as) || n == len(bs) {
		return n
	}
	return 0
}

// ── Inbox ────────────────────────────────────────────────────────────────────

// AddInbox records a fired batch and starts watching its target's status.
func (m *Model) AddInbox(it InboxItem) {
	if it.Time.IsZero() {
		it.Time = m.now()
	}
	if it.TargetName == "" {
		if ps := m.Find(it.Target); ps != nil {
			it.TargetName = ps.DisplayName()
		} else {
			it.TargetName = it.Target
		}
	}
	it.Watch = it.OK
	m.Inbox = append(m.Inbox, it)
	if len(m.Inbox) > m.MaxInbox {
		m.Inbox = m.Inbox[len(m.Inbox)-m.MaxInbox:]
	}
	ws := ""
	if ps := m.Find(it.Target); ps != nil {
		ws = ps.WorkspaceID
	}
	if it.OK {
		m.Log(LevelNvim, m.where(ws, pluralComments(it.Count)+" from "+it.Source+" → "+it.TargetName), it.Target, ws)
	} else {
		m.Log(LevelBad, m.where(ws, "send to "+it.TargetName+" failed: "+it.Err), it.Target, ws)
	}
}

func pluralComments(n int) string {
	if n == 1 {
		return "1 comment"
	}
	return itoa(n) + " comments"
}

func itoa(n int) string { return strconv.Itoa(n) }

// watchInbox appends status transitions to batches still being watched for
// their target; watching ends at a settled state after a working phase.
func (m *Model) watchInbox(paneID string, st herdr.AgentStatus) {
	for i := range m.Inbox {
		it := &m.Inbox[i]
		if !it.Watch || it.Target != paneID {
			if !it.Watch {
				continue
			}
			if ps := m.Find(it.Target); ps == nil || ps.PaneID != paneID {
				continue
			}
		}
		it.Timeline = append(it.Timeline, st)
		sawWorking := false
		for _, s := range it.Timeline {
			if s == herdr.StatusWorking {
				sawWorking = true
			}
		}
		if sawWorking && (st == herdr.StatusIdle || st == herdr.StatusDone || st == herdr.StatusBlocked) {
			it.Watch = false
		}
		if len(it.Timeline) > 12 {
			it.Watch = false
		}
	}
}
