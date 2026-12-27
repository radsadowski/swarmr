package hooks

import (
	"io"
	"os"
	"path/filepath"
	"time"

	"swarmr/internal/hookevent"
	"swarmr/internal/manifest"
	"swarmr/internal/status"
)

// Handle ingests one hook event: find the manifest, stamp identity,
// apply the status mapping, save. It never returns an error that would
// fail the agent's hook (the caller always exits 0).
//
// Manifest lookup order:
//  1. SWARMR_SESSION_ID in the environment (set by `swarmr launch`)
//  2. the agent conversation id recorded in a manifest
//
// Sessions not created by swarmr are ignored.
func Handle(store *manifest.Store, in io.Reader, getenv func(string) string) error {
	ev, err := hookevent.Parse(in, getenv)
	if err != nil || ev == nil {
		return nil
	}
	all, err := store.List()
	if err != nil {
		return nil
	}
	var m *manifest.Manifest
	if sid := getenv("SWARMR_SESSION_ID"); sid != "" {
		for i := range all {
			if all[i].SessionID == sid {
				m = &all[i]
				break
			}
		}
	}
	if m == nil && ev.SessionID != "" {
		for i := range all {
			if all[i].Agent.KimchiSessionID == ev.SessionID {
				m = &all[i]
				break
			}
		}
	}
	if m == nil {
		return nil
	}

	// Belt and braces: hooks also inherit ZELLIJ_*, so fill any identity
	// the launch wrapper could not see.
	StampZellij(m, getenv)
	if ev.SessionID != "" && m.Agent.KimchiSessionID != ev.SessionID {
		m.Agent.KimchiSessionID = ev.SessionID
	}

	status.Apply(m, ev, time.Now().UTC())
	m.LogEvent(manifest.EventEntry{
		At:     time.Now().UTC(),
		Event:  ev.Name,
		Tool:   ev.ToolName,
		Reason: m.Status.Reason,
	})
	if err := store.Save(m); err != nil {
		return nil
	}
	return nil
}

// StampZellij copies ZELLIJ_* values from the environment into the
// manifest without clobbering stored ones.
func StampZellij(m *manifest.Manifest, getenv func(string) string) {
	if v := getenv("ZELLIJ_SESSION_NAME"); v != "" && m.Zellij.Session == "" {
		m.Zellij.Session = v
	}
	if v := getenv("ZELLIJ_PANE_ID"); v != "" && m.Zellij.PaneID == "" {
		m.Zellij.PaneID = v
	}
}

// CommandPath returns the hook command to embed in settings: the
// absolute path of the swarmr binary, so hooks work regardless of PATH.
func CommandPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(exe)
}

// SettingsPath returns the hook settings file the adapters read.
func SettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}
