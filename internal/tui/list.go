package tui

import (
	"fmt"
	"strings"
	"time"

	"swarmr/internal/manifest"
)

// renderList renders the project-grouped session list.
func (m Model) renderList(width, height int) string {
	t := m.theme
	var b strings.Builder
	curProject := ""
	for i, row := range m.visible() {
		mf := row.Manifest
		if mf.Project.Name != curProject {
			curProject = mf.Project.Name
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(t.project.Render(truncate(pad(curProject, width), width)))
			b.WriteString("\n")
		}
		b.WriteString(m.renderRow(row, i == m.selectedIndex(), width))
		b.WriteString("\n")
	}
	if len(m.visible()) == 0 {
		b.WriteString(t.dim.Render("no sessions — press n to create one"))
		b.WriteString("\n")
	}
	return clipLines(b.String(), height)
}

func (m Model) renderRow(row Row, selected bool, width int) string {
	t := m.theme
	mf := row.Manifest
	age := ageOf(mf.Status.LastEventAt, mf.UpdatedAt)
	line := fmt.Sprintf("%s %s %s %s",
		t.glyph(mf.Status.State),
		pad(truncate(mf.Slug, 24), 24),
		pad(string(mf.Status.State), 8),
		t.dim.Render(age),
	)
	// k9s-style: the row always spans the full pane width, so the
	// highlight bar covers the whole line, edge to edge.
	line = pad(truncate(line, width), width)
	if selected {
		return t.selected.Render(line)
	}
	if mf.Status.State == manifest.StateDead || !row.Live {
		return t.dim.Render(line)
	}
	return line
}

// ageOf returns a short human age for the last activity.
func ageOf(last, fallbackUpdated time.Time) string {
	ref := last
	if ref.IsZero() {
		ref = fallbackUpdated
	}
	if ref.IsZero() {
		return ""
	}
	d := time.Since(ref)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// clipLines keeps at most height lines.
func clipLines(s string, height int) string {
	lines := strings.Split(s, "\n")
	if height > 0 && len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}
