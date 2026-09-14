package tui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/sidecar/internal/artifacts"
	"github.com/jamescalam/sidecar/internal/gitinfo"
	"github.com/jamescalam/sidecar/internal/herdr"
	"github.com/jamescalam/sidecar/internal/state"
	"github.com/jamescalam/sidecar/internal/term"
)

// ── Messages ─────────────────────────────────────────────────────────────────

type termMsg struct{}
type gitMsg struct {
	dir  string
	info *gitinfo.Info
	err  error
}
type artMsg struct {
	pane string
	rev  uint64
	text string
	err  error
}

// ── Terminal panel ───────────────────────────────────────────────────────────

// termNotify is called from shell goroutines whenever a screen changed; it
// coalesces bursts into one redraw every ~16ms.
func (m *Model) termNotify() {
	if m.prog == nil {
		return
	}
	if m.termPending.CompareAndSwap(false, true) {
		go func() {
			time.Sleep(16 * time.Millisecond)
			m.termPending.Store(false)
			m.prog.Send(termMsg{})
		}()
	}
}

var _ = atomic.Bool{}

// activeWS is the workspace the left column follows: what herdr's window
// shows, else the cursor's workspace.
func (m *Model) activeWS() string {
	if !m.herdrOn() {
		return ""
	}
	if m.st.FocusedWorkspaceID != "" {
		if _, ok := m.st.Workspace(m.st.FocusedWorkspaceID); ok {
			return m.st.FocusedWorkspaceID
		}
	}
	if r := m.selected(); r != nil {
		return r.ws.WorkspaceID
	}
	return ""
}

// activeDir is the directory for the active workspace: the shown pane's cwd
// when it is in that workspace, else the workspace's worktree or first pane.
func (m *Model) activeDir() string {
	ws := m.activeWS()
	if ws == "" {
		if !m.herdrOn() {
			// No herdr: the shell and git panels follow the sidecar's own
			// directory (where it was launched), else home.
			if d, err := os.Getwd(); err == nil && d != "/" {
				return d
			}
			home, _ := os.UserHomeDir()
			return home
		}
		return ""
	}
	if p := m.shownPane(); p != nil && p.WorkspaceID == ws && p.Dir() != "" {
		return p.Dir()
	}
	return m.workspaceDir(ws)
}

// syncTerm makes sure the shell for the active workspace exists and is the
// one displayed. Sizes come from the last layout (defaults before the first).
func (m *Model) syncTerm() {
	if m.terms == nil {
		return
	}
	ws := m.activeWS()
	dir := m.activeDir()
	if ws == "" && dir != "" {
		ws = "local" // no herdr: one shell, in the sidecar's directory
	}
	if ws == "" || dir == "" {
		return
	}
	r, _ := m.geom.rect("shell")
	w, h := r.W, r.H
	if w < 10 || h < 3 {
		w, h = 80, 24
	}
	if m.termKey == ws {
		if s := m.terms.Get(ws); s != nil && !s.Exited() {
			return
		}
	}
	if _, err := m.terms.Ensure(ws, dir, w, h); err != nil {
		m.termErr = err.Error()
		return
	}
	m.termErr = ""
	m.termKey = ws
	m.termDir = dir
}

// termView draws the shell for the active workspace.
func (m *Model) termView(w, h int) string {
	innerW, innerH := w-4, h-2
	focused := m.panel == panelTerm
	ws := m.activeWS()
	title := "shell"
	if ws != "" {
		title += " · " + m.st.WorkspaceLabel(ws)
	}
	var sess *term.Session
	if m.terms != nil && m.termKey != "" {
		sess = m.terms.Get(m.termKey)
	}
	if sess == nil {
		hint := "a shell opens here for the workspace herdr shows"
		if m.termErr != "" {
			hint = "shell failed: " + m.termErr
		} else if ws == "" {
			hint = "no active workspace yet"
		}
		return panel(title, stDim.Render(hint), w, h, focused)
	}
	sess.Resize(innerW, innerH)
	if sess.Dir != "" {
		title += stDimmer.Render("  " + truncate(shortPath(sess.Dir, 3), max(8, innerW-lipgloss.Width(title)-4)))
	}
	if sess.Exited() {
		title += stWarn.Render("  exited · t restarts")
	}
	if off := sess.Offset(); off > 0 {
		title += stWarn.Render(fmt.Sprintf("  ↑%d", off))
	}
	lines := sess.Lines(focused, m.termSel)
	for i, l := range lines {
		lines[i] = truncate(l, innerW)
	}
	return panel(title, joinLines(lines), w, h, focused)
}

