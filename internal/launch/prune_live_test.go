package launch

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// Launches a real Ghostty instance whose only surface is a default shell and
// checks PruneDefaultShells closes it. Gated: SIDECAR_LIVE_GHOSTTY=1.
func TestPruneDefaultShellsLive(t *testing.T) {
	if os.Getenv("SIDECAR_LIVE_GHOSTTY") == "" {
		t.Skip("set SIDECAR_LIVE_GHOSTTY=1 to run")
	}
	title := "prune-live-" + strconv.Itoa(os.Getpid())
	cmd := exec.Command("open", "-na", "Ghostty.app", "--args", "--title="+title)
	cmd.Env = CleanEnv()
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	insts := ghosttyInstances(title)
	if len(insts) != 1 {
		t.Fatalf("instances: %v", insts)
	}
	before := children(insts[0])
	t.Logf("before: %d surfaces: %v", len(before), before)
	PruneDefaultShells(title, 3*time.Second)
	after := children(insts[0])
	t.Logf("after: %d surfaces", len(after))
	_ = exec.Command("kill", "-9", strconv.Itoa(insts[0])).Run()
	if len(after) != 0 {
		t.Fatalf("default shell survived pruning: %v", after)
	}
}
