package manifest

import "time"

// State is the lifecycle state of an agent session.
type State string

const (
	StatePlanning State = "planning"
	StateRunning  State = "running"
	StateTesting  State = "testing"
	StateWaiting  State = "waiting"
	StateError    State = "error"
	StateIdle     State = "idle"
	StateDead     State = "dead"
	StateUnknown  State = "unknown"
)

// Project identifies the repository a session belongs to.
type Project struct {
	Name string `json:"name"`
	Root string `json:"root"`
}

// Worktree is the git worktree backing a session.
type Worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
}

// Agent describes the agent process running in the session.
type Agent struct {
	Kind            string `json:"kind"`
	KimchiSessionID string `json:"kimchi_session_id,omitempty"`
	Cmd             string `json:"cmd,omitempty"`
}

// Zellij records which zellij session, tab, and pane host the agent.
type Zellij struct {
	Session string `json:"session,omitempty"`
	TabID   int    `json:"tab_id,omitempty"`
	PaneID  string `json:"pane_id,omitempty"`
}

// Status is the last observed agent state, with the event that caused it.
type Status struct {
	State       State     `json:"state"`
	Reason      string    `json:"reason,omitempty"`
	Since       time.Time `json:"since"`
	LastEventAt time.Time `json:"last_event_at"`
}

// EventEntry is one recorded activity item on a manifest: a hook event
// or a lifecycle change. The inspect view renders these as a timeline.
type EventEntry struct {
	At     time.Time `json:"at"`
	Event  string    `json:"event"`
	Tool   string    `json:"tool,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

// eventLogCap bounds the on-manifest event history.
const eventLogCap = 30

// LogEvent appends one entry, keeping the newest eventLogCap entries.
func (m *Manifest) LogEvent(entry EventEntry) {
	entry.At = entry.At.UTC()
	m.Events = append(m.Events, entry)
	if len(m.Events) > eventLogCap {
		m.Events = m.Events[len(m.Events)-eventLogCap:]
	}
}

// Manifest is the on-disk record of one agent session. It is the single
// source of truth shared by hooks, the dashboard, and gc.
type Manifest struct {
	SessionID string `json:"session_id"`
	Slug      string `json:"slug"`
	// Description is the user-given purpose of the session. Free text.
	Description string `json:"description,omitempty"`
	// ReviewOfSessionID links a review child to its source swarmr session.
	// Review children share the source worktree and never own its cleanup.
	ReviewOfSessionID string `json:"review_of_session_id,omitempty"`
	// BranchedFromSessionID records the session this one branched from. The
	// link is informational only. Unlike a review child, a branch child owns
	// its worktree and branch, including their cleanup.
	BranchedFromSessionID string     `json:"branched_from_session_id,omitempty"`
	Project               Project    `json:"project"`
	Worktree              Worktree   `json:"worktree"`
	// PullRequestURL is the last remote PR link known for the session
	// branch. The dashboard records it when gh reports an open PR and
	// keeps it until another PR replaces it, so the association with
	// the session survives restarts.
	PullRequestURL string       `json:"pull_request_url,omitempty"`
	Agent          Agent        `json:"agent"`
	Zellij         Zellij       `json:"zellij"`
	Status         Status       `json:"status"`
	Events         []EventEntry `json:"events,omitempty"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

// ProjectKey returns the manifest directory key for the project.
func (m *Manifest) ProjectKey() string {
	return ProjectKey(m.Project.Root)
}

// MarkState switches the status state and records why. A state change
// updates Since; a repeat of the same state only refreshes LastEventAt.
func (m *Manifest) MarkState(state State, reason string, now time.Time) {
	now = now.UTC()
	m.Status.LastEventAt = now
	if m.Status.State != state {
		m.Status.State = state
		m.Status.Reason = reason
		m.Status.Since = now
	} else if reason != "" {
		m.Status.Reason = reason
	}
}
