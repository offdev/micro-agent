// Package tools provides built-in tool implementations for the agent.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

// ---- read_file ---------------------------------------------------------------

type readFileTool struct{}

// NewReadFile returns a tool that reads and returns the contents of a file.
func NewReadFile() core.Tool { return readFileTool{} }

func (readFileTool) Name() string        { return "read_file" }
func (readFileTool) Description() string { return "Read the full contents of a file." }
func (readFileTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path": {"type": "string", "description": "Absolute or relative path to the file."}
		},
		"required": ["path"]
	}`)
}

func (readFileTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("read_file: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("read_file: path is required")
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		return "", fmt.Errorf("read_file: %w", err)
	}
	return string(data), nil
}

// ---- write_file --------------------------------------------------------------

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

// ---- edit_file ---------------------------------------------------------------

type editFileTool struct{}

// NewEditFile returns a tool that replaces the first occurrence of old_text with new_text in a file.
func NewEditFile() core.Tool { return editFileTool{} }

func (editFileTool) Name() string        { return "edit_file" }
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

// ---- list_dir ----------------------------------------------------------------

type listDirTool struct{}

// NewListDir returns a tool that lists the entries of a directory.
func NewListDir() core.Tool { return listDirTool{} }

func (listDirTool) Name() string        { return "list_dir" }
func (listDirTool) Description() string { return "List the entries of a directory." }
func (listDirTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path": {"type": "string", "description": "Path to the directory."}
		},
		"required": ["path"]
	}`)
}

func (listDirTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("list_dir: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("list_dir: path is required")
	}

	entries, err := os.ReadDir(p.Path)
	if err != nil {
		return "", fmt.Errorf("list_dir: %w", err)
	}

	var sb strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			fmt.Fprintf(&sb, "%s/\n", e.Name())
		} else {
			// Info() only for files to show size; avoids extra stat per dir (P1.3).
			info, _ := e.Info()
			if info != nil {
				fmt.Fprintf(&sb, "%s  (%d bytes)\n", e.Name(), info.Size())
			} else {
				fmt.Fprintf(&sb, "%s\n", e.Name())
			}
		}
	}
	return sb.String(), nil
}
