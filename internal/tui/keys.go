package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/zellij"
)

// handleKey applies a key press in list mode. It is separate from
// Update so tests can drive it without constructing tea.KeyPressMsg.
func (m Model) handleKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "j", "down":
		m.selectAt(m.selectedIndex() + 1)
		return m, m.previewFetchCmd()
	case "k", "up":
		m.selectAt(m.selectedIndex() - 1)
		return m, m.previewFetchCmd()
	case "g", "home":
		m.selectAt(0)
		return m, m.previewFetchCmd()
	case "end":
		m.selectAt(len(m.visible()) - 1)
		return m, m.previewFetchCmd()
	case "enter":
		row, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		return m, focusCmd(m.deps, row)
	case "n":
		return m.startCreate()
	case "r":
		return m.startReviewChooser()
	case "s":
		return m.startPrompt()
	case "x":
		return m.startKill()
	case "R":
		return m.startResurrect()
	case "o":
		return m.openPRLink()
	case "i":
		return m.startInspect()
	case "c":
		return m.startConsole()
	case "G":
		return m.startGC()
	case "/":
		m.mode = modeFilter
		m.filterInput.SetValue(m.filter)
		cmd := m.filterInput.Focus()
		return m, cmd
	case "?":
		m.mode = modeHelp
		return m, nil
	case "q", "esc":
		return m, tea.Quit
	}
	return m, nil
}

// focusCmd focuses the selected session's zellij tab. The stored tab id
// can go stale (zellij reissues and reuses ids), so the tab is
// re-resolved live: by the pane worktree cwd first, then by the stored
// pane id; a tab id is never focused blind.
func focusCmd(d deps, row Row) tea.Cmd {
	mf := row.Manifest
	return func() tea.Msg {
		if err := zellij.FocusWorktree(d.driver, mf.Worktree.Path, mf.Zellij.Session, mf.Zellij.PaneID, mf.Zellij.TabID); err != nil {
			return errMsg{err: err}
		}
		return nil
	}
}

func errStr(s string) error { return strErr(s) }

// joinHorizontalTop joins left and right panels, aligning tops.
func joinHorizontalTop(left, right string, lw, rw int) string {
	if rw <= 0 {
		return left
	}
	ls, rs := strings.Split(left, "\n"), strings.Split(right, "\n")
	height := len(ls)
	if len(rs) > height {
		height = len(rs)
	}
	var b strings.Builder
	for i := 0; i < height; i++ {
		var l, r string
		if i < len(ls) {
			l = pad(ls[i], lw)
		} else {
			l = strings.Repeat(" ", lw)
		}
		if i < len(rs) {
			r = rs[i]
		}
		b.WriteString(l)
		b.WriteString(r)
		b.WriteString("\n")
	}
	return b.String()
}
