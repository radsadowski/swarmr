package tui

import (
	"fmt"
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

// runCreate runs the batch that submitCreate returns and returns the
// result. The batch holds the create command and the progress wait
// command; the create command runs first, so the progress channel is
// closed when the wait command reads it.
func runCreate(t *testing.T, cmd tea.Cmd) createDoneMsg {
	t.Helper()
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("submitCreate must return a batch")
	}
	for _, c := range batch {
		if c == nil {
			continue
		}
		if done, ok := c().(createDoneMsg); ok {
			return done
		}
	}
	t.Fatal("no createDoneMsg in the batch")
	return createDoneMsg{}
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
	if mm.mode != modeCreating {
		t.Fatalf("submit must open the progress modal, mode=%v", mm.mode)
	}
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	done := runCreate(t, cmd)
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

func TestSourcePromptBlockedUntilReviewDead(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	wt := "/wt/fix-login"
	source := row("s1", "p", "fix-login", "z", "terminal_7", 3)
	source.Worktree.Path = wt
	source.Status.State = manifest.StateWaiting
	child := row("r1", "p", "fix-login-review", "z", "terminal_8", 4)
	child.Worktree = source.Worktree
	child.ReviewOfSessionID = source.SessionID
	child.Status.State = manifest.StateWaiting
	for _, mf := range []*manifest.Manifest{&source, &child} {
		if err := store.Save(mf); err != nil {
			t.Fatal(err)
		}
	}
	drv := &fakeDriver{panes: map[string][]zellij.Pane{
		"z": {paneWithCwd(7, 3, wt), paneWithCwd(8, 4, wt)},
	}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selected = source.SessionID

	m2, startCmd := m.handleKey("s")
	mm := m2.(Model)
	if mm.mode != modeList || startCmd == nil {
		t.Fatalf("blocked start mode=%v cmd=%v", mm.mode, startCmd)
	}
	startMsg := startCmd().(actionMsg)
	if !strings.Contains(startMsg.note, child.Slug) {
		t.Errorf("blocked prompt note = %q", startMsg.note)
	}
	if len(drv.writes) != 0 {
		t.Fatalf("prompt written during review: %+v", drv.writes)
	}

	// Submit directly to cover a review that starts while the form is open.
	mm = m
	mm.mode = modePrompt
	mm.promptInput.SetValue("change files")
	_, submitCmd := mm.submitPrompt()
	if submitCmd == nil {
		t.Fatal("blocked submit must return a command")
	}
	msg := submitCmd().(actionMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), child.Slug) {
		t.Fatalf("blocked submit = %+v", msg)
	}
	if len(drv.writes) != 0 || len(drv.keysSent) != 0 {
		t.Fatalf("blocked submit had side effects: %+v %+v", drv.writes, drv.keysSent)
	}

	child.MarkState(manifest.StateDead, "closed", time.Now())
	if err := store.Save(&child); err != nil {
		t.Fatal(err)
	}
	drv.panes["z"] = []zellij.Pane{paneWithCwd(7, 3, wt)}
	m.rows, _ = Reconcile(store, drv)
	m.selected = source.SessionID
	m2, _ = m.handleKey("s")
	mm = m2.(Model)
	if mm.mode != modePrompt {
		t.Fatalf("dead review must unblock prompt, mode=%v", mm.mode)
	}
	mm.promptInput.SetValue("continue source work")
	_, submitCmd = mm.submitPrompt()
	msg = submitCmd().(actionMsg)
	if msg.err != nil {
		t.Fatalf("prompt after review closed: %v", msg.err)
	}
	if len(drv.writes) != 1 || len(drv.keysSent) != 1 {
		t.Errorf("unblocked prompt effects: %+v %+v", drv.writes, drv.keysSent)
	}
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
	if mm.mode != modeKill || len(killChoices) != 4 {
		t.Fatalf("x must open the 4-choice dialog, mode=%v", mm.mode)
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

	// Enter removes the selected item only, and the modal shows the log.
	before := len(mm.gcItems)
	started, cmd := mm.confirmGC()
	mm = started.(Model)
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	if !mm.gcBusy {
		t.Fatal("confirm must start the removal pass")
	}
	mm = driveGC(t, mm, cmd)
	if mm.mode != modeGC || mm.gcBusy {
		t.Fatalf("result log must stay open after the pass, mode=%v busy=%v", mm.mode, mm.gcBusy)
	}
	if box := mm.renderGC(20); !strings.Contains(box, "removed 1 item") {
		t.Errorf("result log must show the summary: %q", box)
	}
	closed, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if closed.(Model).mode != modeList {
		t.Error("esc must close the result log")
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

// gcTestModel builds a model with one orphan worktree and dead manifests.
func gcTestModel(t *testing.T, deadSlugs ...string) (Model, *manifest.Store, *fakeDriver, config.Config, string) {
	t.Helper()
	root := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, root)

	for _, slug := range deadSlugs {
		mf := row(slug, "proj", slug, "z", "terminal_1", 1)
		mf.Project.Root = root
		mf.Worktree.Path = filepath.Join(root, ".worktrees", slug)
		mf.Status.State = manifest.StateDead
		mf.Status.Reason = "closed"
		if err := store.Save(&mf); err != nil {
			t.Fatal(err)
		}
	}
	mgr := session.New(store, drv, cfg)
	if _, err := mgr.Create(session.CreateOpts{Root: root, Slug: "orphan"}); err != nil {
		t.Fatal(err)
	}
	all, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range all {
		if mf.Slug == "orphan" {
			if err := store.Delete(mf.ProjectKey(), mf.SessionID); err != nil {
				t.Fatal(err)
			}
		}
	}
	return m, store, drv, cfg, root
}

// gcTestIndex finds the gc item index whose label contains sub.
func gcTestIndex(t *testing.T, items []gc.Item, sub string) int {
	t.Helper()
	for i, it := range items {
		if strings.Contains(it.Label, sub) {
			return i
		}
	}
	t.Fatalf("no gc item for %q: %+v", sub, items)
	return -1
}

// driveGC feeds the gc removal commands and their messages through
// Update until the pass ends. Spinner ticks are dropped, because the
// tick reschedules itself forever.
func driveGC(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			for _, sub := range msg {
				run(sub)
			}
		case gcTickMsg:
			// The spinner tick reschedules itself; tests ignore it.
		default:
			next, nextCmd := m.Update(msg)
			m = next.(Model)
			run(nextCmd)
		}
	}
	run(cmd)
	return m
}

func TestGcMultiSelect(t *testing.T) {
	m, store, drv, cfg, _ := gcTestModel(t, "dead-a", "dead-b")
	m2, _ := m.handleKey("G")
	mm := m2.(Model)
	if mm.mode != modeGC {
		t.Fatalf("G must open gc, mode=%v items=%d", mm.mode, len(mm.gcItems))
	}
	if len(mm.gcItems) != 3 {
		t.Fatalf("expected 2 dead manifests + 1 orphan worktree, got %+v", mm.gcItems)
	}

	// a marks all items, a again clears the marks.
	ma, _ := mm.handleModeKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	mm = ma.(Model)
	if n := len(mm.gcMarkedItems()); n != 3 {
		t.Fatalf("a must mark all items: %d", n)
	}
	ma2, _ := mm.handleModeKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	mm = ma2.(Model)
	if n := len(mm.gcMarkedItems()); n != 0 {
		t.Fatalf("a must clear the marks when all are marked: %d", n)
	}

	// space marks the two dead manifests.
	for _, slug := range []string{"dead-a", "dead-b"} {
		mm.gcIndex = gcTestIndex(t, mm.gcItems, slug)
		mu, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeySpace})
		mm = mu.(Model)
	}
	if n := len(mm.gcMarkedItems()); n != 2 {
		t.Fatalf("space must mark 2 items: %d", n)
	}
	box := mm.renderGC(20)
	if strings.Count(box, "[x] ") != 2 {
		t.Errorf("render must mark 2 items: %q", box)
	}
	if !strings.Contains(box, "Enter removes the 2 marked items") {
		t.Errorf("hint must show the marked count: %q", box)
	}

	// Enter starts the removal pass: the loader names the progress, and
	// keys other than esc are ignored until the pass ends.
	me, cmd := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm = me.(Model)
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	if !mm.gcBusy {
		t.Fatal("Enter must start the removal pass")
	}
	if box := mm.renderGC(20); !strings.Contains(box, "removing 1/2") {
		t.Errorf("loader must name the progress: %q", box)
	}
	blocked, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !blocked.(Model).gcBusy || blocked.(Model).gcDone != 0 {
		t.Error("Enter during the pass must not start a second pass")
	}
	mm = driveGC(t, mm, cmd)
	if mm.gcBusy {
		t.Error("pass must finish")
	}
	if mm.mode != modeGC {
		t.Errorf("result log must stay open, mode=%v", mm.mode)
	}
	if len(mm.gcLog) != 2 {
		t.Errorf("log must hold 2 results, got %d", len(mm.gcLog))
	}
	// The removed items leave the list at once; the cache is collected
	// again when the pass ends.
	if len(mm.gcItems) != 1 || !containsGCWorktree(mm.gcItems, "orphan") {
		t.Errorf("gc list must refresh to the remaining item: %+v", mm.gcItems)
	}
	box = mm.renderGC(20)
	if strings.Count(box, "✓ ") < 2 || !strings.Contains(box, "removed 2 items") {
		t.Errorf("result log must list both removals: %q", box)
	}
	mc, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if mc.(Model).mode != modeList {
		t.Error("esc must close the result log")
	}
	after, err := gc.Collect(store, session.New(store, drv, cfg), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || !containsGCWorktree(after, "orphan") {
		t.Errorf("only the unmarked orphan worktree must remain: %+v", after)
	}
	if containsGCManifest(after, "dead-a") || containsGCManifest(after, "dead-b") {
		t.Errorf("both marked dead manifests must be removed: %+v", after)
	}
}

