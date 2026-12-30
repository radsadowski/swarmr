package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

type reviewTestDriver struct {
	*fakeDriver
	store      *manifest.Store
	t          *testing.T
	onSendKeys func(paneID string)
}

func (d *reviewTestDriver) NewTab(opts zellij.NewTabOpts) (int, error) {
	id, err := d.fakeDriver.NewTab(opts)
	if err != nil {
		return 0, err
	}
	if len(opts.Cmd) != 3 {
		d.t.Fatalf("review tab command = %v", opts.Cmd)
	}
	child, err := findBySessionID(deps{store: d.store}, opts.Cmd[2])
	if err != nil {
		d.t.Fatal(err)
	}
	child.Zellij.TabID = id
	child.Zellij.PaneID = "terminal_99"
	if err := d.store.Save(child); err != nil {
		d.t.Fatal(err)
	}
	if d.panes == nil {
		d.panes = map[string][]zellij.Pane{}
	}
	paneCwd := opts.Cwd
	if resolved, resolveErr := filepath.EvalSymlinks(paneCwd); resolveErr == nil {
		paneCwd = resolved
	}
	d.panes[opts.Session] = append(d.panes[opts.Session], paneWithCwd(99, id, paneCwd))
	return id, nil
}

func (d *reviewTestDriver) SendKeys(session, paneID string, keys ...string) error {
	if err := d.fakeDriver.SendKeys(session, paneID, keys...); err != nil {
		return err
	}
	if d.onSendKeys != nil {
		d.onSendKeys(paneID)
	}
	return nil
}

func sourceReviewFixture(t *testing.T, state manifest.State) (*manifest.Store, *manifest.Manifest, string) {
	t.Helper()
	store := manifest.NewStoreAt(t.TempDir())
	worktree := t.TempDir()
	source := row("source", "project", "source", "z", "terminal_1", 1)
	source.Agent.KimchiSessionID = "source-kimchi"
	source.Worktree = manifest.Worktree{Path: worktree, Branch: "swarmr/source", Base: "main"}
	source.MarkState(state, "test", time.Now())
	if err := store.Save(&source); err != nil {
		t.Fatal(err)
	}
	return store, &source, worktree
}

func TestReviewChooserFilteringNavigationAndCancel(t *testing.T) {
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

	opened, _ := m.handleKey("r")
	m = opened.(Model)
	if m.mode != modeReview || len(m.reviewRows) != 2 {
		t.Fatalf("mode=%v candidates=%d", m.mode, len(m.reviewRows))
	}
	if m.reviewIndex != 1 || m.reviewRows[1].Manifest.SessionID != "busy" {
		t.Errorf("initial cursor = %d", m.reviewIndex)
	}
	moved, _ := m.reviewKey("j")
	m = moved.(Model)
	if m.reviewIndex != 1 {
		t.Error("moving below the final source must be a no-op")
	}
	moved, _ = m.reviewKey("g")
	m = moved.(Model)
	if m.reviewIndex != 0 {
		t.Error("g must select the first source")
	}
	moved, _ = m.reviewKey("end")
	m = moved.(Model)
	if m.reviewIndex != 1 {
		t.Error("end must select the final source")
	}
	moved, _ = m.reviewKey("k")
	m = moved.(Model)
	if m.reviewIndex != 0 {
		t.Error("k must move up")
	}
	canceled, _ := m.reviewKey("esc")
	m = canceled.(Model)
	if m.mode != modeList || m.selected != "busy" || len(m.rows) != len(rows) {
		t.Errorf("cancel changed the list: mode=%v selected=%q rows=%d", m.mode, m.selected, len(m.rows))
	}
}

