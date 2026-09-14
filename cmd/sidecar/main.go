// sidecar is a management console for herdr that lives in its own
// terminal window, links to Neovim, and hands the terminal to herdr's own
// client when you want to look at an agent.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/herdr"
	"github.com/jamescalam/sidecar/internal/launch"
	"github.com/jamescalam/sidecar/internal/presence"
	"github.com/jamescalam/sidecar/internal/state"
	"github.com/jamescalam/sidecar/internal/tui"
)

// version is stamped by the build (-ldflags "-X main.version=…").
var version = "dev"

func usage() {
	fmt.Fprint(os.Stderr, `sidecar — herdr management console with Neovim linkage

Usage:
  sidecar [tui] [--session S] [--socket P] [--cwd-sync focus|reorder|both|off]
                     [--herdr-window auto|on|off] [--auto-workspace=false] [--agent claude]
                     [--no-shell] [--no-mouse] [--config FILE]
  sidecar config [--print | --path]       show the layout config in use / the default
  sidecar extensions                          list extensions (herdr, neoherdr) and their state
  sidecar install <ext>… | uninstall <ext>…    switch extensions on/off in the config
  sidecar open   [--session S] [--terminal ghostty|kitty|wezterm|alacritty|"<cmd {cmd}>"]
  sidecar presence [--session S] [--json] [--wait SECONDS]
  sidecar focus-cwd DIR [--session S] [--mode focus|reorder|both]
  sidecar send --target AGENT [--file F | --text T] [--session S]
  sidecar attach AGENT [--session S]      ask the open sidecar to attach
  sidecar select AGENT | herdr | quit | refresh   other one-shot requests
  sidecar version

Common flags:
  --session S     herdr session (default: $HERDR_SESSION, else herdr's default)
  --socket P      herdr socket path (overrides --session)
  --herdr BIN     herdr binary (default: herdr on PATH)
`)
}

func main() {
	args := os.Args[1:]
	cmd := "tui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	var code int
	switch cmd {
	case "tui":
		code = runTUI(args)
	case "open":
		code = runOpen(args)
	case "presence", "status":
		code = runPresence(args)
	case "focus-cwd":
		code = runFocusCwd(args)
	case "send":
		code = runSend(args)
	case "attach", "select", "focus", "herdr", "quit", "refresh":
		code = runForward(cmd, args)
	case "install":
		code = runInstall(args, true)
	case "uninstall", "remove":
		code = runInstall(args, false)
	case "extensions", "ext":
		code = runExtensions(args)
	case "config":
		code = runConfig(args)
	case "version", "--version", "-V":
		fmt.Println("sidecar", version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		code = 2
	}
	os.Exit(code)
}

type common struct {
	session string
	socket  string
	herdr   string
	config  string
}

func addCommon(fs *flag.FlagSet, c *common) {
	fs.StringVar(&c.session, "session", "", "herdr session name (default: [extensions.herdr] session, else $HERDR_SESSION)")
	fs.StringVar(&c.socket, "socket", "", "herdr socket path")
	fs.StringVar(&c.herdr, "herdr", "herdr", "herdr binary")
	fs.StringVar(&c.config, "config", "", "config file (default: $"+config.EnvConfig+", else ~/.config/"+config.AppName+"/config.toml)")
}

// resolveSession settles the herdr session every subcommand uses: the
// --session flag, else the config's [extensions.herdr] session, else
// $HERDR_SESSION. Every command must agree, or presence sockets and windows
// end up split across sessions.
func (c *common) resolveSession(fs *flag.FlagSet) {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "session" {
			set = true
		}
	})
	if set {
		return
	}
	if ui, err := config.Load(config.Path(c.config)); err == nil && ui.Enabled("herdr") && ui.Ext("herdr").Session != "" {
		c.session = ui.Ext("herdr").Session
		return
	}
	c.session = os.Getenv("HERDR_SESSION")
}

func runTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	cwdSync := fs.String("cwd-sync", "focus", "how nvim's cwd drives herdr: focus | reorder | both | off")
	noPresence := fs.Bool("no-presence", false, "do not open the presence socket")
	shells := fs.Bool("shells", false, "show plain shell panes too")
	noMouse := fs.Bool("no-mouse", false, "leave the mouse to the terminal (native text selection)")
	herdrWin := fs.String("herdr-window", "auto", "herdr client window: auto (open one if none runs) | on | off")
	terminal := fs.String("terminal", "", "terminal for windows the sidecar opens (default: Ghostty on macOS)")
	noShell := fs.Bool("no-shell", false, "hide the shell panel (one shell per workspace)")
	autoWS := fs.Bool("auto-workspace", true, "create a workspace + agent when nvim opens a git project without one")
	agentKind := fs.String("agent", "claude", "agent kind for workspaces the sidecar creates")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	ui, err := config.Load(config.Path(c.config))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sidecar: config:", err)
		return 2
	}
	// Extension settings from the config are the defaults; a flag given on
	// the command line wins.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if h := ui.Ext("herdr"); ui.Enabled("herdr") {
		if !set["herdr-window"] {
			*herdrWin = h.Window
		}
	}
	if n := ui.Ext("neoherdr"); ui.Enabled("neoherdr") {
		if !set["cwd-sync"] {
			*cwdSync = n.CwdSync
		}
		if !set["auto-workspace"] {
			*autoWS = n.AutoWorkspace
		}
		if !set["agent"] {
			*agentKind = n.Agent
		}
	}
	switch *herdrWin {
	case "auto", "on", "off":
	default:
		fmt.Fprintln(os.Stderr, "--herdr-window must be auto, on or off")
		return 2
	}
	switch *cwdSync {
	case "focus", "reorder", "both", "off":
	default:
		fmt.Fprintln(os.Stderr, "--cwd-sync must be focus, reorder, both or off")
		return 2
	}
	m := tui.New(tui.Config{
		Session: c.session, Socket: c.socket, HerdrBin: c.herdr, CwdSync: *cwdSync,
		Presence: !*noPresence, ShowShells: *shells, Version: version,
		HerdrWindow: *herdrWin, Terminal: *terminal, Shell: !*noShell,
		AutoWorkspace: *autoWS, AgentKind: *agentKind, UI: ui,
	})
	opts := []tea.ProgramOption{tea.WithAltScreen()}
	if !*noMouse {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(m, opts...)
	if pid, err := m.StartPresence(p); err != nil {
		// Another sidecar already owns this session: never show a second
		// window. Bring the existing one forward and leave.
		m.Close()
		if pid != 0 {
			_ = launch.Focus(pid)
			fmt.Fprintf(os.Stderr, "sidecar: another sidecar is running for this session (pid %d); focused it\n", pid)
		} else {
			fmt.Fprintln(os.Stderr, "sidecar:", err)
		}
		return 0
	}
	defer m.Close()
	// A closed terminal window sends SIGHUP; make sure the presence socket and
	// state file go away instead of lingering as stale files.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		<-sig
		m.Close()
		os.Exit(0)
	}()
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "sidecar:", err)
		return 1
	}
	return 0
}

// runConfig reports which layout config is in use, validates it, or prints
// the built-in default to start a file from.
func runConfig(args []string) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	print := fs.Bool("print", false, "print the built-in default config (copy it to start your own)")
	path := fs.Bool("path", false, "print the config file path in use")
	file := fs.String("config", "", "config file to check (default: the one the tui would load)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	p := config.Path(*file)
	switch {
	case *print:
		fmt.Print(config.DefaultTOML)
	case *path:
		fmt.Println(p)
	default:
		c, err := config.Load(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, "invalid:", err)
			return 1
		}
		if !c.FromFile {
			fmt.Printf("%s: not found — using the built-in layout (`sidecar config --print > %s` to start one)\n", p, p)
			return 0
		}
		leaves := c.Tree.Leaves(c.Tree.Root)
		fmt.Printf("%s: ok — root %s: %s", p, c.Tree.Root, strings.Join(leaves, " "))
		for _, v := range c.Tree.When {
			fmt.Printf("; %s: %s", v.Root, strings.Join(c.Tree.Leaves(v.Root), " "))
		}
		fmt.Println()
	}
	return 0
}

