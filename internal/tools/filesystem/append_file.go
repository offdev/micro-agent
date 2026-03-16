package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"offdev/micro-agent-go/internal/core"
)

// appendFileTool implements the append_file tool.
type appendFileTool struct{}

// NewAppendFile returns a tool that appends content to a file without loading the full file.
// Use multiple append_file calls to write large files in chunks and avoid huge tool payloads.
func NewAppendFile() core.Tool { return appendFileTool{} }

func (appendFileTool) Name() string {
	return "append_file"
}

func (appendFileTool) Description() string {
	return "Append content to a file. Creates the file if it does not exist. Use repeatedly to write large files in chunks instead of a single huge write_file call."
}

func (appendFileTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path":    {"type": "string", "description": "Path to the file."},
			"content": {"type": "string", "description": "Content to append."}
		},
		"required": ["path", "content"]
	}`)
}

func (appendFileTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("append_file: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("append_file: path is required")
	}
	if dir := filepath.Dir(p.Path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("append_file: mkdir: %w", err)
		}
	}
	f, err := os.OpenFile(p.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("append_file: open: %w", err)
	}
	n, err := f.Write([]byte(p.Content))
	_ = f.Close()
	if err != nil {
		return "", fmt.Errorf("append_file: write: %w", err)
	}
	return fmt.Sprintf("appended %d bytes to %s", n, p.Path), nil
}

