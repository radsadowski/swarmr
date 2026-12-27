package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

func TestPadANSIAware(t *testing.T) {
	styled := "\x1b[38;5;39m●\x1b[0m" // 1 display cell, 13 bytes
	got := pad(styled, 10)
	if w := lipgloss.Width(got); w != 10 {
		t.Errorf("pad(styled, 10) width = %d, want 10 (bytes=%d)", w, len(got))
	}
	if got := pad("abc", 3); lipgloss.Width(got) != 3 {
		t.Errorf("pad(abc, 3) = %q", got)
	}
	if got := pad("toolong", 3); lipgloss.Width(got) != 7 {
		t.Errorf("pad must not truncate, got %q", got)
	}
}

func TestTruncateANSIAware(t *testing.T) {
	styled := "\x1b[38;5;39mbranch-name-here\x1b[0m"
	got := truncate(styled, 8)
	if w := lipgloss.Width(got); w > 8 {
		t.Errorf("truncate width = %d, want <= 8", w)
	}
	// The escape sequence must survive intact so the color still renders.
	if !strings.Contains(got, "\x1b[38;5;39m") {
		t.Errorf("truncate broke the ANSI sequence: %q", got)
	}
	if got := truncate("plain", 10); got != "plain" {
		t.Errorf("short string must pass through: %q", got)
	}
	if got := truncate("anything", 0); got != "" {
		t.Errorf("zero width must empty: %q", got)
	}
}

func TestBodyAlignment(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{"z": {
		pane(1, "z", 1, false), pane(2, "z", 2, false),
	}}}
	a := row("s1", "alpha", "a-very-long-session-slug-for-width", "z", "terminal_1", 1)
	b := row("s2", "beta", "b", "z", "terminal_2", 2)
	a.Worktree.Branch = "swarmr/a-very-long-branch-name-pushed-lately"
	a.Description = "a fairly long description line that could push the box"
	for _, mf := range []*manifest.Manifest{&a, &b} {
		store.Save(mf)
	}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)
	m.widthC, m.heightC = 100, 30

	dw := m.detailWidth()
	offset := m.widthC - dw
	list := m.renderList(m.widthC, 20)
	detail := m.renderDetail(dw, 20)
	body := joinOverlay(list, detail, offset)

	// Every line spans the full terminal: list rows are full-width, the
	// box is overlaid on the tail, so nothing wraps or ragged-ends.
	for i, line := range strings.Split(body, "\n") {
		if line == "" {
			continue // trailing newline artifact
		}
		if w := lipgloss.Width(line); w != m.widthC {
			t.Errorf("line %d is %d cells, want full %d", i, w, m.widthC)
		}
	}
	// The selected row's bar must run through the gap columns: the
	// overlaid region carries the accent background on the selected row
	// (line 0 is the project header, line 1 the selected session).
	lines := strings.Split(body, "\n")
	if !strings.Contains(lines[1], "48;5;61") {
		t.Errorf("selected row must carry the accent background into the overlay: %q", lines[1])
	}
}

func TestSelectedRowFullWidthBar(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{"z": {pane(1, "z", 1, false), pane(2, "z", 2, false)}}}
	a := row("s1", "alpha", "short", "z", "terminal_1", 1)
	b := row("s2", "alpha", "two", "z", "terminal_2", 2)
	for _, mf := range []*manifest.Manifest{&a, &b} {
		store.Save(mf)
	}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)

	width := 40
	list := m.renderList(width, 20)
	for i, line := range strings.Split(list, "\n") {
		if line == "" {
			continue // group separator
		}
		if w := lipgloss.Width(line); w != width {
			t.Errorf("list line %d is %d cells, want full %d: %q", i, w, width, line)
		}
	}
	// The selected row must be the k9s bar: bold light text on the
	// accent background, covering the full width.
	selected := m.renderRow(m.rows[0], true, width)
	if lipgloss.Width(selected) != width {
		t.Errorf("selected bar width = %d, want %d", lipgloss.Width(selected), width)
	}
	if !strings.Contains(selected, "48;5;61") {
		t.Errorf("selected bar missing the accent background: %q", selected)
	}
}
