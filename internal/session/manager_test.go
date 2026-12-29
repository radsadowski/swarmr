package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/zellij"
)

// fakeDriver records driver calls and returns canned ids.
type fakeDriver struct {
	newTabCalls []zellij.NewTabOpts
	nextTabID   int
	closedPanes []string
	closedTabs  []int
}

func (f *fakeDriver) ListSessions() ([]zellij.Session, error)          { return nil, nil }
func (f *fakeDriver) ListPanes(string) ([]zellij.Pane, error)          { return nil, nil }
func (f *fakeDriver) ListTabs(string) ([]zellij.Tab, error)            { return nil, nil }
func (f *fakeDriver) NewFloatingPane(string, []string) (string, error) { return "", nil }
func (f *fakeDriver) WriteChars(string, string, string) error          { return nil }
func (f *fakeDriver) WriteCharsChecked(_, _, _ string, _ string) error { return nil }
func (f *fakeDriver) SendKeys(string, string, ...string) error         { return nil }
func (f *fakeDriver) GoToTab(string, int) error                        { return nil }
func (f *fakeDriver) ClosePane(_, paneID string) error {
	f.closedPanes = append(f.closedPanes, paneID)
	return nil
}
func (f *fakeDriver) CloseTabByID(_ string, tabID int) error {
	f.closedTabs = append(f.closedTabs, tabID)
	return nil
}
func (f *fakeDriver) DumpScreen(string, string, bool) (string, error) {
	return "", nil
}
func (f *fakeDriver) NewTab(o zellij.NewTabOpts) (int, error) {
	f.newTabCalls = append(f.newTabCalls, o)
	f.nextTabID++
	return f.nextTabID, nil
}

// initRepo creates a temp git repo with one commit on main.
func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		t.Helper()
		cmd := execGit(dir, args)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	gitRun("init", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644)
	gitRun("add", ".")
	gitRun("commit", "-m", "init")
	return dir
}

func newTestManager(t *testing.T) (*Manager, *manifest.Store, *fakeDriver) {
	t.Helper()
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	cfg := config.Default()
	mgr := New(store, drv, cfg)
	mgr.SetLookPath(func(string) (string, error) { return "/fake/kimchi", nil })
	mgr.SetExePath(func() (string, error) { return "/opt/swarmr", nil })
	return mgr, store, drv
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Fix Login!":     "fix-login",
		"  api 2 ":       "api-2",
		"":               "session",
		"UPPER--case--x": "upper-case-x",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	long := Slug(strings.Repeat("x", 100))
	if len(long) != 48 {
		t.Errorf("long slug not truncated: %d", len(long))
	}
}

func TestCreateSession(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, drv := newTestManager(t)

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "Fix Login!", AgentKind: "kimchi"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	wt := filepath.Join(root, ".worktrees", "fix-login")
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree missing: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(root, ".gitignore"))
	if !strings.Contains(string(data), ".worktrees/") {
		t.Errorf(".gitignore lacks .worktrees/: %q", data)
	}

	if mf.Worktree.Branch != "swarmr/fix-login" || mf.Worktree.Base != "main" {
		t.Errorf("worktree fields wrong: %+v", mf.Worktree)
	}
	if mf.Zellij.Session != "sess-main" || mf.Zellij.TabID != 1 {
		t.Errorf("zellij fields wrong: %+v", mf.Zellij)
	}
	if mf.Agent.Cmd != "kimchi" || mf.Status.State != manifest.StateIdle {
		t.Errorf("agent/status wrong: %+v %+v", mf.Agent, mf.Status)
	}
	if len(drv.newTabCalls) != 1 {
		t.Fatalf("expected 1 NewTab call, got %d", len(drv.newTabCalls))
	}
	call := drv.newTabCalls[0]
	if call.Name != "fix-login" || call.Cwd != wt {
		t.Errorf("NewTab opts wrong: %+v", call)
	}
	if len(call.Cmd) != 3 || call.Cmd[1] != "launch" || call.Cmd[2] != mf.SessionID {
		t.Errorf("NewTab cmd wrong: %v", call.Cmd)
	}
	// The tab command must use the absolute binary path so a fresh tab
	// never depends on swarmr being on PATH.
	if !strings.HasPrefix(call.Cmd[0], "/") {
		t.Errorf("tab cmd must be an absolute path, got %q", call.Cmd[0])
	}

	saved, err := store.Load(mf.ProjectKey(), mf.SessionID)
	if err != nil {
		t.Fatalf("manifest not saved: %v", err)
	}
	if saved.Slug != "fix-login" {
		t.Errorf("saved slug = %q", saved.Slug)
	}

	// Creating again while active must fail.
	if _, err := mgr.Create(CreateOpts{Root: root, Slug: "fix-login"}); err == nil {
		t.Error("duplicate create must fail")
	}
}

