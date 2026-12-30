package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swarmr/internal/manifest"
)

// setupBranchSource creates a manager and one source session with a
// stored conversation. The source worktree carries one extra commit so
// tests can verify that the child branch cuts from the source tip.
func setupBranchSource(t *testing.T, state manifest.State) (*Manager, *manifest.Store, *reviewDriver, *manifest.Manifest) {
	t.Helper()
	mgr, store, baseDriver := newTestManager(t)
	driver := &reviewDriver{fakeDriver: baseDriver}
	mgr.driver = driver
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	root := initRepo(t)
	source, err := mgr.Create(CreateOpts{Root: root, Slug: "fix-login"})
	if err != nil {
		t.Fatal(err)
	}
	// One commit on the source branch, after the base commit.
	sourceFile := filepath.Join(source.Worktree.Path, "source-work.txt")
	if err := os.WriteFile(sourceFile, []byte("from source\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := execGit(source.Worktree.Path, args).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("add", ".")
	run("commit", "-m", "source work")
	source.Agent.KimchiSessionID = "source-kimchi"
	source.MarkState(state, "test", time.Now())
	if err := store.Save(source); err != nil {
		t.Fatal(err)
	}
	baseDriver.newTabCalls = nil
	return mgr, store, driver, source
}

func TestBranchFrom(t *testing.T) {
	for _, state := range []manifest.State{manifest.StateIdle, manifest.StateWaiting, manifest.StateRunning, manifest.StateTesting, manifest.StateDead} {
		t.Run(string(state), func(t *testing.T) {
			mgr, store, driver, source := setupBranchSource(t, state)
			forker := &fakeReviewForker{childID: "branch-kimchi"}
			mgr.SetReviewForker(forker)

			child, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
			if err != nil {
				t.Fatalf("BranchFrom: %v", err)
			}
			if child.Slug != "fix-login-2" {
				t.Errorf("slug = %q", child.Slug)
			}
			if child.BranchedFromSessionID != source.SessionID {
				t.Errorf("branch link = %q", child.BranchedFromSessionID)
			}
			if child.Agent.KimchiSessionID != "branch-kimchi" || child.Agent.Cmd != "kimchi -r branch-kimchi" {
				t.Errorf("child agent = %+v", child.Agent)
			}
			wantWorktree := filepath.Join(source.Project.Root, ".worktrees", "fix-login-2")
			if child.Worktree.Path != wantWorktree || child.Worktree.Branch != "swarmr/fix-login-2" {
				t.Errorf("child worktree = %+v", child.Worktree)
			}
			if child.Worktree.Base != source.Worktree.Branch {
				t.Errorf("base = %q, want source branch %q", child.Worktree.Base, source.Worktree.Branch)
			}
			if child.Description != "Branch of fix-login" || child.Status.Reason != "branched" {
				t.Errorf("description/status = %q / %+v", child.Description, child.Status)
			}
			if child.Project != source.Project || child.SessionID == source.SessionID {
				t.Errorf("child identity = %+v", child)
			}
			// The child worktree is a real worktree on the new branch and
			// carries the committed source work.
			if out, err := execGit(child.Worktree.Path, []string{"rev-parse", "--abbrev-ref", "HEAD"}).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "swarmr/fix-login-2" {
				t.Errorf("child branch = %q, %v", out, err)
			}
			if _, err := os.Stat(filepath.Join(child.Worktree.Path, "source-work.txt")); err != nil {
				t.Errorf("source commit missing in child worktree: %v", err)
			}
			if len(forker.calls) != 1 || forker.calls[0] != "source-kimchi:"+source.Worktree.Path {
				t.Errorf("fork calls = %+v", forker.calls)
			}
			if len(driver.newTabCalls) != 1 {
				t.Fatalf("NewTab calls = %d", len(driver.newTabCalls))
			}
			tab := driver.newTabCalls[0]
			if tab.Cwd != wantWorktree || tab.Name != child.Slug {
				t.Errorf("tab = %+v", tab)
			}
			if len(tab.Cmd) != 3 || tab.Cmd[2] != child.SessionID {
				t.Errorf("tab cmd = %v", tab.Cmd)
			}
			saved, err := store.Load(child.ProjectKey(), child.SessionID)
			if err != nil {
				t.Fatalf("child manifest not saved: %v", err)
			}
			if saved.Agent.Cmd != "kimchi -r branch-kimchi" {
				t.Errorf("saved cmd = %q", saved.Agent.Cmd)
			}
		})
	}
}

func TestBranchFromRejectsInvalidSources(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*manifest.Manifest)
	}{
		{name: "review child", mutate: func(m *manifest.Manifest) { m.ReviewOfSessionID = "other" }},
		{name: "wrong agent", mutate: func(m *manifest.Manifest) { m.Agent.Kind = "other" }},
		{name: "no conversation", mutate: func(m *manifest.Manifest) { m.Agent.KimchiSessionID = "" }},
		{name: "no branch", mutate: func(m *manifest.Manifest) { m.Worktree.Branch = "" }},
		{name: "missing worktree", mutate: func(m *manifest.Manifest) { m.Worktree.Path = filepath.Join(m.Worktree.Path, "missing") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, store, driver, source := setupBranchSource(t, manifest.StateWaiting)
			tt.mutate(source)
			if err := store.Save(source); err != nil {
				t.Fatal(err)
			}
			forker := &fakeReviewForker{}
			mgr.SetReviewForker(forker)
			if _, err := mgr.BranchFrom(context.Background(), source.SessionID, ""); err == nil {
				t.Fatal("BranchFrom must fail")
			}
			if forker.callCount() != 0 || len(driver.newTabCalls) != 0 {
				t.Errorf("side effects: forks=%d tabs=%d", forker.callCount(), len(driver.newTabCalls))
			}
		})
	}

	mgr, _, driver, _ := setupBranchSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	if _, err := mgr.BranchFrom(context.Background(), "missing", ""); err == nil {
		t.Error("missing source must fail")
	}
	if len(driver.newTabCalls) != 0 {
		t.Error("missing source opened a tab")
	}
}

