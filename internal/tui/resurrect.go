package tui

import (
	tea "charm.land/bubbletea/v2"

	"swarmr/internal/manifest"
)

// resurrectDoneMsg reports a finished resurrect attempt.
type resurrectDoneMsg struct {
	mf  *manifest.Manifest
	err error
}

// startResurrect brings the selected dead session back: the same
// manifest, worktree, branch, and stored agent conversation.
func (m Model) startResurrect() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	if row.Manifest.Status.State != manifest.StateDead {
		return m, reportNote("only a dead session can be resurrected")
	}
	return m, resurrectCmd(m.deps, row.Manifest.SessionID)
}

func resurrectCmd(d deps, sessionID string) tea.Cmd {
	return func() tea.Msg {
		mf, err := findBySessionID(d, sessionID)
		if err != nil {
			return resurrectDoneMsg{err: err}
		}
		mf, err = d.mgr.Resurrect(mf)
		return resurrectDoneMsg{mf: mf, err: err}
	}
}
