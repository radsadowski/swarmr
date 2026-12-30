package cmdlog

import (
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestBeginRecordsCommandAndResult(t *testing.T) {
	r := New(10)
	cmd := exec.Command("git", "status")
	done := r.Begin(cmd, "/tmp/project")

	entries := r.Entries()
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if !entries[0].Running {
		t.Error("the entry must be running before the result arrives")
	}
	if entries[0].Dir != "/tmp/project" {
		t.Errorf("dir = %q, want /tmp/project", entries[0].Dir)
	}
	if got := entries[0].Command(); got != "git status" {
		t.Errorf("command = %q, want 'git status'", got)
	}

	done(Result{ExitCode: 0, Output: "clean"})

	entries = r.Entries()
	if entries[0].Running {
		t.Error("the entry must not run after the result arrives")
	}
	if entries[0].ExitCode != 0 {
		t.Errorf("exit code = %d, want 0", entries[0].ExitCode)
	}
	if entries[0].Output != "clean" {
		t.Errorf("output = %q, want clean", entries[0].Output)
	}
	if entries[0].Duration <= 0 {
		t.Error("the entry must carry a duration")
	}
}

func TestResultFromExitCode(t *testing.T) {
	// A command that exits with 2 carries its code in the ExitError.
	cmd := exec.Command("sh", "-c", "exit 2")
	err := cmd.Run()
	if err == nil {
		t.Fatal("the command must fail")
	}
	res := ResultFrom(err, "", "")
	if res.ExitCode != 2 {
		t.Errorf("exit code = %d, want 2", res.ExitCode)
	}
	if res.Err == "" {
		t.Error("the result must carry the error message")
	}
}

func TestResultFromPlainErrorHasNoExitCode(t *testing.T) {
	res := ResultFrom(errors.New("boom"), "", "")
	if res.ExitCode != -1 {
		t.Errorf("exit code = %d, want -1", res.ExitCode)
	}
	if res.Err != "boom" {
		t.Errorf("error = %q, want boom", res.Err)
	}
}

func TestResultFromPrefersStdoutThenStderr(t *testing.T) {
	res := ResultFrom(nil, "out", "err")
	if res.Output != "out" {
		t.Errorf("output = %q, want out", res.Output)
	}
	res = ResultFrom(nil, "", "err")
	if res.Output != "err" {
		t.Errorf("output = %q, want err", res.Output)
	}
}

func TestResultFromCutsLongOutput(t *testing.T) {
	long := strings.Repeat("x", maxOutput*2)
	res := ResultFrom(nil, long, "")
	if len(res.Output) != maxOutput {
		t.Errorf("output length = %d, want %d", len(res.Output), maxOutput)
	}
}

func TestCapacityDropsOldestEntries(t *testing.T) {
	r := New(3)
	for i := 0; i < 5; i++ {
		done := r.Begin(exec.Command("git", "status"), "")
		done(Result{ExitCode: 0})
	}
	entries := r.Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	// The oldest two entries are dropped.
	if entries[0].Argv[1] != "status" {
		t.Errorf("the oldest entry must be dropped: %v", entries[0].Argv)
	}
}

func TestResetClearsEntries(t *testing.T) {
	r := New(10)
	finish := r.Begin(exec.Command("git", "status"), "")
	finish(Result{ExitCode: 0})
	if r.Len() != 1 {
		t.Fatalf("len = %d, want 1", r.Len())
	}
	r.Reset()
	if r.Len() != 0 {
		t.Errorf("len after reset = %d, want 0", r.Len())
	}
	if len(r.Entries()) != 0 {
		t.Error("the entries must be empty after a reset")
	}
}

func TestQuietMarksReadOnlyCommands(t *testing.T) {
	readOnly := [][]string{
		{"git", "-C", "/tmp", "rev-parse", "--abbrev-ref", "HEAD"},
		{"git", "-C", "/tmp", "for-each-ref", "refs/heads"},
		{"git", "-C", "/tmp", "branch"},
		{"git", "-C", "/tmp", "worktree", "list", "--porcelain"},
		{"zellij", "list-panes", "--json"},
		{"zellij", "--session", "s", "action", "list-panes", "--json"},
		{"zellij", "--session", "s", "action", "dump-screen", "--pane-id", "terminal_1"},
	}
	for _, argv := range readOnly {
		if !Quiet(argv) {
			t.Errorf("%v must be quiet", argv)
		}
	}
}

func TestQuietDoesNotMarkWriteCommands(t *testing.T) {
	writes := [][]string{
		{"git", "-C", "/tmp", "branch", "-d", "feature"},
		{"git", "-C", "/tmp", "worktree", "add", "--no-track", "-b", "b", "/p", "main"},
		{"git", "-C", "/tmp", "worktree", "remove", "/p"},
		{"git", "-C", "/tmp", "fetch", "--prune", "--all"},
		{"git", "-C", "/tmp", "push", "origin", "--delete", "b"},
		{"zellij", "--session", "s", "action", "new-tab"},
		{"zellij", "--session", "s", "action", "close-pane", "--pane-id", "terminal_1"},
		{"gh", "pr", "view", "--json", "url"},
		{"open", "https://example.com"},
	}
	for _, argv := range writes {
		if Quiet(argv) {
			t.Errorf("%v must not be quiet", argv)
		}
	}
}

func TestDefaultRecorderIsNeverNil(t *testing.T) {
	orig := Default()
	t.Cleanup(func() { SetDefault(orig) })

	SetDefault(nil)
	if Default() == nil {
		t.Fatal("the default recorder must never be nil")
	}
}

func TestConcurrentUseIsSafe(t *testing.T) {
	r := New(200)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				done := r.Begin(exec.Command("git", "status"), "/tmp")
				done(Result{ExitCode: 0})
			}
		}()
	}
	wg.Wait()
	if r.Len() != 200 {
		t.Errorf("len = %d, want 200", r.Len())
	}
}
