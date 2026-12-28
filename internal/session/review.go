package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/zellij"
)

const (
	reviewPromptTimeout = 10 * time.Second
	reviewPollInterval  = 50 * time.Millisecond
)

// ReviewForker forks a stored Kimchi conversation.
type ReviewForker interface {
	Fork(ctx context.Context, sourceKimchiID, worktree string) (string, error)
}

// ReviewForkFunc adapts a function to ReviewForker.
type ReviewForkFunc func(context.Context, string, string) (string, error)

// Fork calls f(ctx, sourceKimchiID, worktree).
func (f ReviewForkFunc) Fork(ctx context.Context, sourceKimchiID, worktree string) (string, error) {
	return f(ctx, sourceKimchiID, worktree)
}

// StartReview forks a source Kimchi conversation and opens a linked review tab.
// The source worktree and Git branch are shared, never created or replaced.
func (m *Manager) StartReview(ctx context.Context, sourceSessionID string) (*manifest.Manifest, error) {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()

	all, err := m.store.List()
	if err != nil {
		return nil, fmt.Errorf("list sessions for review: %w", err)
	}
	var source *manifest.Manifest
	for i := range all {
		if all[i].SessionID == sourceSessionID {
			source = &all[i]
			break
		}
	}
	if source == nil {
		return nil, fmt.Errorf("source session %q not found", sourceSessionID)
	}
	if err := validateReviewSource(*source); err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ReviewOfSessionID == sourceSessionID && all[i].Status.State != manifest.StateDead {
			return nil, fmt.Errorf("review %q is already open for source session %q", all[i].Slug, source.Slug)
		}
	}
	reservations, err := m.store.ListReviewReservations()
	if err != nil {
		return nil, fmt.Errorf("check existing reviews: %w", err)
	}
	for _, reservation := range reservations {
		if reservation.ReviewSessionID == sourceSessionID {
			return nil, fmt.Errorf("session %q is already a review child", source.Slug)
		}
	}

	base := source.Worktree.Base
	if base == "" {
		repo, err := gitutil.Open(source.Worktree.Path)
		if err != nil {
			return nil, fmt.Errorf("open source worktree to resolve its base: %w", err)
		}
		base, err = repo.DefaultBranch()
		if err != nil {
			return nil, fmt.Errorf("resolve source base branch: %w", err)
		}
	}
	if m.reviewForker == nil {
		return nil, errors.New("Kimchi review forker is not configured")
	}
	id, err := manifest.NewID()
	if err != nil {
		return nil, fmt.Errorf("create review manifest ID: %w", err)
	}
	reservation := manifest.ReviewReservation{
		ProjectKey:      source.ProjectKey(),
		SourceSessionID: source.SessionID,
		ReviewSessionID: id,
		ReviewSlug:      reviewSlug(source.Slug, id),
		Worktree:        source.Worktree.Path,
		CreatedAt:       time.Now().UTC(),
	}
	if err := m.reserveReview(reservation); err != nil {
		return nil, err
	}
	keepReservation := false
	defer func() {
		if !keepReservation {
			_ = m.store.DeleteReviewReservation(reservation)
		}
	}()

	childKimchiID, err := m.reviewForker.Fork(ctx, source.Agent.KimchiSessionID, source.Worktree.Path)
	if err != nil {
		return nil, fmt.Errorf("fork source conversation for review: %w", err)
	}
	now := time.Now().UTC()
	child := &manifest.Manifest{
		SessionID:         id,
		Slug:              reservation.ReviewSlug,
		Description:       "Review of " + source.Slug,
		ReviewOfSessionID: source.SessionID,
		Project:           source.Project,
		Worktree:          source.Worktree,
		Agent:             source.Agent,
		Status: manifest.Status{
			State:  manifest.StateIdle,
			Reason: "review created",
			Since:  now,
		},
		CreatedAt: now,
	}
	child.Worktree.Base = base
	child.Agent.KimchiSessionID = childKimchiID
	child.Agent.Cmd = m.agentCmd(child)
	child.Zellij.Session = os.Getenv("ZELLIJ_SESSION_NAME")
	tabCmd, err := m.tabCmd(child.SessionID)
	if err != nil {
		return nil, reviewForkPreservedError("build review tab command", err, childKimchiID)
	}
	if err := m.store.Save(child); err != nil {
		return nil, reviewForkPreservedError("save review manifest", err, childKimchiID)
	}

	tabID, err := m.driver.NewTab(zellij.NewTabOpts{
		Session: child.Zellij.Session,
		Name:    child.Slug,
		Cwd:     child.Worktree.Path,
		Cmd:     tabCmd,
	})
	if err != nil {
		cleanupErr := m.store.Delete(child.ProjectKey(), child.SessionID)
		if cleanupErr != nil {
			return nil, reviewForkPreservedError("open review tab and remove provisional manifest", errors.Join(err, cleanupErr), childKimchiID)
		}
		return nil, reviewForkPreservedError("open review tab", err, childKimchiID)
	}
	keepReservation = true
	// The launcher may stamp the pane before NewTab returns. Reload before
	// saving the tab ID so an early launcher save is not overwritten.
	if latest, loadErr := m.loadBySessionID(child.SessionID); loadErr == nil {
		child = latest
	}
	child.Zellij.TabID = tabID
	if child.Zellij.PaneID == "" {
		if err := m.store.Save(child); err != nil {
			return child, fmt.Errorf("save review tab identity: %w (review tab remains open)", err)
		}
	}
	return child, nil
}

