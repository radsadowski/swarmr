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
	if len(m.visible()) > 0 {
		b.WriteString(m.renderHeader(width))
		b.WriteString("\n")
	}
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

// renderHeader renders the column titles, aligned with the row layout:
// the state glyph cell plus the session name, status, and age columns.
func (m Model) renderHeader(width int) string {
	line := fmt.Sprintf("  %s %s %s",
		pad("SESSION", 24),
		pad("STATUS", 8),
		"AGE",
	)
	return m.theme.dim.Render(pad(truncate(line, width), width))
}

func (m Model) renderRow(row Row, selected bool, width int) string {
	t := m.theme
	mf := row.Manifest
	age := ageOf(mf.Status.LastEventAt, mf.UpdatedAt)
	// The bar spans the full pane width, so the selected row is built
	// from plain text only: inner ANSI (colored glyph, dim age) ends in
	// a reset that would kill the background after the first cell.
	plain := fmt.Sprintf("%s %s %s %s",
		Glyphs[stateGlyph(mf.Status.State)],
		pad(truncate(mf.Slug, 24), 24),
		pad(string(mf.Status.State), 8),
		age,
	)
	plain = pad(truncate(plain, width), width)
	if selected {
		return t.selected.Render(plain)
	}
	line := fmt.Sprintf("%s %s %s %s",
		t.glyph(mf.Status.State),
		pad(truncate(mf.Slug, 24), 24),
		pad(string(mf.Status.State), 8),
		t.dim.Render(age),
	)
	line = pad(truncate(line, width), width)
	if mf.Status.State == manifest.StateDead || !row.Live {
		// Dim the plain text: wrapping ANSI-bearing text in dim gets
		// cancelled by the glyph's reset too.
		return t.dim.Render(plain)
	}
	return line
}

// stateGlyph maps a state to its plain glyph rune, for rows rendered
// without per-cell styling.
func stateGlyph(state manifest.State) manifest.State {
	if _, ok := Glyphs[state]; ok {
		return state
	}
	return manifest.StateUnknown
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
