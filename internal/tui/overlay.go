package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jamescalam/sidecar/internal/state"
)

// overlay draws box centred over base (both are full blocks of w×h / smaller).
func overlay(base, box string, w, h int) string {
	bl := splitLines(fitBlock(base, w, h))
	ol := splitLines(box)
	bw := 0
	for _, l := range ol {
		bw = max(bw, lipgloss.Width(l))
	}
	bh := len(ol)
	x0 := max(0, (w-bw)/2)
	y0 := max(0, (h-bh)/2)
	for i, l := range ol {
		y := y0 + i
		if y >= len(bl) {
			break
		}
		left := ansi.Cut(bl[y], 0, x0)
		right := ""
		if x0+bw < w {
			right = ansi.Cut(bl[y], x0+bw, w)
		}
		bl[y] = pad(left, x0) + pad(l, bw) + right
	}
	return joinLines(bl)
}

// overlayView returns the active modal box, or "".
func (m *Model) overlayView() string {
	switch m.mode {
	case modeHelp:
		return m.helpBox()
	case modePrompt:
		p := m.st.Find(m.pendingTarget)
		name := m.pendingTarget
		if p != nil {
			name = p.DisplayName()
		}
		body := m.area.View()
		return modal("prompt → "+name, body, min(m.area.Width()+6, m.w-2), m.area.Height()+2)
	case modeKeys:
		return modal("send keys → "+m.nameOf(m.pendingTarget), m.input.View()+"\n"+stDimmer.Render("logical keys, e.g. enter · esc · ctrl+c · y"), min(m.w-4, 64), 4)
	case modeRename:
		return modal("rename "+m.nameOf(m.pendingTarget), m.input.View()+"\n"+stDimmer.Render("[a-z][a-z0-9_-]{0,31} · empty clears the name"), min(m.w-4, 64), 4)
	case modeNewWorkspace:
		return modal("new workspace", m.input.View()+"\n"+stDimmer.Render("directory for the workspace (~ ok), then pick an agent"), min(m.w-4, 72), 4)
	case modeNewChatName:
		where := "new " + m.pendingKind
		return modal(where, m.input.View()+"\n"+stDimmer.Render("agent name · enter for "+m.uniqueName(m.pendingKind)), min(m.w-4, 64), 4)
	case modeNewChatKind:
		var lines []string
		for i, k := range m.kinds {
			if i == m.kindIx {
				lines = append(lines, stButton.Render(" "+k+" "))
			} else {
				lines = append(lines, " "+stFg.Render(k))
			}
		}
		where := "which agent?"
		if m.pendingTarget != "" {
			where = "start an agent in " + m.pendingTarget
		} else if m.pendingWS != "" {
			where = "new chat in " + m.st.WorkspaceLabel(m.pendingWS)
		} else if m.pendingCwd != "" {
			where = "new workspace at " + shortPath(m.pendingCwd, 2)
		}
		h := min(len(lines), m.h-6)
		// keep the selection visible
		start := 0
		if m.kindIx >= h {
			start = m.kindIx - h + 1
		}
		return modal(where, joinLines(lines[start:min(len(lines), start+h)]), min(44, m.w-2), h+2)
	case modeConfirmClose:
		p := m.st.Find(m.pendingTarget)
		name := m.pendingTarget
		warn := ""
		if p != nil {
			name = p.DisplayName()
			if p.IsAgent() && (p.Status() == "working" || p.Status() == "blocked") {
				warn = "\n" + stWarn.Render("it is "+string(p.Status())+" right now")
			}
		}
		body := stFg.Render("close "+name+" ("+m.pendingTarget+")?") + warn + "\n\n" + stKey.Render("y") + stDim.Render(" close   ") + stKey.Render("n") + stDim.Render(" keep")
		return modal("close pane", body, min(52, m.w-2), 6)
	case modeInboxItem:
		it := m.inboxAt(m.inboxCursor)
		if it == nil {
			return ""
		}
		return modal("inbox · "+it.TargetName, inboxDetail(*it, min(m.w-8, 100)), min(m.w-4, 104), min(m.h-4, 24))
	}
	return ""
}

