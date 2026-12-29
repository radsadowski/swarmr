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

// barBg is the background shared by the header status bar and the
// footer options bar, the k9s/lazygit chrome line color.
const barBg = "236"

// selBg is the accent background of the selected list row.
const selBg = "61"

// pillW is the fixed width of the state badge column so every row
// lines up. "planning" is the longest state name at 8 cells.
const pillW = 9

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
	t.selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color(selBg))
	t.dim = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	t.project = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	t.border = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("238"))
	t.errText = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	return t
}

// lipglossPlain is the no-op style for unselected dialog rows.
var lipglossPlain = lipgloss.NewStyle()

// stateCode returns the configured 256-color code for a state.
func stateCode(t theme, state manifest.State) string {
	if code := t.cfg.Colors[string(state)]; code != "" {
		return code
	}
	return "240"
}

// stateStyle styles a glyph plus state name with the configured color.
func (t theme) stateStyle(state manifest.State) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(stateCode(t, state)))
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

// statePill renders the state as a badge: the state color as the
// background and dark text on top. That stays readable for every
// configured color, unlike colored text on a shared badge background.
// Unknown and empty states normalize to the unknown badge.
func (t theme) statePill(state manifest.State) string {
	if _, ok := Glyphs[state]; !ok {
		state = manifest.StateUnknown
	}
	return lipgloss.NewStyle().
		Background(lipgloss.Color(stateCode(t, state))).
		Foreground(lipgloss.Color("234")).
		Render(pad(string(state), pillW))
}

// Bar styles: the header and footer chrome line. Segments must each
// carry the bar background themselves — a wrapping style cannot paint
// across inner ANSI resets.
func (t theme) barBase() lipgloss.Style  { return lipgloss.NewStyle().Background(lipgloss.Color(barBg)) }
func (t theme) barTitle() lipgloss.Style { return t.barBase().Bold(true).Foreground(lipgloss.Color("15")) }
func (t theme) barDim() lipgloss.Style   { return t.barBase().Foreground(lipgloss.Color("249")) }
func (t theme) barKey() lipgloss.Style   { return t.barBase().Bold(true).Foreground(lipgloss.Color("255")) }
func (t theme) barFilter() lipgloss.Style {
	return t.barBase().Bold(true).Foreground(lipgloss.Color("81"))
}
func (t theme) barErr() lipgloss.Style {
	return t.barBase().Foreground(lipgloss.Color("196"))
}
func (t theme) barNote() lipgloss.Style {
	return t.barBase().Foreground(lipgloss.Color("81"))
}

// chip renders one keybinding hint for the footer options bar: a bold
// key followed by its dimmed label, both on the bar background.
func (t theme) chip(key, label string) string {
	return t.barKey().Render(key) + t.barDim().Render(" "+label)
}

// detailBox wraps content in a titled rounded-border panel of the
// given width. A height of 0 sizes the box to its content; a positive
// height pads it, which the detail pane uses to keep both panels equal.
func (t theme) detailBox(title, content string, width, height int) string {
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("238")).
		Width(width).
		Padding(0, 1)
	if height > 0 {
		style = style.Height(height)
	}
	header := t.header.Render(title) + "\n"
	return style.Render(header + content)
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
