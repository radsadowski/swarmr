package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"swarmr/internal/cmdlog"
	"swarmr/internal/gitutil"
)

// TestConsoleShowsRealGitCommands drives the global recorder through
// the real gitutil path and checks that the dashboard renders the
// commands. This test covers the wiring between the recorder, the
// command runners, and the panel.
func TestConsoleShowsRealGitCommands(t *testing.T) {
	rec := cmdlog.New(50)
	orig := cmdlog.Default()
	cmdlog.SetDefault(rec)
	t.Cleanup(func() { cmdlog.SetDefault(orig) })

	// A real repository with one commit.
	dir := t.TempDir()
	gitRun := func(args ...string) {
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
	gitRun("init", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644)
	gitRun("add", ".")
	gitRun("commit", "-m", "init")

	repo, err := gitutil.Open(dir)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	if _, err := repo.Branches(); err != nil {
		t.Fatalf("branches: %v", err)
	}

	// The recorder holds the real commands.
	if rec.Len() == 0 {
		t.Fatal("the real git command must be recorded")
	}

	m := consoleModel(t, cmdlog.Default())
	m.mode = modeConsole
	view := m.renderConsole(24)
	if !strings.Contains(view, "git") {
		t.Errorf("the console must show the git command: %q", view)
	}
	if !strings.Contains(view, "commands") {
		t.Errorf("the console must show the command count: %q", view)
	}
}