func TestBranchFromRejectsTakenSlug(t *testing.T) {
	root := ""
	t.Run("explicit source slug", func(t *testing.T) {
		mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
		mgr.SetReviewForker(&fakeReviewForker{})
		root = source.Project.Root
		if _, err := mgr.BranchFrom(context.Background(), source.SessionID, "fix-login"); err == nil || !strings.Contains(err.Error(), "already in use") {
			t.Fatalf("taken slug error = %v", err)
		}
	})
	t.Run("explicit orphan branch", func(t *testing.T) {
		mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
		mgr.SetReviewForker(&fakeReviewForker{})
		if out, err := execGit(source.Project.Root, []string{"branch", "swarmr/taken"}).CombinedOutput(); err != nil {
			t.Fatalf("git branch: %v: %s", err, out)
		}
		if _, err := mgr.BranchFrom(context.Background(), source.SessionID, "taken"); err == nil || !strings.Contains(err.Error(), "already in use") {
			t.Fatalf("orphan branch error = %v", err)
		}
	})
	t.Run("explicit free slug", func(t *testing.T) {
		mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
		mgr.SetReviewForker(&fakeReviewForker{})
		child, err := mgr.BranchFrom(context.Background(), source.SessionID, "My Branch!")
		if err != nil {
			t.Fatalf("free explicit slug: %v", err)
		}
		if child.Slug != "my-branch" {
			t.Errorf("explicit slug = %q", child.Slug)
		}
	})
	_ = root
}

func TestBranchFromSlugSuggestion(t *testing.T) {
	mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
	forker := &fakeReviewForker{}
	mgr.SetReviewForker(forker)

	first, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err != nil {
		t.Fatalf("first branch: %v", err)
	}
	if first.Slug != "fix-login-2" {
		t.Fatalf("first suggestion = %q", first.Slug)
	}
	second, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err != nil {
		t.Fatalf("second branch: %v", err)
	}
	if second.Slug != "fix-login-3" {
		t.Fatalf("second suggestion = %q", second.Slug)
	}
	// A stray worktree directory also takes its slug.
	stray := filepath.Join(source.Project.Root, ".worktrees", "fix-login-4")
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	third, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err != nil {
		t.Fatalf("third branch: %v", err)
	}
	if third.Slug != "fix-login-5" {
		t.Fatalf("third suggestion = %q", third.Slug)
	}
}