// ── Git panel ────────────────────────────────────────────────────────────────

func (m *Model) gitCmd(dir string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := contextTimeout(4 * time.Second)
		defer cancel()
		info, err := gitinfo.Read(ctx, dir)
		return gitMsg{dir: dir, info: info, err: err}
	}
}

func (m *Model) gitView(w, h int) string {
	innerW := w - 4
	title := "git"
	dir := m.gitDir
	if dir == "" {
		return panel(title, stDim.Render("no active workspace"), w, h, false)
	}
	info := m.gitInfo
	if info == nil {
		hint := "reading…"
		if m.gitErr == gitinfo.ErrNotRepo {
			hint = shortPath(dir, 3) + "\n" + stDimmer.Render("not a git repository")
		} else if m.gitErr != nil {
			hint = "git failed: " + m.gitErr.Error()
		}
		return panel(title+stDimmer.Render("  "+shortPath(dir, 2)), stDim.Render(hint), w, h, false)
	}
	title += stDimmer.Render("  " + shortPath(info.Root, 2))
	var lines []string
	branch := stBrand.Render(" " + info.Branch)
	if info.Detached {
		branch = stWarn.Render(" " + info.Branch)
	}
	sync := ""
	if info.Upstream != "" {
		if info.Ahead > 0 {
			sync += stGood.Render(fmt.Sprintf(" ↑%d", info.Ahead))
		}
		if info.Behind > 0 {
			sync += stWarn.Render(fmt.Sprintf(" ↓%d", info.Behind))
		}
		if info.Ahead == 0 && info.Behind == 0 {
			sync += stDim.Render(" ✓")
		}
		sync += stDimmer.Render(" · " + info.Upstream)
	} else {
		sync += stDimmer.Render(" · no upstream")
	}
	lines = append(lines, truncate(branch+sync, innerW))
	plural := func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	diffCell := func(add, del int) string {
		return stGood.Render(fmt.Sprintf("+%d", add)) + " " + stBad.Render(fmt.Sprintf("−%d", del))
	}
	if info.Clean() {
		lines = append(lines, stDim.Render("clean · nothing to commit"))
	} else {
		st := stDim.Render(pad("staged", 9)) + pad(stFg.Render(plural(info.StagedFiles, "file", "files")), 10) + diffCell(info.StagedAdd, info.StagedDel)
		if info.StagedFiles == 0 {
			st = stDim.Render(pad("staged", 9)) + stDimmer.Render("nothing")
		}
		lines = append(lines, truncate(st, innerW))
		un := stDim.Render(pad("unstaged", 9)) + pad(stFg.Render(plural(info.UnstagedFiles, "file", "files")), 10) + diffCell(info.UnstagedAdd, info.UnstagedDel)
		if info.UnstagedFiles == 0 {
			un = stDim.Render(pad("unstaged", 9)) + stDimmer.Render("nothing")
		}
		extras := ""
		if info.UntrackedFiles > 0 {
			extras += stWarn.Render(fmt.Sprintf("  %d untracked", info.UntrackedFiles))
		}
		if info.ConflictedFiles > 0 {
			extras += stBad.Render(fmt.Sprintf("  %d conflicted", info.ConflictedFiles))
		}
		if info.Stashes > 0 {
			extras += stDimmer.Render(fmt.Sprintf("  %d stash", info.Stashes))
		}
		lines = append(lines, truncate(un+extras, innerW))
	}
	if info.LastHash != "" {
		last := stProg.Render(info.LastHash) + " " + stFg.Render(info.LastSubject)
		meta := stDimmer.Render(" · " + info.LastAge)
		if info.LastAuthor != "" {
			meta += stDimmer.Render(" · " + info.LastAuthor)
		}
		lines = append(lines, truncate(last+meta, innerW))
	}
	return panel(title, joinLines(lines), w, h, false)
}

