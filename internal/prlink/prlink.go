// Package prlink resolves the remote pull-request URL for a session
// worktree through the gh CLI. Every failure means "no link available"
// and yields an empty string: the dashboard shows the link only when
// one exists (gh missing, no PR, not a GitHub repository, timeout).
package prlink

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"

	"swarmr/internal/cmdlog"
)

// lookupTimeout bounds one gh invocation. A network-less or hung gh must
// never stall the dashboard.
const lookupTimeout = 10 * time.Second

// run executes a command in dir and returns its stdout. A var so tests
// can stub the gh call.
var run = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir
	var out, errb bytes.Buffer
	c.Stdout = &out
	c.Stderr = &errb
	done := cmdlog.Default().Begin(c, dir)
	err := c.Run()
	done(cmdlog.ResultFrom(err, out.String(), errb.String()))
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Lookup returns the URL of the open pull request for the branch
// checked out in dir, or "" when none is available.
func Lookup(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	out, err := run(ctx, dir, "gh", "pr", "view", "--json", "url", "--jq", ".url")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
