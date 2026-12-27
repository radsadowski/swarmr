package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"swarmr/internal/config"

	"swarmr/internal/gc"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// paneWithCwd builds a pane fixture with a cwd (for the wrong-pane guard).
func paneWithCwd(id int, tabID int, cwd string) zellij.Pane {
	p := pane(id, "z", tabID, false)
	p.PaneCwd = cwd
	return p
}

func newActionModel(t *testing.T, store *manifest.Store, drv *fakeDriver) Model {
	cfg := config.Default()
	root := findRepoRoot(t)
	mgr := session.New(store, drv, cfg)
	return New(store, drv, mgr, cfg, root)
}

// findRepoRoot walks up to the swarmr repo (tests run in package dirs).
func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func TestCreateFlow(t *testing.T) {
	root := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	t.Setenv("SWARMR_TEST_ROOT", root)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, root)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)
	if mm.mode != modeCreate {
		t.Fatalf("n must open the create form, mode=%v", mm.mode)
	}
	mm.createInput.SetValue("Fix Login!")
	m3, cmd := mm.submitCreate()
	mm = m3.(Model)
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	msg := cmd()
	done, ok := msg.(createDoneMsg)
	if !ok {
		t.Fatalf("expected createDoneMsg, got %T", msg)
	}
	if done.err != nil {
		t.Fatalf("create failed: %v", done.err)
	}
	if done.mf.Slug != "fix-login" {
		t.Errorf("slug = %q", done.mf.Slug)
	}
	if len(drv.newTabCalls) != 1 || drv.newTabCalls[0].Name != "fix-login" {
		t.Errorf("tab not created: %+v", drv.newTabCalls)
	}
	all, _ := store.List()
	if len(all) != 1 || all[0].Status.State != manifest.StateIdle {
		t.Errorf("manifest wrong: %+v", all)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "fix-login")); err != nil {
		t.Errorf("worktree missing: %v", err)
	}
}

func TestSendPromptFlow(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	wt := "/wt/fix-login"
	mf := row("s1", "p", "fix-login", "z", "terminal_7", 3)
	mf.Worktree.Path = wt
	mf.Zellij.Session = "z"
	if err := store.Save(&mf); err != nil {
		t.Fatal(err)
	}
	drv := &fakeDriver{panes: map[string][]zellij.Pane{
		"z": {paneWithCwd(7, 3, wt)},
	}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)

	m2, _ := m.handleKey("s")
	mm := m2.(Model)
	if mm.mode != modePrompt {
		t.Fatalf("s must open the prompt input, mode=%v", mm.mode)
	}
	mm.promptInput.SetValue("run the tests please")
	m3, cmd := mm.submitPrompt()
	mm = m3.(Model)
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	msg := cmd()
	if am, ok := msg.(actionMsg); ok && am.err != nil {
		t.Fatalf("send failed: %v", am.err)
	}
	if len(drv.writes) != 1 || !strings.Contains(drv.writes[0], "terminal_7") || !strings.Contains(drv.writes[0], "run the tests") {
		t.Errorf("write not recorded: %+v", drv.writes)
	}
	if !contains(drv.keysSent, "Enter") {
		t.Errorf("Enter not sent: %+v", drv.keysSent)
	}
}

func TestSendPromptGuardRefuses(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	mf := row("s1", "p", "fix-login", "z", "terminal_7", 3)
	mf.Worktree.Path = "/wt/fix-login"
	store.Save(&mf)
	drv := &fakeDriver{panes: map[string][]zellij.Pane{
		// Pane cwd no longer matches the worktree.
		"z": {paneWithCwd(7, 3, "/somewhere/else")},
	}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)
	m2, _ := m.handleKey("s")
	mm := m2.(Model)
	mm.promptInput.SetValue("oops")
	m3, cmd := mm.submitPrompt()
	if cmd == nil {
		t.Fatal("expected command")
	}
	msg := cmd()
	am, ok := msg.(actionMsg)
	if !ok || am.err == nil {
		t.Fatalf("guard must refuse: got %T %+v", msg, msg)
	}
	if len(drv.writes) != 0 {
		t.Errorf("nothing must be written: %+v", drv.writes)
	}
	_ = m3
}

