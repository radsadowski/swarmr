package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/x/ansi"
)

// handleKey applies a key press in list mode. It is separate from
// Update so tests can drive it without constructing tea.KeyPressMsg.
func (m Model) handleKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "j", "down":
		m.selectAt(m.selectedIndex() + 1)
		return m, nil
	case "k", "up":
		m.selectAt(m.selectedIndex() - 1)
		return m, nil
	case "g", "home":
		m.selectAt(0)
		return m, nil
	case "end":
		m.selectAt(len(m.visible()) - 1)
		return m, nil
	case "enter":
		row, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		return m, focusCmd(m.deps, row)
	case "n":
		return m.startCreate()
	case "s":
		return m.startPrompt()
	case "x":
		return m.startKill()
	case "i":
		return m.startInspect()
	case "G":
		return m.startGC()
	case "/":
		m.mode = modeFilter
		m.filterInput.SetValue(m.filter)
		cmd := m.filterInput.Focus()
		return m, cmd
	case "?":
		m.mode = modeHelp
		return m, nil
	case "q", "esc":
		return m, tea.Quit
	}
	return m, nil
}

func focusCmd(d deps, row Row) tea.Cmd {
	return func() tea.Msg {
		mf := row.Manifest
		if mf.Zellij.TabID == 0 && mf.Zellij.PaneID == "" {
			return errMsg{err: errStr("session has no zellij tab yet")}
		}
		if err := d.driver.GoToTab(mf.Zellij.Session, mf.Zellij.TabID); err != nil {
			return errMsg{err: err}
		}
		return nil
	}
}

func errStr(s string) error { return strErr(s) }

// joinOverlay places the right panel over the tail of full-width left
// lines. The left column may carry a full-row highlight bar; the box
// is spliced in at the given cell offset with an ANSI-aware cut, so
// the bar stays visible in the gap and the box edges stay aligned.
func joinOverlay(left, right string, offset int) string {
	if offset <= 0 {
		return left
	}
	ls, rs := strings.Split(left, "\n"), strings.Split(right, "\n")
	height := len(ls)
	if len(rs) > height {
		height = len(rs)
	}
	var b strings.Builder
	for i := 0; i < height; i++ {
		var l, r string
		if i < len(ls) {
			l = ansi.Truncate(pad(ls[i], offset), offset, "")
		} else {
			l = strings.Repeat(" ", offset)
		}
		if i < len(rs) {
			r = rs[i]
		}
		b.WriteString(l)
		b.WriteString(r)
		b.WriteString("\n")
	}
	return b.String()
}
