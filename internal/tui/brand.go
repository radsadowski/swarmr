package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"swarmr/internal/manifest"
)

// markGlyphs is the swarmr mark drawn with terminal characters: a hub in
// the middle, six agent dots around it.
//
// The characters are safe in every common monospace font. The hexagon
// glyphs (U+2B22) are not: Menlo, the default macOS terminal font, has
// no such glyph, so the mark avoids them. The same glyphs the session
// list already uses, so the dashboard keeps one character set.
//
// The mark is one row wide, so it adds no height to the dashboard.
var markGlyphs = []string{"●", "●", "●", "◆", "●", "●", "●"}

// markWidth is the display width of the mark in cells.
const markWidth = 7

// brandMark renders the mark: agent dots in the running colour around a
// hub in the planning colour. It reuses the state palette, so the mark
// follows the colours from the config file.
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

	// Style each run of same-coloured glyphs once, so the header carries
	// two escape sequences instead of seven.
	var b strings.Builder
	mid := len(markGlyphs) / 2
	b.WriteString(dot.Render(strings.Join(markGlyphs[:mid], "")))
	b.WriteString(hub.Render(markGlyphs[mid]))
	b.WriteString(dot.Render(strings.Join(markGlyphs[mid+1:], "")))
	return b.String()
}
