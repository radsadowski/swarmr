package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	t.selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("61"))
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
// With accent set, the border and title take the selection color so a
// highlighted session row reads across the full dashboard row.
func (t theme) detailBox(title, content string, width, height int, accent bool) string {
	border := lipgloss.Color("238")
	titleText := t.header.Render(title)
	if accent {
		border = lipgloss.Color("61")
		titleText = lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("61")).
			Render(" " + title + " ")
	}
	style := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		BorderForeground(border).
		Width(width).
		Height(height).
		Padding(0, 1)
	return style.Render(titleText + "\n" + content)
}

// truncate cuts a string to n display cells (ANSI-aware, so styled
// strings never break mid-escape) and appends an ellipsis inside the
// budget.
func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= n {
		return s
	}
	return ansi.Truncate(s, n, "…")
}

// pad pads a string on the right to n display cells, measuring ANSI
// escape codes correctly (len() would count escape bytes and misalign
// every column that follows styled text).
func pad(s string, n int) string {
	w := lipgloss.Width(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}
