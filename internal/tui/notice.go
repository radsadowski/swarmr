package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// renderNotice renders the transient notice modal: a small centered box
// in the body area. Any key closes it (see handleModeKey).
func (m Model) renderNotice(width, height int) string {
	box := m.theme.detailBox("no pull request", strings.TrimSpace(m.noticeText), 46, 6)
	return lipgloss.Place(width, maxInt(height, 8), lipgloss.Center, lipgloss.Center, box)
}
