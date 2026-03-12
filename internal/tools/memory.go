package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
)

// ---- memory_save -------------------------------------------------------------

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

// ---- memory_search -----------------------------------------------------------

type memorySearchTool struct{ store core.MemoryStore }

// NewMemorySearch returns a tool that searches long-term memory for relevant entries.
func NewMemorySearch(store core.MemoryStore) core.Tool { return &memorySearchTool{store} }

func (memorySearchTool) Name() string        { return "memory_search" }
func (memorySearchTool) Description() string { return "Search long-term memory for relevant entries." }
func (memorySearchTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "Search query or topic."},
			"top_k": {"type": "integer", "description": "Maximum number of results (default 5)."},
			"tags":  {"type": "array", "items": {"type": "string"}, "description": "Optional: restrict to entries with at least one of these tags."}
		},
		"required": ["query"]
	}`)
}

func (t *memorySearchTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Query string   `json:"query"`
		TopK  int      `json:"top_k"`
		Tags  []string `json:"tags"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("memory_search: parse params: %w", err)
	}
	if p.Query == "" {
		return "", fmt.Errorf("memory_search: query is required")
	}
	if p.TopK <= 0 {
		p.TopK = 5
	}

	var opts *core.SearchOptions
	if len(p.Tags) > 0 {
		opts = &core.SearchOptions{TagsInclude: p.Tags}
	}
	results, err := t.store.Search(ctx, p.Query, p.TopK, opts)
	if err != nil {
		return "", fmt.Errorf("memory_search: %w", err)
	}
	if len(results) == 0 {
		return "no matching memories found", nil
	}

	var sb strings.Builder
	for i, mem := range results {
		fmt.Fprintf(&sb, "[%d] key=%q ts=%s\n%s\n\n",
			i+1, mem.Key, mem.Timestamp.Format(time.RFC3339), mem.Content)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// ---- memory_delete -----------------------------------------------------------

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
