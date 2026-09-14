package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/jamescalam/sidecar/internal/config"
	"github.com/jamescalam/sidecar/internal/presence"
	"github.com/jamescalam/sidecar/internal/term"
)

// Program panels: user-defined terminal panels from [panels.<id>] entries
// with a command and/or script. Each runs in its own pty through the same
// emulator as the shell panel, so scrolling, drag-to-copy and key forwarding
// come for free. Sessions are keyed by panel id, or by id@workspace for
// programs that follow the active herdr workspace.

// programKey names the session a program panel shows right now.
func (m *Model) programKey(p config.Program) (key, dir string) {
	if p.PerWorkspace() {
		ws := m.activeWS()
		if ws == "" {
			if d := m.activeDir(); d != "" && !m.herdrOn() {
				return p.ID + "@local", d // no herdr: follow the sidecar's directory
			}
			return "", ""
		}
		return p.ID + "@" + ws, m.activeDir()
	}
	dir = p.Cwd
	if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") {
		home, _ := os.UserHomeDir()
		if dir == "" || dir == "~" {
			dir = home
		} else {
			dir = filepath.Join(home, dir[2:])
		}
	}
	return p.ID, dir
}

// programArgv builds what to run: the login shell execs the command, or
// bash runs the script (with the command exec'd at its end when both are
// set). The script lives in the state dir so it survives to be inspected.
func programArgv(p config.Program) ([]string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	if p.Script == "" {
		return []string{shell, "-l", "-i", "-c", "exec " + p.Command}, nil
	}
	dir := filepath.Join(presence.Dir(), "programs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	body := p.Script
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if p.Command != "" {
		body += "exec " + p.Command + "\n"
	}
	file := filepath.Join(dir, p.ID+".sh")
	if err := os.WriteFile(file, []byte(body), 0o700); err != nil {
		return nil, err
	}
	return []string{shell, "-l", "-i", "-c", "exec bash " + shellQuote(file)}, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func programEnv(p config.Program) []string {
	var env []string
	for k, v := range p.Env {
		env = append(env, k+"="+v)
	}
	env = append(env, "SIDECAR_PANEL="+p.ID)
	return env
}

// ensureProgram starts (or restarts) the session behind a program panel.
func (m *Model) ensureProgram(id string) *term.Session {
	if m.progs == nil {
		return nil
	}
	p, ok := m.ui.Programs[id]
	if !ok {
		return nil
	}
	key, dir := m.programKey(p)
	if key == "" {
		return nil
	}
	if s := m.progs.Get(key); s != nil && !s.Exited() {
		return s
	}
	if s := m.progs.Get(key); s != nil && s.Exited() && !m.progRestart[key] {
		return s // stays visible as "exited" until asked to restart
	}
	delete(m.progRestart, key)
	w, h := 80, 24
	if r, ok := m.geom.rect(id); ok && r.W >= 10 && r.H >= 3 {
		w, h = r.W, r.H
	}
	argv, err := programArgv(p)
	if err != nil {
		m.progErr[id] = err.Error()
		return nil
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		m.progErr[id] = "cwd not found: " + dir
		return nil
	}
	s, err := m.progs.EnsureCommand(key, dir, argv, programEnv(p), w, h)
	if err != nil {
		m.progErr[id] = err.Error()
		return nil
	}
	delete(m.progErr, id)
	m.progKeys[id] = key
	return s
}

// programSession is the session a program panel currently shows, if any.
func (m *Model) programSession(id string) *term.Session {
	if m.progs == nil {
		return nil
	}
	p, ok := m.ui.Programs[id]
	if !ok {
		return nil
	}
	key, _ := m.programKey(p)
	if key == "" {
		return nil
	}
	return m.progs.Get(key)
}

// syncPrograms makes sure every visible program panel has a live session,
// restarting exited ones that asked for it after a short pause.
func (m *Model) syncPrograms() {
	if m.progs == nil || m.ui == nil {
		return
	}
	for id, p := range m.ui.Programs {
		if !m.geom.has(id) {
			continue
		}
		s := m.programSession(id)
		if s != nil && s.Exited() && p.Restart {
			if _, at, _ := s.ExitInfo(); time.Since(at) > 2*time.Second {
				key, _ := m.programKey(p)
				m.progRestart[key] = true
			}
		}
		m.ensureProgram(id)
	}
}

// restartProgram restarts a program panel's session now.
func (m *Model) restartProgram(id string) {
	p, ok := m.ui.Programs[id]
	if !ok {
		return
	}
	key, _ := m.programKey(p)
	if key == "" {
		return
	}
	if s := m.progs.Get(key); s != nil {
		m.progs.Drop(key)
	}
	m.progRestart[key] = true
	m.ensureProgram(id)
}

// isProgram reports whether a panel id is a program panel.
func (m *Model) isProgram(id string) bool {
	if m.ui == nil {
		return false
	}
	_, ok := m.ui.Programs[id]
	return ok
}

// focusedSession is the terminal session behind the focused panel (the shell
// or a program panel), or nil.
func (m *Model) focusedSession() (*term.Session, string) {
	switch m.panel {
	case panelTerm:
		if m.terms == nil {
			return nil, ""
		}
		return m.terms.Get(m.termKey), "shell"
	case panelProgram:
		return m.programSession(m.progID), m.progID
	}
	return nil, ""
}

// programView draws a program panel.
func (m *Model) programView(id string, w, h int) string {
	innerW, innerH := w-4, h-2
	p := m.ui.Programs[id]
	focused := m.panel == panelProgram && m.progID == id
	title := p.Title
	if p.PerWorkspace() {
		if ws := m.activeWS(); ws != "" {
			title += " · " + m.st.WorkspaceLabel(ws)
		}
	}
	sess := m.programSession(id)
	if sess == nil {
		hint := "starting " + firstWord(p.Command) + "…"
		if e := m.progErr[id]; e != "" {
			hint = "failed: " + e + "\n" + stDimmer.Render("enter restarts")
		} else if p.PerWorkspace() && m.activeWS() == "" {
			hint = "no active workspace yet"
		} else if p.Command == "" {
			hint = "starting script…"
		}
		return panel(title, stDim.Render(hint), w, h, focused)
	}
	sess.Resize(innerW, innerH)
	if code, at, exited := sess.ExitInfo(); exited {
		if p.Restart {
			title += stWarn.Render("  exited · restarting")
		} else {
			title += stWarn.Render(fmt.Sprintf("  exited %d · enter restarts", code)) + stDimmer.Render("  "+humanDur(time.Since(at))+" ago")
		}
	} else if t := sess.Title(); t != "" && t != p.Title {
		title += stDimmer.Render("  " + truncate(t, max(8, innerW-lipgloss.Width(title)-4)))
	}
	if off := sess.Offset(); off > 0 {
		title += stWarn.Render(fmt.Sprintf("  ↑%d", off))
	}
	var sel *term.Selection
	if focused {
		sel = m.termSel
	}
	lines := sess.Lines(focused, sel)
	for i, l := range lines {
		lines[i] = truncate(l, innerW)
	}
	return panel(title, joinLines(lines), w, h, focused)
}

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return "program"
	}
	return f[0]
}
