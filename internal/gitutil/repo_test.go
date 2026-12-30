package gitutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"swarmr/internal/cmdlog"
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

// initRepoWithOrigin creates a temp repository with a bare origin remote
// and one commit on main. The origin is returned as a path.
func initRepoWithOrigin(t *testing.T) (*Repo, string) {
	t.Helper()
	r := initRepo(t)
	origin := t.TempDir()
	gitRun(t, origin, "init", "--bare", "-b", "main")
	gitRun(t, r.Dir(), "remote", "add", "origin", origin)
	gitRun(t, r.Dir(), "push", "-q", "origin", "main")
	return r, origin
}

// pushFeature creates a feature branch on the origin and fetches it.
// The local feature branch is removed, so only the remote holds it.
// The remote name is returned so a test can add a second remote.
func pushFeature(t *testing.T, r *Repo) {
	t.Helper()
	gitRun(t, r.Dir(), "checkout", "-q", "-b", "feature")
	os.WriteFile(filepath.Join(r.Dir(), "b.txt"), []byte("feature\n"), 0o644)
	gitRun(t, r.Dir(), "add", ".")
	gitRun(t, r.Dir(), "commit", "-m", "feature")
	gitRun(t, r.Dir(), "push", "-q", "origin", "feature")
	gitRun(t, r.Dir(), "checkout", "-q", "main")
	gitRun(t, r.Dir(), "branch", "-D", "feature")
	gitRun(t, r.Dir(), "fetch", "-q", "origin")
}

// pushFeatureTo pushes the feature branch to a second remote and
// fetches it. The branch must exist on the origin already.
func pushFeatureTo(t *testing.T, r *Repo, remote, dir string) {
	t.Helper()
	gitRun(t, r.Dir(), "remote", "add", remote, dir)
	gitRun(t, r.Dir(), "push", "-q", remote, "refs/remotes/origin/feature:refs/heads/feature")
	gitRun(t, r.Dir(), "fetch", "-q", remote)
}

// labels returns the labels of a branch list.
func labels(refs []BranchRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Label())
	}
	return out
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

func TestBranchExistsMissing(t *testing.T) {
	r := initRepo(t)
	exists, err := r.BranchExists("nope")
	if err != nil {
		t.Fatalf("a missing branch must not be an error: %v", err)
	}
	if exists {
		t.Error("nope must not exist")
	}
}

func TestDefaultBranchRefRemoteOnly(t *testing.T) {
	r, origin := initRepoWithOrigin(t)
	// The remote HEAD points at a branch that has no local copy.
	gitRun(t, r.Dir(), "checkout", "-q", "-b", "swarmr/other")
	os.WriteFile(filepath.Join(r.Dir(), "b.txt"), []byte("other\n"), 0o644)
	gitRun(t, r.Dir(), "add", ".")
	gitRun(t, r.Dir(), "commit", "-m", "other")
	gitRun(t, r.Dir(), "push", "-q", "origin", "swarmr/other")
	gitRun(t, r.Dir(), "remote", "set-head", "origin", "swarmr/other")
	gitRun(t, r.Dir(), "checkout", "-q", "main")
	gitRun(t, r.Dir(), "branch", "-D", "swarmr/other")
	gitRun(t, r.Dir(), "fetch", "-q", "origin")

	// The default branch name is swarmr/other, but no local branch
	// holds it, so the ref must point at the remote.
	ref, err := r.DefaultBranchRef()
	if err != nil {
		t.Fatal(err)
	}
	if !ref.IsRemote() || ref.Name != "swarmr/other" {
		t.Errorf("default branch ref = %+v, want the remote swarmr/other", ref)
	}
	_ = origin
}

func TestRemoteBranches(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)

	refs, err := r.RemoteBranches()
	if err != nil {
		t.Fatal(err)
	}
	got := labels(refs)
	want := []string{"origin/feature", "origin/main"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("RemoteBranches = %v, want %v", got, want)
	}
	// The symbolic ref origin/HEAD is not a branch.
	for _, l := range got {
		if l == "origin" || l == "origin/HEAD" {
			t.Errorf("the symbolic ref must not be listed: %v", got)
		}
	}
	if !refs[0].IsRemote() || refs[0].Remote != "origin" || refs[0].Name != "feature" {
		t.Errorf("branch fields wrong: %+v", refs[0])
	}
	if refs[0].Ref() != "refs/remotes/origin/feature" {
		t.Errorf("Ref = %q", refs[0].Ref())
	}
}