func (m *Manager) reserveReview(reservation manifest.ReviewReservation) error {
	err := m.store.CreateReviewReservation(reservation)
	if err == nil {
		return nil
	}
	if !errors.Is(err, manifest.ErrReviewReservationExists) {
		return fmt.Errorf("reserve source for review: %w", err)
	}
	existing, loadErr := m.store.ReviewReservation(reservation.ProjectKey, reservation.SourceSessionID)
	if loadErr != nil {
		return fmt.Errorf("load existing review reservation: %w", loadErr)
	}
	active, activeErr := m.store.ReviewReservationActive(existing, time.Now())
	if activeErr != nil {
		return fmt.Errorf("check existing review reservation: %w", activeErr)
	}
	if active {
		return fmt.Errorf("review %q is already open for this source session", existing.ReviewSlug)
	}
	if err := m.store.DeleteReviewReservation(existing); err != nil {
		return fmt.Errorf("release stale review reservation: %w", err)
	}
	if err := m.store.CreateReviewReservation(reservation); err != nil {
		return fmt.Errorf("reserve source for review: %w", err)
	}
	return nil
}

func (m *Manager) reviewReservationByReviewID(id string) (*manifest.ReviewReservation, error) {
	reservation, err := m.store.ReviewReservationByReviewID(id)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &reservation, nil
}

func validateReviewSource(source manifest.Manifest) error {
	if source.ReviewOfSessionID != "" {
		return fmt.Errorf("session %q is already a review child", source.Slug)
	}
	switch source.Status.State {
	case manifest.StateRunning, manifest.StateTesting, manifest.StatePlanning:
		return fmt.Errorf("source session %q still has active work (%s)", source.Slug, source.Status.State)
	case manifest.StateIdle, manifest.StateWaiting, manifest.StateError, manifest.StateDead:
		// These states have no running turn that swarmr must wait for.
	default:
		return fmt.Errorf("source session %q has unsupported review state %q", source.Slug, source.Status.State)
	}
	if source.Agent.Kind != "kimchi" {
		return fmt.Errorf("source session %q uses unsupported agent %q", source.Slug, source.Agent.Kind)
	}
	if strings.TrimSpace(source.Agent.KimchiSessionID) == "" {
		return fmt.Errorf("source session %q has no stored Kimchi conversation", source.Slug)
	}
	if strings.TrimSpace(source.Worktree.Branch) == "" {
		return fmt.Errorf("source session %q has no source branch", source.Slug)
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

func reviewSlug(sourceSlug, id string) string {
	const idLength = 6
	suffix := "-review-" + id[:idLength]
	prefix := Slug(sourceSlug)
	if available := 48 - len(suffix); len(prefix) > available {
		prefix = strings.TrimRight(prefix[:available], "-")
	}
	return prefix + suffix
}

func reviewForkPreservedError(action string, err error, childKimchiID string) error {
	return fmt.Errorf("%s: %w (forked conversation preserved; resume with kimchi -r %s)", action, err, childKimchiID)
}

// PromptReview sends the required Ponytail command after the launcher stamps
// the review pane identity. An open review remains available after an error.
func (m *Manager) PromptReview(ctx context.Context, reviewSessionID string) error {
	reservation, err := m.store.ReviewReservationByReviewID(reviewSessionID)
	if err != nil {
		return fmt.Errorf("load review reservation: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, reviewPromptTimeout)
	defer cancel()

	ticker := time.NewTicker(reviewPollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("review prompt canceled: %w (review tab remains open for manual submission)", err)
		}
		child, err := m.loadBySessionID(reviewSessionID)
		if err != nil {
			return fmt.Errorf("load review session: %w", err)
		}
		if child.Zellij.PaneID != "" {
			prompt := ponytailReviewPrompt(child)
			previousEvent := child.Status.LastEventAt
			if err := m.driver.WriteCharsChecked(child.Zellij.Session, child.Zellij.PaneID, reservation.Worktree, prompt); err != nil {
				return fmt.Errorf("send Ponytail review prompt: %w (review tab remains open for manual submission)", err)
			}
			if err := m.driver.SendKeys(child.Zellij.Session, child.Zellij.PaneID, "Enter"); err != nil {
				return fmt.Errorf("submit Ponytail review prompt: %w (review tab remains open for manual submission)", err)
			}
			return m.waitForReviewActivity(ctx, reviewSessionID, previousEvent)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for review pane: %w (review tab remains open for manual submission)", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (m *Manager) waitForReviewActivity(ctx context.Context, reviewSessionID string, previousEvent time.Time) error {
	ticker := time.NewTicker(reviewPollInterval)
	defer ticker.Stop()
	for {
		child, err := m.loadBySessionID(reviewSessionID)
		if err != nil {
			return fmt.Errorf("load review after prompt: %w", err)
		}
		if child.Status.LastEventAt.After(previousEvent) {
			switch child.Status.State {
			case manifest.StateRunning, manifest.StateTesting, manifest.StatePlanning, manifest.StateWaiting:
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("no agent activity confirmed after Ponytail prompt: %w (review tab remains open for manual inspection)", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (m *Manager) loadBySessionID(id string) (*manifest.Manifest, error) {
	all, err := m.store.List()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].SessionID == id {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("session %q not found", id)
}

func ponytailReviewPrompt(child *manifest.Manifest) string {
	return fmt.Sprintf("/ponytail-review Review all changes introduced by this source session. Compare the current worktree against the merge base of base branch %q and source branch %q. Include committed changes on the source branch, staged changes, unstaged changes, and untracked files. Read the connected code and tests. Change no code.", child.Worktree.Base, child.Worktree.Branch)
}