func TestBranchFromSlugFallbackForLongSource(t *testing.T) {
	mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
	long := strings.Repeat("x", 47)
	source.Slug = long
	if err := mgr.store.Save(source); err != nil {
		t.Fatal(err)
	}
	mgr.SetReviewForker(&fakeReviewForker{})
	child, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err != nil {
		t.Fatalf("long source branch: %v", err)
	}
	if len(child.Slug) != 48 {
		t.Fatalf("fallback slug length = %d", len(child.Slug))
	}
	wantSuffix := "-b-" + source.SessionID[:6]
	if !strings.HasSuffix(child.Slug, wantSuffix) {
		t.Errorf("fallback slug = %q, want suffix %q", child.Slug, wantSuffix)
	}
}

func TestBranchFromRollbackAfterForkFailure(t *testing.T) {
	mgr, store, driver, source := setupBranchSource(t, manifest.StateWaiting)
	forker := &fakeReviewForker{err: errors.New("acp down")}
	mgr.SetReviewForker(forker)
	_, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err == nil || !strings.Contains(err.Error(), "acp down") {
		t.Fatalf("fork error = %v", err)
	}
	all, listErr := store.List()
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(all) != 1 || all[0].SessionID != source.SessionID {
		t.Errorf("manifests after rollback = %+v", all)
	}
	if out, err := execGit(source.Project.Root, []string{"branch", "--list", "swarmr/fix-login-2"}).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("branch survived the rollback: %q, %v", out, err)
	}
	if _, statErr := os.Stat(filepath.Join(source.Project.Root, ".worktrees", "fix-login-2")); !os.IsNotExist(statErr) {
		t.Errorf("worktree survived the rollback: %v", statErr)
	}
	if len(driver.newTabCalls) != 0 {
		t.Error("fork failure opened a tab")
	}
}

func TestBranchFromRollbackAfterTabFailure(t *testing.T) {
	mgr, store, driver, source := setupBranchSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{childID: "branch-kimchi"})
	driver.newTabErr = errors.New("zellij unavailable")
	_, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err == nil || !strings.Contains(err.Error(), "kimchi -r branch-kimchi") {
		t.Fatalf("tab error = %v", err)
	}
	all, listErr := store.List()
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(all) != 1 || all[0].SessionID != source.SessionID {
		t.Errorf("manifests after rollback = %+v", all)
	}
	if out, err := execGit(source.Project.Root, []string{"branch", "--list", "swarmr/fix-login-2"}).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("branch survived the rollback: %q, %v", out, err)
	}
	if _, statErr := os.Stat(filepath.Join(source.Project.Root, ".worktrees", "fix-login-2")); !os.IsNotExist(statErr) {
		t.Errorf("worktree survived the rollback: %v", statErr)
	}
}

func TestSuggestBranchSlug(t *testing.T) {
	mgr, _, _, source := setupBranchSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{childID: "branch-kimchi"})
	got, err := mgr.SuggestBranchSlug(source.SessionID)
	if err != nil {
		t.Fatalf("SuggestBranchSlug: %v", err)
	}
	if got != "fix-login-2" {
		t.Fatalf("suggestion = %q", got)
	}
	if _, err := mgr.BranchFrom(context.Background(), source.SessionID, got); err != nil {
		t.Fatal(err)
	}
	got, err = mgr.SuggestBranchSlug(source.SessionID)
	if err != nil {
		t.Fatalf("second SuggestBranchSlug: %v", err)
	}
	if got != "fix-login-3" {
		t.Fatalf("second suggestion = %q", got)
	}
}

func TestBranchFromPreservesLauncherStamp(t *testing.T) {
	mgr, store, driver, source := setupBranchSource(t, manifest.StateWaiting)
	forker := &fakeReviewForker{childID: "branch-kimchi"}
	mgr.SetReviewForker(forker)
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.BranchFrom(context.Background(), source.SessionID, "")
	if err != nil {
		t.Fatalf("BranchFrom: %v", err)
	}
	if child.Zellij.PaneID != "terminal_42" {
		t.Errorf("launcher stamp lost: %+v", child.Zellij)
	}
	saved, err := store.Load(child.ProjectKey(), child.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Zellij.PaneID != "terminal_42" || saved.Zellij.TabID == 0 {
		t.Errorf("stamped manifest = %+v", saved.Zellij)
	}
}