func TestRemoteBranchesSlashRemote(t *testing.T) {
	r, origin := initRepoWithOrigin(t)
	pushFeature(t, r)
	gitRun(t, r.Dir(), "remote", "add", "team/one", origin)
	gitRun(t, r.Dir(), "fetch", "-q", "team/one")

	refs, err := r.RemoteBranches()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ref := range refs {
		if ref.Label() == "team/one/feature" {
			found = true
			if ref.Remote != "team/one" || ref.Name != "feature" {
				t.Errorf("branch fields wrong: %+v", ref)
			}
		}
	}
	if !found {
		t.Errorf("the slash remote branch is missing: %v", labels(refs))
	}
}

func TestRemoteBranchesSameNameOnTwoRemotes(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)
	other := t.TempDir()
	gitRun(t, other, "init", "--bare", "-b", "main")
	pushFeatureTo(t, r, "other", other)
	gitRun(t, r.Dir(), "push", "-q", "other", "main")

	refs, err := r.RemoteBranches()
	if err != nil {
		t.Fatal(err)
	}
	got := labels(refs)
	want := []string{"origin/feature", "origin/main", "other/feature", "other/main"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("RemoteBranches = %v, want %v", got, want)
	}
}

func TestFetch(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)

	// The branch is deleted on the origin. A fetch with prune must
	// remove the remote-tracking ref.
	gitRun(t, r.Dir(), "push", "-q", "origin", "--delete", "feature")
	if err := r.Fetch(); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	refs, err := r.RemoteBranches()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range labels(refs) {
		if l == "origin/feature" {
			t.Errorf("the deleted branch must be pruned: %v", labels(refs))
		}
	}

	// A branch that is pushed after the fetch appears after the next
	// fetch.
	gitRun(t, r.Dir(), "push", "-q", "origin", "main:feature")
	if err := r.Fetch(); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	refs, err = r.RemoteBranches()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, l := range labels(refs) {
		if l == "origin/feature" {
			found = true
		}
	}
	if !found {
		t.Errorf("the new branch must be listed: %v", labels(refs))
	}
}

func TestFetchNoRemote(t *testing.T) {
	r := initRepo(t)
	if err := r.Fetch(); err != nil {
		t.Fatalf("a repository with no remote must fetch without an error: %v", err)
	}
}

func TestResolveBranch(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)
	gitRun(t, r.Dir(), "branch", "local-only", "main")

	// A local branch resolves to a local branch ref.
	ref, err := r.ResolveBranch("local-only")
	if err != nil {
		t.Fatal(err)
	}
	if ref.IsRemote() || ref.Name != "local-only" {
		t.Errorf("local branch = %+v", ref)
	}
	if ref.Label() != "local-only" {
		t.Errorf("Label = %q", ref.Label())
	}
	if ref.Ref() != "refs/heads/local-only" {
		t.Errorf("Ref = %q", ref.Ref())
	}

	// A remote label resolves to a remote branch ref.
	ref, err = r.ResolveBranch("origin/feature")
	if err != nil {
		t.Fatal(err)
	}
	if !ref.IsRemote() || ref.Remote != "origin" || ref.Name != "feature" {
		t.Errorf("remote branch = %+v", ref)
	}

	// A plain name on one remote resolves to that remote branch.
	ref, err = r.ResolveBranch("feature")
	if err != nil {
		t.Fatal(err)
	}
	if !ref.IsRemote() || ref.Remote != "origin" {
		t.Errorf("plain name = %+v", ref)
	}

	// A local branch wins over a remote branch with the same name.
	gitRun(t, r.Dir(), "branch", "feature", "main")
	ref, err = r.ResolveBranch("feature")
	if err != nil {
		t.Fatal(err)
	}
	if ref.IsRemote() {
		t.Errorf("the local branch must win: %+v", ref)
	}

	// An unknown name is an error.
	if _, err := r.ResolveBranch("nope"); err == nil {
		t.Error("an unknown branch must be an error")
	}
}

