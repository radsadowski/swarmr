package tui

import (
	tea "charm.land/bubbletea/v2"

	"swarmr/internal/session"
)

// killChoices are the cleanup options shown on kill. Order matters for
// the dialog UI and tests.
var killChoices = []struct {
	label  string
	action session.CleanupAction
}{
	{"remove worktree, keep branch", session.CleanupRemoveWorktree},
	{"keep worktree and branch", session.CleanupKeepWorktree},
	{"remove worktree, delete branch", session.CleanupKeepDeleteBranch},
	{"remove worktree, delete branch + origin", session.CleanupDeleteRemoteBranch},
}

// startKill opens the kill dialog for the selected session.
func (m Model) startKill() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	m.mode = modeKill
	m.killIndex = 0
	m.killTarget = row.Manifest.SessionID
	return m, nil
}

// killMove moves the dialog cursor.
func (m Model) killMove(delta int) (tea.Model, tea.Cmd) {
	m.killIndex += delta
	if m.killIndex < 0 {
		m.killIndex = 0
	}
	if m.killIndex >= len(killChoices) {
		m.killIndex = len(killChoices) - 1
	}
	return m, nil
}

// killDoneMsg reports a finished kill.
type killDoneMsg struct{ err error }

// confirmKill stops the session and applies the chosen cleanup. The
// command resolves to killDoneMsg; its Update handler refreshes.
func (m Model) confirmKill() (tea.Model, tea.Cmd) {
	action := killChoices[m.killIndex].action
	target := m.killTarget
	d := m.deps
	m.mode = modeList
	return m, killCmd(d, target, action)
}

func killCmd(d deps, targetSessionID string, action session.CleanupAction) tea.Cmd {
	return func() tea.Msg {
		mf, err := findBySessionID(d, targetSessionID)
		if err != nil {
			return killDoneMsg{err: err}
		}
		if err := d.mgr.Close(mf, action); err != nil {
			return killDoneMsg{err: err}
		}
		return killDoneMsg{}
	}
}