func TestKillDialog(t *testing.T) {
	root := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, root)
	// Prepare a session directly through the manager.
	mgr := session.New(store, drv, cfg)
	mf, err := mgr.Create(session.CreateOpts{Root: root, Slug: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Zellij.PaneID = "terminal_4"
	store.Save(mf)
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)

	m2, _ := m.handleKey("x")
	mm := m2.(Model)
	if mm.mode != modeKill || len(killChoices) != 3 {
		t.Fatalf("x must open the 3-choice dialog, mode=%v", mm.mode)
	}
	// Choose "keep worktree and branch" (index 1).
	m3, _ := mm.killMove(1)
	mm = m3.(Model)
	m4, cmd := mm.confirmKill()
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	_ = m4
	// Run the batched commands until no messages remain.
	msg := cmd()
	if batch, ok := msg.(interface{ String() string }); ok {
		_ = batch
	}
	// The kill command ran inside the batch; verify the effects directly.
	saved, err := store.Load(mf.ProjectKey(), mf.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status.State != manifest.StateDead {
		t.Errorf("session must be dead, got %s", saved.Status.State)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "s1")); err != nil {
		t.Error("worktree must survive CleanupKeepWorktree")
	}
	if !contains(drv.closedPanes, "terminal_4") {
		t.Errorf("pane not closed: %+v", drv.closedPanes)
	}
}

func TestGcView(t *testing.T) {
	root := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, root)

	// Dead manifest: gc candidate.
	mf := row("s1", "proj", "gone", "z", "terminal_1", 1)
	mf.Project.Root = root
	mf.Status.State = manifest.StateDead
	mf.Status.Reason = "closed"
	store.Save(&mf)

	// Orphan worktree: exists on disk, referenced by no manifest.
	mgr := session.New(store, drv, cfg)
	if _, err := mgr.Create(session.CreateOpts{Root: root, Slug: "orphan"}); err != nil {
		t.Fatal(err)
	}
	all, _ := store.List()
	for _, m2 := range all {
		if m2.Slug == "orphan" {
			if err := store.Delete(m2.ProjectKey(), m2.SessionID); err != nil {
				t.Fatal(err)
			}
		}
	}

	m2, _ := m.handleKey("G")
	mm := m2.(Model)
	if mm.mode != modeGC {
		t.Fatalf("G must open gc, mode=%v items=%d", mm.mode, len(mm.gcItems))
	}
	if len(mm.gcItems) < 2 {
		t.Fatalf("expected dead manifest + orphan worktree, got %+v", mm.gcItems)
	}
	kinds := map[gc.Kind]bool{}
	for _, it := range mm.gcItems {
		kinds[it.Kind] = true
	}
	if !kinds[gc.ManifestKind] || !kinds[gc.WorktreeKind] {
		t.Errorf("both item kinds expected: %+v", mm.gcItems)
	}

	// Enter removes the selected item only.
	before := len(mm.gcItems)
	m3, cmd := mm.confirmGC()
	_ = m3
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	if msg := cmd(); msg != nil {
		if am, ok := msg.(actionMsg); ok && am.err != nil {
			t.Fatalf("gc remove failed: %v", am.err)
		}
	}
	after, _ := gc.Collect(m.deps.store, m.deps.mgr, m.deps.cfg)
	if len(after) != before-1 {
		t.Errorf("gc must remove exactly the selected item: %d -> %d", before, len(after))
	}
	if containsGCManifest(after, "gone") {
		t.Error("selected dead manifest must be removed")
	}
	if !containsGCWorktree(after, "orphan") {
		t.Errorf("the unselected item must remain: %+v", after)
	}
}

func TestFormsRenderInput(t *testing.T) {
	// Regression: the create/prompt/filter inputs were functional but
	// never rendered, so typed text was invisible.
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.widthC, m.heightC = 100, 30

	m2, _ := m.handleKey("n")
	mm := m2.(Model)
	mm.createInput.SetValue("fix-login")
	if content := mm.View().Content; !strings.Contains(content, "fix-login") {
		t.Error("create form must echo the typed name")
	}

	m3, _ := mm.handleKey("q")
	_ = m3
	mm.mode = modePrompt
	mm.promptInput.SetValue("run tests")
	if content := mm.View().Content; !strings.Contains(content, "run tests") {
		t.Error("prompt form must echo the typed prompt")
	}

	mm.mode = modeFilter
	mm.filterInput.SetValue("api")
	if content := mm.View().Content; !strings.Contains(content, "api") {
		t.Error("filter bar must echo the typed filter")
	}
}

func containsGCManifest(items []gc.Item, slug string) bool {
	for _, it := range items {
		if it.Kind == gc.ManifestKind && strings.Contains(it.Label, slug) {
			return true
		}
	}
	return false
}

