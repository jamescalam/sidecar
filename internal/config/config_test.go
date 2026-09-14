package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jamescalam/sidecar/internal/layout"
)

func TestDefault(t *testing.T) {
	c := Default()
	if !c.Header || !c.Footer {
		t.Error("bars should default on")
	}
	if got := c.Tree.Leaves("root"); strings.Join(got, ",") != "shell,git,herdr.list,neoherdr.inbox,herdr.artifacts,activity" {
		t.Errorf("leaves %v", got)
	}
	res := c.Tree.Resolve(layout.Rect{X: 0, Y: 2, W: 120, H: 40})
	if res.Rects["activity"].H != 7 || res.Rects["git"].H != 6 {
		t.Errorf("fixed sizes: %+v %+v", res.Rects["activity"], res.Rects["git"])
	}
	if c.Tree.RootFor(80, 40) != "narrow" {
		t.Error("narrow variant should apply at 80 columns")
	}
}

func TestParseOverridesOnePanel(t *testing.T) {
	c, err := Parse("[panels.\"activity\"]\nsize = 12\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Tree.Nodes["activity"].Size.String(); got != "12" {
		t.Errorf("activity size %s", got)
	}
	// the rest of the defaults survive
	if got := c.Tree.Nodes["neoherdr.inbox"].Collapse; got != 2 {
		t.Errorf("inbox collapse %d", got)
	}
	if len(c.Tree.When) != 1 {
		t.Errorf("default variant lost: %v", c.Tree.When)
	}
}

func TestParseReplacesTree(t *testing.T) {
	c, err := Parse(`
[extensions.herdr]
enabled = true

[bars]
header = false

[layout.root]
direction = "row"
children = ["herdr.list", "side"]

[layout.side]
direction = "column"
size = "40%"
children = ["activity", "shell"]

[panels."activity"]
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
	if res.Rects["herdr.list"].W != 60 || res.Rects["side"].W != 40 {
		t.Errorf("row split: herd %+v side %+v", res.Rects["herdr.list"], res.Rects["side"])
	}
}

func TestParseErrors(t *testing.T) {
	for text, want := range map[string]string{
		"[panels.nope]\nsize = 1\n":                                          "unknown panel",
		"[panels.inbox]\nsize = 1\n":                                         "unknown panel",
		"[layout.root]\nchildren = [\"herdr.list\", \"x\"]\n":                "unknown child",
		"[layout.\"herdr.list\"]\nchildren = [\"neoherdr.inbox\"]\n":         "is a panel, not a split",
		"[panels.\"herdr.list\"]\nsize = \"huge\"\n":                         "bad size",
		"[layout.root]\ndirection = \"grid\"\nchildren = [\"herdr.list\"]\n": "direction",
		"[bars]\nheader = 1\n":                                               "line 2",
		"[bars]\nfooter = true\ncolour = 1\n":                                "unknown field",
		"[[when]]\nroot = \"root\"\n":                                        "set at least one",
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

func TestProgramPanels(t *testing.T) {
	c, err := Parse(`
[layout.root]
direction = "row"
children = ["btop", "herdr.list"]

[panels.btop]
title = "system"
command = "btop"
script = "export BTOP_THEME=nord"
cwd = "~"
restart = true
size = "40%"
min = 8

[panels."herdr.list"]
size = "fill"
`)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := c.Programs["btop"]
	if !ok || p.Title != "system" || p.Command != "btop" || p.Script != "export BTOP_THEME=nord" || !p.Restart || p.Cwd != "~" {
		t.Fatalf("program: %+v", p)
	}
	if n := c.Tree.Nodes["btop"]; n == nil || !n.Leaf() || n.Min != 8 {
		t.Fatalf("btop leaf: %+v", n)
	}
	if _, err := Parse("[panels.mystery]\nsize = 5\n"); err == nil {
		t.Fatal("a panel with neither command nor script must be rejected")
	}
	if _, err := Parse("[panels.shell]\ncommand = \"btop\"\n"); err == nil {
		t.Fatal("built-in panels must not accept a command")
	}
}

func TestExtensionsGatePanels(t *testing.T) {
	c := Default()
	if c.Enabled("herdr") || c.Enabled("neoherdr") {
		t.Fatal("no extension is enabled by default")
	}
	res := c.Tree.Resolve(layout.Rect{W: 140, H: 40})
	for _, id := range res.Order {
		if strings.HasPrefix(id, "herdr.") || strings.HasPrefix(id, "neoherdr.") {
			t.Fatalf("extension panel %s visible without its extension", id)
		}
	}
	joined := strings.Join(res.Order, " ")
	for _, want := range []string{"shell", "git", "activity"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("core panel %s missing from %v", want, res.Order)
		}
	}
	if len(c.Warnings) == 0 {
		t.Fatal("hidden extension panels should be reported as warnings")
	}
	// Installing neoherdr pulls herdr in and shows all their panels.
	c, err := Parse("[extensions.neoherdr]\nenabled = true\ncwd_sync = \"reorder\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Enabled("herdr") || !c.Enabled("neoherdr") || c.Ext("neoherdr").CwdSync != "reorder" || c.Ext("herdr").Window != "auto" {
		t.Fatalf("extensions: %+v", c.Extensions)
	}
	res = c.Tree.Resolve(layout.Rect{W: 140, H: 40})
	joined = strings.Join(res.Order, " ")
	for _, want := range []string{"herdr.list", "herdr.artifacts", "neoherdr.inbox"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("%s missing from %v", want, res.Order)
		}
	}
	if _, err := Parse("[extensions.bogus]\nenabled = true\n"); err == nil {
		t.Fatal("unknown extensions must be rejected")
	}
}
