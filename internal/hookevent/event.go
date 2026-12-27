// Package hookevent parses the agent lifecycle hook wire format.
// The canonical format is the Claude Code hook protocol (Kimchi emits it
// through its claude-code-hook-adapter); Kimchi's native bash-hook
// environment variables serve as a fallback.
package hookevent

import (
	"bytes"
	"encoding/json"
	"io"
)

// Event is one agent lifecycle hook payload.
type Event struct {
	Name         string `json:"hook_event_name"`
	SessionID    string `json:"session_id"`
	Cwd          string `json:"cwd"`
	Transcript   string `json:"transcript_path"`
	ToolName     string `json:"tool_name"`
	Prompt       string `json:"prompt"`
	StopReason   string `json:"stop_reason"`
	ToolCommand  string `json:"-"`
	ToolFilePath string `json:"-"`
}

// claudeToolInput carries the fields swarmr reads from tool_input.
type claudeToolInput struct {
	Command  string `json:"command"`
	FilePath string `json:"file_path"`
}

// Parse reads a hook payload. It never returns an error for anything an
// agent could send: malformed input yields a nil event, and callers
// treat nil as "nothing to do". Environment variables fill gaps when the
// payload comes from Kimchi's native bash hooks.
func Parse(in io.Reader, getenv func(string) string) (*Event, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	var ev Event
	if len(bytes.TrimSpace(data)) > 0 {
		var raw struct {
			Event
			ToolInput json.RawMessage `json:"tool_input"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
		ev = raw.Event
		var ti claudeToolInput
		if err := json.Unmarshal(raw.ToolInput, &ti); err == nil {
			ev.ToolCommand = ti.Command
			ev.ToolFilePath = ti.FilePath
		}
	}

	// Kimchi native bash-hook fallbacks.
	if ev.Name == "" {
		switch e := getenv("KIMCHI_HOOK_EVENT"); e {
		case "tool_call":
			ev.Name = "PreToolUse"
		case "tool_result":
			ev.Name = "PostToolUse"
		case "":
			// no env signal either
		default:
			ev.Name = e
		}
	}
	if ev.ToolName == "" {
		ev.ToolName = getenv("KIMCHI_TOOL_NAME")
	}
	if ev.ToolCommand == "" {
		ev.ToolCommand = getenv("KIMCHI_TOOL_INPUT_COMMAND")
	}
	if ev.Cwd == "" {
		ev.Cwd = getenv("PWD")
	}

	if ev.Name == "" && ev.SessionID == "" {
		return nil, nil
	}
	return &ev, nil
}
