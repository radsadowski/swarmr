package zellij

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func keybindPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "config.kdl")
}

func TestMergeKeybindCreatesConfig(t *testing.T) {
	path := keybindPath(t)
	changed, err := MergeKeybindConfig(path, "/opt/swarmr")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !changed {
		t.Fatal("first merge must change the file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	src := string(data)
	for _, want := range []string{
		"keybinds {",
		keybindMarkerBegin,
		keybindMarkerEnd,
		`shared_except "locked" {`,
		`bind "Alt m" "Alt M" {`,
		`Run "/opt/swarmr" "tui" {`,
		"floating true",
		"close_on_exit true",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("config missing %q:\n%s", want, src)
		}
	}
	if strings.Count(src, keybindMarkerBegin) != 1 {
		t.Errorf("begin marker count = %d", strings.Count(src, keybindMarkerBegin))
	}
}

func TestMergeKeybindIdempotent(t *testing.T) {
	path := keybindPath(t)
	if _, err := MergeKeybindConfig(path, "/opt/swarmr"); err != nil {
		t.Fatalf("first merge: %v", err)
	}
	changed, err := MergeKeybindConfig(path, "/opt/swarmr")
	if err != nil {
		t.Fatalf("second merge: %v", err)
	}
	if changed {
		t.Fatal("second merge must be a no-op")
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), `Run "/opt/swarmr" "tui"`) != 1 {
		t.Errorf("keybind duplicated:\n%s", data)
	}
}

func TestMergeKeybindInsertsIntoExistingKeybinds(t *testing.T) {
	path := keybindPath(t)
	original := "keybinds clear-defaults=true {\n" +
		"    normal {\n" +
		`        bind "Alt q" { Quit; }` + "\n" +
		"    }\n" +
		"}\n" +
		"\n" +
		"theme \"gruvbox-dark\"\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := MergeKeybindConfig(path, "/opt/swarmr")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !changed {
		t.Fatal("merge must change the file")
	}
	data, _ := os.ReadFile(path)
	src := string(data)
	if !strings.Contains(src, `bind "Alt q" { Quit; }`) {
		t.Errorf("existing binding lost:\n%s", src)
	}
	if !strings.Contains(src, `theme "gruvbox-dark"`) {
		t.Errorf("following nodes lost:\n%s", src)
	}
	if begin := strings.Index(src, keybindMarkerBegin); begin < 0 {
		t.Fatalf("managed block missing:\n%s", src)
	} else if end := strings.Index(src, keybindMarkerEnd); end < begin {
		t.Errorf("managed block order wrong:\n%s", src)
	}
	// The block must sit inside keybinds, before the theme node.
	if strings.Index(src, keybindMarkerEnd) > strings.Index(src, `theme "gruvbox-dark"`) {
		t.Errorf("managed block inserted after keybinds block:\n%s", src)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Error("backup missing")
	}
}

func TestMergeKeybindAddsKeybindsWhenMissing(t *testing.T) {
	path := keybindPath(t)
	if err := os.WriteFile(path, []byte("theme \"gruvbox-dark\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := MergeKeybindConfig(path, "/opt/swarmr")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !changed {
		t.Fatal("merge must change the file")
	}
	data, _ := os.ReadFile(path)
	src := string(data)
	if !strings.Contains(src, `theme "gruvbox-dark"`) {
		t.Errorf("existing config lost:\n%s", src)
	}
	if !strings.Contains(src, "keybinds {") || !strings.Contains(src, keybindMarkerBegin) {
		t.Errorf("keybinds block missing:\n%s", src)
	}
}

func TestMergeKeybindReplacesManagedBlock(t *testing.T) {
	path := keybindPath(t)
	if _, err := MergeKeybindConfig(path, "/opt/old/swarmr"); err != nil {
		t.Fatal(err)
	}
	changed, err := MergeKeybindConfig(path, "/opt/new/swarmr")
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if !changed {
		t.Fatal("path change must rewrite the block")
	}
	data, _ := os.ReadFile(path)
	src := string(data)
	if strings.Contains(src, "/opt/old/swarmr") {
		t.Errorf("old path kept:\n%s", src)
	}
	if strings.Count(src, keybindMarkerBegin) != 1 || strings.Count(src, keybindMarkerEnd) != 1 {
		t.Errorf("markers duplicated:\n%s", src)
	}
	if strings.Count(src, `Run "/opt/new/swarmr" "tui"`) != 1 {
		t.Errorf("new path missing:\n%s", src)
	}
}

func TestMergeKeybindRefusesConflict(t *testing.T) {
	path := keybindPath(t)
	original := "keybinds {\n" +
		"    shared_except \"locked\" {\n" +
		`        bind "Alt m" { Run "missionctl" "zellij-toggle" { floating true; } }` + "\n" +
		"    }\n" +
		"}\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := MergeKeybindConfig(path, "/opt/swarmr"); err == nil {
		t.Fatal("merge must refuse a conflicting Alt m binding")
	}
	data, _ := os.ReadFile(path)
	if string(data) != original {
		t.Error("conflicting config must be untouched")
	}
}

func TestMergeKeybindIgnoresCommentAndStringBraces(t *testing.T) {
	path := keybindPath(t)
	original := "// Alt m used to belong to another tool\n" +
		"keybinds {\n" +
		"    normal {\n" +
		"        // bind \"Alt m\" { Quit; }\n" +
		`        bind "Alt q" { Run "sh" "-c" "echo }" { floating true; } }` + "\n" +
		"    }\n" +
		"}\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := MergeKeybindConfig(path, "/opt/swarmr")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !changed {
		t.Fatal("merge must change the file")
	}
	data, _ := os.ReadFile(path)
	src := string(data)
	if !strings.Contains(src, keybindMarkerBegin) {
		t.Errorf("managed block missing:\n%s", src)
	}
	// The managed block must land inside keybinds, not after its closing brace.
	if strings.LastIndex(src, keybindMarkerEnd) > strings.LastIndex(src, "}") {
		t.Errorf("managed block placed outside keybinds:\n%s", src)
	}
}

func TestKeybindConfigPath(t *testing.T) {
	t.Setenv("ZELLIJ_CONFIG_FILE", "/tmp/explicit.kdl")
	t.Setenv("ZELLIJ_CONFIG_DIR", "/tmp/dir")
	got, err := KeybindConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != "/tmp/explicit.kdl" {
		t.Errorf("ZELLIJ_CONFIG_FILE path = %q", got)
	}

	t.Setenv("ZELLIJ_CONFIG_FILE", "")
	got, err = KeybindConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != "/tmp/dir/config.kdl" {
		t.Errorf("ZELLIJ_CONFIG_DIR path = %q", got)
	}

	t.Setenv("ZELLIJ_CONFIG_DIR", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err = KeybindConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".config", "zellij", "config.kdl")
	if got != want {
		t.Errorf("default path = %q, want %q", got, want)
	}
}
