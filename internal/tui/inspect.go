package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/manifest"
)

// startInspect opens the live inspection view for the selected session:
// a read-only pane dump plus the hook-event timeline.
func (m Model) startInspect() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	if row.Manifest.Zellij.PaneID == "" && row.Manifest.Zellij.TabID == 0 {
		return m, reportNote("session has no zellij pane")
	}
	m.mode = modeInspect
	m.inspectTarget = row.Manifest.SessionID
	m.inspectScreen = ""
	m.inspectOffset = 0
	return m, m.inspectCmd()
}

// inspectCmd dumps the target pane and reloads the manifest events.
func (m Model) inspectCmd() tea.Cmd {
	d := m.deps
	target := m.inspectTarget
	return func() tea.Msg {
		mf, err := findBySessionID(d, target)
		if err != nil {
			return inspectMsg{err: err}
		}
		screen := ""
		if mf.Zellij.PaneID != "" {
			screen, err = d.driver.DumpScreen(mf.Zellij.Session, mf.Zellij.PaneID, false)
			if err != nil {
				return inspectMsg{mf: *mf, err: err}
			}
		}
		return inspectMsg{mf: *mf, screen: screen}
	}
}

// inspectMsg carries one inspection snapshot.
type inspectMsg struct {
	mf     manifest.Manifest
	screen string
	err    error
}

// inspectScroll moves the viewport through the dump; offset counts
// lines hidden from the bottom (0 = live tail).
func (m Model) inspectScroll(delta int) (tea.Model, tea.Cmd) {
	m.inspectOffset += delta
	if m.inspectOffset < 0 {
		m.inspectOffset = 0
	}
	if m.inspectOffset > m.inspectMaxOffset() {
		m.inspectOffset = m.inspectMaxOffset()
	}
	return m, nil
}

func (m Model) inspectMaxOffset() int {
	lines := strings.Split(m.inspectScreen, "\n")
	body := maxInt(m.heightC-8, 3)
	return maxInt(len(lines)-body, 0)
}

// inspectScreenTail returns the visible slice of the dump.
func (m Model) inspectScreenTail() []string {
	lines := strings.Split(strings.TrimRight(m.inspectScreen, "\\n"), "\\n")
	body := maxInt(m.heightC-8, 3)
	end := len(lines) - m.inspectOffset
	if end < 0 {
		end = 0
	}
	start := end - body
	if start < 0 {
		start = 0
	}
	return lines[start:end]
}

// renderInspect renders the read-only inspection view: meta header,
// pane dump tail, event timeline.
func (m Model) renderInspect(height int) string {
	var b strings.Builder
	mf, ok := m.manifestByID(m.inspectTarget)
	if !ok {
		return m.theme.dim.Render("session gone — Esc to go back")
	}

	b.WriteString(m.theme.stateLabel(mf.Status.State))
	b.WriteString("  " + pad(truncate(mf.Slug, 20), 20))
	b.WriteString(m.theme.dim.Render(truncate(mf.Worktree.Branch, 28)))
	b.WriteString("  " + m.theme.dim.Render(zellijDesc(mf)) + "\\n")
	if mf.Description != "" {
		b.WriteString(m.theme.dim.Render(truncate(mf.Description, maxInt(m.widthC-4, 10))) + "\\n")
	}

	b.WriteString(strings.Repeat("─", maxInt(m.widthC-2, 10)) + "\\n")
	for _, line := range m.inspectScreenTail() {
		b.WriteString(strings.ReplaceAll(line, "\\t", "    ") + "\\n")
	}

	b.WriteString(strings.Repeat("─", maxInt(m.widthC-2, 10)) + "\\n")
	b.WriteString(m.theme.header.Render("activity") + "\\n")
	events := mf.Events
	start := len(events) - 5
	if start < 0 {
		start = 0
	}
	if start >= len(events) {
		b.WriteString(m.theme.dim.Render("no activity recorded yet (hooks write it; see `swarmr init`)") + "\\n")
	}
	for _, e := range events[start:] {
		b.WriteString(fmt.Sprintf("  %s  %s %s\\n",
			m.theme.dim.Render(e.At.Format("15:04:05")),
			m.theme.project.Render(e.Event),
			m.theme.dim.Render(truncate(strings.TrimSpace(e.Tool+" "+e.Reason), maxInt(m.widthC-30, 10))),
		))
	}
	return clipLines(b.String(), height)
}

// manifestByID looks a row's manifest up by session id.
func (m Model) manifestByID(id string) (manifest.Manifest, bool) {
	for _, r := range m.rows {
		if r.Manifest.SessionID == id {
			return r.Manifest, true
		}
	}
	return manifest.Manifest{}, false
}

// inspectRefreshCmd returns the command batch while inspecting: the
// pane dump plus the manifest refresh.
func (m Model) inspectRefreshCmd() tea.Cmd {
	return tea.Batch(m.inspectCmd(), refreshCmd(m.deps))
}