func TestReviewChooserEmptyAndRendering(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), widthC: 40, heightC: 8}
	opened, _ := m.startReviewChooser()
	m = opened.(Model)
	if got := m.renderReview(8); !strings.Contains(got, "no sessions") {
		t.Errorf("empty rendering = %q", got)
	}
	_, cmd := m.reviewKey("enter")
	if cmd == nil {
		t.Fatal("empty Enter must give feedback")
	}
	if got := cmd().(actionMsg).note; got != "no sessions available for review" {
		t.Errorf("empty note = %q", got)
	}

	long := reviewSourceManifest(strings.Repeat("slug-", 30), "id", "/wt/long", manifest.StateWaiting)
	long.Project.Name = strings.Repeat("project-", 20)
	long.Worktree.Branch = "prefix/" + strings.Repeat("branch-", 30)
	m.reviewRows = []Row{{Manifest: long}}
	m.reviewIndex = 0
	rendered := m.renderReview(8)
	if !strings.Contains(rendered, "…") {
		t.Errorf("long labels were not truncated: %q", rendered)
	}
	for _, line := range strings.Split(rendered, "\n") {
		if width := lipgloss.Width(line); width > 38 {
			t.Errorf("line exceeds 38 cells (%d): %q", width, line)
		}
	}
	m.widthC = 8
	m.heightC = 4
	_ = m.renderReview(4)
}

func TestReviewFooterAndHelp(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), mode: modeReview}
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "start") {
		t.Errorf("review footer = %q", got)
	}
	if got := m.renderHelp(40); !strings.Contains(got, "review a session with Ponytail") {
		t.Errorf("help lacks review binding: %q", got)
	}
	m.mode = modeList
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "r review") {
		t.Errorf("list footer = %q", got)
	}
}

func TestReviewCommandEndToEnd(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, source, worktree := sourceReviewFixture(t, manifest.StateWaiting)
	driver := &reviewTestDriver{
		fakeDriver: &fakeDriver{panes: map[string][]zellij.Pane{
			"z": {paneWithCwd(1, 1, worktree)},
		}},
		store: store,
		t:     t,
	}
	driver.nextTabID = 10
	driver.onSendKeys = func(paneID string) { markPaneReviewRunning(t, store, paneID) }
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	var forkCalls int
	mgr.SetReviewForker(session.ReviewForkFunc(func(_ context.Context, sourceID, cwd string) (string, error) {
		forkCalls++
		if sourceID != "source-kimchi" || cwd != worktree {
			t.Errorf("fork arguments = %q, %q", sourceID, cwd)
		}
		return "review-kimchi-tui", nil
	}))
	m := New(store, driver, mgr, cfg, "")
	m.rows = []Row{{Manifest: *source, Live: true}}
	m.selected = source.SessionID

	opened, _ := m.handleKey("r")
	m = opened.(Model)
	submitted, cmd := m.reviewKey("enter")
	m = submitted.(Model)
	if m.mode != modeList || cmd == nil {
		t.Fatalf("submit mode=%v cmd=%v", m.mode, cmd)
	}
	result, ok := cmd().(reviewDoneMsg)
	if !ok || result.err != nil {
		t.Fatalf("review result = %+v, error = %v", result, result.err)
	}
	if result.mf.ReviewOfSessionID != source.SessionID || result.mf.Agent.KimchiSessionID != "review-kimchi-tui" {
		t.Errorf("review child = %+v", result.mf)
	}
	if forkCalls != 1 || len(driver.newTabCalls) != 1 {
		t.Errorf("forks=%d tabs=%d", forkCalls, len(driver.newTabCalls))
	}
	if len(driver.writes) != 1 || !strings.Contains(driver.writes[0], "/ponytail-review") {
		t.Errorf("review prompt writes = %+v", driver.writes)
	}
	if len(driver.keysSent) != 1 || driver.keysSent[0] != "Enter" {
		t.Errorf("keys = %+v", driver.keysSent)
	}

	updated, refresh := m.Update(result)
	m = updated.(Model)
	m.widthC = 80
	if refresh == nil {
		t.Fatal("review completion must refresh the main list")
	}
	if got := m.toastLine(); !strings.Contains(got, "review started") {
		t.Errorf("review success toast did not render: %q", got)
	}
	refreshed, _ := m.Update(refresh())
	m = refreshed.(Model)
	if len(m.rows) != 2 {
		t.Fatalf("main list rows = %d, want source and review", len(m.rows))
	}
	if m.selected != result.mf.SessionID {
		t.Errorf("selected = %q, want review %q", m.selected, result.mf.SessionID)
	}
	candidates, err := m.reviewCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Error("the review child must not be a future source")
	}
}

