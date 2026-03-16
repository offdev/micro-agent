package memorytool

import (
	"context"
	"encoding/json"
	"fmt"

	"offdev/micro-agent-go/internal/core"
)

type memoryDeleteTool struct{ store core.MemoryStore }

// NewMemoryDelete returns a tool that removes an entry from long-term memory by key.
func NewMemoryDelete(store core.MemoryStore) core.Tool { return &memoryDeleteTool{store} }

func (memoryDeleteTool) Name() string        { return "memory_delete" }
func (memoryDeleteTool) Description() string { return "Delete a long-term memory entry by key." }

func (memoryDeleteTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"key": {"type": "string", "description": "Key of the memory entry to delete."}
		},
		"required": ["key"]
	}`)
}

func (t *memoryDeleteTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("memory_delete: parse params: %w", err)
	}
	if p.Key == "" {
		return "", fmt.Errorf("memory_delete: key is required")
	}
	if err := t.store.Delete(ctx, p.Key); err != nil {
		return "", fmt.Errorf("memory_delete: %w", err)
	}
	return fmt.Sprintf("deleted memory %q", p.Key), nil
}

