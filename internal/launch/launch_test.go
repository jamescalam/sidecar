package launch

import "testing"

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
	for _, e := range CleanEnv() {
		if len(e) >= 6 && e[:6] == "HERDR_" {
			t.Fatalf("CleanEnv kept %q", e)
		}
	}
}
