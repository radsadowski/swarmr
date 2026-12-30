package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"swarmr/internal/manifest"
)

const branchActionTimeout = 30 * time.Second

// branchDoneMsg reports a finished branch attempt. A non-nil child with
// an error means the failure left nothing behind.
type branchDoneMsg struct {
	mf  *manifest.Manifest
	err error
}

// startBranchChooser lists sessions that can seed a branch child: the
// same filter as the review chooser.
func (m Model) startBranchChooser() (tea.Model, tea.Cmd) {
	rows, err := m.reviewCandidates()
	if err != nil {
		return m, reportErr(err)
	}
	m.mode = modeBranch
	m.branchStage = 0
	m.branchIndex = 0
	m.branchRows = rows
	for i, row := range m.branchRows {
		if row.Manifest.SessionID == m.selected {
			m.branchIndex = i
			break
		}
	}
	return m, nil
}

func (m Model) branchKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "j", "down":
		if m.branchIndex < len(m.branchRows)-1 {
			m.branchIndex++
		}
		return m, nil
	case "k", "up":
		if m.branchIndex > 0 {
			m.branchIndex--
		}
		return m, nil
	case "g", "home":
		m.branchIndex = 0
		return m, nil
	case "end":
		m.branchIndex = maxInt(len(m.branchRows)-1, 0)
		return m, nil
	case "enter":
		return m.enterBranchName()
	case "esc", "q":
		return m.cancelToModeList()
	}
	return m, nil
}

// enterBranchName moves to the naming stage. The pre-filled name comes
// from the manager, so it respects existing slugs, worktree
// directories, and branches.
func (m Model) enterBranchName() (tea.Model, tea.Cmd) {
	if len(m.branchRows) == 0 {
		return m, reportNote("no sessions available to branch")
	}
	if m.branchIndex >= len(m.branchRows) {
		m.branchIndex = len(m.branchRows) - 1
	}
	source := m.branchRows[m.branchIndex].Manifest
	suggestion, err := m.deps.mgr.SuggestBranchSlug(source.SessionID)
	if err != nil {
		return m, reportErr(err)
	}
	m.branchStage = 1
	m.branchSlugInput.SetValue(suggestion)
	m.branchSlugInput.CursorEnd()
	cmd := m.branchSlugInput.Focus()
	return m, cmd
}

func (m Model) submitBranch() (tea.Model, tea.Cmd) {
	if len(m.branchRows) == 0 || m.branchStage != 1 {
		return m, reportNote("no sessions available to branch")
	}
	if m.branchIndex >= len(m.branchRows) {
		m.branchIndex = len(m.branchRows) - 1
	}
	source := m.branchRows[m.branchIndex].Manifest
	slug := strings.TrimSpace(m.branchSlugInput.Value())
	m.mode = modeList
	m.branchStage = 0
	label := slug
	if label == "" {
		label = "suggested name"
	}
	// Immediate feedback: the fork and worktree setup can take a few
	// seconds, and an update loop with no word reads as a dead key.
	return m, tea.Batch(reportNote("branching "+source.Slug+" as "+label+" …"), branchCmd(m.deps, source.SessionID, slug))
}

// branchCmd runs fork, worktree creation, and tab creation off the
// update loop. No prompt follows: the new tab resumes the forked
// conversation on its own. An empty slug means the manager suggests one.
func branchCmd(d deps, sourceSessionID, slug string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), branchActionTimeout)
		defer cancel()
		child, err := d.mgr.BranchFrom(ctx, sourceSessionID, slug)
		return branchDoneMsg{mf: child, err: err}
	}
}

func (m Model) renderBranch(budget int) string {
	if m.branchStage == 1 {
		return m.renderBranchName(budget)
	}
	var b strings.Builder
	if len(m.branchRows) == 0 {
		b.WriteString(m.theme.dim.Render("no sessions have a retained worktree and Kimchi conversation") + "\n")
		return m.theme.detailBox("branch session", clipLines(b.String(), maxInt(budget-2, 3)), 56, 0)
	}

	// Keep the selected row in view when the source list exceeds the
	// dialog budget.
	maxRows := maxInt(budget-7, 1)
	if m.branchIndex < 0 {
		m.branchIndex = 0
	}
	if m.branchIndex >= len(m.branchRows) {
		m.branchIndex = len(m.branchRows) - 1
	}
	start := 0
	if m.branchIndex >= maxRows {
		start = m.branchIndex - maxRows + 1
	}
	end := start + maxRows
	if end > len(m.branchRows) {
		end = len(m.branchRows)
	}
	width := min(maxInt(m.widthC-4, 34), 78)
	for i := start; i < end; i++ {
		mf := m.branchRows[i].Manifest
		line := fmt.Sprintf("%s/%s  [%s]  %s", mf.Project.Name, mf.Slug, mf.Status.State, mf.Worktree.Branch)
		prefix := "  "
		style := lipglossPlain
		if i == m.branchIndex {
			prefix = "> "
			style = m.theme.selected
		}
		b.WriteString(style.Render(prefix+truncate(line, width-4)) + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render(truncate("Forks the conversation. Cuts the new branch from the source branch. Uncommitted changes stay behind.", width-4)))
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("branch session", content, width, 0)
}

// renderBranchName shows the naming stage: one editable slug field,
// pre-filled with the manager's suggestion.
func (m Model) renderBranchName(budget int) string {
	var b strings.Builder
	source := "session"
	if m.branchIndex < len(m.branchRows) {
		src := m.branchRows[m.branchIndex].Manifest
		source = src.Project.Name + "/" + src.Slug
	}
	b.WriteString(m.theme.dim.Render(truncate("branch "+source, 52)) + "\n\n")
	b.WriteString(m.branchSlugInput.View() + "\n\n")
	b.WriteString(m.theme.dim.Render(truncate("The conversation forks and the new branch cuts from the source branch.", 52)))
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("branch session", content, 56, 0)
}
