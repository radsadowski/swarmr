package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"swarmr/internal/cmdlog"
	"swarmr/internal/manifest"
)

// startConsole opens the console panel: the list of commands that ran
// while the dashboard was open.
func (m Model) startConsole() (tea.Model, tea.Cmd) {
	m.mode = modeConsole
	m.consoleOffset = 0
	return m, nil
}

// consoleEntries returns the recorded commands that the panel shows.
// The quiet filter hides the read-only commands when it is on.
func (m Model) consoleEntries() []cmdlog.Entry {
	entries := m.logs.Entries()
	if !m.consoleQuiet {
		return entries
	}
	out := make([]cmdlog.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Quiet {
			continue
		}
		out = append(out, e)
	}
	return out
}

// consoleStatus renders the status of a command: the exit state, or
// the running marker while the command runs.
func (m Model) consoleStatus(e cmdlog.Entry) (string, lipgloss.Style) {
	switch {
	case e.Running:
		return "run", m.theme.stateStyle(manifest.StateRunning)
	case e.ExitCode != 0:
		return "err", m.theme.errText
	default:
		return "ok", m.theme.stateStyle(manifest.StateRunning)
	}
}

// consoleWidth returns the width that the panel gives to a command
// line. The panel box takes 2 cells for its border and 2 for its
// padding.
func (m Model) consoleWidth() int {
	return maxInt(m.widthC-4, 20)
}

// shortDir shortens a working directory to its last two parts. A full
// path takes the whole line and hides the command.
func (m Model) shortDir(dir string) string {
	parts := strings.Split(strings.TrimSuffix(dir, "/"), "/")
	if len(parts) <= 2 {
		return dir
	}
	return ".../" + strings.Join(parts[len(parts)-2:], "/")
}

// consoleLines renders the recorded commands as display lines. A
// failed command takes two lines: the command line and the error
// message.
//
// Each command occupies exactly one display row. The command line is
// cut to the panel width, so a long command does not wrap. A wrapped
// line would take two rows and break the scroll math.
//
// The scroll math uses the length of this slice, so the count must
// match what the panel draws.
func (m Model) consoleLines(entries []cmdlog.Entry, width int) []string {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		t := m.theme
		status, statusStyle := m.consoleStatus(e)
		cmd := e.Command()
		if cmd == "" {
			cmd = "(no command)"
		}
		// The working directory is only useful when the command line
		// does not already carry it. The `git -C <dir>` form does.
		// The directory is shortened in both cases, because a full
		// path takes the whole line and hides the command.
		if e.Dir != "" {
			cmd = strings.ReplaceAll(cmd, e.Dir, m.shortDir(e.Dir))
			if !strings.Contains(cmd, m.shortDir(e.Dir)) {
				cmd = m.shortDir(e.Dir) + " " + cmd
			}
		}
		// The prefix is the time, the status, and the gap. The panel
		// box takes 2 cells for its border and 2 for its padding.
		const prefixWidth = 8 + 1 + 3 + 1 + 2 + 4
		cmd = truncate(cmd, maxInt(width-prefixWidth, 8))
		body := cmd
		if e.Running {
			body = t.dim.Render(body)
		}
		line := t.dim.Render(e.At.Format("15:04:05")) + " " +
			statusStyle.Render(pad(status, 3)) + " " +
			t.dim.Render("  ") + body
		lines = append(lines, line)
		if e.Err != "" {
			lines = append(lines, t.errText.Render("      "+truncate(e.Err, maxInt(width-6, 10))))
		}
	}
	return lines
}

// consoleHeight returns the number of lines the panel can show.
func (m Model) consoleHeight() int {
	return maxInt(m.heightC-6, 3)
}

// consoleScroll moves the viewport. A positive delta moves down
// toward the newest command. The offset counts the lines that are
// hidden from the bottom, so moving down lowers the offset.
func (m Model) consoleScroll(delta int) (tea.Model, tea.Cmd) {
	lines := m.consoleLines(m.consoleEntries(), m.consoleWidth())
	m.consoleOffset -= delta
	if m.consoleOffset < 0 {
		m.consoleOffset = 0
	}
	if max := maxInt(len(lines)-m.consoleHeight(), 0); m.consoleOffset > max {
		m.consoleOffset = max
	}
	return m, nil
}

// consoleClear drops the recorded commands.
func (m Model) consoleClear() (tea.Model, tea.Cmd) {
	if m.logs != nil {
		m.logs.Reset()
	}
	m.consoleOffset = 0
	return m, nil
}

// consoleTop scrolls to the first recorded command.
func (m Model) consoleTop() (tea.Model, tea.Cmd) {
	lines := m.consoleLines(m.consoleEntries(), m.consoleWidth())
	m.consoleOffset = maxInt(len(lines)-m.consoleHeight(), 0)
	return m, nil
}

// consoleBottom scrolls to the newest command.
func (m Model) consoleBottom() (tea.Model, tea.Cmd) {
	m.consoleOffset = 0
	return m, nil
}

// renderConsole renders the console panel: one line per recorded
// command, with the status, the command line, and the error message of
// a failed command.
//
// The entries are read at render time. The dashboard refreshes every
// second, so a command that starts after the panel opened appears
// within one second.
func (m Model) renderConsole(height int) string {
	width := m.consoleWidth()
	entries := m.consoleEntries()
	if len(entries) == 0 {
		box := m.theme.detailBox("console", m.theme.dim.Render("no commands recorded yet"), maxInt(m.widthC-4, 10), height)
		return box
	}

	lines := m.consoleLines(entries, width)
	body := maxInt(height-2, 3)
	end := len(lines) - m.consoleOffset
	if end < 0 {
		end = 0
	}
	start := end - body
	if start < 0 {
		start = 0
	}

	var b strings.Builder
	for _, l := range lines[start:end] {
		b.WriteString(l + "\n")
	}

	title := fmt.Sprintf("console · %d commands", len(entries))
	if m.consoleQuiet {
		title += " · noisy hidden"
	}
	return m.theme.detailBox(title, strings.TrimRight(b.String(), "\n"), maxInt(m.widthC-4, 10), height)
}
