package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/tools"
)

// TestMemoryTools exercises memory_save, memory_search, and memory_delete
// against a real SQLiteStore to satisfy the integration-test acceptance criterion.
func TestMemoryTools(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := memory.NewSQLiteStore(dbPath, nil) // no embeddings — text search only
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer os.Remove(dbPath)

	ctx := context.Background()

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
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := memory.NewSQLiteStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	ctx := context.Background()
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
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := memory.NewSQLiteStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	ctx := context.Background()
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
