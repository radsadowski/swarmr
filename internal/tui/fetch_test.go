package tui

import (
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// TestRenderCreateFormWithRemoteBranches renders the create form and the
// base picker for a project that has a remote branch. The rendered text
// must show the remote branch.
func TestRenderCreateFormWithRemoteBranches(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)
	pushRemoteFeature(t, repoA)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)
	m.widthC = 120
	m.heightC = 40

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	form := mm.renderCreateForm(36)
	if !strings.Contains(form, "new session") {
		t.Errorf("the form must be rendered: %q", form)
	}
	if !strings.Contains(form, "base:") {
		t.Errorf("the form must show the base row: %q", form)
	}

	// The picker shows the remote branch.
	for i := 0; i < 4; i++ {
		m3, _ := mm.createFieldMove(1)
		mm = m3.(Model)
	}
	m4, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m4.(Model)
	picker := mm.renderPicker(36)
	if !strings.Contains(picker, "origin/feature") {
		t.Errorf("the picker must show the remote branch: %q", picker)
	}
	if !strings.Contains(picker, "ctrl+r fetch") {
		t.Errorf("the picker must show the fetch key: %q", picker)
	}

	// The footer must show the fetch key.
	footer := ansi.Strip(mm.footer())
	if !strings.Contains(footer, "ctrl+r fetch") {
		t.Errorf("the footer must show the fetch key: %q", footer)
	}

	// The help modal must show the fetch key.
	help := mm.renderHelp(40)
	if !strings.Contains(help, "ctrl+r") {
		t.Errorf("the help must show the fetch key: %q", help)
	}
}

// TestFetchCmdRunsAgainstTheProject checks that the fetch command works on
// a real repository and that it lists the remote branch afterwards.
func TestFetchCmdRunsAgainstTheProject(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)

	cmd := fetchCmd(repoA)
	if cmd == nil {
		t.Fatal("the fetch command must exist")
	}
	msg, ok := cmd().(fetchDoneMsg)
	if !ok {
		t.Fatalf("expected fetchDoneMsg")
	}
	if msg.err != nil {
		t.Fatalf("fetch failed: %v", msg.err)
	}
	if msg.root != repoA {
		t.Errorf("root = %q, want %q", msg.root, repoA)
	}
	// The fetch must create the remote-tracking ref.
	out, err := exec.Command("git", "-C", repoA, "for-each-ref", "refs/remotes", "--format=%(refname)").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "refs/remotes/origin/main") {
		t.Errorf("the fetch must create the remote-tracking ref: %s", out)
	}
}
