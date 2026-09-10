package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/neo-herd-sidecar/internal/herdr"
	"github.com/jamescalam/neo-herd-sidecar/internal/state"
)

const (
	minWidth   = 30
	minHeight  = 12
	activityH  = 7 // including borders
	headerH    = 2
	footerH    = 1
	inboxMinH  = 5
	inboxFrac  = 0.20
	artMinH    = 5
	artFrac    = 0.20
	gitH       = 6 // including borders
	twoColMinW = 100
	rightMinW  = 36
	rightMaxW  = 64
	rightFrac  = 0.36
)

// View composes the screen. Wide windows get two columns: the shell for the
// active workspace over its git summary on the left, the herd list over the
// inbox and artifacts on the right; activity runs across the bottom. Narrow
// windows stack herd, inbox and artifacts in one column. Chats live in the
// herdr window this sidecar steers.
func (m *Model) View() string {
	if !m.ready {
		return stDim.Render("starting…")
	}
	if m.w < minWidth || m.h < minHeight {
		return stDim.Render(fmt.Sprintf("herd sidecar needs at least %dx%d (now %dx%d)", minWidth, minHeight, m.w, m.h))
	}
	w, h := m.w, m.h
	m.layout()
	g := geometry{}
	bodyH := h - headerH - footerH - activityH
	if bodyH < 10 {
		bodyH = 10
	}
	g.actY, g.actH = headerH+bodyH+1, activityH-2
	g.twoCol = m.terms != nil && w >= twoColMinW

	// Right (or only) column: herd over inbox over artifacts.
	colW := w
	colX := 0
	if g.twoCol {
		colW = max(rightMinW, min(int(float64(w)*rightFrac), rightMaxW))
		colX = w - colW
	}
	// Short windows drop the artifacts panel, then the inbox, before the herd
	// list would fall under eight rows.
	inboxH := max(inboxMinH, int(float64(bodyH)*inboxFrac))
	artH := max(artMinH, int(float64(bodyH)*artFrac))
	if bodyH-inboxH-artH < 8 {
		artH = 0
	}
	if bodyH-inboxH-artH < 8 {
		inboxH = 0
	}
	listH := bodyH - inboxH - artH
	g.rightX, g.rightW = colX, colW
	g.listX, g.listY, g.listW, g.listH = colX+2, headerH+1, colW-4, listH-2
	parts := []string{m.listView(colW, listH)}
	if inboxH > 0 {
		g.inboxY, g.inboxH = headerH+listH+1, inboxH-2
		parts = append(parts, m.inboxView(colW, inboxH))
	}
	if artH > 0 {
		g.artY, g.artH = headerH+listH+inboxH+1, artH-2
		parts = append(parts, m.artifactsView(colW, artH))
	}
	column := lipgloss.JoinVertical(lipgloss.Left, parts...)

	var body string
	if g.twoCol {
		leftW := w - colW
		termH := bodyH - gitH
		g.termX, g.termY, g.termW, g.termH = 2, headerH+1, leftW-4, termH-2
		g.gitY, g.gitH = headerH+termH+1, gitH-2
		left := lipgloss.JoinVertical(lipgloss.Left, m.termView(leftW, termH), m.gitView(leftW, gitH))
		body = lipgloss.JoinHorizontal(lipgloss.Top, left, column)
	} else {
		body = column
	}
	m.geom = g

	header := m.headerView(w)
	activity := m.activityView(w, activityH)
	footer := m.footerView(w)
	base := fitBlock(lipgloss.JoinVertical(lipgloss.Left, header, body, activity, footer), w, h)
	if m.mode == modeOutput {
		return fitBlock(lipgloss.JoinVertical(lipgloss.Left, m.outputScreen(w, h-1), footer), w, h)
	}
	if ov := m.overlayView(); ov != "" {
		return overlay(base, ov, w, h)
	}
	return base
}