func TestCreateReusesDeadManifestForResume(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, drv := newTestManager(t)

	first, err := mgr.Create(CreateOpts{Root: root, Slug: "fix-login"})
	if err != nil {
		t.Fatal(err)
	}
	first.Agent.KimchiSessionID = "kimchi-uuid-1"
	first.MarkState(manifest.StateDead, "closed", time.Now())
	if err := store.Save(first); err != nil {
		t.Fatal(err)
	}
	drv.newTabCalls = nil

	second, err := mgr.Create(CreateOpts{Root: root, Slug: "fix-login"})
	if err != nil {
		t.Fatalf("re-create: %v", err)
	}
	if second.SessionID != first.SessionID {
		t.Errorf("re-create must reuse the manifest for resume: %s vs %s", second.SessionID, first.SessionID)
	}
	if second.Agent.Cmd != "kimchi -r kimchi-uuid-1" {
		t.Errorf("resume cmd = %q", second.Agent.Cmd)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "fix-login")); err != nil {
		t.Errorf("existing worktree must be reused: %v", err)
	}
}

func TestCloseCleanupAsk(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")

	// Remove worktree, keep branch.
	mgr, _, drv := newTestManager(t)
	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Zellij.PaneID = "terminal_4"
	if err := mgr.Close(mf, CleanupRemoveWorktree); err != nil {
		t.Fatalf("Close(remove): %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "s1")); !os.IsNotExist(err) {
		t.Errorf("worktree must be gone")
	}
	repo, _ := gitutil.Open(root)
	if exists, _ := repo.BranchExists("swarmr/s1"); !exists {
		t.Error("branch must survive CleanupRemoveWorktree")
	}
	if !contains(drv.closedPanes, "terminal_4") || !containsInt(drv.closedTabs, mf.Zellij.TabID) {
		t.Errorf("panes/tabs not closed: %+v", drv)
	}

	// Keep worktree: nothing removed.
	mgr2, store2, _ := newTestManager(t)
	mf2, err := mgr2.Create(CreateOpts{Root: root, Slug: "s2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr2.Close(mf2, CleanupKeepWorktree); err != nil {
		t.Fatalf("Close(keep): %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "s2")); err != nil {
		t.Errorf("worktree must survive CleanupKeepWorktree: %v", err)
	}
	saved2, _ := store2.Load(mf2.ProjectKey(), mf2.SessionID)
	if saved2.Status.State != manifest.StateDead {
		t.Errorf("closed manifest must be dead, got %s", saved2.Status.State)
	}

	// Keep worktree, delete branch.
	mgr3, _, _ := newTestManager(t)
	mf3, err := mgr3.Create(CreateOpts{Root: root, Slug: "s3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr3.Close(mf3, CleanupKeepDeleteBranch); err != nil {
		t.Fatalf("Close(keep+delete branch): %v", err)
	}
	repo3, _ := gitutil.Open(root)
	if exists, _ := repo3.BranchExists("swarmr/s3"); exists {
		t.Error("branch must be deleted by CleanupKeepDeleteBranch")
	}

	// Remove worktree, delete local + origin branch.
	mgr4, _, _ := newTestManager(t)
	mf4, err := mgr4.Create(CreateOpts{Root: root, Slug: "s4"})
	if err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		out, err := execGit(dir, args).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	origin := t.TempDir()
	runGit(origin, "init", "--bare", "-b", "main")
	runGit(root, "remote", "add", "origin", origin)
	runGit(root, "push", "-q", "origin", "refs/heads/swarmr/s4:refs/heads/swarmr/s4")
	if err := mgr4.Close(mf4, CleanupDeleteRemoteBranch); err != nil {
		t.Fatalf("Close(delete-remote): %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "s4")); !os.IsNotExist(err) {
		t.Error("worktree must be gone")
	}
	repo4, _ := gitutil.Open(root)
	if exists, _ := repo4.BranchExists("swarmr/s4"); exists {
		t.Error("local branch must be deleted by CleanupDeleteRemoteBranch")
	}
	if exists, _ := repo4.RemoteBranchExists("origin", "swarmr/s4"); exists {
		t.Error("origin branch must be deleted by CleanupDeleteRemoteBranch")
	}
}

func TestStopMarksDead(t *testing.T) {
	root := initRepo(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, store, drv := newTestManager(t)
	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Zellij.PaneID = "terminal_9"
	if err := mgr.Stop(mf); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !contains(drv.closedPanes, "terminal_9") {
		t.Errorf("pane not closed: %+v", drv)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "s1")); err != nil {
		t.Error("Stop must not remove the worktree")
	}
	saved, _ := store.Load(mf.ProjectKey(), mf.SessionID)
	if saved.Status.State != manifest.StateDead {
		t.Errorf("Stop must mark dead, got %s", saved.Status.State)
	}
}

func TestFindStale(t *testing.T) {
	mgr, store, _ := newTestManager(t)
	now := time.Now().UTC()

	fresh := &manifest.Manifest{SessionID: "fresh", Slug: "fresh", Project: manifest.Project{Root: "/r1"}}
	fresh.MarkState(manifest.StateRunning, "UserPromptSubmit", now)
	old := &manifest.Manifest{SessionID: "old", Slug: "old", Project: manifest.Project{Root: "/r2"}}
	old.MarkState(manifest.StateRunning, "UserPromptSubmit", now.Add(-2*time.Hour))
	dead := &manifest.Manifest{SessionID: "dead", Slug: "dead", Project: manifest.Project{Root: "/r3"}}
	dead.MarkState(manifest.StateDead, "closed", now)
	for _, m := range []*manifest.Manifest{fresh, old, dead} {
		if err := store.Save(m); err != nil {
			t.Fatal(err)
		}
	}

	items, err := mgr.FindStale(now)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, it := range items {
		ids[it.Manifest.SessionID] = true
	}
	if ids["fresh"] {
		t.Error("fresh session must not be stale")
	}
	if !ids["old"] || !ids["dead"] {
		t.Errorf("stale set wrong: %+v", items)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func containsInt(list []int, want int) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestCreateWithBaseAndDescription(t *testing.T) {
	root := initRepo(t)
	gitRun := func(args ...string) {
		t.Helper()
		cmd := execGit(root, args)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, _, _ := newTestManager(t)
	gitRun("branch", "feature", "main")

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1", Base: "feature", Description: "fix the login flow"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if mf.Worktree.Base != "feature" {
		t.Errorf("Base = %q, want feature", mf.Worktree.Base)
	}
	if mf.Description != "fix the login flow" {
		t.Errorf("Description = %q", mf.Description)
	}
	// The worktree HEAD must sit on the feature branch base.
	out, err := execGit(mf.Worktree.Path, []string{"rev-parse", "--abbrev-ref", "HEAD"}).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "swarmr/s1" {
		t.Errorf("worktree branch = %s", out)
	}

	// Unknown base must fail without creating anything.
	if _, err := mgr.Create(CreateOpts{Root: root, Slug: "s2", Base: "nope"}); err == nil {
		t.Error("unknown base must fail")
	}
}

func TestCreateAttachExistingBranch(t *testing.T) {
	root := initRepo(t)
	gitRun := func(args ...string) {
		t.Helper()
		cmd := execGit(root, args)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	mgr, _, _ := newTestManager(t)
	gitRun("branch", "feature", "main")

	mf, err := mgr.Create(CreateOpts{Root: root, Slug: "s1", ExistingBranch: "feature"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if mf.Worktree.Branch != "feature" {
		t.Errorf("Branch = %q, want feature", mf.Worktree.Branch)
	}
	if mf.Worktree.Base != "" {
		t.Errorf("Base = %q, want empty for an attached branch", mf.Worktree.Base)
	}
	// The worktree must check out the attached branch.
	out, err := execGit(mf.Worktree.Path, []string{"rev-parse", "--abbrev-ref", "HEAD"}).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "feature" {
		t.Errorf("worktree branch = %s, want feature", out)
	}

	// Unknown branch must fail.
	if _, err := mgr.Create(CreateOpts{Root: root, Slug: "s2", ExistingBranch: "nope"}); err == nil {
		t.Error("unknown branch must fail")
	}
	// The branch the main checkout uses must fail: git refuses to check
	// it out in a second work tree.
	if _, err := mgr.Create(CreateOpts{Root: root, Slug: "s3", ExistingBranch: "main"}); err == nil {
		t.Error("attach to the main checkout's branch must fail")
	}
}

func TestCloseReviewNeverCleansSharedGit(t *testing.T) {
	for _, action := range []CleanupAction{CleanupRemoveWorktree, CleanupKeepWorktree, CleanupKeepDeleteBranch, CleanupDeleteRemoteBranch} {
		t.Run(fmt.Sprintf("action-%d", action), func(t *testing.T) {
			mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
			mgr.SetReviewForker(&fakeReviewForker{})
			child, err := mgr.StartReview(context.Background(), source.SessionID)
			if err != nil {
				t.Fatal(err)
			}
			if err := mgr.Close(child, action); err != nil {
				t.Fatalf("Close(review): %v", err)
			}
			if _, err := os.Stat(source.Worktree.Path); err != nil {
				t.Errorf("shared worktree was removed: %v", err)
			}
			repo, err := gitutil.Open(source.Project.Root)
			if err != nil {
				t.Fatal(err)
			}
			if exists, err := repo.BranchExists(source.Worktree.Branch); err != nil || !exists {
				t.Errorf("shared branch check = %v, %v", exists, err)
			}
			if !containsInt(driver.closedTabs, child.Zellij.TabID) {
				t.Errorf("review tab was not closed: %+v", driver.closedTabs)
			}
			saved, err := store.Load(child.ProjectKey(), child.SessionID)
			if err != nil || saved.Status.State != manifest.StateDead {
				t.Errorf("closed review = %+v, %v", saved, err)
			}
		})
	}
}

func TestCloseReviewAfterLegacyLinkLossPreservesSharedGit(t *testing.T) {
	mgr, store, _, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	child.ReviewOfSessionID = ""
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(child, CleanupRemoveWorktree); err != nil {
		t.Fatalf("Close after legacy field loss: %v", err)
	}
	if _, err := os.Stat(source.Worktree.Path); err != nil {
		t.Errorf("shared worktree was removed after legacy field loss: %v", err)
	}
}

func TestCloseSourceRequiresReviewClosed(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	source.Zellij.PaneID = "terminal_7"
	if err := store.Save(source); err != nil {
		t.Fatal(err)
	}
	mgr.SetReviewForker(&fakeReviewForker{})
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	err = mgr.Close(source, CleanupRemoveWorktree)
	if err == nil || !strings.Contains(err.Error(), child.Slug) {
		t.Fatalf("protected source close error = %v", err)
	}
	if len(driver.closedPanes) != 0 || len(driver.closedTabs) != 0 {
		t.Errorf("protected close had pane effects: %+v %+v", driver.closedPanes, driver.closedTabs)
	}
	if _, statErr := os.Stat(source.Worktree.Path); statErr != nil {
		t.Errorf("worktree changed after refused close: %v", statErr)
	}
	if err := mgr.Close(child, CleanupDeleteRemoteBranch); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(source, CleanupKeepWorktree); err != nil {
		t.Fatalf("source close after review: %v", err)
	}
}
