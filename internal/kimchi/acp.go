// Package kimchi contains the small Kimchi integrations swarmr needs.
package kimchi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"swarmr/internal/cmdlog"
)

const acpProtocolVersion = 1

var acpCommandContext = exec.CommandContext

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcMessage struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         implementation     `json:"clientInfo"`
}

type clientCapabilities struct {
	FS       fileSystemCapabilities `json:"fs"`
	Terminal bool                   `json:"terminal"`
	Auth     authCapabilities       `json:"auth"`
}

type fileSystemCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type authCapabilities struct {
	Terminal bool `json:"terminal"`
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

type initializeResult struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities struct {
		SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

type forkParams struct {
	SessionID  string            `json:"sessionId"`
	CWD        string            `json:"cwd"`
	MCPServers []json.RawMessage `json:"mcpServers"`
}

type forkResult struct {
	SessionID string `json:"sessionId"`
}

type acpConnection struct {
	cmd    *exec.Cmd
	stdin  *json.Encoder
	stdout *json.Decoder
	stderr lockedBuffer
	// done records the result of the command. The command runs until
	// the connection closes, so the entry stays open until then.
	done func(cmdlog.Result)
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Fork creates an independent Kimchi conversation from sourceKimchiID.
// It uses the public ACP API and never reads Kimchi's session files.
func Fork(ctx context.Context, sourceKimchiID, worktree string) (string, error) {
	if strings.TrimSpace(sourceKimchiID) == "" {
		return "", errors.New("source Kimchi session ID is required")
	}
	if strings.TrimSpace(worktree) == "" {
		return "", errors.New("review worktree is required")
	}
	cwd, err := filepath.Abs(worktree)
	if err != nil {
		return "", fmt.Errorf("resolve review worktree: %w", err)
	}

	conn, err := startACP(ctx)
	if err != nil {
		return "", err
	}
	defer conn.close()

	var initialized initializeResult
	err = conn.call(ctx, 1, "initialize", initializeParams{
		ProtocolVersion: acpProtocolVersion,
		ClientInfo:      implementation{Name: "swarmr", Title: "swarmr", Version: "dev"},
	}, &initialized)
	if err != nil {
		return "", fmt.Errorf("initialize Kimchi ACP: %w", err)
	}
	if initialized.ProtocolVersion != acpProtocolVersion {
		return "", fmt.Errorf("Kimchi ACP protocol version %d is unsupported", initialized.ProtocolVersion)
	}
	forkCapability, ok := initialized.AgentCapabilities.SessionCapabilities["fork"]
	if !ok || len(forkCapability) == 0 || bytes.Equal(bytes.TrimSpace(forkCapability), []byte("null")) {
		return "", errors.New("installed Kimchi does not support ACP session forking")
	}

	var forked forkResult
	err = conn.call(ctx, 2, "session/fork", forkParams{
		SessionID:  sourceKimchiID,
		CWD:        cwd,
		MCPServers: make([]json.RawMessage, 0),
	}, &forked)
	if err != nil {
		return "", fmt.Errorf("fork Kimchi session %s: %w", sourceKimchiID, err)
	}
	if strings.TrimSpace(forked.SessionID) == "" {
		return "", errors.New("Kimchi ACP fork returned an empty session ID")
	}
	return forked.SessionID, nil
}

func startACP(ctx context.Context) (*acpConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := acpCommandContext(ctx, "kimchi", "--mode", "acp")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open Kimchi ACP input: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open Kimchi ACP output: %w", err)
	}
	conn := &acpConnection{
		cmd:    cmd,
		stdin:  json.NewEncoder(stdin),
		stdout: json.NewDecoder(stdout),
	}
	cmd.Stderr = &conn.stderr
	// The recorder starts only after the process starts. A failure
	// before that returns no entry, so no entry stays open.
	done := cmdlog.Default().Begin(cmd, "")
	if err := cmd.Start(); err != nil {
		done(cmdlog.ResultFrom(err, "", ""))
		return nil, fmt.Errorf("start Kimchi ACP: %w", err)
	}
	conn.done = done
	return conn, nil
}

func (c *acpConnection) call(ctx context.Context, id int, method string, params, result any) error {
	if err := c.stdin.Encode(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return fmt.Errorf("write %s request: %w", method, err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var response rpcMessage
		if err := c.stdout.Decode(&response); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("read %s response: %w", method, brokenPipeError(err, c.stderr.String()))
		}
		if response.Method != "" {
			if response.ID != nil {
				return fmt.Errorf("unexpected Kimchi ACP request %q", response.Method)
			}
			continue
		}
		if response.ID == nil || *response.ID != id {
			continue
		}
		if response.Error != nil {
			return fmt.Errorf("%s failed (%d): %s", method, response.Error.Code, response.Error.Message)
		}
		if len(response.Result) == 0 {
			return fmt.Errorf("%s returned no result", method)
		}
		if err := json.Unmarshal(response.Result, result); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
		return nil
	}
}

func brokenPipeError(err error, stderr string) error {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return err
	}
	const maxStderr = 1000
	if len(stderr) > maxStderr {
		stderr = stderr[:maxStderr] + "..."
	}
	return fmt.Errorf("%w (Kimchi stderr: %s)", err, stderr)
}

func (c *acpConnection) close() {
	if c.cmd == nil || c.cmd.Process == nil {
		// The process never started. The entry must not stay open.
		if c.done != nil {
			c.done(cmdlog.Result{ExitCode: -1})
			c.done = nil
		}
		return
	}
	_ = c.cmd.Process.Kill()
	_ = c.cmd.Wait()
	if c.done != nil {
		c.done(cmdlog.Result{ExitCode: -1})
		c.done = nil
	}
}
