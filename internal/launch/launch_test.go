package launch

import (
	"strings"
	"testing"
)

func TestFindHerdrClientIgnoresUnknownSession(t *testing.T) {
	if pid := FindHerdrClient("herdr", "no-such-session-xyz"); pid != 0 {
		t.Fatalf("unexpected client pid %d for a session that does not exist", pid)
	}
}

func TestShellJoinQuotes(t *testing.T) {
	got := shellJoin([]string{"a b", "it's"})
	if got != `'a b' 'it'\''s'` {
		t.Fatalf("shellJoin = %s", got)
	}
}

func TestCleanEnvDropsHerdrVars(t *testing.T) {
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_PANE_ID", "w1:p1")
	t.Setenv("VIMRUNTIME", "/nvim/runtime")
	t.Setenv("MYVIMRC", "/me/init.lua")
	t.Setenv("VIMINIT", "keep-me") // a user's own Vim setting stays
	kept := false
	for _, e := range CleanEnv() {
		if e == "VIMINIT=keep-me" {
			kept = true
		}
		if strings.HasPrefix(e, "VIMRUNTIME=") || strings.HasPrefix(e, "MYVIMRC=") {
			t.Fatalf("CleanEnv kept Neovim's %q", e)
		}
		if len(e) >= 6 && e[:6] == "HERDR_" {
			t.Fatalf("CleanEnv kept %q", e)
		}
	}
	if !kept {
		t.Fatal("CleanEnv dropped VIMINIT")
	}
}

func TestIsDefaultShell(t *testing.T) {
	if !isDefaultShell("/usr/bin/login -flp james /bin/bash --noprofile --norc -c exec -l /bin/zsh") {
		t.Fatal("ghostty default shell not recognised")
	}
	if isDefaultShell("/usr/bin/login -flp james /Users/james/.local/bin/herdr --session nvim") {
		t.Fatal("our command must not count as a default shell")
	}
}

func TestWindowTitlesAreASCII(t *testing.T) {
	for _, title := range []string{WindowTitle("nvim"), WindowTitle(""), HerdrWindowTitle("nvim")} {
		for _, r := range title {
			if r > 127 {
				t.Fatalf("title %q contains non-ASCII %q; process matching runs in the C locale", title, r)
			}
		}
	}
}
