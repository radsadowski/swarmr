package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/gc"
)

// gcLogEntry is one finished removal shown in the gc result log.
type gcLogEntry struct {
	label string
	err   error
}

// gcProgressMsg reports the removal result of one gc item.
type gcProgressMsg struct {
	item gc.Item
	err  error
}

// gcTickMsg advances the removal spinner.
type gcTickMsg time.Time

// Spinner frames and timing for the removal loader.
var gcSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const (
	gcTickEvery    = 100 * time.Millisecond
	gcBoxWidth     = 56
	gcContentWidth = gcBoxWidth - 4 // border and padding take four cells
)

func gcTickCmd() tea.Cmd {
	return tea.Tick(gcTickEvery, func(t time.Time) tea.Msg { return gcTickMsg(t) })
}

// gcRemoveCmd removes one item and reports the result.
func gcRemoveCmd(d deps, item gc.Item) tea.Cmd {
	return func() tea.Msg {
		return gcProgressMsg{item: item, err: gc.Remove(d.store, item)}
	}
}

// gcItemKey identifies a gc item across list rebuilds.
func gcItemKey(it gc.Item) string {
	if it.Kind == gc.ManifestKind {
		return "manifest:" + it.ProjectKey + "/" + it.SessionID
	}
	return "worktree:" + it.Path
}

// resetGC clears the marks and the removal pass state.
func (m *Model) resetGC() {
	m.gcMarked = nil
	m.gcBusy = false
	m.gcQueue = nil
	m.gcCurrent = gc.Item{}
	m.gcTotal = 0
	m.gcDone = 0
	m.gcFrame = 0
	m.gcLog = nil
	m.gcSummary = ""
	m.gcSummaryErr = false
}

// gcFinished reports that the removal pass ended and the modal shows
// the result log until the user closes it.
func (m Model) gcFinished() bool {
	return !m.gcBusy && (len(m.gcLog) > 0 || m.gcSummary != "")
}

// startGC collects stale manifests and orphaned worktrees.
func (m Model) startGC() (tea.Model, tea.Cmd) {
	d := m.deps
	m.mode = modeGC
	m.gcIndex = 0
	m.resetGC()
	m.gcMarked = map[string]bool{}
	items, err := gc.Collect(d.store, d.mgr, d.cfg)
	if err != nil {
		return m, reportErr(err)
	}
	m.gcItems = items
	if len(items) == 0 {
		m.mode = modeList
		return m, reportNote("nothing to clean")
	}
	return m, nil
}

// gcMove moves the gc cursor.
func (m Model) gcMove(delta int) (tea.Model, tea.Cmd) {
	m.gcIndex += delta
	if m.gcIndex < 0 {
		m.gcIndex = 0
	}
	if m.gcIndex >= len(m.gcItems) {
		m.gcIndex = len(m.gcItems) - 1
	}
	return m, nil
}

// gcToggle marks or unmarks the item under the cursor.
func (m Model) gcToggle() (tea.Model, tea.Cmd) {
	if m.gcIndex < 0 || m.gcIndex >= len(m.gcItems) {
		return m, nil
	}
	if m.gcMarked == nil {
		m.gcMarked = map[string]bool{}
	}
	key := gcItemKey(m.gcItems[m.gcIndex])
	if m.gcMarked[key] {
		delete(m.gcMarked, key)
	} else {
		m.gcMarked[key] = true
	}
	return m, nil
}

// gcToggleAll marks every item. When every item is already marked, it
// clears the marks instead.
func (m Model) gcToggleAll() (tea.Model, tea.Cmd) {
	if m.gcMarked == nil {
		m.gcMarked = map[string]bool{}
	}
	all := len(m.gcItems) > 0
	for _, it := range m.gcItems {
		if !m.gcMarked[gcItemKey(it)] {
			all = false
			break
		}
	}
	m.gcMarked = map[string]bool{}
	if !all {
		for _, it := range m.gcItems {
			m.gcMarked[gcItemKey(it)] = true
		}
	}
	return m, nil
}

// gcMarkedItems returns the marked items in list order.
func (m Model) gcMarkedItems() []gc.Item {
	var out []gc.Item
	for _, it := range m.gcItems {
		if m.gcMarked[gcItemKey(it)] {
			out = append(out, it)
		}
	}
	return out
}

// closeGC leaves the gc view. A running pass keeps its state until the
// last item lands, so closing the modal never stops the removal.
func (m Model) closeGC() (tea.Model, tea.Cmd) {
	m.mode = modeList
	if !m.gcBusy {
		m.resetGC()
	}
	return m, refreshCmd(m.deps)
}

// confirmGC starts the removal pass for the marked items, or for the
// item under the cursor when none are marked. This enter press is the
// confirmation; nothing else is removed. Items are removed one at a
// time, so the log shows each result as it lands and a refusal on one
// item does not stop the rest.
func (m Model) confirmGC() (tea.Model, tea.Cmd) {
	if m.gcBusy {
		return m, nil
	}
	items := m.gcMarkedItems()
	if len(items) == 0 {
		if m.gcIndex >= len(m.gcItems) {
			return m.cancelToModeList()
		}
		items = []gc.Item{m.gcItems[m.gcIndex]}
	}
	m.gcMarked = nil
	m.gcBusy = true
	m.gcLog = nil
	m.gcSummary = ""
	m.gcSummaryErr = false
	m.gcTotal = len(items)
	m.gcDone = 0
	m.gcFrame = 0
	m.gcCurrent = items[0]
	m.gcQueue = items[1:]
	return m, tea.Batch(gcRemoveCmd(m.deps, items[0]), gcTickCmd())
}

