package presence

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	got := make(chan Message, 8)
	srv, err := Listen("t", Info{Version: "test"}, func(k *Conn, m Message) {
		got <- m
		if m.Type == "hello" {
			_ = k.Send(Message{Type: "welcome", Ref: m.ID})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, running := Status("t"); !running {
		t.Fatal("Status should report running")
	}
	if _, err := Listen("t", Info{}, nil); err != ErrAlreadyRunning {
		t.Fatalf("second Listen: %v", err)
	}
	k, err := Dial("t")
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.Send(Message{Type: "hello", ID: "1", Client: "nvim", PID: 7}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	w, err := k.WaitFor(ctx, "welcome")
	if err != nil || w.Ref != "1" {
		t.Fatalf("welcome: %+v %v", w, err)
	}
	if srv.Clients("nvim") != 1 {
		t.Fatalf("clients: %d", srv.Clients("nvim"))
	}
	_ = k.Send(Message{Type: "ping", ID: "p"})
	if pong, err := k.WaitFor(ctx, "pong"); err != nil || pong.Ref != "p" {
		t.Fatalf("pong: %+v %v", pong, err)
	}
	srv.Broadcast(Message{Type: "state", State: &Summary{Session: "t", Counts: map[string]int{"working": 1}}})
	st, err := k.WaitFor(ctx, "state")
	if err != nil || st.State == nil || st.State.Counts["working"] != 1 {
		t.Fatalf("state: %+v %v", st, err)
	}
	k.Close()
	select {
	case m := <-got: // hello
		if m.Type != "hello" {
			t.Fatalf("first message %q", m.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("no hello delivered")
	}
	select {
	case m := <-got:
		if m.Type != "bye" || m.Client != "nvim" {
			t.Fatalf("expected bye for nvim, got %+v", m)
		}
	case <-time.After(time.Second):
		t.Fatal("no bye delivered")
	}
	srv.Close()
	if _, err := os.Stat(filepath.Join(dir, "herd-sidecar", "t.sock")); !os.IsNotExist(err) {
		t.Fatal("socket should be removed on Close")
	}
	if _, running := Status("t"); running {
		t.Fatal("Status should report stopped")
	}
}
