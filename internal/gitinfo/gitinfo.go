// Package gitinfo summarises a git worktree for the sidecar's git panel:
// branch, ahead/behind, staged and unstaged line counts, untracked files and
// the last commit. Everything shells out to git; nothing is written.
package gitinfo

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Info is one snapshot of a repository's state.
type Info struct {
	Root     string // repo top level
	Branch   string // "main", or "HEAD@abc1234" when detached
	Detached bool
	Upstream string
	Ahead    int
	Behind   int

	StagedFiles     int
	StagedAdd       int
	StagedDel       int
	UnstagedFiles   int
	UnstagedAdd     int
	UnstagedDel     int
	UntrackedFiles  int
	ConflictedFiles int
	Stashes         int

	LastHash    string
	LastSubject string
	LastAge     string // "3 hours ago"
	LastAuthor  string

	FetchedAt time.Time
}

// Clean reports whether the worktree has no changes at all.
func (i Info) Clean() bool {
	return i.StagedFiles == 0 && i.UnstagedFiles == 0 && i.UntrackedFiles == 0 && i.ConflictedFiles == 0
}

// IsRepo reports whether dir is inside a git worktree, returning its root.
func IsRepo(ctx context.Context, dir string) (string, bool) {
	out, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil || out == "" {
		return "", false
	}
	return out, true
}

// Read collects the summary for the worktree containing dir.
func Read(ctx context.Context, dir string) (*Info, error) {
	root, ok := IsRepo(ctx, dir)
	if !ok {
		return nil, ErrNotRepo
	}
	info := &Info{Root: root, FetchedAt: time.Now()}
	if b, err := git(ctx, root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = b
	}
	if info.Branch == "HEAD" || info.Branch == "" {
		info.Detached = true
		if h, err := git(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
			info.Branch = "HEAD@" + h
		}
	}
	if up, err := git(ctx, root, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil && up != "" {
		info.Upstream = up
		if lr, err := git(ctx, root, "rev-list", "--left-right", "--count", "@{upstream}...HEAD"); err == nil {
			parts := strings.Fields(lr)
			if len(parts) == 2 {
				info.Behind, _ = strconv.Atoi(parts[0])
				info.Ahead, _ = strconv.Atoi(parts[1])
			}
		}
	}
	if st, err := git(ctx, root, "status", "--porcelain=v2", "--untracked-files=normal"); err == nil {
		parseStatus(st, info)
	}
	if ds, err := git(ctx, root, "diff", "--shortstat"); err == nil {
		info.UnstagedAdd, info.UnstagedDel = parseShortstat(ds)
	}
	if ds, err := git(ctx, root, "diff", "--cached", "--shortstat"); err == nil {
		info.StagedAdd, info.StagedDel = parseShortstat(ds)
	}
	if n, err := git(ctx, root, "stash", "list"); err == nil && n != "" {
		info.Stashes = len(strings.Split(n, "\n"))
	}
	if l, err := git(ctx, root, "log", "-1", "--format=%h%x00%s%x00%cr%x00%an"); err == nil && l != "" {
		parts := strings.SplitN(l, "\x00", 4)
		if len(parts) == 4 {
			info.LastHash, info.LastSubject, info.LastAge, info.LastAuthor = parts[0], parts[1], parts[2], parts[3]
		}
	}
	return info, nil
}

// ErrNotRepo is returned by Read for directories outside any git worktree.
var ErrNotRepo = errNotRepo{}

type errNotRepo struct{}

func (errNotRepo) Error() string { return "not a git repository" }

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "--no-optional-locks"}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// parseStatus counts porcelain v2 entries: "1 XY …" (ordinary changes),
// "2 XY …" (renames), "u …" (unmerged), "? path" (untracked).
func parseStatus(s string, info *Info) {
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case '1', '2':
			f := strings.Fields(line)
			if len(f) < 2 || len(f[1]) != 2 {
				continue
			}
			x, y := f[1][0], f[1][1]
			if x != '.' {
				info.StagedFiles++
			}
			if y != '.' {
				info.UnstagedFiles++
			}
		case 'u':
			info.ConflictedFiles++
		case '?':
			info.UntrackedFiles++
		}
	}
}

var reIns = regexp.MustCompile(`(\d+) insertion`)
var reDel = regexp.MustCompile(`(\d+) deletion`)

func parseShortstat(s string) (add, del int) {
	if m := reIns.FindStringSubmatch(s); m != nil {
		add, _ = strconv.Atoi(m[1])
	}
	if m := reDel.FindStringSubmatch(s); m != nil {
		del, _ = strconv.Atoi(m[1])
	}
	return
}

// Rel makes p relative to the repo root for display.
func (i Info) Rel(p string) string {
	if r, err := filepath.Rel(i.Root, p); err == nil {
		return r
	}
	return p
}
