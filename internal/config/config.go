// Package config reads the sidecar's TOML config: which bars show, and the
// layout tree that says which panels appear where and how big. The built-in
// default (default.toml, embedded) reproduces the classic screen; a user file
// at ~/.config/sidecar/config.toml is laid over it — its [layout] and
// [[when]] replace the default tree wholesale, its [panels.*] entries merge
// field by field, so tweaking one panel's size is a three-line file.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/jamescalam/sidecar/internal/ext"
	"github.com/jamescalam/sidecar/internal/layout"
)

// AppName is the config directory under $XDG_CONFIG_HOME.
const AppName = "sidecar"

// EnvConfig overrides the config file path.
const EnvConfig = "SIDECAR_CONFIG"

//go:embed default.toml
var DefaultTOML string

// CorePanels are the sidecar's own panels. Extensions add theirs (quote dotted
// ids in TOML: [panels."herdr.list"]); see internal/ext.
var CorePanels = []string{"shell", "git", "activity"}

// Panels is the full catalogue a layout may place: core plus every extension's.
var Panels = func() []string {
	out := append([]string(nil), CorePanels...)
	for _, e := range ext.All {
		out = append(out, e.Panels...)
	}
	return out
}()

// File mirrors the TOML.
type File struct {
	Bars       Bars                 `toml:"bars"`
	Extensions map[string]ExtSpec   `toml:"extensions"`
	Layout     map[string]NodeSpec  `toml:"layout"`
	Panels     map[string]PanelSpec `toml:"panels"`
	When       []WhenSpec           `toml:"when"`
}

// ExtSpec is one [extensions.<id>] table: enabled plus the extension's own
// settings (all optional; unknown extensions are rejected).
type ExtSpec struct {
	Enabled *bool `toml:"enabled"`
	// herdr
	Session *string `toml:"session"` // herdr session ("" = default session)
	Window  *string `toml:"window"`  // herdr client window: auto | on | off
	// neoherdr
	CwdSync       *string `toml:"cwd_sync"`       // focus | reorder | both | off
	AutoWorkspace *bool   `toml:"auto_workspace"` // create a workspace + agent for new projects
	Agent         *string `toml:"agent"`          // agent kind for those
}

// ExtConfig is a resolved extension: enabled plus settings with defaults.
type ExtConfig struct {
	Enabled       bool
	Session       string
	Window        string
	CwdSync       string
	AutoWorkspace bool
	Agent         string
}

type Bars struct {
	Header *bool `toml:"header"`
	Footer *bool `toml:"footer"`
}

type NodeSpec struct {
	Direction string   `toml:"direction"`
	Size      any      `toml:"size"`
	Min       int      `toml:"min"`
	Max       int      `toml:"max"`
	Collapse  int      `toml:"collapse"`
	Children  []string `toml:"children"`
}

type PanelSpec struct {
	Size     any   `toml:"size"`
	Min      int   `toml:"min"`
	Max      int   `toml:"max"`
	Collapse int   `toml:"collapse"`
	Enabled  *bool `toml:"enabled"`

	// Program panels (any id that is not a built-in): a terminal in the
	// layout running a program of yours. `command` runs through your login
	// shell; `script` is bash run on creation (if both are set, the script
	// runs first and the command is exec'd after it). `cwd` is a path, or
	// "workspace" for one instance per herdr workspace in its directory.
	Title   string            `toml:"title"`
	Command string            `toml:"command"`
	Script  string            `toml:"script"`
	Cwd     string            `toml:"cwd"`
	Env     map[string]string `toml:"env"`
	Restart *bool             `toml:"restart"`
}

type WhenSpec struct {
	MinWidth  int    `toml:"min_width"`
	MaxWidth  int    `toml:"max_width"`
	MinHeight int    `toml:"min_height"`
	MaxHeight int    `toml:"max_height"`
	Root      string `toml:"root"`
}

// Program is a user-defined panel that hosts a program in a terminal.
type Program struct {
	ID      string
	Title   string
	Command string
	Script  string
	Cwd     string // "", a path, "~", or "workspace"
	Env     map[string]string
	Restart bool // restart automatically when it exits
}

// PerWorkspace reports whether the program gets one instance per workspace.
func (p Program) PerWorkspace() bool { return p.Cwd == "workspace" }

// Config is the resolved, validated configuration.
type Config struct {
	Header, Footer bool
	Tree           *layout.Tree
	Programs       map[string]Program   // user program panels by id
	Extensions     map[string]ExtConfig // by id; every known extension is present
	Warnings       []string             // non-fatal notes (panels hidden, …)
	Path           string               // file consulted
	FromFile       bool                 // it existed and was used
}

// Enabled reports whether an extension is switched on.
func (c *Config) Enabled(id string) bool {
	return c != nil && c.Extensions[id].Enabled
}

// Ext returns an extension's resolved settings (zero value when unknown).
func (c *Config) Ext(id string) ExtConfig {
	if c == nil {
		return ExtConfig{}
	}
	return c.Extensions[id]
}

