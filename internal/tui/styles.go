package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/neo-herd-sidecar/internal/herdr"
)

// Vector Protocol palette — the same roles cachew and stoa use, so the sidecar
// sits naturally next to them in a Ghostty window.
var (
	colAccent = lipgloss.Color("#00FF9C") // brand, focus, selected marker
	colBright = lipgloss.Color("#00ffc8") // highlights
	colLive   = lipgloss.Color("#00ff6a") // done / connected
	colBlue   = lipgloss.Color("#00b0ff") // workspace labels, nvim
	colViolet = lipgloss.Color("#d57bff") // program names, keys
	colYellow = lipgloss.Color("#fffc58") // working
	colAmber  = lipgloss.Color("#ffb454") // working (softer), warnings
	colErr    = lipgloss.Color("#ff1865") // blocked, errors
	colMuted  = lipgloss.Color("#6766b3") // dim text
	colDim    = lipgloss.Color("#4a4980") // dimmer text, shells
	colFrame  = lipgloss.Color("#372963") // panel frames
	colFrameH = lipgloss.Color("#00b0ff") // focused panel frame
	colFg     = lipgloss.Color("#EEFFFF") // body text
	colIdle   = lipgloss.Color("#9d9ccf") // idle glyph
	colSelBg  = lipgloss.Color("#1c1740") // selected row fill
	colBtnBg  = lipgloss.Color("#00ff9d")
	colBtnFg  = lipgloss.Color("#00140b")
)

var (
	stBrand    = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	stTitle    = lipgloss.NewStyle().Bold(true).Foreground(colFg)
	stFg       = lipgloss.NewStyle().Foreground(colFg)
	stDim      = lipgloss.NewStyle().Foreground(colMuted)
	stDimmer   = lipgloss.NewStyle().Foreground(colDim)
	stWS       = lipgloss.NewStyle().Bold(true).Foreground(colBlue)
	stWSPinned = lipgloss.NewStyle().Bold(true).Foreground(colBright)
	stProg     = lipgloss.NewStyle().Foreground(colViolet)
	stKey      = lipgloss.NewStyle().Bold(true).Foreground(colViolet)
	stGood     = lipgloss.NewStyle().Foreground(colLive)
	stWarn     = lipgloss.NewStyle().Foreground(colAmber)
	stBad      = lipgloss.NewStyle().Bold(true).Foreground(colErr)
	stNvim     = lipgloss.NewStyle().Foreground(colBlue)
	stSel      = lipgloss.NewStyle().Background(colSelBg)
	stSelBar   = lipgloss.NewStyle().Foreground(colAccent).Background(colSelBg)
	stButton   = lipgloss.NewStyle().Bold(true).Foreground(colBtnFg).Background(colBtnBg)
	stPanelT   = lipgloss.NewStyle().Bold(true).Foreground(colBlue)
	stPanelTF  = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	stFilter   = lipgloss.NewStyle().Foreground(colYellow)
	// The workspace Neovim is in wears this pill so it can't be missed.
	stNvimTag = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#001a2e")).Background(colBlue)
	stClock   = lipgloss.NewStyle().Foreground(colMuted)
)

// statusStyle maps an agent status to its colour.
func statusStyle(s herdr.AgentStatus) lipgloss.Style {
	switch s {
	case herdr.StatusWorking:
		return lipgloss.NewStyle().Foreground(colAmber)
	case herdr.StatusBlocked:
		return lipgloss.NewStyle().Bold(true).Foreground(colErr)
	case herdr.StatusDone:
		return lipgloss.NewStyle().Foreground(colLive)
	case herdr.StatusIdle:
		return lipgloss.NewStyle().Foreground(colIdle)
	case herdr.StatusUnknown:
		return lipgloss.NewStyle().Foreground(colViolet)
	}
	return lipgloss.NewStyle().Foreground(colDim)
}

// statusGlyph is the one-cell state marker (herdr-like).
func statusGlyph(s herdr.AgentStatus, blink bool) string {
	switch s {
	case herdr.StatusWorking:
		return "●"
	case herdr.StatusBlocked:
		if blink {
			return "◉"
		}
		return "◎"
	case herdr.StatusDone:
		return "✓"
	case herdr.StatusIdle:
		return "○"
	case herdr.StatusUnknown:
		return "?"
	}
	return "·"
}

// statusWord is the label shown next to the glyph.
func statusWord(s herdr.AgentStatus) string {
	switch s {
	case herdr.StatusBlocked:
		return "needs you"
	case "":
		return "shell"
	}
	return string(s)
}

// panel draws a rounded box whose TOTAL footprint is w×h, with a title in the
// top border. Content overflowing the box is clipped, never wrapped.
func panel(title string, body string, w, h int, focused bool) string {
	if w < 4 || h < 2 {
		return ""
	}
	frame := colFrame
	ts := stPanelT
	if focused {
		frame = colFrameH
		ts = stPanelTF
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(frame).
		Width(w-2).
		Height(h-2).
		MaxWidth(w).
		MaxHeight(h).
		Padding(0, 1)
	out := box.Render(clipBlock(body, w-4, h-2))
	if title == "" {
		return out
	}
	// Stitch the title into the top border.
	lines := splitLines(out)
	if len(lines) == 0 {
		return out
	}
	label := " " + title + " "
	maxLabel := w - 4
	if maxLabel < 3 {
		return out
	}
	label = truncate(label, maxLabel)
	lw := lipgloss.Width(label)
	top := lipgloss.NewStyle().Foreground(frame).Render("╭─") +
		ts.Render(label) +
		lipgloss.NewStyle().Foreground(frame).Render(repeat("─", w-3-lw)+"╮")
	lines[0] = top
	return joinLines(lines)
}
