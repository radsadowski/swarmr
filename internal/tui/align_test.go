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

	body := m.renderBody(26)

	// Both panels together must span the terminal exactly: no line
	// may overflow, and the bordered rows must be uniform at the full
	// width, which proves the columns start at the same cell on every
	// row.
	for i, line := range strings.Split(body, "\n") {
		if w := lipgloss.Width(line); w > m.widthC {
			t.Errorf("line %d is %d cells, terminal budget is %d: %q", i, w, m.widthC, line)
		}
	}
	uniform := 0
	for _, line := range strings.Split(body, "\n") {
		if lipgloss.Width(line) == m.widthC {
			uniform++
		}
	}
	if uniform < 5 {
		t.Errorf("expected >=5 uniform panel lines of %d cells, got %d", m.widthC, uniform)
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
	// accent background, covering the full width. Every visible cell
	// is painted by a span that carries its own background, so no
	// inner reset can punch a hole in the bar.
	selected := m.renderRow(m.rows[0], true, width)
	if lipgloss.Width(selected) != width {
		t.Errorf("selected bar width = %d, want %d", lipgloss.Width(selected), width)
	}
	if !strings.Contains(selected, "48;5;"+selBg) {
		t.Errorf("selected bar missing the accent background: %q", selected)
	}
	if !strings.HasSuffix(selected, "\x1b[m") {
		t.Errorf("the bar must close its last span at the end: %q", selected)
	}
	for _, part := range strings.Split(selected, "\x1b[m") {
		if part == "" {
			continue // boundary between adjacent spans
		}
		if !strings.HasPrefix(part, "\x1b[") {
			t.Errorf("unstyled content between spans: %q", part)
			continue
		}
		if end := strings.Index(part, "m"); !strings.Contains(part[:end], "48;5;") {
			t.Errorf("span without a background paints a hole in the bar: %q", part[:end])
		}
	}
}

func TestStatePill(t *testing.T) {
	th := newTheme(config.Default())
	pill := th.statePill(manifest.StateRunning)
	if stripped := ansi.Strip(pill); stripped != pad("running", pillW) {
		t.Errorf("running pill = %q", stripped)
	}
	// The configured state color is the badge background.
	if !strings.Contains(pill, "48;5;39") {
		t.Errorf("pill must use the state color as background: %q", pill)
	}
	// Unknown and empty states normalize to the unknown badge.
	if stripped := ansi.Strip(th.statePill(manifest.State("nope"))); stripped != pad("unknown", pillW) {
		t.Errorf("unknown pill = %q", stripped)
	}
	if stripped := ansi.Strip(th.statePill("")); stripped != pad("unknown", pillW) {
		t.Errorf("empty pill = %q", stripped)
	}
}

func TestRenderMatch(t *testing.T) {
	base := lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	out := renderMatch("fix-login", "fix", base)
	if plain := ansi.Strip(out); plain != "fix-login" {
		t.Errorf("match rendering changed the text: %q", plain)
	}
	// The matched part is emphasized with an underline SGR.
	if !strings.Contains(out, ";4;") {
		t.Errorf("match must be underlined: %q", out)
	}
	// Without a filter or without a hit, the base span renders alone.
	if out := renderMatch("fix-login", "", base); strings.Contains(out, ";4;") {
		t.Errorf("no filter must not underline: %q", out)
	}
	if out := renderMatch("fix-login", "zzz", base); strings.Contains(out, ";4;") {
		t.Errorf("no match must not underline: %q", out)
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