func containsGCWorktree(items []gc.Item, slug string) bool {
	for _, it := range items {
		if it.Kind == gc.WorktreeKind && strings.Contains(it.Label, slug) {
			return true
		}
	}
	return false
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestCreateFormProjectBaseDesc(t *testing.T) {
	repoA := initRepoDir(t)
	exec.Command("git", "-C", repoA, "branch", "feature", "main").Run()
	repoB := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoB)

	// Record repoA as a known project (root marker file).
	marker := &manifest.Manifest{SessionID: "seed", Slug: "seed", Project: manifest.Project{Root: repoA, Name: "a"}}
	if err := store.Save(marker); err != nil {
		t.Fatal(err)
	}

	m2, _ := m.handleKey("n")
	mm := m2.(Model)
	if len(mm.createProjects) != 2 {
		t.Fatalf("project choices = %v, want both repos", mm.createProjects)
	}
	if mm.createProjects[0] != repoB {
		t.Errorf("dashboard project must be first: %v", mm.createProjects)
	}

	// Move to the project field (name -> desc -> project) and cycle to repoA.
	m3, _ := mm.createFieldMove(1)
	mm = m3.(Model)
	if mm.createField != fieldDesc {
		t.Fatalf("field = %d, want desc", mm.createField)
	}
	m3b, _ := mm.createFieldMove(1)
	mm = m3b.(Model)
	if mm.createField != fieldProject {
		t.Fatalf("field = %d, want project", mm.createField)
	}
	m4, _ := mm.createProjectCycle(1)
	mm = m4.(Model)
	if mm.createProjects[mm.createProjIndex] != repoA {
		t.Errorf("cycling must reach repoA")
	}
	// Branches reloaded for repoA: default first, then feature.
	if len(mm.createBranches) != 2 || mm.createBranches[0] != "main" || mm.createBranches[1] != "feature" {
		t.Errorf("branches = %v", mm.createBranches)
	}

	// Base field: cycle to feature.
	m5, _ := mm.createFieldMove(1)
	mm = m5.(Model)
	m6, _ := mm.createBranchCycle(1)
	mm = m6.(Model)
	if mm.createBranches[mm.createBranchIdx] != "feature" {
		t.Errorf("base choice = %s", mm.createBranchLabel())
	}

	// Back to name, fill name + desc, submit.
	m7, _ := mm.createFieldMove(1) // wraps to name
	mm = m7.(Model)
	mm.createInput.SetValue("Fix It")
	mm.createDescInput.SetValue("desc from form")
	m8, cmd := mm.submitCreate()
	mm = m8.(Model)
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	msg := cmd()
	done, ok := msg.(createDoneMsg)
	if !ok {
		t.Fatalf("expected createDoneMsg, got %T", msg)
	}
	if done.err != nil {
		t.Fatalf("create failed: %v", done.err)
	}
	if done.mf.Project.Root != repoA {
		t.Errorf("created in %s, want repoA", done.mf.Project.Root)
	}
	if done.mf.Worktree.Base != "feature" {
		t.Errorf("base = %q, want feature", done.mf.Worktree.Base)
	}
	if done.mf.Description != "desc from form" {
		t.Errorf("description = %q", done.mf.Description)
	}
}

func TestInspectView(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{
		panes:    map[string][]zellij.Pane{"z": {pane(7, "z", 3, false)}},
		dumpText: "line one\nline two\n> agent is thinking",
	}
	mf := row("s1", "p", "fix-login", "z", "terminal_7", 3)
	mf.LogEvent(manifest.EventEntry{At: time.Now(), Event: "UserPromptSubmit", Reason: "prompt submitted"})
	store.Save(&mf)

	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)
	m.widthC, m.heightC = 100, 30

	m2, _ := m.handleKey("i")
	mm := m2.(Model)
	if mm.mode != modeInspect {
		t.Fatalf("i must open inspect, mode=%v", mm.mode)
	}
	// Run the inspect command: fake dump + manifest events land in the view.
	cmd := mm.inspectCmd()
	im, ok := cmd().(inspectMsg)
	if !ok {
		t.Fatalf("expected inspectMsg, got %T", cmd())
	}
	if !strings.Contains(im.screen, "agent is thinking") {
		t.Errorf("dump text missing: %q", im.screen)
	}
	if !strings.Contains(strings.Join(drv.dumps, ","), "z/terminal_7") {
		t.Errorf("dump targeted the wrong pane: %+v", drv.dumps)
	}
	mm.inspectScreen = im.screen
	content := mm.renderInspect(30)
	if !strings.Contains(content, "agent is thinking") {
		t.Error("inspect view must show the pane dump")
	}
	if !strings.Contains(content, "UserPromptSubmit") {
		t.Error("inspect view must show the activity timeline")
	}
	if !strings.Contains(content, "fix-login") {
		t.Error("inspect view must show the session slug")
	}

	// Scroll: k moves into history, j returns to the tail.
	m3, _ := mm.inspectScroll(-1) // k => older? delta -1 hides newer lines
	_ = m3
	m4, _ := mm.inspectScroll(1) // back to tail
	mm = m4.(Model)
	if mm.inspectOffset != 0 {
		t.Errorf("scroll must clamp back to the tail: %d", mm.inspectOffset)
	}

	// Esc returns to the list.
	m5, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	mm = m5.(Model)
	if mm.mode != modeList {
		t.Errorf("esc must leave inspect, mode=%v", mm.mode)
	}
}
