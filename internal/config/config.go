package config

import (
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

// AgentConfig holds the launch and resume command templates for one agent kind.
type AgentConfig struct {
	// Cmd starts a fresh conversation, run inside the session worktree.
	Cmd string `toml:"cmd"`
	// ResumeCmd resumes a stored conversation. The placeholder
	// {session_id} is replaced with the stored Kimchi session id.
	ResumeCmd string `toml:"resume_cmd"`
}

// Config is the user configuration. Every key is optional.
type Config struct {
	// WorktreesDir is the directory (inside the repo) that holds session worktrees.
	WorktreesDir string `toml:"worktrees_dir"`
	// BranchPrefix is the branch namespace for session branches.
	BranchPrefix string `toml:"branch_prefix"`
	// StaleAfter is how long a session may show no hook activity before gc flags it.
	StaleAfter time.Duration `toml:"stale_after"`
	// Agents maps an agent kind to its launch commands.
	Agents struct {
		Kimchi AgentConfig `toml:"kimchi"`
	} `toml:"agents"`
	// Colors maps a status state to an ANSI 256-color code.
	Colors map[string]string `toml:"colors"`
}

// Default returns the built-in configuration.
func Default() Config {
	var c Config
	c.WorktreesDir = ".worktrees"
	c.BranchPrefix = "swarmr"
	c.StaleAfter = 30 * time.Minute
	c.Agents.Kimchi = AgentConfig{
		Cmd:       "kimchi",
		ResumeCmd: "kimchi -r {session_id}",
	}
	c.Colors = map[string]string{
		"planning": "208",
		"running":  "39",
		"testing":  "135",
		"waiting":  "214",
		"error":    "196",
		"idle":     "245",
		"dead":     "238",
		"unknown":  "240",
	}
	return c
}

// Dir returns the configuration directory: $XDG_CONFIG_HOME/swarmr, else ~/.config/swarmr.
func Dir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "swarmr")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "swarmr"
	}
	return filepath.Join(home, ".config", "swarmr")
}

// Path returns the configuration file path.
func Path() string {
	return filepath.Join(Dir(), "config.toml")
}

// Load returns the default configuration overlaid with the user file when it exists.
// A missing file is not an error.
func Load() (Config, error) {
	c := Default()
	data, err := os.ReadFile(Path())
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	if _, err := toml.Decode(string(data), &c); err != nil {
		return Default(), err
	}
	return c, nil
}