func TestReviewCommandReportsBusySource(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, source, worktree := sourceReviewFixture(t, manifest.StateRunning)
	driver := &reviewTestDriver{
		fakeDriver: &fakeDriver{panes: map[string][]zellij.Pane{
			"z": {paneWithCwd(1, 1, worktree)},
		}},
		store: store,
		t:     t,
	}
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	var forkCalls int
	mgr.SetReviewForker(session.ReviewForkFunc(func(context.Context, string, string) (string, error) {
		forkCalls++
		return "unused", nil
	}))
	m := New(store, driver, mgr, cfg, "")
	m.rows = []Row{{Manifest: *source, Live: true}}
	m.selected = source.SessionID
	opened, _ := m.handleKey("r")
	m = opened.(Model)
	_, cmd := m.reviewKey("enter")
	result := cmd().(reviewDoneMsg)
	if result.err == nil || !strings.Contains(result.err.Error(), "active work") || result.mf != nil {
		t.Fatalf("busy result = %+v", result)
	}
	updated, _ := m.Update(result)
	m = updated.(Model)
	if m.err == nil || !strings.Contains(m.err.Error(), "active work") {
		t.Errorf("dashboard error = %v", m.err)
	}
	if forkCalls != 0 || len(driver.newTabCalls) != 0 || len(driver.writes) != 0 {
		t.Errorf("side effects: forks=%d tabs=%d writes=%d", forkCalls, len(driver.newTabCalls), len(driver.writes))
	}
}

func TestSourcePromptBlockedWhileForkPending(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, source, worktree := sourceReviewFixture(t, manifest.StateWaiting)
	driver := &reviewTestDriver{
		fakeDriver: &fakeDriver{panes: map[string][]zellij.Pane{
			"z": {paneWithCwd(1, 1, worktree)},
		}},
		store: store,
		t:     t,
	}
	driver.onSendKeys = func(paneID string) { markPaneReviewRunning(t, store, paneID) }
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	started := make(chan struct{})
	release := make(chan struct{})
	mgr.SetReviewForker(session.ReviewForkFunc(func(context.Context, string, string) (string, error) {
		close(started)
		<-release
		return "pending-review-kimchi", nil
	}))
	m := New(store, driver, mgr, cfg, "")
	m.rows = []Row{{Manifest: *source, Live: true}}
	m.selected = source.SessionID
	resultCh := make(chan reviewDoneMsg, 1)
	go func() { resultCh <- reviewCmd(m.deps, source.SessionID)().(reviewDoneMsg) }()
	<-started

	opened, startCmd := m.startPrompt()
	mm := opened.(Model)
	blocked := mm.mode == modeList
	var note string
	if blocked && startCmd != nil {
		note = startCmd().(actionMsg).note
	}
	close(release)
	result := <-resultCh
	if result.err != nil {
		t.Errorf("review completion after blocked prompt: %v", result.err)
	}
	if !blocked || !strings.Contains(note, "review") {
		t.Errorf("pending review did not block source prompt: mode=%v note=%q", mm.mode, note)
	}
}