func TestResolveBranchAmbiguous(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)
	other := t.TempDir()
	gitRun(t, other, "init", "--bare", "-b", "main")
	pushFeatureTo(t, r, "other", other)

	// The name is on two remotes, so the choice would be a guess.
	_, err := r.ResolveBranch("feature")
	if err == nil {
		t.Fatal("an ambiguous branch name must be an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "origin/feature") || !strings.Contains(msg, "other/feature") {
		t.Errorf("the error must name both branches: %q", msg)
	}
	// The full label still resolves.
	ref, err := r.ResolveBranch("other/feature")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Remote != "other" {
		t.Errorf("branch = %+v", ref)
	}
}

func TestCreateTrackingBranch(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)

	if err := r.CreateTrackingBranch("feature", BranchRef{Name: "feature", Remote: "origin"}); err != nil {
		t.Fatalf("CreateTrackingBranch: %v", err)
	}
	upstream := strings.TrimSpace(gitRun(t, r.Dir(), "rev-parse", "--abbrev-ref", "--symbolic-full-name", "feature@{upstream}"))
	if upstream != "origin/feature" {
		t.Errorf("upstream = %q, want origin/feature", upstream)
	}
}

func TestRemoteRefExists(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)

	exists, err := r.RemoteRefExists(BranchRef{Name: "feature", Remote: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Error("origin/feature must exist")
	}
	exists, err = r.RemoteRefExists(BranchRef{Name: "nope", Remote: "origin"})
	if err != nil {
		t.Fatalf("a missing ref must not be an error: %v", err)
	}
	if exists {
		t.Error("origin/nope must not exist")
	}
}

func TestWorktreeAddNoTrack(t *testing.T) {
	r, _ := initRepoWithOrigin(t)
	pushFeature(t, r)

	wt := filepath.Join(r.Dir(), ".worktrees", "sess")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.WorktreeAdd(wt, "swarmr/sess", "refs/remotes/origin/feature"); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	// The new branch must not track the remote branch, so a push from
	// the worktree cannot reach it.
	cmd := exec.Command("git", "-C", wt, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Errorf("the session branch must have no upstream: %s", out)
	}
	branch := strings.TrimSpace(gitRun(t, wt, "rev-parse", "--abbrev-ref", "HEAD"))
	if branch != "swarmr/sess" {
		t.Errorf("branch = %q, want swarmr/sess", branch)
	}
}

func TestGitCommandsAreRecorded(t *testing.T) {
	rec := cmdlog.New(50)
	orig := cmdlog.Default()
	cmdlog.SetDefault(rec)
	t.Cleanup(func() { cmdlog.SetDefault(orig) })

	r := initRepo(t)
	if _, err := r.Branches(); err != nil {
		t.Fatalf("Branches: %v", err)
	}

	entries := rec.Entries()
	if len(entries) == 0 {
		t.Fatal("the git command must be recorded")
	}
	last := entries[len(entries)-1]
	if !strings.Contains(last.Command(), "for-each-ref") {
		t.Errorf("the recorded command = %q, want the for-each-ref call", last.Command())
	}
	if last.Dir != r.Dir() {
		t.Errorf("the recorded dir = %q, want %q", last.Dir, r.Dir())
	}
	if last.Running {
		t.Error("the recorded command must not run after it finished")
	}
	if last.ExitCode != 0 {
		t.Errorf("the recorded exit code = %d, want 0", last.ExitCode)
	}
}

func TestFailedGitCommandRecordsTheExitCode(t *testing.T) {
	rec := cmdlog.New(50)
	orig := cmdlog.Default()
	cmdlog.SetDefault(rec)
	t.Cleanup(func() { cmdlog.SetDefault(orig) })

	r := initRepo(t)
	if err := r.DeleteBranch("does-not-exist"); err == nil {
		t.Fatal("DeleteBranch must fail for a missing branch")
	}

	entries := rec.Entries()
	if len(entries) == 0 {
		t.Fatal("the failed git command must be recorded")
	}
	last := entries[len(entries)-1]
	if last.ExitCode == 0 {
		t.Errorf("the recorded exit code = %d, want a failure", last.ExitCode)
	}
	if last.Err == "" {
		t.Error("the recorded entry must carry the error message")
	}
}
