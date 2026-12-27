package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
)

func TestBrandMarkWidth(t *testing.T) {
	th := newTheme(config.Default())
	mark := th.brandMark()
	if w := lipgloss.Width(mark); w != markWidth {
		t.Errorf("brandMark width = %d, want %d", w, markWidth)
	}
}

// The mark must use only characters that common monospace fonts carry.
// Menlo, the default macOS terminal font, has no hexagon glyph, so the
// mark must not use U+2B22 or U+2B21.
func TestBrandMarkUsesSafeGlyphs(t *testing.T) {
	th := newTheme(config.Default())
	// Strip the ANSI colour escapes, so only the glyphs remain.
	plain := ansi.Strip(th.brandMark())
	for _, r := range plain {
		if r != '●' && r != '◆' {
			t.Errorf("brandMark contains unexpected rune %q (U+%04X)", r, r)
		}
	}
	if strings.ContainsRune(plain, '⬢') {
		t.Error("brandMark uses U+2B22 BLACK HEXAGON, which Menlo lacks")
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

// The header must show the mark, and the header must stay one line high.
func TestViewHeaderHasMark(t *testing.T) {
	m := New(nil, nil, nil, config.Default(), "")
	m.widthC = 80
	m.heightC = 24
	view := m.View()
	first := strings.SplitN(view.Content, "\n", 2)[0]
	if !strings.Contains(first, "●") {
		t.Errorf("header line has no mark: %q", first)
	}
	if !strings.Contains(first, "swarmr") {
		t.Errorf("header line has no wordmark: %q", first)
	}
}
