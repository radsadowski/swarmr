package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// previewMsg carries one output preview snapshot for the detail panel:
// the tail of the selected session's pane screen.
type previewMsg struct {
	sessionID string
	screen    string
	err       error
}

// previewDump fetches one pane snapshot for the target session.
// Read-only: a missing manifest or pane becomes an error or an empty
// message on the preview, never a global dashboard error.
func previewDump(d deps, target string) previewMsg {
	mf, err := findBySessionID(d, target)
	if err != nil {
		return previewMsg{sessionID: target, err: err}
	}
	if mf.Zellij.PaneID == "" {
		return previewMsg{sessionID: target}
	}
	screen, err := d.driver.DumpScreen(mf.Zellij.Session, mf.Zellij.PaneID, false)
	if err != nil {
		return previewMsg{sessionID: target, err: err}
	}
	return previewMsg{sessionID: target, screen: screen}
}

// previewFetchCmd returns the command that refreshes the output preview
// for the selected session, or nil when there is nothing to preview:
// other modes, dead panes, sessions without a pane id. It also resets
// the stored preview when the target changed, so a slow dump for the
// previously selected session is never shown for this one.
func (m *Model) previewFetchCmd() tea.Cmd {
	if m.mode != modeList && m.mode != modeFilter {
		return nil
	}
	row, ok := m.selectedRow()
	if !ok || !row.Live || row.Manifest.Zellij.PaneID == "" {
		return nil
	}
	id := row.Manifest.SessionID
	if m.previewFor != id {
		m.previewFor = id
		m.previewScreen = ""
		m.previewErr = nil
	}
	target := id
	return func() tea.Msg {
		return previewDump(m.deps, target)
	}
}

// previewLines clamps the preview line budget: whatever is left under
// the detail panel height after the metadata, at least 3, at most 12.
func previewLines(metaLines, height int) int {
	n := height - metaLines - 3 // label + blank line + safety margin
	if n > 12 {
		n = 12
	}
	if n < 3 {
		n = 3
	}
	return n
}

// previewBlock renders the preview for the detail panel: the tail of
// the pane dump, or a dim placeholder explaining why there is none.
func (m Model) previewBlock(row Row, width, lines int) string {
	t := m.theme
	mf := row.Manifest
	if !row.Live {
		return t.dim.Render("pane closed")
	}
	if mf.Zellij.PaneID == "" {
		return t.dim.Render("no pane yet")
	}
	if m.previewFor != mf.SessionID {
		return t.dim.Render("(no output yet)")
	}
	if m.previewErr != nil {
		return t.dim.Render(truncate("output unavailable: "+m.previewErr.Error(), maxInt(width-2, 8)))
	}
	if m.previewScreen == "" {
		return t.dim.Render("(no output yet)")
	}
	src := strings.Split(strings.TrimRight(m.previewScreen, "\n"), "\n")
	start := len(src) - lines
	if start < 0 {
		start = 0
	}
	out := make([]string, 0, len(src)-start)
	for _, l := range src[start:] {
		out = append(out, truncate(strings.ReplaceAll(l, "\t", "    "), maxInt(width-2, 8)))
	}
	return strings.Join(out, "\n")
}
