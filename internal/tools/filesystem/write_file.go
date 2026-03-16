package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"offdev/micro-agent-go/internal/core"
)

// writeFileTool implements the write_file tool.
type writeFileTool struct{}

// NewWriteFile returns a tool that writes content to a file, creating it if needed.
func NewWriteFile() core.Tool { return writeFileTool{} }

func (writeFileTool) Name() string        { return "write_file" }
func (writeFileTool) Description() string { return "Write or overwrite a file with the given content." }

func (writeFileTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path":    {"type": "string", "description": "Path to the file."},
			"content": {"type": "string", "description": "Content to write."}
		},
		"required": ["path", "content"]
	}`)
}

func (writeFileTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("write_file: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("write_file: path is required")
	}

	if dir := filepath.Dir(p.Path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("write_file: mkdir: %w", err)
		}
	}
	if err := os.WriteFile(p.Path, []byte(p.Content), 0o644); err != nil {
		return "", fmt.Errorf("write_file: %w", err)
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(p.Content), p.Path), nil
}

