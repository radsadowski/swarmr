package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"charm.land/lipgloss/v2"

	"charm.land/bubbletea/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

func TestBranchChooserFilteringNavigationAndCancel(t *testing.T) {
	rows := []Row{
		{Manifest: reviewSourceManifest("first", "first-kimchi", "/wt/first", manifest.StateWaiting)},
		{Manifest: reviewSourceManifest("busy", "busy-kimchi", "/wt/busy", manifest.StateRunning)},
	}
	missingConversation := reviewSourceManifest("missing", "", "/wt/missing", manifest.StateWaiting)
	missingWorktree := reviewSourceManifest("no-worktree", "id", "", manifest.StateWaiting)
	wrongAgent := reviewSourceManifest("other", "id", "/wt/other", manifest.StateWaiting)
	wrongAgent.Agent.Kind = "other"
	child := reviewSourceManifest("child", "id", "/wt/child", manifest.StateWaiting)
	child.ReviewOfSessionID = "first"
	rows = append(rows,
		Row{Manifest: missingConversation},
		Row{Manifest: missingWorktree},
		Row{Manifest: wrongAgent},
		Row{Manifest: child},
	)
	m := Model{rows: rows, selected: "busy", theme: newTheme(config.Default())}

	opened, _ := m.handleKey("b")
	m = opened.(Model)
	if m.mode != modeBranch || len(m.branchRows) != 2 {
		t.Fatalf("mode=%v candidates=%d", m.mode, len(m.branchRows))
	}
	if m.branchIndex != 1 || m.branchRows[1].Manifest.SessionID != "busy" {
		t.Errorf("initial cursor = %d", m.branchIndex)
	}
	moved, _ := m.branchKey("j")
	m = moved.(Model)
	if m.branchIndex != 1 {
		t.Error("moving below the final source must be a no-op")
	}
	moved, _ = m.branchKey("g")
	m = moved.(Model)
	if m.branchIndex != 0 {
		t.Error("g must select the first source")
	}
	moved, _ = m.branchKey("end")
	m = moved.(Model)
	if m.branchIndex != 1 {
		t.Error("end must select the final source")
	}
	moved, _ = m.branchKey("k")
	m = moved.(Model)
	if m.branchIndex != 0 {
		t.Error("k must move up")
	}
	canceled, _ := m.branchKey("esc")
	m = canceled.(Model)
	if m.mode != modeList || m.selected != "busy" {
		t.Errorf("cancel changed the list: mode=%v selected=%q", m.mode, m.selected)
	}
}

func TestBranchChooserEmptyAndRendering(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), widthC: 40, heightC: 8}
	opened, _ := m.startBranchChooser()
	m = opened.(Model)
	if got := m.renderBranch(8); !strings.Contains(got, "no sessions") {
		t.Errorf("empty rendering = %q", got)
	}
	_, cmd := m.branchKey("enter")
	if cmd == nil {
		t.Fatal("empty Enter must give feedback")
	}
	if got := cmd().(actionMsg).note; got != "no sessions available to branch" {
		t.Errorf("empty note = %q", got)
	}

	long := reviewSourceManifest(strings.Repeat("slug-", 30), "id", "/wt/long", manifest.StateWaiting)
	long.Project.Name = strings.Repeat("project-", 20)
	long.Worktree.Branch = "prefix/" + strings.Repeat("branch-", 30)
	m.branchRows = []Row{{Manifest: long}}
	m.branchIndex = 0
	rendered := m.renderBranch(8)
	if !strings.Contains(rendered, "…") {
		t.Errorf("long labels were not truncated: %q", rendered)
	}
	for _, line := range strings.Split(rendered, "\n") {
		if width := ansi.StringWidth(line); width > 38 {
			t.Errorf("line exceeds 38 cells (%d): %q", width, line)
		}
	}
	m.widthC = 8
	m.heightC = 4
	_ = m.renderBranch(4)
}

func TestBranchFooterAndHelp(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), mode: modeBranch}
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "name") {
		t.Errorf("branch chooser footer = %q", got)
	}
	m.branchStage = 1
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "branch") {
		t.Errorf("naming footer = %q", got)
	}
	m.branchStage = 0
	if got := m.renderHelp(40); !strings.Contains(got, "branch a session: fork the conversation") {
		t.Errorf("help lacks branch binding: %q", got)
	}
	m.mode = modeList
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "b branch") {
		t.Errorf("list footer = %q", got)
	}
}