// ── Artifacts panel ──────────────────────────────────────────────────────────

func (m *Model) artScanCmd(p *state.PaneState) tea.Cmd {
	c := m.client
	pane, rev := p.PaneID, p.Revision
	return func() tea.Msg {
		ctx, cancel := contextTimeout(4 * time.Second)
		defer cancel()
		txt, err := c.ReadPane(ctx, pane, herdr.ReadOptions{Source: "recent_unwrapped", Lines: 400})
		return artMsg{pane: pane, rev: rev, text: txt, err: err}
	}
}

// nextArtScan picks one agent pane whose output changed since its last scan.
func (m *Model) nextArtScan() *state.PaneState {
	var best *state.PaneState
	for _, p := range m.st.Agents() {
		last, seen := m.artScanAt[p.PaneID]
		if seen && m.artRev[p.PaneID] == p.Revision {
			continue
		}
		if seen && m.now.Sub(last) < 4*time.Second {
			continue
		}
		if best == nil || last.Before(m.artScanAt[best.PaneID]) {
			best = p
		}
	}
	return best
}

func openURLCmd(url string) tea.Cmd {
	return func() tea.Msg {
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" {
			cmd = exec.Command("open", url)
		} else {
			cmd = exec.Command("xdg-open", url)
		}
		err := cmd.Run()
		return actionMsg{what: "opened", target: url, err: err, level: state.LevelGood}
	}
}

func (m *Model) artifactsView(w, h int) string {
	innerW, innerH := w-4, h-2
	focused := m.panel == panelArtifacts
	list := m.arts.List()
	title := "artifacts"
	if len(list) > 0 {
		title += fmt.Sprintf(" · %d", len(list))
	}
	if len(list) == 0 {
		return panel(title, stDim.Render("links agents publish show up here\n"+stDimmer.Render("claude.ai artifacts and “published …” URLs")), w, h, focused)
	}
	if m.artCursor >= len(list) {
		m.artCursor = len(list) - 1
	}
	start := 0
	if focused && m.artCursor >= innerH {
		start = m.artCursor - innerH + 1
	}
	var lines []string
	for i := start; i < len(list) && len(lines) < innerH; i++ {
		a := list[i]
		lines = append(lines, m.artifactLine(a, innerW, focused && i == m.artCursor))
	}
	return panel(title, joinLines(lines), w, h, focused)
}

func artifactTitle(a artifacts.Artifact) string {
	if a.Title != "" {
		return a.Title
	}
	u := strings.TrimPrefix(strings.TrimPrefix(a.URL, "https://"), "http://")
	if i := strings.LastIndex(u, "/"); i >= 0 && i < len(u)-1 {
		tail := u[i+1:]
		if len(tail) > 12 {
			tail = tail[:12] + "…"
		}
		return tail
	}
	return truncate(u, 24)
}

func (m *Model) artifactLine(a artifacts.Artifact, w int, sel bool) string {
	t := stDimmer.Render(hhmm(a.LastSeen))
	ws := stWS.Render(m.st.WorkspaceLabel(a.WorkspaceID))
	title := stFg.Render(artifactTitle(a))
	host := ""
	if strings.HasPrefix(a.URL, "https://claude.ai/") {
		host = stDimmer.Render("claude")
	} else {
		u := strings.TrimPrefix(strings.TrimPrefix(a.URL, "https://"), "http://")
		if i := strings.Index(u, "/"); i > 0 {
			u = u[:i]
		}
		host = stDimmer.Render(u)
	}
	line := " " + t + " " + ws + stDimmer.Render(" › ") + title
	line = placeLR(line, stNvim.Render("↗ ")+host+" ", w)
	if sel {
		return withBg(line, w)
	}
	return pad(line, w)
}
