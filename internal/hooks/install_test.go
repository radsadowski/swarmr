package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mergePath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "settings.json")
}

func TestMergeIdempotent(t *testing.T) {
	path := mergePath(t)
	ch1, err := MergeSettings(path, "/opt/swarmr hook", DefaultEvents)
	if err != nil {
		t.Fatalf("first merge: %v", err)
	}
	if !ch1 {
		t.Fatal("first merge must change the file")
	}
	ch2, err := MergeSettings(path, "/opt/swarmr hook", DefaultEvents)
	if err != nil {
		t.Fatalf("second merge: %v", err)
	}
	if ch2 {
		t.Fatal("second merge must be a no-op")
	}

	var settings map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatalf("settings not valid JSON: %v", err)
	}
	hooksObj, _ := settings["hooks"].(map[string]any)
	if hooksObj == nil {
		t.Fatal("hooks missing")
	}
	pre, _ := json.Marshal(hooksObj["PreToolUse"])
	// Exactly one matcher group with exactly one command.
	if strings.Count(string(pre), "/opt/swarmr hook") != 1 {
		t.Errorf("PreToolUse entries = %s", pre)
	}
}

func TestMergePreservesOtherKeys(t *testing.T) {
	path := mergePath(t)
	os.WriteFile(path, []byte(`{"model":"kimi","permissions":{"allow":["Bash"]}}`), 0o600)
	if _, err := MergeSettings(path, "/opt/swarmr hook", MinimalEvents); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var settings map[string]any
	json.Unmarshal(data, &settings)
	if settings["model"] != "kimi" {
		t.Errorf("model key lost: %s", data)
	}
	if _, ok := settings["permissions"]; !ok {
		t.Error("permissions key lost")
	}
	if _, ok := settings["hooks"]; !ok {
		t.Error("hooks key missing")
	}
	// Backup written.
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Error("backup missing")
	}
}

func TestMergeRefusesMalformed(t *testing.T) {
	path := mergePath(t)
	os.WriteFile(path, []byte("{definitely not json"), 0o600)
	if _, err := MergeSettings(path, "/opt/swarmr hook", MinimalEvents); err == nil {
		t.Fatal("merge must refuse to clobber malformed settings")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "{definitely not json" {
		t.Error("original file must be untouched")
	}
}

func TestMergeKeepsExistingHookEntries(t *testing.T) {
	path := mergePath(t)
	os.WriteFile(path, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"user-script.sh"}]}]}}`), 0o600)
	if _, err := MergeSettings(path, "/opt/swarmr hook", MinimalEvents); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "user-script.sh") {
		t.Error("existing user hook entry lost")
	}
}
