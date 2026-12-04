package runner

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Head returns the commit checked out in dir (git rev-parse --short HEAD)
// and whether the tree has uncommitted changes. Outside a git repository,
// or without git, it returns "" and false.
func Head(ctx context.Context, dir string) (commit string, dirty bool) {
	out, err := git(ctx, dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", false
	}
	commit = strings.TrimSpace(out)
	st, err := git(ctx, dir, "status", "--porcelain")
	return commit, err == nil && strings.TrimSpace(st) != ""
}

// Changed returns the files under dir/sub that git sees as changed or
// untracked, as absolute paths in PathKey form under dir as given. Outside
// git it is empty.
//
// git prints paths from the top of the repository, and its idea of that top
// folder is the real path: on a subst or mapped drive, or through a link or
// junction, it is not under dir as given. So the paths are taken relative
// to dir with the prefix git reports for it (rev-parse --show-prefix, the
// folder's place inside the repository), never joined to --show-toplevel.
func Changed(ctx context.Context, dir, sub string) map[string]bool {
	out := map[string]bool{}
	pre, err := git(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return out
	}
	st, err := git(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", sub)
	if err != nil {
		return out
	}
	for _, rel := range changedPaths(st, strings.TrimSpace(pre)) {
		out[PathKey(filepath.Join(dir, filepath.FromSlash(rel)))] = true
	}
	return out
}

// changedPaths reads git status --porcelain=v1 -z output (paths from the
// top of the repository) and returns the paths under prefix (the folder's
// place in the repository, "" or ending in "/"), relative to that folder.
func changedPaths(status, prefix string) []string {
	var out []string
	entries := strings.Split(status, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		path := e[3:]
		if e[0] == 'R' || e[0] == 'C' {
			i++ // the old name follows
		}
		if rel, ok := cutPrefixFold(path, prefix); ok && rel != "" {
			out = append(out, rel)
		}
	}
	return out
}

// cutPrefixFold is strings.CutPrefix, ignoring case on Windows (the case
// git keeps in the index can differ from the folder's on disk).
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) {
		return s, false
	}
	if s[:len(prefix)] == prefix || runtime.GOOS == "windows" && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// PathKey normalises a path for comparison: absolute, forward slashes,
// lower case on Windows.
func PathKey(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	treeAttrs(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}
