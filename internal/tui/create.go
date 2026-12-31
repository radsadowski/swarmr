package tui

import (
	"strings"
	"time"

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
	modeNotice
	modeReview
	modeConsole
	modeCreating
)

// create-form field indexes.
const (
	fieldName = iota
	fieldDesc
	fieldProject
	fieldMode
	fieldBase
)

// createDoneMsg reports a finished create attempt.
type createDoneMsg struct {
	mf  *manifest.Manifest
	err error
}

// fetchDoneMsg reports the result of one background fetch. The root is
// the project the fetch ran for, so a result for a project the user has
// left can be dropped.
type fetchDoneMsg struct {
	root string
	err  error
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

// fetchCmd runs a git fetch for a project off the update loop.
func fetchCmd(root string) tea.Cmd {
	return func() tea.Msg {
		repo, err := openRepo(root)
		if err != nil {
			return fetchDoneMsg{root: root, err: err}
		}
		return fetchDoneMsg{root: root, err: repo.Fetch()}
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
	m.createExisting = false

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
	cmd := tea.Batch(m.createInput.Focus(), m.fetchCreateCmd())
	return m, cmd
}

// createRoot returns the project root the create form works on.
func (m Model) createRoot() string {
	if m.createProjIndex < len(m.createProjects) {
		return m.createProjects[m.createProjIndex]
	}
	return m.deps.currentProjectRoot()
}

// fetchCreateCmd starts a fetch for the selected project. The fetch runs
// off the update loop, so the form stays usable while it runs.
func (m Model) fetchCreateCmd() tea.Cmd {
	root := m.createRoot()
	if root == "" {
		return nil
	}
	return fetchCmd(root)
}

// loadCreateBranches refreshes the base-branch choices for the selected
// project: the default branch first, then the other local branches, then
// the remote branches. The chosen branch stays chosen.
func (m *Model) loadCreateBranches() {
	chosen := ""
	if m.createBranchIdx < len(m.createBranches) {
		chosen = m.createBranches[m.createBranchIdx].Label()
	}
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
	def, defErr := repo.DefaultBranchRef()
	ordered := []gitutil.BranchRef{}
	// The default branch comes first, even when only the remote holds
	// it.
	if defErr == nil {
		ordered = append(ordered, def)
	}
	branches, err := repo.Branches()
	if err != nil {
		return
	}
	for _, b := range branches {
		if defErr == nil && b == def.Name && !def.IsRemote() {
			continue
		}
		ordered = append(ordered, gitutil.BranchRef{Name: b})
	}
	// The remote branches come last, so a local branch stays the easy
	// choice.
	if remote, err := repo.RemoteBranches(); err == nil {
		ordered = append(ordered, remote...)
	}
	m.createBranches = ordered
	if chosen != "" {
		for i, ref := range ordered {
			if ref.Label() == chosen {
				m.createBranchIdx = i
				break
			}
		}
	}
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

// createFormKey handles keys inside the create form after the fixed
// keys (enter/esc) are taken. Printable keys go to the focused text
// field; on the choice fields space opens the fzf-style picker.
func (m Model) createFormKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	// An open picker owns every key, even when createFormKey is called
	// directly (the real flow routes earlier in handleModeKey).
	if m.pickOpen {
		return m.pickerKey(msg, key)
	}
	// Field navigation works on every field — it must come before the
	// choice-field swallow, otherwise project/base trap the cursor.
	switch key {
	case "tab", "down":
		return m.createFieldMove(1)
	case "up", "shift+tab":
		return m.createFieldMove(-1)
	case "ctrl+r":
		// Fetch the remote branches. The key works in the picker too.
		return m, m.fetchCreateCmd()
	}
	switch m.createField {
	case fieldProject:
		if key == " " || key == "space" {
			return m.openPicker(fieldProject, "")
		}
		return m, nil
	case fieldMode:
		// Space and the arrows toggle the branch mode; nothing to type.
		if key == " " || key == "space" || key == "left" || key == "right" {
			m.createExisting = !m.createExisting
		}
		return m, nil
	case fieldBase:
		if key == " " || key == "space" {
			return m.openPicker(fieldBase, "")
		}
		return m, nil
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

// submitCreate validates the name and starts creation. The progress
// modal opens at once and follows the steps on the progress channel.
// The command resolves to a createDoneMsg, whose Update handler
// refreshes. Existing mode attaches to the picked branch; new mode cuts
// a branch from it.
func (m Model) submitCreate() (tea.Model, tea.Cmd) {
	name := m.createInput.Value()
	if session.Slug(name) == "" {
		return m, reportNote("name required")
	}
	root := m.deps.currentProjectRoot()
	if m.createProjIndex < len(m.createProjects) {
		root = m.createProjects[m.createProjIndex]
	}
	base := gitutil.BranchRef{}
	if m.createBranchIdx < len(m.createBranches) {
		base = m.createBranches[m.createBranchIdx]
	}
	opts := session.CreateOpts{
		Root:        root,
		Slug:        name,
		AgentKind:   "kimchi",
		Description: m.createDescInput.Value(),
	}
	if m.createExisting {
		if base.Name == "" {
			return m, reportNote("no branch to attach")
		}
		opts.ExistingBranch = base
	} else {
		opts.Base = base
	}
	m.mode = modeCreating
	m.createStep = ""
	m.createErr = nil
	m.createStart = time.Now()
	m.createCh = make(chan session.Step, len(createStepOrder)+1)
	ch := m.createCh
	return m, tea.Batch(createCmd(m.deps, opts, ch), waitForCreateStep(ch))
}

// createProjectLabel renders the chosen project for the form.
func (m Model) createProjectLabel() string {
	if m.createProjIndex >= len(m.createProjects) {
		return m.deps.projectRoot
	}
	return m.createProjects[m.createProjIndex]
}

// createBranchLabel renders the chosen branch for the form. The same
// list serves both modes: the base to cut from, or the branch to attach.
func (m Model) createBranchLabel() string {
	if m.createBranchIdx < len(m.createBranches) {
		return m.createBranches[m.createBranchIdx].Label()
	}
	if m.createExisting {
		return "choose a branch"
	}
	return "default branch"
}

// createModeLabel renders the branch mode for the form.
func (m Model) createModeLabel() string {
	if m.createExisting {
		return "existing"
	}
	return "new branch"
}

func (m Model) cancelToModeList() (tea.Model, tea.Cmd) {
	m.mode = modeList
	m.createInput.Blur()
	m.createDescInput.Blur()
	m.promptInput.Blur()
	m.filterInput.Blur()
	return m, nil
}

// createFormRows renders the five form rows with the active marker.
func (m Model) createFormRows(width int) []string {
	baseLabel := "base:    "
	if m.createExisting {
		baseLabel = "branch:  "
	}
	return []string{
		m.formRow(fieldName, "name:    ", m.createInput.View(), width),
		m.formRow(fieldDesc, "desc:    ", m.createDescInput.View(), width),
		m.formRow(fieldProject, "project: ", "‹ "+truncate(m.createProjectLabel(), maxInt(width-20, 10))+" ›", width),
		m.formRow(fieldMode, "mode:    ", "‹ "+m.createModeLabel()+" ›", width),
		m.formRow(fieldBase, baseLabel, "‹ "+m.createBranchLabel()+" ›", width),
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
// project picker, branch mode, base-branch picker. Tab/↑↓ move fields;
// space opens the pickers; ←→ toggles the mode; Enter creates.
func (m Model) renderCreateForm(height int) string {
	var b strings.Builder
	b.WriteString(m.theme.header.Render("new session") + "\n\n")
	for _, row := range m.createFormRows(maxInt(m.widthC*2/3, 60)) {
		b.WriteString(row + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("tab/↑↓ field · space picks project/branch · ←→ mode · Enter create · Esc cancel"))
	return m.theme.detailBox("create session", b.String(), maxInt(m.widthC*2/3, 60), height)
}
