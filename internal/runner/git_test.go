package runner

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// TestChanged: which scenario files have uncommitted changes, also when the
// project folder is reached through another path than git's real one.
func TestChanged(t *testing.T) {
	t.Run("SA-032 uncommitted scenario files on any drive mapping", testChanged)
}

func testChanged(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	// The project sits below the repository's top folder, as a module in a
	// monorepo does.
	proj := filepath.Join(repo, "proj")
	for _, id := range []string{"SA-001", "SA-002"} {
		writeFile(t, filepath.Join(proj, "acceptance", id+".md"), "---\nid: "+id+"\n---\n")
	}
	writeFile(t, filepath.Join(proj, "main.go"), "package main\n")
	gitRun(t, repo, "init", "-q")
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "scenarios")
	// SA-001 edited, SA-003 new (untracked), SA-002 as committed; a change
	// outside the scenario folder is not asked about.
	writeFile(t, filepath.Join(proj, "acceptance", "SA-001.md"), "---\nid: SA-001\ntitle: edited\n---\n")
	writeFile(t, filepath.Join(proj, "acceptance", "SA-003.md"), "---\nid: SA-003\n---\n")
	writeFile(t, filepath.Join(proj, "main.go"), "package main // edited\n")

	check := func(t *testing.T, dir string) {
		t.Helper()
		got := Changed(ctx, dir, "acceptance")
		want := map[string]bool{
			PathKey(filepath.Join(dir, "acceptance", "SA-001.md")): true,
			PathKey(filepath.Join(dir, "acceptance", "SA-003.md")): true,
		}
		if !maps.Equal(got, want) {
			t.Errorf("Changed(%s):\n got %v\nwant %v", dir, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
		}
	}
	t.Run("the project folder", func(t *testing.T) { check(t, proj) })
	t.Run("the project folder through a link (like a subst or mapped drive)", func(t *testing.T) {
		// git reports the real path as the repository's top folder, so the
		// files must be matched relative to the folder as it was given.
		link := filepath.Join(root, "link")
		if err := makeLink(repo, link); err != nil {
			t.Skipf("cannot make a link here: %v", err)
		}
		t.Cleanup(func() { os.Remove(link) }) // the link only, never what it points to
		check(t, filepath.Join(link, "proj"))
	})
	t.Run("outside git", func(t *testing.T) {
		if got := Changed(ctx, t.TempDir(), "acceptance"); len(got) != 0 {
			t.Errorf("outside git: %v", got)
		}
	})
}

func TestChangedPaths(t *testing.T) {
	status := " M proj/acceptance/SA-001.md\x00?? proj/acceptance/SA-003.md\x00" +
		"R  proj/acceptance/SA-005.md\x00proj/acceptance/SA-004.md\x00" +
		" M other/acceptance/SA-009.md\x00"
	for _, tc := range []struct {
		prefix string
		want   []string
	}{
		{"proj/", []string{"acceptance/SA-001.md", "acceptance/SA-003.md", "acceptance/SA-005.md"}},
		{"", []string{"proj/acceptance/SA-001.md", "proj/acceptance/SA-003.md", "proj/acceptance/SA-005.md", "other/acceptance/SA-009.md"}},
		{"elsewhere/", nil},
	} {
		if got := changedPaths(status, tc.prefix); !slices.Equal(got, tc.want) {
			t.Errorf("prefix %q: got %q, want %q", tc.prefix, got, tc.want)
		}
	}
	if runtime.GOOS == "windows" {
		if got := changedPaths(" M Proj/acceptance/SA-001.md\x00", "proj/"); !slices.Equal(got, []string{"acceptance/SA-001.md"}) {
			t.Errorf("case on Windows: got %q", got)
		}
	}
}

// makeLink points link at the folder target: a junction on Windows (no
// admin rights needed, unlike a symbolic link), a symbolic link elsewhere.
func makeLink(target, link string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
	}
	return os.Symlink(target, link)
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
