package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/cmdlog"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

// createStepOrder lists the create steps in the order the manager
// reports them.
var createStepOrder = []session.Step{
	session.StepWorkspace,
	session.StepZellij,
	session.StepKimchi,
}

// createProgressMsg reports the create step that just started.
type createProgressMsg struct{ step session.Step }

// createCmd runs the session manager off the update loop. The manager
// reports each step on ch, so the progress modal follows the work as
// it happens. The channel closes when the create attempt ends.
func createCmd(d deps, o session.CreateOpts, ch chan session.Step) tea.Cmd {
	o.Progress = func(step session.Step) {
		select {
		case ch <- step:
		default:
		}
	}
	return func() tea.Msg {
		mf, err := d.mgr.Create(o)
		close(ch)
		return createDoneMsg{mf: mf, err: err}
	}
}

// waitForCreateStep reads the next create step from the progress
// channel. The Update handler re-arms it on every message.
func waitForCreateStep(ch <-chan session.Step) tea.Cmd {
	return func() tea.Msg {
		step, ok := <-ch
		if !ok {
			return nil
		}
		return createProgressMsg{step: step}
	}
}

// createStepLabel is the phrase the progress modal shows for a step.
func createStepLabel(step session.Step) string {
	switch step {
	case session.StepWorkspace:
		return "creating a new workspace"
	case session.StepZellij:
		return "creating a new zellij pane"
	case session.StepKimchi:
		return "creating a new Kimchi session"
	}
	return string(step)
}

// createStepIndex is the position of the reported step. Before the
// manager reports the first step the first row is the running one, and
// a failed create that reported no step marks none of the rows.
func (m Model) createStepIndex() int {
	if m.createStep == "" {
		if m.createErr != nil {
			return -1
		}
		return 0
	}
	for i, step := range createStepOrder {
		if step == m.createStep {
			return i
		}
	}
	return len(createStepOrder)
}

// createStepRow renders one step row: the status marker and the phrase.
// A step before the reported one is done, the reported one is running,
// or failed when the create returned an error.
func (m Model) createStepRow(i int) string {
	idx := m.createStepIndex()
	label := createStepLabel(createStepOrder[i])
	switch {
	case i < idx:
		return m.theme.stateStyle(manifest.StateRunning).Render("✓ " + label)
	case i == idx && m.createErr != nil:
		return m.theme.errText.Render("✗ " + label)
	case i == idx:
		return m.theme.header.Render("▸ " + label)
	}
	return m.theme.dim.Render("· " + label)
}

// createLogLines returns the commands that ran since the create
// started, rendered as console lines.
func (m Model) createLogLines(width int) []string {
	if m.logs == nil {
		return nil
	}
	entries := m.logs.Entries()
	fresh := make([]cmdlog.Entry, 0, len(entries))
	for _, e := range entries {
		if !e.At.Before(m.createStart) {
			fresh = append(fresh, e)
		}
	}
	return m.consoleLines(fresh, width)
}

// createTitle is the modal title: the slug the create works on.
func (m Model) createTitle() string {
	return "creating " + session.Slug(m.createInput.Value())
}

// renderCreating renders the create progress modal: the three steps
// with their status, and the commands the create recorded so far. A
// failed create keeps the modal open with the error until a key closes
// it. The budget is the body height the modal must fit in.
func (m Model) renderCreating(budget int) string {
	width := maxInt(m.widthC*2/3, 60)
	var b strings.Builder
	for i := range createStepOrder {
		b.WriteString(m.createStepRow(i) + "\n")
	}
	if m.createErr != nil {
		b.WriteString("\n" + m.theme.errText.Render(truncate(m.createErr.Error(), width-8)) + "\n")
		b.WriteString(m.theme.dim.Render("any key closes"))
		return m.theme.detailBox(m.createTitle(), b.String(), width, 0)
	}
	lines := m.createLogLines(width)
	if len(lines) == 0 {
		b.WriteString("\n" + m.theme.dim.Render("…"))
	} else {
		// The box adds a title row and the border pads it by two rows;
		// the steps and the gap take four rows.
		if room := maxInt(budget-7, 1); len(lines) > room {
			lines = lines[len(lines)-room:]
		}
		b.WriteString("\n" + strings.Join(lines, "\n"))
	}
	return m.theme.detailBox(m.createTitle(), b.String(), width, 0)
}
