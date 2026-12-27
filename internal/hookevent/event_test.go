package hookevent

import (
	"strings"
	"testing"
)

func getenv(m map[string]string) func(string) string {
	return func(k string) string {
		return m[k]
	}
}

func TestClaudePayload(t *testing.T) {
	payload := `{
	  "hook_event_name": "PreToolUse",
	  "session_id": "kimchi-9",
	  "cwd": "/repo",
	  "transcript_path": "/t.jsonl",
	  "tool_name": "Bash",
	  "tool_input": {"command": "go test ./...", "description": "run tests"}
	}`
	ev, err := Parse(strings.NewReader(payload), getenv(nil))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Name != "PreToolUse" || ev.SessionID != "kimchi-9" || ev.ToolName != "Bash" {
		t.Errorf("fields wrong: %+v", ev)
	}
	if ev.ToolCommand != "go test ./..." {
		t.Errorf("ToolCommand = %q", ev.ToolCommand)
	}
}

func TestClaudeStopPayload(t *testing.T) {
	ev, err := Parse(strings.NewReader(`{"hook_event_name":"StopFail","session_id":"s","stop_reason":"error"}`), getenv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Name != "StopFail" || ev.StopReason != "error" {
		t.Errorf("fields wrong: %+v", ev)
	}
}

func TestKimchiEnvFallback(t *testing.T) {
	env := map[string]string{
		"KIMCHI_HOOK_EVENT":          "tool_call",
		"KIMCHI_TOOL_NAME":           "bash",
		"KIMCHI_TOOL_INPUT_COMMAND": "npm test",
	}
	ev, err := Parse(strings.NewReader(""), getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	if ev == nil {
		t.Fatal("env-only payload must produce an event")
	}
	if ev.Name != "PreToolUse" || ev.ToolName != "bash" || ev.ToolCommand != "npm test" {
		t.Errorf("env fallback wrong: %+v", ev)
	}
}

func TestGarbageIsNilNotError(t *testing.T) {
	for _, in := range []string{"", "garbage", "{", "42"} {
		ev, err := Parse(strings.NewReader(in), getenv(nil))
		if in == "42" || in == "{" || in == "garbage" {
			if err == nil {
				// Malformed JSON yields an error; Handle ignores it. That is fine,
				// but an event must never be produced from it.
				if ev != nil {
					t.Errorf("Parse(%q) produced an event", in)
				}
			}
			continue
		}
		if ev != nil || err != nil {
			t.Errorf("Parse(%q) = %v, %v; want nil, nil", in, ev, err)
		}
	}
}

func TestToolInputWrongShape(t *testing.T) {
	ev, err := Parse(strings.NewReader(`{"hook_event_name":"PreToolUse","tool_input":"just a string"}`), getenv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if ev == nil || ev.ToolCommand != "" || ev.ToolFilePath != "" {
		t.Errorf("non-object tool_input must be ignored: %+v", ev)
	}
}
