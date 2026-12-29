package kimchi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type recordedRequest struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func TestFork(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "requests.jsonl")
	useACPHelper(t, "success", logPath)
	worktree := filepath.Join(t.TempDir(), "worktree")

	childID, err := Fork(context.Background(), "source-kimchi", worktree)
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if childID != "review-kimchi" {
		t.Fatalf("child ID = %q", childID)
	}

	requests := readRequests(t, logPath)
	if len(requests) != 2 {
		t.Fatalf("got %d requests, want 2", len(requests))
	}
	if requests[0].Method != "initialize" || requests[0].ID != 1 {
		t.Fatalf("first request = %+v", requests[0])
	}
	var init initializeParams
	if err := json.Unmarshal(requests[0].Params, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != acpProtocolVersion || init.ClientInfo.Name != "swarmr" {
		t.Errorf("initialize params = %+v", init)
	}
	if requests[1].Method != "session/fork" || requests[1].ID != 2 {
		t.Fatalf("second request = %+v", requests[1])
	}
	var params struct {
		SessionID  string            `json:"sessionId"`
		CWD        string            `json:"cwd"`
		MCPServers []json.RawMessage `json:"mcpServers"`
		CursorID   *string           `json:"cursorId"`
	}
	if err := json.Unmarshal(requests[1].Params, &params); err != nil {
		t.Fatal(err)
	}
	absolute, _ := filepath.Abs(worktree)
	if params.SessionID != "source-kimchi" || params.CWD != absolute {
		t.Errorf("fork params = %+v", params)
	}
	if params.MCPServers == nil || len(params.MCPServers) != 0 {
		t.Errorf("mcpServers must be an empty array: %+v", params.MCPServers)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(requests[1].Params, &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["cursorId"]; exists {
		t.Error("cursorId must be omitted")
	}
}

func TestForkIgnoresNotifications(t *testing.T) {
	useACPHelper(t, "notifications", filepath.Join(t.TempDir(), "requests.jsonl"))
	childID, err := Fork(context.Background(), "source", t.TempDir())
	if err != nil || childID != "review-kimchi" {
		t.Fatalf("Fork = %q, %v", childID, err)
	}
}

func TestForkErrors(t *testing.T) {
	tests := []struct {
		name     string
		scenario string
		contains string
	}{
		{name: "missing capability", scenario: "no-fork", contains: "does not support ACP session forking"},
		{name: "null capability", scenario: "null-fork", contains: "does not support ACP session forking"},
		{name: "protocol mismatch", scenario: "wrong-version", contains: "protocol version 2"},
		{name: "fork rejected", scenario: "fork-error", contains: "turn in progress"},
		{name: "empty child", scenario: "empty-child", contains: "empty session ID"},
		{name: "malformed response", scenario: "malformed", contains: "read initialize response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useACPHelper(t, tt.scenario, filepath.Join(t.TempDir(), "requests.jsonl"))
			_, err := Fork(context.Background(), "source", t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tt.contains) {
				t.Fatalf("error = %v, want substring %q", err, tt.contains)
			}
		})
	}
}

func TestForkTimeout(t *testing.T) {
	useACPHelper(t, "timeout", filepath.Join(t.TempDir(), "requests.jsonl"))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := Fork(ctx, "source", t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cleanup blocked for %s", elapsed)
	}
}

func TestForkInputValidation(t *testing.T) {
	if _, err := Fork(context.Background(), "", t.TempDir()); err == nil {
		t.Error("empty source ID must fail")
	}
	if _, err := Fork(context.Background(), "source", ""); err == nil {
		t.Error("empty worktree must fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fork(ctx, "source", t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled error = %v", err)
	}
}

func TestForkStartFailure(t *testing.T) {
	old := acpCommandContext
	acpCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, filepath.Join(t.TempDir(), "missing-kimchi"))
	}
	defer func() { acpCommandContext = old }()
	if _, err := Fork(context.Background(), "source", t.TempDir()); err == nil || !strings.Contains(err.Error(), "start Kimchi ACP") {
		t.Fatalf("start error = %v", err)
	}
}

func useACPHelper(t *testing.T, scenario, logPath string) {
	t.Helper()
	old := acpCommandContext
	acpCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestACPHelperProcess$")
		cmd.Env = append(os.Environ(), "SWARMR_ACP_HELPER=1", "SWARMR_ACP_SCENARIO="+scenario, "SWARMR_ACP_LOG="+logPath)
		return cmd
	}
	t.Cleanup(func() { acpCommandContext = old })
}

func readRequests(t *testing.T, path string) []recordedRequest {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	var out []recordedRequest
	for decoder.More() {
		var req recordedRequest
		if err := decoder.Decode(&req); err != nil {
			t.Fatal(err)
		}
		out = append(out, req)
	}
	return out
}

func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("SWARMR_ACP_HELPER") != "1" {
		return
	}
	scenario := os.Getenv("SWARMR_ACP_SCENARIO")
	log, err := os.OpenFile(os.Getenv("SWARMR_ACP_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for {
		var req recordedRequest
		if err := decoder.Decode(&req); err != nil {
			_ = log.Close()
			os.Exit(0)
		}
		if err := json.NewEncoder(log).Encode(req); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if scenario == "malformed" {
			fmt.Fprintln(os.Stdout, "not-json")
			_ = log.Close()
			os.Exit(0)
		}
		if scenario == "timeout" {
			time.Sleep(30 * time.Second)
		}
		if scenario == "notifications" {
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{}})
		}
		switch req.Method {
		case "initialize":
			version := 1
			if scenario == "wrong-version" {
				version = 2
			}
			var fork any = map[string]any{}
			if scenario == "null-fork" {
				fork = nil
			}
			capabilities := map[string]json.RawMessage{}
			if scenario != "no-fork" {
				raw, _ := json.Marshal(fork)
				capabilities["fork"] = raw
			}
			_ = encoder.Encode(rpcRequestResult(req.ID, map[string]any{
				"protocolVersion":   version,
				"agentCapabilities": map[string]any{"sessionCapabilities": capabilities},
			}))
		case "session/fork":
			if scenario == "fork-error" {
				_ = encoder.Encode(map[string]any{
					"jsonrpc": "2.0", "id": req.ID,
					"error": map[string]any{"code": -32600, "message": "has a turn in progress"},
				})
				continue
			}
			child := "review-kimchi"
			if scenario == "empty-child" {
				child = ""
			}
			_ = encoder.Encode(rpcRequestResult(req.ID, map[string]any{"sessionId": child}))
		}
	}
}

func rpcRequestResult(id int, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}
