package zellij

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// fakeFocusDriver records GoToTab calls and serves scripted sessions and
// panes, so FocusWorktree scenarios stay hermetic.
type fakeFocusDriver struct {
	sessions    []Session
	sessionsErr error
	panes       map[string][]Pane
	panesErr    map[string]error
	listPanesOf []string // every ListPanes session argument
	gotoCalls   []string // GoToTab calls: "session/tabid"
}

func (f *fakeFocusDriver) ListSessions() ([]Session, error) {
	return f.sessions, f.sessionsErr
}

func (f *fakeFocusDriver) ListPanes(session string) ([]Pane, error) {
	f.listPanesOf = append(f.listPanesOf, session)
	if err := f.panesErr[session]; err != nil {
		return nil, err
	}
	return f.panes[session], nil
}

func (f *fakeFocusDriver) ListTabs(string) ([]Tab, error) { return nil, errors.New("not used") }

func (f *fakeFocusDriver) GoToTab(session string, tabID int) error {
	f.gotoCalls = append(f.gotoCalls, fmt.Sprintf("%s/%d", session, tabID))
	return nil
}

func (f *fakeFocusDriver) NewTab(o NewTabOpts) (int, error) { return 0, errors.New("not used") }

func (f *fakeFocusDriver) NewFloatingPane(string, []string) (string, error) {
	return "", errors.New("not used")
}

func (f *fakeFocusDriver) WriteChars(string, string, string) error { return errors.New("not used") }

func (f *fakeFocusDriver) WriteCharsChecked(string, string, string, string) error {
	return errors.New("not used")
}

func (f *fakeFocusDriver) SendKeys(string, string, ...string) error {
	return errors.New("not used")
}

func (f *fakeFocusDriver) ClosePane(string, string) error { return errors.New("not used") }

func (f *fakeFocusDriver) CloseTabByID(string, int) error { return errors.New("not used") }

func (f *fakeFocusDriver) DumpScreen(string, string, bool) (string, error) {
	return "", errors.New("not used")
}

const focusWorktree = "/proj/.worktrees/demo"

func agentPane(id int, sessionName string, tabID int, cwd string) Pane {
	return Pane{ID: id, IsPlugin: false, TabID: tabID, TabName: sessionName, PaneCommand: "kimchi", PaneCwd: cwd}
}

func TestFocusResolvesLiveTabID(t *testing.T) {
	// The stored tab id (3) went stale after a resurrect; the pane now
	// lives on tab 7 of the same session.
	d := &fakeFocusDriver{
		sessions: []Session{{Name: "z1"}},
		panes: map[string][]Pane{
			"z1": {agentPane(7, "z1", 7, focusWorktree)},
		},
	}
	if err := FocusWorktree(d, focusWorktree, "z1", 3); err != nil {
		t.Fatalf("FocusWorktree: %v", err)
	}
	if len(d.gotoCalls) != 1 || d.gotoCalls[0] != "z1/7" {
		t.Errorf("goto calls = %v, want [z1/7]", d.gotoCalls)
	}
}

func TestFocusScansOtherSessionsWhenStoredSessionIsGone(t *testing.T) {
	d := &fakeFocusDriver{
		sessions: []Session{
			{Name: "old", Exited: true},
			{Name: "live"},
		},
		panesErr: map[string]error{"gone-session": errors.New("no such session")},
		panes: map[string][]Pane{
			"live": {agentPane(4, "live", 2, focusWorktree)},
		},
	}
	if err := FocusWorktree(d, focusWorktree, "gone-session", 9); err != nil {
		t.Fatalf("FocusWorktree: %v", err)
	}
	if len(d.gotoCalls) != 1 || d.gotoCalls[0] != "live/2" {
		t.Errorf("goto calls = %v, want [live/2]", d.gotoCalls)
	}
	for _, s := range d.listPanesOf {
		if s == "old" {
			t.Errorf("exited session must not be scanned: %v", d.listPanesOf)
		}
	}
}

func TestFocusWithoutStoredSessionScansActiveOnes(t *testing.T) {
	d := &fakeFocusDriver{
		sessions: []Session{
			{Name: "a"},
			{Name: "b", Exited: true},
			{Name: "c"},
		},
		panes: map[string][]Pane{
			"c": {agentPane(2, "c", 5, focusWorktree)},
		},
	}
	if err := FocusWorktree(d, focusWorktree, "", 0); err != nil {
		t.Fatalf("FocusWorktree: %v", err)
	}
	if len(d.gotoCalls) != 1 || d.gotoCalls[0] != "c/5" {
		t.Errorf("goto calls = %v, want [c/5]", d.gotoCalls)
	}
}

func TestFocusPrefersStoredTabAmongMatches(t *testing.T) {
	// Two panes sit in the worktree; the stored tab id picks the agent's.
	d := &fakeFocusDriver{
		sessions: []Session{{Name: "z1"}},
		panes: map[string][]Pane{
			"z1": {
				agentPane(7, "z1", 2, focusWorktree),
				agentPane(8, "z1", 5, focusWorktree),
			},
		},
	}
	if err := FocusWorktree(d, focusWorktree, "z1", 5); err != nil {
		t.Fatalf("FocusWorktree: %v", err)
	}
	if len(d.gotoCalls) != 1 || d.gotoCalls[0] != "z1/5" {
		t.Errorf("goto calls = %v, want [z1/5]", d.gotoCalls)
	}
}

func TestFocusFallsBackToStoredIdentityWhenCwdMismatches(t *testing.T) {
	// The pane cd'ed away, so nothing matches by cwd; the stored id still
	// resolves and keeps the old behavior.
	d := &fakeFocusDriver{
		sessions: []Session{{Name: "z1"}},
		panes: map[string][]Pane{
			"z1": {agentPane(7, "z1", 5, "/elsewhere")},
		},
	}
	if err := FocusWorktree(d, focusWorktree, "z1", 5); err != nil {
		t.Fatalf("FocusWorktree: %v", err)
	}
	if len(d.gotoCalls) != 1 || d.gotoCalls[0] != "z1/5" {
		t.Errorf("goto calls = %v, want [z1/5]", d.gotoCalls)
	}
}

func TestFocusErrorsWhenNothingFound(t *testing.T) {
	d := &fakeFocusDriver{
		sessions: []Session{{Name: "z1"}},
		panes: map[string][]Pane{
			"z1": {agentPane(7, "z1", 5, "/elsewhere")},
		},
	}
	err := FocusWorktree(d, focusWorktree, "", 0)
	if err == nil || !strings.Contains(err.Error(), focusWorktree) {
		t.Errorf("want error naming the worktree, got %v", err)
	}
	if len(d.gotoCalls) != 0 {
		t.Errorf("no tab may be focused: %v", d.gotoCalls)
	}
}

func TestFocusNoIdentityAtAll(t *testing.T) {
	d := &fakeFocusDriver{}
	err := FocusWorktree(d, "", "", 0)
	if err == nil || !strings.Contains(err.Error(), "no zellij tab yet") {
		t.Errorf("want no-tab error, got %v", err)
	}
}
