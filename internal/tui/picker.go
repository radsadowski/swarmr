package tui

import (
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Picker state lives on the Model; it opens over the create form when
// the user starts typing on the project or base field. fzf-style:
// type to fuzzy-filter, up/down to move, enter to pick, esc to cancel.
const pickerVisibleRows = 8

// openPicker opens the picker for a choice field, seeded with the typed
// character as the initial query.
func (m Model) openPicker(kind int, initialQuery string) (tea.Model, tea.Cmd) {
	m.pickOpen = true
	m.pickKind = kind
	m.pickQuery = initialQuery
	switch kind {
	case fieldProject:
		m.pickChoices = append([]string(nil), m.createProjects...)
	default:
		m.pickChoices = m.createBranchLabels()
	}
	m.pickCursor = 0
	m.recomputeFiltered()
	return m, nil
}

// createBranchLabels returns the labels of the branch choices. The
// picker rows are the labels, so a remote branch shows as origin/feature.
func (m Model) createBranchLabels() []string {
	out := make([]string, 0, len(m.createBranches))
	for _, ref := range m.createBranches {
		out = append(out, ref.Label())
	}
	return out
}

// closePicker dismisses the picker without changing the choice.
func (m Model) closePicker() (tea.Model, tea.Cmd) {
	m.pickOpen = false
	m.pickQuery = ""
	m.pickFiltered = nil
	m.pickCursor = 0
	return m, nil
}

// recomputeFiltered fuzzy-filters the choices and sorts best first.
func (m *Model) recomputeFiltered() {
	m.pickFiltered = m.pickFiltered[:0]
	type scored struct {
		idx   int
		score int
	}
	var matches []scored
	for i, choice := range m.pickChoices {
		if s, ok := fuzzyScore(m.pickQuery, choice); ok {
			matches = append(matches, scored{i, s})
		}
	}
	sort.SliceStable(matches, func(a, b int) bool { return matches[a].score > matches[b].score })
	for _, sm := range matches {
		m.pickFiltered = append(m.pickFiltered, sm.idx)
	}
	if m.pickCursor >= len(m.pickFiltered) {
		m.pickCursor = maxInt(len(m.pickFiltered)-1, 0)
	}
}

// pickerKey routes keys while the picker is open. Real keypresses
// carry their printable text in msg.Text; String() names special keys
// ("space", "enter", ...), so the fallback single-rune check exists
// only for tests that construct messages by hand.
func (m Model) pickerKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "ctrl+c":
		return m.closePicker()
	case "enter":
		return m.pickerSelect()
	case "up", "ctrl+p":
		return m.pickerMove(-1)
	case "down", "ctrl+n":
		return m.pickerMove(1)
	case "ctrl+r":
		// Fetch the remote branches. The picker stays open, and the
		// fetch result refreshes its rows.
		return m, m.fetchCreateCmd()
	case "backspace":
		if m.pickQuery != "" {
			runes := []rune(m.pickQuery)
			m.pickQuery = string(runes[:len(runes)-1])
			m.recomputeFiltered()
		}
		return m, nil
	}
	// Printable characters extend the query. j/k must stay typeable.
	text := msg.Text
	if text == "" {
		if runes := []rune(key); len(runes) != 1 || runes[0] < 32 {
			return m, nil
		}
		text = key
	}
	m.pickQuery += text
	m.recomputeFiltered()
	return m, nil
}

// pickerMove moves the cursor through the filtered choices.
func (m Model) pickerMove(delta int) (tea.Model, tea.Cmd) {
	if len(m.pickFiltered) == 0 {
		return m, nil
	}
	m.pickCursor += delta
	if m.pickCursor < 0 {
		m.pickCursor = 0
	}
	if m.pickCursor >= len(m.pickFiltered) {
		m.pickCursor = len(m.pickFiltered) - 1
	}
	return m, nil
}

// pickerSelect applies the highlighted choice to the form.
func (m Model) pickerSelect() (tea.Model, tea.Cmd) {
	if len(m.pickFiltered) == 0 || m.pickCursor >= len(m.pickFiltered) {
		return m.closePicker()
	}
	chosen := m.pickFiltered[m.pickCursor]
	switch m.pickKind {
	case fieldProject:
		m.createProjIndex = chosen
		m.loadCreateBranches()
		// The new project has its own remote branches, so they are
		// fetched now.
		return m.closePickerCmd(m.fetchCreateCmd())
	default:
		m.createBranchIdx = chosen
	}
	return m.closePicker()
}

// closePickerCmd dismisses the picker and runs a command.
func (m Model) closePickerCmd(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	m2, _ := m.closePicker()
	return m2, cmd
}

// pickerVisibleRowsSlice returns the choices to render, windowed around
// the cursor.
func (m Model) pickerRows() (rows []string, offset int) {
	start := 0
	if len(m.pickFiltered) > pickerVisibleRows {
		start = m.pickCursor - pickerVisibleRows/2
		if start < 0 {
			start = 0
		}
		if start+pickerVisibleRows > len(m.pickFiltered) {
			start = len(m.pickFiltered) - pickerVisibleRows
		}
	}
	end := minInt(start+pickerVisibleRows, len(m.pickFiltered))
	for i := start; i < end; i++ {
		rows = append(rows, m.pickChoices[m.pickFiltered[i]])
	}
	return rows, start
}

// renderPicker renders the fzf-style picker panel.
func (m Model) renderPicker(height int) string {
	what := "project"
	if m.pickKind == fieldBase {
		what = "base branch"
		if m.createExisting {
			what = "branch to attach"
		}
	}
	var b strings.Builder
	b.WriteString(m.theme.project.Render("filter: ") + m.pickQuery + "\n\n")
	rows, offset := m.pickerRows()
	if len(rows) == 0 {
		b.WriteString(m.theme.dim.Render("no matches") + "\n")
	}
	for i, row := range rows {
		idx := i + offset
		prefix := "  "
		style := lipglossPlain
		if idx == m.pickCursor {
			prefix = "> "
			style = m.theme.selected
		}
		b.WriteString(style.Render(prefix+truncate(row, maxInt(m.widthC-10, 10))) + "\n")
	}
	if len(m.pickFiltered) > pickerVisibleRows {
		b.WriteString(m.theme.dim.Render("  … more below (↓)") + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render("type to filter · ↑↓ choose · Enter pick · ctrl+r fetch · Esc cancel") + "\n" + m.theme.dim.Render("add more with: swarmr project add <path>"))
	return m.theme.detailBox("select "+what, b.String(), maxInt(m.widthC*2/3, 60), height)
}

// fuzzyScore scores a case-insensitive subsequence match the fzf way:
// contiguity and word-boundary hits win, shorter targets win. Returns
// ok=false when the query is not a subsequence.
func fuzzyScore(query, target string) (int, bool) {
	if query == "" {
		return 1, true
	}
	q := []rune(strings.ToLower(query))
	t := []rune(strings.ToLower(target))
	if len(q) > len(t) {
		return 0, false
	}
	qi := 0
	score := 0
	last := -2
	for ti, r := range t {
		if qi < len(q) && r == q[qi] {
			score++
			if ti == last+1 {
				score += 4 // contiguity
			}
			if ti == 0 || t[ti-1] == '/' || t[ti-1] == '-' || t[ti-1] == '_' || t[ti-1] == ' ' || t[ti-1] == '.' {
				score += 6 // boundary
			}
			last = ti
			qi++
		}
	}
	if qi < len(q) {
		return 0, false
	}
	score += maxInt(0, 8-len(t))
	return score, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