func TestGcMultiSelectContinuesAfterFailure(t *testing.T) {
	m, store, drv, cfg, root := gcTestModel(t, "dead-a")
	// A stale source with a live review refuses its own removal.
	old := time.Now().UTC().Add(-2 * time.Hour)
	source := row("source-stale", "proj", "source-stale", "z", "terminal_2", 2)
	source.Project.Root = root
	source.Worktree.Path = filepath.Join(root, ".worktrees", "source-stale")
	source.Status = manifest.Status{State: manifest.StateWaiting, LastEventAt: old}
	source.UpdatedAt = old
	if err := store.Save(&source); err != nil {
		t.Fatal(err)
	}
	child := row("source-stale-review", "proj", "source-stale-review", "z", "terminal_3", 3)
	child.Project.Root = root
	child.Worktree.Path = source.Worktree.Path
	child.ReviewOfSessionID = source.SessionID
	child.Status.State = manifest.StateWaiting
	if err := store.Save(&child); err != nil {
		t.Fatal(err)
	}

	m2, _ := m.handleKey("G")
	mm := m2.(Model)
	mm.gcIndex = gcTestIndex(t, mm.gcItems, "dead-a")
	mt, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeySpace})
	mm = mt.(Model)
	mm.gcIndex = gcTestIndex(t, mm.gcItems, "source-stale")
	mt2, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeySpace})
	mm = mt2.(Model)

	started, cmd := mm.confirmGC()
	mm = started.(Model)
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	mm = driveGC(t, mm, cmd)
	if mm.gcBusy {
		t.Fatal("pass must finish")
	}
	box := mm.renderGC(20)
	if !strings.Contains(box, "removed 1 of 2") || !strings.Contains(box, "✗ ") {
		t.Errorf("result log must report the partial removal: %q", box)
	}
	if !strings.Contains(box, "close review") {
		t.Errorf("result log must name the review refusal: %q", box)
	}
	if !mm.gcSummaryErr {
		t.Error("summary must be marked as failed")
	}
	mc, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	mm = mc.(Model)
	after, err := gc.Collect(store, session.New(store, drv, cfg), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if containsGCManifest(after, "dead-a") {
		t.Errorf("the clean manifest must be removed despite the refusal: %+v", after)
	}
	if !containsGCManifest(after, "source-stale") {
		t.Errorf("the blocked source must remain: %+v", after)
	}
}

