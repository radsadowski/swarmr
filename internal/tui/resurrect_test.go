package tui

import (
	"strings"
	"testing"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

func TestResurrectKeyOnDeadSession(t *testing.T) {
	root := initRepoDir(t)
	t.Setenv("ZELLIJ_SESSION_NAME", "sess-main")
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	mgr := session.New(store, drv, cfg)
	mgr.SetLookPath(func(string) (string, error) { return "/fake/kimchi", nil })
	mgr.SetExePath(func() (string, error) { return "/opt/swarmr", nil })
	m := New(store, drv, mgr, cfg, root)

	mf, err := mgr.Create(session.CreateOpts{Root: root, Slug: "s1", Description: "resume me"})
	if err != nil {
		t.Fatal(err)
	}
	mf.Agent.KimchiSessionID = "kimchi-uuid-9"
	mf.MarkState(manifest.StateDead, "stopped", time.Now())
	if err := store.Save(mf); err != nil {
		t.Fatal(err)
	}
	drv.newTabCalls = nil
	m.rows, _ = Reconcile(store, drv)
	m.selectAt(0)

	m2, cmd := m.handleKey("R")
	if cmd == nil {
		t.Fatal("R on a dead session must return a command")
	}
	done, ok := cmd().(resurrectDoneMsg)
	if !ok {
		t.Fatalf("expected resurrectDoneMsg")
	}
	if done.err != nil {
		t.Fatalf("resurrect failed: %v", done.err)
	}
	if done.mf.Status.State != manifest.StateIdle {
		t.Errorf("state = %s, want idle", done.mf.Status.State)
	}
	if done.mf.Agent.Cmd != "kimchi -r kimchi-uuid-9" {
		t.Errorf("resume cmd = %q", done.mf.Agent.Cmd)
	}
	if done.mf.Description != "resume me" {
		t.Errorf("description lost: %q", done.mf.Description)
	}
	if len(drv.newTabCalls) != 1 {
		t.Fatalf("expected 1 NewTab call, got %d", len(drv.newTabCalls))
	}
	call := drv.newTabCalls[0]
	if call.Name != "s1" || call.Cwd != done.mf.Worktree.Path {
		t.Errorf("NewTab opts wrong: %+v", call)
	}
	if len(call.Cmd) != 3 || call.Cmd[1] != "launch" || call.Cmd[2] != mf.SessionID {
		t.Errorf("NewTab cmd wrong: %v", call.Cmd)
	}

	// The done message refreshes the list and reports the result.
	m3, _ := m2.Update(done)
	mm := m3.(Model)
	if mm.err != nil {
		t.Errorf("unexpected error: %v", mm.err)
	}
	if mm.note != "resurrected s1" {
		t.Errorf("note = %q", mm.note)
	}
}

func TestResurrectKeyRefusesLiveSession(t *testing.T) {
	root := initRepoDir(t)
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	mgr := session.New(store, drv, cfg)
	m := New(store, drv, mgr, cfg, root)

	mf := row("s1", "proj", "main", "z", "terminal_1", 1)
	mf.Project.Root = root
	mf.Status.State = manifest.StateRunning
	mf.Status.Since = time.Now()
	m.rows = []Row{{Manifest: mf, Live: true}}
	m.selectAt(0)

	_, cmd := m.handleKey("R")
	if cmd == nil {
		t.Fatal("R must report why the session cannot be resurrected")
	}
	msg, ok := cmd().(actionMsg)
	if !ok || !strings.Contains(msg.note, "dead") {
		t.Errorf("expected a dead-session note, got %#v", msg)
	}
	if len(drv.newTabCalls) != 0 {
		t.Errorf("a live session must not open a tab: %+v", drv.newTabCalls)
	}
}

func TestFooterOffersResurrectOnlyForDeadSession(t *testing.T) {
	root := initRepoDir(t)
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{}}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, root)
	m.widthC = 160

	live := row("s1", "proj", "main", "z", "terminal_1", 1)
	live.Project.Root = root
	live.Status.State = manifest.StateRunning
	m.rows = []Row{{Manifest: live, Live: true}}
	m.selectAt(0)
	if strings.Contains(m.footer(), "resurrect") {
		t.Error("resurrect chip must stay hidden on a live session")
	}

	dead := live
	dead.SessionID = "s2"
	dead.Slug = "s2"
	dead.Status.State = manifest.StateDead
	m.rows = []Row{{Manifest: dead, Live: false}}
	m.selectAt(0)
	if !strings.Contains(m.footer(), "resurrect") {
		t.Error("resurrect chip must show on a dead session")
	}
}