func runOpen(args []string) int {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	term := fs.String("terminal", "", "terminal to open the window in")
	cwdSync := fs.String("cwd-sync", "", "passed through to the tui")
	herdrWin := fs.String("herdr-window", "", "passed through to the tui (auto | on | off)")
	autoWS := fs.String("auto-workspace", "", "passed through to the tui (true | false)")
	agentKind := fs.String("agent", "", "passed through to the tui")
	focusOnly := fs.Bool("focus", true, "bring an already-open sidecar to the front instead of opening another")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	if info, running := presence.Status(c.session); running && *focusOnly {
		if err := launch.Focus(info.PID); err != nil {
			fmt.Fprintf(os.Stderr, "sidecar already open (pid %d); could not focus it: %v\n", info.PID, err)
			return 1
		}
		fmt.Printf("focused sidecar (pid %d)\n", info.PID)
		return 0
	}
	_ = focusOnly
	self, err := os.Executable()
	if err != nil {
		self = "sidecar"
	}
	argv := []string{self, "tui"}
	if c.session != "" {
		argv = append(argv, "--session", c.session)
	}
	if c.config != "" {
		argv = append(argv, "--config", c.config)
	}
	if c.socket != "" {
		argv = append(argv, "--socket", c.socket)
	}
	if c.herdr != "herdr" {
		argv = append(argv, "--herdr", c.herdr)
	}
	if *cwdSync != "" {
		argv = append(argv, "--cwd-sync", *cwdSync)
	}
	if *herdrWin != "" {
		argv = append(argv, "--herdr-window", *herdrWin)
	}
	if *term != "" {
		argv = append(argv, "--terminal", *term)
	}
	if *autoWS != "" {
		argv = append(argv, "--auto-workspace="+*autoWS)
	}
	if *agentKind != "" {
		argv = append(argv, "--agent", *agentKind)
	}
	title := launch.WindowTitle(c.session)
	// Only one launch at a time: a lock file serializes concurrent `open`
	// calls (two <leader>hd presses, nvim plus a herdr action), and a launch
	// is never repeated while a sidecar process for the session exists.
	unlock, held := launchLock(c.session)
	if !held {
		fmt.Println("a sidecar launch is already in progress; waiting for it")
		if info, ok := waitPresence(c.session, 15*time.Second); ok {
			_ = launch.Focus(info.PID)
			fmt.Printf("sidecar open (pid %d)\n", info.PID)
			return 0
		}
		fmt.Fprintln(os.Stderr, "the other launch never answered")
		return 1
	}
	defer unlock()
	if info, running := presence.Status(c.session); running {
		_ = launch.Focus(info.PID)
		fmt.Printf("focused sidecar (pid %d)\n", info.PID)
		return 0
	}
	if err := launch.Open(argv, launch.Options{Terminal: *term, Title: title}); err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		return 1
	}
	if info, ok := waitPresence(c.session, 12*time.Second); ok {
		time.Sleep(1500 * time.Millisecond) // let the surface pruner finish
		fmt.Printf("sidecar open (pid %d)\n", info.PID)
		return 0
	}
	if launch.SidecarRunning(c.session) {
		fmt.Println("sidecar is starting (slow shell?); not launching another")
		return 0
	}
	// Nothing came up at all (a terminal launch swallowed by a dying instance):
	// one more try.
	fmt.Fprintln(os.Stderr, "no sidecar appeared; launching again")
	if err := launch.Open(argv, launch.Options{Terminal: *term, Title: title}); err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		return 1
	}
	if info, ok := waitPresence(c.session, 12*time.Second); ok {
		fmt.Printf("sidecar open (pid %d)\n", info.PID)
		return 0
	}
	fmt.Fprintln(os.Stderr, "sidecar launched but never answered on its presence socket")
	return 1
}

