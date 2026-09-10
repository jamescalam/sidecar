package presence

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// Conn is one connected client.
type Conn struct {
	id      int
	c       net.Conn
	mu      sync.Mutex
	Client  string
	PID     int
	closed  bool
	greeted bool // sent at least one message (liveness probes never do)
}

// Send writes one message to this client.
func (k *Conn) Send(m Message) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return errors.New("closed")
	}
	_ = k.c.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := k.c.Write(Encode(m))
	return err
}

// ID is a stable per-connection number.
func (k *Conn) ID() int { return k.id }

// Handler receives every decoded message; Bye is delivered when a client
// disconnects.
type Handler func(k *Conn, m Message)

// Server owns the presence socket and the state file.
type Server struct {
	Session string
	Path    string
	Info    Info

	handler Handler
	ln      net.Listener
	mu      sync.Mutex
	conns   map[int]*Conn
	nextID  int
}

// ErrAlreadyRunning means another sidecar owns this session's socket.
var ErrAlreadyRunning = errors.New("a sidecar is already running for this session")

// Listen binds the socket (cleaning a stale one), writes the state file and
// starts accepting. It returns ErrAlreadyRunning if a live sidecar answers.
func Listen(session string, info Info, h Handler) (*Server, error) {
	path := SocketPath(session)
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
			c.Close()
			return nil, ErrAlreadyRunning
		}
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	info.Socket = path
	info.Session = session
	if info.PID == 0 {
		info.PID = os.Getpid()
	}
	if info.StartedUnix == 0 {
		info.StartedUnix = time.Now().Unix()
	}
	s := &Server{Session: session, Path: path, Info: info, handler: h, ln: ln, conns: map[int]*Conn{}}
	if err := s.writeInfo(); err != nil {
		ln.Close()
		return nil, err
	}
	go s.accept()
	return s, nil
}

func (s *Server) writeInfo() error {
	b, err := json.MarshalIndent(s.Info, "", "  ")
	if err != nil {
		return err
	}
	tmp := InfoPath(s.Session) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, InfoPath(s.Session))
}

func (s *Server) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.nextID++
		k := &Conn{id: s.nextID, c: c}
		s.conns[k.id] = k
		s.mu.Unlock()
		go s.serve(k)
	}
}

func (s *Server) serve(k *Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, k.id)
		s.mu.Unlock()
		k.mu.Lock()
		k.closed = true
		k.mu.Unlock()
		k.c.Close()
		if s.handler != nil && k.greeted {
			s.handler(k, Message{Type: "bye", Client: k.Client, PID: k.PID})
		}
	}()
	rd := bufio.NewReaderSize(k.c, 1<<20)
	for {
		line, err := rd.ReadBytes('\n')
		if len(line) > 1 {
			var m Message
			if jerr := json.Unmarshal(line, &m); jerr == nil {
				k.greeted = true
				if m.Type == "hello" {
					k.Client, k.PID = m.Client, m.PID
				}
				if m.Type == "ping" {
					_ = k.Send(Message{Type: "pong", Ref: m.ID})
					continue
				}
				if s.handler != nil {
					s.handler(k, m)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// Broadcast sends a message to every connected client.
func (s *Server) Broadcast(m Message) {
	s.mu.Lock()
	conns := make([]*Conn, 0, len(s.conns))
	for _, k := range s.conns {
		conns = append(conns, k)
	}
	s.mu.Unlock()
	for _, k := range conns {
		_ = k.Send(m)
	}
}

// Clients counts connected clients (optionally only a given kind).
func (s *Server) Clients(kind string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind == "" {
		return len(s.conns)
	}
	n := 0
	for _, k := range s.conns {
		if k.Client == kind {
			n++
		}
	}
	return n
}

// Close stops accepting, drops clients and removes the socket + state file.
func (s *Server) Close() {
	s.ln.Close()
	s.mu.Lock()
	for _, k := range s.conns {
		k.c.Close()
	}
	s.mu.Unlock()
	_ = os.Remove(s.Path)
	_ = os.Remove(InfoPath(s.Session))
}

// ── Client side ──────────────────────────────────────────────────────────────

// Status reads the state file and checks the socket answers. running is false
// when the file is missing or the socket is dead (a stale file is removed).
func Status(session string) (info Info, running bool) {
	b, err := os.ReadFile(InfoPath(session))
	if err != nil {
		return Info{}, false
	}
	if json.Unmarshal(b, &info) != nil {
		return Info{}, false
	}
	c, err := net.DialTimeout("unix", SocketPath(session), 300*time.Millisecond)
	if err != nil {
		_ = os.Remove(InfoPath(session))
		_ = os.Remove(SocketPath(session))
		return info, false
	}
	c.Close()
	return info, true
}

// Client is a one-shot connection used by the CLI subcommands.
type Client struct {
	c  net.Conn
	rd *bufio.Reader
}

// Dial connects to the session's sidecar.
func Dial(session string) (*Client, error) {
	c, err := net.DialTimeout("unix", SocketPath(session), 500*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("no sidecar for session %q: %w", displaySession(session), err)
	}
	return &Client{c: c, rd: bufio.NewReaderSize(c, 1<<20)}, nil
}

func displaySession(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

// Send writes one message.
func (k *Client) Send(m Message) error {
	_ = k.c.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := k.c.Write(Encode(m))
	return err
}

// Recv reads one message, honouring ctx.
func (k *Client) Recv(ctx context.Context) (Message, error) {
	if dl, ok := ctx.Deadline(); ok {
		_ = k.c.SetReadDeadline(dl)
	}
	line, err := k.rd.ReadBytes('\n')
	if err != nil {
		return Message{}, err
	}
	var m Message
	return m, json.Unmarshal(line, &m)
}

// WaitFor reads until a message of the wanted type arrives (or ctx ends).
func (k *Client) WaitFor(ctx context.Context, typ string) (Message, error) {
	for {
		m, err := k.Recv(ctx)
		if err != nil {
			return Message{}, err
		}
		if m.Type == typ {
			return m, nil
		}
	}
}

// Close closes the connection.
func (k *Client) Close() { k.c.Close() }
