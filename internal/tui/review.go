package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"swarmr/internal/manifest"
)

const reviewActionTimeout = 30 * time.Second

// reviewDoneMsg reports a finished review creation or prompt attempt.
// A non-nil child with an error means the tab exists but needs attention.
type reviewDoneMsg struct {
	mf  *manifest.Manifest
	err error
}

// startReviewChooser lists source sessions that have retained review inputs.
func (m Model) startReviewChooser() (tea.Model, tea.Cmd) {
	rows, err := m.reviewCandidates()
	if err != nil {
		return m, reportErr(err)
	}
	m.mode = modeReview
	m.reviewIndex = 0
	m.reviewRows = rows
	for i, row := range m.reviewRows {
		if row.Manifest.SessionID == m.selected {
			m.reviewIndex = i
			break
		}
	}
	return m, nil
}

func (m Model) reviewCandidates() ([]Row, error) {
	reservedChildren := map[string]bool{}
	if m.deps.store != nil {
		reservations, err := m.deps.store.ListReviewReservations()
		if err != nil {
			return nil, fmt.Errorf("list review reservations: %w", err)
		}
		for _, reservation := range reservations {
			reservedChildren[reservation.ReviewSessionID] = true
		}
	}
	out := make([]Row, 0, len(m.rows))
	for _, row := range m.rows {
		mf := row.Manifest
		if mf.ReviewOfSessionID != "" || reservedChildren[mf.SessionID] || mf.Worktree.Path == "" || mf.Agent.KimchiSessionID == "" {
			continue
		}
		if mf.Agent.Kind != "kimchi" {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (m Model) reviewKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "j", "down":
		if m.reviewIndex < len(m.reviewRows)-1 {
			m.reviewIndex++
		}
		return m, nil
	case "k", "up":
		if m.reviewIndex > 0 {
			m.reviewIndex--
		}
		return m, nil
	case "g", "home":
		m.reviewIndex = 0
		return m, nil
	case "end":
		m.reviewIndex = maxInt(len(m.reviewRows)-1, 0)
		return m, nil
	case "enter":
		return m.submitReview()
	case "esc", "q":
		return m.cancelToModeList()
	}
	return m, nil
}

func (m Model) submitReview() (tea.Model, tea.Cmd) {
	if len(m.reviewRows) == 0 {
		return m, reportNote("no sessions available for review")
	}
	if m.reviewIndex >= len(m.reviewRows) {
		m.reviewIndex = len(m.reviewRows) - 1
	}
	sourceID := m.reviewRows[m.reviewIndex].Manifest.SessionID
	m.mode = modeList
	return m, reviewCmd(m.deps, sourceID)
}

// reviewCmd runs fork, tab creation, and prompt delivery off the update loop.
func reviewCmd(d deps, sourceSessionID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), reviewActionTimeout)
		defer cancel()
		child, err := d.mgr.StartReview(ctx, sourceSessionID)
		if err != nil {
			return reviewDoneMsg{mf: child, err: err}
		}
		if err := d.mgr.PromptReview(ctx, child.SessionID); err != nil {
			return reviewDoneMsg{mf: child, err: fmt.Errorf("review %s opened but Ponytail did not start: %w", child.Slug, err)}
		}
		return reviewDoneMsg{mf: child}
	}
}

func (m Model) renderReview(budget int) string {
	var b strings.Builder
	if len(m.reviewRows) == 0 {
		b.WriteString(m.theme.dim.Render("no sessions have a retained worktree and Kimchi conversation") + "\n")
		return m.theme.detailBox("review session", clipLines(b.String(), maxInt(budget-2, 3)), 56, 0)
	}

	// Keep the selected row in view when the source list exceeds the
	// dialog budget.
	maxRows := maxInt(budget-6, 1)
	if m.reviewIndex < 0 {
		m.reviewIndex = 0
	}
	if m.reviewIndex >= len(m.reviewRows) {
		m.reviewIndex = len(m.reviewRows) - 1
	}
	start := 0
	if m.reviewIndex >= maxRows {
		start = m.reviewIndex - maxRows + 1
	}
	end := start + maxRows
	if end > len(m.reviewRows) {
		end = len(m.reviewRows)
	}
	width := min(maxInt(m.widthC-4, 34), 78)
	for i := start; i < end; i++ {
		mf := m.reviewRows[i].Manifest
		line := fmt.Sprintf("%s/%s  [%s]  %s", mf.Project.Name, mf.Slug, mf.Status.State, mf.Worktree.Branch)
		prefix := "  "
		style := lipglossPlain
		if i == m.reviewIndex {
			prefix = "> "
			style = m.theme.selected
		}
		b.WriteString(style.Render(prefix+truncate(line, width-4)) + "\n")
	}
	b.WriteString("\n" + m.theme.dim.Render(truncate("Source prompts are blocked until the review closes. Direct terminal edits remain possible.", width-4)))
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("review session", content, width, 0)
}
