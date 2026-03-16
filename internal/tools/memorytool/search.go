package memorytool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
)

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

