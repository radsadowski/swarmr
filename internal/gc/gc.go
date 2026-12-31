// Package gc finds and removes stale manifests and orphaned worktrees.
// Both the TUI gc view and the CLI listing use it.
package gc

import (
	"fmt"
	"os"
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
	return resolvedPath(a) == resolvedPath(b)
}

func resolvedPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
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
			referenced[resolvedPath(mf.Worktree.Path)] = true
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
			if wt.Bare || samePath(wt.Path, root) || referenced[resolvedPath(wt.Path)] {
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
		all, err := store.List()
		if err != nil {
			return fmt.Errorf("check sessions before manifest removal: %w", err)
		}
		var target *manifest.Manifest
		for i := range all {
			if all[i].ProjectKey() == it.ProjectKey && all[i].SessionID == it.SessionID {
				target = &all[i]
				break
			}
		}
		var childReservation *manifest.ReviewReservation
		if target != nil {
			reservation, err := store.ReviewReservationByReviewID(target.SessionID)
			switch {
			case err == nil:
				childReservation = &reservation
			case !os.IsNotExist(err):
				return fmt.Errorf("check review reservation before removal: %w", err)
			}
			if (target.ReviewOfSessionID != "" || childReservation != nil) && target.Status.State != manifest.StateDead {
				return fmt.Errorf("review %q is still open", target.Slug)
			}
		}
		if target != nil && target.ReviewOfSessionID == "" && childReservation == nil {
			sourceReservation, err := store.ReviewReservation(target.ProjectKey(), target.SessionID)
			if err == nil {
				active, activeErr := store.ReviewReservationActive(sourceReservation, time.Now())
				if activeErr != nil {
					return activeErr
				}
				if active {
					return fmt.Errorf("close review %q before removing source session %q", sourceReservation.ReviewSlug, target.Slug)
				}
				if err := store.DeleteReviewReservation(sourceReservation); err != nil {
					return err
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			for i := range all {
				if all[i].ReviewOfSessionID == target.SessionID && all[i].Status.State != manifest.StateDead {
					return fmt.Errorf("close review %q before removing source session %q", all[i].Slug, target.Slug)
				}
			}
			// A legacy manifest writer may have removed the review link. Shared
			// live worktrees still cannot be owned by one manifest alone.
			for i := range all {
				if all[i].SessionID != target.SessionID && all[i].Status.State != manifest.StateDead && samePath(all[i].Worktree.Path, target.Worktree.Path) {
					return fmt.Errorf("close session %q before removing source session %q", all[i].Slug, target.Slug)
				}
			}
		}
		if err := store.Delete(it.ProjectKey, it.SessionID); err != nil {
			return err
		}
		if childReservation != nil {
			return store.DeleteReviewReservation(*childReservation)
		}
		return nil
	case WorktreeKind:
		repo, err := gitutil.Open(it.Root)
		if err != nil {
			return err
		}
		// The worktree has no manifest, so no session owns its
		// uncommitted changes. Remove it even when it is dirty.
		if err := repo.WorktreeRemoveForce(it.Path); err != nil {
			// A missing directory leaves only a stale admin entry.
			if _, statErr := os.Stat(it.Path); os.IsNotExist(statErr) {
				return repo.WorktreePrune()
			}
			return fmt.Errorf("remove %s: %w", it.Path, err)
		}
		return nil
	}
	return fmt.Errorf("unknown gc item kind")
}
