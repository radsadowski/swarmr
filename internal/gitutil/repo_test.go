package gitutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// initRepo creates a temp repository with one commit on main.
func initRepo(t *testing.T) *Repo {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644)
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-m", "init")
	repo, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestDefaultBranchNoRemote(t *testing.T) {
	r := initRepo(t)
	got, err := r.DefaultBranch()
	if err != nil {
		t.Fatal(err)
	}
	if got != "main" {
		t.Errorf("DefaultBranch = %q, want main", got)
	}
}

func TestDefaultBranchFromRemoteHead(t *testing.T) {
	r := initRepo(t)
	cloneDir := t.TempDir()
	gitRun(t, cloneDir, "clone", "-q", r.Dir(), ".")
	c, err := Open(cloneDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.DefaultBranch()
	if err != nil {
		t.Fatal(err)
	}
	if got != "main" {
		t.Errorf("DefaultBranch from clone = %q, want main", got)
	}
}

func TestWorktreeAddListRemove(t *testing.T) {
	r := initRepo(t)
	wt := filepath.Join(r.Dir(), ".worktrees", "fix-login")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.WorktreeAdd(wt, "swarmr/fix-login", "main"); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	wts, err := r.Worktrees()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, w := range wts {
		if w.Path == wt && w.Branch == "swarmr/fix-login" {
			found = true
		}
	}
	if !found {
		t.Errorf("worktree not listed: %+v", wts)
	}
	if err := r.WorktreeRemove(wt); err != nil {
		t.Fatalf("WorktreeRemove: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree dir still present")
	}
}

func TestWorktreeAddExistingBranch(t *testing.T) {
	r := initRepo(t)
	gitRun(t, r.Dir(), "branch", "feature", "main")
	wt := filepath.Join(r.Dir(), ".worktrees", "feature")
	if err := r.WorktreeAddExisting(wt, "feature"); err != nil {
		t.Fatalf("WorktreeAddExisting: %v", err)
	}
}

func TestBranchExistsAndDelete(t *testing.T) {
	r := initRepo(t)
	if exists, _ := r.BranchExists("feature"); exists {
		t.Error("feature must not exist yet")
	}
	gitRun(t, r.Dir(), "branch", "feature", "main")
	if exists, _ := r.BranchExists("feature"); !exists {
		t.Error("feature must exist")
	}
	if err := r.DeleteBranch("feature"); err != nil {
		t.Fatalf("DeleteBranch merged branch: %v", err)
	}
}

func TestDeleteBranchRefusesUnmerged(t *testing.T) {
	r := initRepo(t)
	wt := filepath.Join(r.Dir(), ".worktrees", "x")
	os.MkdirAll(filepath.Dir(wt), 0o755)
	r.WorktreeAdd(wt, "swarmr/x", "main")
	// Commit inside the worktree so the branch diverges.
	gitRun(t, wt, "add", ".")
	os.WriteFile(filepath.Join(wt, "b.txt"), []byte("x\n"), 0o644)
	gitRun(t, wt, "add", ".")
	gitRun(t, wt, "commit", "-m", "diverge")
	if err := r.DeleteBranch("swarmr/x"); err == nil {
		t.Error("DeleteBranch must refuse unmerged branches")
	}
}

func TestDeleteRemoteBranch(t *testing.T) {
	// A repo without an origin remote must error, not silently pass.
	r0 := initRepo(t)
	if err := r0.DeleteRemoteBranch("origin", "feature"); err == nil {
		t.Error("repo without origin must error")
	}

	r := initRepo(t)
	origin := t.TempDir()
	gitRun(t, origin, "init", "--bare", "-b", "main")
	gitRun(t, r.Dir(), "remote", "add", "origin", origin)
	gitRun(t, r.Dir(), "push", "-q", "origin", "main:feature")

	if exists, err := r.RemoteBranchExists("origin", "feature"); err != nil || !exists {
		t.Fatalf("feature must exist on origin: exists=%v err=%v", exists, err)
	}
	if err := r.DeleteRemoteBranch("origin", "feature"); err != nil {
		t.Fatalf("DeleteRemoteBranch: %v", err)
	}
	if exists, _ := r.RemoteBranchExists("origin", "feature"); exists {
		t.Error("feature must be gone from origin")
	}
	// A branch that was never pushed is a no-op.
	if err := r.DeleteRemoteBranch("origin", "never-pushed"); err != nil {
		t.Errorf("missing remote branch must be a no-op: %v", err)
	}
}

func TestEnsureGitignoreEntry(t *testing.T) {
	r := initRepo(t)
	changed, err := r.EnsureGitignoreEntry(".worktrees/")
	if err != nil || !changed {
		t.Fatalf("first call: changed=%v err=%v", changed, err)
	}
	changed, err = r.EnsureGitignoreEntry(".worktrees/")
	if err != nil || changed {
		t.Fatalf("second call must be idempotent: changed=%v err=%v", changed, err)
	}
	data, _ := os.ReadFile(filepath.Join(r.Dir(), ".gitignore"))
	if !strings.Contains(string(data), ".worktrees/") {
		t.Errorf(".gitignore missing entry: %q", data)
	}
}

func TestOpenRejectsNonRepo(t *testing.T) {
	if _, err := Open(t.TempDir()); err == nil {
		t.Error("Open must reject a non-repository")
	}
}

func TestBranches(t *testing.T) {
	r := initRepo(t)
	gitRun(t, r.Dir(), "branch", "feature", "main")
	gitRun(t, r.Dir(), "branch", "bugfix", "main")
	branches, err := r.Branches()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"bugfix", "feature", "main"}
	if strings.Join(branches, ",") != strings.Join(want, ",") {
		t.Errorf("Branches = %v, want %v", branches, want)
	}
}
