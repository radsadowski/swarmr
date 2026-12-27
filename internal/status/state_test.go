package status

import (
	"strings"
	"testing"
	"time"

	"swarmr/internal/hookevent"
	"swarmr/internal/manifest"
)

func now() time.Time { return time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC) }

func ev(name, tool, cmd, file string) *hookevent.Event {
	return &hookevent.Event{Name: name, ToolName: tool, ToolCommand: cmd, ToolFilePath: file, SessionID: "k1"}
}

func newM() *manifest.Manifest {
	m := &manifest.Manifest{SessionID: "abc", Slug: "s1"}
	m.Status.State = manifest.StateUnknown
	return m
}

func TestEventMapping(t *testing.T) {
	cases := []struct {
		event *hookevent.Event
		want  manifest.State
	}{
		{ev("SessionStart", "", "", ""), manifest.StateIdle},
		{ev("UserPromptSubmit", "", "", ""), manifest.StateRunning},
		{ev("Stop", "", "", ""), manifest.StateWaiting},
		{ev("StopFail", "", "", ""), manifest.StateError},
		{ev("PostToolUseFailure", "Bash", "", ""), manifest.StateError},
		{ev("SessionEnd", "", "", ""), manifest.StateDead},
		{ev("SubagentStart", "", "", ""), manifest.StateRunning},
		{ev("PostToolUse", "Bash", "ls", ""), manifest.StateRunning},
		{ev("PreToolUse", "Read", "", ""), manifest.StateRunning},
	}
	for _, c := range cases {
		m := newM()
		Apply(m, c.event, now())
		if m.Status.State != c.want {
			t.Errorf("event %s: state = %s, want %s (status %+v)", c.event.Name, m.Status.State, c.want, m.Status)
		}
	}
}

func TestBashTestCommand(t *testing.T) {
	for _, cmd := range []string{"go test ./...", "npm run test", "cargo test --all", "make test && make lint", "pytest -q"} {
		m := newM()
		Apply(m, ev("PreToolUse", "Bash", cmd, ""), now())
		if m.Status.State != manifest.StateTesting {
			t.Errorf("cmd %q: state = %s, want testing", cmd, m.Status.State)
		}
	}
	// Non-test bash stays running.
	m := newM()
	Apply(m, ev("PreToolUse", "Bash", "ls -la", ""), now())
	if m.Status.State != manifest.StateRunning {
		t.Errorf("ls: state = %s, want running", m.Status.State)
	}
	// NOT a test command despite containing the word.
	m2 := newM()
	Apply(m2, ev("PreToolUse", "Bash", "git log", ""), now())
	if m2.Status.State != manifest.StateRunning {
		t.Errorf("git log: state = %s", m2.Status.State)
	}
}

func TestPlanFileEdit(t *testing.T) {
	m := newM()
	Apply(m, ev("PreToolUse", "Write", "", "/repo/.kimchi/plans/fix.md"), now())
	if m.Status.State != manifest.StatePlanning {
		t.Errorf("plan write: state = %s", m.Status.State)
	}
	m2 := newM()
	Apply(m2, ev("PreToolUse", "Edit", "", "/repo/src/main.go"), now())
	if m2.Status.State != manifest.StateRunning {
		t.Errorf("source edit: state = %s, want running", m2.Status.State)
	}
}

func TestStaleness(t *testing.T) {
	m := newM()
	t0 := now()
	Apply(m, ev("UserPromptSubmit", "", "", ""), t0)
	if !m.Status.Since.Equal(t0) {
		t.Errorf("first running event must set Since: %v", m.Status.Since)
	}
	t1 := t0.Add(30 * time.Second)
	Apply(m, ev("PostToolUse", "Bash", "ls", ""), t1)
	if !m.Status.Since.Equal(t0) {
		t.Errorf("same-state event must keep Since: %v", m.Status.Since)
	}
	if !m.Status.LastEventAt.Equal(t1) {
		t.Errorf("LastEventAt must refresh: %v", m.Status.LastEventAt)
	}
	t2 := t1.Add(time.Second)
	Apply(m, ev("Stop", "", "", ""), t2)
	if !m.Status.Since.Equal(t2) || m.Status.State != manifest.StateWaiting {
		t.Errorf("state change must move Since: %+v", m.Status)
	}
}

func TestUnknownEventOnlyRefreshes(t *testing.T) {
	m := newM()
	m.Status.State = manifest.StateWaiting
	m.Status.Since = now()
	Apply(m, ev("MessageEnd", "", "", ""), now().Add(time.Second))
	if m.Status.State != manifest.StateWaiting {
		t.Errorf("unknown event must not change state: %s", m.Status.State)
	}
}

func TestDeadOnMissingPane(t *testing.T) {
	m := newM()
	m.Status.State = manifest.StateRunning
	if !ReconcileLiveness(m, false, now()) {
		t.Error("dead pane must change the manifest")
	}
	if m.Status.State != manifest.StateDead {
		t.Errorf("state = %s, want dead", m.Status.State)
	}
	// Idempotent.
	if ReconcileLiveness(m, false, now()) {
		t.Error("already-dead manifest must not change again")
	}
	// Alive panes never change anything.
	if ReconcileLiveness(m, true, now()) {
		t.Error("alive pane must not change the manifest")
	}
}

func TestReasonTextsShort(t *testing.T) {
	m := newM()
	Apply(m, ev("PreToolUse", "Bash", "go test", ""), now())
	if strings.ContainsAny(m.Status.Reason, "\n") {
		t.Errorf("reason must be single-line: %q", m.Status.Reason)
	}
}
