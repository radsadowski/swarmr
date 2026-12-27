package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
)

type gcKind int

const (
	gcManifestKind gcKind = iota
	gcWorktreeKind
)

type gcItem struct {
	kind    gcKind
	label   string
	root    string
	path    string
	session struct {
		key string
		id  string
	}
}

// startGC collects stale manifests and orphaned worktrees.
func (m Model) startGC() (tea.Model, tea.Cmd) {
	d := m.deps
	m.mode = modeGC
	m.gcIndex = 0
	items, err := collectGC(d)
	if err != nil {
		return m, reportErr(err)
	}
	m.gcItems = items
	if len(items) == 0 {
		m.mode = modeList
		return m, reportNote("nothing to clean")
	}
	return m, nil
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

func collectGC(d deps) ([]gcItem, error) {
	var items []gcItem

	// Stale and closed manifests.
	stale, err := d.mgr.FindStale(time.Now())
	if err != nil {
		return nil, err
	}
	for _, it := range stale {
		mf := it.Manifest
		items = append(items, gcItem{
			kind:  gcManifestKind,
			label: fmt.Sprintf("manifest %s · %s (%s)", mf.Slug, mf.Status.State, it.Reason),
			root:  mf.Project.Root,
			session: struct {
				key string
				id  string
			}{mf.ProjectKey(), mf.SessionID},
		})
	}

	// Orphaned worktrees: worktrees under <root>/.worktrees that no
	// manifest references. Roots come from the recorded project roots, so
	// a project whose last manifest is gone is still swept.
	roots := map[string]bool{}
	if recorded, err := d.store.ProjectRoots(); err == nil {
		for _, r := range recorded {
			roots[r] = true
		}
	}
	all, err := d.store.List()
	if err != nil {
		return nil, err
	}
	byRoot := map[string][]manifest.Manifest{}
	for _, mf := range all {
		roots[mf.Project.Root] = true
		byRoot[mf.Project.Root] = append(byRoot[mf.Project.Root], mf)
	}
	for root := range roots {
		mfs := byRoot[root]
		referenced := map[string]bool{}
		for _, mf := range mfs {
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
			if !samePath(filepath.Dir(wt.Path), filepath.Join(root, d.cfg.WorktreesDir)) {
				continue
			}
			items = append(items, gcItem{
				kind:  gcWorktreeKind,
				label: fmt.Sprintf("worktree %s (no manifest)", filepath.Base(wt.Path)),
				root:  root,
				path:  wt.Path,
			})
		}
	}
	return items, nil
}

// gcMove moves the gc cursor.
func (m Model) gcMove(delta int) (tea.Model, tea.Cmd) {
	m.gcIndex += delta
	if m.gcIndex < 0 {
		m.gcIndex = 0
	}
	if m.gcIndex >= len(m.gcItems) {
		m.gcIndex = len(m.gcItems) - 1
	}
	return m, nil
}

// confirmGC removes the selected item. This enter press is the
// confirmation; nothing else is removed.
func (m Model) confirmGC() (tea.Model, tea.Cmd) {
	if m.gcIndex >= len(m.gcItems) {
		return m.cancelToModeList()
	}
	item := m.gcItems[m.gcIndex]
	d := m.deps
	m.mode = modeList
	return m, tea.Cmd(func() tea.Msg {
		if err := removeGCItem(d, item); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{note: "removed " + item.label}
	})
}

func removeGCItem(d deps, item gcItem) error {
	switch item.kind {
	case gcManifestKind:
		return d.store.Delete(item.session.key, item.session.id)
	case gcWorktreeKind:
		repo, err := gitutil.Open(item.root)
		if err != nil {
			return err
		}
		if err := repo.WorktreeRemove(item.path); err != nil {
			// Dirty worktrees refuse; prune stale admin entries anyway.
			_ = repo.WorktreePrune()
			return fmt.Errorf("remove %s: %w (uncommitted changes?)", item.path, err)
		}
		return nil
	}
	return fmt.Errorf("unknown gc item kind")
}

var _ = os.Getenv
