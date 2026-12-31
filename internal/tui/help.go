package tui

import (
	"strings"

	"swarmr/internal/manifest"
)

// renderHelp renders the full keybinding reference and status legend.
func (m Model) renderHelp(height int) string {
	var b strings.Builder
	b.WriteString(m.theme.header.Render("keybindings") + "\n\n")
	keys := [][2]string{
		{"j / k", "move selection down / up"},
		{"g / end", "jump to first / last session"},
		{"enter", "focus the selected session's zellij tab"},
		{"n", "create a session (worktree + branch + tab + kimchi)"},
		{"space", "in the create form: open the fzf-style project/base picker"},
		{"ctrl+r", "in the create form: fetch the remote branches"},
		{"r", "review a session with Ponytail in a linked child"},
		{"s", "send a prompt to the selected agent's pane"},
		{"x", "stop the selected session, choose cleanup"},
		{"R", "resurrect a dead session: worktree, branch, resumable kimchi session"},
		{"o", "open the selected session's pull request in the browser"},
		{"i", "inspect: live pane dump + activity timeline"},
		{"c", "console: the commands that ran, with status and duration"},
		{"G", "gc view: stale manifests, orphaned worktrees (space marks, a marks all)"},
		{"/", "filter sessions by slug or project"},
		{"q / esc", "quit (closes the floating pane)"},
	}
	for _, k := range keys {
		b.WriteString("  " + m.theme.project.Render(pad(k[0], 10)) + m.theme.dim.Render(k[1]) + "\n")
	}
	b.WriteString("\n" + m.theme.header.Render("status legend") + "\n\n")
	for _, st := range []manifest.State{
		manifest.StatePlanning, manifest.StateRunning, manifest.StateTesting,
		manifest.StateWaiting, manifest.StateError, manifest.StateIdle,
		manifest.StateDead,
	} {
		b.WriteString("  " + m.theme.stateLabel(st) + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("waiting covers both turn-finished and approval-blocked:"))
	b.WriteString("\n" + m.theme.dim.Render("kimchi's hook adapter has no Notification event."))
	b.WriteString("\n" + m.theme.dim.Render("planning triggers on writes into .kimchi/plans/."))
	return clipLines(b.String(), height)
}

// renderKill renders the kill confirmation dialog: a compact
// floating box; the caller centers it over the body area.
func (m Model) renderKill(budget int) string {
	row, ok := m.rowByID(m.killTarget)
	slug := "session"
	if ok {
		slug = row.Manifest.Slug
	}
	var b strings.Builder
	for i, c := range killChoices {
		prefix := "  "
		style := lipglossPlain
		if i == m.killIndex {
			prefix = "> "
			style = m.theme.selected
		}
		b.WriteString(style.Render(prefix+c.label) + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("the branch is only deleted when git considers it merged"))
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("stop "+slug+" — choose cleanup", content, 48, 0)
}

// rowByID finds a row by manifest session id.
func (m Model) rowByID(id string) (Row, bool) {
	for _, r := range m.rows {
		if r.Manifest.SessionID == id {
			return r, true
		}
	}
	return Row{}, false
}
