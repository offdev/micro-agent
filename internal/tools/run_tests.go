package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"

	"offdev/micro-agent-go/internal/core"
)

type runTestsTool struct{}

// NewRunTests returns a tool that runs go test in a specified directory and
// returns combined stdout+stderr with a PASS/FAIL prefix.
// The caller is responsible for ensuring the working directory is trusted; this
// tool executes arbitrary test binaries.
func NewRunTests() core.Tool { return runTestsTool{} }

func (runTestsTool) Name() string        { return "run_tests" }
func (runTestsTool) Description() string { return "Run go test and return combined output with PASS/FAIL status." }
func (runTestsTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"dir":     {"type": "string", "description": "Directory to run tests in (default: \".\")."},
			"pattern": {"type": "string", "description": "Test package pattern (default: \"./...\")."},
			"flags":   {"type": "array", "items": {"type": "string"}, "description": "Extra go test flags, e.g. [\"-race\", \"-count=1\"]."}
		}
	}`)
}

func (runTestsTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Dir     string   `json:"dir"`
		Pattern string   `json:"pattern"`
		Flags   []string `json:"flags"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("run_tests: parse params: %w", err)
	}
	if p.Dir == "" {
		p.Dir = "."
	}
	if p.Pattern == "" {
		p.Pattern = "./..."
	}

	args := make([]string, 0, 3+len(p.Flags))
	args = append(args, "test", "-v")
	args = append(args, p.Flags...)
	args = append(args, p.Pattern)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = p.Dir

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	err := cmd.Run()

	prefix := "PASS"
	if err != nil {
		prefix = "FAIL"
	}
	return fmt.Sprintf("%s\n%s", prefix, buf.String()), nil
}
