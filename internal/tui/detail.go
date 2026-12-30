package tui

import (
	"fmt"
	"strings"
	"time"

	"swarmr/internal/manifest"
)

// renderDetail renders the right-hand detail panel for the selected row.
func (m Model) renderDetail(width, height int) string {
	var b strings.Builder
	row, ok := m.selectedRow()
	if !ok {
		b.WriteString(m.theme.dim.Render("no session selected"))
		return m.theme.detailBox("session", b.String(), width, height)
	}
	mf := row.Manifest

	state := m.theme.stateLabel(mf.Status.State)
	if mf.Status.Reason != "" {
		state += " " + m.theme.dim.Render("· "+mf.Status.Reason)
	}
	b.WriteString(state + "\n")
	if mf.Description != "" {
		b.WriteString(m.theme.dim.Render(truncate(mf.Description, maxInt(width-6, 10))) + "\n")
	}
	b.WriteString("\n")

	// Inner text area = box Width - 2 padding; the label column is 10
	// cells, so values get the rest with one cell of slack.
	field := func(label, value string) {
		b.WriteString(m.theme.dim.Render(pad(label+":", 10)) + truncate(value, maxInt(width-15, 8)) + "\n")
	}
	field("project", mf.Project.Name)
	field("branch", mf.Worktree.Branch)
	// Attach-mode sessions record no base: the branch pre-existed.
	if mf.Worktree.Base != "" {
		field("base", mf.Worktree.Base)
	}
	// The session this one branched from, when it is a branch child.
	if mf.BranchedFromSessionID != "" {
		value := mf.BranchedFromSessionID
		if src, ok := m.rowByID(mf.BranchedFromSessionID); ok {
			value = src.Manifest.Slug + " (" + src.Manifest.Worktree.Branch + ")"
		}
		field("branched from", value)
	}
	// The remote PR link shows once one is known for the session
	// branch: discovered through gh or seeded from the manifest cache.
	if link := m.prLinks[mf.SessionID].url; link != "" {
		field("pr", link)
	}
	field("worktree", mf.Worktree.Path)
	field("agent", mf.Agent.Kind+" ("+mf.Agent.Cmd+")")
	field("zellij", zellijDesc(mf))
	field("live", boolLabel(row.Live))
	field("activity", ageOf(mf.Status.LastEventAt, mf.UpdatedAt)+" ago")
	if !mf.Status.LastEventAt.IsZero() {
		field("event at", mf.Status.LastEventAt.Format(time.Kitchen))
	}

	meta := b.String()
	b.Reset()
	b.WriteString(meta)
	b.WriteString("\n")
	b.WriteString(m.theme.header.Render("output") + "\n")
	b.WriteString(m.previewBlock(row, width, previewLines(strings.Count(meta, "\n"), height)))

	return m.theme.detailBox("session · "+mf.Slug, b.String(), width, height)
}

func zellijDesc(mf manifest.Manifest) string {
	parts := []string{}
	if mf.Zellij.Session != "" {
		parts = append(parts, "session "+mf.Zellij.Session)
	}
	if mf.Zellij.TabID != 0 {
		parts = append(parts, fmt.Sprintf("tab %d", mf.Zellij.TabID))
	}
	if mf.Zellij.PaneID != "" {
		parts = append(parts, mf.Zellij.PaneID)
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " · ")
}

func boolLabel(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
