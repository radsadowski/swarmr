package tui

import (
	"strings"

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
	modeInspect
)

// create-form field indexes.
const (
	fieldName = iota
	fieldDesc
	fieldProject
	fieldBase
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

func reportNote(note string) tea.Cmd {
	return func() tea.Msg { return actionMsg{note: note} }
}

func reportErr(err error) tea.Cmd {
	return func() tea.Msg { return actionMsg{err: err} }
}

func openRepo(dir string) (*gitutil.Repo, error) {
	return gitutil.Open(dir)
}

// createCmd runs the session manager off the update loop.
func createCmd(d deps, o session.CreateOpts) tea.Cmd {
	return func() tea.Msg {
		mf, err := d.mgr.Create(o)
		return createDoneMsg{mf: mf, err: err}
	}
}

// startCreate opens the create form: project choices from the recorded
// roots plus the dashboard's own project, branches of the current
// choice, name field focused.
func (m Model) startCreate() (tea.Model, tea.Cmd) {
	m.mode = modeCreate
	m.createField = fieldName
	m.createInput.SetValue("")
	m.createDescInput.SetValue("")

	// Project choices: the dashboard's project first, then every
	// project swarmr knows about.
	projects := []string{}
	if m.deps.projectRoot != "" {
		projects = append(projects, m.deps.projectRoot)
	}
	if recorded, err := m.deps.store.ProjectRoots(); err == nil {
		for _, r := range recorded {
			dup := false
			for _, p := range projects {
				if p == r {
					dup = true
					break
				}
			}
			if !dup {
				projects = append(projects, r)
			}
		}
	}
	m.createProjects = projects
	m.createProjIndex = 0
	m.loadCreateBranches()
	cmd := m.createInput.Focus()
	return m, cmd
}

// loadCreateBranches refreshes the base-branch choices for the selected
// project, with the default branch first.
func (m *Model) loadCreateBranches() {
	m.createBranches = nil
	m.createBranchIdx = 0
	if m.createProjIndex >= len(m.createProjects) {
		return
	}
	root := m.createProjects[m.createProjIndex]
	repo, err := openRepo(root)
	if err != nil {
		return
	}
	branches, err := repo.Branches()
	if err != nil {
		return
	}
	def, defErr := repo.DefaultBranch()
	ordered := []string{}
	if defErr == nil {
		ordered = append(ordered, def)
	}
	for _, b := range branches {
		if defErr == nil && b == def {
			continue
		}
		ordered = append(ordered, b)
	}
	m.createBranches = ordered
}

// createFieldMove moves between the name/desc/project/base fields.
func (m Model) createFieldMove(delta int) (tea.Model, tea.Cmd) {
	m.createField += delta
	if m.createField < fieldName {
		m.createField = fieldBase
	}
	if m.createField > fieldBase {
		m.createField = fieldName
	}
	switch m.createField {
	case fieldName:
		m.createDescInput.Blur()
		return m, m.createInput.Focus()
	case fieldDesc:
		m.createInput.Blur()
		return m, m.createDescInput.Focus()
	default:
		m.createInput.Blur()
		m.createDescInput.Blur()
		return m, nil
	}
}

// createProjectCycle switches the project choice and reloads branches.
func (m Model) createProjectCycle(delta int) (tea.Model, tea.Cmd) {
	if len(m.createProjects) == 0 {
		return m, nil
	}
	m.createProjIndex += delta
	if m.createProjIndex < 0 {
		m.createProjIndex = len(m.createProjects) - 1
	}
	if m.createProjIndex >= len(m.createProjects) {
		m.createProjIndex = 0
	}
	m.loadCreateBranches()
	return m, nil
}

// createBranchCycle switches the base-branch choice.
func (m Model) createBranchCycle(delta int) (tea.Model, tea.Cmd) {
	if len(m.createBranches) == 0 {
		return m, nil
	}
	m.createBranchIdx += delta
	if m.createBranchIdx < 0 {
		m.createBranchIdx = len(m.createBranches) - 1
	}
	if m.createBranchIdx >= len(m.createBranches) {
		m.createBranchIdx = 0
	}
	return m, nil
}

// createFormKey handles keys inside the create form after the fixed
// keys (enter/esc) are taken. Printable keys go to the focused text
// field; arrows and h/l cycle the choice fields.
func (m Model) createFormKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "tab", "down":
		return m.createFieldMove(1)
	case "up", "shift+tab":
		return m.createFieldMove(-1)
	case "left", "h":
		if m.createField == fieldProject {
			return m.createProjectCycle(-1)
		}
		if m.createField == fieldBase {
			return m.createBranchCycle(-1)
		}
	case "right", "l":
		if m.createField == fieldProject {
			return m.createProjectCycle(1)
		}
		if m.createField == fieldBase {
			return m.createBranchCycle(1)
		}
	}
	switch m.createField {
	case fieldName:
		var cmd tea.Cmd
		m.createInput, cmd = m.createInput.Update(msg)
		return m, cmd
	case fieldDesc:
		var cmd tea.Cmd
		m.createDescInput, cmd = m.createDescInput.Update(msg)
		return m, cmd
	}
	return m, nil
}

