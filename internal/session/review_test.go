package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"swarmr/internal/manifest"
	"swarmr/internal/zellij"
)

type fakeReviewForker struct {
	mu      sync.Mutex
	calls   []string
	childID string
	err     error
	delay   time.Duration
}

func (f *fakeReviewForker) Fork(_ context.Context, sourceID, worktree string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, sourceID+":"+worktree)
	f.mu.Unlock()
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	childID := f.childID
	if childID == "" {
		childID = "review-kimchi"
	}
	return childID, f.err
}

func (f *fakeReviewForker) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type reviewDriver struct {
	*fakeDriver
	panes      map[string][]zellij.Pane
	writes     []string
	keys       []string
	writeErr   error
	newTabErr  error
	onNewTab   func(sessionID string, tabID int)
	onSendKeys func()
}

func (d *reviewDriver) ListPanes(session string) ([]zellij.Pane, error) {
	return d.panes[session], nil
}

func (d *reviewDriver) WriteCharsChecked(_, paneID, expectCwd, text string) error {
	if d.writeErr != nil {
		return d.writeErr
	}
	d.writes = append(d.writes, paneID+"\n"+expectCwd+"\n"+text)
	return nil
}

func (d *reviewDriver) SendKeys(_, _ string, keys ...string) error {
	d.keys = append(d.keys, keys...)
	if d.onSendKeys != nil {
		d.onSendKeys()
	}
	return nil
}

func (d *reviewDriver) NewTab(opts zellij.NewTabOpts) (int, error) {
	if d.newTabErr != nil {
		return 0, d.newTabErr
	}
	id, err := d.fakeDriver.NewTab(opts)
	if err == nil && d.onNewTab != nil && len(opts.Cmd) == 3 {
		d.onNewTab(opts.Cmd[2], id)
	}
	return id, err
}

func setupReviewSource(t *testing.T, state manifest.State) (*Manager, *manifest.Store, *reviewDriver, *manifest.Manifest) {
	t.Helper()
	mgr, store, baseDriver := newTestManager(t)
	driver := &reviewDriver{fakeDriver: baseDriver}
	mgr.driver = driver
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	source, err := mgr.Create(CreateOpts{Root: initRepo(t), Slug: "fix-login"})
	if err != nil {
		t.Fatal(err)
	}
	source.Agent.KimchiSessionID = "source-kimchi"
	source.MarkState(state, "test", time.Now())
	if err := store.Save(source); err != nil {
		t.Fatal(err)
	}
	baseDriver.newTabCalls = nil
	return mgr, store, driver, source
}

func stampReviewPane(store *manifest.Store, paneID string) func(string, int) {
	return func(sessionID string, tabID int) {
		mf, err := store.Load(mfProjectKey(store, sessionID), sessionID)
		if err != nil {
			return
		}
		mf.Zellij.TabID = tabID
		mf.Zellij.PaneID = paneID
		_ = store.Save(mf)
	}
}

func mfProjectKey(store *manifest.Store, sessionID string) string {
	all, _ := store.List()
	for _, mf := range all {
		if mf.SessionID == sessionID {
			return mf.ProjectKey()
		}
	}
	return ""
}

