package tui

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/manifest"
)

// startPrompt opens the send-prompt input for the selected session.
func (m Model) startPrompt() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	legacy := make([]manifest.Manifest, len(m.rows))
	for i := range m.rows {
		legacy[i] = m.rows[i].Manifest
	}
	child, err := sourceReviewBlock(m.deps.store, row.Manifest, legacy)
	if err != nil {
		return m, reportErr(err)
	}
	if child != "" {
		return m, reportNote(sourcePromptBlockedError(row.Manifest.Slug, child).Error())
	}
	if row.Manifest.Zellij.PaneID == "" {
		return m, reportNote("session has no pane yet")
	}
	m.mode = modePrompt
	m.promptInput.SetValue("")
	cmd := m.promptInput.Focus()
	return m, cmd
}

// submitPrompt sends the typed text plus Enter to the session pane,
// behind the wrong-pane guard.
func (m Model) submitPrompt() (tea.Model, tea.Cmd) {
	text := m.promptInput.Value()
	row, ok := m.selectedRow()
	if !ok || text == "" {
		return m.cancelToModeList()
	}
	mf := row.Manifest
	d := m.deps
	m.mode = modeList
	return m, tea.Cmd(func() tea.Msg {
		// Recheck durable state because a review can start while the prompt
		// form is open. The in-memory rows reconcile once per second.
		all, err := d.store.List()
		if err != nil {
			return actionMsg{err: fmt.Errorf("check open reviews before prompt: %w", err)}
		}
		child, err := sourceReviewBlock(d.store, mf, all)
		if err != nil {
			return actionMsg{err: err}
		}
		if child != "" {
			return actionMsg{err: sourcePromptBlockedError(mf.Slug, child)}
		}
		if err := d.driver.WriteCharsChecked(mf.Zellij.Session, mf.Zellij.PaneID, mf.Worktree.Path, text); err != nil {
			return actionMsg{err: err}
		}
		if err := d.driver.SendKeys(mf.Zellij.Session, mf.Zellij.PaneID, "Enter"); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{note: "prompt sent to " + mf.Slug}
	})
}

func sourceReviewBlock(store *manifest.Store, source manifest.Manifest, legacy []manifest.Manifest) (string, error) {
	if store != nil {
		reservation, err := store.ReviewReservation(source.ProjectKey(), source.SessionID)
		if err == nil {
			return reservation.ReviewSlug, nil
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("check review reservation before prompt: %w", err)
		}
	}
	for i := range legacy {
		if legacy[i].ReviewOfSessionID == source.SessionID && legacy[i].Status.State != manifest.StateDead {
			return legacy[i].Slug, nil
		}
	}
	return "", nil
}

func sourcePromptBlockedError(sourceSlug, reviewSlug string) error {
	return fmt.Errorf("source session %q has open review %q: close the review before sending source prompts", sourceSlug, reviewSlug)
}
