package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

// editFileTool implements the edit_file tool.
type editFileTool struct{}

// NewEditFile returns a tool that replaces the first occurrence of old_text with new_text in a file.
func NewEditFile() core.Tool { return editFileTool{} }

func (editFileTool) Name() string { return "edit_file" }

func (editFileTool) Description() string {
	return "Replace the first occurrence of old_text with new_text in a file."
}

func (editFileTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path":     {"type": "string", "description": "Path to the file."},
			"old_text": {"type": "string", "description": "Exact text to replace."},
			"new_text": {"type": "string", "description": "Replacement text."}
		},
		"required": ["path", "old_text", "new_text"]
	}`)
}

func (editFileTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path    string `json:"path"`
		OldText string `json:"old_text"`
		NewText string `json:"new_text"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("edit_file: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("edit_file: path is required")
	}
	if p.OldText == "" {
		return "", fmt.Errorf("edit_file: old_text is required")
	}

	data, err := os.ReadFile(p.Path)
	if err != nil {
		return "", fmt.Errorf("edit_file: read: %w", err)
	}

	original := string(data)
	if !strings.Contains(original, p.OldText) {
		return "", fmt.Errorf("edit_file: old_text not found in %s", p.Path)
	}

	updated := strings.Replace(original, p.OldText, p.NewText, 1)
	if err := os.WriteFile(p.Path, []byte(updated), 0o644); err != nil {
		return "", fmt.Errorf("edit_file: write: %w", err)
	}
	return fmt.Sprintf("applied edit to %s", p.Path), nil
}

