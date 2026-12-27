package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
)

// The mark must use plain ASCII only. A terminal renders any Unicode
// glyph it likes: some fonts have no hexagon, some terminals fall back
// to a box, and a wide glyph breaks the column alignment of the rows
// below the header.
func TestBrandMarkIsPlainASCII(t *testing.T) {
	th := newTheme(config.Default())
	plain := ansi.Strip(th.brandMark())
	for _, r := range plain {
		if r > 0x7e {
			t.Errorf("brandMark contains non-ASCII rune %q (U+%04X)", r, r)
		}
	}
	if strings.ContainsRune(plain, '⬢') {
		t.Error("brandMark uses U+2B22 BLACK HEXAGON, which not every font has")
	}
}

// Every row of the mark must have the same width, so the title beside
// it stays aligned.
func TestBrandMarkRowsHaveEqualWidth(t *testing.T) {
	th := newTheme(config.Default())
	rows := strings.Split(th.brandMark(), "\n")
	if len(rows) != markHeight {
		t.Fatalf("brandMark has %d rows, want %d", len(rows), markHeight)
	}
	for i, row := range rows {
		if w := lipgloss.Width(row); w != markWidth {
			t.Errorf("brandMark row %d width = %d, want %d", i, w, markWidth)
		}
	}
}

// The mark must follow the colours from the config file.
func TestBrandMarkUsesConfigColors(t *testing.T) {
	cfg := config.Default()
	cfg.Colors[string(manifest.StateRunning)] = "45"
	cfg.Colors[string(manifest.StatePlanning)] = "196"
	th := newTheme(cfg)
	mark := th.brandMark()
	if !strings.Contains(mark, "38;5;45") {
		t.Error("brandMark does not use the configured running colour")
	}
	if !strings.Contains(mark, "38;5;196") {
		t.Error("brandMark does not use the configured planning colour")
	}
}

// The header must show the mark and the title, and the title must sit on
// the middle row of the mark.
func TestBrandHeaderHasMarkAndTitle(t *testing.T) {
	th := newTheme(config.Default())
	header := th.brandHeader(brandTitle, "", 80)
	rows := strings.Split(header, "\n")
	if len(rows) != markHeight {
		t.Fatalf("header has %d rows, want %d", len(rows), markHeight)
	}

	middle := ansi.Strip(rows[markHeight/2])
	if !strings.Contains(middle, "*") {
		t.Errorf("middle row has no mark: %q", middle)
	}
	if !strings.Contains(middle, brandTitle) {
		t.Errorf("middle row has no title: %q", middle)
	}

	// The title starts after the mark, not on top of it.
	if strings.Index(middle, brandTitle) < markWidth {
		t.Errorf("title overlaps the mark: %q", middle)
	}
}

// The header must fit the terminal width. The body and the footer can
// overflow on a narrow terminal; that predates the mark.
func TestBrandHeaderFitsWidth(t *testing.T) {
	th := newTheme(config.Default())
	for _, w := range []int{40, 60, 80, 120} {
		header := th.brandHeader(brandTitle, "a note", w)
		for i, row := range strings.Split(header, "\n") {
			if got := lipgloss.Width(row); got > w {
				t.Errorf("width %d: header row %d is %d cells wide", w, i, got)
			}
		}
	}
}

// The rendered dashboard must not be taller than the terminal.
func TestViewFitsTerminalHeight(t *testing.T) {
	for _, h := range []int{12, 16, 20, 24, 40} {
		m := New(nil, nil, nil, config.Default(), "")
		m.widthC = 80
		m.heightC = h
		view := m.View()
		lines := strings.Split(view.Content, "\n")
		if len(lines) > h {
			t.Errorf("height %d: view has %d lines", h, len(lines))
		}
	}
}

// The dashboard header must show the mark.
func TestViewHeaderHasMark(t *testing.T) {
	m := New(nil, nil, nil, config.Default(), "")
	m.widthC = 80
	m.heightC = 24
	view := m.View()
	first := strings.SplitN(view.Content, "\n", 2)[0]
	if !strings.Contains(ansi.Strip(first), "*") {
		t.Errorf("header line has no mark: %q", first)
	}
	if !strings.Contains(ansi.Strip(view.Content), brandTitle) {
		t.Errorf("view has no title: %q", view.Content)
	}
}

// The mark must sit in the first markWidth columns of every row, so the
// title beside it stays aligned.
func TestMarkColumnsAlign(t *testing.T) {
	th := newTheme(config.Default())
	header := th.brandHeader(brandTitle, "", 80)
	rows := strings.Split(ansi.Strip(header), "\n")
	for i, row := range rows {
		got := row[:markWidth]
		want := strings.Join(markRows[i][:], "")
		if got != want {
			t.Errorf("row %d mark = %q, want %q", i, got, want)
		}
	}
}

// The title must start after the mark, with a clear gap.
func TestTitleStartsAfterMark(t *testing.T) {
	th := newTheme(config.Default())
	header := th.brandHeader(brandTitle, "", 80)
	row := strings.Split(ansi.Strip(header), "\n")[markHeight/2]
	if !strings.HasPrefix(row, strings.Join(markRows[markHeight/2][:], "")) {
		t.Errorf("row does not start with the mark: %q", row)
	}
	rest := row[markWidth:]
	if !strings.HasPrefix(rest, "  ") {
		t.Errorf("no gap between the mark and the title: %q", rest)
	}
	if !strings.HasPrefix(strings.TrimLeft(rest, " "), brandTitle) {
		t.Errorf("title is not after the mark: %q", row)
	}
}
