package gitinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}

func TestReadSummarisesWorktree(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "git", "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644)
	run(t, dir, "git", "add", "a.txt")
	run(t, dir, "git", "commit", "-q", "-m", "first commit")
	// unstaged edit (+1 -1), staged new file (+3), untracked file
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\nthree\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("x\ny\nz\n"), 0o644)
	run(t, dir, "git", "add", "b.txt")
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte("?\n"), 0o644)

	info, err := Read(context.Background(), filepath.Join(dir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Branch != "main" || info.Detached {
		t.Errorf("branch %q detached=%v", info.Branch, info.Detached)
	}
	if info.StagedFiles != 1 || info.StagedAdd != 3 || info.StagedDel != 0 {
		t.Errorf("staged: files=%d +%d -%d", info.StagedFiles, info.StagedAdd, info.StagedDel)
	}
	if info.UnstagedFiles != 1 || info.UnstagedAdd != 1 || info.UnstagedDel != 1 {
		t.Errorf("unstaged: files=%d +%d -%d", info.UnstagedFiles, info.UnstagedAdd, info.UnstagedDel)
	}
	if info.UntrackedFiles != 1 || info.Clean() {
		t.Errorf("untracked=%d clean=%v", info.UntrackedFiles, info.Clean())
	}
	if info.LastSubject != "first commit" || info.LastHash == "" || info.LastAge == "" {
		t.Errorf("last commit: %+v", info)
	}
	if _, err := Read(context.Background(), t.TempDir()); err != ErrNotRepo {
		t.Errorf("expected ErrNotRepo, got %v", err)
	}
}
