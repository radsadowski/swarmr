package hooks

import (
	"strings"
	"testing"
	"time"

	"swarmr/internal/manifest"
)

func getenv(m map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := m[k]; ok {
			return v
		}
		return ""
	}
}

func saveManifest(t *testing.T, store *manifest.Store, id string) *manifest.Manifest {
	t.Helper()
	m := &manifest.Manifest{
		SessionID: id,
		Slug:      "s1",
		Project:   manifest.Project{Root: "/p", Name: "p"},
		Agent:     manifest.Agent{Kind: "kimchi"},
	}
	m.CreatedAt = time.Now().UTC()
	if err := store.Save(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestHandleBySessionEnv(t *testing.T) {
	store := newTestStore(t)
	saveManifest(t, store, "abc")

	payload := `{"hook_event_name":"UserPromptSubmit","session_id":"kimchi-1","cwd":"/p"}`
	env := map[string]string{"SWARMR_SESSION_ID": "abc", "ZELLIJ_SESSION_NAME": "sess-z", "ZELLIJ_PANE_ID": "terminal_3"}
	if err := Handle(store, strings.NewReader(payload), getenv(env)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got, err := store.Load(manifest.ProjectKey("/p"), "abc")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Status.State != manifest.StateRunning {
		t.Errorf("state = %s, want running", got.Status.State)
	}
	if got.Agent.KimchiSessionID != "kimchi-1" {
		t.Errorf("kimchi id not stamped: %q", got.Agent.KimchiSessionID)
	}
	if got.Zellij.Session != "sess-z" || got.Zellij.PaneID != "terminal_3" {
		t.Errorf("zellij not stamped: %+v", got.Zellij)
	}
}

func TestHandleByAgentSessionID(t *testing.T) {
	store := newTestStore(t)
	m := saveManifest(t, store, "abc")
	m.Agent.KimchiSessionID = "kimchi-1"
	if err := store.Save(m); err != nil {
		t.Fatal(err)
	}

	payload := `{"hook_event_name":"Stop","session_id":"kimchi-1","stop_reason":"end_turn"}`
	if err := Handle(store, strings.NewReader(payload), getenv(nil)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got, _ := store.Load(manifest.ProjectKey("/p"), "abc")
	if got.Status.State != manifest.StateWaiting {
		t.Errorf("state = %s, want waiting", got.Status.State)
	}
}

func TestHandleUnknownSessionIsNoop(t *testing.T) {
	store := newTestStore(t)
	payload := `{"hook_event_name":"UserPromptSubmit","session_id":"other","cwd":"/elsewhere"}`
	if err := Handle(store, strings.NewReader(payload), getenv(nil)); err != nil {
		t.Fatalf("Handle must stay silent for foreign sessions: %v", err)
	}
	all, _ := store.List()
	if len(all) != 0 {
		t.Errorf("nothing should be written, got %+v", all)
	}
}

func TestNeverFails(t *testing.T) {
	store := newTestStore(t)
	saveManifest(t, store, "abc")
	for _, payload := range []string{
		"",
		"not json at all",
		"{\"hook_event_name\": 42}",
		"{}",
	} {
		if err := Handle(store, strings.NewReader(payload), getenv(nil)); err != nil {
			t.Errorf("Handle(%q) must never fail: %v", payload, err)
		}
	}
	all, _ := store.List()
	if len(all) != 1 {
		t.Errorf("garbage input must not create manifests: %d", len(all))
	}
}
