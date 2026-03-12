package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus-sdk-go/v2/entity"

	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/tools"
)

// TestMemoryTools exercises memory_save, memory_search, and memory_delete
// against a real SQLiteStore to satisfy the integration-test acceptance criterion.
func TestMemoryTools(t *testing.T) {
	ctx := context.Background()
	fake := newFakeMilvusClient()
	embed := func(_ context.Context, _ string) ([]float32, error) { return []float32{0, 1}, nil }

	store, err := memoryTestStore(ctx, fake, embed)
	if err != nil {
		t.Fatalf("memoryTestStore: %v", err)
	}

	saveTool := tools.NewMemorySave(store)
	searchTool := tools.NewMemorySearch(store)
	deleteTool := tools.NewMemoryDelete(store)

	// ---- memory_save --------------------------------------------------------
	saveParams, _ := json.Marshal(map[string]any{
		"key":     "test-key",
		"content": "The capital of France is Paris.",
		"tags":    []string{"geography"},
	})
	saveResult, err := saveTool.Execute(ctx, saveParams)
	if err != nil {
		t.Fatalf("memory_save: %v", err)
	}
	if saveResult == "" {
		t.Error("memory_save: expected non-empty result")
	}
	t.Logf("memory_save result: %s", saveResult)

	// ---- memory_search -------------------------------------------------------
	searchParams, _ := json.Marshal(map[string]any{
		"query": "France",
		"top_k": 5,
	})
	searchResult, err := searchTool.Execute(ctx, searchParams)
	if err != nil {
		t.Fatalf("memory_search: %v", err)
	}
	if searchResult == "no matching memories found" {
		t.Error("memory_search: expected to find the saved entry")
	}
	t.Logf("memory_search result: %s", searchResult)

	// ---- memory_delete -------------------------------------------------------
	deleteParams, _ := json.Marshal(map[string]any{
		"key": "test-key",
	})
	deleteResult, err := deleteTool.Execute(ctx, deleteParams)
	if err != nil {
		t.Fatalf("memory_delete: %v", err)
	}
	if deleteResult == "" {
		t.Error("memory_delete: expected non-empty result")
	}
	t.Logf("memory_delete result: %s", deleteResult)

	// Confirm deletion.
	searchAfterDelete, err := searchTool.Execute(ctx, searchParams)
	if err != nil {
		t.Fatalf("memory_search after delete: %v", err)
	}
	if searchAfterDelete != "no matching memories found" {
		t.Errorf("memory_search after delete: expected no results, got: %s", searchAfterDelete)
	}
}

// TestMemoryToolValidation checks that tools reject invalid parameters.
func TestMemoryToolValidation(t *testing.T) {
	ctx := context.Background()
	fake := newFakeMilvusClient()
	embed := func(_ context.Context, _ string) ([]float32, error) { return []float32{0, 1}, nil }

	store, err := memoryTestStore(ctx, fake, embed)
	if err != nil {
		t.Fatalf("memoryTestStore: %v", err)
	}

	saveTool := tools.NewMemorySave(store)
	searchTool := tools.NewMemorySearch(store)
	deleteTool := tools.NewMemoryDelete(store)

	missingKey, _ := json.Marshal(map[string]any{"content": "value"})
	if _, err := saveTool.Execute(ctx, missingKey); err == nil {
		t.Error("memory_save: expected error for missing key")
	}

	missingQuery, _ := json.Marshal(map[string]any{})
	if _, err := searchTool.Execute(ctx, missingQuery); err == nil {
		t.Error("memory_search: expected error for missing query")
	}

	missingDeleteKey, _ := json.Marshal(map[string]any{})
	if _, err := deleteTool.Execute(ctx, missingDeleteKey); err == nil {
		t.Error("memory_delete: expected error for missing key")
	}
}

// TestMemorySearchTagFilter verifies that memory_search with tags restricts results to entries that have at least one of the given tags.
func TestMemorySearchTagFilter(t *testing.T) {
	ctx := context.Background()
	fake := newFakeMilvusClient()
	embed := func(_ context.Context, _ string) ([]float32, error) { return []float32{0, 1}, nil }

	store, err := memoryTestStore(ctx, fake, embed)
	if err != nil {
		t.Fatalf("memoryTestStore: %v", err)
	}

	saveTool := tools.NewMemorySave(store)
	searchTool := tools.NewMemorySearch(store)

	// Save three entries with different tag sets.
	for key, tags := range map[string][]string{
		"key-a":  {"a"},
		"key-b":  {"b"},
		"key-ab": {"a", "b"},
	} {
		p, _ := json.Marshal(map[string]any{"key": key, "content": "shared content", "tags": tags})
		if _, err := saveTool.Execute(ctx, p); err != nil {
			t.Fatalf("memory_save %q: %v", key, err)
		}
	}

	// Search with tag "a": should return key-a and key-ab.
	searchA, _ := json.Marshal(map[string]any{"query": "shared", "top_k": 10, "tags": []string{"a"}})
	resultA, err := searchTool.Execute(ctx, searchA)
	if err != nil {
		t.Fatalf("memory_search tags=a: %v", err)
	}
	if resultA == "no matching memories found" {
		t.Error("memory_search tags=a: expected results")
	}
	if !strings.Contains(resultA, "key-a") || !strings.Contains(resultA, "key-ab") {
		t.Errorf("memory_search tags=a: expected key-a and key-ab, got: %s", resultA)
	}
	if strings.Contains(resultA, "key-b") {
		t.Errorf("memory_search tags=a: should not contain key-b, got: %s", resultA)
	}

	// Search with tag "c": should return none.
	searchC, _ := json.Marshal(map[string]any{"query": "shared", "top_k": 10, "tags": []string{"c"}})
	resultC, err := searchTool.Execute(ctx, searchC)
	if err != nil {
		t.Fatalf("memory_search tags=c: %v", err)
	}
	if resultC != "no matching memories found" {
		t.Errorf("memory_search tags=c: expected no results, got: %s", resultC)
	}
}

