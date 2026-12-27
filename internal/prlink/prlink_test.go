package prlink

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func stubRun(t *testing.T, fn func(ctx context.Context, dir, name string, args ...string) ([]byte, error)) {
	t.Helper()
	orig := run
	run = fn
	t.Cleanup(func() { run = orig })
}

func TestLookupReturnsTrimmedURL(t *testing.T) {
	var gotCtx context.Context
	var gotDir, gotName string
	var gotArgs []string
	stubRun(t, func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		gotCtx, gotDir, gotName, gotArgs = ctx, dir, name, args
		return []byte("https://github.com/acme/widgets/pull/42\n"), nil
	})

	got := Lookup("/wt/one")
	if got != "https://github.com/acme/widgets/pull/42" {
		t.Fatalf("Lookup = %q, want the trimmed URL", got)
	}
	if gotDir != "/wt/one" {
		t.Errorf("command must run in the worktree, got dir %q", gotDir)
	}
	if gotName != "gh" {
		t.Errorf("command must be gh, got %q", gotName)
	}
	want := []string{"pr", "view", "--json", "url", "--jq", ".url"}
	if strings.Join(gotArgs, " ") != strings.Join(want, " ") {
		t.Errorf("args = %v, want %v", gotArgs, want)
	}
	if _, ok := gotCtx.Deadline(); !ok {
		t.Error("lookup must bound the command with a deadline")
	}
}

func TestLookupNoPROrFailureIsEmpty(t *testing.T) {
	// gh exits non-zero when no PR exists for the branch.
	stubRun(t, func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	})
	if got := Lookup("/wt/one"); got != "" {
		t.Errorf("Lookup on gh failure = %q, want empty", got)
	}

	// Whitespace-only output must also count as no link.
	stubRun(t, func(context.Context, string, string, ...string) ([]byte, error) {
		return []byte("  \n"), nil
	})
	if got := Lookup("/wt/one"); got != "" {
		t.Errorf("Lookup on blank output = %q, want empty", got)
	}
}
