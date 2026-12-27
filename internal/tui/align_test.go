package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	m.widthC, m.heightC = 100, 30

	lw, dw := m.listWidth(), m.detailWidth()
	body := joinHorizontalTop(m.renderList(lw, 20), m.renderDetail(dw, 20), lw, dw)

	// lipgloss measures the detail box (border included) at exactly dw
	// cells; joined with the 40-cell list column the body must stay
	// within the terminal, with the border reserve as slack.
	total := lw + dw + 2
	for i, line := range strings.Split(body, "\n") {
		if w := lipgloss.Width(line); w > total {
			t.Errorf("line %d is %d cells, terminal budget is %d: %q", i, w, total, line)
		}
	}
	// The box borders must line up: every box line is exactly the box
	// width, which proves the columns start at the same cell on every row.
	uniform := 0
	for _, line := range strings.Split(body, "\n") {
		if lipgloss.Width(line) == lw+dw {
			uniform++
		}
	}
	if uniform < 5 {
		t.Errorf("expected >=5 uniform box lines of %d cells, got %d", lw+dw, uniform)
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
	// accent background, covering the full width — with NO inner reset,
	// which would otherwise kill the background after the glyph cell.
	selected := m.renderRow(m.rows[0], true, width)
	if lipgloss.Width(selected) != width {
		t.Errorf("selected bar width = %d, want %d", lipgloss.Width(selected), width)
	}
	if !strings.Contains(selected, "48;5;61") {
		t.Errorf("selected bar missing the accent background: %q", selected)
	}
	if got := strings.Count(selected, "\x1b[m"); got != 1 {
		t.Errorf("selected bar must be one uniform span, found %d resets: %q", got, selected)
	}
	if !strings.HasSuffix(selected, " \x1b[m") {
		t.Errorf("the reset must only close the bar at the end: %q", selected)
	}
}

func TestListColumnHeaders(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{"z": {pane(1, "z", 1, false)}}}
	a := row("s1", "alpha", "one", "z", "terminal_1", 1)
	a.Status.State = manifest.StateIdle
	a.Status.LastEventAt = time.Now().Add(-5 * time.Minute)
	store.Save(&a)
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)

	width := 60
	lines := strings.Split(m.renderList(width, 20), "\n")
	if len(lines) < 3 {
		t.Fatalf("list needs header, project, and row lines: %q", lines)
	}
	header := ansi.Strip(lines[0])
	if w := lipgloss.Width(lines[0]); w != width {
		t.Errorf("header width = %d, want %d: %q", w, width, lines[0])
	}
	var rowLine string
	for _, line := range lines[1:] {
		if plain := ansi.Strip(line); strings.Contains(plain, "one") {
			rowLine = plain
			break
		}
	}
	if rowLine == "" {
		t.Fatalf("session row missing: %q", lines)
	}
	// Each column title must start at the same cell as its value.
	for title, value := range map[string]string{"SESSION": "one", "STATUS": "idle", "AGE": "5m"} {
		want := strings.Index(header, title)
		got := strings.Index(rowLine, value)
		if want < 0 || got < 0 {
			t.Fatalf("%s title or value %q missing\nheader: %q\nrow:    %q", title, value, header, rowLine)
		}
		// Measure display cells, not bytes: the glyph is multibyte.
		if want != lipgloss.Width(rowLine[:got]) {
			t.Errorf("%s title at %d, value %q at cell %d\nheader: %q\nrow:    %q", title, want, value, lipgloss.Width(rowLine[:got]), header, rowLine)
		}
	}
}
