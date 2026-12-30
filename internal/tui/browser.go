package tui

import (
	"bytes"
	"os/exec"
	"runtime"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/cmdlog"
)

// openBrowser opens url in the default web browser. Zellij ties swarmr
// to unix-like systems, so the choice is macOS open vs xdg-open.
func openBrowser(url string) error {
	var name string
	if runtime.GOOS == "darwin" {
		name = "open"
	} else {
		name = "xdg-open"
	}
	cmd := exec.Command(name, url)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	done := cmdlog.Default().Begin(cmd, "")
	err := cmd.Run()
	done(cmdlog.ResultFrom(err, "", errb.String()))
	return err
}

// openPRLink opens the selected session's remote PR link in the web
// browser. Without a known link it opens the notice modal saying so;
// the key is always safe to press.
func (m Model) openPRLink() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, reportNote("nothing selected")
	}
	link := m.prLinks[row.Manifest.SessionID].url
	if link == "" {
		m.mode = modeNotice
		m.noticeText = row.Manifest.Slug + " has no open pull request on the remote.\n\n" +
			"the pr field appears in the session details once the agent opens one."
		return m, nil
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
