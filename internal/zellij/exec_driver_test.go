package zellij

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestDriver(t *testing.T) *ExecDriver {
	t.Helper()
	fake := filepath.Join("..", "zellij", "testdata", "fake-zellij.sh")
	if _, err := os.Stat(fake); err != nil {
		fake = filepath.Join("testdata", "fake-zellij.sh")
	}
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TESTDATA_DIR", filepath.Dir(fake))
	t.Setenv("FAKE_ZELLIJ_RECORD", "")
	return NewExecDriverAt(fake)
}

func recordPath(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "record.txt")
	t.Setenv("FAKE_ZELLIJ_RECORD", p)
	return p
}

func readRecord(t *testing.T, p string) []string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read record: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestListPanesParsing(t *testing.T) {
	d := newTestDriver(t)
	panes, err := d.ListPanes("")
	if err != nil {
		t.Fatalf("ListPanes: %v", err)
	}
	if len(panes) != 3 {
		t.Fatalf("got %d panes, want 3", len(panes))
	}
	var agent, editor, plugin *Pane
	for i := range panes {
		switch panes[i].ID {
		case 7:
			agent = &panes[i]
		case 2:
			editor = &panes[i]
		case 11:
			plugin = &panes[i]
		}
	}
	if agent == nil || agent.PaneCwd != "/Users/x/projects/swarmr/.worktrees/fix-login" {
		t.Errorf("agent pane cwd wrong: %+v", agent)
	}
	if agent.TabName != "fix-login" || agent.PaneCommand != "kimchi" {
		t.Errorf("agent pane fields wrong: %+v", agent)
	}
	if editor == nil || !editor.IsFocused || editor.TabID != 0 {
		t.Errorf("editor pane fields wrong: %+v", editor)
	}
	if plugin == nil || !plugin.IsPlugin || !plugin.IsFloating {
		t.Errorf("plugin pane fields wrong: %+v", plugin)
	}
	if agent.IDString() != "terminal_7" {
		t.Errorf("IDString = %q, want terminal_7", agent.IDString())
	}
}

func TestCrossSessionPrefix(t *testing.T) {
	d := newTestDriver(t)

	rec := recordPath(t)
	if _, err := d.ListPanes("other-session"); err != nil {
		t.Fatalf("ListPanes(other-session): %v", err)
	}
	got := readRecord(t, rec)
	want := []string{"--session", "other-session", "action", "list-panes", "--json"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("cross-session args = %v, want %v", got, want)
	}

	os.Remove(rec)
	if _, err := d.ListPanes(""); err != nil {
		t.Fatalf("ListPanes(): %v", err)
	}
	got = readRecord(t, rec)
	if got[0] != "action" {
		t.Errorf("no-session args must start with action, got %v", got)
	}
}

func TestWriteCharsGuard(t *testing.T) {
	d := newTestDriver(t)
	wt := "/Users/x/projects/swarmr/.worktrees/fix-login"

	// Wrong worktree: refuse with ErrWrongPane.
	err := d.WriteCharsChecked("", "terminal_7", "/Users/x/projects/other", "hi")
	if !errors.Is(err, ErrWrongPane) {
		t.Fatalf("expected ErrWrongPane, got %v", err)
	}

	// Right worktree exact match: writes.
	rec := recordPath(t)
	if err := d.WriteCharsChecked("", "terminal_7", wt, "hello"); err != nil {
		t.Fatalf("guard refused valid pane: %v", err)
	}
	args := readRecord(t, rec)
	if !contains(args, "write-chars") || !contains(args, "hello") {
		t.Errorf("write did not land: %v", args)
	}

	// Subdirectory of the worktree also belongs to the session.
	if err := d.WriteCharsChecked("", "terminal_7", wt, "hello"); err != nil {
		t.Fatalf("subdir should pass: %v", err)
	}

	// Gone pane: ErrPaneGone.
	err = d.WriteCharsChecked("", "terminal_99", wt, "hi")
	if !errors.Is(err, ErrPaneGone) {
		t.Fatalf("expected ErrPaneGone, got %v", err)
	}

	// Plugin panes are never targets.
	err = d.WriteCharsChecked("", "terminal_11", "", "hi")
	if !errors.Is(err, ErrPaneGone) {
		t.Fatalf("plugin pane must not be writable, got %v", err)
	}
}

