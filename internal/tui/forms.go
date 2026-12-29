package tui

import (
	"strings"
)

// renderPromptForm renders the send-prompt form for the selected
// session as a compact floating box.
func (m Model) renderPromptForm(budget int) string {
	var b strings.Builder
	target := "—"
	if row, ok := m.selectedRow(); ok {
		target = row.Manifest.Slug + " · " + row.Manifest.Zellij.PaneID
	}
	b.WriteString(m.theme.dim.Render(pad("to:", 6)) + target + "\n")
	b.WriteString(m.theme.dim.Render(pad("text:", 6)) + m.promptInput.View() + "\n\n")
	b.WriteString(m.theme.dim.Render("Enter sends the text plus Enter into the agent pane"))
	content := clipLines(b.String(), maxInt(budget-4, 3))
	return m.theme.detailBox("send prompt", content, maxInt(m.widthC/2, 44), 0)
}

// renderFilterBar renders the live filter input under the list.
func (m Model) renderFilterBar() string {
	return m.theme.dim.Render("filter: ") + m.filterInput.View()
}