// branchSourceFixture builds a real git repo and one source session in
// it, so BranchFrom can cut a real worktree. It reuses the session
// manager, the same as production wiring does.
func branchSourceFixture(t *testing.T) (*manifest.Store, *session.Manager, *fakeDriver, *manifest.Manifest) {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")

	store := manifest.NewStoreAt(t.TempDir())
	driver := &fakeDriver{}
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	mgr.SetLookPath(func(string) (string, error) { return "/fake/kimchi", nil })
	mgr.SetExePath(func() (string, error) { return "/opt/swarmr", nil })
	source, err := mgr.Create(session.CreateOpts{Root: root, Slug: "fix-login"})
	if err != nil {
		t.Fatal(err)
	}
	source.Agent.KimchiSessionID = "source-kimchi"
	source.MarkState(manifest.StateWaiting, "test", time.Now())
	if err := store.Save(source); err != nil {
		t.Fatal(err)
	}
	return store, mgr, driver, source
}

func TestBranchCommandEndToEnd(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, mgr, driver, source := branchSourceFixture(t)
	var forkSource, forkCwd string
	mgr.SetReviewForker(session.ReviewForkFunc(func(_ context.Context, sourceID, cwd string) (string, error) {
		forkSource, forkCwd = sourceID, cwd
		return "branch-kimchi-tui", nil
	}))
	cfg := config.Default()
	m := New(store, driver, mgr, cfg, "")
	m.widthC = 80
	m.rows = []Row{{Manifest: *source, Live: true}}
	m.selected = source.SessionID

	opened, _ := m.handleKey("b")
	m = opened.(Model)
	if m.mode != modeBranch || len(m.branchRows) != 1 {
		t.Fatalf("mode=%v candidates=%d", m.mode, len(m.branchRows))
	}
	named, _ := m.branchKey("enter")
	m = named.(Model)
	if m.branchStage != 1 {
		t.Fatalf("stage = %d, want the naming stage", m.branchStage)
	}
	if got := m.branchSlugInput.Value(); got != "fix-login-2" {
		t.Errorf("prefill = %q, want the manager suggestion", got)
	}
	submitted, cmd := m.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = submitted.(Model)
	if m.mode != modeList || cmd == nil {
		t.Fatalf("submit mode=%v cmd=%v", m.mode, cmd)
	}
	result, note, found := runBranchBatch(cmd)
	if !found || result.err != nil {
		t.Fatalf("branch result = %+v, error = %v", result, result.err)
	}
	if !strings.Contains(note.note, "branching fix-login as fix-login-2") {
		t.Errorf("in-progress note = %q", note.note)
	}
	if result.mf.Slug != "fix-login-2" || result.mf.BranchedFromSessionID != source.SessionID {
		t.Errorf("branch child = %+v", result.mf)
	}
	if result.mf.Agent.KimchiSessionID != "branch-kimchi-tui" {
		t.Errorf("child agent = %+v", result.mf.Agent)
	}
	if forkSource != "source-kimchi" || forkCwd != source.Worktree.Path {
		t.Errorf("fork arguments = %q, %q", forkSource, forkCwd)
	}
	if len(driver.newTabCalls) != 2 {
		t.Fatalf("NewTab calls = %d, want one create and one branch", len(driver.newTabCalls))
	}
	branchTab := driver.newTabCalls[1]
	if branchTab.Cwd != result.mf.Worktree.Path || branchTab.Name != "fix-login-2" {
		t.Errorf("branch tab = %+v", branchTab)
	}

	updated, refresh := m.Update(result)
	m = updated.(Model)
	if refresh == nil {
		t.Fatal("branch completion must refresh the main list")
	}
	if got := m.toastLine(); !strings.Contains(got, "branched fix-login-2") {
		t.Errorf("success toast did not render: %q", got)
	}
	if m.selected != result.mf.SessionID {
		t.Errorf("selection after branch = %q", m.selected)
	}
	if m.note != "branched fix-login-2" {
		t.Errorf("note = %q", m.note)
	}
	refreshed, _ := m.Update(refresh())
	m = refreshed.(Model)
	if len(m.rows) != 2 {
		t.Fatalf("main list rows = %d, want source and branch", len(m.rows))
	}
}

func TestBranchDoneToastVisibility(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), widthC: 80}

	updated, _ := m.Update(branchDoneMsg{err: errors.New("fork failed: acp down")})
	m = updated.(Model)
	if got := m.toastLine(); !strings.Contains(got, "fork failed") {
		t.Errorf("error toast did not render: %q", got)
	}

	child := reviewSourceManifest("fix-login-2", "branch-kimchi", "/wt/fix-login-2", manifest.StateIdle)
	updated, _ = m.Update(branchDoneMsg{mf: &child})
	m = updated.(Model)
	if got := m.toastLine(); !strings.Contains(got, "branched fix-login-2") {
		t.Errorf("success toast did not render: %q", got)
	}
}

