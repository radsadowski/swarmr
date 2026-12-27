package manifest

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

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
				// Save again to churn the file under readers.
				if j%10 == 0 {
					if err := s.Save(m); err != nil {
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
	if json.Valid([]byte(`"` + a + `"`)) != true {
		t.Error("id must be a plain JSON string")
	}
}
