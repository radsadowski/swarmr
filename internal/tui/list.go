package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"swarmr/internal/manifest"
)

// List column layout: glyph, slug, state pill, age. The slug column
// takes whatever width is left, so the row fills the panel instead of
// truncating at a fixed 24 cells.
const (
	rowChrome = 2 + 1 + pillW + 1 + 4 // glyph+gap, gap, pill, gap, age
	ageW      = 4
)

// slugWidth returns the slug column width for a panel content width.
func slugWidth(width int) int {
	return maxInt(width-rowChrome, 8)
}

// renderList renders the project-grouped session list inside a window
// that follows the selection: the cursor is kept near the middle of
// the view, so it never scrolls below the fold.
func (m Model) renderList(width, height int) string {
	t := m.theme
	var b strings.Builder
	b.WriteString(m.renderHeader(width))
	b.WriteString("\n")

	vis := m.visible()
	if len(vis) == 0 {
		b.WriteString(t.dim.Render("no sessions — press n to create one"))
		return b.String()
	}

	// Entries are the display lines: group headers, group separators,
	// and session rows, each tagged with its row index (-1 for chrome).
	type entry struct {
		text string
		row  int
	}
	entries := make([]entry, 0, len(vis)*2)
	curProject := ""
	for i, row := range vis {
		if name := row.Manifest.Project.Name; name != curProject {
			curProject = name
			if i > 0 {
				entries = append(entries, entry{"", -1})
			}
			entries = append(entries, entry{t.project.Render(pad(truncate(curProject, width), width)), -1})
		}
		entries = append(entries, entry{m.renderRow(row, i == m.selectedIndex(), width), i})
	}

	// Window: center on the selected entry, clamped to the list bounds.
	rows := maxInt(height-1, 1) // one line is the column header
	selEntry := 0
	for i, e := range entries {
		if e.row >= 0 {
			selEntry = i
			break
		}
	}
	sel := m.selectedIndex()
	for i, e := range entries {
		if e.row == sel {
			selEntry = i
			break
		}
	}
	first := selEntry - rows/2
	if first+rows > len(entries) {
		first = maxInt(len(entries)-rows, 0)
	}
	if first < 0 {
		first = 0
	}
	last := min(first+rows, len(entries))
	for _, e := range entries[first:last] {
		b.WriteString(e.text)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// renderHeader renders the column titles, aligned with the row layout:
// the state glyph cell plus the session name, status, and age columns.
func (m Model) renderHeader(width int) string {
	line := "  " + pad("SESSION", slugWidth(width)) + " " + pad("STATUS", pillW) + " " + pad("AGE", ageW)
	return m.theme.dim.Render(pad(truncate(line, width), width))
}

// renderRow renders one session row. Every cell is a separately
// styled span that carries the selection background itself, so the
// colored glyph and state pill survive inside the selection bar and
// the bar still covers the full width.
func (m Model) renderRow(row Row, selected bool, width int) string {
	t := m.theme
	mf := row.Manifest
	st := mf.Status.State
	age := ageOf(mf.Status.LastEventAt, mf.UpdatedAt)
	slugW := slugWidth(width)

	var glyphStyle, slugStyle, ageStyle lipgloss.Style
	switch {
	case selected:
		glyphStyle = lipgloss.NewStyle().Background(lipgloss.Color(selBg)).
			Foreground(lipgloss.Color(stateCode(t, st))).Bold(true)
		slugStyle = lipgloss.NewStyle().Background(lipgloss.Color(selBg)).
			Foreground(lipgloss.Color("15")).Bold(true)
		ageStyle = lipgloss.NewStyle().Background(lipgloss.Color(selBg)).
			Foreground(lipgloss.Color("15"))
	case st == manifest.StateDead || !row.Live:
		glyphStyle = t.dim
		slugStyle = t.dim
		ageStyle = t.dim
	default:
		glyphStyle = t.stateStyle(st)
		slugStyle = lipglossPlain
		ageStyle = t.dim
	}

	g := Glyphs[st]
	if g == "" {
		g = Glyphs[manifest.StateUnknown]
	}

	// A fork of another session carries the fork glyph after its name.
	// The slug gives up two cells first, so the glyph stays visible even
	// at the truncation limit.
	slugText := truncate(mf.Slug, maxInt(slugW-2, 1))
	if mf.BranchedFromSessionID != "" {
		slugText += " ⎇"
	}
	slug := pad(slugText, slugW)
	line := glyphStyle.Render(g+" ") +
		renderMatch(slug, m.filter, slugStyle) + slugStyle.Render(" ") +
		t.statePill(st) +
		ageStyle.Render(" "+pad(age, ageW))
	if fill := width - lipgloss.Width(line); fill > 0 {
		padStyle := lipglossPlain
		if selected {
			padStyle = lipgloss.NewStyle().Background(lipgloss.Color(selBg))
		}
		line += padStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// renderMatch renders a slug column value, emphasizing the part that
// matches the active filter. The match style builds on the base style,
// so the underline stays visible inside the selection bar too.
func renderMatch(s, filter string, base lipgloss.Style) string {
	if filter == "" {
		return base.Render(s)
	}
	i := indexOfFold(s, filter)
	if i < 0 {
		return base.Render(s)
	}
	match := base.Underline(true).Bold(true)
	return base.Render(s[:i]) + match.Render(s[i:i+len(filter)]) + base.Render(s[i+len(filter):])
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
