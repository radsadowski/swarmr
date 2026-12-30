package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/zellij"
)

const (
	// branchSlugMax matches the slug cap that Slug enforces.
	branchSlugMax = 48
	// branchSlugIDLen is the id suffix length, as in reviewSlug.
	branchSlugIDLen = 6
)

// BranchFrom creates a new session from an existing one. It forks the
// source conversation, cuts a new worktree and branch from the tip of
// the source branch, and opens a tab that resumes the forked
// conversation inside the new worktree.
//
// The child is a normal session. It owns its worktree and branch. The
// manifest records the source session id for lineage display only.
// A failed fork or tab open removes the new worktree and manifest.
func (m *Manager) BranchFrom(ctx context.Context, sourceSessionID, slug string) (*manifest.Manifest, error) {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()

	source, err := m.loadBySessionID(sourceSessionID)
	if err != nil {
		return nil, fmt.Errorf("load source session for branch: %w", err)
	}
	if err := validateBranchSource(*source); err != nil {
		return nil, err
	}
	root := source.Project.Root
	all, err := m.store.List()
	if err != nil {
		return nil, fmt.Errorf("list sessions for branch: %w", err)
	}
	repo, err := gitutil.Open(root)
	if err != nil {
		return nil, fmt.Errorf("open source project for branch: %w", err)
	}
	newSlug, err := m.resolveBranchSlug(source, slug, root, all, repo)
	if err != nil {
		return nil, err
	}
	branch := m.branchName(newSlug)
	exists, err := repo.BranchExists(branch)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("branch %s already exists", branch)
	}
	wtPath := m.worktreePath(root, newSlug)
	if _, err := os.Stat(wtPath); err == nil {
		return nil, fmt.Errorf("worktree %s already exists", wtPath)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// prepare creates the worktree and stages a fresh manifest. From
	// here on, every failure removes the worktree and the freshly cut
	// branch again, so the next attempt can reuse the slug. The branch
	// holds nothing of its own, so the force delete cannot lose work.
	rollback := func() {
		if rerr := repo.WorktreeRemove(wtPath); rerr == nil {
			_ = repo.DeleteBranchForce(branch)
			_ = repo.WorktreePrune()
		}
	}
	child, err := m.prepare(CreateOpts{
		Root:        root,
		Slug:        newSlug,
		AgentKind:   "kimchi",
		Base:        gitutil.BranchRef{Name: source.Worktree.Branch},
		Description: "Branch of " + source.Slug,
	})
	if err != nil {
		rollback()
		return nil, fmt.Errorf("prepare branch worktree: %w", err)
	}
	wtPath = child.Worktree.Path

	if m.reviewForker == nil {
		rollback()
		return nil, errors.New("Kimchi conversation forker is not configured")
	}
	// The ACP fork resolves the persisted source session in the session
	// folder of the cwd it is given. The new worktree has no session
	// folder yet, so the fork must use the source worktree, like the
	// review flow does. The launcher re-roots the child in the new
	// worktree when it resumes the forked conversation.
	childID, err := m.reviewForker.Fork(ctx, source.Agent.KimchiSessionID, source.Worktree.Path)
	if err != nil {
		rollback()
		return nil, fmt.Errorf("fork source conversation for branch: %w", err)
	}

	now := time.Now().UTC()
	child.Agent.KimchiSessionID = childID
	child.BranchedFromSessionID = source.SessionID
	child.Status = manifest.Status{State: manifest.StateIdle, Reason: "branched", Since: now}
	child.Agent.Cmd = m.agentCmd(child)

	// Save before the tab opens. The launcher reads the manifest as
	// soon as zellij starts the pane command.
	child.Zellij.Session = os.Getenv("ZELLIJ_SESSION_NAME")
	tabCmd, err := m.tabCmd(child.SessionID)
	if err != nil {
		_ = m.store.Delete(child.ProjectKey(), child.SessionID)
		rollback()
		return nil, forkPreservedError("build branch tab command", err, childID)
	}
	if err := m.store.Save(child); err != nil {
		rollback()
		return nil, forkPreservedError("save branch manifest", err, childID)
	}
	tabID, err := m.driver.NewTab(zellij.NewTabOpts{
		Session: child.Zellij.Session,
		Name:    child.Slug,
		Cwd:     child.Worktree.Path,
		Cmd:     tabCmd,
	})
	if err != nil {
		cleanupErr := m.store.Delete(child.ProjectKey(), child.SessionID)
		rollback()
		if cleanupErr != nil {
			return nil, forkPreservedError("open branch tab and remove provisional manifest", errors.Join(err, cleanupErr), childID)
		}
		return nil, forkPreservedError("open branch tab", err, childID)
	}
	// The launcher may stamp the pane before NewTab returns. Reload before
	// saving the tab ID so an early launcher save is not overwritten.
	if latest, loadErr := m.loadBySessionID(child.SessionID); loadErr == nil {
		child = latest
	}
	child.Zellij.TabID = tabID
	if child.Zellij.PaneID == "" {
		if err := m.store.Save(child); err != nil {
			return child, fmt.Errorf("save branch tab identity: %w (branch tab remains open)", err)
		}
	}
	return child, nil
}