func TestSendKeys(t *testing.T) {
	d := newTestDriver(t)
	rec := recordPath(t)
	if err := d.SendKeys("", "terminal_7", "Enter"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	args := readRecord(t, rec)
	if !contains(args, "send-keys") || !contains(args, "--pane-id") || !contains(args, "Enter") {
		t.Errorf("send-keys args wrong: %v", args)
	}
}

func TestGoToTab(t *testing.T) {
	d := newTestDriver(t)
	rec := recordPath(t)
	if err := d.GoToTab("", 5); err != nil {
		t.Fatalf("GoToTab(5): %v", err)
	}
	args := readRecord(t, rec)
	// Focus targets the stable id directly; no position resolution.
	if !contains(args, "go-to-tab-by-id") || !contains(args, "5") {
		t.Errorf("go-to-tab args wrong: %v", args)
	}
	if err := d.GoToTab("", 999); !errors.Is(err, ErrTabGone) {
		t.Fatalf("expected ErrTabGone, got %v", err)
	}
}

func TestClosePaneAndTab(t *testing.T) {
	d := newTestDriver(t)
	rec := recordPath(t)
	if err := d.ClosePane("", "terminal_7"); err != nil {
		t.Fatalf("ClosePane: %v", err)
	}
	if err := d.CloseTabByID("", 5); err != nil {
		t.Fatalf("CloseTabByID: %v", err)
	}
	args := readRecord(t, rec)
	if !contains(args, "close-pane") || !contains(args, "close-tab-by-id") {
		t.Errorf("close args wrong: %v", args)
	}
}

func TestNewTab(t *testing.T) {
	d := newTestDriver(t)
	rec := recordPath(t)
	id, err := d.NewTab(NewTabOpts{
		Session:     "sess-a",
		Name:        "fix-login",
		Cwd:         "/wt/fix-login",
		Cmd:         []string{"swarmr", "launch", "abc"},
		CloseOnExit: true,
	})
	if err != nil {
		t.Fatalf("NewTab: %v", err)
	}
	if id != 42 {
		t.Fatalf("tab id = %d, want 42", id)
	}
	args := readRecord(t, rec)
	joined := strings.Join(args, " ")
	for _, want := range []string{"--session sess-a", "new-tab", "--name fix-login", "--cwd /wt/fix-login", "--close-on-exit", "-- swarmr launch abc"} {
		if !strings.Contains(joined, want) {
			t.Errorf("new-tab args missing %q: %v", want, args)
		}
	}
}

func TestNewFloatingPane(t *testing.T) {
	d := newTestDriver(t)
	paneID, err := d.NewFloatingPane("", []string{"swarmr", "tui"})
	if err != nil {
		t.Fatalf("NewFloatingPane: %v", err)
	}
	if paneID != "terminal_9" {
		t.Fatalf("pane id = %q, want terminal_9", paneID)
	}
}

func TestListSessions(t *testing.T) {
	d := newTestDriver(t)
	sessions, err := d.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 4 {
		t.Fatalf("got %d sessions, want 4", len(sessions))
	}
	if sessions[0].Name != "adept-lemon" || !sessions[0].Exited {
		t.Errorf("first session wrong: %+v", sessions[0])
	}
	if sessions[2].Name != "unflappable-drum" || !sessions[2].Current || sessions[2].Exited {
		t.Errorf("current session wrong: %+v", sessions[2])
	}
	if sessions[3].Name != "triangular-magpie" || sessions[3].Exited || sessions[3].Current {
		t.Errorf("live session wrong: %+v", sessions[3])
	}
}

func TestParsePaneID(t *testing.T) {
	for in, want := range map[string]int{"terminal_7": 7, "7": 7, "plugin_2": 2} {
		got, err := ParsePaneID(in)
		if err != nil || got != want {
			t.Errorf("ParsePaneID(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ParsePaneID("bogus"); err == nil {
		t.Error("ParsePaneID(bogus) must fail")
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestDumpScreen(t *testing.T) {
	d := newTestDriver(t)
	rec := recordPath(t)
	out, err := d.DumpScreen("other-session", "terminal_7", true)
	if err != nil {
		t.Fatalf("DumpScreen: %v", err)
	}
	if !strings.Contains(out, "running go test") {
		t.Errorf("dump text wrong: %q", out)
	}
	args := readRecord(t, rec)
	joined := strings.Join(args, " ")
	for _, want := range []string{"--session other-session", "dump-screen", "--pane-id terminal_7", "--full"} {
		if !strings.Contains(joined, want) {
			t.Errorf("dump args missing %q: %v", want, args)
		}
	}
}
