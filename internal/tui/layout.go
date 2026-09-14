package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/neo-herd-sidecar/internal/config"
	"github.com/jamescalam/neo-herd-sidecar/internal/layout"
	"github.com/jamescalam/neo-herd-sidecar/internal/state"
)

// Panel ids as they appear in the layout config, per focusable Panel. git
// draws but never takes focus, so it has no Panel.
var panelID = map[Panel]string{
	panelList:      "herdr.agents",
	panelInbox:     "herdr.review",
	panelArtifacts: "herdr.artifacts",
	panelActivity:  "herdr.activity",
	panelTerm:      "shell",
}

var panelOf = func() map[string]Panel {
	m := map[string]Panel{}
	for p, id := range panelID {
		m[id] = p
	}
	return m
}()

// useConfig installs a layout config, applying what the runtime decides:
// --no-shell hides the shell and the git summary (the "left column").
func (m *Model) useConfig(c *config.Config) {
	m.ui = c
	m.tree = c.Tree.Clone()
	m.tree.SetEnabled("shell", m.terms != nil)
	m.tree.SetEnabled("git", m.terms != nil)
}

// reloadConfig re-reads the config file; a broken file keeps the old layout.
func (m *Model) reloadConfig() {
	c, err := config.Load(m.ui.Path)
	if err != nil {
		m.flashMsg("config: "+err.Error(), state.LevelBad)
		m.st.Log(state.LevelBad, "config: "+err.Error(), "", "")
		return
	}
	m.useConfig(c)
	if c.FromFile {
		m.flashMsg("layout reloaded from "+c.Path, state.LevelGood)
	} else {
		m.flashMsg("no config file at "+c.Path+" — built-in layout", state.LevelInfo)
	}
}

// focusable lists the focusable panels visible in the last View, in reading
// order — the tab cycle.
func (m *Model) focusable() []Panel {
	var out []Panel
	for _, id := range m.geom.res.Order {
		if p, ok := panelOf[id]; ok {
			out = append(out, p)
		}
	}
	return out
}

// cyclePanel moves focus d steps through the visible panels.
func (m *Model) cyclePanel(d int) {
	ps := m.focusable()
	if len(ps) == 0 {
		return
	}
	at := -1
	for i, p := range ps {
		if p == m.panel {
			at = i
			break
		}
	}
	if at < 0 {
		m.panel = ps[0]
		return
	}
	m.panel = ps[((at+d)%len(ps)+len(ps))%len(ps)]
}

// ensureFocus keeps focus on a panel that is actually on screen.
func (m *Model) ensureFocus() {
	if m.geom.has(panelID[m.panel]) {
		return
	}
	if m.geom.has("herdr.agents") {
		m.panel = panelList
		return
	}
	if ps := m.focusable(); len(ps) > 0 {
		m.panel = ps[0]
	}
}

// renderNode draws a node of the resolved layout into exactly its rect:
// leaves through the panel registry, splits by joining their children.
func (m *Model) renderNode(name string, res *layout.Result) string {
	r, ok := res.Rects[name]
	if !ok {
		return ""
	}
	n := m.tree.Nodes[name]
	if n == nil {
		return ""
	}
	if n.Leaf() {
		return fitBlock(m.renderPanel(name, r.W, r.H), r.W, r.H)
	}
	var parts []string
	for _, c := range n.Children {
		if s := m.renderNode(c, res); s != "" {
			parts = append(parts, s)
		}
	}
	var out string
	if n.Direction == "row" {
		out = lipgloss.JoinHorizontal(lipgloss.Top, parts...)
	} else {
		out = lipgloss.JoinVertical(lipgloss.Left, parts...)
	}
	return fitBlock(out, r.W, r.H)
}

// renderPanel is the registry: config panel id → its view.
func (m *Model) renderPanel(id string, w, h int) string {
	switch id {
	case "herdr.agents":
		return m.listView(w, h)
	case "herdr.review":
		return m.inboxView(w, h)
	case "herdr.artifacts":
		return m.artifactsView(w, h)
	case "herdr.activity":
		return m.activityView(w, h)
	case "shell":
		return m.termView(w, h)
	case "git":
		return m.gitView(w, h)
	}
	return panel(id, stDim.Render("unknown panel"), w, h, false)
}