// SuggestBranchSlug returns the next free slug for a branch child of
// the source session. The dashboard offers it as the pre-filled name;
// BranchFrom uses the same resolution when no slug is given.
func (m *Manager) SuggestBranchSlug(sourceSessionID string) (string, error) {
	source, err := m.loadBySessionID(sourceSessionID)
	if err != nil {
		return "", fmt.Errorf("load source session for branch: %w", err)
	}
	all, err := m.store.List()
	if err != nil {
		return "", fmt.Errorf("list sessions for branch: %w", err)
	}
	repo, err := gitutil.Open(source.Project.Root)
	if err != nil {
		return "", fmt.Errorf("open source project for branch: %w", err)
	}
	return m.resolveBranchSlug(source, "", source.Project.Root, all, repo)
}

// validateBranchSource checks that a session can seed a branch child.
// There is no state restriction: a live source forks fine when the ACP
// cwd points at its own session folder, and each session owns its
// worktree, so a running source causes no conflict.
func validateBranchSource(source manifest.Manifest) error {
	if source.ReviewOfSessionID != "" {
		return fmt.Errorf("session %q is a review child; branch its source instead", source.Slug)
	}
	if source.Agent.Kind != "kimchi" {
		return fmt.Errorf("source session %q uses unsupported agent %q", source.Slug, source.Agent.Kind)
	}
	if strings.TrimSpace(source.Agent.KimchiSessionID) == "" {
		return fmt.Errorf("source session %q has no stored Kimchi conversation", source.Slug)
	}
	if strings.TrimSpace(source.Worktree.Branch) == "" {
		return fmt.Errorf("source session %q has no branch", source.Slug)
	}
	info, err := os.Stat(source.Worktree.Path)
	if err != nil {
		return fmt.Errorf("source session %q worktree is unavailable: %w", source.Slug, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source session %q worktree is not a directory", source.Slug)
	}
	return nil
}

// resolveBranchSlug picks the slug for the new branch session. An
// explicit slug must be free. Otherwise the first free candidate of
// <source-slug>-2, <source-slug>-3, ... wins. A slug is taken when a
// manifest in the project uses it, a worktree directory occupies it, or
// its branch exists. Long source slugs fall back to the id suffix
// pattern from reviewSlug.
func (m *Manager) resolveBranchSlug(source *manifest.Manifest, explicit, root string, all []manifest.Manifest, repo *gitutil.Repo) (string, error) {
	taken := func(s string) (bool, error) {
		key := filepath.Clean(root)
		for i := range all {
			if filepath.Clean(all[i].Project.Root) == key && all[i].Slug == s {
				return true, nil
			}
		}
		if _, err := os.Stat(m.worktreePath(root, s)); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		return repo.BranchExists(m.branchName(s))
	}
	if explicit != "" {
		s := Slug(explicit)
		busy, err := taken(s)
		if err != nil {
			return "", err
		}
		if busy {
			return "", fmt.Errorf("slug %q is already in use in %s", s, root)
		}
		return s, nil
	}
	base := Slug(source.Slug)
	for n := 2; n <= 99; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if len(candidate) > branchSlugMax {
			break
		}
		busy, err := taken(candidate)
		if err != nil {
			return "", err
		}
		if !busy {
			return candidate, nil
		}
	}
	// The numbered candidates no longer fit the slug cap. Fall back to
	// the review-style id suffix. The suffix uses the source id, so two
	// branch attempts of one long source slug resolve to the same
	// candidate and the second one fails with a clear error.
	suffix := "-b-" + source.SessionID[:branchSlugIDLen]
	prefix := base
	if len(prefix) > branchSlugMax-len(suffix) {
		prefix = strings.TrimRight(prefix[:branchSlugMax-len(suffix)], "-")
	}
	candidate := prefix + suffix
	busy, err := taken(candidate)
	if err != nil {
		return "", err
	}
	if busy {
		return "", fmt.Errorf("no free branch slug for %q in %s", base, root)
	}
	return candidate, nil
}
