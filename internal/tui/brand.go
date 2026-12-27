package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"swarmr/internal/manifest"
)

// markRows is the swarmr mark drawn with plain ASCII characters: one hub
// in the middle, six agent dots around it.
//
// The characters are plain ASCII on purpose. A terminal renders any
// Unicode glyph it likes: some fonts have no hexagon, some terminals
// fall back to a box, and a wide glyph breaks the column alignment of
// the rows below. Plain ASCII renders the same in every terminal.
//
// The mark is three rows high and markWidth cells wide.
var markRows = [3][markWidth]string{
	{"*", " ", " ", " ", "*"},
	{" ", "*", "#", "*", " "},
	{"*", " ", " ", " ", "*"},
}

// markWidth is the display width of the mark in cells.
const markWidth = 5

// markHeight is the number of rows the mark occupies.
const markHeight = 3

// brandTitle is the text that sits beside the mark.
const brandTitle = "swarmr · agent sessions"

// brandMark renders the mark: agent dots in the running colour around a
// hub in the planning colour. It reuses the state palette, so the mark
// follows the colours from the config file.
//
// The result has markHeight lines, each markWidth cells wide.
func (t theme) brandMark() string {
	dotColor := t.cfg.Colors[string(manifest.StateRunning)]
	if dotColor == "" {
		dotColor = "39"
	}
	hubColor := t.cfg.Colors[string(manifest.StatePlanning)]
	if hubColor == "" {
		hubColor = "208"
	}
	dot := lipgloss.NewStyle().Foreground(lipgloss.Color(dotColor))
	hub := lipgloss.NewStyle().Foreground(lipgloss.Color(hubColor))

	rows := make([]string, 0, markHeight)
	for _, row := range markRows {
		var b strings.Builder
		for _, ch := range row {
			switch ch {
			case " ":
				b.WriteString(" ")
			case "#":
				b.WriteString(hub.Render("#"))
			default:
				b.WriteString(dot.Render(ch))
			}
		}
		rows = append(rows, b.String())
	}
	return strings.Join(rows, "\n")
}

// brandHeader renders the mark with the title beside it. The title sits
// on the middle row of the mark, so the header block is markHeight rows
// high.
//
// The note is appended to the title. It is empty when the dashboard has
// nothing to report.
func (t theme) brandHeader(title, note string, width int) string {
	mark := strings.Split(t.brandMark(), "\n")

	// The title shares the middle row with the mark.
	mid := markHeight / 2
	mark[mid] += "  " + t.header.Render(title)
	if note != "" {
		mark[mid] += "  " + note
	}

	// Trim the block to the terminal width.
	if width > 0 {
		for i, row := range mark {
			mark[i] = truncate(row, width)
		}
	}
	return strings.Join(mark, "\n")
}