func inboxDetail(it state.InboxItem, w int) string {
	var lines []string
	res := stGood.Render("✓ delivered")
	if !it.OK {
		res = stBad.Render("✗ " + it.Err)
	}
	lines = append(lines, stDim.Render(it.Time.Format("15:04:05")+" · from "+it.Source+" · to "+it.Target)+"  "+res)
	if len(it.Timeline) > 0 {
		var parts []string
		for _, s := range it.Timeline {
			parts = append(parts, statusStyle(s).Render(string(s)))
		}
		lines = append(lines, stDim.Render("agent: ")+strings.Join(parts, stDimmer.Render(" ▸ ")))
	}
	lines = append(lines, "")
	if len(it.Comments) == 0 {
		if it.Preview != "" {
			lines = append(lines, stFg.Render(it.Preview))
		} else {
			lines = append(lines, stDimmer.Render("(no comment details)"))
		}
	}
	for i, c := range it.Comments {
		loc := fmt.Sprintf("%s:%d", c.File, c.S)
		if c.E > c.S {
			loc = fmt.Sprintf("%s:%d-%d", c.File, c.S, c.E)
		}
		lines = append(lines, stKey.Render(fmt.Sprintf("%d. ", i+1))+stNvim.Render(loc))
		for _, nl := range strings.Split(c.Note, "\n") {
			lines = append(lines, "   "+stFg.Render(nl))
		}
	}
	for i, l := range lines {
		lines[i] = truncate(l, w)
	}
	return joinLines(lines)
}

// modal is a titled box with a highlighted frame.
func modal(title, body string, w, h int) string {
	return panel(title, body, w, h, true)
}

func (m *Model) helpBox() string {
	col := func(pairs [][2]string) string {
		var out []string
		for _, p := range pairs {
			out = append(out, stKey.Render(padLeft(p[0], 9))+"  "+stFg.Render(p[1]))
		}
		return joinLines(out)
	}
	left := col([][2]string{
		{"j / k", "move"},
		{"g / G", "top / bottom"},
		{"] / [", "next / prev workspace"},
		{"1-9", "jump to workspace"},
		{"h / l", "collapse / expand workspace"},
		{"enter", "open the chat in the herdr window (and go there)"},
		{"", "on a workspace row: fold / unfold"},
		{"H", "open / focus the herdr window"},
		{"A", "attach here (hand this window to herdr)"},
		{"f", "focus a workspace in herdr"},
		{"p", "prompt the agent"},
		{"y / e", "send enter / esc"},
		{"a", "send keys"},
		{"r", "read recent output"},
		{"c", "rename agent"},
		{"x", "close pane"},
	})
	right := col([][2]string{
		{"n", "new chat in workspace"},
		{"w", "new workspace"},
		{"/", "filter  (esc clears)"},
		{"s", "show / hide shells"},
		{"z", "dense rows"},
		{"tab", "cycle panels"},
		{"t", "shell for the active workspace"},
		{"ctrl+\\", "leave the shell panel"},
		{"wheel", "scroll shell history (shift+↑/↓ too)"},
		{"tab", "…also reaches program panels from the config"},
		{"drag", "select in the shell → copied, cleaned"},
		{"i / b / L", "inbox / artifacts / activity"},
		{"N", "jump to nvim's workspace"},
		{"R", "refresh snapshot"},
		{"S", "start herdr server"},
		{"ctrl+r", "reload layout config"},
		{"?", "this help"},
		{"q", "quit"},
	})
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, "    ", right)
	foot := "\n" + stDimmer.Render("after A: detach with herdr's own chord (default ctrl+b q)")
	body += foot
	bw := lipgloss.Width(body) + 4
	bh := len(splitLines(body)) + 2
	return modal("keys", body, min(bw, m.w-2), min(bh, m.h-2))
}
