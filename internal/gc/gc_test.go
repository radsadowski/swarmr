package gc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

func TestRemoveReviewManifestKeepsSharedGit(t *testing.T) {
	store, source, child := linkedManifests(t)
	child.MarkState(manifest.StateDead, "closed", time.Now())
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	if err := Remove(store, manifestGCItem(child)); err != nil {
		t.Fatalf("Remove(review): %v", err)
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
	if _, err := store.Load(source.ProjectKey(), source.SessionID); err != nil {
		t.Errorf("source manifest was removed: %v", err)
	}
	if _, err := store.Load(child.ProjectKey(), child.SessionID); !os.IsNotExist(err) {
		t.Errorf("review manifest still exists: %v", err)
	}
}

func TestRemoveLiveReviewRefused(t *testing.T) {
	store, _, child := linkedManifests(t)
	if child.Status.State == manifest.StateDead {
		t.Fatal("fixture must have a live review")
	}
	err := Remove(store, manifestGCItem(child))
	if err == nil || !strings.Contains(err.Error(), "still open") {
		t.Fatalf("live review removal error = %v", err)
	}
	if _, loadErr := store.Load(child.ProjectKey(), child.SessionID); loadErr != nil {
		t.Errorf("live review manifest was deleted: %v", loadErr)
	}
}

func TestRemoveSourceAfterLegacyLinkLossBlocked(t *testing.T) {
	store, source, child := linkedManifests(t)
	child.ReviewOfSessionID = ""
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	err := Remove(store, manifestGCItem(source))
	if err == nil || !strings.Contains(err.Error(), child.Slug) {
		t.Fatalf("source removal error after legacy field loss = %v", err)
	}
	if _, loadErr := store.Load(source.ProjectKey(), source.SessionID); loadErr != nil {
		t.Errorf("source manifest was removed: %v", loadErr)
	}
}

func TestRemoveSourceRequiresDeadReview(t *testing.T) {
	store, source, child := linkedManifests(t)
	if err := Remove(store, manifestGCItem(source)); err == nil || !strings.Contains(err.Error(), child.Slug) {
		t.Fatalf("protected source error = %v", err)
	}
	if _, err := store.Load(source.ProjectKey(), source.SessionID); err != nil {
		t.Errorf("source manifest was removed after refusal: %v", err)
	}
	if _, err := os.Stat(source.Worktree.Path); err != nil {
		t.Errorf("shared worktree changed after refusal: %v", err)
	}

	child.MarkState(manifest.StateDead, "closed", time.Now())
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	if err := Remove(store, manifestGCItem(source)); err != nil {
		t.Fatalf("Remove after review closed: %v", err)
	}
	if _, err := os.Stat(source.Worktree.Path); err != nil {
		t.Errorf("manifest GC must not remove a worktree: %v", err)
	}
}

func TestCollectAndRemoveOrdinaryOrphan(t *testing.T) {
	store, source, _ := linkedManifests(t)
	orphan := filepath.Join(source.Project.Root, ".worktrees", "orphan")
	runGit(t, source.Project.Root, "worktree", "add", "-b", "swarmr/orphan", orphan, "main")
	mgr := session.New(store, nil, config.Default())
	items, err := Collect(store, mgr, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	var orphanItems []Item
	for _, item := range items {
		if item.Kind == WorktreeKind {
			orphanItems = append(orphanItems, item)
		}
	}
	if len(orphanItems) != 1 || !samePath(orphanItems[0].Path, orphan) {
		t.Fatalf("orphan worktrees = %+v", orphanItems)
	}
	if err := Remove(store, orphanItems[0]); err != nil {
		t.Fatalf("Remove(orphan): %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("orphan still exists: %v", err)
	}
	if _, err := os.Stat(source.Worktree.Path); err != nil {
		t.Errorf("linked worktree was removed as an orphan: %v", err)
	}
}

func TestRemoveOrphanWorktreeWithLocalChanges(t *testing.T) {
	store, source, _ := linkedManifests(t)
	orphan := filepath.Join(source.Project.Root, ".worktrees", "orphan")
	runGit(t, source.Project.Root, "worktree", "add", "-b", "swarmr/orphan", orphan, "main")
	if err := os.WriteFile(filepath.Join(orphan, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := Item{Kind: WorktreeKind, Label: "worktree orphan (no manifest)", Root: source.Project.Root, Path: orphan}
	if err := Remove(store, item); err != nil {
		t.Fatalf("Remove(dirty orphan): %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("orphan still exists: %v", err)
	}
}

func TestRemoveOrphanWorktreeMissingDir(t *testing.T) {
	store, source, _ := linkedManifests(t)
	orphan := filepath.Join(source.Project.Root, ".worktrees", "orphan")
	runGit(t, source.Project.Root, "worktree", "add", "-b", "swarmr/orphan", orphan, "main")
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}
	item := Item{Kind: WorktreeKind, Label: "worktree orphan (no manifest)", Root: source.Project.Root, Path: orphan}
	if err := Remove(store, item); err != nil {
		t.Fatalf("Remove(missing orphan): %v", err)
	}
	repo, err := gitutil.Open(source.Project.Root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("orphan directory must be gone: %v", err)
	}
	wts, err := repo.Worktrees()
	if err != nil {
		t.Fatal(err)
	}
	for _, wt := range wts {
		if samePath(wt.Path, orphan) {
			t.Errorf("stale admin entry still listed: %+v", wt)
		}
	}
}

func linkedManifests(t *testing.T) (*manifest.Store, *manifest.Manifest, *manifest.Manifest) {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "a.txt")
	runGit(t, root, "commit", "-m", "init")
	worktree := filepath.Join(root, ".worktrees", "source")
	runGit(t, root, "worktree", "add", "-b", "swarmr/source", worktree, "main")

	store := manifest.NewStoreAt(t.TempDir())
	now := time.Now().UTC()
	source := &manifest.Manifest{
		SessionID: "source",
		Slug:      "source",
		Project:   manifest.Project{Name: "project", Root: root},
		Worktree:  manifest.Worktree{Path: worktree, Branch: "swarmr/source", Base: "main"},
		Status:    manifest.Status{State: manifest.StateWaiting, Since: now, LastEventAt: now},
		CreatedAt: now,
	}
	child := &manifest.Manifest{
		SessionID:         "review",
		Slug:              "source-review",
		ReviewOfSessionID: source.SessionID,
		Project:           source.Project,
		Worktree:          source.Worktree,
		Status:            source.Status,
		CreatedAt:         now,
	}
	if err := store.Save(source); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	return store, source, child
}

func manifestGCItem(mf *manifest.Manifest) Item {
	return Item{
		Kind:       ManifestKind,
		Label:      "manifest " + mf.Slug,
		Root:       mf.Project.Root,
		ProjectKey: mf.ProjectKey(),
		SessionID:  mf.SessionID,
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}