// outputScreen is the full-screen recent-output viewer.
func (m *Model) outputScreen(w, h int) string {
	p := m.selectedPane()
	name := "output"
	if p != nil {
		name = p.DisplayName() + " · recent output"
	}
	pct := fmt.Sprintf("%3.0f%%", m.outputVP.ScrollPercent()*100)
	if m.outputBusy {
		pct = "reading…"
	}
	return panel(name+stDimmer.Render("  "+pct), m.outputVP.View(), w, h, true)
}

// layout sizes the inputs and the output viewport for the current window.
func (m *Model) layout() {
	aw := max(20, min(m.w-12, 100))
	if m.area.Width() != aw {
		m.area.SetWidth(aw)
	}
	ah := min(10, max(3, m.h/3))
	if m.area.Height() != ah {
		m.area.SetHeight(ah)
	}
	m.outputVP.Width = max(10, m.w-4)
	m.outputVP.Height = max(3, m.h-3)
	if m.mode == modeFilter {
		m.input.Width = 0
	} else {
		m.input.Width = max(10, min(m.w-16, 56))
	}
}

// fitBlock pads/clips a block to exactly w×h cells.
func fitBlock(s string, w, h int) string {
	lines := splitLines(s)
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i, l := range lines {
		lines[i] = pad(l, w)
	}
	return joinLines(lines)
}

// ── Header ───────────────────────────────────────────────────────────────────

// headerView adapts to the column width: the wider the window, the more
// detail (session, version, Neovim's file) it carries.
func (m *Model) headerView(w int) string {
	wide := w >= 80
	sep := stDimmer.Render("  │  ")
	if !wide {
		sep = stDimmer.Render(" │ ")
	}
	brand := stBrand.Render("◆ herd sidecar")
	if w < 60 {
		brand = stBrand.Render("◆ herd")
	}
	session := nz(m.cfg.Session, "default")
	var herdrPart string
	switch {
	case !m.st.Connected:
		herdrPart = stBad.Render("herdr ○ down")
	case m.st.Live:
		herdrPart = stGood.Render("herdr ● live")
	default:
		herdrPart = stWarn.Render("herdr ● polling")
	}
	if wide && m.st.Connected {
		herdrPart += stDim.Render("  v" + m.st.Version + " · " + session)
	} else if !m.st.Connected && wide {
		herdrPart += stDim.Render("  " + session)
	}
	if m.herdrPID != 0 {
		herdrPart += stDimmer.Render(" ▣")
	}
	var nvimPart string
	if m.st.Nvim.Connected {
		n := ""
		if m.st.Nvim.Clients > 1 {
			n = fmt.Sprintf(" ×%d", m.st.Nvim.Clients)
		}
		nvimPart = stNvim.Render("nvim ● linked" + n)
		if m.st.Nvim.File != "" && w >= 110 {
			loc := shortPath(m.st.Nvim.File, 2)
			if m.st.Nvim.Line > 0 {
				loc += fmt.Sprintf(":%d", m.st.Nvim.Line)
			}
			nvimPart += stDim.Render("  " + loc)
		}
	} else if m.srv != nil {
		nvimPart = stDimmer.Render("nvim ○ unlinked")
	} else {
		nvimPart = stDimmer.Render("presence off")
	}
	right := ""
	if w >= 56 {
		right = stClock.Render(clock(m.now))
	}
	line1 := placeLR(brand+sep+herdrPart+sep+nvimPart, right, w)

	counts := m.st.Counts()
	var parts []string
	order := []herdr.AgentStatus{herdr.StatusWorking, herdr.StatusBlocked, herdr.StatusIdle, herdr.StatusDone, herdr.StatusUnknown}
	for _, s := range order {
		n := counts[s]
		if n == 0 {
			continue
		}
		label := statusWord(s)
		if w < 70 {
			label = ""
		}
		parts = append(parts, statusStyle(s).Render(strings.TrimSpace(fmt.Sprintf("%s %d %s", statusGlyph(s, true), n, label))))
	}
	shells := 0
	for _, ps := range m.st.Panes {
		if !ps.IsAgent() {
			shells++
		}
	}
	if shells > 0 && w >= 70 {
		parts = append(parts, stDimmer.Render(fmt.Sprintf("· %d shell", shells)))
	}
	if len(parts) == 0 {
		parts = append(parts, stDim.Render("no agents in this session"))
	}
	left2 := " " + strings.Join(parts, "  ")
	var right2 string
	if blocked := m.st.Blocked(); len(blocked) > 0 {
		names := make([]string, 0, len(blocked))
		for _, b := range blocked {
			names = append(names, b.DisplayName())
		}
		label := "needs you ▸ " + strings.Join(names, ", ")
		if m.blink {
			right2 = stBad.Render(label)
		} else {
			right2 = lipgloss.NewStyle().Foreground(colErr).Render(label)
		}
	} else if m.st.Nvim.Connected && m.st.Nvim.Workspace != "" {
		right2 = stNvim.Render("nvim ▸ " + m.st.WorkspaceLabel(m.st.Nvim.Workspace))
	} else if m.filter != "" {
		right2 = stFilter.Render("filter: " + m.filter)
	} else {
		right2 = stDimmer.Render("? help")
	}
	line2 := placeLR(left2, right2, w)
	return line1 + "\n" + line2
}

