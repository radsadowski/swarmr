package zellij

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"swarmr/internal/cmdlog"
)

// CwdBelongs reports whether cwd equals root or lies inside it (after
// cleaning and symlink resolution on the root). A pane whose shell cd'ed
// into a subdirectory of the worktree still belongs to the session.
func CwdBelongs(cwd, root string) bool {
	if root == "" {
		return false
	}
	root = filepath.Clean(root)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	cwd = filepath.Clean(cwd)
	if cwd == root {
		return true
	}
	return strings.HasPrefix(cwd, root+string(filepath.Separator))
}

// ExecDriver drives zellij through its CLI. The zero value is not usable;
// use NewExecDriver or NewExecDriverAt.
type ExecDriver struct {
	bin string
}

// NewExecDriver returns a driver that runs `zellij` from PATH.
func NewExecDriver() *ExecDriver {
	return &ExecDriver{bin: "zellij"}
}

// NewExecDriverAt returns a driver that runs the given binary path or name.
// Tests pass a fake script.
func NewExecDriverAt(bin string) *ExecDriver {
	return &ExecDriver{bin: bin}
}

func (d *ExecDriver) run(args ...string) (string, error) {
	cmd := exec.Command(d.bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	done := cmdlog.Default().Begin(cmd, "")
	err := cmd.Run()
	done(cmdlog.ResultFrom(err, out.String(), errb.String()))
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("zellij %s: %s", strings.Join(args, " "), msg)
	}
	return out.String(), nil
}

// actionArgs builds the argument list for an action, targeting the given
// session when one is set.
func actionArgs(session string, rest ...string) []string {
	if session == "" {
		return append([]string{"action"}, rest...)
	}
	return append([]string{"--session", session, "action"}, rest...)
}

// ListSessions parses `zellij list-sessions -n`. Lines look like:
//
//	name [Created 47m ago]
//	name [Created 2h 1m 9s ago] (EXITED - attach to resurrect)
//	name [Created 1day 3h 47m 29s ago] (current)
func (d *ExecDriver) ListSessions() ([]Session, error) {
	out, err := d.run("list-sessions", "-n")
	if err != nil {
		return nil, err
	}
	var sessions []Session
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name := line
		if i := strings.IndexByte(line, ' '); i >= 0 {
			name = line[:i]
		}
		if name == "" {
			continue
		}
		sessions = append(sessions, Session{
			Name:    name,
			Exited:  strings.Contains(line, "EXITED"),
			Current: strings.Contains(line, "(current)"),
		})
	}
	return sessions, nil
}

func (d *ExecDriver) ListPanes(session string) ([]Pane, error) {
	out, err := d.run(actionArgs(session, "list-panes", "--json")...)
	if err != nil {
		return nil, err
	}
	var panes []Pane
	if err := json.Unmarshal([]byte(out), &panes); err != nil {
		return nil, fmt.Errorf("parse list-panes output: %w", err)
	}
	return panes, nil
}

func (d *ExecDriver) ListTabs(session string) ([]Tab, error) {
	out, err := d.run(actionArgs(session, "list-tabs", "--json")...)
	if err != nil {
		return nil, err
	}
	var tabs []Tab
	if err := json.Unmarshal([]byte(out), &tabs); err != nil {
		return nil, fmt.Errorf("parse list-tabs output: %w", err)
	}
	return tabs, nil
}

// NewTab creates a tab and returns its stable tab id (printed as a bare
// number by zellij).
func (d *ExecDriver) NewTab(o NewTabOpts) (int, error) {
	args := actionArgs(o.Session, "new-tab")
	if o.Name != "" {
		args = append(args, "--name", o.Name)
	}
	if o.Cwd != "" {
		args = append(args, "--cwd", o.Cwd)
	}
	if o.CloseOnExit {
		args = append(args, "--close-on-exit")
	}
	if len(o.Cmd) > 0 {
		args = append(args, "--")
		args = append(args, o.Cmd...)
	}
	out, err := d.run(args...)
	if err != nil {
		return 0, err
	}
	id, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("parse new-tab output %q: %w", strings.TrimSpace(out), err)
	}
	return id, nil
}

// NewFloatingPane creates a floating pane running cmd. It returns the
// created pane id, e.g. "terminal_9".
func (d *ExecDriver) NewFloatingPane(session string, cmd []string) (string, error) {
	args := actionArgs(session, "new-pane", "--floating", "--close-on-exit", "--")
	args = append(args, cmd...)
	out, err := d.run(args...)
	if err != nil {
		return "", err
	}
	paneID := strings.TrimSpace(out)
	if paneID == "" {
		return "", fmt.Errorf("new-pane returned no pane id")
	}
	return paneID, nil
}

func (d *ExecDriver) WriteChars(session, paneID, text string) error {
	_, err := d.run(actionArgs(session, "write-chars", "--pane-id", paneID, text)...)
	return err
}

func (d *ExecDriver) WriteCharsChecked(session, paneID, expectCwd, text string) error {
	panes, err := d.ListPanes(session)
	if err != nil {
		return err
	}
	num, err := ParsePaneID(paneID)
	if err != nil {
		return err
	}
	var target *Pane
	for i := range panes {
		if panes[i].ID == num && !panes[i].IsPlugin {
			target = &panes[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("%w: %s", ErrPaneGone, paneID)
	}
	if !CwdBelongs(target.PaneCwd, expectCwd) {
		return fmt.Errorf("%w: pane %s has cwd %q, expected inside %q", ErrWrongPane, paneID, target.PaneCwd, expectCwd)
	}
	return d.WriteChars(session, paneID, text)
}

func (d *ExecDriver) SendKeys(session, paneID string, keys ...string) error {
	args := actionArgs(session, "send-keys", "--pane-id", paneID)
	args = append(args, keys...)
	_, err := d.run(args...)
	return err
}

// GoToTab focuses the tab with the stable tab id. It runs
// `go-to-tab-by-id` directly: the alternative `go-to-tab` takes a
// 1-based tab index while list-tabs reports 0-based positions, and
// passing the position shifted focus one tab to the left (a tab at
// position 0 was unreachable). When the id is rejected, list-tabs
// distinguishes a gone tab (ErrTabGone) from another failure.
func (d *ExecDriver) GoToTab(session string, tabID int) error {
	_, err := d.run(actionArgs(session, "go-to-tab-by-id", strconv.Itoa(tabID))...)
	if err == nil {
		return nil
	}
	tabs, listErr := d.ListTabs(session)
	if listErr != nil {
		return err
	}
	for _, t := range tabs {
		if t.TabID == tabID {
			return err
		}
	}
	return fmt.Errorf("%w: tab id %d", ErrTabGone, tabID)
}

func (d *ExecDriver) ClosePane(session, paneID string) error {
	_, err := d.run(actionArgs(session, "close-pane", "--pane-id", paneID)...)
	return err
}

func (d *ExecDriver) CloseTabByID(session string, tabID int) error {
	_, err := d.run(actionArgs(session, "close-tab-by-id", strconv.Itoa(tabID))...)
	return err
}

// DumpScreen reads the pane content via `zellij action dump-screen`.
// Without --path it prints to STDOUT. This is the read window behind
// the dashboard's inspect view.
func (d *ExecDriver) DumpScreen(session, paneID string, full bool) (string, error) {
	args := actionArgs(session, "dump-screen", "--pane-id", paneID)
	if full {
		args = append(args, "--full")
	}
	return d.run(args...)
}