func TestStartReview(t *testing.T) {
	for _, state := range []manifest.State{manifest.StateIdle, manifest.StateWaiting, manifest.StateError, manifest.StateDead} {
		t.Run(string(state), func(t *testing.T) {
			mgr, store, driver, source := setupReviewSource(t, state)
			forker := &fakeReviewForker{}
			mgr.SetReviewForker(forker)
			before, err := execGit(source.Project.Root, []string{"worktree", "list", "--porcelain"}).CombinedOutput()
			if err != nil {
				t.Fatal(err)
			}

			child, err := mgr.StartReview(context.Background(), source.SessionID)
			if err != nil {
				t.Fatalf("StartReview: %v", err)
			}
			if child.ReviewOfSessionID != source.SessionID {
				t.Errorf("review link = %q", child.ReviewOfSessionID)
			}
			if child.Agent.KimchiSessionID != "review-kimchi" || child.Agent.Cmd != "kimchi -r review-kimchi" {
				t.Errorf("child agent = %+v", child.Agent)
			}
			if child.Worktree != source.Worktree {
				t.Errorf("worktree = %+v, want %+v", child.Worktree, source.Worktree)
			}
			if child.Project != source.Project || child.SessionID == source.SessionID {
				t.Errorf("child identity = %+v", child)
			}
			if !strings.HasPrefix(child.Slug, "fix-login-review-") {
				t.Errorf("review slug = %q", child.Slug)
			}
			if len(driver.newTabCalls) != 1 {
				t.Fatalf("NewTab calls = %d", len(driver.newTabCalls))
			}
			tab := driver.newTabCalls[0]
			if tab.Cwd != source.Worktree.Path || tab.Name != child.Slug {
				t.Errorf("tab = %+v", tab)
			}
			if len(forker.calls) != 1 || forker.calls[0] != "source-kimchi:"+source.Worktree.Path {
				t.Errorf("fork calls = %+v", forker.calls)
			}
			if _, err := store.Load(child.ProjectKey(), child.SessionID); err != nil {
				t.Errorf("child manifest not saved: %v", err)
			}
			after, err := execGit(source.Project.Root, []string{"worktree", "list", "--porcelain"}).CombinedOutput()
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Errorf("worktrees changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

func TestStartReviewResolvesMissingBase(t *testing.T) {
	mgr, _, _, source := setupReviewSource(t, manifest.StateWaiting)
	source.Worktree.Base = ""
	if err := mgr.store.Save(source); err != nil {
		t.Fatal(err)
	}
	mgr.SetReviewForker(&fakeReviewForker{})
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if child.Worktree.Base != "main" {
		t.Errorf("base = %q, want main", child.Worktree.Base)
	}
}

func TestStartReviewRejectsInvalidSources(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*manifest.Manifest)
	}{
		{name: "running", mutate: func(m *manifest.Manifest) { m.Status.State = manifest.StateRunning }},
		{name: "testing", mutate: func(m *manifest.Manifest) { m.Status.State = manifest.StateTesting }},
		{name: "planning", mutate: func(m *manifest.Manifest) { m.Status.State = manifest.StatePlanning }},
		{name: "unknown", mutate: func(m *manifest.Manifest) { m.Status.State = manifest.StateUnknown }},
		{name: "wrong agent", mutate: func(m *manifest.Manifest) { m.Agent.Kind = "other" }},
		{name: "no conversation", mutate: func(m *manifest.Manifest) { m.Agent.KimchiSessionID = "" }},
		{name: "no branch", mutate: func(m *manifest.Manifest) { m.Worktree.Branch = "" }},
		{name: "already review", mutate: func(m *manifest.Manifest) { m.ReviewOfSessionID = "other" }},
		{name: "missing worktree", mutate: func(m *manifest.Manifest) { m.Worktree.Path = filepath.Join(m.Worktree.Path, "missing") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
			tt.mutate(source)
			if err := store.Save(source); err != nil {
				t.Fatal(err)
			}
			forker := &fakeReviewForker{}
			mgr.SetReviewForker(forker)
			if _, err := mgr.StartReview(context.Background(), source.SessionID); err == nil {
				t.Fatal("StartReview must fail")
			}
			if forker.callCount() != 0 || len(driver.newTabCalls) != 0 {
				t.Errorf("side effects: forks=%d tabs=%d", forker.callCount(), len(driver.newTabCalls))
			}
		})
	}

	mgr, _, driver, _ := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	if _, err := mgr.StartReview(context.Background(), "missing"); err == nil {
		t.Error("missing source must fail")
	}
	if len(driver.newTabCalls) != 0 {
		t.Error("missing source opened a tab")
	}
}

func TestStartReviewRejectsDuplicate(t *testing.T) {
	mgr, _, driver, source := setupReviewSource(t, manifest.StateWaiting)
	forker := &fakeReviewForker{}
	mgr.SetReviewForker(forker)
	if _, err := mgr.StartReview(context.Background(), source.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.StartReview(context.Background(), source.SessionID); err == nil || !strings.Contains(err.Error(), "already open") {
		t.Fatalf("duplicate error = %v", err)
	}
	if forker.callCount() != 1 || len(driver.newTabCalls) != 1 {
		t.Errorf("side effects: forks=%d tabs=%d", forker.callCount(), len(driver.newTabCalls))
	}
}

func TestStartReviewConcurrentDuplicate(t *testing.T) {
	mgr, _, driver, source := setupReviewSource(t, manifest.StateWaiting)
	forker := &fakeReviewForker{delay: 20 * time.Millisecond}
	mgr.SetReviewForker(forker)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := mgr.StartReview(context.Background(), source.SessionID)
			results <- err
		}()
	}
	close(start)
	var successes, duplicates int
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if strings.Contains(err.Error(), "already open") {
			duplicates++
		} else {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if successes != 1 || duplicates != 1 || forker.callCount() != 1 || len(driver.newTabCalls) != 1 {
		t.Errorf("success=%d duplicate=%d forks=%d tabs=%d", successes, duplicates, forker.callCount(), len(driver.newTabCalls))
	}
}

func TestStartReviewConcurrentDuplicateAcrossManagers(t *testing.T) {
	mgr, store, _, source := setupReviewSource(t, manifest.StateWaiting)
	secondDriver := &reviewDriver{fakeDriver: &fakeDriver{}}
	second := New(store, secondDriver, mgr.cfg)
	firstForker := &fakeReviewForker{delay: 30 * time.Millisecond}
	secondForker := &fakeReviewForker{delay: 30 * time.Millisecond}
	mgr.SetReviewForker(firstForker)
	second.SetReviewForker(secondForker)
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := mgr.StartReview(context.Background(), source.SessionID)
		results <- err
	}()
	go func() {
		<-start
		_, err := second.StartReview(context.Background(), source.SessionID)
		results <- err
	}()
	close(start)
	var successes, duplicates int
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if strings.Contains(err.Error(), "already open") {
			duplicates++
		} else {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if successes != 1 || duplicates != 1 || firstForker.callCount()+secondForker.callCount() != 1 {
		t.Errorf("success=%d duplicate=%d forks=%d", successes, duplicates, firstForker.callCount()+secondForker.callCount())
	}
}

func TestStartReviewRollbackAfterTabFailure(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.newTabErr = errors.New("zellij unavailable")
	_, err := mgr.StartReview(context.Background(), source.SessionID)
	if err == nil || !strings.Contains(err.Error(), "kimchi -r review-kimchi") {
		t.Fatalf("tab error = %v", err)
	}
	all, listErr := store.List()
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(all) != 1 || all[0].SessionID != source.SessionID {
		t.Errorf("manifests after rollback = %+v", all)
	}
}

func TestPromptReview(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	driver.onSendKeys = func() { markReviewRunning(t, store, child) }
	if err := mgr.PromptReview(context.Background(), child.SessionID); err != nil {
		t.Fatalf("PromptReview: %v", err)
	}
	if len(driver.writes) != 1 {
		t.Fatalf("writes = %+v", driver.writes)
	}
	parts := strings.SplitN(driver.writes[0], "\n", 3)
	if len(parts) != 3 || parts[0] != "terminal_42" || parts[1] != source.Worktree.Path {
		t.Fatalf("write target = %+v", parts)
	}
	prompt := parts[2]
	for _, want := range []string{
		"/ponytail-review",
		"merge base",
		`base branch "main"`,
		`source branch "swarmr/fix-login"`,
		"committed changes",
		"staged changes",
		"unstaged changes",
		"untracked files",
		"Change no code",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if len(driver.keys) != 1 || driver.keys[0] != "Enter" {
		t.Errorf("keys = %+v", driver.keys)
	}
}

func TestPromptReviewAfterLegacyLinkLoss(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	child.ReviewOfSessionID = ""
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	driver.onSendKeys = func() { markReviewRunning(t, store, child) }
	if err := mgr.PromptReview(context.Background(), child.SessionID); err != nil {
		t.Fatalf("PromptReview after legacy field loss: %v", err)
	}
	if len(driver.writes) != 1 || len(driver.keys) != 1 {
		t.Errorf("prompt was not delivered: writes=%d keys=%d", len(driver.writes), len(driver.keys))
	}
}

func TestPromptReviewRequiresAgentActivity(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err = mgr.PromptReview(ctx, child.SessionID)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "no agent activity") {
		t.Fatalf("missing activity error = %v", err)
	}
	if len(driver.writes) != 1 || len(driver.keys) != 1 {
		t.Errorf("expected one unconfirmed delivery attempt: writes=%d keys=%d", len(driver.writes), len(driver.keys))
	}
}

func markReviewRunning(t *testing.T, store *manifest.Store, mf *manifest.Manifest) {
	t.Helper()
	mf.MarkState(manifest.StateRunning, "prompt submitted", time.Now())
	if err := store.Save(mf); err != nil {
		t.Fatal(err)
	}
}

func TestPromptReviewWrongPane(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	driver.writeErr = zellij.ErrWrongPane
	err = mgr.PromptReview(context.Background(), child.SessionID)
	if !errors.Is(err, zellij.ErrWrongPane) || !strings.Contains(err.Error(), "manual submission") {
		t.Fatalf("wrong-pane error = %v", err)
	}
	if len(driver.keys) != 0 {
		t.Error("Enter must not be sent after a wrong-pane refusal")
	}
}

func TestPromptReviewTimeout(t *testing.T) {
	mgr, _, _, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err = mgr.PromptReview(ctx, child.SessionID)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "manual submission") {
		t.Fatalf("timeout error = %v", err)
	}
	saved, loadErr := mgr.Get(child.ProjectKey(), child.SessionID)
	if loadErr != nil || saved.Status.State != manifest.StateIdle {
		t.Errorf("open child was not preserved: %+v, %v", saved, loadErr)
	}
}

func TestPromptReviewAlreadyCanceled(t *testing.T) {
	mgr, store, driver, source := setupReviewSource(t, manifest.StateWaiting)
	mgr.SetReviewForker(&fakeReviewForker{})
	driver.onNewTab = stampReviewPane(store, "terminal_42")
	child, err := mgr.StartReview(context.Background(), source.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = mgr.PromptReview(ctx, child.SessionID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
	if len(driver.writes) != 0 || len(driver.keys) != 0 {
		t.Errorf("canceled prompt had side effects: %+v %+v", driver.writes, driver.keys)
	}
}

func TestReviewSlugLength(t *testing.T) {
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("%032d", i)
		if got := len(reviewSlug(strings.Repeat("x", 100), id)); got != 48 {
			t.Fatalf("review slug length = %d", got)
		}
	}
}
