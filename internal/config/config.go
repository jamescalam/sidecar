// Package config reads the sidecar's TOML config: which bars show, and the
// layout tree that says which panels appear where and how big. The built-in
// default (default.toml, embedded) reproduces the classic screen; a user file
// at ~/.config/herd-sidecar/config.toml is laid over it — its [layout] and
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

	"github.com/jamescalam/neo-herd-sidecar/internal/layout"
)

// AppName is the config directory under $XDG_CONFIG_HOME.
const AppName = "herd-sidecar"

// EnvConfig overrides the config file path.
const EnvConfig = "HERD_SIDECAR_CONFIG"

//go:embed default.toml
var DefaultTOML string

// Panels is the catalogue a layout may place. herdr's panels carry a
// "herdr." prefix (quote the key in TOML: [panels."herdr.agents"]); shell
// and git are the sidecar's own.
var Panels = []string{"herdr.agents", "herdr.review", "herdr.artifacts", "herdr.activity", "shell", "git"}

// File mirrors the TOML.
type File struct {
	Bars   Bars                 `toml:"bars"`
	Layout map[string]NodeSpec  `toml:"layout"`
	Panels map[string]PanelSpec `toml:"panels"`
	When   []WhenSpec           `toml:"when"`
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
}

type WhenSpec struct {
	MinWidth  int    `toml:"min_width"`
	MaxWidth  int    `toml:"max_width"`
	MinHeight int    `toml:"min_height"`
	MaxHeight int    `toml:"max_height"`
	Root      string `toml:"root"`
}

// Config is the resolved, validated configuration.
type Config struct {
	Header, Footer bool
	Tree           *layout.Tree
	Path           string // file consulted
	FromFile       bool   // it existed and was used
}

// Path resolves the config file: explicit flag, $HERD_SIDECAR_CONFIG, then
// $XDG_CONFIG_HOME/herd-sidecar/config.toml (~/.config when unset).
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

// Build turns a File into a validated Config.
func Build(f File) (*Config, error) {
	t := &layout.Tree{Nodes: map[string]*layout.Node{}, Root: "root"}
	for id := range f.Panels {
		if !known(id) {
			return nil, fmt.Errorf("panels.%s: unknown panel (known: %s)", id, strings.Join(Panels, ", "))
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
		if known(name) {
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
	return &Config{
		Header: f.Bars.Header == nil || *f.Bars.Header,
		Footer: f.Bars.Footer == nil || *f.Bars.Footer,
		Tree:   t,
	}, nil
}