// waitPresence polls the presence state until a sidecar answers.
func waitPresence(session string, d time.Duration) (presence.Info, bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if info, running := presence.Status(session); running {
			return info, true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return presence.Info{}, false
}

// launchLock takes the per-session launch lock. held is false when another
// launch (younger than 30s) holds it. Stale locks are reclaimed.
func launchLock(session string) (unlock func(), held bool) {
	name := session
	if name == "" {
		name = "default"
	}
	path := filepath.Join(presence.Dir(), name+".launch.lock")
	_ = os.MkdirAll(presence.Dir(), 0o700)
	if st, err := os.Stat(path); err == nil {
		if time.Since(st.ModTime()) < 30*time.Second {
			return func() {}, false
		}
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return func() {}, false
	}
	f.Close()
	return func() { _ = os.Remove(path) }, true
}

func runPresence(args []string) int {
	fs := flag.NewFlagSet("presence", flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	asJSON := fs.Bool("json", false, "print JSON")
	wait := fs.Float64("wait", 0, "seconds to wait for a sidecar to appear")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	deadline := time.Now().Add(time.Duration(*wait * float64(time.Second)))
	for {
		info, running := presence.Status(c.session)
		if running || time.Now().After(deadline) {
			if *asJSON {
				out := map[string]any{"running": running, "socket": presence.SocketPath(c.session), "session": c.session}
				if running {
					out["pid"] = info.PID
					out["started_unix"] = info.StartedUnix
					out["version"] = info.Version
					out["herdr_socket"] = info.HerdrSocket
					if s, err := querySummary(c.session); err == nil {
						out["state"] = s
					}
				}
				b, _ := json.Marshal(out)
				fmt.Println(string(b))
			} else if running {
				fmt.Printf("running: pid %d, session %s, since %s\n", info.PID, nz(info.Session, "default"), time.Unix(info.StartedUnix, 0).Format(time.Kitchen))
			} else {
				fmt.Println("not running")
			}
			if running {
				return 0
			}
			return 1
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func querySummary(session string) (*presence.Summary, error) {
	k, err := presence.Dial(session)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	if err := k.Send(presence.Message{Type: "state?", ID: "cli"}); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m, err := k.WaitFor(ctx, "state")
	if err != nil {
		return nil, err
	}
	return m.State, nil
}

func runFocusCwd(args []string) int {
	fs := flag.NewFlagSet("focus-cwd", flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	mode := fs.String("mode", "focus", "focus | reorder | both")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	dir := fs.Arg(0)
	if dir == "" {
		dir, _ = os.Getwd()
	}
	dir, _ = filepath.Abs(dir)
	cl := herdr.New(c.socket, c.session, c.herdr)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, err := cl.Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "herdr:", err)
		return 1
	}
	st := state.New()
	st.ApplySnapshot(snap)
	ws, score := st.WorkspaceForDir(gitRoot(dir), dir)
	if ws == "" {
		fmt.Println("no workspace matches", dir)
		return 3
	}
	if *mode == "reorder" || *mode == "both" {
		if err := cl.MoveWorkspace(ctx, ws, 0); err != nil {
			fmt.Fprintln(os.Stderr, "move:", err)
			return 1
		}
	}
	if *mode == "focus" || *mode == "both" {
		if err := cl.FocusWorkspace(ctx, ws); err != nil {
			fmt.Fprintln(os.Stderr, "focus:", err)
			return 1
		}
	}
	fmt.Printf("%s %s (%s, score %d)\n", *mode, st.WorkspaceLabel(ws), ws, score)
	return 0
}

// gitRoot finds the nearest ancestor containing .git, else "".
func gitRoot(dir string) string {
	d := dir
	for i := 0; i < 32; i++ {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
	return ""
}

func runSend(args []string) int {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	target := fs.String("target", "", "agent name or pane id")
	file := fs.String("file", "", "read the prompt from this file (- for stdin)")
	text := fs.String("text", "", "prompt text")
	count := fs.Int("count", 0, "number of comments in the batch (for the inbox)")
	source := fs.String("source", "cli", "who is sending (shown in the inbox)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	if *target == "" {
		fmt.Fprintln(os.Stderr, "--target is required")
		return 2
	}
	body := *text
	if *file != "" {
		var b []byte
		var err error
		if *file == "-" {
			b, err = io.ReadAll(os.Stdin)
		} else {
			b, err = os.ReadFile(*file)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "read:", err)
			return 1
		}
		body = string(b)
	}
	if strings.TrimSpace(body) == "" {
		fmt.Fprintln(os.Stderr, "nothing to send (--text or --file)")
		return 2
	}
	// Prefer the open sidecar so the batch lands in its inbox; fall back to herdr.
	if k, err := presence.Dial(c.session); err == nil {
		defer k.Close()
		msg := presence.Message{Type: "send", ID: "cli", Client: *source, Target: *target, Text: body, Count: *count}
		if err := k.Send(msg); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if res, err := k.WaitFor(ctx, "sent_result"); err == nil {
				if res.OK != nil && *res.OK {
					fmt.Println("sent via sidecar →", *target)
					return 0
				}
				fmt.Fprintln(os.Stderr, "send failed:", res.Error)
				return 1
			}
		}
	}
	cl := herdr.New(c.socket, c.session, c.herdr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Prompt(ctx, *target, body, nil); err != nil {
		fmt.Fprintln(os.Stderr, "send failed:", err)
		return 1
	}
	fmt.Println("sent →", *target)
	return 0
}

// runForward sends a one-shot request (attach / select / focus) to the open sidecar.
func runForward(kind string, args []string) int {
	fs := flag.NewFlagSet(kind, flag.ContinueOnError)
	var c common
	addCommon(fs, &c)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.resolveSession(fs)
	arg := fs.Arg(0)
	k, err := presence.Dial(c.session)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer k.Close()
	msg := presence.Message{Type: kind, ID: "cli"}
	if kind == "focus" {
		if arg == "" {
			arg, _ = os.Getwd()
		}
		abs, _ := filepath.Abs(arg)
		msg.Cwd = abs
		msg.Root = gitRoot(abs)
	} else if kind == "attach" || kind == "select" {
		if arg == "" {
			fmt.Fprintln(os.Stderr, "an agent name or pane id is required")
			return 2
		}
		msg.Target = arg
	}
	if err := k.Send(msg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	res, err := k.WaitFor(ctx, "ack")
	if err != nil {
		fmt.Fprintln(os.Stderr, "no ack:", err)
		return 1
	}
	if res.Error != "" {
		fmt.Fprintln(os.Stderr, res.Error)
		return 1
	}
	fmt.Println("ok")
	return 0
}

func nz(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
