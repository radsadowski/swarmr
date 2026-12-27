package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// hookCmd is one command entry inside a hook matcher group.
type hookCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// hookEntry is one matcher group for an event.
type hookEntry struct {
	Matcher string    `json:"matcher,omitempty"`
	Hooks   []hookCmd `json:"hooks"`
}

// DefaultEvents covers error and subagent fidelity through Kimchi's
// adapter. PostToolUseFailure and StopFail are Kimchi extensions of the
// Claude protocol; Claude Code ignores them only if it tolerates unknown
// event names, so use MinimalEvents when both agents share the file.
var DefaultEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PostToolUseFailure", "Stop", "StopFail", "SubagentStart", "SubagentStop",
	"SessionEnd",
}

// MinimalEvents contains only events Claude Code itself understands.
var MinimalEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop",
	"SessionEnd",
}

// MergeSettings adds one swarmr hook entry per event to the Claude-format
// settings file at path. It is idempotent per command, keeps all other
// settings keys untouched, refuses to clobber a malformed file, and
// writes a .bak backup before changing anything.
func MergeSettings(path, command string, events []string) (bool, error) {
	base := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &base); err != nil {
				return false, fmt.Errorf("existing settings are not valid JSON, not touching %s: %w", path, err)
			}
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}

	var hooksMap map[string][]hookEntry
	if raw, ok := base["hooks"]; ok && len(raw) > 0 {
		if err := json.Unmarshal(raw, &hooksMap); err != nil {
			return false, fmt.Errorf("existing hooks value is not an object: %w", err)
		}
	} else {
		hooksMap = map[string][]hookEntry{}
	}

	changed := false
	for _, ev := range events {
		entries := hooksMap[ev]
		if hasCommand(entries, command) {
			continue
		}
		hooksMap[ev] = append(entries, hookEntry{
			Matcher: "*",
			Hooks:   []hookCmd{{Type: "command", Command: command}},
		})
		changed = true
	}
	if !changed {
		return false, nil
	}

	hooksJSON, err := json.MarshalIndent(hooksMap, "", "  ")
	if err != nil {
		return false, err
	}
	base["hooks"] = hooksJSON

	if data, err := os.ReadFile(path); err == nil {
		if err := os.WriteFile(path+".bak", data, 0o600); err != nil {
			return false, err
		}
	}

	out, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return false, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return false, err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return false, err
	}
	return true, os.Rename(tmpName, path)
}

func hasCommand(entries []hookEntry, command string) bool {
	for _, e := range entries {
		for _, h := range e.Hooks {
			if h.Command == command {
				return true
			}
		}
	}
	return false
}

// Install merges the swarmr hook entries into ~/.claude/settings.json.
// It returns the settings path so the caller can print next steps.
func Install(events []string) (changed bool, settingsPath string, err error) {
	settingsPath, err = SettingsPath()
	if err != nil {
		return false, "", err
	}
	binPath, err := CommandPath()
	if err != nil {
		return false, settingsPath, err
	}
	changed, err = MergeSettings(settingsPath, binPath+" hook", events)
	return changed, settingsPath, err
}
