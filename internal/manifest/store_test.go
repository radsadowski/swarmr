package manifest

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// initGitRepo creates a temp git repository with one commit.
func initGitRepo(t *testing.T) string {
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
	return dir
}

func testManifest(t *testing.T, id string) *Manifest {
	t.Helper()
	return &Manifest{
		SessionID: id,
		Slug:      "fix-login",
		Project:   Project{Name: "swarmr", Root: "/Users/x/projects/swarmr"},
		Worktree: Worktree{
			Path:   "/Users/x/projects/swarmr/.worktrees/fix-login",
			Branch: "swarmr/fix-login",
			Base:   "main",
		},
		Agent:  Agent{Kind: "kimchi", Cmd: "kimchi"},
		Zellij: Zellij{Session: "main", TabID: 3, PaneID: "terminal_7"},
		Status: Status{State: StateIdle, Since: time.Now().UTC()},
	}
}

func TestAtomicWrite(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m := testManifest(t, "abc")
	if err := s.Save(m); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Concurrent readers must never observe a partial file: every read
	// either fails (file not there yet) or parses cleanly.
	var wg sync.WaitGroup
	var writeMu sync.Mutex
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				m2, err := s.Load(m.ProjectKey(), m.SessionID)
				if err != nil {
					if os.IsNotExist(err) {
						continue
					}
					errs <- err
					return
				}
				if m2.Slug != m.Slug {
					errs <- err
					return
				}
				// Save again to churn the file under readers. Save stamps
				// UpdatedAt on m, so its writers need their own exclusion.
				if j%10 == 0 {
					writeMu.Lock()
					err := s.Save(m)
					writeMu.Unlock()
					if err != nil {
						errs <- err
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read/write: %v", err)
	}
}

func TestRoundTrip(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m := testManifest(t, "abc123")
	m.MarkState(StateRunning, "UserPromptSubmit", time.Now())

	if err := s.Save(m); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Load(m.ProjectKey(), m.SessionID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Slug != "fix-login" || got.Agent.Kind != "kimchi" {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if got.Status.State != StateRunning || got.Status.Reason != "UserPromptSubmit" {
		t.Errorf("status mismatch: %+v", got.Status)
	}
	if got.Zellij.TabID != 3 || got.Zellij.PaneID != "terminal_7" {
		t.Errorf("zellij mismatch: %+v", got.Zellij)
	}
	if !got.UpdatedAt.Equal(m.UpdatedAt) {
		t.Errorf("UpdatedAt drifted: %v vs %v", got.UpdatedAt, m.UpdatedAt)
	}
}

func TestReviewLinkRoundTripAndBackwardCompatibility(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m := testManifest(t, "review-1")
	m.ReviewOfSessionID = "source-1"
	if err := s.Save(m); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(m.ProjectKey(), m.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReviewOfSessionID != "source-1" {
		t.Fatalf("review link = %q", got.ReviewOfSessionID)
	}

	path := s.sessionPath(m.ProjectKey(), m.SessionID)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var older map[string]any
	if err := json.Unmarshal(data, &older); err != nil {
		t.Fatal(err)
	}
	delete(older, "review_of_session_id")
	data, err = json.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = s.Load(m.ProjectKey(), m.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReviewOfSessionID != "" {
		t.Fatalf("older manifest review link = %q", got.ReviewOfSessionID)
	}
}

func TestBranchedFromLinkRoundTrip(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m := testManifest(t, "branch-1")
	m.BranchedFromSessionID = "source-1"
	if err := s.Save(m); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(m.ProjectKey(), m.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.BranchedFromSessionID != "source-1" {
		t.Fatalf("branch link = %q", got.BranchedFromSessionID)
	}
}

func TestProjectKey(t *testing.T) {
	// Deterministic: same input, same key.
	if a := ProjectKey("/Users/x/projects/swarmr"); a != ProjectKey("/Users/x/projects/swarmr") {
		t.Error("ProjectKey must be deterministic")
	}
	a := ProjectKey("/Users/x/Projects/My Repo")
	b := ProjectKey("/Users/x/projects/other")
	if !strings.HasPrefix(a, "users-x-projects-my-repo-") {
		t.Errorf("ProjectKey slug prefix wrong: %q", a)
	}
	sum := sha1.Sum([]byte("/Users/x/Projects/My Repo"))
	want := fmt.Sprintf("users-x-projects-my-repo-%x", sum[:4])
	if a != want {
		t.Errorf("ProjectKey = %q, want %q", a, want)
	}
	if a == b {
		t.Error("different roots must map to different keys")
	}
}

func TestMarkState(t *testing.T) {
	m := testManifest(t, "abc")
	t0 := time.Now().UTC().Add(-time.Minute)
	m.Status.State = StateIdle
	m.Status.Since = t0

	t1 := time.Now().UTC()
	m.MarkState(StateRunning, "UserPromptSubmit", t1)
	if m.Status.State != StateRunning || !m.Status.Since.Equal(t1) {
		t.Errorf("state change not recorded: %+v", m.Status)
	}

	t2 := t1.Add(5 * time.Second)
	m.MarkState(StateRunning, "PostToolUse", t2)
	if m.Status.State != StateRunning || !m.Status.Since.Equal(t1) {
		t.Errorf("same-state repeat must not move Since: %+v", m.Status)
	}
	if !m.Status.LastEventAt.Equal(t2) {
		t.Errorf("LastEventAt not refreshed: %v", m.Status.LastEventAt)
	}
}

func TestListAndDelete(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m1 := testManifest(t, "s1")
	m1.Project.Root = "/p/one"
	m2 := testManifest(t, "s2")
	m2.Project.Root = "/p/two"
	m2.Slug = "other"
	if err := s.Save(m1); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(m2); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("List returned %d manifests, want 2", len(all))
	}
	if err := s.Delete(m1.ProjectKey(), m1.SessionID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	all, _ = s.List()
	if len(all) != 1 {
		t.Fatalf("after delete, List returned %d, want 1", len(all))
	}
	// Deleting a missing manifest is not an error.
	if err := s.Delete(m1.ProjectKey(), m1.SessionID); err != nil {
		t.Errorf("idempotent delete: %v", err)
	}
}

func TestListSkipsCorrupt(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	m := testManifest(t, "good")
	if err := s.Save(m); err != nil {
		t.Fatal(err)
	}
	corruptDir := filepath.Join(s.root, "projects", m.ProjectKey(), "sessions")
	if err := os.WriteFile(filepath.Join(corruptDir, "bad.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil {
		t.Fatalf("List must tolerate corrupt files: %v", err)
	}
	if len(all) != 1 || all[0].SessionID != "good" {
		t.Errorf("List = %+v, want only the good manifest", all)
	}
}

func TestNewID(t *testing.T) {
	a, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewID()
	if len(a) != 32 || a == b {
		t.Errorf("NewID quality: %q vs %q", a, b)
	}
	if json.Valid([]byte(`"`+a+`"`)) != true {
		t.Error("id must be a plain JSON string")
	}
}

func TestAddAndRemoveProject(t *testing.T) {
	repo := initGitRepo(t)
	other := initGitRepo(t)
	s := NewStoreAt(t.TempDir())

	if _, err := s.AddProject(repo); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	roots, _ := s.ProjectRoots()
	if len(roots) != 1 || roots[0] != repo {
		t.Errorf("roots = %v, want [%s]", roots, repo)
	}

	// A non-repository must be rejected.
	if _, err := s.AddProject(filepath.Join(t.TempDir(), "not-a-repo")); err == nil {
		t.Error("AddProject must reject non-repositories")
	}

	// Registering twice stays idempotent (one marker).
	if _, err := s.AddProject(repo); err != nil {
		t.Fatal(err)
	}
	roots, _ = s.ProjectRoots()
	if len(roots) != 1 {
		t.Errorf("duplicate add must not create a second marker: %v", roots)
	}

	// A second repo is listed alongside the first.
	if _, err := s.AddProject(other); err != nil {
		t.Fatal(err)
	}
	roots, _ = s.ProjectRoots()
	if len(roots) != 2 {
		t.Errorf("roots = %v, want both", roots)
	}

	// Remove drops only the chosen marker; idempotent.
	if err := s.RemoveProject(repo); err != nil {
		t.Fatalf("RemoveProject: %v", err)
	}
	if err := s.RemoveProject(repo); err != nil {
		t.Errorf("remove must be idempotent: %v", err)
	}
	roots, _ = s.ProjectRoots()
	if len(roots) != 1 || roots[0] != other {
		t.Errorf("after remove, roots = %v, want [%s]", roots, other)
	}
}