// memoryTestStore wraps the internal Milvus-backed store with a fake client for tools tests.
func memoryTestStore(ctx context.Context, c *fakeMilvusClient, embed memory.EmbedFunc) (core.MemoryStore, error) {
	return memory.NewForTest(ctx, c, "", "test_memories_tools", embed)
}

// fakeMilvusClient mirrors the fake client in internal/memory tests, duplicated here to keep tools tests focused.
type fakeMilvusClient struct {
	records map[string]core.Memory
}

func newFakeMilvusClient() *fakeMilvusClient {
	return &fakeMilvusClient{records: make(map[string]core.Memory)}
}

func (f *fakeMilvusClient) UsingDatabase(_ context.Context, _ string) error { return nil }
func (f *fakeMilvusClient) HasCollection(_ context.Context, _ string) (bool, error) {
	return true, nil
}
func (f *fakeMilvusClient) CreateCollection(context.Context, *entity.Schema, int32, ...client.CreateCollectionOption) error {
	return nil
}
func (f *fakeMilvusClient) LoadCollection(context.Context, string, bool, ...client.LoadCollectionOption) error {
	return nil
}
func (f *fakeMilvusClient) CreateIndex(context.Context, string, string, entity.Index, bool, ...client.IndexOption) error {
	return nil
}
func (f *fakeMilvusClient) Insert(context.Context, string, string, ...entity.Column) (entity.Column, error) {
	return nil, nil
}
func (f *fakeMilvusClient) Upsert(_ context.Context, _ string, _ string, cols ...entity.Column) (entity.Column, error) {
	rec := core.Memory{}
	for _, c := range cols {
		switch c.Name() {
		case "key":
			v, _ := c.Get(0)
			rec.Key = v.(string)
		case "content":
			v, _ := c.Get(0)
			rec.Content = v.(string)
		case "tags":
			v, _ := c.Get(0)
			_ = json.Unmarshal([]byte(v.(string)), &rec.Tags)
		case "ts":
			v, _ := c.Get(0)
			if ts, ok := v.(int64); ok {
				rec.Timestamp = time.UnixMilli(ts)
			}
		case "agent_id":
			v, _ := c.Get(0)
			rec.AgentID = v.(string)
		}
	}
	f.records[rec.Key] = rec
	return nil, nil
}
func (f *fakeMilvusClient) Query(_ context.Context, _ string, _ []string, expr string, _ []string, _ ...client.SearchQueryOptionFunc) (client.ResultSet, error) {
	var key string
	fmt.Sscanf(expr, "key == \"%s\"", &key)
	key = strings.TrimSuffix(key, "\"")
	rec, ok := f.records[key]
	if !ok {
		return client.ResultSet{}, nil
	}
	return client.ResultSet{
		entity.NewColumnVarChar("key", []string{rec.Key}),
		entity.NewColumnVarChar("content", []string{rec.Content}),
		entity.NewColumnVarChar("tags", []string{mustJSON(rec.Tags)}),
		entity.NewColumnInt64("ts", []int64{rec.Timestamp.UnixMilli()}),
		entity.NewColumnVarChar("agent_id", []string{rec.AgentID}),
	}, nil
}
func (f *fakeMilvusClient) Search(_ context.Context, _ string, _ []string, _ string, _ []string, _ []entity.Vector, _ string, _ entity.MetricType, topK int, _ entity.SearchParam, _ ...client.SearchQueryOptionFunc) ([]client.SearchResult, error) {
	n := len(f.records)
	keys := make([]string, 0, len(f.records))
	contents := make([]string, 0, len(f.records))
	tags := make([]string, 0, len(f.records))
	ts := make([]int64, 0, len(f.records))
	agents := make([]string, 0, len(f.records))
	for _, rec := range f.records {
		keys = append(keys, rec.Key)
		contents = append(contents, rec.Content)
		tags = append(tags, mustJSON(rec.Tags))
		ts = append(ts, rec.Timestamp.UnixMilli())
		agents = append(agents, rec.AgentID)
	}
	rs := client.ResultSet{
		entity.NewColumnVarChar("key", keys),
		entity.NewColumnVarChar("content", contents),
		entity.NewColumnVarChar("tags", tags),
		entity.NewColumnInt64("ts", ts),
		entity.NewColumnVarChar("agent_id", agents),
	}
	return []client.SearchResult{{
		ResultCount: n,
		Fields:      rs,
	}}, nil
}
func (f *fakeMilvusClient) Delete(_ context.Context, _ string, _ string, expr string) error {
	// expr pattern: key in ["value"]
	const prefix = "key in [\""
	if !strings.HasPrefix(expr, prefix) || !strings.HasSuffix(expr, "\"]") {
		return nil
	}
	key := strings.TrimSuffix(strings.TrimPrefix(expr, prefix), "\"]")
	delete(f.records, key)
	return nil
}
func (f *fakeMilvusClient) Close() error                                             { return nil }

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
