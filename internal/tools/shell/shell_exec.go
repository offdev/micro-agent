package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"
)

// ShellExecTool implements core.Tool for shell command execution.
//
// Shell execution is disabled by default (PRD §16). Call NewShellExec(true) to enable it.
// Human-in-the-loop approval should be enforced via a BeforeToolExecution callback rather
// than inside this tool.
type ShellExecTool struct {
	enabled    bool
	maxTimeout time.Duration
}

const defaultShellTimeout = 30 * time.Second

// NewShellExec returns a shell_exec tool. Pass enabled=true only in deployments where
// shell execution has been explicitly authorised.
func NewShellExec(enabled bool) *ShellExecTool {
	return &ShellExecTool{enabled: enabled, maxTimeout: defaultShellTimeout}
}

// WithMaxTimeout overrides the default 30-second execution timeout.
func (t *ShellExecTool) WithMaxTimeout(d time.Duration) *ShellExecTool {
	t.maxTimeout = d
	return t
}

func (t *ShellExecTool) Name() string        { return "shell_exec" }
func (t *ShellExecTool) Description() string { return "Execute a shell command and return stdout+stderr." }

func (t *ShellExecTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"command": {
				"type": "string",
				"description": "Shell command to execute."
			},
			"timeout": {
				"type": "integer",
				"description": "Execution timeout in seconds. Defaults to 30."
			}
		},
		"required": ["command"]
	}`)
}

func (t *ShellExecTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	if !t.enabled {
		return "", fmt.Errorf("shell_exec: disabled; set enabled=true to allow shell execution")
	}

	var p struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("shell_exec: parse params: %w", err)
	}
	if p.Command == "" {
		return "", fmt.Errorf("shell_exec: command is required")
	}

	timeout := t.maxTimeout
	if p.Timeout > 0 {
		requested := time.Duration(p.Timeout) * time.Second
		if requested < timeout {
			timeout = requested
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, "sh", "-c", p.Command)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	if err := cmd.Run(); err != nil {
		if out.Len() > 0 {
			return out.String(), fmt.Errorf("shell_exec: exit error: %w", err)
		}
		return "", fmt.Errorf("shell_exec: %w", err)
	}
	return out.String(), nil
}

