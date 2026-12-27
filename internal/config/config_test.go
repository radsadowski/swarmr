package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	c := Default()
	if c.WorktreesDir != ".worktrees" {
		t.Errorf("WorktreesDir = %q, want .worktrees", c.WorktreesDir)
	}
	if c.BranchPrefix != "swarmr" {
		t.Errorf("BranchPrefix = %q, want swarmr", c.BranchPrefix)
	}
	if c.StaleAfter != 30*time.Minute {
		t.Errorf("StaleAfter = %v, want 30m", c.StaleAfter)
	}
	if c.Agents.Kimchi.Cmd != "kimchi" {
		t.Errorf("kimchi cmd = %q, want kimchi", c.Agents.Kimchi.Cmd)
	}
	if c.Agents.Kimchi.ResumeCmd != "kimchi -r {session_id}" {
		t.Errorf("kimchi resume_cmd = %q", c.Agents.Kimchi.ResumeCmd)
	}
	for _, state := range []string{"planning", "running", "testing", "waiting", "error", "idle", "dead"} {
		if c.Colors[state] == "" {
			t.Errorf("missing default color for state %q", state)
		}
	}
}

func TestParse(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfgDir := filepath.Join(dir, "swarmr")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cfgDir, "config.toml")
	content := `
worktrees_dir = "wt"
branch_prefix = "agent"
stale_after = "2h"

[agents.kimchi]
cmd = "kimchi --no-banner"
resume_cmd = "kimchi -r {session_id}"

[colors]
running = "200"
`
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.WorktreesDir != "wt" || c.BranchPrefix != "agent" {
		t.Errorf("overlay failed: %+v", c)
	}
	if c.StaleAfter != 2*time.Hour {
		t.Errorf("StaleAfter = %v, want 2h", c.StaleAfter)
	}
	if c.Agents.Kimchi.Cmd != "kimchi --no-banner" {
		t.Errorf("kimchi cmd = %q", c.Agents.Kimchi.Cmd)
	}
	if c.Colors["running"] != "200" {
		t.Errorf("colors.running = %q, want 200", c.Colors["running"])
	}
	if c.Colors["planning"] != "208" {
		t.Errorf("colors.planning = %q, want default 208", c.Colors["planning"])
	}
}

func TestLoadNoFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, err := Load()
	if err != nil {
		t.Fatalf("Load with no file: %v", err)
	}
	if c.WorktreesDir != ".worktrees" {
		t.Errorf("expected defaults, got %+v", c)
	}
}