// placeLR puts left and right on one line of width w.
func placeLR(left, right string, w int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw+1 > w {
		left = truncate(left, max(0, w-rw-1))
		lw = lipgloss.Width(left)
	}
	return left + repeat(" ", max(1, w-lw-rw)) + right
}

// ── Herd list ────────────────────────────────────────────────────────────────

func (m *Model) listView(w, h int) string {
	innerW, innerH := w-4, h-2
	title := "herd"
	if m.filter != "" {
		title = "herd · /" + m.filter
	}
	if m.mode == modeFilter {
		title = "herd · " + m.input.View()
	}
	agents := len(m.st.Agents())
	if agents > 0 {
		title += fmt.Sprintf(" · %d", agents)
	}
	lines, starts := m.listLines(innerW)
	m.rowStart = starts
	if len(lines) == 0 {
		var hint string
		switch {
		case !m.st.Connected:
			hint = "herdr server is down\n\nS  start it\nR  retry"
		case m.filter != "":
			hint = "nothing matches /" + m.filter + "\n\nesc  clear filter"
		default:
			hint = "no agents yet\n\nn  new chat in a workspace\nw  new workspace\nH  herdr window"
		}
		return panel(title, stDim.Render(hint), w, h, m.panel == panelList)
	}
	// Keep the cursor visible.
	if m.cursor < len(starts) {
		cs := starts[m.cursor]
		ce := len(lines)
		if m.cursor+1 < len(starts) {
			ce = starts[m.cursor+1]
		}
		if cs < m.listOffset {
			m.listOffset = cs
		}
		if ce > m.listOffset+innerH {
			m.listOffset = ce - innerH
		}
	}
	if m.listOffset > max(0, len(lines)-innerH) {
		m.listOffset = max(0, len(lines)-innerH)
	}
	if m.listOffset < 0 {
		m.listOffset = 0
	}
	end := min(len(lines), m.listOffset+innerH)
	body := joinLines(lines[m.listOffset:end])
	if len(lines) > innerH {
		title += stDimmer.Render(fmt.Sprintf(" %d–%d/%d", m.listOffset+1, end, len(lines)))
	}
	return panel(title, body, w, h, m.panel == panelList)
}

// listLines renders every row; starts[i] is the first line of row i. The row
// whose pane herdr's window is SHOWING carries the accent bar wherever the
// cursor is; the cursor itself is a › marker when it sits elsewhere.
func (m *Model) listLines(w int) ([]string, []int) {
	var lines []string
	starts := make([]int, 0, len(m.rows))
	shown := m.st.FocusedPaneID
	for i, r := range m.rows {
		starts = append(starts, len(lines))
		cursor := i == m.cursor && m.panel == panelList
		if r.kind == rowWorkspace {
			if i > 0 {
				lines = append(lines, "") // breathing room between workspace groups
			}
			open := r.collapsed && shown != "" && m.paneInWorkspace(shown, r.ws.WorkspaceID)
			lines = append(lines, m.workspaceLine(r, w, cursor, open))
			continue
		}
		lines = append(lines, m.paneLines(r, w, cursor, r.pane.PaneID == shown)...)
	}
	return lines, starts
}

