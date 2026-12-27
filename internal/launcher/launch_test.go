package launcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
)

func TestStampIdentity(t *testing.T) {
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-a")
	t.Setenv("ZELLIJ_TAB_ID", "3")
	t.Setenv("ZELLIJ_PANE_ID", "terminal_5")
	m := &manifest.Manifest{}
	StampIdentity(m)
	if m.Zellij.Session != "sess-a" || m.Zellij.TabID != 3 || m.Zellij.PaneID != "terminal_5" {
		t.Errorf("stamp wrong: %+v", m.Zellij)
	}

	// Partial env: unset vars must not clobber stored values.
	os.Unsetenv("ZELLIJ_SESSION_NAME")
	m2 := &manifest.Manifest{Zellij: manifest.Zellij{Session: "keep-me"}}
	StampIdentity(m2)
	if m2.Zellij.Session != "keep-me" {
		t.Errorf("stamp clobbered session: %+v", m2.Zellij)
	}
}

func TestBuildAgentCmd(t *testing.T) {
	cfg := config.Default()
	fresh := &manifest.Manifest{Agent: manifest.Agent{Kind: "kimchi"}}
	got, err := BuildAgentCmd(fresh, cfg)
	if err != nil || got != "kimchi" {
		t.Errorf("fresh cmd = %q, %v", got, err)
	}
	resume := &manifest.Manifest{Agent: manifest.Agent{Kind: "kimchi", KimchiSessionID: "abc-123"}}
	got, err = BuildAgentCmd(resume, cfg)
	if err != nil || got != "kimchi -r abc-123" {
		t.Errorf("resume cmd = %q, %v", got, err)
	}
	unknown := &manifest.Manifest{Agent: manifest.Agent{Kind: "codex"}}
	if _, err := BuildAgentCmd(unknown, cfg); err == nil {
		t.Error("unknown agent kind must fail")
	}
}

func TestRunStampsAndExecs(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	m := &manifest.Manifest{
		SessionID: "abc",
		Slug:      "s1",
		Project:   manifest.Project{Root: "/p", Name: "p"},
		Agent:     manifest.Agent{Kind: "kimchi"},
		Status:    manifest.Status{State: manifest.StateIdle, Since: time.Now()},
	}
	if err := store.Save(m); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZELLIJ_SESSION_NAME", "sess-x")
	t.Setenv("ZELLIJ_TAB_ID", "9")
	t.Setenv("ZELLIJ_PANE_ID", "terminal_2")

	var gotCmd string
	origExec := execAgent
	execAgent = func(shell, cmd string, env []string) error {
		gotCmd = cmd
		return nil
	}
	defer func() { execAgent = origExec }()

	if err := Run(store, config.Default(), "abc"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotCmd != "kimchi" {
		t.Errorf("exec'd cmd = %q, want kimchi", gotCmd)
	}
	saved, err := store.Load(m.ProjectKey(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Zellij.Session != "sess-x" || saved.Zellij.TabID != 9 || saved.Zellij.PaneID != "terminal_2" {
		t.Errorf("manifest not stamped: %+v", saved.Zellij)
	}
	if saved.Agent.Cmd != "kimchi" {
		t.Errorf("manifest cmd not recorded: %q", saved.Agent.Cmd)
	}
}

func TestRunUnknownSession(t *testing.T) {
	store := manifest.NewStoreAt(filepath.Join(t.TempDir(), "state"))
	if err := Run(store, config.Default(), "nope"); err == nil {
		t.Error("Run with unknown session must fail")
	}
}

func TestRunResumesStoredConversation(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	m := &manifest.Manifest{
		SessionID: "def",
		Slug:      "s2",
		Project:   manifest.Project{Root: "/p", Name: "p"},
		Agent:     manifest.Agent{Kind: "kimchi", KimchiSessionID: "kim-7"},
		Status:    manifest.Status{State: manifest.StateDead, Since: time.Now()},
	}
	store.Save(m)
	var gotCmd string
	origExec := execAgent
	execAgent = func(shell, cmd string, env []string) error { gotCmd = cmd; return nil }
	defer func() { execAgent = origExec }()
	if err := Run(store, config.Default(), "def"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotCmd != "kimchi -r kim-7" {
		t.Errorf("resume exec = %q", gotCmd)
	}
}
