package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/gc"
)

// startGC collects stale manifests and orphaned worktrees.
func (m Model) startGC() (tea.Model, tea.Cmd) {
	d := m.deps
	m.mode = modeGC
	m.gcIndex = 0
	items, err := gc.Collect(d.store, d.mgr, d.cfg)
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
		if err := gc.Remove(d.store, item); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{note: "removed " + item.Label}
	})
}

// renderGC renders the gc item list as a compact floating box.
func (m Model) renderGC(budget int) string {
	var b strings.Builder
	for i, item := range m.gcItems {
		prefix := "  "
		style := lipglossPlain
		if i == m.gcIndex {
			prefix = "> "
			style = m.theme.selected
		}
		b.WriteString(style.Render(prefix+item.Label) + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("Enter removes the selected item only. Dirty worktrees refuse."))
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("gc — stale manifests, orphaned worktrees", content, 56, 0)
}