// Path resolves the config file: explicit flag, $SIDECAR_CONFIG, then
// $XDG_CONFIG_HOME/sidecar/config.toml (~/.config when unset).
func Path(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if p := os.Getenv(EnvConfig); p != "" {
		return p
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "."
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, AppName, "config.toml")
}

// Default is the embedded configuration.
func Default() *Config {
	f, err := parse(DefaultTOML)
	if err != nil {
		panic("embedded default.toml: " + err.Error())
	}
	c, err := Build(f)
	if err != nil {
		panic("embedded default.toml: " + err.Error())
	}
	c.Path = Path("")
	return c
}

// Load reads path over the defaults. A missing file yields the defaults.
func Load(path string) (*Config, error) {
	def, err := parse(DefaultTOML)
	if err != nil {
		return nil, fmt.Errorf("embedded default.toml: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c, err := Build(def)
			if err != nil {
				return nil, err
			}
			c.Path = path
			return c, nil
		}
		return nil, err
	}
	c, err := Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Path = path
	c.FromFile = true
	return c, nil
}

// Parse builds a Config from user TOML laid over the defaults.
func Parse(text string) (*Config, error) {
	def, err := parse(DefaultTOML)
	if err != nil {
		return nil, fmt.Errorf("embedded default.toml: %w", err)
	}
	user, err := parse(text)
	if err != nil {
		return nil, err
	}
	return Build(merge(def, user))
}

func parse(text string) (File, error) {
	var f File
	d := toml.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			row, col := de.Position()
			return f, fmt.Errorf("line %d:%d: %s", row, col, de.Error())
		}
		var se *toml.StrictMissingError
		if errors.As(err, &se) {
			return f, fmt.Errorf("unknown key: %s", strings.TrimSpace(se.String()))
		}
		return f, err
	}
	return f, nil
}

func merge(def, user File) File {
	out := def
	if user.Bars.Header != nil {
		out.Bars.Header = user.Bars.Header
	}
	if user.Bars.Footer != nil {
		out.Bars.Footer = user.Bars.Footer
	}
	if len(user.Layout) > 0 {
		out.Layout = user.Layout
		out.When = user.When // a new tree brings its own variants (or none)
	} else if len(user.When) > 0 {
		out.When = user.When
	}
	exts := make(map[string]ExtSpec, len(def.Extensions)+len(user.Extensions))
	for id, e := range def.Extensions {
		exts[id] = e
	}
	for id, e := range user.Extensions {
		base := exts[id]
		if e.Enabled != nil {
			base.Enabled = e.Enabled
		}
		if e.Session != nil {
			base.Session = e.Session
		}
		if e.Window != nil {
			base.Window = e.Window
		}
		if e.CwdSync != nil {
			base.CwdSync = e.CwdSync
		}
		if e.AutoWorkspace != nil {
			base.AutoWorkspace = e.AutoWorkspace
		}
		if e.Agent != nil {
			base.Agent = e.Agent
		}
		exts[id] = base
	}
	out.Extensions = exts
	panels := make(map[string]PanelSpec, len(def.Panels)+len(user.Panels))
	for id, p := range def.Panels {
		panels[id] = p
	}
	for id, p := range user.Panels {
		base := panels[id]
		if p.Size != nil {
			base.Size = p.Size
		}
		if p.Min > 0 {
			base.Min = p.Min
		}
		if p.Max > 0 {
			base.Max = p.Max
		}
		if p.Collapse > 0 {
			base.Collapse = p.Collapse
		}
		if p.Enabled != nil {
			base.Enabled = p.Enabled
		}
		if p.Title != "" {
			base.Title = p.Title
		}
		if p.Command != "" {
			base.Command = p.Command
		}
		if p.Script != "" {
			base.Script = p.Script
		}
		if p.Cwd != "" {
			base.Cwd = p.Cwd
		}
		if len(p.Env) > 0 {
			base.Env = p.Env
		}
		if p.Restart != nil {
			base.Restart = p.Restart
		}
		panels[id] = base
	}
	out.Panels = panels
	return out
}

func known(id string) bool {
	for _, p := range Panels {
		if p == id {
			return true
		}
	}
	return false
}

// resolveExtensions validates [extensions] and applies defaults and Needs.
func resolveExtensions(f File) (map[string]ExtConfig, error) {
	out := map[string]ExtConfig{}
	for id := range f.Extensions {
		if _, ok := ext.Find(id); !ok {
			var ids []string
			for _, e := range ext.All {
				ids = append(ids, e.ID)
			}
			return nil, fmt.Errorf("extensions.%s: unknown extension (available: %s)", id, strings.Join(ids, ", "))
		}
	}
	var enabled []string
	for _, e := range ext.All {
		spec := f.Extensions[e.ID]
		c := ExtConfig{Session: "", Window: "auto", CwdSync: "focus", AutoWorkspace: true, Agent: "claude"}
		if spec.Enabled != nil && *spec.Enabled {
			enabled = append(enabled, e.ID)
		}
		if spec.Session != nil {
			c.Session = *spec.Session
		}
		if spec.Window != nil {
			switch *spec.Window {
			case "auto", "on", "off":
				c.Window = *spec.Window
			default:
				return nil, fmt.Errorf("extensions.%s.window: want auto, on or off", e.ID)
			}
		}
		if spec.CwdSync != nil {
			switch *spec.CwdSync {
			case "focus", "reorder", "both", "off":
				c.CwdSync = *spec.CwdSync
			default:
				return nil, fmt.Errorf("extensions.%s.cwd_sync: want focus, reorder, both or off", e.ID)
			}
		}
		if spec.AutoWorkspace != nil {
			c.AutoWorkspace = *spec.AutoWorkspace
		}
		if spec.Agent != nil && *spec.Agent != "" {
			c.Agent = *spec.Agent
		}
		out[e.ID] = c
	}
	// An extension pulls in what it needs.
	for _, id := range ext.Closure(enabled) {
		c := out[id]
		c.Enabled = true
		out[id] = c
	}
	return out, nil
}

