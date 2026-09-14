package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jamescalam/neo-herd-sidecar/internal/layout"
)

func TestDefault(t *testing.T) {
	c := Default()
	if !c.Header || !c.Footer {
		t.Error("bars should default on")
	}
	if got := c.Tree.Leaves("root"); strings.Join(got, ",") != "shell,git,herdr.agents,herdr.review,herdr.artifacts,herdr.activity" {
		t.Errorf("leaves %v", got)
	}
	res := c.Tree.Resolve(layout.Rect{X: 0, Y: 2, W: 120, H: 40})
	if res.Rects["herdr.activity"].H != 7 || res.Rects["git"].H != 6 {
		t.Errorf("fixed sizes: %+v %+v", res.Rects["herdr.activity"], res.Rects["git"])
	}
	if c.Tree.RootFor(80, 40) != "narrow" {
		t.Error("narrow variant should apply at 80 columns")
	}
}

func TestParseOverridesOnePanel(t *testing.T) {
	c, err := Parse("[panels.\"herdr.activity\"]\nsize = 12\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Tree.Nodes["herdr.activity"].Size.String(); got != "12" {
		t.Errorf("activity size %s", got)
	}
	// the rest of the defaults survive
	if got := c.Tree.Nodes["herdr.review"].Collapse; got != 2 {
		t.Errorf("inbox collapse %d", got)
	}
	if len(c.Tree.When) != 1 {
		t.Errorf("default variant lost: %v", c.Tree.When)
	}
}

func TestParseReplacesTree(t *testing.T) {
	c, err := Parse(`
[bars]
header = false

[layout.root]
direction = "row"
children = ["herdr.agents", "side"]

[layout.side]
direction = "column"
size = "40%"
children = ["herdr.activity", "shell"]

[panels."herdr.activity"]
size = "fill"
`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Header {
		t.Error("header should be off")
	}
	if len(c.Tree.When) != 0 {
		t.Error("a replaced tree should drop the default variants")
	}
	res := c.Tree.Resolve(layout.Rect{X: 0, Y: 0, W: 100, H: 30})
	if _, ok := res.Rects["git"]; ok {
		t.Error("git is not in this layout")
	}
	if res.Rects["herdr.agents"].W != 60 || res.Rects["side"].W != 40 {
		t.Errorf("row split: herd %+v side %+v", res.Rects["herdr.agents"], res.Rects["side"])
	}
}

func TestParseErrors(t *testing.T) {
	for text, want := range map[string]string{
		"[panels.nope]\nsize = 1\n":                                            "unknown panel",
		"[panels.inbox]\nsize = 1\n":                                           "unknown panel",
		"[layout.root]\nchildren = [\"herdr.agents\", \"x\"]\n":                "unknown child",
		"[layout.\"herdr.agents\"]\nchildren = [\"herdr.review\"]\n":           "is a panel, not a split",
		"[panels.\"herdr.agents\"]\nsize = \"huge\"\n":                         "bad size",
		"[layout.root]\ndirection = \"grid\"\nchildren = [\"herdr.agents\"]\n": "direction",
		"[bars]\nheader = 1\n":                                                 "line 2",
		"[bars]\nfooter = true\ncolour = 1\n":                                  "unknown field",
		"[[when]]\nroot = \"root\"\n":                                          "set at least one",
	} {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want error containing %q, got %v", text, want, err)
		}
	}
}

func TestLoadMissingAndPath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	c, err := Load(p)
	if err != nil || c.FromFile {
		t.Fatalf("missing file should give defaults: %v %+v", err, c)
	}
	os.WriteFile(p, []byte("[panels.git]\nsize = 9\n"), 0o644)
	c, err = Load(p)
	if err != nil || !c.FromFile || c.Tree.Nodes["git"].Size.String() != "9" {
		t.Fatalf("load: %v %+v", err, c)
	}
	t.Setenv(EnvConfig, "/x/y.toml")
	if Path("") != "/x/y.toml" || Path("/z.toml") != "/z.toml" {
		t.Error("path precedence")
	}
	t.Setenv(EnvConfig, "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	if Path("") != filepath.Join(dir, AppName, "config.toml") {
		t.Errorf("xdg path: %s", Path(""))
	}
}
