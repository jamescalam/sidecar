// Package ext is the registry of the sidecar's built-in extensions. The core
// sidecar is a layout of shells, program panels, a git summary and an
// activity log; extensions add panels and integrations (herdr agents, the
// Neovim link) and are switched on per user with `sidecar install <id>`,
// which records them in the config file.
package ext

// Extension describes one built-in extension.
type Extension struct {
	ID      string
	Summary string
	// Panels are the layout panel ids the extension provides.
	Panels []string
	// Requires lists binaries expected on PATH (advisory at install time).
	Requires []string
	// Needs lists extensions that must be enabled with this one.
	Needs []string
}

// All lists every built-in extension, in display order.
var All = []Extension{
	{
		ID:       "herdr",
		Summary:  "herdr agents: the herd list, published artifacts, prompts, and steering the herdr window",
		Panels:   []string{"herdr.list", "herdr.artifacts"},
		Requires: []string{"herdr"},
	},
	{
		ID:      "neoherdr",
		Summary: "Neovim link (neo-herdr.nvim): review-comment inbox, follow Neovim's project, auto workspaces",
		Panels:  []string{"neoherdr.inbox"},
		Needs:   []string{"herdr"},
	},
}

// Find returns an extension by id.
func Find(id string) (Extension, bool) {
	for _, e := range All {
		if e.ID == id {
			return e, true
		}
	}
	return Extension{}, false
}

// PanelOwner returns the extension that provides a panel id, if any.
func PanelOwner(panel string) (Extension, bool) {
	for _, e := range All {
		for _, p := range e.Panels {
			if p == panel {
				return e, true
			}
		}
	}
	return Extension{}, false
}

// Closure returns ids plus everything they need, deduplicated, in order.
func Closure(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	var add func(string)
	add = func(id string) {
		if seen[id] {
			return
		}
		e, ok := Find(id)
		if !ok {
			return
		}
		for _, n := range e.Needs {
			add(n)
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range ids {
		add(id)
	}
	return out
}