func TestSourcePromptBlockedAfterLegacyLinkLoss(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, source, worktree := sourceReviewFixture(t, manifest.StateWaiting)
	driver := &reviewTestDriver{
		fakeDriver: &fakeDriver{panes: map[string][]zellij.Pane{
			"z": {paneWithCwd(1, 1, worktree)},
		}},
		store: store,
		t:     t,
	}
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	mgr.SetReviewForker(session.ReviewForkFunc(func(context.Context, string, string) (string, error) {
		return "legacy-review-kimchi", nil
	}))
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	child.ReviewOfSessionID = ""
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	m := New(store, driver, mgr, cfg, "")
	m.rows, _ = Reconcile(store, driver)
	m.selected = source.SessionID

	opened, startCmd := m.startPrompt()
	mm := opened.(Model)
	blocked := mm.mode == modeList
	var note string
	if blocked && startCmd != nil {
		note = startCmd().(actionMsg).note
	}
	if !blocked || !strings.Contains(note, child.Slug) {
		t.Errorf("legacy field loss removed prompt block: mode=%v note=%q", mm.mode, note)
	}
	mm.promptInput.SetValue("must stay blocked")
	_, submitCmd := mm.submitPrompt()
	msg := submitCmd().(actionMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), child.Slug) {
		t.Errorf("submit after legacy field loss = %+v", msg)
	}
	candidates, err := m.reviewCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Errorf("legacy review child became a review source: %+v", candidates)
	}
}

type blockingReviewTestDriver struct {
	*reviewTestDriver
	started chan struct{}
	release chan struct{}
}

func (d *blockingReviewTestDriver) NewTab(opts zellij.NewTabOpts) (int, error) {
	close(d.started)
	<-d.release
	return d.reviewTestDriver.NewTab(opts)
}

func TestReconcileDoesNotReleaseProvisionalReview(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "z")
	store, source, worktree := sourceReviewFixture(t, manifest.StateWaiting)
	driver := &blockingReviewTestDriver{
		reviewTestDriver: &reviewTestDriver{
			fakeDriver: &fakeDriver{panes: map[string][]zellij.Pane{
				"z": {paneWithCwd(1, 1, worktree)},
			}},
			store: store,
			t:     t,
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	cfg := config.Default()
	mgr := session.New(store, driver, cfg)
	mgr.SetReviewForker(session.ReviewForkFunc(func(context.Context, string, string) (string, error) {
		return "provisional-review-kimchi", nil
	}))
	resultCh := make(chan *manifest.Manifest, 1)
	errorCh := make(chan error, 1)
	go func() {
		child, err := mgr.StartReview(context.Background(), source.SessionID)
		if err != nil {
			errorCh <- err
			return
		}
		resultCh <- child
	}()
	<-driver.started

	_, reconcileErr := Reconcile(store, driver)
	reservation, reservationErr := store.ReviewReservation(source.ProjectKey(), source.SessionID)
	close(driver.release)
	var child *manifest.Manifest
	select {
	case child = <-resultCh:
	case err := <-errorCh:
		t.Fatal(err)
	}
	if reconcileErr != nil {
		t.Fatal(reconcileErr)
	}
	if reservationErr != nil || reservation.ReviewSessionID != child.SessionID {
		t.Errorf("provisional reservation was lost: reservation=%+v error=%v", reservation, reservationErr)
	}
	if child.Status.State != manifest.StateIdle {
		t.Errorf("provisional child was marked dead: %s", child.Status.State)
	}
}

func markPaneReviewRunning(t *testing.T, store *manifest.Store, paneID string) {
	t.Helper()
	all, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].Zellij.PaneID == paneID {
			all[i].MarkState(manifest.StateRunning, "prompt submitted", time.Now())
			if err := store.Save(&all[i]); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no review manifest for pane %q", paneID)
}

func reviewSourceManifest(id, kimchiID, worktree string, state manifest.State) manifest.Manifest {
	return manifest.Manifest{
		SessionID: id,
		Slug:      id,
		Project:   manifest.Project{Name: "project", Root: "/p/project"},
		Worktree:  manifest.Worktree{Path: worktree, Branch: "swarmr/" + id, Base: "main"},
		Agent:     manifest.Agent{Kind: "kimchi", KimchiSessionID: kimchiID},
		Status:    manifest.Status{State: state, Reason: "test", Since: time.Now()},
	}
}
