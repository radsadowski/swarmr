package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// TestFetchAddsNewRemoteBranch checks that a fetch brings a new remote
// branch into the list. The branch is pushed to the origin after the
// form has opened.
func TestFetchAddsNewRemoteBranch(t *testing.T) {
	repoA, origin := initRepoWithOrigin(t)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)
	m.widthC = 120
	m.heightC = 40

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// The remote branch is not known yet.
	for _, ref := range mm.createBranches {
		if ref.Label() == "origin/feature" {
			t.Fatalf("the remote branch must not be listed before the fetch: %v", mm.createBranches)
		}
	}

	// The branch is pushed to the origin, so a fetch must find it.
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(repoA, "checkout", "-q", "-b", "feature")
	os.WriteFile(filepath.Join(repoA, "b.txt"), []byte("feature\n"), 0o644)
	git(repoA, "add", ".")
	git(repoA, "commit", "-m", "feature")
	git(repoA, "push", "-q", "origin", "feature")
	git(repoA, "checkout", "-q", "main")
	git(repoA, "branch", "-D", "feature")
	_ = origin

	// The fetch runs and its result refreshes the list.
	m3, cmd := mm.createFormKey(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}, "ctrl+r")
	mm = m3.(Model)
	if cmd == nil {
		t.Fatal("ctrl+r must start a fetch")
	}
	msg, ok := cmd().(fetchDoneMsg)
	if !ok {
		t.Fatalf("expected fetchDoneMsg")
	}
	if msg.err != nil {
		t.Fatalf("fetch failed: %v", msg.err)
	}
	m4, _ := mm.Update(msg)
	mm = m4.(Model)

	var found bool
	for _, ref := range mm.createBranches {
		if ref.Label() == "origin/feature" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the fetch must add the remote branch: %v", mm.createBranches)
	}
	if mm.note != "fetched" {
		t.Errorf("note = %q, want fetched", mm.note)
	}

	// The picker must show the new branch too.
	m5, _ := mm.createFieldMove(4)
	mm = m5.(Model)
	m6, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m6.(Model)
	var inPicker bool
	for _, c := range mm.pickChoices {
		if c == "origin/feature" {
			inPicker = true
		}
	}
	if !inPicker {
		t.Fatalf("the picker must list the new branch: %v", mm.pickChoices)
	}
	if !strings.Contains(mm.renderPicker(36), "origin/feature") {
		t.Error("the rendered picker must show the new branch")
	}
}