// gutter is the one-cell marker column: accent bar for the pane herdr shows,
// › for the cursor, blank otherwise.
func gutter(cursor, open bool) string {
	switch {
	case open:
		return stSelBar.Render("▎")
	case cursor:
		return lipgloss.NewStyle().Foreground(colAccent).Render("›")
	}
	return " "
}

func (m *Model) workspaceLine(r row, w int, cursor, open bool) string {
	var st lipgloss.Style
	if r.pinned {
		st = stWSPinned
	} else {
		st = stWS
	}
	arrow := "▾ "
	if r.collapsed {
		arrow = "▸ "
	}
	label := fmt.Sprintf("%d %s", r.ws.Number, r.ws.Label)
	var counts []string
	for _, k := range []herdr.AgentStatus{herdr.StatusBlocked, herdr.StatusWorking, herdr.StatusIdle, herdr.StatusDone, herdr.StatusUnknown} {
		if n := r.counts[k]; n > 0 {
			counts = append(counts, statusStyle(k).Render(statusGlyph(k, true)+strconv.Itoa(n)))
		}
	}
	var tags []string
	if r.ws.Worktree != nil && r.ws.Worktree.Branch != "" && w >= 44 {
		tags = append(tags, stDimmer.Render(" "+r.ws.Worktree.Branch))
	}
	if r.ws.WorkspaceID == m.st.FocusedWorkspaceID {
		tags = append(tags, stDim.Render("herdr"))
	}
	if r.pinned {
		tags = append(tags, stNvimTag.Render(" nvim "))
	}
	left := st.Render(arrow + label)
	if len(counts) > 0 {
		left += "  " + strings.Join(counts, " ")
	}
	right := strings.Join(tags, " ")
	line := placeLR(left, right, w-1)
	if cursor || open {
		return gutter(cursor, open) + withBg(line, w-1)
	}
	return " " + pad(line, w-1)
}

func (m *Model) paneLines(r row, w int, cursor, open bool) []string {
	p := r.pane
	st := p.Status()
	glyph := statusStyle(st).Render(statusGlyph(st, m.blink || st != herdr.StatusBlocked))
	name := p.DisplayName()
	since := m.sinceLabel(p)
	nameStyle := stTitle
	if !p.IsAgent() {
		nameStyle = stDimmer
	}
	hl := cursor || open
	if m.dense {
		right := stProg.Render(p.Program())
		if since != "" {
			right += stDim.Render("  " + since)
		}
		avail := w - 4 - lipgloss.Width(right)
		line := " " + glyph + " " + nameStyle.Render(truncate(name, max(4, avail)))
		line = placeLR(line, right, w-1)
		if hl {
			return []string{gutter(cursor, open) + withBg(line, w-1)}
		}
		return []string{" " + pad(line, w-1)}
	}
	right := stDim.Render(since)
	avail := w - 4 - lipgloss.Width(right)
	line1 := " " + glyph + " " + nameStyle.Render(truncate(name, max(4, avail)))
	line1 = placeLR(line1, right, w-1)
	var meta []string
	meta = append(meta, stProg.Render(p.Program()))
	if p.IsAgent() {
		meta = append(meta, statusStyle(st).Render(statusWord(st)))
	}
	if t := m.st.TabLabel(p.TabID); t != "" {
		meta = append(meta, stDimmer.Render("tab "+t))
	}
	for _, v := range p.StateLabels {
		if v != "" {
			meta = append(meta, stWarn.Render(v))
			break
		}
	}
	line2 := "   " + strings.Join(meta, stDimmer.Render(" · "))
	line2 = pad(truncate(line2, w-1), w-1)
	if hl {
		g := gutter(cursor, open)
		return []string{g + withBg(line1, w-1), g + withBg(line2, w-1)}
	}
	return []string{" " + pad(line1, w-1), " " + pad(line2, w-1)}
}

