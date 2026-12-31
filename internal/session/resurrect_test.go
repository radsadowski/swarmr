package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
)

// kill makes a session dead the way a stop does.
func kill(t *testing.T, store *manifest.Store, mf *manifest.Manifest, reason string) {
	t.Helper()
	mf.MarkState(manifest.StateDead, reason, time.Now())
	if err := store.Save(mf); err != nil {
		t.Fatal(err)
	}
}

func runGitOK(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := execGit(dir, args).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestResurrectReusesWorktreeAndResumes(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, drv := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "fix-login", Description: "fix the login bug"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Agent.KimchiSessionID = "kimchi-uuid-1"
	mf.PullRequestURL = "https://example.com/pr/1"
	kill(t, store, mf, "stopped")
	drv.newTabCalls = nil

	got, err := mgr.Resurrect(mf)
	if err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	if got.SessionID != mf.SessionID {
		t.Errorf("manifest changed: %s vs %s", got.SessionID, mf.SessionID)
	}
	if got.Description != "fix the login bug" || got.PullRequestURL != "https://example.com/pr/1" {
		t.Errorf("session metadata lost: %+v", got)
	}
	if got.Status.State != manifest.StateIdle {
		t.Errorf("state = %s, want idle", got.Status.State)
	}
	if got.Agent.Cmd != "kimchi -r kimchi-uuid-1" {
		t.Errorf("resume cmd = %q", got.Agent.Cmd)
	}
	if got.Worktree.Path != mf.Worktree.Path || got.Worktree.Branch != "swarmr/fix-login" {
		t.Errorf("worktree fields changed: %+v", got.Worktree)
	}
	if _, err := os.Stat(got.Worktree.Path); err != nil {
		t.Errorf("worktree must survive: %v", err)
	}
	if len(drv.newTabCalls) != 1 {
		t.Fatalf("expected 1 NewTab call, got %d", len(drv.newTabCalls))
	}
	call := drv.newTabCalls[0]
	if call.Name != "fix-login" || call.Cwd != got.Worktree.Path {
		t.Errorf("NewTab opts wrong: %+v", call)
	}
	if len(call.Cmd) != 3 || call.Cmd[1] != "launch" || call.Cmd[2] != mf.SessionID {
		t.Errorf("NewTab cmd wrong: %v", call.Cmd)
	}
	if call.Session != "sess-main" {
		t.Errorf("NewTab session = %q", call.Session)
	}
	saved, err := store.Load(got.ProjectKey(), got.SessionID)
	if err != nil || saved.Status.State != manifest.StateIdle {
		t.Errorf("saved manifest = %+v, %v", saved, err)
	}
}

func TestResurrectRecreatesMissingWorktreeOnBranch(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, _ := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	kill(t, store, mf, "stopped")
	repo, err := gitutil.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Resurrect(mf)
	if err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	if _, err := os.Stat(got.Worktree.Path); err != nil {
		t.Errorf("worktree not recreated: %v", err)
	}
	wt, err := gitutil.Open(got.Worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := wt.CurrentBranch()
	if err != nil || cur != "swarmr/s1" {
		t.Errorf("recreated worktree branch = %q, %v", cur, err)
	}
	if got.Status.Reason != "resurrected" {
		t.Errorf("reason = %q", got.Status.Reason)
	}
}

func TestResurrectRecreatesMissingBranchFromBase(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, _ := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Agent.KimchiSessionID = "kimchi-uuid-2"
	kill(t, store, mf, "closed")
	repo, err := gitutil.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
		t.Fatal(err)
	}
	runGitOK(t, root, "branch", "-D", "swarmr/s1")

	got, err := mgr.Resurrect(mf)
	if err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	exists, err := repo.BranchExists("swarmr/s1")
	if err != nil || !exists {
		t.Errorf("branch not recreated: %v, %v", exists, err)
	}
	if got.Worktree.Base != "main" {
		t.Errorf("base = %q, want main", got.Worktree.Base)
	}
	if !strings.Contains(got.Status.Reason, "new branch from main") {
		t.Errorf("reason = %q", got.Status.Reason)
	}
	if got.Agent.Cmd != "kimchi -r kimchi-uuid-2" {
		t.Errorf("resume cmd = %q", got.Agent.Cmd)
	}
	if _, err := os.Stat(got.Worktree.Path); err != nil {
		t.Errorf("worktree not recreated: %v", err)
	}
}

func TestResurrectRestoresBranchFromRemote(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	remote := t.TempDir()
	runGitOK(t, remote, "init", "--bare", "-b", "main")
	runGitOK(t, root, "remote", "add", "origin", remote)

	mgr, store, _ := newTestManager(t)
	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	runGitOK(t, mf.Worktree.Path, "push", "origin", "swarmr/s1")
	kill(t, store, mf, "closed")
	repo, _ := gitutil.Open(root)
	if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
		t.Fatal(err)
	}
	runGitOK(t, root, "branch", "-D", "swarmr/s1")

	got, err := mgr.Resurrect(mf)
	if err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	exists, err := repo.BranchExists("swarmr/s1")
	if err != nil || !exists {
		t.Errorf("local branch not restored from origin: %v, %v", exists, err)
	}
	wt, err := gitutil.Open(got.Worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := wt.CurrentBranch()
	if err != nil || cur != "swarmr/s1" {
		t.Errorf("worktree branch = %q, %v", cur, err)
	}
	if got.Status.Reason != "resurrected" {
		t.Errorf("reason = %q", got.Status.Reason)
	}
}

func TestResurrectUsesStoredAttachBranch(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	runGitOK(t, root, "branch", "feature-x")

	mgr, store, _ := newTestManager(t)
	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1", ExistingBranch: gitutil.BranchRef{Name: "feature-x"}})
	if err != nil {
		t.Fatal(err)
	}
	if mf.Worktree.Branch != "feature-x" {
		t.Fatalf("attach branch = %q", mf.Worktree.Branch)
	}
	kill(t, store, mf, "stopped")
	repo, _ := gitutil.Open(root)
	if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Resurrect(mf)
	if err != nil {
		t.Fatalf("Resurrect: %v", err)
	}
	if got.Worktree.Branch != "feature-x" {
		t.Errorf("branch = %q, want the stored attach branch", got.Worktree.Branch)
	}
	wt, err := gitutil.Open(got.Worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := wt.CurrentBranch()
	if err != nil || cur != "feature-x" {
		t.Errorf("worktree branch = %q, %v", cur, err)
	}
}

func TestResurrectRejectsLiveSession(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, _, drv := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	drv.newTabCalls = nil
	if _, err := mgr.Resurrect(mf); err == nil || !strings.Contains(err.Error(), "not dead") {
		t.Fatalf("Resurrect on a live session = %v", err)
	}
	if len(drv.newTabCalls) != 0 {
		t.Errorf("live session must not open a tab: %+v", drv.newTabCalls)
	}
}

func TestResurrectRejectsNonWorktreePath(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, _ := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	kill(t, store, mf, "stopped")
	repo, _ := gitutil.Open(root)
	if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mf.Worktree.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Resurrect(mf); err == nil || !strings.Contains(err.Error(), "not a git worktree") {
		t.Fatalf("Resurrect on a plain directory = %v", err)
	}
}

func TestResurrectRejectsMissingProject(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, _ := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	kill(t, store, mf, "stopped")
	mf.Project.Root = filepath.Join(root, "gone")
	if _, err := mgr.Resurrect(mf); err == nil {
		t.Fatal("Resurrect on a missing project must fail")
	}
}
