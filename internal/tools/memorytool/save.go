package memorytool

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"offdev/micro-agent-go/internal/core"
)

type memorySaveTool struct{ store core.MemoryStore }

// NewMemorySave returns a tool that saves a key/value entry to the agent's long-term memory.
func NewMemorySave(store core.MemoryStore) core.Tool { return &memorySaveTool{store} }

func (memorySaveTool) Name() string        { return "memory_save" }
func (memorySaveTool) Description() string { return "Save a key/value entry to long-term memory." }

func (memorySaveTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"key":     {"type": "string", "description": "Unique identifier for the memory entry."},
			"content": {"type": "string", "description": "Text content to store."},
			"tags":    {"type": "array", "items": {"type": "string"}, "description": "Optional labels."}
		},
		"required": ["key", "content"]
	}`)
}

func (t *memorySaveTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Key     string   `json:"key"`
		Content string   `json:"content"`
		Tags    []string `json:"tags"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("memory_save: parse params: %w", err)
	}
	if p.Key == "" {
		return "", fmt.Errorf("memory_save: key is required")
	}
	if p.Content == "" {
		return "", fmt.Errorf("memory_save: content is required")
	}

	mem := core.Memory{
		Key:       p.Key,
		Content:   p.Content,
		Tags:      p.Tags,
		Timestamp: time.Now(),
	}
	if err := t.store.Save(ctx, p.Key, mem); err != nil {
		return "", fmt.Errorf("memory_save: %w", err)
	}
	return fmt.Sprintf("saved memory %q", p.Key), nil
}

