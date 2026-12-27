package tui

import (
	"strings"
)

// renderCreateForm renders the new-session form. Without this the input
// existed but was never drawn — typed text had nowhere to appear.
func (m Model) renderCreateForm(height int) string {
	var b strings.Builder
	b.WriteString(m.theme.header.Render("new session") + "\n\n")
	b.WriteString(m.theme.dim.Render(pad("name:", 7)) + m.createInput.View() + "\n\n")
	b.WriteString(m.theme.dim.Render("worktree .worktrees/<name> · branch swarmr/<name> · kimchi opens in a new tab"))
	return m.theme.detailBox("create session", b.String(), maxInt(m.widthC/2, 44), height)
}

// renderPromptForm renders the send-prompt form for the selected session.
func (m Model) renderPromptForm(height int) string {
	var b strings.Builder
	target := "—"
	if row, ok := m.selectedRow(); ok {
		target = row.Manifest.Slug + " · " + row.Manifest.Zellij.PaneID
	}
	b.WriteString(m.theme.header.Render("send prompt") + "\n\n")
	b.WriteString(m.theme.dim.Render(pad("to:", 6)) + target + "\n")
	b.WriteString(m.theme.dim.Render(pad("text:", 6)) + m.promptInput.View() + "\n\n")
	b.WriteString(m.theme.dim.Render("Enter sends the text plus Enter into the agent pane"))
	return m.theme.detailBox("prompt", b.String(), maxInt(m.widthC/2, 44), height)
}

// renderFilterBar renders the live filter input under the list.
func (m Model) renderFilterBar() string {
	return m.theme.dim.Render("filter: ") + m.filterInput.View()
}
