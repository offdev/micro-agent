package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

// listDirTool implements the list_dir tool.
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
			continue
		}
		info, _ := e.Info()
		if info != nil {
			fmt.Fprintf(&sb, "%s  (%d bytes)\n", e.Name(), info.Size())
		} else {
			fmt.Fprintf(&sb, "%s\n", e.Name())
		}
	}
	return sb.String(), nil
}

