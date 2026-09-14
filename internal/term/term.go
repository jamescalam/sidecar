// Package term runs interactive shells inside the sidecar: each workspace
// gets its own shell (spawned lazily in that workspace's directory) rendered
// through Charm's virtual terminal, so switching workspaces switches shells
// instead of typing `cd` into whatever is running.
package term

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"github.com/jamescalam/sidecar/internal/launch"
)

// Session is one shell in one pty, mirrored into an emulator.
type Session struct {
	Dir  string
	Argv []string

	titleMu sync.Mutex
	title   string

	mu       sync.Mutex
	em       *vt.Emulator
	pty      *os.File
	cmd      *exec.Cmd
	w, h     int
	offset   int // lines scrolled into history (0 = live)
	closed   bool
	exited   bool
	exitedAt time.Time
	exitCode int
	err      error
	notify   func()
}

// Start spawns the user's login shell in dir with a w×h terminal. notify is
// called (from a background goroutine) whenever the screen changed.
func Start(dir string, w, h int, notify func()) (*Session, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return StartCommand(dir, []string{shell, "-l"}, nil, w, h, notify)
}

// StartCommand spawns argv in dir inside a w×h terminal, with extra
// environment entries (KEY=VALUE) on top of the sidecar's own.
func StartCommand(dir string, argv []string, extraEnv []string, w, h int, notify func()) (*Session, error) {
	if w < 2 || h < 1 {
		return nil, errors.New("terminal too small")
	}
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	// Not a herdr pane, and not inside Neovim (whose VIMRUNTIME would break
	// any Vim started here) — see launch.CleanEnv.
	cmd.Env = append(launch.CleanEnv(), "TERM=xterm-256color", "COLORTERM=truecolor", "SIDECAR=1")
	cmd.Env = append(cmd.Env, extraEnv...)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	if err != nil {
		return nil, err
	}
	s := &Session{Dir: dir, Argv: argv, em: vt.NewEmulator(w, h), pty: f, cmd: cmd, w: w, h: h, notify: notify}
	// Callbacks run inside em.Write (under mu), so they must not take mu.
	s.em.SetCallbacks(vt.Callbacks{
		Title: func(t string) {
			s.titleMu.Lock()
			s.title = t
			s.titleMu.Unlock()
		},
	})
	go s.pump()
	go s.drainResponses()
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		s.exited = true
		s.exitedAt = time.Now()
		s.err = err
		if cmd.ProcessState != nil {
			s.exitCode = cmd.ProcessState.ExitCode()
		}
		s.mu.Unlock()
		if s.notify != nil {
			s.notify()
		}
	}()
	return s, nil
}

// drainResponses forwards what the emulator itself wants to send to the
// application (answers to cursor-position or device-attribute queries,
// paste bytes) into the pty. Without this the emulator's write side blocks.
func (s *Session) drainResponses() {
	buf := make([]byte, 4096)
	for {
		n, err := s.em.Read(buf)
		if n > 0 {
			if _, werr := s.pty.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pump copies pty output into the emulator.
func (s *Session) pump() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			_, _ = s.em.Write(buf[:n])
			s.mu.Unlock()
			if s.notify != nil {
				s.notify()
			}
		}
		if err != nil {
			return
		}
	}
}

// Write sends raw bytes (key presses) to the shell.
func (s *Session) Write(p []byte) error {
	s.mu.Lock()
	closed := s.closed || s.exited
	s.mu.Unlock()
	if closed {
		return errors.New("shell exited")
	}
	_, err := s.pty.Write(p)
	return err
}

// Resize changes the terminal size on both sides.
func (s *Session) Resize(w, h int) {
	if w < 2 || h < 1 {
		return
	}
	s.mu.Lock()
	if s.w == w && s.h == h {
		s.mu.Unlock()
		return
	}
	s.w, s.h = w, h
	s.offset = 0
	s.em.Resize(w, h)
	s.mu.Unlock()
	_ = pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
}

// Title is the title the shell last set (OSC 0/2), if any.
func (s *Session) Title() string {
	s.titleMu.Lock()
	defer s.titleMu.Unlock()
	return s.title
}

// Size returns the current terminal size.
func (s *Session) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w, s.h
}

// ExitInfo reports the exit code and time once the process has ended.
func (s *Session) ExitInfo() (code int, at time.Time, exited bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode, s.exitedAt, s.exited
}

// Exited reports whether the shell has ended.
func (s *Session) Exited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exited
}

// Lines renders the visible rows as styled lines (exactly h of them). When
// cursor is set the cell under the cursor is drawn in reverse video; sel, if
// any, is highlighted the same way. A scrolled view or a selection renders
// from cells; the live, unselected screen uses the emulator's renderer.
func (s *Session) Lines(cursor bool, sel *Selection) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offset > 0 || sel != nil {
		return s.renderCells(cursor, sel)
	}
	raw := s.em.Render()
	lines := strings.Split(raw, "\n")
	for len(lines) < s.h {
		lines = append(lines, "")
	}
	if len(lines) > s.h {
		lines = lines[:s.h]
	}
	for i, l := range lines {
		if strings.Contains(l, "\x1b[") {
			lines[i] = l + "\x1b[0m"
		}
	}
	if cursor && !s.exited {
		pos := s.em.CursorPosition()
		if pos.Y >= 0 && pos.Y < len(lines) && pos.X >= 0 && pos.X < s.w {
			line := lines[pos.Y]
			ch := " "
			if c := s.em.CellAt(pos.X, pos.Y); c != nil && c.Content != "" {
				ch = c.Content
			}
			left := ansi.Cut(line, 0, pos.X)
			right := ansi.Cut(line, pos.X+1, s.w)
			lines[pos.Y] = left + "\x1b[7m" + ch + "\x1b[0m" + right
		}
	}
	return lines
}

// Close ends the shell.
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(syscall.SIGHUP)
	}
	_ = s.pty.Close()
	_ = s.em.Close()
}

// Manager keeps one Session per key (a workspace id).
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	notify   func()
}

// NewManager returns an empty manager; notify fires on any screen change.
func NewManager(notify func()) *Manager {
	return &Manager{sessions: map[string]*Session{}, notify: notify}
}

// Get returns the session for key, or nil.
func (m *Manager) Get(key string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[key]
}

// Ensure returns the session for key, starting one in dir when needed (or
// restarting an exited one).
func (m *Manager) Ensure(key, dir string, w, h int) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[key]; ok && !s.Exited() {
		s.Resize(w, h)
		return s, nil
	}
	s, err := Start(dir, w, h, m.notify)
	if err != nil {
		return nil, err
	}
	m.sessions[key] = s
	return s, nil
}

// EnsureCommand is Ensure for an arbitrary command: it returns the live
// session for key, starting argv in dir when there is none (or the previous
// one exited).
func (m *Manager) EnsureCommand(key, dir string, argv, env []string, w, h int) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[key]; ok && !s.Exited() {
		s.Resize(w, h)
		return s, nil
	}
	s, err := StartCommand(dir, argv, env, w, h, m.notify)
	if err != nil {
		return nil, err
	}
	m.sessions[key] = s
	return s, nil
}

// Drop closes and forgets a session.
func (m *Manager) Drop(key string) {
	m.mu.Lock()
	s, ok := m.sessions[key]
	delete(m.sessions, key)
	m.mu.Unlock()
	if ok {
		s.Close()
	}
}

// Close ends every session.
func (m *Manager) Close() {
	m.mu.Lock()
	all := m.sessions
	m.sessions = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		s.Close()
	}
}

// Len is the number of live sessions.
func (m *Manager) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
