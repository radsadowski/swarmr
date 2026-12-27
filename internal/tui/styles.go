package tui

import (
	"fmt"

	"charm.land/lipgloss/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
)

// Glyphs render the herdr-like state dot per status state.
var Glyphs = map[manifest.State]string{
	manifest.StatePlanning: "◆",
	manifest.StateRunning:  "●",
	manifest.StateTesting:  "▲",
	manifest.StateWaiting:  "○",
	manifest.StateError:    "✗",
	manifest.StateIdle:     "·",
	manifest.StateDead:     "×",
	manifest.StateUnknown:  "?",
}

// theme holds the styles derived from user config colors.
type theme struct {
	cfg      config.Config
	header   lipgloss.Style
	selected lipgloss.Style
	dim      lipgloss.Style
	project  lipgloss.Style
	border   lipgloss.Style
	errText  lipgloss.Style
}

func newTheme(cfg config.Config) theme {
	t := theme{cfg: cfg}
	t.header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	t.selected = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("236"))
	t.dim = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	t.project = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	t.border = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("238"))
	t.errText = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	return t
}

// lipglossPlain is the no-op style for unselected dialog rows.
var lipglossPlain = lipgloss.NewStyle()

// stateStyle styles a glyph plus state name with the configured color.
func (t theme) stateStyle(state manifest.State) lipgloss.Style {
	code := t.cfg.Colors[string(state)]
	if code == "" {
		code = "240"
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(code))
}

// glyph returns the colored state glyph for a row.
func (t theme) glyph(state manifest.State) string {
	g, ok := Glyphs[state]
	if !ok {
		g = Glyphs[manifest.StateUnknown]
	}
	return t.stateStyle(state).Render(g)
}

// stateLabel renders "● running" in the state color.
func (t theme) stateLabel(state manifest.State) string {
	g, ok := Glyphs[state]
	if !ok {
		g = Glyphs[manifest.StateUnknown]
	}
	return t.stateStyle(state).Render(g + " " + string(state))
}

// detailBox wraps content in a titled border box of the given width.
func (t theme) detailBox(title, content string, width, height int) string {
	style := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("238")).
		Width(width).
		Height(height).
		Padding(0, 1)
	header := t.header.Render(title) + "\n"
	return style.Render(header + content)
}

func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 3 {
		return string(runes[:n])
	}
	return string(runes[:n-3]) + "…"
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + fmt.Sprintf("%*s", n-len(s), "")
}
