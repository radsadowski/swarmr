package tui

import (
	"os/exec"
	"runtime"

	tea "charm.land/bubbletea/v2"
)

// openBrowser opens url in the default web browser. Zellij ties swarmr
// to unix-like systems, so the choice is macOS open vs xdg-open.
func openBrowser(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Run()
	}
	return exec.Command("xdg-open", url).Run()
}

// openPRLink opens the selected session's remote PR link in the web
// browser. Without a known link it only reports a note, so the key is
// always safe to press.
func (m Model) openPRLink() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	link := m.prLinks[row.Manifest.SessionID].url
	if link == "" {
		return m, reportNote("no pull request link for " + row.Manifest.Slug + " yet")
	}
	open := m.deps.openURL
	if open == nil {
		return m, reportNote("no browser opener available")
	}
	return m, func() tea.Msg {
		if err := open(link); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{note: "opened " + link}
	}
}
