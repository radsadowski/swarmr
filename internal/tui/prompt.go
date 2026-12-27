package tui

import (
	tea "charm.land/bubbletea/v2"
)

// startPrompt opens the send-prompt input for the selected session.
func (m Model) startPrompt() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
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
		if err := d.driver.WriteCharsChecked(mf.Zellij.Session, mf.Zellij.PaneID, mf.Worktree.Path, text); err != nil {
			return actionMsg{err: err}
		}
		if err := d.driver.SendKeys(mf.Zellij.Session, mf.Zellij.PaneID, "Enter"); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{note: "prompt sent to " + mf.Slug}
	})
}