// runBranchBatch unwraps the batch that submitBranch returns: one
// in-progress note and one branch result.
func runBranchBatch(cmd tea.Cmd) (branchDoneMsg, actionMsg, bool) {
	var done branchDoneMsg
	var note actionMsg
	haveDone := false
	for _, c := range cmd().(tea.BatchMsg) {
		switch msg := c().(type) {
		case branchDoneMsg:
			done, haveDone = msg, true
		case actionMsg:
			note = msg
		}
	}
	return done, note, haveDone
}

func TestBranchNameStage(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, mgr, driver, source := branchSourceFixture(t)
	mgr.SetReviewForker(session.ReviewForkFunc(func(_ context.Context, _, _ string) (string, error) {
		return "renamed-kimchi", nil
	}))
	m := New(store, driver, mgr, config.Default(), "")
	m.widthC = 80
	m.rows = []Row{{Manifest: *source}}
	m.selected = source.SessionID

	opened, _ := m.handleKey("b")
	m = opened.(Model)
	named, _ := m.branchKey("enter")
	m = named.(Model)
	if m.branchStage != 1 {
		t.Fatalf("stage = %d, want the naming stage", m.branchStage)
	}
	m.branchSlugInput.SetValue("renamed-branch")
	submitted, cmd := m.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = submitted.(Model)
	result, _, found := runBranchBatch(cmd)
	if !found || result.err != nil {
		t.Fatalf("branch result = %+v, error = %v", result, result.err)
	}
	if result.mf.Slug != "renamed-branch" || result.mf.Worktree.Branch != "swarmr/renamed-branch" {
		t.Errorf("child = %+v", result.mf)
	}
	if _, err := os.Stat(filepath.Join(source.Project.Root, ".worktrees", "renamed-branch")); err != nil {
		t.Errorf("renamed worktree missing: %v", err)
	}
	saved, err := store.Load(result.mf.ProjectKey(), result.mf.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Agent.KimchiSessionID != "renamed-kimchi" {
		t.Errorf("saved child agent = %+v", saved.Agent)
	}
}

func TestBranchNameStageEscape(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, mgr, driver, source := branchSourceFixture(t)
	m := New(store, driver, mgr, config.Default(), "")
	m.rows = []Row{{Manifest: *source}}
	m.selected = source.SessionID

	opened, _ := m.handleKey("b")
	m = opened.(Model)
	named, _ := m.branchKey("enter")
	m = named.(Model)
	if m.branchStage != 1 {
		t.Fatalf("stage = %d, want the naming stage", m.branchStage)
	}
	back, _ := m.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = back.(Model)
	if m.branchStage != 0 || m.mode != modeBranch {
		t.Fatalf("esc did not return to the source list: stage=%d mode=%v", m.branchStage, m.mode)
	}
	canceled, _ := m.branchKey("esc")
	m = canceled.(Model)
	if m.mode != modeList {
		t.Fatalf("mode = %v, want the list", m.mode)
	}
}

func TestBranchListMarker(t *testing.T) {
	src := reviewSourceManifest("source", "source-kimchi", "/wt/source", manifest.StateWaiting)
	child := reviewSourceManifest("child", "child-kimchi", "/wt/child", manifest.StateIdle)
	child.BranchedFromSessionID = "source"
	m := Model{theme: newTheme(config.Default()), rows: []Row{{Manifest: src}, {Manifest: child}}}
	m.selectAt(1)
	list := ansi.Strip(m.renderList(60, 12))
	if !strings.Contains(list, "child ⎇") || strings.Contains(list, "source ⎇") {
		t.Errorf("fork marker missing or misplaced: %q", list)
	}
	for _, line := range strings.Split(list, "\n") {
		if width := ansi.StringWidth(line); line != "" && width > 60 {
			t.Errorf("row exceeds panel width (%d): %q", width, line)
		}
	}
	// The selected fork row still paints its bar across the full width.
	if got := lipgloss.Width(m.renderRow(m.rows[1], true, 60)); got != 60 {
		t.Errorf("selected fork row width = %d, want 60", got)
	}
}

func TestBranchDetailShowsLineage(t *testing.T) {
	src := reviewSourceManifest("source", "source-kimchi", "/wt/source", manifest.StateWaiting)
	child := reviewSourceManifest("child", "child-kimchi", "/wt/child", manifest.StateIdle)
	child.BranchedFromSessionID = "source"
	m := Model{
		theme:   newTheme(config.Default()),
		widthC:  60,
		heightC: 24,
		rows:    []Row{{Manifest: src}, {Manifest: child}},
	}
	m.selected = "child"
	got := m.renderDetail(60, 24)
	if !strings.Contains(ansi.Strip(got), "branched from") || !strings.Contains(ansi.Strip(got), "source (swarmr/source)") {
		t.Errorf("detail lacks lineage: %q", got)
	}
}