func TestGcRemovesDirtyOrphanWorktree(t *testing.T) {
	m, store, drv, cfg, root := gcTestModel(t)
	// The orphan has no manifest, so its uncommitted change must not
	// block its removal.
	orphanWT := filepath.Join(root, ".worktrees", "orphan")
	if err := os.WriteFile(filepath.Join(orphanWT, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, _ := m.handleKey("G")
	mm := m2.(Model)
	if len(mm.gcItems) != 1 || !containsGCWorktree(mm.gcItems, "orphan") {
		t.Fatalf("expected only the orphan worktree, got %+v", mm.gcItems)
	}
	started, cmd := mm.confirmGC()
	mm = started.(Model)
	if cmd == nil {
		t.Fatal("confirm must return a command")
	}
	mm = driveGC(t, mm, cmd)
	if mm.gcBusy || mm.gcSummaryErr {
		t.Fatalf("dirty orphan removal must succeed, busy=%v summary=%q", mm.gcBusy, mm.gcSummary)
	}
	if len(mm.gcItems) != 0 {
		t.Errorf("gc list must be empty after the removal: %+v", mm.gcItems)
	}
	if _, err := os.Stat(orphanWT); !os.IsNotExist(err) {
		t.Errorf("orphan worktree must be gone: %v", err)
	}
	after, err := gc.Collect(store, session.New(store, drv, cfg), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Errorf("gc must be empty after the removal: %+v", after)
	}
}

func TestGcEscapeDuringRemovalReportsOnList(t *testing.T) {
	m, store, drv, cfg, _ := gcTestModel(t, "dead-a")
	m2, _ := m.handleKey("G")
	mm := m2.(Model)
	mm.gcIndex = gcTestIndex(t, mm.gcItems, "dead-a")
	me, cmd := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm = me.(Model)
	if !mm.gcBusy {
		t.Fatal("Enter must start the removal pass")
	}
	// Esc hides the modal while the pass keeps running in the background.
	hidden, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	mm = hidden.(Model)
	if mm.mode != modeList {
		t.Fatalf("esc must return to the list, mode=%v", mm.mode)
	}
	mm = driveGC(t, mm, cmd)
	if mm.gcBusy {
		t.Error("pass must finish in the background")
	}
	if mm.mode != modeList {
		t.Errorf("the pass must not reopen the modal, mode=%v", mm.mode)
	}
	if mm.note != "removed 1 item" {
		t.Errorf("note = %q, want removed 1 item", mm.note)
	}
	if time.Since(mm.noteAt) > time.Minute {
		t.Error("noteAt must be set so the toast shows")
	}
	after, err := gc.Collect(store, session.New(store, drv, cfg), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if containsGCManifest(after, "dead-a") {
		t.Errorf("the removed manifest must be gone: %+v", after)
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

// distinctQuery returns a substring of a that does not fuzzy-match b.
func distinctQuery(a, b string) string {
	for width := 6; width >= 3; width-- {
		for i := 0; i+width <= len(a); i++ {
			q := a[i : i+width]
			if _, ok := fuzzyScore(q, b); !ok {
				return q
			}
		}
	}
	return a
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

	// Land on the project field and type: the picker opens seeded with
	// the typed character (fzf-style).
	m3, _ := mm.createFieldMove(1) // desc
	mm = m3.(Model)
	m4, _ := mm.createFieldMove(1) // project
	mm = m4.(Model)
	// Temp-dir names are random; find a 4-char substring of repoA's path
	// that cannot match repoB, so the filter is deterministic.
	suffix := distinctQuery(repoA, repoB)
	// Space opens the fzf picker with an empty query (all choices shown).
	m5, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m5.(Model)
	if !mm.pickOpen || mm.pickQuery != "" || len(mm.pickFiltered) != 2 {
		t.Fatalf("space must open the picker unfiltered: open=%v q=%q n=%d",
			mm.pickOpen, mm.pickQuery, len(mm.pickFiltered))
	}
	// Then typing inside the open picker filters.
	for _, r := range suffix {
		m5, _ = mm.pickerKey(tea.KeyPressMsg{}, string(r))
		mm = m5.(Model)
	}
	if mm.pickQuery != suffix {
		t.Fatalf("query=%q, want %q", mm.pickQuery, suffix)
	}
	if got := mm.pickChoices[mm.pickFiltered[0]]; got != repoA {
		t.Errorf("filtered choice = %s, want repoA", got)
	}
	m6, _ := mm.pickerSelect()
	mm = m6.(Model)
	if mm.pickOpen {
		t.Fatal("select must close the picker")
	}
	if mm.createProjects[mm.createProjIndex] != repoA {
		t.Errorf("project choice = %s, want repoA", mm.createProjectLabel())
	}

	// Regression: after a project selection the cursor sat on the
	// project field and swallowed tab/down. Navigation must continue
	// through the key layer, wrapping at both ends.
	mA, _ := mm.createFormKey(tea.KeyPressMsg{}, "tab")
	mm = mA.(Model)
	if mm.createField != fieldMode {
		t.Fatalf("tab after project select must reach mode, field=%d", mm.createField)
	}
	mB, _ := mm.createFormKey(tea.KeyPressMsg{}, "down")
	mm = mB.(Model)
	if mm.createField != fieldBase {
		t.Fatalf("down on mode must reach base, field=%d", mm.createField)
	}
	mC, _ := mm.createFormKey(tea.KeyPressMsg{}, "down")
	mm = mC.(Model)
	if mm.createField != fieldName {
		t.Fatalf("down on base must wrap to name, field=%d", mm.createField)
	}
	mD, _ := mm.createFormKey(tea.KeyPressMsg{}, "up")
	mm = mD.(Model)
	if mm.createField != fieldBase {
		t.Fatalf("up on name must wrap to base, field=%d", mm.createField)
	}
	// Branches reloaded for repoA: default first, then feature.
	if len(mm.createBranches) != 2 ||
		mm.createBranches[0].Label() != "main" ||
		mm.createBranches[1].Label() != "feature" {
		t.Errorf("branches = %v", mm.createBranches)
	}

	// Base field (cursor already here): space opens the picker showing
	// all branches, then typing filters to feature.
	m8, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m8.(Model)
	if !mm.pickOpen || mm.pickQuery != "" || len(mm.pickFiltered) != 2 {
		t.Fatalf("space must list all branches: open=%v q=%q n=%d",
			mm.pickOpen, mm.pickQuery, len(mm.pickFiltered))
	}
	for _, r := range "fe" {
		m8, _ = mm.pickerKey(tea.KeyPressMsg{}, string(r))
		mm = m8.(Model)
	}
	if len(mm.pickFiltered) != 1 || mm.pickChoices[mm.pickFiltered[0]] != "feature" {
		t.Fatalf("base picker wrong: open=%v filtered=%v", mm.pickOpen, mm.pickFiltered)
	}
	m9, _ := mm.pickerSelect()
	mm = m9.(Model)
	if mm.createBranches[mm.createBranchIdx].Label() != "feature" {
		t.Errorf("base choice = %s", mm.createBranchLabel())
	}

	// Esc on the picker cancels without changing the choice.
	m10, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m10.(Model)
	if !mm.pickOpen {
		t.Fatal("space must reopen the picker")
	}
	m11, _ := mm.pickerKey(tea.KeyPressMsg{}, "esc")
	mm = m11.(Model)
	if mm.pickOpen || mm.createBranches[mm.createBranchIdx].Label() != "feature" {
		t.Errorf("esc must cancel cleanly (open=%v choice=%s)", mm.pickOpen, mm.createBranchLabel())
	}

	// Back to name, fill name + desc, submit.
	m12, _ := mm.createFieldMove(-4) // wraps back to name
	mm = m12.(Model)
	mm.createInput.SetValue("Fix It")
	mm.createDescInput.SetValue("desc from form")
	m13, cmd := mm.submitCreate()
	mm = m13.(Model)
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	done := runCreate(t, cmd)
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

func TestCreateFormAttachExistingBranch(t *testing.T) {
	repoA := initRepoDir(t)
	exec.Command("git", "-C", repoA, "branch", "feature", "main").Run()
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// Three moves land on the mode field; space toggles attach mode.
	for i := 0; i < 3; i++ {
		m3, _ := mm.createFieldMove(1)
		mm = m3.(Model)
	}
	if mm.createField != fieldMode {
		t.Fatalf("field = %d, want fieldMode", mm.createField)
	}
	m4, _ := mm.createFormKey(tea.KeyPressMsg{}, "space")
	mm = m4.(Model)
	if !mm.createExisting {
		t.Fatal("space on the mode field must enable attach mode")
	}

	// The last row now picks the branch to attach; choose feature.
	m5, _ := mm.createFieldMove(1)
	mm = m5.(Model)
	if mm.createField != fieldBase {
		t.Fatalf("field = %d, want fieldBase", mm.createField)
	}
	m6, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m6.(Model)
	if !mm.pickOpen || len(mm.pickFiltered) != 2 {
		t.Fatalf("picker must list all branches: open=%v n=%d", mm.pickOpen, len(mm.pickFiltered))
	}
	for _, r := range "fe" {
		m6, _ = mm.pickerKey(tea.KeyPressMsg{}, string(r))
		mm = m6.(Model)
	}
	if len(mm.pickFiltered) != 1 || mm.pickChoices[mm.pickFiltered[0]] != "feature" {
		t.Fatalf("attach picker wrong: open=%v filtered=%v", mm.pickOpen, mm.pickFiltered)
	}
	m7, _ := mm.pickerSelect()
	mm = m7.(Model)
	if mm.createBranches[mm.createBranchIdx].Label() != "feature" {
		t.Fatalf("branch choice = %s, want feature", mm.createBranchLabel())
	}

	// Back to name, fill it, submit in attach mode.
	m8, _ := mm.createFieldMove(-4)
	mm = m8.(Model)
	if mm.createField != fieldName {
		t.Fatalf("field = %d, want fieldName", mm.createField)
	}
	mm.createInput.SetValue("Fix It")
	m9, cmd := mm.submitCreate()
	mm = m9.(Model)
	if cmd == nil {
		t.Fatal("submit must return a command")
	}
	done := runCreate(t, cmd)
	if done.err != nil {
		t.Fatalf("create failed: %v", done.err)
	}
	if done.mf.Worktree.Branch != "feature" {
		t.Errorf("branch = %q, want feature", done.mf.Worktree.Branch)
	}
	if done.mf.Worktree.Base != "" {
		t.Errorf("base = %q, want empty for an attached branch", done.mf.Worktree.Base)
	}
	out, err := exec.Command("git", "-C", done.mf.Worktree.Path, "rev-parse", "--abbrev-ref", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "feature" {
		t.Errorf("worktree branch = %s, want feature", out)
	}
}

// initRepoWithOrigin creates a temp repo with a bare origin remote and
// one commit on main. The origin path is returned.
func initRepoWithOrigin(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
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
	git("init", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644)
	git("add", ".")
	git("commit", "-m", "init")
	origin := t.TempDir()
	gitBare := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", origin}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	gitBare("init", "--bare", "-b", "main")
	git("remote", "add", "origin", origin)
	git("push", "-q", "origin", "main")
	return dir, origin
}

// pushRemoteFeature creates a feature branch on the origin only.
func pushRemoteFeature(t *testing.T, dir string) {
	t.Helper()
	git := func(args ...string) {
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
	git("checkout", "-q", "-b", "feature")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("feature\n"), 0o644)
	git("add", ".")
	git("commit", "-m", "feature")
	git("push", "-q", "origin", "feature")
	git("checkout", "-q", "main")
	git("branch", "-D", "feature")
	git("fetch", "-q", "origin")
}

func TestCreateFormListsRemoteBranches(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)
	pushRemoteFeature(t, repoA)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)
	if mm.mode != modeCreate {
		t.Fatalf("n must open the create form, mode=%v", mm.mode)
	}

	// The list holds the default branch, the other local branches and
	// the remote branches.
	var labels []string
	for _, ref := range mm.createBranches {
		labels = append(labels, ref.Label())
	}
	want := []string{"main", "origin/feature", "origin/main"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Fatalf("branches = %v, want %v", labels, want)
	}

	// The picker shows the remote branch. Move to the base field first.
	for i := 0; i < 4; i++ {
		m3, _ := mm.createFieldMove(1)
		mm = m3.(Model)
	}
	m3, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m3.(Model)
	if !mm.pickOpen {
		t.Fatal("space must open the picker")
	}
	var found bool
	for _, c := range mm.pickChoices {
		if c == "origin/feature" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the picker must list the remote branch: %v", mm.pickChoices)
	}
}

func TestCreateFormPickRemoteBranch(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)
	pushRemoteFeature(t, repoA)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// Move to the base field and open the picker.
	for i := 0; i < 4; i++ {
		m3, _ := mm.createFieldMove(1)
		mm = m3.(Model)
	}
	if mm.createField != fieldBase {
		t.Fatalf("field = %d, want fieldBase", mm.createField)
	}
	m4, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m4.(Model)
	for _, r := range "origin/feat" {
		m4, _ = mm.pickerKey(tea.KeyPressMsg{}, string(r))
		mm = m4.(Model)
	}
	if len(mm.pickFiltered) != 1 || mm.pickChoices[mm.pickFiltered[0]] != "origin/feature" {
		t.Fatalf("the remote branch must be found: filtered=%v", mm.pickFiltered)
	}
	m5, _ := mm.pickerSelect()
	mm = m5.(Model)
	if mm.createBranchLabel() != "origin/feature" {
		t.Fatalf("branch choice = %s, want origin/feature", mm.createBranchLabel())
	}
}

func TestCreateFormFetchReloadsBranches(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)
	pushRemoteFeature(t, repoA)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// Choose the remote branch, then fetch.
	for i := 0; i < 4; i++ {
		m3, _ := mm.createFieldMove(1)
		mm = m3.(Model)
	}
	m4, _ := mm.createFormKey(tea.KeyPressMsg{Code: tea.KeySpace}, "space")
	mm = m4.(Model)
	for _, r := range "origin/feat" {
		m4, _ = mm.pickerKey(tea.KeyPressMsg{}, string(r))
		mm = m4.(Model)
	}
	m5, _ := mm.pickerSelect()
	mm = m5.(Model)
	if mm.createBranchLabel() != "origin/feature" {
		t.Fatalf("branch choice = %s", mm.createBranchLabel())
	}

	// The fetch result reloads the list and keeps the choice.
	m6, _ := mm.Update(fetchDoneMsg{root: repoA})
	mm = m6.(Model)
	if mm.note != "fetched" {
		t.Errorf("note = %q, want fetched", mm.note)
	}
	if mm.createBranchLabel() != "origin/feature" {
		t.Errorf("the chosen branch must stay chosen: %s", mm.createBranchLabel())
	}
	var found bool
	for _, ref := range mm.createBranches {
		if ref.Label() == "origin/feature" {
			found = true
		}
	}
	if !found {
		t.Errorf("the remote branch must be listed: %v", mm.createBranches)
	}
}

func TestCreateFormFetchFailure(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// A failed fetch reports the reason as an error toast.
	m3, _ := mm.Update(fetchDoneMsg{root: repoA, err: fmt.Errorf("no network")})
	mm = m3.(Model)
	if mm.err == nil || !strings.Contains(mm.err.Error(), "no network") {
		t.Errorf("err = %v, want the failure reason", mm.err)
	}
}

func TestCreateFormFetchKey(t *testing.T) {
	repoA, _ := initRepoWithOrigin(t)

	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, repoA)

	m2, _ := m.handleKey("n")
	mm := m2.(Model)

	// The ctrl+r key starts a fetch.
	m3, cmd := mm.createFormKey(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}, "ctrl+r")
	mm = m3.(Model)
	if cmd == nil {
		t.Fatal("ctrl+r must start a fetch")
	}
	msg, ok := cmd().(fetchDoneMsg)
	if !ok {
		t.Fatalf("expected fetchDoneMsg, got %T", msg)
	}
	if msg.err != nil {
		t.Fatalf("fetch failed: %v", msg.err)
	}
	if msg.root != repoA {
		t.Errorf("fetch root = %q, want %q", msg.root, repoA)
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

func TestFuzzyScore(t *testing.T) {
	// Subsequence across the string matches.
	if _, ok := fuzzyScore("fl", "/repo/.worktrees/fix-login"); !ok {
		t.Error("subsequence must match")
	}
	// Non-subsequence must not.
	if _, ok := fuzzyScore("xz", "fix-login"); ok {
		t.Error("xz must not match fix-login")
	}
	// Boundary hit beats mid-word hit.
	boundary, _ := fuzzyScore("f", "fix-login/a-fix")
	mid, _ := fuzzyScore("f", "zzzfix")
	if boundary <= mid {
		t.Errorf("boundary score %d must beat mid-word %d", boundary, mid)
	}
	// Contiguity beats scattered.
	contig, _ := fuzzyScore("fix", "a fix")
	scatter, _ := fuzzyScore("fix", "af in x")
	if contig <= scatter {
		t.Errorf("contiguous %d must beat scattered %d", contig, scatter)
	}
	// Empty query matches everything with a low score.
	if s, ok := fuzzyScore("", "anything"); !ok || s <= 0 {
		t.Errorf("empty query must match: %d %v", s, ok)
	}
}

func TestPreviewFetchOnTick(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{
		panes:    map[string][]zellij.Pane{"z": {pane(7, "z", 3, false)}},
		dumpText: "line one\nline two\n",
	}
	mf := row("s1", "p", "one", "z", "terminal_7", 3)
	store.Save(&mf)

	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)
	m.widthC, m.heightC = 100, 30

	// A tick schedules a refresh batch that carries the preview fetch.
	_, cmd := m.Update(tickMsg(time.Now()))
	if cmd == nil {
		t.Fatal("tick must schedule a refresh batch")
	}
	// The fetch command itself dumps the selected pane.
	fetch := m.previewFetchCmd()
	if fetch == nil {
		t.Fatal("live selected row with a pane must fetch a preview")
	}
	pm, ok := fetch().(previewMsg)
	if !ok {
		t.Fatalf("expected previewMsg, got %T", fetch())
	}
	if pm.sessionID != "s1" {
		t.Errorf("preview targeted %q, want s1", pm.sessionID)
	}
	if pm.screen != drv.dumpText {
		t.Errorf("screen = %q, want %q", pm.screen, drv.dumpText)
	}
	if len(drv.dumps) != 1 || drv.dumps[0] != "z/terminal_7" {
		t.Errorf("dump must target the session pane: %+v", drv.dumps)
	}
}

func TestPreviewStaleResponseDropped(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	mf := row("s1", "p", "one", "z", "terminal_1", 1)
	m.rows = []Row{{Manifest: mf, Live: true}}
	m.selected = "s1"
	m.previewFor = "s1"
	m.previewScreen = "current"

	// A snapshot for another session must not overwrite the preview.
	m2, _ := m.Update(previewMsg{sessionID: "s2", screen: "stale"})
	mm := m2.(Model)
	if mm.previewScreen != "current" {
		t.Errorf("stale snapshot applied: %q", mm.previewScreen)
	}

	// The matching snapshot lands.
	m3, _ := m.Update(previewMsg{sessionID: "s1", screen: "fresh"})
	mm = m3.(Model)
	if mm.previewScreen != "fresh" {
		t.Errorf("matching snapshot dropped: %q", mm.previewScreen)
	}
}

func TestPreviewSelectionRefetch(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{
		panes: map[string][]zellij.Pane{"z": {
			pane(1, "z", 1, false), pane(2, "z", 2, false),
		}},
		dumpText: "tail of pane two",
	}
	r1 := row("s1", "p", "one", "z", "terminal_1", 1)
	r2 := row("s2", "p", "two", "z", "terminal_2", 2)
	for _, mf := range []*manifest.Manifest{&r1, &r2} {
		store.Save(mf)
	}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)
	m.widthC, m.heightC = 100, 30

	// j moves to s2 and must fetch its pane immediately.
	m2, cmd := m.handleKey("j")
	mm := m2.(Model)
	if cmd == nil {
		t.Fatal("selection move must fetch the new session's preview")
	}
	if mm.previewFor != "s2" || mm.previewScreen != "" {
		t.Errorf("preview must reset for s2: for=%q screen=%q", mm.previewFor, mm.previewScreen)
	}
	pm, ok := cmd().(previewMsg)
	if !ok {
		t.Fatalf("expected previewMsg, got %T", cmd())
	}
	if pm.sessionID != "s2" || pm.screen != drv.dumpText {
		t.Errorf("preview = %+v, want s2 with %q", pm, drv.dumpText)
	}
	// Applying the snapshot stores it for the new selection.
	m3, _ := mm.Update(pm)
	mm = m3.(Model)
	if mm.previewScreen != drv.dumpText {
		t.Errorf("snapshot not stored: %q", mm.previewScreen)
	}
}