// sinceLabel renders time-in-state; a "+" marks a lower bound (the pane was
// already in this state when the sidecar started watching).
func (m *Model) sinceLabel(p *state.PaneState) string {
	if p.Since.IsZero() || !p.IsAgent() {
		return ""
	}
	age := m.now.Sub(p.Since)
	if p.SinceApprox {
		if age < time.Minute {
			return ""
		}
		return humanDur(age) + "+"
	}
	return humanDur(age)
}

// withBg paints the selected-row background under an already-styled line by
// re-applying the background after every SGR reset.
func withBg(line string, w int) string {
	line = pad(line, w)
	bg := "\x1b[48;2;28;23;64m"
	out := strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+bg)
	return bg + out + "\x1b[0m"
}

// ── Inbox ────────────────────────────────────────────────────────────────────

func (m *Model) inboxView(w, h int) string {
	innerW, innerH := w-4, h-2
	focused := m.panel == panelInbox
	n := len(m.st.Inbox)
	title := "inbox"
	if n > 0 {
		title += fmt.Sprintf(" · %d", n)
	}
	if n == 0 {
		hint := "review comments fired from Neovim land here\n" + stDimmer.Render("<leader>hs in nvim · p prompts from here")
		return panel(title, stDim.Render(hint), w, h, focused)
	}
	if m.inboxCursor >= n {
		m.inboxCursor = n - 1
	}
	var lines []string
	start := 0
	if focused && m.inboxCursor >= innerH {
		start = m.inboxCursor - innerH + 1
	}
	for i := start; i < n && len(lines) < innerH; i++ {
		it := m.inboxAt(i)
		lines = append(lines, m.inboxLine(*it, innerW, focused && i == m.inboxCursor))
	}
	return panel(title, joinLines(lines), w, h, focused)
}

func (m *Model) inboxLine(it state.InboxItem, w int, sel bool) string {
	t := stDimmer.Render(hhmm(it.Time))
	var what string
	if it.Count > 0 {
		what = stNvim.Render(fmt.Sprintf("%d✎", it.Count))
	} else {
		what = stNvim.Render("✎")
	}
	arrow := stDimmer.Render(" → ")
	target := stFg.Render(truncate(it.TargetName, max(8, w/3)))
	var res string
	switch {
	case !it.OK:
		res = stBad.Render("✗ " + truncate(it.Err, 24))
	case len(it.Timeline) == 0 && it.Watch:
		res = stDim.Render("… delivered")
	case len(it.Timeline) == 0:
		res = stGood.Render("✓")
	default:
		var parts []string
		for _, s := range it.Timeline {
			parts = append(parts, statusStyle(s).Render(statusGlyph(s, true)+" "+string(s)))
		}
		if len(parts) > 3 {
			parts = parts[len(parts)-3:]
		}
		res = strings.Join(parts, stDimmer.Render(" ▸ "))
	}
	src := ""
	if it.Source != "" && it.Source != "nvim" {
		src = stDimmer.Render(" " + it.Source)
	}
	line := " " + t + " " + what + src + arrow + target
	line = placeLR(line, res+" ", w)
	if sel {
		return withBg(line, w)
	}
	return pad(line, w)
}

// ── Activity ─────────────────────────────────────────────────────────────────

func (m *Model) activityView(w, h int) string {
	innerW, innerH := w-4, h-2
	focused := m.panel == panelActivity
	n := len(m.st.Activity)
	title := "activity"
	if n == 0 {
		return panel(title, stDim.Render("nothing yet"), w, h, focused)
	}
	maxOff := max(0, n-innerH)
	if m.actOffset > maxOff {
		m.actOffset = maxOff
	}
	end := n - m.actOffset
	start := max(0, end-innerH)
	if m.actOffset > 0 {
		title += stDimmer.Render(fmt.Sprintf(" ↑%d", m.actOffset))
	}
	var lines []string
	for _, e := range m.st.Activity[start:end] {
		lines = append(lines, activityLine(e, innerW))
	}
	return panel(title, joinLines(lines), w, h, focused)
}