// dropGCItem removes the item with the given key from the gc list.
func dropGCItem(items []gc.Item, item gc.Item) []gc.Item {
	key := gcItemKey(item)
	out := items[:0]
	for _, it := range items {
		if gcItemKey(it) != key {
			out = append(out, it)
		}
	}
	return out
}

// handleGCProgress records one removed item and starts the next one.
// The last item ends the pass: the gc list is collected again and the
// session list refreshes.
func (m Model) handleGCProgress(msg gcProgressMsg) (tea.Model, tea.Cmd) {
	if !m.gcBusy {
		return m, nil
	}
	m.gcLog = append(m.gcLog, gcLogEntry{label: msg.item.Label, err: msg.err})
	m.gcDone++
	if msg.err == nil {
		// The item is gone: drop it from the list at once.
		m.gcItems = dropGCItem(m.gcItems, msg.item)
		if m.gcIndex >= len(m.gcItems) {
			m.gcIndex = maxInt(len(m.gcItems)-1, 0)
		}
	}
	if len(m.gcQueue) > 0 {
		m.gcCurrent = m.gcQueue[0]
		m.gcQueue = m.gcQueue[1:]
		return m, gcRemoveCmd(m.deps, m.gcCurrent)
	}
	failed := 0
	for _, e := range m.gcLog {
		if e.err != nil {
			failed++
		}
	}
	removed := len(m.gcLog) - failed
	switch {
	case failed == 0 && removed == 1:
		m.gcSummary = "removed 1 item"
	case failed == 0:
		m.gcSummary = fmt.Sprintf("removed %d items", removed)
	default:
		m.gcSummary = fmt.Sprintf("removed %d of %d · %d failed", removed, len(m.gcLog), failed)
	}
	m.gcSummaryErr = failed > 0
	m.gcBusy = false
	m.gcCurrent = gc.Item{}
	// Collect again: remaining items, plus any worktree the removed
	// manifests leave behind.
	if items, err := gc.Collect(m.deps.store, m.deps.mgr, m.deps.cfg); err == nil {
		m.gcItems = items
		if m.gcIndex >= len(items) {
			m.gcIndex = maxInt(len(items)-1, 0)
		}
	}
	if m.mode != modeGC {
		// The modal closed while the pass ran; report on the toast.
		if m.gcSummaryErr {
			m.err = errStr(m.gcSummary)
			m.errAt = time.Now()
		} else {
			m.note = m.gcSummary
			m.noteAt = time.Now()
		}
		m.resetGC()
	}
	return m, refreshCmd(m.deps)
}

// gcWrap word-wraps s to the box width. Long words without a break
// point are cut, so no line ever crosses the border.
func gcWrap(s string, width int) []string {
	var out []string
	for _, line := range strings.Split(ansi.Wordwrap(s, width, ""), "\n") {
		out = append(out, truncate(line, width))
	}
	return out
}

// renderGC renders the gc item list as a compact floating box, with
// the removal loader and the per-item result log while a pass runs.
func (m Model) renderGC(budget int) string {
	var b strings.Builder
	for i, item := range m.gcItems {
		prefix := "  "
		style := lipglossPlain
		if i == m.gcIndex {
			prefix = "> "
			style = m.theme.selected
		}
		mark := "[ ] "
		if m.gcMarked[gcItemKey(item)] {
			mark = "[x] "
		}
		b.WriteString(style.Render(prefix+mark+item.Label) + "\n")
	}

	switch {
	case m.gcBusy:
		frame := gcSpinnerFrames[m.gcFrame%len(gcSpinnerFrames)]
		line := fmt.Sprintf("%s removing %d/%d · %s", frame, m.gcDone+1, m.gcTotal, m.gcCurrent.Label)
		b.WriteString("\n" + m.theme.dim.Render(truncate(line, gcContentWidth)) + "\n")
	case m.gcFinished():
		b.WriteString("\n")
	default:
		hint := "space marks items · a marks all · Enter removes marked items or the cursor item"
		if n := len(m.gcMarkedItems()); n > 0 {
			hint = fmt.Sprintf("Enter removes the %d marked items · space unmarks · a clears or marks all", n)
		}
		b.WriteString("\n" + m.theme.dim.Render(hint) + "\n")
	}

	for _, e := range m.gcLog {
		if e.err != nil {
			// Errors wrap to the box width so the message stays
			// readable instead of cutting off at the border.
			for _, l := range gcWrap("✗ "+e.label, gcContentWidth) {
				b.WriteString(m.theme.errText.Render(l) + "\n")
			}
			for _, l := range gcWrap("  "+e.err.Error(), gcContentWidth) {
				b.WriteString(m.theme.errText.Render(l) + "\n")
			}
		} else {
			b.WriteString(truncate("✓ "+e.label, gcContentWidth) + "\n")
		}
	}
	if m.gcSummary != "" {
		line := "✓ " + m.gcSummary
		if m.gcSummaryErr {
			line = "✗ " + m.gcSummary
			b.WriteString(m.theme.errText.Render(line) + "\n")
		} else {
			b.WriteString(m.theme.dim.Render(line) + "\n")
		}
	}
	if m.gcFinished() {
		b.WriteString(m.theme.dim.Render("esc closes") + "\n")
	}
	content := clipLines(b.String(), maxInt(budget-2, 3))
	return m.theme.detailBox("gc — stale manifests, orphaned worktrees", content, gcBoxWidth, 0)
}
