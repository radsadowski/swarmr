package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/cmdlog"
	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// creatingModel builds a dashboard model parked on the creating modal.
func creatingModel(t *testing.T) Model {
	t.Helper()
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.mode = modeCreating
	m.widthC, m.heightC = 100, 30
	m.createInput.SetValue("Fix Login")
	m.createStart = time.Now()
	m.createCh = make(chan session.Step, len(createStepOrder)+1)
	return m
}

func TestCreatingModalShowsSteps(t *testing.T) {
	m := creatingModel(t)
	out := ansi.Strip(m.renderCreating(24))
	for _, want := range []string{
		"creating a new workspace",
		"creating a new zellij pane",
		"creating a new Kimchi session",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the modal must list %q: %q", want, out)
		}
	}
	if !strings.Contains(out, "▸ creating a new workspace") {
		t.Errorf("the first step must be the running one: %q", out)
	}

	// A progress message moves the running marker and re-arms the wait.
	updated, cmd := m.Update(createProgressMsg{step: session.StepZellij})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("a progress message must re-arm the step wait")
	}
	if m.mode != modeCreating {
		t.Fatalf("the modal must stay open, mode=%v", m.mode)
	}
	out = ansi.Strip(m.renderCreating(24))
	if !strings.Contains(out, "✓ creating a new workspace") {
		t.Errorf("a finished step must show the done marker: %q", out)
	}
	if !strings.Contains(out, "▸ creating a new zellij pane") {
		t.Errorf("the reported step must be the running one: %q", out)
	}
	if strings.Contains(out, "▸ creating a new Kimchi session") ||
		strings.Contains(out, "✓ creating a new Kimchi session") {
		t.Errorf("a later step must stay pending: %q", out)
	}
}

func TestCreatingModalShowsCommands(t *testing.T) {
	rec := cmdlog.New(10)
	m := creatingModel(t)
	m.logs = rec
	recordCmd(rec, "git", "worktree", "add", ".worktrees/fix-login", "swarmr/fix-login")

	out := ansi.Strip(m.renderCreating(24))
	if !strings.Contains(out, "git worktree add") {
		t.Errorf("the modal must show the command that ran: %q", out)
	}
}

func TestCreateFailureKeepsModalOpen(t *testing.T) {
	m := creatingModel(t)
	m.createStep = session.StepZellij

	updated, _ := m.Update(createDoneMsg{err: errStr("open tab: zellij gone")})
	m = updated.(Model)
	if m.mode != modeCreating {
		t.Fatalf("a failed create must keep the modal open, mode=%v", m.mode)
	}
	out := ansi.Strip(m.renderCreating(24))
	if !strings.Contains(out, "✗ creating a new zellij pane") {
		t.Errorf("the failed step must show the error marker: %q", out)
	}
	if !strings.Contains(out, "open tab: zellij gone") {
		t.Errorf("the modal must show the error: %q", out)
	}

	// Any key closes the modal and leaves the error on the toast line.
	updated, _ = m.handleModeKey(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m = updated.(Model)
	if m.mode != modeList {
		t.Fatalf("any key must close the failed create modal, mode=%v", m.mode)
	}
	if m.err == nil || !strings.Contains(m.toastLine(), "open tab: zellij gone") {
		t.Errorf("the error must toast after the modal closes: %v %q", m.err, m.toastLine())
	}
}

func TestCreateSuccessClosesModal(t *testing.T) {
	m := creatingModel(t)
	m.createStep = session.StepKimchi

	// A key must not interrupt a create that is still running.
	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'q', Text: "q"})
	m = updated.(Model)
	if m.mode != modeCreating {
		t.Fatalf("a key must not close the modal while the create runs, mode=%v", m.mode)
	}

	updated, _ = m.Update(createDoneMsg{mf: &manifest.Manifest{Slug: "fix-login"}})
	m = updated.(Model)
	if m.mode != modeList {
		t.Fatalf("a finished create must close the modal, mode=%v", m.mode)
	}
	if got := m.toastLine(); !strings.Contains(got, "created fix-login") {
		t.Errorf("the created note must toast: %q", got)
	}
}
