// Package gc finds and removes stale manifests and orphaned worktrees.
// Both the TUI gc view and the CLI listing use it.
package gc

import (
	"fmt"
	"path/filepath"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

// Kind distinguishes what an Item points at.
type Kind int

const (
	ManifestKind Kind = iota
	WorktreeKind
)

// Item is one thing gc can remove.
type Item struct {
	Kind  Kind
	Label string
	// Root is the project root the item belongs to.
	Root string
	// Path is the worktree path for WorktreeKind items.
	Path string
	// ProjectKey and SessionID identify manifest items.
	ProjectKey string
	SessionID  string
}

// samePath reports whether two paths are the same directory after
// cleaning and symlink resolution (macOS /var vs /private/var).
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
}

// Collect lists stale and closed manifests plus worktrees that no
// manifest references. Roots come from recorded project roots, so a
// project whose last manifest is gone is still swept.
func Collect(store *manifest.Store, mgr *session.Manager, cfg config.Config) ([]Item, error) {
	var items []Item

	stale, err := mgr.FindStale(time.Now())
	if err != nil {
		return nil, err
	}
	for _, it := range stale {
		mf := it.Manifest
		items = append(items, Item{
			Kind:       ManifestKind,
			Label:      fmt.Sprintf("manifest %s · %s (%s)", mf.Slug, mf.Status.State, it.Reason),
			Root:       mf.Project.Root,
			ProjectKey: mf.ProjectKey(),
			SessionID:  mf.SessionID,
		})
	}

	roots := map[string]bool{}
	if recorded, err := store.ProjectRoots(); err == nil {
		for _, r := range recorded {
			roots[r] = true
		}
	}
	all, err := store.List()
	if err != nil {
		return nil, err
	}
	byRoot := map[string][]manifest.Manifest{}
	for _, mf := range all {
		roots[mf.Project.Root] = true
		byRoot[mf.Project.Root] = append(byRoot[mf.Project.Root], mf)
	}

	for root := range roots {
		referenced := map[string]bool{}
		for _, mf := range byRoot[root] {
			referenced[mf.Worktree.Path] = true
		}
		repo, err := gitutil.Open(root)
		if err != nil {
			continue
		}
		wts, err := repo.Worktrees()
		if err != nil {
			continue
		}
		for _, wt := range wts {
			if wt.Bare || samePath(wt.Path, root) || referenced[wt.Path] {
				continue
			}
			// Only manage worktrees inside the swarmr worktrees dir.
			if !samePath(filepath.Dir(wt.Path), filepath.Join(root, cfg.WorktreesDir)) {
				continue
			}
			items = append(items, Item{
				Kind:  WorktreeKind,
				Label: fmt.Sprintf("worktree %s (no manifest)", filepath.Base(wt.Path)),
				Root:  root,
				Path:  wt.Path,
			})
		}
	}
	return items, nil
}

// Remove deletes one item. The caller is responsible for any
// confirmation; this function removes exactly the given item.
func Remove(store *manifest.Store, it Item) error {
	switch it.Kind {
	case ManifestKind:
		return store.Delete(it.ProjectKey, it.SessionID)
	case WorktreeKind:
		repo, err := gitutil.Open(it.Root)
		if err != nil {
			return err
		}
		if err := repo.WorktreeRemove(it.Path); err != nil {
			// Dirty worktrees refuse; prune stale admin entries anyway.
			_ = repo.WorktreePrune()
			return fmt.Errorf("remove %s: %w (uncommitted changes?)", it.Path, err)
		}
		return nil
	}
	return fmt.Errorf("unknown gc item kind")
}
