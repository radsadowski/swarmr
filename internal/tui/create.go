package tui

import (
	tea "charm.land/bubbletea/v2"

	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

type mode int

const (
	modeList mode = iota
	modeCreate
	modePrompt
	modeKill
	modeGC
	modeHelp
	modeFilter
)

// createDoneMsg reports a finished create attempt.
type createDoneMsg struct {
	mf  *manifest.Manifest
	err error
}

// actionMsg reports a finished action (prompt, kill, gc).
type actionMsg struct {
	note string
	err  error
}

func openRepo(dir string) (*gitutil.Repo, error) {
	return gitutil.Open(dir)
}

// createCmd runs the session manager off the update loop.
func createCmd(d deps, name string) tea.Cmd {
	return func() tea.Msg {
		root := d.currentProjectRoot()
		if root == "" {
			return createDoneMsg{err: errStr("no project context: open swarmr inside a repository")}
		}
		mf, err := d.mgr.Create(session.CreateOpts{Root: root, Slug: name, AgentKind: "kimchi"})
		return createDoneMsg{mf: mf, err: err}
	}
}

// submitCreate validates the name and starts creation. The returned
// command resolves to a createDoneMsg, whose Update handler refreshes.
func (m Model) submitCreate() (tea.Model, tea.Cmd) {
	name := m.createInput.Value()
	if session.Slug(name) == "" {
		return m, reportNote("name required")
	}
	m.mode = modeList
	return m, createCmd(m.deps, name)
}

// startCreate opens the create form.
func (m Model) startCreate() (tea.Model, tea.Cmd) {
	m.mode = modeCreate
	m.createInput.SetValue("")
	cmd := m.createInput.Focus()
	return m, cmd
}

func (m Model) cancelToModeList() (tea.Model, tea.Cmd) {
	m.mode = modeList
	m.createInput.Blur()
	m.promptInput.Blur()
	m.filterInput.Blur()
	return m, nil
}
