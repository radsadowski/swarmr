package launcher

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
)

// StampIdentity copies the current zellij environment into the manifest.
// It runs inside the session pane, where ZELLIJ_* is inherited.
func StampIdentity(m *manifest.Manifest) {
	if v := os.Getenv("ZELLIJ_SESSION_NAME"); v != "" {
		m.Zellij.Session = v
	}
	if v := os.Getenv("ZELLIJ_TAB_ID"); v != "" {
		if id, err := strconv.Atoi(v); err == nil {
			m.Zellij.TabID = id
		}
	}
	if v := os.Getenv("ZELLIJ_PANE_ID"); v != "" {
		if _, err := strconv.Atoi(strings.TrimPrefix(v, "terminal_")); err == nil {
			m.Zellij.PaneID = v
		}
	}
}

// BuildAgentCmd resolves the command line the pane should exec, from the
// config templates. A stored Kimchi conversation id selects the resume
// template; the {session_id} placeholder is replaced.
func BuildAgentCmd(m *manifest.Manifest, cfg config.Config) (string, error) {
	if m.Agent.Kind != "kimchi" {
		return "", fmt.Errorf("unknown agent kind %q", m.Agent.Kind)
	}
	if m.Agent.KimchiSessionID != "" {
		return strings.ReplaceAll(cfg.Agents.Kimchi.ResumeCmd, "{session_id}", m.Agent.KimchiSessionID), nil
	}
	return cfg.Agents.Kimchi.Cmd, nil
}

// lookupPath and execAgent are vars so tests can stub them.
var (
	lookupPath = execLookPathImpl
	execAgent  = func(shell, cmd string, env []string) error {
		return syscall.Exec(shell, []string{"sh", "-c", cmd}, env)
	}
)

// Run stamps identity into the manifest named by sessionID and replaces
// the process with the agent command. On success it never returns: the
// pane process becomes the agent.
func Run(store *manifest.Store, cfg config.Config, sessionID string) error {
	m, err := findByID(store, sessionID)
	if err != nil {
		return err
	}

	StampIdentity(m)
	cmd, err := BuildAgentCmd(m, cfg)
	if err != nil {
		return err
	}
	m.Agent.Cmd = cmd
	if err := store.Save(m); err != nil {
		return err
	}

	shell, err := lookupPath("sh")
	if err != nil {
		return err
	}
	env := append(os.Environ(), "SWARMR_SESSION_ID="+sessionID)
	return execAgent(shell, cmd, env)
}

func findByID(store *manifest.Store, sessionID string) (*manifest.Manifest, error) {
	all, err := store.List()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].SessionID == sessionID {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("no manifest for session %s", sessionID)
}
