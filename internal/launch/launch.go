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
		title = "sidecar"
	}
	switch term {
	case "ghostty":
		if runtime.GOOS == "darwin" {
			// Each launch is a new Ghostty instance. Launching while a previous
			// instance of ours is still shutting down makes Ghostty misbehave
			// (no window at all, or stray default-shell windows restored), so
			// reap leftovers first, then prune any default shell that appears
			// beside our command for a few seconds.
			reapOrphanInstances(title)
			args := []string{"-na", "Ghostty.app", "--args", "--title=" + title, "-e"}
			args = append(args, argv...)
			if err := run("open", args...); err != nil {
				return err
			}
			go PruneDefaultShells(title, 8*time.Second)
			return nil
		}
		args := []string{"--title=" + title, "-e"}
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

// neovimVars are what Neovim exports to its children. A sidecar opened from
// Neovim inherits them, and any Vim started in one of our shells would then
// load Neovim's runtime instead of its own — no defaults.vim, vi-compatible
// mode, and a screen of E10/E15 errors from Neovim's plugin files.
var neovimVars = map[string]bool{
	"VIM": true, "VIMRUNTIME": true, "MYVIMRC": true, "MYGVIMRC": true,
	"NVIM": true, "NVIM_LOG_FILE": true, "NVIM_LISTEN_ADDRESS": true,
}

// CleanEnv is the current environment without herdr's pane identity or
// Neovim's runtime variables. Anything the sidecar spawns — terminal windows,
// herdr clients, shells — must not look like it runs inside a herdr pane (or
// herdr refuses to start, "nested herdr"), nor inside Neovim.
func CleanEnv() []string {
	return Clean(os.Environ())
}

// Clean filters an environment as CleanEnv does.
func Clean(env []string) []string {
	out := env[:0:0]
	for _, e := range env {
		if strings.HasPrefix(e, "HERDR_") {
			continue
		}
		if k, _, ok := strings.Cut(e, "="); ok && neovimVars[k] {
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

// ghosttyInstances returns pids of Ghostty instances launched with our title.
// It scans ps output rather than using pgrep -f: the sidecar runs in the C
// locale inside its window, where pgrep silently fails to match anything
// non-ASCII, and titles are kept ASCII for the same reason.
func ghosttyInstances(title string) []int {
	out, err := exec.Command("ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil
	}
	want := "--title=" + title
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.Contains(strings.ToLower(filepath.Base(f[1])), "ghostty") {
			continue
		}
		args := strings.Join(f[2:], " ")
		if !strings.Contains(args, want) {
			continue
		}
		// Exact title: the next token after the title must be another flag.
		rest := strings.TrimPrefix(args[strings.Index(args, want)+len(want):], "")
		if rest != "" && !strings.HasPrefix(rest, " --") && !strings.HasPrefix(rest, " -e") {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// children lists (pid, args) of a process's direct children.
func children(pid int) [][2]string {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,args=").Output()
	if err != nil {
		return nil
	}
	var kids [][2]string
	want := strconv.Itoa(pid)
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != want {
			continue
		}
		kids = append(kids, [2]string{f[0], strings.Join(f[2:], " ")})
	}
	return kids
}

// processAge returns how long a process has been running (0 if unknown).
func processAge(pid int) time.Duration {
	out, err := exec.Command("ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	f := strings.TrimSpace(string(out)) // [[dd-]hh:]mm:ss
	var days int
	if i := strings.Index(f, "-"); i >= 0 {
		days, _ = strconv.Atoi(f[:i])
		f = f[i+1:]
	}
	parts := strings.Split(f, ":")
	secs := 0
	for _, p := range parts {
		n, _ := strconv.Atoi(p)
		secs = secs*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(secs)*time.Second
}

// SidecarRunning reports whether a sidecar TUI process for the session exists
// (answering or not — it may still be starting).
func SidecarRunning(session string) bool {
	out, err := exec.Command("ps", "-axo", "args=").Output()
	if err != nil {
		return false
	}
	want := "sidecar tui"
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, want) || strings.Contains(line, "ghostty") || strings.Contains(line, "/login ") {
			continue
		}
		if session == "" || strings.Contains(line, "--session "+session) {
			return true
		}
	}
	return false
}

// reapOrphanInstances kills Ghostty instances of ours that have no surfaces
// left (their command exited) and waits briefly so the next launch is clean.
// Instances younger than a few seconds are left alone: their command may
// simply not have started yet.
func reapOrphanInstances(title string) {
	killed := false
	for _, pid := range ghosttyInstances(title) {
		if len(children(pid)) == 0 && processAge(pid) > 8*time.Second {
			_ = exec.Command("kill", "-9", strconv.Itoa(pid)).Run()
			killed = true
		}
	}
	if killed {
		time.Sleep(1500 * time.Millisecond)
	}
}

// isDefaultShell recognises Ghostty's own login-shell surface command.
func isDefaultShell(args string) bool {
	return strings.Contains(args, "--noprofile --norc -c exec -l") || strings.HasSuffix(args, "-c exec -l "+os.Getenv("SHELL"))
}

// PruneDefaultShells closes default-shell surfaces that appear in our
// instance beside the -e command, by ending their login process. Safe to
// call from the launched program itself (it only touches instances with
// title, and never its own command surface).
func PruneDefaultShells(title string, d time.Duration) {
	var dbg *os.File
	if path := os.Getenv("SIDECAR_PRUNE_LOG"); path != "" {
		dbg, _ = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if dbg != nil {
			defer dbg.Close()
		}
	}
	logf := func(format string, args ...any) {
		if dbg != nil {
			fmt.Fprintf(dbg, time.Now().Format("15:04:05.000 ")+format+"\n", args...)
		}
	}
	logf("prune start title=%q for %s pid=%d", title, d, os.Getpid())
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		insts := ghosttyInstances(title)
		for _, inst := range insts {
			for _, k := range children(inst) {
				if isDefaultShell(k[1]) {
					err := exec.Command("kill", "-HUP", k[0]).Run()
					logf("inst %d: HUP %s (%s) err=%v", inst, k[0], k[1], err)
				} else {
					logf("inst %d: keep %s (%s)", inst, k[0], k[1])
				}
			}
		}
		if len(insts) == 0 {
			logf("no instances")
		}
		time.Sleep(400 * time.Millisecond)
	}
	logf("prune end")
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
		o.Title = HerdrWindowTitle(session)
	}
	if err := Open(argv, o); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if pid := FindHerdrClient(bin, session); pid != 0 {
			return pid, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return 0, errors.New("herdr window launched but no client process appeared")
}

// WindowTitle is the title the sidecar uses for its own window. ASCII only:
// process-list matching happens in the C locale inside the window.
func WindowTitle(session string) string {
	t := "sidecar"
	if session != "" {
		t += " (" + session + ")"
	}
	return t
}

// HerdrWindowTitle is the title for the herdr client window we open.
func HerdrWindowTitle(session string) string {
	t := "herdr"
	if session != "" {
		t += " (" + session + ")"
	}
	return t
}

// Alive reports whether a process still exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil
}
