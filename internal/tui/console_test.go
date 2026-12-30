package tui

import (
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/cmdlog"
	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

// consoleModel builds a dashboard model with a test recorder.
func consoleModel(t *testing.T, rec *cmdlog.Recorder) Model {
	t.Helper()
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.logs = rec
	m.widthC, m.heightC = 100, 30
	return m
}

// recordCmd records one finished command in the recorder.
func recordCmd(rec *cmdlog.Recorder, argv ...string) {
	done := rec.Begin(exec.Command(argv[0], argv[1:]...), "")
	done(cmdlog.Result{ExitCode: 0})
}

func TestConsoleToggleOpensAndCloses(t *testing.T) {
	m := consoleModel(t, cmdlog.New(10))

	// The c key opens the panel.
	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'c', Text: "c"})
	mm := updated.(Model)
	if mm.mode != modeConsole {
		t.Fatalf("mode = %v, want modeConsole", mm.mode)
	}

	// The c key closes the panel again.
	updated, _ = mm.handleModeKey(tea.KeyPressMsg{Code: 'c', Text: "c"})
	mm = updated.(Model)
	if mm.mode != modeList {
		t.Errorf("mode = %v, want modeList", mm.mode)
	}
}

func TestConsoleShowsRecordedCommands(t *testing.T) {
	rec := cmdlog.New(10)
	recordCmd(rec, "git", "status")
	recordCmd(rec, "zellij", "list-panes", "--json")
	m := consoleModel(t, rec)

	out := m.renderConsole(20)
	if !strings.Contains(out, "git status") {
		t.Errorf("the console must show the git command: %q", out)
	}
	if !strings.Contains(out, "zellij list-panes --json") {
		t.Errorf("the console must show the zellij command: %q", out)
	}
	if !strings.Contains(out, "2 commands") {
		t.Errorf("the title must show the command count: %q", out)
	}
}

func TestConsoleShowsFailureStatus(t *testing.T) {
	rec := cmdlog.New(10)
	done := rec.Begin(exec.Command("git", "push", "origin"), "/tmp")
	done(cmdlog.Result{ExitCode: 128, Err: "remote rejected"})
	m := consoleModel(t, rec)

	out := m.renderConsole(20)
	if !strings.Contains(out, "err") {
		t.Errorf("a failed command must show the err status: %q", out)
	}
	if !strings.Contains(out, "remote rejected") {
		t.Errorf("a failed command must show its error: %q", out)
	}
}

func TestConsoleReadsEntriesAtRenderTime(t *testing.T) {
	rec := cmdlog.New(10)
	m := consoleModel(t, rec)

	// The panel opens with no commands.
	if out := m.renderConsole(20); !strings.Contains(out, "no commands recorded yet") {
		t.Errorf("an empty console must say so: %q", out)
	}

	// A command that runs after the panel opened must appear. The
	// panel must not snapshot the entries when it opens.
	recordCmd(rec, "git", "fetch")
	out := m.renderConsole(20)
	if !strings.Contains(out, "git fetch") {
		t.Errorf("a new command must appear in the open panel: %q", out)
	}
}

func TestConsoleClearDropsEntries(t *testing.T) {
	rec := cmdlog.New(10)
	recordCmd(rec, "git", "status")
	m := consoleModel(t, rec)
	m.mode = modeConsole

	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'x', Text: "x"})
	mm := updated.(Model)
	if rec.Len() != 0 {
		t.Errorf("the recorder must be empty after clear: %d", rec.Len())
	}
	if out := mm.renderConsole(20); !strings.Contains(out, "no commands recorded yet") {
		t.Errorf("the console must be empty after clear: %q", out)
	}
}

func TestConsoleQuietHidesReadOnlyCommands(t *testing.T) {
	rec := cmdlog.New(10)
	recordCmd(rec, "git", "-C", "/tmp", "rev-parse", "HEAD")
	recordCmd(rec, "git", "-C", "/tmp", "worktree", "add", "/p", "main")
	m := consoleModel(t, rec)
	m.mode = modeConsole

	// Without the filter both commands show.
	out := m.renderConsole(20)
	if !strings.Contains(out, "rev-parse") {
		t.Errorf("the read-only command must show by default: %q", out)
	}

	// The f key hides the read-only commands.
	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'f', Text: "f"})
	mm := updated.(Model)
	out = mm.renderConsole(20)
	if strings.Contains(out, "rev-parse") {
		t.Errorf("the read-only command must be hidden: %q", out)
	}
	if !strings.Contains(out, "worktree add") {
		t.Errorf("the write command must stay visible: %q", out)
	}
}

func TestConsoleScrollClampsAtBounds(t *testing.T) {
	rec := cmdlog.New(50)
	for i := 0; i < 30; i++ {
		recordCmd(rec, "git", "status")
	}
	m := consoleModel(t, rec)
	m.mode = modeConsole
	m.heightC = 10

	// The k key scrolls up, toward the older commands. The offset
	// counts the lines that are hidden from the bottom, so it grows.
	for i := 0; i < 5; i++ {
		updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'k', Text: "k"})
		m = updated.(Model)
	}
	if m.consoleOffset != 5 {
		t.Errorf("the offset = %d, want 5", m.consoleOffset)
	}

	// The offset must not grow past the first command.
	for i := 0; i < 100; i++ {
		updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'k', Text: "k"})
		m = updated.(Model)
	}
	max := 30 - m.consoleHeight()
	if m.consoleOffset != max {
		t.Errorf("the offset = %d, want %d", m.consoleOffset, max)
	}

	// The j key scrolls down, toward the newer commands. It stops at
	// the newest command.
	for i := 0; i < 100; i++ {
		updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		m = updated.(Model)
	}
	if m.consoleOffset != 0 {
		t.Errorf("the offset = %d, want 0", m.consoleOffset)
	}
}

func TestConsoleTopAndBottom(t *testing.T) {
	rec := cmdlog.New(50)
	for i := 0; i < 30; i++ {
		recordCmd(rec, "git", "status")
	}
	m := consoleModel(t, rec)
	m.mode = modeConsole
	m.heightC = 10

	// The g key jumps to the first command.
	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'g', Text: "g"})
	m = updated.(Model)
	if m.consoleOffset != 30-m.consoleHeight() {
		t.Errorf("g must jump to the top, offset = %d", m.consoleOffset)
	}

	// The G key jumps to the newest command.
	updated, _ = m.handleModeKey(tea.KeyPressMsg{Code: 'G', Text: "G"})
	m = updated.(Model)
	if m.consoleOffset != 0 {
		t.Errorf("G must jump to the bottom, offset = %d", m.consoleOffset)
	}
}

func TestConsoleNilRecorderDoesNotPanic(t *testing.T) {
	// A model built as a struct literal has no recorder.
	m := Model{theme: newTheme(config.Default()), widthC: 80, heightC: 24}
	if out := m.renderConsole(20); !strings.Contains(out, "no commands recorded yet") {
		t.Errorf("a nil recorder must render an empty console: %q", out)
	}
	updated, _ := m.consoleClear()
	if updated.(Model).consoleOffset != 0 {
		t.Error("clear must work without a recorder")
	}
}
