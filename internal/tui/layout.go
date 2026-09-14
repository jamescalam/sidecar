package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/layout"
	"github.com/jamescalam/sidecar/internal/state"
)

// Panel ids as they appear in the layout config, per focusable Panel. git
// draws but never takes focus, so it has no Panel.
var panelID = map[Panel]string{
	panelList:      "herdr.list",
	panelInbox:     "neoherdr.inbox",
	panelArtifacts: "herdr.artifacts",
	panelActivity:  "activity",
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
	if m.ui != nil && m.progs != nil {
		for id := range m.ui.Programs {
			if _, still := c.Programs[id]; !still {
				if key, ok := m.progKeys[id]; ok {
					m.progs.Drop(key)
					delete(m.progKeys, id)
				}
			}
		}
	}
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

// focusTarget is one focusable panel: a built-in Panel, or panelProgram
// with the program panel's id.
type focusTarget struct {
	panel Panel
	id    string
}

// focusable lists the focusable panels visible in the last View, in reading
// order — the tab cycle. Program panels are focusable; git is not.
func (m *Model) focusable() []focusTarget {
	var out []focusTarget
	for _, id := range m.geom.res.Order {
		if p, ok := panelOf[id]; ok {
			out = append(out, focusTarget{panel: p, id: id})
		} else if m.isProgram(id) {
			out = append(out, focusTarget{panel: panelProgram, id: id})
		}
	}
	return out
}

// currentFocusID is the layout id of the focused panel.
func (m *Model) currentFocusID() string {
	if m.panel == panelProgram {
		return m.progID
	}
	return panelID[m.panel]
}

func (m *Model) setFocus(t focusTarget) {
	m.panel = t.panel
	if t.panel == panelProgram {
		m.progID = t.id
	}
	if t.panel != panelTerm && t.panel != panelProgram {
		m.termSel, m.termSelActive = nil, false
	}
}

// cyclePanel moves focus d steps through the visible panels.
func (m *Model) cyclePanel(d int) {
	ts := m.focusable()
	if len(ts) == 0 {
		return
	}
	cur := m.currentFocusID()
	at := -1
	for i, t := range ts {
		if t.id == cur {
			at = i
			break
		}
	}
	if at < 0 {
		m.setFocus(ts[0])
		return
	}
	m.setFocus(ts[((at+d)%len(ts)+len(ts))%len(ts)])
}

// ensureFocus keeps focus on a panel that is actually on screen.
func (m *Model) ensureFocus() {
	if m.geom.has(m.currentFocusID()) {
		return
	}
	if m.geom.has("herdr.list") {
		m.panel = panelList
		return
	}
	if ts := m.focusable(); len(ts) > 0 {
		m.setFocus(ts[0])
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

// herdrOn / nvimOn report whether the herdr and neoherdr extensions are
// installed; herdr features (client, herd list, window steering) and the
// Neovim link are inert without them.
func (m *Model) herdrOn() bool { return m.ui != nil && m.ui.Enabled("herdr") }
func (m *Model) nvimOn() bool  { return m.ui != nil && m.ui.Enabled("neoherdr") }

// renderPanel is the registry: config panel id → its view.
func (m *Model) renderPanel(id string, w, h int) string {
	switch id {
	case "herdr.list":
		return m.listView(w, h)
	case "neoherdr.inbox":
		return m.inboxView(w, h)
	case "herdr.artifacts":
		return m.artifactsView(w, h)
	case "activity":
		return m.activityView(w, h)
	case "shell":
		return m.termView(w, h)
	case "git":
		return m.gitView(w, h)
	}
	if m.isProgram(id) {
		return m.programView(id, w, h)
	}
	return panel(id, stDim.Render("unknown panel"), w, h, false)
}