// submitCreate validates the name and starts creation. The command
// resolves to a createDoneMsg, whose Update handler refreshes.
func (m Model) submitCreate() (tea.Model, tea.Cmd) {
	name := m.createInput.Value()
	if session.Slug(name) == "" {
		return m, reportNote("name required")
	}
	root := m.deps.currentProjectRoot()
	if m.createProjIndex < len(m.createProjects) {
		root = m.createProjects[m.createProjIndex]
	}
	base := ""
	if m.createBranchIdx < len(m.createBranches) {
		base = m.createBranches[m.createBranchIdx]
	}
	m.mode = modeList
	return m, createCmd(m.deps, session.CreateOpts{
		Root:        root,
		Slug:        name,
		AgentKind:   "kimchi",
		Base:        base,
		Description: m.createDescInput.Value(),
	})
}

// createProjectLabel renders the chosen project for the form.
func (m Model) createProjectLabel() string {
	if m.createProjIndex >= len(m.createProjects) {
		return m.deps.projectRoot
	}
	return m.createProjects[m.createProjIndex]
}

// createBranchLabel renders the chosen base for the form.
func (m Model) createBranchLabel() string {
	if m.createBranchIdx >= len(m.createBranches) {
		return "default branch"
	}
	return m.createBranches[m.createBranchIdx]
}

func (m Model) cancelToModeList() (tea.Model, tea.Cmd) {
	m.mode = modeList
	m.createInput.Blur()
	m.createDescInput.Blur()
	m.promptInput.Blur()
	m.filterInput.Blur()
	return m, nil
}

// createFormRows renders the four form rows with the active marker.
func (m Model) createFormRows(width int) []string {
	return []string{
		m.formRow(fieldName, "name:    ", m.createInput.View(), width),
		m.formRow(fieldDesc, "desc:    ", m.createDescInput.View(), width),
		m.formRow(fieldProject, "project: ", "‹ "+truncate(m.createProjectLabel(), maxInt(width-20, 10))+" ›", width),
		m.formRow(fieldBase, "base:    ", "‹ "+m.createBranchLabel()+" ›", width),
	}
}

func (m Model) formRow(field int, label, value string, width int) string {
	prefix := "  "
	style := lipglossPlain
	if m.createField == field {
		prefix = "> "
		style = m.theme.selected
	}
	return style.Render(prefix + pad(label, 10) + truncate(value, maxInt(width-14, 8)))
}

// renderCreateForm renders the new-session form: name, description,
// project picker, base-branch picker. Tab/↑↓ move fields; ←→ cycle the
// choices; Enter creates.
func (m Model) renderCreateForm(height int) string {
	var b strings.Builder
	b.WriteString(m.theme.header.Render("new session") + "\n\n")
	for _, row := range m.createFormRows(maxInt(m.widthC*2/3, 60)) {
		b.WriteString(row + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("tab/↑↓ field · ←→ cycle project and base · Enter create · Esc cancel"))
	return m.theme.detailBox("create session", b.String(), maxInt(m.widthC*2/3, 60), height)
}
