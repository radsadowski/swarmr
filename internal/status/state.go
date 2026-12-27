package status

import (
	"regexp"
	"strings"
	"time"

	"swarmr/internal/hookevent"
	"swarmr/internal/manifest"
)

// testCmdRe matches test-runner invocations inside a Bash command.
var testCmdRe = regexp.MustCompile(`(?i)(^|[\s;&|(])(go test|npm (run )?test|yarn test|pnpm (run )?test|pytest|cargo test|make test|mvn test|gradle test|jest|vitest|rspec|phpunit)`)

// planPathRe matches writes into the plan directory.
var planPathRe = regexp.MustCompile(`(^|/)\.kimchi/plans/`)

// editTools are the tools that modify files.
var editTools = map[string]bool{
	"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true,
}

// Apply maps one hook event onto the manifest's status. Unknown events
// only refresh the activity timestamp: they must never destroy a state
// that took effort to establish.
//
// Known limits (by design, see plan Decision Log):
//   - `waiting` covers both "turn finished" and "blocked on approval":
//     Kimchi's adapter has no Notification event.
//   - `planning` is heuristic: it triggers on writes into .kimchi/plans/.
func Apply(m *manifest.Manifest, ev *hookevent.Event, now time.Time) {
	now = now.UTC()
	switch ev.Name {
	case "SessionStart":
		m.MarkState(manifest.StateIdle, "session started", now)
	case "UserPromptSubmit":
		m.MarkState(manifest.StateRunning, "prompt submitted", now)
	case "PreToolUse":
		switch {
		case ev.ToolName == "Bash" && testCmdRe.MatchString(ev.ToolCommand):
			m.MarkState(manifest.StateTesting, "running tests", now)
		case editTools[ev.ToolName] && planPathRe.MatchString(ev.ToolFilePath):
			m.MarkState(manifest.StatePlanning, "editing plan", now)
		case ev.ToolName != "":
			tool := strings.ToLower(ev.ToolName)
			m.MarkState(manifest.StateRunning, "tool: "+tool, now)
		default:
			m.Status.LastEventAt = now
		}
	case "PostToolUse":
		m.MarkState(manifest.StateRunning, "tool done", now)
	case "PostToolUseFailure":
		m.MarkState(manifest.StateError, "tool failed: "+strings.ToLower(ev.ToolName), now)
	case "Stop":
		m.MarkState(manifest.StateWaiting, "turn finished", now)
	case "StopFail":
		reason := ev.StopReason
		if reason == "" {
			reason = "error"
		}
		m.MarkState(manifest.StateError, "run failed: "+reason, now)
	case "SessionEnd":
		m.MarkState(manifest.StateDead, "session ended", now)
	case "SubagentStart", "SubagentStop":
		m.MarkState(manifest.StateRunning, "subagents active", now)
	default:
		m.Status.LastEventAt = now
	}
}

// ReconcileLiveness marks a session dead when its pane is gone. It
// returns whether the manifest changed. The TUI calls this on every
// reconcile tick with pane liveness from the zellij driver.
func ReconcileLiveness(m *manifest.Manifest, paneAlive bool, now time.Time) bool {
	if !paneAlive && m.Status.State != manifest.StateDead {
		m.MarkState(manifest.StateDead, "pane gone", now.UTC())
		return true
	}
	return false
}