func activityLine(e state.Entry, w int) string {
	var st lipgloss.Style
	glyph := "·"
	switch e.Level {
	case state.LevelGood:
		st, glyph = stGood, "✓"
	case state.LevelWarn:
		st, glyph = stWarn, "●"
	case state.LevelBad:
		st, glyph = stBad, "◉"
	case state.LevelNvim:
		st, glyph = stNvim, "▸"
	default:
		st = stFg
	}
	return truncate(" "+stDimmer.Render(e.Time.Format("15:04:05"))+" "+st.Render(glyph)+" "+st.Render(e.Text), w)
}

// ── Footer ───────────────────────────────────────────────────────────────────

func (m *Model) footerView(w int) string {
	var hints []string
	k := func(key, what string) string { return stKey.Render(key) + stDim.Render(" "+what) }
	switch m.mode {
	case modeFilter:
		hints = []string{k("type", "filter"), k("enter", "keep"), k("esc", "clear")}
	case modePrompt:
		hints = []string{k("enter", "send"), k("ctrl+j", "newline"), k("esc", "cancel")}
	case modeKeys, modeRename, modeNewWorkspace, modeNewChatName:
		hints = []string{k("enter", "confirm"), k("esc", "cancel")}
	case modeConfirmClose:
		hints = []string{k("y", "close"), k("n", "keep")}
	case modeNewChatKind:
		hints = []string{k("j/k", "pick agent"), k("enter", "choose"), k("esc", "cancel")}
	case modeOutput:
		hints = []string{k("j/k", "scroll"), k("ctrl+d/u", "page"), k("g/G", "top/bottom"), k("r", "reload"), k("q", "close")}
	case modeHelp:
		hints = []string{k("q", "close help")}
	case modeInboxItem:
		hints = []string{k("q", "close")}
	default:
		switch m.panel {
		case panelTerm:
			hints = []string{k("ctrl+\\", "back to herd"), stDim.Render("shell follows the workspace herdr shows")}
		case panelArtifacts:
			hints = []string{k("j/k", "move"), k("enter", "open in browser"), k("o", "go to agent"), k("tab", "next panel"), k("esc", "back")}
		case panelInbox:
			hints = []string{k("j/k", "move"), k("enter", "open"), k("o", "go to agent"), k("tab", "next panel"), k("esc", "back")}
		case panelActivity:
			hints = []string{k("j/k", "scroll"), k("G", "latest"), k("tab", "next panel"), k("esc", "back")}
		default:
			if r := m.selected(); r != nil && r.kind == rowWorkspace {
				fold := "collapse"
				if r.collapsed {
					fold = "expand"
				}
				hints = []string{k("⏎", fold), k("f", "focus in herdr"), k("n", "new chat"), k("w", "new workspace"), k("H", "herdr"), k("?", "help"), k("q", "quit")}
			} else {
				hints = []string{k("⏎", "show in herdr"), k("t", "shell"), k("H", "herdr window"), k("p", "prompt"), k("y", "enter"), k("a", "keys"), k("r", "read"), k("/", "filter"), k("?", "help"), k("q", "quit")}
			}
		}
	}
	left := " " + strings.Join(hints, stDimmer.Render("  "))
	right := ""
	if m.flash != "" && time.Now().Before(m.flashUntil) {
		var st lipgloss.Style
		switch m.flashLevel {
		case state.LevelGood:
			st = stGood
		case state.LevelWarn:
			st = stWarn
		case state.LevelBad:
			st = stBad
		case state.LevelNvim:
			st = stNvim
		default:
			st = stFg
		}
		right = st.Render(truncate(m.flash, max(12, w/3))) + " "
	} else if m.inExec {
		right = stDim.Render("in handoff ")
	}
	return placeLR(left, right, w)
}
