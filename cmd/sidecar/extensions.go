package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/ext"
	"github.com/jamescalam/sidecar/internal/presence"
)

// runExtensions lists extensions and whether they are installed.
func runExtensions(args []string) int {
	fs := flag.NewFlagSet("extensions", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file (default: the one the tui loads)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := config.Load(config.Path(*cfgPath))
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	fmt.Printf("config: %s\n\n", c.Path)
	for _, e := range ext.All {
		status := "available"
		if c.Enabled(e.ID) {
			status = "installed"
		}
		missing := missingBinaries(e)
		fmt.Printf("%-10s %-10s %s\n", e.ID, status, e.Summary)
		fmt.Printf("%-10s %-10s panels: %s\n", "", "", strings.Join(e.Panels, ", "))
		if len(e.Needs) > 0 {
			fmt.Printf("%-10s %-10s needs: %s\n", "", "", strings.Join(e.Needs, ", "))
		}
		if len(missing) > 0 {
			fmt.Printf("%-10s %-10s missing on PATH: %s\n", "", "", strings.Join(missing, ", "))
		}
	}
	fmt.Println("\nsidecar install <id> · sidecar uninstall <id>")
	return 0
}

func missingBinaries(e ext.Extension) []string {
	var out []string
	for _, b := range e.Requires {
		if _, err := exec.LookPath(b); err != nil {
			out = append(out, b)
		}
	}
	return out
}

// runInstall enables extensions (and what they need) in the config file.
func runInstall(args []string, enable bool) int {
	verb := "install"
	if !enable {
		verb = "uninstall"
	}
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	cfgPath := fs.String("config", "", "config file to edit (default: the one the tui loads)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ids := fs.Args()
	if len(ids) == 0 {
		fmt.Fprintf(os.Stderr, "usage: sidecar %s <extension>…   (see: sidecar extensions)\n", verb)
		return 2
	}
	for _, id := range ids {
		if _, ok := ext.Find(id); !ok {
			var known []string
			for _, e := range ext.All {
				known = append(known, e.ID)
			}
			fmt.Fprintf(os.Stderr, "unknown extension %q (available: %s)\n", id, strings.Join(known, ", "))
			return 2
		}
	}
	path := config.Path(*cfgPath)
	var touched []string
	if enable {
		touched = ext.Closure(ids)
	} else {
		touched = ids
		// Uninstalling something others need takes them along.
		for _, e := range ext.All {
			for _, n := range e.Needs {
				for _, id := range ids {
					if n == id {
						touched = append(touched, e.ID)
					}
				}
			}
		}
	}
	original, _ := os.ReadFile(path)
	for _, id := range touched {
		if err := setExtensionEnabled(path, id, enable); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	// The edited file must still parse; otherwise put it back.
	if _, err := config.Load(path); err != nil {
		if len(original) > 0 {
			_ = os.WriteFile(path, original, 0o600)
		}
		fmt.Fprintln(os.Stderr, "config would not load after the change; reverted:", err)
		return 1
	}
	for _, id := range touched {
		e, _ := ext.Find(id)
		if enable {
			fmt.Printf("installed %s → panels %s\n", id, strings.Join(e.Panels, ", "))
			if m := missingBinaries(e); len(m) > 0 {
				fmt.Printf("  note: %s not found on PATH\n", strings.Join(m, ", "))
			}
		} else {
			fmt.Printf("uninstalled %s\n", id)
		}
	}
	fmt.Printf("config: %s\n", path)
	// A running sidecar picks it up right away.
	if k, err := presence.Dial(sessionFromConfig(path)); err == nil {
		defer k.Close()
		_ = k.Send(presence.Message{Type: "reload", ID: "cli"})
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := k.WaitFor(ctx, "ack"); err == nil {
			fmt.Println("applied to the running sidecar")
		}
	} else if enable {
		fmt.Println("start it with: sidecar open")
	}
	return 0
}

// sessionFromConfig is the herdr session the config names (for presence).
func sessionFromConfig(path string) string {
	c, err := config.Load(path)
	if err != nil {
		return os.Getenv("HERDR_SESSION")
	}
	if s := c.Ext("herdr").Session; s != "" {
		return s
	}
	return os.Getenv("HERDR_SESSION")
}

var reTableHeader = regexp.MustCompile(`(?m)^\s*\[`)

// setExtensionEnabled edits (or creates) the config file so that
// [extensions.<id>] has enabled = <on>, leaving everything else untouched.
func setExtensionEnabled(path, id string, on bool) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	text := string(data)
	if text == "" {
		text = "# sidecar config — see `sidecar config --print` for every option.\n"
	}
	value := "false"
	if on {
		value = "true"
	}
	header := "[extensions." + id + "]"
	idx := strings.Index(text, header)
	if idx < 0 {
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "\n" + header + "\nenabled = " + value + "\n"
	} else {
		bodyStart := idx + len(header)
		// The table body runs to the next table header (or the end).
		rest := text[bodyStart:]
		end := len(rest)
		if m := reTableHeader.FindStringIndex(rest); m != nil {
			end = m[0]
		}
		body := rest[:end]
		re := regexp.MustCompile(`(?m)^(\s*enabled\s*=\s*)(true|false)`)
		if re.MatchString(body) {
			body = re.ReplaceAllString(body, "${1}"+value)
		} else {
			body = "\nenabled = " + value + body
		}
		text = text[:bodyStart] + body + rest[end:]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o600)
}
