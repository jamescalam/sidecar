// Package launch opens the sidecar in its own terminal window and brings an
// existing one to the front. macOS + Ghostty is the first-class path; other
// terminals get a best-effort fallback.
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Options controls how the window is opened.
type Options struct {
	// Terminal is "ghostty" (default), "kitty", "wezterm", "alacritty", or a
	// custom command template where {cmd} is replaced by the shell-quoted argv.
	Terminal string
	Title    string
}

// Open launches argv in a new terminal window.
func Open(argv []string, o Options) error {
	if len(argv) == 0 {
		return errors.New("empty command")
	}
	term := strings.ToLower(strings.TrimSpace(o.Terminal))
	if term == "" {
		term = detectTerminal()
	}
	title := o.Title
	if title == "" {
		title = "herd sidecar"
	}
	switch term {
	case "ghostty":
		// A fresh Ghostty instance opens its default shell window in addition to
		// the -e command unless the initial window is disabled, so every launch
		// would arrive as two tabs (one of them a plain shell) without this.
		if runtime.GOOS == "darwin" {
			args := []string{"-na", "Ghostty.app", "--args", "--title=" + title, "--initial-window=false", "-e"}
			args = append(args, argv...)
			return run("open", args...)
		}
		args := []string{"--title=" + title, "--initial-window=false", "-e"}
		args = append(args, argv...)
		return start("ghostty", args...)
	case "kitty":
		args := []string{"--title", title}
		args = append(args, argv...)
		return start("kitty", args...)
	case "wezterm":
		args := []string{"start", "--"}
		args = append(args, argv...)
		return start("wezterm", args...)
	case "alacritty":
		args := []string{"--title", title, "-e"}
		args = append(args, argv...)
		return start("alacritty", args...)
	}
	if strings.Contains(term, "{cmd}") {
		cmdline := strings.ReplaceAll(term, "{cmd}", shellJoin(argv))
		return start("sh", "-c", cmdline)
	}
	return fmt.Errorf("unknown terminal %q (set --terminal or use a {cmd} template)", term)
}

func detectTerminal() string {
	switch strings.ToLower(os.Getenv("TERM_PROGRAM")) {
	case "ghostty":
		return "ghostty"
	case "wezterm":
		return "wezterm"
	case "kitty":
		return "kitty"
	case "alacritty":
		return "alacritty"
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/Applications/Ghostty.app"); err == nil {
			return "ghostty"
		}
	}
	for _, t := range []string{"ghostty", "kitty", "wezterm", "alacritty"} {
		if _, err := exec.LookPath(t); err == nil {
			return t
		}
	}
	return "ghostty"
}

// CleanEnv is the current environment without herdr's pane identity. Anything
// the sidecar spawns — terminal windows, herdr clients, shells — must not look
// like it runs inside a herdr pane, or herdr refuses to start ("nested herdr").
func CleanEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "HERDR_") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = CleanEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = CleanEnv()
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func shellJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(parts, " ")
}

// Focus brings the terminal window hosting pid to the front (macOS only:
// walks up to the terminal app process and asks System Events to front it).
func Focus(pid int) error {
	if runtime.GOOS != "darwin" {
		return errors.New("focus is only supported on macOS")
	}
	app := terminalAncestor(pid)
	if app == 0 {
		return fmt.Errorf("no terminal process found above pid %d", pid)
	}
	script := fmt.Sprintf(`tell application "System Events" to set frontmost of (first process whose unix id is %d) to true`, app)
	return run("osascript", "-e", script)
}

// terminalAncestor walks the parent chain of pid until it finds a process
// whose command looks like a terminal emulator app, returning its pid.
func terminalAncestor(pid int) int {
	for i := 0; i < 12 && pid > 1; i++ {
		out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return 0
		}
		fields := strings.Fields(string(out))
		if len(fields) < 2 {
			return 0
		}
		ppid, _ := strconv.Atoi(fields[0])
		comm := strings.ToLower(strings.Join(fields[1:], " "))
		for _, t := range []string{"ghostty", "kitty", "wezterm", "alacritty", "iterm", "terminal"} {
			if strings.Contains(comm, t) {
				return pid
			}
		}
		pid = ppid
	}
	return 0
}

// ── herdr client windows ─────────────────────────────────────────────────────

// FindHerdrClient returns the pid of a running interactive herdr client for
// session ("" = default): a herdr process whose only argument is the session
// selector. Subcommands (attach, server, …) never match.
func FindHerdrClient(bin, session string) int {
	out, err := exec.Command("ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return 0
	}
	base := "herdr"
	if bin != "" {
		base = filepath.Base(bin)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if filepath.Base(fields[1]) != base {
			continue
		}
		args := fields[2:]
		var s string
		switch {
		case len(args) == 0:
			s = ""
		case len(args) == 2 && args[0] == "--session":
			s = args[1]
		case len(args) == 1 && strings.HasPrefix(args[0], "--session="):
			s = strings.TrimPrefix(args[0], "--session=")
		default:
			continue
		}
		if s != session {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		if pid > 0 {
			return pid
		}
	}
	return 0
}

// OpenHerdrClient launches `herdr [--session S]` in a new terminal window and
// waits briefly for the client process to appear, returning its pid.
func OpenHerdrClient(bin, session string, o Options) (int, error) {
	if bin == "" {
		bin = "herdr"
	}
	argv := []string{bin}
	if session != "" {
		argv = append(argv, "--session", session)
	}
	if o.Title == "" {
		o.Title = "herdr"
		if session != "" {
			o.Title += " · " + session
		}
	}
	if err := Open(argv, o); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if pid := FindHerdrClient(bin, session); pid != 0 {
			return pid, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return 0, errors.New("herdr window launched but no client process appeared")
}

// Alive reports whether a process still exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil
}