// Build turns a File into a validated Config.
func Build(f File) (*Config, error) {
	exts, err := resolveExtensions(f)
	if err != nil {
		return nil, err
	}
	t := &layout.Tree{Nodes: map[string]*layout.Node{}, Root: "root"}
	programs := map[string]Program{}
	for id, p := range f.Panels {
		if known(id) {
			if p.Command != "" || p.Script != "" {
				return nil, fmt.Errorf("panels.%s: built-in panels cannot run a command; pick another id", id)
			}
			continue
		}
		if p.Command == "" && p.Script == "" {
			return nil, fmt.Errorf("panels.%s: unknown panel — built-ins are %s; a program panel needs `command` or `script`", id, strings.Join(Panels, ", "))
		}
		if strings.ContainsAny(id, " \t/") {
			return nil, fmt.Errorf("panels.%s: program panel ids cannot contain spaces or slashes", id)
		}
		if _, isSplit := f.Layout[id]; isSplit {
			return nil, fmt.Errorf("panels.%s: %q is also a split name", id, id)
		}
		prog := Program{ID: id, Title: p.Title, Command: p.Command, Script: p.Script, Cwd: p.Cwd, Env: p.Env}
		if prog.Title == "" {
			prog.Title = id
		}
		if p.Restart != nil {
			prog.Restart = *p.Restart
		}
		programs[id] = prog
		size, err := layout.ParseSize(p.Size)
		if err != nil {
			return nil, fmt.Errorf("panels.%s.size: %w", id, err)
		}
		t.Nodes[id] = &layout.Node{
			Size: size, Min: p.Min, Max: p.Max, Collapse: p.Collapse,
			Enabled: p.Enabled == nil || *p.Enabled,
		}
	}
	for _, id := range Panels {
		p := f.Panels[id]
		size, err := layout.ParseSize(p.Size)
		if err != nil {
			return nil, fmt.Errorf("panels.%s.size: %w", id, err)
		}
		t.Nodes[id] = &layout.Node{
			Size: size, Min: p.Min, Max: p.Max, Collapse: p.Collapse,
			Enabled: p.Enabled == nil || *p.Enabled,
		}
	}
	for name, n := range f.Layout {
		if known(name) || programs[name].ID != "" {
			return nil, fmt.Errorf("layout.%s: %q is a panel, not a split (size it under [panels.%s])", name, name, name)
		}
		dir := n.Direction
		if dir == "" {
			dir = "column"
		}
		size, err := layout.ParseSize(n.Size)
		if err != nil {
			return nil, fmt.Errorf("layout.%s.size: %w", name, err)
		}
		t.Nodes[name] = &layout.Node{
			Direction: dir, Size: size, Min: n.Min, Max: n.Max, Collapse: n.Collapse,
			Children: append([]string(nil), n.Children...),
		}
	}
	for i, w := range f.When {
		if w.Root == "" {
			return nil, fmt.Errorf("when[%d]: root is required", i)
		}
		if w.MinWidth == 0 && w.MaxWidth == 0 && w.MinHeight == 0 && w.MaxHeight == 0 {
			return nil, fmt.Errorf("when[%d]: set at least one of min_width, max_width, min_height, max_height", i)
		}
		t.When = append(t.When, layout.Variant{
			MinWidth: w.MinWidth, MaxWidth: w.MaxWidth, MinHeight: w.MinHeight, MaxHeight: w.MaxHeight, Root: w.Root,
		})
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	// Panels of extensions that are not installed disappear from the layout
	// (a warning says how to get them back) instead of failing the config.
	var warnings []string
	for _, id := range Panels {
		owner, ok := ext.PanelOwner(id)
		if !ok || exts[owner.ID].Enabled {
			continue
		}
		if n := t.Nodes[id]; n != nil && n.Enabled {
			n.Enabled = false
			warnings = append(warnings, fmt.Sprintf("panel %s hidden: extension %s is not installed (sidecar install %s)", id, owner.ID, owner.ID))
		}
	}
	return &Config{
		Header:     f.Bars.Header == nil || *f.Bars.Header,
		Footer:     f.Bars.Footer == nil || *f.Bars.Footer,
		Tree:       t,
		Programs:   programs,
		Extensions: exts,
		Warnings:   warnings,
	}, nil
}
